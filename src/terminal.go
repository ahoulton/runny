package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/term"

	"runny/src/input"
)

// uiIO is where Runny draws its own interface (menu, prompts, status lines).
// Scripts always inherit os.Stdin/os.Stdout/os.Stderr, so piped data reaches them.
type uiIO struct {
	in, out     *os.File
	interactive bool       // false = line mode (no terminal at all)
	lines       lineReader // used only in line mode
}

func isTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

func openUI() *uiIO {
	u := &uiIO{in: os.Stdin, out: os.Stdout}
	switch {
	case isTerminal(os.Stdin) && isTerminal(os.Stdout):
		u.interactive = true
	// Only probe the controlling terminal when some handle is attached to one:
	// with every handle redirected (IDE runners, CI) opening it could grab a
	// hidden console on Windows.
	case isTerminal(os.Stdin) || isTerminal(os.Stdout) || isTerminal(os.Stderr):
		if in, out, err := tea.OpenTTY(); err == nil {
			u.in, u.out, u.interactive = in, out, true
		}
	}
	u.lines = lineReader{in: u.in}
	return u
}

func (u *uiIO) setTitle(title string) {
	if !u.interactive {
		return
	}
	_, _ = fmt.Fprintf(u.out, "\033]0;%s\007", title)
}

func (u *uiIO) waitPrompt(cancel <-chan struct{}) input.Action {
	if u.interactive {
		return input.WaitPromptKey(u.in, cancel)
	}
	return u.lines.prompt(cancel)
}
