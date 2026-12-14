package boxes

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

var gateLane = Names{Prefix: "errata-gate-4105-", First: 9404, Last: 9407}

func TestAServerTakesItsNamesAndCeilingFromTheEnvironment(t *testing.T) {
	t.Setenv(EnvTokenSecret, "s3cret")
	t.Setenv(EnvURL, "https://192.168.1.42:8006")
	t.Setenv(EnvHome, "http://192.168.1.43:4105")
	t.Setenv(EnvPrefix, "errata-gate-4105-")
	t.Setenv(EnvVMIDs, "9404-9407")
	t.Setenv(EnvCeiling, "1")
	cfg, minting, err := ConfigFromEnv()
	if err != nil || !minting {
		t.Fatalf("the gate lane's settings: %v %v", minting, err)
	}
	if cfg.Names != gateLane || cfg.Ceiling != 1 {
		t.Fatalf("names %+v, ceiling %d", cfg.Names, cfg.Ceiling)
	}

	t.Setenv(EnvPrefix, "")
	t.Setenv(EnvVMIDs, "")
	t.Setenv(EnvCeiling, "")
	cfg, _, err = ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Names.orDefault() != DefaultNames || New(nil, NewClient(cfg)).Ceiling != DefaultCeiling {
		t.Fatalf("a server with no names set has %+v", cfg.Names)
	}
}

func TestNamesThatAreNotAHostnameOrHoldTheTemplateAreRefused(t *testing.T) {
	for _, bad := range []struct{ prefix, vmids string }{
		{"Errata-gate-", "9400-9449"},
		{"errata-gate", "9400-9449"},
		{"errata_gate-", "9400-9449"},
		{"-gate-", "9400-9449"},
		{strings.Repeat("a", 40) + "-", "9400-9449"},
		{"errata-gate-", "9100-9449"},
		{"errata-gate-", "9449-9400"},
		{"errata-gate-", "9400"},
		{"errata-gate-", "nine-ten"},
	} {
		t.Setenv(EnvPrefix, bad.prefix)
		t.Setenv(EnvVMIDs, bad.vmids)
		if names, err := NamesFromEnv(); err == nil {
			t.Errorf("%q %q was taken as %+v", bad.prefix, bad.vmids, names)
		}
	}
}

func TestAGateLaneReadsOnlyItsOwnNames(t *testing.T) {
	name := gateLane.Name(9404, "abcdef012345")
	if name != "errata-gate-4105-9404-abcdef012345" {
		t.Fatalf("a gate box is called %q", name)
	}
	if vmid, nonce, ok := gateLane.Split(name); !ok || vmid != 9404 || nonce != "abcdef012345" {
		t.Fatalf("reading it back gave %d %q %v", vmid, nonce, ok)
	}
	for _, wrong := range []string{
		DefaultNames.Name(9300, "abcdef012345"),
		"errata-gate-4106-9404-abcdef012345",
		"errata-gate-4105-9408-abcdef012345",
		"errata-gate-4105-9404",
	} {
		if _, _, ok := gateLane.Split(wrong); ok {
			t.Errorf("the gate lane read %q as its own", wrong)
		}
	}
	if _, _, ok := DefaultNames.Split(name); ok {
		t.Errorf("the live server read %q as its own", name)
	}
}

