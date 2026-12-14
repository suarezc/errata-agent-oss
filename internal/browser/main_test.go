package browser

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const envTestRoot = "ERRATA_BROWSER_TEST_ROOT"

const guardChild = "ERRATA_BROWSER_GUARD_CHILD"

func TestMain(m *testing.M) {
	if runtime.GOOS != "linux" {
		os.Exit(m.Run())
	}
	root, err := os.MkdirTemp("", fmt.Sprintf("errata-browser-%d-", os.Getpid()))
	if err != nil {
		fmt.Fprintln(os.Stderr, "no temp root for the browser tests:", err)
		os.Exit(1)
	}

	os.Setenv("TMPDIR", root)
	os.Setenv(envTestRoot, root)

	before := map[int]bool{}
	for _, found := range processesNaming(root) {
		before[found.pid] = true
	}
	code := m.Run()

	left := []process{}
	for _, found := range processesNaming(root) {
		if !before[found.pid] {
			left = append(left, found)
		}
	}
	for _, orphan := range left {
		fmt.Fprintf(os.Stderr, "outlived the tests · pid %d · %s · %s\n",
			orphan.pid, orphan.argv0, orphan.named)
		endByPid(orphan.pid)
	}
	os.RemoveAll(root)
	if len(left) > 0 {
		fmt.Fprintf(os.Stderr,
			"%d process(es) outlived internal/browser's tests: every session a "+
				"test opens is closed in a cleanup\n", len(left))
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

type process struct {
	pid   int
	argv0 string

	named string
}

func processesNaming(root string) []process {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	found := []process{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil {
			continue
		}
		environ, _ := os.ReadFile(filepath.Join("/proc", entry.Name(), "environ"))
		marker := []byte(root)
		if !bytes.Contains(cmdline, marker) && !bytes.Contains(environ, marker) {
			continue
		}
		argv := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
		found = append(found, process{
			pid: pid, argv0: filepath.Base(argv[0]), named: whatItIsOn(argv, root),
		})
	}
	return found
}

func whatItIsOn(argv []string, root string) string {
	for _, arg := range argv[1:] {
		if strings.HasPrefix(arg, "--user-data-dir=") {
			return arg
		}
		if strings.HasPrefix(arg, ":") && len(arg) > 1 {
			return "display " + arg
		}
	}
	for _, arg := range argv {
		if strings.Contains(arg, root) {
			return arg
		}
	}
	return "named " + root + " in its environment"
}

func endByPid(pid int) {
	syscall.Kill(pid, syscall.SIGTERM)
	for i := 0; i < 20; i++ {
		if !stillRunning(pid) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
}

func stillRunning(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return false
	}

	end := bytes.LastIndexByte(stat, ')')
	if end < 0 || end+2 >= len(stat) {
		return false
	}
	return stat[end+2] != 'Z'
}

var orphanLine = regexp.MustCompile(`outlived the tests · pid (\d+)`)

func TestTheGuardEndsWhatATestLeftRunning(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the guard reads /proc")
	}
	if os.Getenv(guardChild) != "" {

		sleeper, err := exec.LookPath("sleep")
		if err != nil {
			t.Skip("no sleep on this box")
		}
		left := filepath.Join(t.TempDir(), "left-running")
		if err := os.MkdirAll(left, 0o700); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(left, "sleep")
		if err := os.Symlink(sleeper, link); err != nil {
			t.Fatal(err)
		}
		held := exec.Command(link, "60")
		if err := held.Start(); err != nil {
			t.Fatalf("nothing to leave behind: %v", err)
		}
		// The guard knows a process by its command line, which names the link
		// only once the exec has happened.
		cmdline := filepath.Join("/proc", strconv.Itoa(held.Process.Pid), "cmdline")
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			if read, _ := os.ReadFile(cmdline); bytes.Contains(read, []byte(link)) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		t.Logf("left %d running on %s", held.Process.Pid, link)
		return
	}

	child := exec.Command(os.Args[0], "-test.run=TestTheGuardEndsWhatATestLeftRunning",
		"-test.v")
	child.Env = append(os.Environ(), guardChild+"=1")
	out, err := child.CombinedOutput()
	if err == nil {
		t.Fatalf("a run that leaked a process exited 0:\n%s", out)
	}
	if !bytes.Contains(out, []byte("--- PASS")) {
		t.Fatalf("the child's own test did not pass, so this proves nothing:\n%s", out)
	}
	match := orphanLine.FindSubmatch(out)
	if match == nil {
		t.Fatalf("the guard reported no orphan:\n%s", out)
	}
	pid, err := strconv.Atoi(string(match[1]))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("left-running")) {
		t.Fatalf("the guard did not say what the orphan was on:\n%s", out)
	}
	if stillRunning(pid) {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("the guard reported pid %d and left it running:\n%s", pid, out)
	}
}
