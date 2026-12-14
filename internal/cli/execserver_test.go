package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheExecServerRefusesToRunWithNoToken(t *testing.T) {
	t.Setenv(execTokenVar, "")
	var out, errOut strings.Builder
	if code := Main([]string{ExecServerCommand}, &out, &errOut); code != exitUsage {
		t.Fatalf("a daemon with no token exited %d", code)
	}
	if !strings.Contains(errOut.String(), execTokenVar) {
		t.Errorf("it did not say how to give it one: %q", errOut.String())
	}

	empty := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(empty, []byte("  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := Main([]string{ExecServerCommand, "--token-file", empty}, &out, &errOut); code != exitUsage {
		t.Fatalf("a daemon with an empty token file exited %d", code)
	}
}

func TestTheExecServerTakesItsTokenFromTheFileTheBootUnitWrote(t *testing.T) {
	file := filepath.Join(t.TempDir(), "errata-box.token")
	if err := os.WriteFile(file, []byte("e0e0e0e0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	token, err := execToken(file)
	if err != nil || token != "e0e0e0e0" {
		t.Fatalf("the token is %q (%v)", token, err)
	}

	t.Setenv(execTokenVar, "from-the-environment")
	token, err = execToken("")
	if err != nil || token != "from-the-environment" {
		t.Fatalf("the token is %q (%v)", token, err)
	}
}

func TestTheDaemonIsNotInTheContractsAModelReads(t *testing.T) {
	var out, errOut strings.Builder
	if code := Main([]string{"--help"}, &out, &errOut); code != exitOK {
		t.Fatalf("the root help exited %d", code)
	}
	if strings.Contains(out.String(), ExecServerCommand) {
		t.Errorf("the root help offers the daemon:\n%s", out.String())
	}
	for _, fam := range families() {
		if fam.name == ExecServerCommand {
			t.Error("the daemon is a family")
		}
	}
}

func TestTheDaemonSaysWhatItIsWhenAsked(t *testing.T) {
	var out, errOut strings.Builder
	if code := Main([]string{ExecServerCommand, "--help"}, &out, &errOut); code != exitOK {
		t.Fatalf("its help exited %d: %s", code, errOut.String())
	}
	for _, want := range []string{"--token-file", "--port", "exec token"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("its help does not mention %q:\n%s", want, out.String())
		}
	}
}
