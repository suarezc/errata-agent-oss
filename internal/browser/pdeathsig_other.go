//go:build !linux

package browser

import (
	"runtime"
	"syscall"
)

func dieWithParent(*syscall.SysProcAttr) {}

func lockThread() { runtime.LockOSThread() }