func TestAGateLaneMintsOneBoxInItsRangeUnderItsPrefix(t *testing.T) {
	host, db, pool := newTestPool(t)
	pool.Client.Config.Names = gateLane
	pool.Client.Config.Home = "http://192.168.1.43:4105"
	pool.Target, pool.Ceiling = 1, 1
	host.onStart = func(vmid int, name string) {
		if _, nonce, ok := gateLane.Split(name); ok {
			_, _, _ = db.BoxReady(name, nonce, "192.168.1.90")
		}
	}
	ctx := context.Background()
	// A live box and another lane's box already hold VMIDs on the host.
	if err := pool.Client.Clone(ctx, 9300, DefaultNames.Name(9300, "abcdef012345"), ""); err != nil {
		t.Fatal(err)
	}
	if err := pool.Client.Clone(ctx, 9404, "errata-gate-4101-9404-abcdef012345", ""); err != nil {
		t.Fatal(err)
	}

	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	warm(t, db, 1)
	box, err := pool.Lease(ctx, "t1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if box.VMID != 9405 || !strings.HasPrefix(box.Name, "errata-gate-4105-9405-") {
		t.Fatalf("the lane minted %d %q", box.VMID, box.Name)
	}
	if err := pool.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	live, err := db.LiveBoxes()
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 1 {
		t.Fatalf("a lane with a ceiling of 1 holds %d boxes", len(live))
	}
	if !host.has(9300) || !host.has(9404) {
		t.Error("the lane took a box that was not its own")
	}
	if out := firewallPort(host.vm(9405).rules, "out"); out != "4105" {
		t.Errorf("the box may reach its lane's server on %q, not 4105", out)
	}
}

func firewallPort(rules []url.Values, kind string) string {
	for _, rule := range rules {
		if rule.Get("type") == kind {
			return rule.Get("dport")
		}
	}
	return ""
}

func TestTheFirewallFollowsTheHomesPort(t *testing.T) {
	for home, want := range map[string]string{
		"http://192.168.1.43:3839": "3839",
		"http://192.168.1.43:4105": "4105",
		"http://192.168.1.43":      "80",
	} {
		rules, err := Rules(home)
		if err != nil {
			t.Fatal(err)
		}
		if rules[0].Type != "out" || rules[0].Dest != "192.168.1.43" || rules[0].DPort != want {
			t.Errorf("%s: the way out is %+v", home, rules[0])
		}
		if rules[1].Type != "in" || rules[1].Source != "192.168.1.43" || rules[1].DPort != "8080" {
			t.Errorf("%s: the way in is %+v", home, rules[1])
		}
	}
}

func TestTheGateSweepDestroysOnlyGateBoxes(t *testing.T) {
	host, client := newFakeHost(t)
	ctx := context.Background()
	for vmid, name := range map[int]string{
		9300: DefaultNames.Name(9300, "abcdef012345"),
		9399: DefaultNames.Name(9399, "abcdef012345"),
		9400: "errata-gate-4101-9400-abcdef012345",
		9401: "somebody-elses-vm",
		9449: "errata-gate-4117-9449-abcdef012345",
		9450: "errata-gate-4118-9450-abcdef012345",
	} {
		if err := client.Clone(ctx, vmid, name, ""); err != nil {
			t.Fatal(err)
		}
	}
	gate := Names{Prefix: "errata-gate-", First: 9400, Last: 9449}
	destroyed, err := client.DestroyHeld(ctx, gate)
	if err != nil {
		t.Fatal(err)
	}
	got := []int{}
	for _, member := range destroyed {
		got = append(got, member.VMID)
	}
	sort.Ints(got)
	if len(got) != 2 || got[0] != 9400 || got[1] != 9449 {
		t.Fatalf("the sweep destroyed %v", got)
	}
	for _, kept := range []int{9300, 9399, 9401, 9450} {
		if !host.has(kept) {
			t.Errorf("the sweep destroyed %d", kept)
		}
	}

	for _, live := range []Names{DefaultNames, {Prefix: "errata-", First: 9300, Last: 9449}} {
		if _, err := client.DestroyHeld(ctx, live); err == nil {
			t.Errorf("a sweep over %+v was allowed", live)
		}
	}
	if !host.has(9300) {
		t.Error("a refused sweep destroyed a live box")
	}
}

