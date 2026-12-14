package browser

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const pdeathChild = "ERRATA_BROWSER_PDEATH_CHILD"

func TestWhatThisPackageStartsDiesWhenTheServerIsKilled(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("PDEATHSIG is Linux's")
	}
	sleeper, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep on this box")
	}
	if os.Getenv(pdeathChild) != "" {

		for i := 0; i < 4; i++ {
			cmd := exec.Command(sleeper, "120")
			if err := spawn(cmd); err != nil {
				t.Fatalf("nothing started: %v", err)
			}
			fmt.Printf("spawned %d\n", cmd.Process.Pid)
		}
		select {}
	}

	child := exec.Command(os.Args[0],
		"-test.run=TestWhatThisPackageStartsDiesWhenTheServerIsKilled", "-test.v")
	child.Env = append(os.Environ(), pdeathChild+"=1")
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	pids := []int{}
	lines := bufio.NewScanner(out)
	for len(pids) < 4 && lines.Scan() {
		text := strings.TrimSpace(lines.Text())
		if !strings.HasPrefix(text, "spawned ") {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimPrefix(text, "spawned "))
		if err != nil {
			t.Fatalf("the child said %q", text)
		}
		pids = append(pids, pid)
	}
	if len(pids) != 4 {
		_ = child.Process.Kill()
		t.Fatalf("the child started %d processes", len(pids))
	}

	if err := child.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()

	deadline := time.Now().Add(10 * time.Second)
	for _, pid := range pids {
		for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
		}
		if syscall.Kill(pid, 0) == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Errorf("pid %d outlived the server that started it", pid)
		}
	}
}
