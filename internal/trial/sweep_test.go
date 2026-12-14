package trial_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSweepKeepsTheRecordAndDropsTheBrowserProfiles(t *testing.T) {
	onLinux(t)
	root := t.TempDir()
	closed := lane(t, root, "closed")
	running := lane(t, root, "running")
	orphaned := lane(t, root, "orphaned")

	hold(t, exec.Command("bash", "-c", "sleep 60; :", running), nil)

	xvfb := filepath.Join(t.TempDir(), "Xvfb")
	copyBinary(t, "/bin/bash", xvfb)
	hold(t, exec.Command(xvfb, "-c", "read -t 60 held"),
		[]string{"ERRATA_AGENT_DATA=" + orphaned})

	out := sweep(t, root)
	for _, want := range []string{closed, running, orphaned} {
		if !strings.Contains(out, want) {
			t.Fatalf("no line for %s in:\n%s", want, out)
		}
	}
	if !strings.Contains(out, running+" · live (") {
		t.Fatalf("the running lane was not called live:\n%s", out)
	}
	if !strings.Contains(out, orphaned+" · orphan") {
		t.Fatalf("the orphaned browser was not called one:\n%s", out)
	}

	for _, dir := range []string{closed, running, orphaned} {
		for _, kept := range []string{"errata-agent.db", "results.json", "server.log"} {
			if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
				t.Fatalf("%s lost %s: %v", dir, kept, err)
			}
		}
	}

	for _, dir := range []string{closed, orphaned} {
		if _, err := os.Stat(filepath.Join(dir, "browsers")); !os.IsNotExist(err) {
			t.Fatalf("%s kept its browser profiles (%v)", dir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(running, "browsers")); err != nil {
		t.Fatalf("the live lane's profiles were swept under it: %v", err)
	}
}

func TestSweepRemovesNothingOnADryRun(t *testing.T) {
	onLinux(t)
	root := t.TempDir()
	closed := lane(t, root, "closed")
	if out := sweep(t, root, "--dry-run"); !strings.Contains(out, "would be") {
		t.Fatalf("a dry run did not say so:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(closed, "browsers")); err != nil {
		t.Fatalf("a dry run removed the profiles: %v", err)
	}
}

func onLinux(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the sweep reads /proc")
	}
}

func lane(t *testing.T, root, name string) string {
	t.Helper()
	data := filepath.Join(root, name, "data")
	profile := filepath.Join(data, "browsers", "profiles", "agent")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(profile, "Cache"), strings.Repeat("x", 4096))
	for _, kept := range []string{"errata-agent.db", "results.json", "server.log"} {
		write(t, filepath.Join(data, kept), name)
	}
	return data
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func copyBinary(t *testing.T, from, to string) {
	t.Helper()
	body, err := os.ReadFile(from)
	if err != nil {
		t.Skipf("no %s on this box: %v", from, err)
	}
	if err := os.WriteFile(to, body, 0o700); err != nil {
		t.Fatal(err)
	}
}

func hold(t *testing.T, cmd *exec.Cmd, env []string) {
	t.Helper()
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close() })
	if err := cmd.Start(); err != nil {
		t.Fatalf("%v: %v", cmd.Args, err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	time.Sleep(200 * time.Millisecond)
}

func sweep(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("../../scripts/sweep.sh", args...)
	cmd.Env = append(os.Environ(), "SWEEP_ROOT="+root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sweep: %v\n%s", err, out)
	}
	return string(out)
}
