//go:build linux

package browser

import (
	"runtime"
	"syscall"
)

func dieWithParent(attr *syscall.SysProcAttr) { attr.Pdeathsig = syscall.SIGTERM }

func lockThread() { runtime.LockOSThread() }
