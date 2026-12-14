package boxes

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"errata-agent/internal/execd"
	"errata-agent/internal/testsite"
)

func TestTheBootScriptHoldsNothingButTheAddress(t *testing.T) {
	script := BootScript("http://192.168.1.43:3839/", Network{})
	if strings.Contains(script, ReadyMark) {
		t.Fatal("the address was never filled in")
	}
	if !strings.Contains(script, "http://192.168.1.43:3839"+ReadyPath) {
		t.Errorf("the script does not call %s:\n%s", ReadyPath, script)
	}

	for _, never := range []string{
		"ERRATA_AGENT_TOKEN", "KERNEL_API_KEY", "TWILIO_", "Authorization", "Bearer",
		"ERRATA_PVE_", "PVEAPIToken",
	} {
		if strings.Contains(script, never) {
			t.Errorf("the boot payload carries %q", never)
		}
	}

	if !strings.Contains(script, "hostname") {
		t.Error("the script does not read the hostname")
	}
}

func TestTheBootScriptTakesItsTokenFetchesTheBridgeAndServes(t *testing.T) {
	script := BootScript("http://192.168.1.43:3839", Network{})
	if strings.Contains(script, BridgeMark) {
		t.Fatal("the bridge address was never filled in")
	}
	for _, want := range []string{

		`"exec_token"`,
		"/run/errata-box.token",

		"http://192.168.1.43:3839" + BridgePath,
		"/usr/local/bin/errata",

		"exec-server",
		"--token-file",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("the boot script does not carry %q:\n%s", want, script)
		}
	}
	if !strings.Contains(script, "--port "+strconv.Itoa(execd.DefaultPort)) {
		t.Errorf("the script does not serve on port %d", execd.DefaultPort)
	}

	if !strings.Contains(script, "mkdir -p "+execd.Workspace) {
		t.Errorf("the script does not make %s", execd.Workspace)
	}
}

func TestTheBootScriptAnnouncesOncePerBoot(t *testing.T) {
	script := BootScript("http://192.168.1.43:3839", Network{})
	if !strings.Contains(script, `if [ ! -s "$token_file" ]; then`) {
		t.Errorf("the script announces itself on every restart:\n%s", script)
	}
}

func TestTheBootUnitRunsAfterCloudInitHasSetTheHostname(t *testing.T) {
	if !strings.Contains(BootUnit, "After=cloud-init.service") {
		t.Errorf("the unit could run before the hostname exists:\n%s", BootUnit)
	}

	if !strings.Contains(BootUnit, "Type=exec") || strings.Contains(BootUnit, "oneshot") {
		t.Errorf("the unit is not the daemon:\n%s", BootUnit)
	}
}

func TestAnExecTokenIsNotTheBootstrapCredential(t *testing.T) {
	first, err := NewExecToken()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewExecToken()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || len(first) != ExecTokenBytes*2 {
		t.Fatalf("exec tokens %q and %q", first, second)
	}
	nonce, err := NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(first, nonce) || len(first) == len(nonce) {
		t.Error("the exec token looks like the bootstrap credential")
	}
}

func TestANameIsABoxsIdentityAndItsCredentialAtOnce(t *testing.T) {
	name := DefaultNames.Name(9301, "abcdef012345")
	if name != "errata-box-9301-abcdef012345" {
		t.Fatalf("a box is called %q", name)
	}
	vmid, nonce, ok := DefaultNames.Split(name)
	if !ok || vmid != 9301 || nonce != "abcdef012345" {
		t.Fatalf("reading it back gave %d %q %v", vmid, nonce, ok)
	}

	for _, wrong := range []string{
		"", "errata-box-template", "errata-box-9301", "errata-box-100-abcdef012345",
		"errata-box-9999-abcdef012345", "somebody-elses-vm",
	} {
		if _, _, ok := DefaultNames.Split(wrong); ok {
			t.Errorf("%q was read as one of ours", wrong)
		}
	}
}

func TestANonceIsNotTheSameTwice(t *testing.T) {
	first, err := NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || len(first) != NonceBytes*2 {
		t.Fatalf("nonces %q and %q", first, second)
	}
}