func TestTheGateSweepReturnsOnlyOnceThePoolHoldsNoneOfItsBoxes(t *testing.T) {
	host, client := newFakeHost(t)
	ctx := context.Background()
	heldPoll, taskPoll = time.Millisecond, time.Millisecond
	t.Cleanup(func() { heldPoll, taskPoll = 2*time.Second, 250*time.Millisecond })
	for _, vmid := range []int{9404, 9405} {
		if err := client.Clone(ctx, vmid, "errata-gate-4102-"+strconv.Itoa(vmid)+"-abcdef012345", ""); err != nil {
			t.Fatal(err)
		}
	}
	host.mu.Lock()
	host.refuse["DELETE /nodes/proxmox/qemu/9404"] = fakeRefusal{status: http.StatusInternalServerError,
		message: "can't lock file '/var/lock/qemu-server/lock-9404.conf' - got timeout", times: 3}
	host.mu.Unlock()
	slot := Names{Prefix: "errata-gate-4102-", First: 9404, Last: 9407}
	destroyed, err := client.DestroyHeld(ctx, slot)
	if err != nil {
		t.Fatalf("a destroy the host refused three times: %v", err)
	}
	if len(destroyed) != 2 || host.has(9404) || host.has(9405) {
		t.Fatalf("the sweep returned %v with 9404 there = %v", destroyed, host.has(9404))
	}

	if err := client.Clone(ctx, 9406, "errata-gate-4102-9406-abcdef012345", ""); err != nil {
		t.Fatal(err)
	}
	host.mu.Lock()
	host.refuse["DELETE /nodes/proxmox/qemu/9406"] = fakeRefusal{status: http.StatusInternalServerError,
		message: "can't lock file '/var/lock/qemu-server/lock-9406.conf' - got timeout"}
	host.mu.Unlock()
	destroyWait = 20 * time.Millisecond
	t.Cleanup(func() { destroyWait = 3 * time.Minute })
	if _, err := client.DestroyHeld(ctx, slot); err == nil || !strings.Contains(err.Error(), "9406") {
		t.Fatalf("a box the host never let go of came back as %v", err)
	}
}

// The template's boot script is run with hostname, ip and curl replaced, so
// the address it announces to can be read without a box.
func TestAGateBoxAnnouncesToItsLanesPort(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip(err)
	}
	if _, err := os.Stat("/run/errata-box.token"); err == nil {
		t.Skip("this machine is a box")
	}
	for _, box := range []struct{ hostname, gateway, want string }{
		{"errata-gate-4105-9404-abcdef012345", "192.168.1.254", "http://192.168.1.43:4105/boxes/ready"},
		{"errata-box-9300-abcdef012345", "192.168.1.254", "http://192.168.1.43:3839/boxes/ready"},
		{"errata-box-9300-abcdef012345", "", "http://192.168.1.43:3839/boxes/ready"},
		{"errata-gate-4105-9404-abcdef012345", "10.99.0.1", "http://10.99.0.2:4105/boxes/ready"},
		{"errata-box-9300-abcdef012345", "10.99.0.1", "http://10.99.0.2:3839/boxes/ready"},
	} {
		hostname, want := box.hostname, box.want
		dir := t.TempDir()
		script := filepath.Join(dir, "ready")
		if err := os.WriteFile(script, []byte(BootScript("http://192.168.1.43:3839", Network{})), 0o755); err != nil {
			t.Fatal(err)
		}
		called := filepath.Join(dir, "curl.log")
		route := ""
		if box.gateway != "" {
			route = "echo 'default via " + box.gateway + " dev eth0 proto static'\n"
		}
		stubs := map[string]string{
			"ip":       "#!/bin/sh\n" + route,
			"hostname": "#!/bin/sh\n[ \"${1:-}\" = -I ] && { echo 192.168.1.90; exit 0; }\necho " + hostname + "\n",
			"curl":     "#!/bin/sh\nfor arg; do case \"$arg\" in http*) echo \"$arg\" >> " + called + ";; esac; done\nexit 7\n",
			"sleep":    "#!/bin/sh\nexit 0\n",
		}
		for name, body := range stubs {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("sh", script)
		cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin"}
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("%s: the script went on with no answer:\n%s", hostname, out)
		}
		raw, err := os.ReadFile(called)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if lines[0] != want {
			t.Errorf("%s behind %q announced to %q, not %q", hostname, box.gateway, lines[0], want)
		}
	}
}
