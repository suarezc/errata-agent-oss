package boxes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"errata-agent/internal/execd"
	"errata-agent/internal/store"
)

type fakeDaemon struct {
	mu     sync.Mutex
	up     bool
	token  string
	ran    []string
	server *httptest.Server
}

func newFakeDaemon(t *testing.T, token string) *fakeDaemon {
	t.Helper()
	d := &fakeDaemon{up: true, token: token}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+execd.HealthPath, func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if !d.up {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("POST "+execd.ExecPath, func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if !d.up || r.Header.Get("Authorization") != "Bearer "+d.token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var in execd.Request
		_ = json.NewDecoder(r.Body).Decode(&in)
		d.ran = append(d.ran, in.Command)
		_ = json.NewEncoder(w).Encode(execd.Answer{Stdout: "ran: " + in.Command})
	})
	d.server = httptest.NewServer(mux)
	t.Cleanup(d.server.Close)
	return d
}

func (d *fakeDaemon) down() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.up = false
}

func (d *fakeDaemon) serve(token string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.up, d.token = true, token
}

func (h *fakeHost) halt(vmid int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if vm := h.vms[vmid]; vm != nil {
		vm.running = false
	}
}

func (h *fakeHost) unharden(vmid int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if vm := h.vms[vmid]; vm != nil {
		vm.onboot, vm.net0, vm.firewall, vm.rules = "", templateNet0, nil, nil
	}
}

