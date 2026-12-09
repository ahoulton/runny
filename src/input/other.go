//go:build !windows

package input

import (
	"os"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

type Action int

const (
	ActionEnter Action = iota
	ActionEsc
	ActionRestart
	ActionInterrupt
)

func WaitPromptKey(in *os.File, cancel <-chan struct{}) Action {
	fd := int(in.Fd())

	// Raw mode delivers single key presses (including Ctrl+C as byte 3)
	// immediately. If it fails, fall back to line-buffered reads.
	oldState, err := term.MakeRaw(fd)
	if err == nil {
		defer term.Restore(fd, oldState)
	}

	// Drop keys typed while the script ran, as FlushConsoleInputBuffer does on
	// Windows, so a stray Enter or R does not answer the prompt instantly.
	discardPending(in, fd, 0)

	var buf [1]byte
	for {
		if cancel != nil {
			select {
			case <-cancel:
				return ActionInterrupt
			default:
			}
		}

		// Poll with a timeout so the cancel channel can be observed even
		// while stdin has no pending input.
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, 50)
		if err != nil || n == 0 {
			continue
		}

		n, err = in.Read(buf[:])
		if err != nil || n == 0 {
			return ActionEsc
		}
		switch buf[0] {
		case '\r', '\n':
			return ActionEnter
		case 27:
			// Arrow, function and navigation keys arrive as an escape sequence
			// (ESC followed by more bytes within a few milliseconds); only a
			// lone ESC is the Esc key.
			if discardPending(in, fd, escSequenceTimeout) {
				continue
			}
			return ActionEsc
		case 3:
			return ActionInterrupt
		case 'r', 'R':
			return ActionRestart
		}
	}
}

// escSequenceTimeout is how long to wait after ESC for the rest of an escape
// sequence. Terminals send the whole sequence at once, so this only needs to
// cover scheduling and remote-session jitter.
const escSequenceTimeout = 30

// discardPending reads and discards input that arrives within timeoutMs, then
// keeps discarding until none is left. It reports whether anything was read.
func discardPending(in *os.File, fd int, timeoutMs int) bool {
	var buf [64]byte
	discarded := false
	for {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, timeoutMs)
		if err != nil || n == 0 || fds[0].Revents&unix.POLLIN == 0 {
			return discarded
		}
		if n, err := in.Read(buf[:]); err != nil || n == 0 {
			return discarded
		}
		discarded = true
		timeoutMs = 0
	}
}
