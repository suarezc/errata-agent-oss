//go:build !linux

package embed

import (
	"runtime"
	"syscall"
)

func dieWithParent(*syscall.SysProcAttr) {}

func lockThread() { runtime.LockOSThread() }
