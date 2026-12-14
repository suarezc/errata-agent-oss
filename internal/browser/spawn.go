package browser

import (
	"os/exec"
	"sync"
	"syscall"
)

type spawnRequest struct {
	cmd  *exec.Cmd
	done chan error
}

var spawns = make(chan spawnRequest)

var spawner = sync.OnceFunc(func() {
	go func() {

		lockThread()
		for request := range spawns {
			request.done <- request.cmd.Start()
		}
	}()
})

func spawn(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	dieWithParent(cmd.SysProcAttr)
	spawner()
	done := make(chan error, 1)
	spawns <- spawnRequest{cmd: cmd, done: done}
	return <-done
}
