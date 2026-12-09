//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// exitSignal reports the signal that terminated the process. Windows has no
// signal exit status; Ctrl+C is detected by its exit code in runForeground.
func exitSignal(*exec.ExitError) (syscall.Signal, bool) {
	return 0, false
}