func TestAServerWithNoSecretMintsNothing(t *testing.T) {
	t.Setenv(EnvTokenSecret, "")
	if _, minting, err := ConfigFromEnv(); minting || err != nil {
		t.Fatalf("a server with no token is minting: %v %v", minting, err)
	}

	t.Setenv(EnvTokenSecret, "s3cret")
	if _, _, err := ConfigFromEnv(); err == nil {
		t.Fatal("a token with no host was accepted")
	}
	t.Setenv(EnvURL, "https://192.168.1.42:8006")
	if _, _, err := ConfigFromEnv(); err == nil {
		t.Fatal("a host with nowhere to phone home was accepted")
	}
	t.Setenv(EnvHome, "http://errata.lan:3839")
	if _, _, err := ConfigFromEnv(); err == nil {
		t.Fatal("a server the box firewall cannot name by address was accepted")
	}
	t.Setenv(EnvHome, "http://192.168.1.43:3839")
	cfg, minting, err := ConfigFromEnv()
	if err != nil || !minting {
		t.Fatalf("the configured host: %v %v", minting, err)
	}
	if cfg.TokenID != "errata@pve!boxes" || cfg.Node != "proxmox" {
		t.Errorf("the defaults are %q and %q", cfg.TokenID, cfg.Node)
	}

	if cfg.Insecure {
		t.Error("verification is skipped by omission")
	}
}

func TestTheTemplateScriptInstallsWhatThisBuildRenders(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(testsite.RepoRoot(), "scripts", "pve", "box-template.sh"))
	if err != nil {
		t.Fatal(err)
	}
	_, body, found := strings.Cut(string(raw), "\tcat <<'READY'\n")
	body, _, closed := strings.Cut(body, "\nREADY\n")
	if !found || !closed {
		t.Fatal("box-template.sh has no boot script between cat <<'READY' and READY")
	}
	if body+"\n" != BootScript("http://192.168.1.43:3839", Network{}) {
		t.Error("box-template.sh does not install the boot script this build renders")
	}
}

func TestTheTemplateScriptFillsInItsAddressSettings(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip(err)
	}
	raw, err := os.ReadFile(filepath.Join(testsite.RepoRoot(), "scripts", "pve", "box-template.sh"))
	if err != nil {
		t.Fatal(err)
	}
	_, functions, found := strings.Cut(string(raw), "\nboot_script() {\n")
	functions, _, closed := strings.Cut(functions, "\nREADY\n}\n")
	if !found || !closed {
		t.Fatal("box-template.sh has no boot_script and boot_template")
	}
	functions = "boot_script() {\n" + functions + "\nREADY\n}\n"
	for _, settings := range []struct{ server, gateway, netServer string }{
		{"192.168.1.43", "10.99.0.1", "10.99.0.2"},
		{"192.168.7.5", "10.42.0.1", "10.42.0.9"},
	} {
		cmd := exec.Command("sh", "-c", functions+"boot_script")
		cmd.Env = []string{"PATH=/usr/bin:/bin", "SERVER=" + settings.server,
			"NET_GATEWAY=" + settings.gateway, "NET_SERVER=" + settings.netServer}
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		want := BootScript("http://"+settings.server+":3839",
			Network{Gateway: settings.gateway, Server: settings.netServer})
		if string(out) != want {
			t.Errorf("box-template.sh with %+v installs:\n%s", settings, out)
		}
	}
}

func TestTheRunbookPinsTheTemplateScriptItFetches(t *testing.T) {
	root := testsite.RepoRoot()
	script, err := os.ReadFile(filepath.Join(root, "scripts", "pve", "box-template.sh"))
	if err != nil {
		t.Fatal(err)
	}
	runbook, err := os.ReadFile(filepath.Join(root, "docs", "RUNBOOK.md"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(script)
	if want := "\nwant=" + hex.EncodeToString(sum[:]) + "\n"; !strings.Contains(string(runbook), want) {
		t.Errorf("docs/RUNBOOK.md does not pin box-template.sh at %s", want[6:len(want)-1])
	}
}

func TestTheHostBriefCarriesWhatThisBuildRenders(t *testing.T) {
	brief, err := os.ReadFile(filepath.Join(testsite.RepoRoot(), "scripts", "pve", "HOST-BRIEF-3.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(brief), BootUnit) {
		t.Error("HOST-BRIEF-3.md does not carry the boot unit this build renders")
	}
}
