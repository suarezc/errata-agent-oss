//go:build linux

package embed

import (
	"runtime"
	"syscall"
)

func dieWithParent(attr *syscall.SysProcAttr) { attr.Pdeathsig = syscall.SIGKILL }

func lockThread() { runtime.LockOSThread() }
