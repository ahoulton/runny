//go:build !windows

package job

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// Init sets up process containment on Unix platforms.
// It traps SIGTERM and SIGHUP to ensure the process group is killed on exit.
func Init() {
	pgid, err := syscall.Getpgid(0)
	if err != nil || pgid != os.Getpid() {
		// Setpgid moves Runny out of the terminal's foreground group when it is
		// not the group leader (e.g. `cmd | runny`), and a background group
		// reading the TTY is stopped by SIGTTIN, so take the foreground back.
		tty, ttyErr := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		wasForeground := false
		if ttyErr == nil {
			defer tty.Close()
			fg, err := unix.IoctlGetInt(int(tty.Fd()), unix.TIOCGPGRP)
			wasForeground = err == nil && fg == pgid
		}
		if err := syscall.Setpgid(0, 0); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to enable child process containment: %v\n", err)
			return
		}
		if wasForeground {
			signal.Ignore(syscall.SIGTTOU)
			_ = unix.IoctlSetPointerInt(int(tty.Fd()), unix.TIOCSPGRP, os.Getpid())
			signal.Reset(syscall.SIGTTOU)
		}
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-sigCh
		_ = syscall.Kill(-os.Getpid(), syscall.SIGKILL)
	}()
}