func (h *fakeHost) setOnStart(fn func(vmid int, name string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onStart = fn
}

type fakeDaemons struct {
	mu sync.Mutex
	by map[string]*fakeDaemon
}

func (d *fakeDaemons) of(name string) *fakeDaemon {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.by[name]
}

// revivingPool leases a box to the channel, with one fake daemon per box
// name, then takes that daemon down, stops the VM and clears its hardening.
func revivingPool(t *testing.T) (*fakeHost, *store.Store, *Pool, *fakeDaemons, store.Box) {
	t.Helper()
	host, db, pool := newTestPool(t)
	pool.Target = 1
	pool.ReviveWait = 2 * time.Second
	daemons := &fakeDaemons{by: map[string]*fakeDaemon{}}
	pool.Dial = func(row store.Box, token string) (Session, error) {
		daemons.mu.Lock()
		daemon := daemons.by[row.Name]
		if daemon == nil {
			daemon = newFakeDaemon(t, token)
			daemons.by[row.Name] = daemon
		}
		daemons.mu.Unlock()
		return Dial(store.Box{VMID: row.VMID, Address: daemon.server.URL}, token)
	}
	ctx := context.Background()
	if _, _, err := pool.Session(ctx, "channel/main.jsonl"); err != nil {
		t.Fatal(err)
	}
	box, held, err := db.BoxOfChannel("channel/main.jsonl")
	if err != nil || !held {
		t.Fatalf("no box is leased: %v", err)
	}
	daemons.of(box.Name).down()
	host.halt(box.VMID)
	host.unharden(box.VMID)
	return host, db, pool, daemons, box
}

func boxEvents(t *testing.T, db *store.Store) map[string]int {
	t.Helper()
	events, err := db.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, event := range events {
		if strings.HasPrefix(event.Type, "box.") {
			counts[event.Type]++
		}
	}
	return counts
}

func TestADeadBoxIsStartedAndTheCommandRuns(t *testing.T) {
	host, db, pool, daemons, box := revivingPool(t)
	host.setOnStart(func(vmid int, name string) {
		_, nonce, _ := DefaultNames.Split(name)
		if token, ok := pool.Rearm(name, nonce, box.Address+":51000"); ok {
			daemons.of(name).serve(token)
		}
	})
	before := boxEvents(t, db)

	session, revival, err := pool.Session(context.Background(), "channel/main.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if !revival.Started || revival.VMID != box.VMID || revival.Replaced != 0 {
		t.Fatalf("revival = %+v", revival)
	}
	result, err := session.Run(context.Background(), "ls /work", 0)
	if err != nil || result.Stdout != "ran: ls /work" {
		t.Fatalf("the command answered %+v, %v", result, err)
	}
	after := boxEvents(t, db)
	for kind, want := range map[string]int{
		EventBoxDown: 1, EventBoxStart: 1, EventBoxUp: 1, EventBoxReady: 1,
		EventBoxReplaced: 0, EventBoxLost: 0, EventBoxDestroyed: 0,
	} {
		if got := after[kind] - before[kind]; got != want {
			t.Errorf("%s was written %d times, want %d", kind, got, want)
		}
	}
	if vm := host.vm(box.VMID); vm.onboot != "1" || !strings.Contains(vm.net0, "firewall=1") {
		t.Errorf("the started box was not hardened: %+v", vm)
	}

	again, revival, err := pool.Session(context.Background(), "channel/main.jsonl")
	if err != nil || revival.Happened() || again == nil {
		t.Fatalf("the next call found the box down again: %+v, %v", revival, err)
	}
}

func TestABoxThatWillNotStartIsReplaced(t *testing.T) {
	host, db, pool, _, box := revivingPool(t)
	host.refuse["POST /nodes/proxmox/qemu/"+itoa(box.VMID)+"/status/start"] = fakeRefusal{
		status: http.StatusInternalServerError, message: "start failed: out of memory", times: 1}
	host.setOnStart(func(vmid int, name string) {
		_, nonce, _ := DefaultNames.Split(name)
		_, _, _ = db.BoxReady(name, nonce, "192.168.1.61")
	})
	before := boxEvents(t, db)

	session, revival, err := pool.Session(context.Background(), "channel/main.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if revival.Started || revival.Replaced == 0 {
		t.Fatalf("revival = %+v", revival)
	}
	if !strings.Contains(revival.StartFailed, "out of memory") {
		t.Errorf("the start failure lost the host's words: %q", revival.StartFailed)
	}
	if result, err := session.Run(context.Background(), "echo hi", 0); err != nil ||
		result.Stdout != "ran: echo hi" {
		t.Fatalf("the command on the new box answered %+v, %v", result, err)
	}
	now, held, _ := db.BoxOfChannel("channel/main.jsonl")
	if !held || now.VMID != revival.Replaced || now.Name == box.Name {
		t.Errorf("the channel holds %+v, want a new box %d", now, revival.Replaced)
	}
	if gone, _ := db.GetBox(box.VMID); gone.Name == box.Name && gone.State != store.BoxGone {
		t.Errorf("the dead box is %s", gone.State)
	}
	after := boxEvents(t, db)
	for kind, want := range map[string]int{
		EventBoxDown: 1, EventBoxStart: 1, EventBoxUp: 0,
		EventBoxReplaced: 1, EventBoxLost: 0, EventBoxDestroyed: 1,
	} {
		if got := after[kind] - before[kind]; got != want {
			t.Errorf("%s was written %d times, want %d", kind, got, want)
		}
	}
}

func TestABoxThatCannotBeReplacedSaysSo(t *testing.T) {
	host, db, pool, _, box := revivingPool(t)
	host.setOnStart(nil)
	host.refuse["POST /nodes/proxmox/qemu/9200/clone"] = fakeRefusal{
		status: http.StatusForbidden, message: "Permission check failed (/vms/9200, VM.Clone)"}
	pool.Wait = 300 * time.Millisecond
	for _, ready := range mustBoxes(t, db, store.BoxReady) {
		_ = db.BuryBox(ready.VMID, "test: no warm box")
	}
	before := boxEvents(t, db)

	session, revival, err := pool.Session(context.Background(), "channel/main.jsonl")
	if err == nil || session != nil {
		t.Fatal("a box that cannot be replaced handed out a session")
	}
	if revival.Started || revival.Replaced != 0 || revival.VMID != box.VMID {
		t.Fatalf("revival = %+v", revival)
	}
	if !strings.Contains(revival.StartFailed, "did not answer within") {
		t.Errorf("the start failure says %q", revival.StartFailed)
	}
	if !strings.Contains(revival.Lost, "Permission check failed") {
		t.Errorf("the loss lost the host's words: %q", revival.Lost)
	}
	after := boxEvents(t, db)
	for kind, want := range map[string]int{
		EventBoxDown: 1, EventBoxStart: 1, EventBoxUp: 0,
		EventBoxReplaced: 0, EventBoxLost: 1,
	} {
		if got := after[kind] - before[kind]; got != want {
			t.Errorf("%s was written %d times, want %d", kind, got, want)
		}
	}
}

func TestMintSetsOnbootAndTheFirewall(t *testing.T) {
	host, _, pool := newTestPool(t)
	box, err := pool.mintOne(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	vm := host.vm(box.VMID)
	if vm.onboot != "1" {
		t.Errorf("onboot = %q", vm.onboot)
	}
	if vm.net0 != templateNet0+",firewall=1" {
		t.Errorf("net0 = %q; the MAC and bridge must stay and firewall=1 be added", vm.net0)
	}
	for key, want := range map[string]string{
		"enable": "1", "dhcp": "1", "policy_in": "DROP", "policy_out": "DROP",
	} {
		if got := vm.firewall.Get(key); got != want {
			t.Errorf("firewall %s = %q, want %q", key, got, want)
		}
	}
	if len(vm.rules) != 2 {
		t.Fatalf("the box has %d rules: %v", len(vm.rules), vm.rules)
	}
	out, in := vm.rules[0], vm.rules[1]
	if out.Get("type") != "out" || out.Get("action") != "ACCEPT" || out.Get("proto") != "tcp" ||
		out.Get("dest") != "192.168.1.43" || out.Get("dport") != "3839" || out.Get("source") != "" {
		t.Errorf("the out rule is %v", out)
	}
	if in.Get("type") != "in" || in.Get("action") != "ACCEPT" || in.Get("proto") != "tcp" ||
		in.Get("source") != "192.168.1.43" || in.Get("dport") != "8080" || in.Get("dest") != "" {
		t.Errorf("the in rule is %v", in)
	}
	calls := strings.Join(host.calls, "\n")
	hardened := strings.Index(calls, "POST /nodes/proxmox/qemu/"+itoa(box.VMID)+"/firewall/rules")
	started := strings.Index(calls, "POST /nodes/proxmox/qemu/"+itoa(box.VMID)+"/status/start")
	if hardened < 0 || started < 0 || hardened > started {
		t.Errorf("the box was started before its firewall was set:\n%s", calls)
	}

	if err := pool.Client.Harden(context.Background(), box.VMID); err != nil {
		t.Fatal(err)
	}
	if again := host.vm(box.VMID); len(again.rules) != 2 || again.net0 != vm.net0 {
		t.Errorf("a second harden changed the box: %+v", again)
	}
}

func TestABoxWhoseFirewallCannotBeSetIsNotStarted(t *testing.T) {
	host, db, pool := newTestPool(t)
	host.refuse["PUT /nodes/proxmox/qemu/9300/firewall/options"] = fakeRefusal{
		status: http.StatusForbidden, message: "Permission check failed (/vms/9300, VM.Config.Network)"}
	if _, err := pool.mintOne(context.Background()); err == nil {
		t.Fatal("a box with no firewall was minted")
	}
	if host.saw("POST /nodes/proxmox/qemu/9300/status/start") {
		t.Error("a box with no firewall was started")
	}
	if host.has(9300) {
		t.Error("a box with no firewall was left on the host")
	}
	if live, _ := db.LiveBoxes(); len(live) != 0 {
		t.Errorf("the ledger holds %+v", live)
	}
}

func TestARearmHoldsOnlyWhileTheServerStartsTheBoxAndOnlyFromItsAddress(t *testing.T) {
	_, db, pool := newTestPool(t)
	box, err := pool.Lease(context.Background(), "t1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pool.Rearm(box.Name, box.Nonce, box.Address+":4000"); ok {
		t.Fatal("a box nobody is starting was handed a token")
	}
	pool.expect(box.Name)
	if _, ok := pool.Rearm(box.Name, box.Nonce, "192.168.1.200:4000"); ok {
		t.Fatal("a token went to an address the box never announced")
	}
	if _, ok := pool.Rearm(box.Name, "000000000000", box.Address+":4000"); ok {
		t.Fatal("a token went to the wrong nonce")
	}
	token, ok := pool.Rearm(box.Name, box.Nonce, box.Address+":4000")
	if !ok || token == "" {
		t.Fatal("the box being started was refused")
	}
	if held, _ := db.BoxExecToken(box.Name); held != token {
		t.Errorf("the server dials with %q, not the new token %q", held, token)
	}
	if _, ok := pool.Rearm(box.Name, box.Nonce, box.Address+":4000"); ok {
		t.Fatal("a second token went out for one start")
	}
}

func mustBoxes(t *testing.T, db *store.Store, state store.BoxState) []store.Box {
	t.Helper()
	boxes, err := db.BoxesIn(state)
	if err != nil {
		t.Fatal(err)
	}
	return boxes
}

func itoa(n int) string { return strconv.Itoa(n) }
