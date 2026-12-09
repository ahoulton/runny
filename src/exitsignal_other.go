//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// exitSignal reports the signal that terminated the process, if any.
func exitSignal(exitErr *exec.ExitError) (syscall.Signal, bool) {
	ws, ok := exitErr.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() {
		return 0, false
	}
	return ws.Signal(), true
}
