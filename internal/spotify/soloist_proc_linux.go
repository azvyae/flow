//go:build linux

package spotify

import (
	"runtime"
	"syscall"
)

// setParentDeathSignal makes the kernel stop Soloist if Swara dies without
// cleaning up (a crash, or SIGKILL), so no player is left behind.
func setParentDeathSignal(attr *syscall.SysProcAttr) {
	attr.Pdeathsig = syscall.SIGTERM
}

// lockChildThread pins the calling goroutine to its thread. The parent
// death signal is tied to the thread that started the child, not to the
// process: if that thread ended first, Soloist would be stopped while Swara
// is still running. The goroutine that starts Soloist therefore keeps its
// thread until Soloist has exited.
func lockChildThread() (unlock func()) {
	runtime.LockOSThread()
	return runtime.UnlockOSThread
}
