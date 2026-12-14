package boxes

import (
	"context"
	"strings"
	"testing"
)

var boxNet = Network{Bridge: "vmbr1", Gateway: "10.99.0.1", Server: "10.99.0.2"}

func TestAVMIDNamesTheSameAddressEveryTime(t *testing.T) {
	for vmid, want := range map[int]string{
		9300: "10.99.36.84/16",
		9404: "10.99.36.188/16",
		9399: "10.99.36.183/16",
		100:  "10.99.0.100/16",
	} {
		for range 2 {
			got, err := boxNet.Address(vmid)
			if err != nil || got != want {
				t.Errorf("VMID %d has %q (%v), not %s", vmid, got, err, want)
			}
		}
	}
	for _, vmid := range []int{0, 1, 2, 0xffff, 70000} {
		if got, err := boxNet.Address(vmid); err == nil {
			t.Errorf("VMID %d was given %s", vmid, got)
		}
	}
}

func TestAServerOnTheBoxNetworkTakesItsSettingsFromTheEnvironment(t *testing.T) {
	t.Setenv(EnvTokenSecret, "s3cret")
	t.Setenv(EnvURL, "https://192.168.1.42:8006")
	t.Setenv(EnvHome, "http://192.168.1.43:3839")

	cfg, _, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Net.Fixed() || cfg.Home != "http://192.168.1.43:3839" {
		t.Fatalf("a server with no network set has %+v and %s", cfg.Net, cfg.Home)
	}
	t.Setenv(EnvNet, "dhcp")
	if cfg, _, err = ConfigFromEnv(); err != nil || cfg.Net.Fixed() {
		t.Fatalf("dhcp gave %+v (%v)", cfg.Net, err)
	}

	t.Setenv(EnvNet, "fixed")
	cfg, _, err = ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Net != boxNet || cfg.Home != "http://10.99.0.2:3839" {
		t.Fatalf("fixed with the defaults gave %+v and %s", cfg.Net, cfg.Home)
	}

	t.Setenv(EnvHome, "http://192.168.1.43:4105")
	t.Setenv(EnvNetBridge, "vmbr7")
	t.Setenv(EnvNetGateway, "10.42.0.1")
	t.Setenv(EnvNetServer, "10.42.0.9")
	cfg, _, err = ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Net != (Network{Bridge: "vmbr7", Gateway: "10.42.0.1", Server: "10.42.0.9"}) ||
		cfg.Home != "http://10.42.0.9:4105" {
		t.Fatalf("fixed with settings gave %+v and %s", cfg.Net, cfg.Home)
	}
}

func TestBoxNetworkSettingsThatCannotWorkAreRefused(t *testing.T) {
	for _, bad := range []map[string]string{
		{EnvNet: "static"},
		{EnvNet: "fixed", EnvNetGateway: "gateway.lan"},
		{EnvNet: "fixed", EnvNetServer: "fd00::2"},
		{EnvNet: "fixed", EnvNetServer: "10.98.0.2"},
		{EnvNet: "fixed", EnvNetServer: "10.99.0.1"},
		{EnvNet: "fixed", EnvNetBridge: "vmbr1,firewall=0"},
	} {
		for _, name := range []string{EnvNet, EnvNetBridge, EnvNetGateway, EnvNetServer} {
			t.Setenv(name, bad[name])
		}
		if network, err := NetworkFromEnv(); err == nil {
			t.Errorf("%v was taken as %+v", bad, network)
		}
	}
}

func TestABoxMintedOnTheBoxNetworkIsPutOnItsBridgeAtItsAddress(t *testing.T) {
	for _, lane := range []struct {
		names Names
		home  string
		vmid  int
		want  string
		port  string
	}{
		{DefaultNames, "http://10.99.0.2:3839", 9300, "ip=10.99.36.84/16,gw=10.99.0.1", "3839"},
		{gateLane, "http://10.99.0.2:4105", 9404, "ip=10.99.36.188/16,gw=10.99.0.1", "4105"},
	} {
		host, db, pool := newTestPool(t)
		pool.Client.Config.Names = lane.names
		pool.Client.Config.Home = lane.home
		pool.Client.Config.Net = boxNet
		host.onStart = func(vmid int, name string) {
			if _, nonce, ok := lane.names.Split(name); ok {
				_, _, _ = db.BoxReady(name, nonce, "10.99.36.84")
			}
		}
		box, err := pool.mintOne(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if box.VMID != lane.vmid {
			t.Fatalf("minted %d, not %d", box.VMID, lane.vmid)
		}
		vm := host.vm(box.VMID)
		if vm.ipconfig != lane.want {
			t.Errorf("%d has ipconfig0 %q, not %q", box.VMID, vm.ipconfig, lane.want)
		}
		if vm.net0 != "virtio=BC:24:11:00:00:01,bridge=vmbr1,firewall=1" {
			t.Errorf("%d has net0 %q", box.VMID, vm.net0)
		}
		for _, rule := range vm.rules {
			peer := rule.Get("dest") + rule.Get("source")
			if peer != "10.99.0.2" {
				t.Errorf("%d has a %s rule for %q, not the server's bridge address", box.VMID,
					rule.Get("type"), peer)
			}
		}
		if out := firewallPort(vm.rules, "out"); out != lane.port {
			t.Errorf("%d may reach its server on %q, not %s", box.VMID, out, lane.port)
		}

		// A second write on the same box changes nothing.
		calls := len(host.calls)
		if err := pool.Client.Place(context.Background(), box.VMID); err != nil {
			t.Fatal(err)
		}
		for _, call := range host.calls[calls:] {
			if strings.HasPrefix(call, "PUT ") {
				t.Errorf("a second Place wrote %s", call)
			}
		}
	}
}

func TestABoxOnDHCPKeepsTheTemplatesNetwork(t *testing.T) {
	host, _, pool := newTestPool(t)
	box, err := pool.mintOne(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	vm := host.vm(box.VMID)
	if vm.ipconfig != "" || vm.net0 != templateNet0+",firewall=1" {
		t.Errorf("a DHCP box has ipconfig0 %q and net0 %q", vm.ipconfig, vm.net0)
	}
	if form := host.form("PUT /nodes/proxmox/qemu/" + itoa(box.VMID) + "/config"); form.Has("ipconfig0") {
		t.Errorf("a DHCP box was written %v", form)
	}
}
