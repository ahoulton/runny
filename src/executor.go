package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"

	"runny/src/core"
	"runny/src/input"
)

func runScript(ui *uiIO, script, appExeDir, promptText string, cfg core.Config) input.Action {
	filename := filepath.Base(script)
	ext := strings.ToLower(filepath.Ext(script))
	isPyw := ext == ".pyw"

	usePythonW := isPyw && runtime.GOOS == "windows"

	pythonExe := core.FindPythonForScript(script, appExeDir, usePythonW, cfg)

	ui.setTitle("Runny (" + filename + ")")

	if isPyw {
		return runBackground(ui, pythonExe, script, filename, promptText)
	}
	return runForeground(ui, pythonExe, script, filename, promptText)
}

func runForeground(ui *uiIO, pythonExe, script, filename, promptText string) input.Action {
	cmd := exec.Command(pythonExe, script)
	cmd.Dir = filepath.Dir(script)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Ignore SIGINT in the parent so Ctrl+C passes through to the child
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT)

	err := cmd.Start()
	if err != nil {
		fmt.Fprintf(ui.out, "Failed to start %s: %v\n", filename, err)
	} else if err = cmd.Wait(); err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			exitCode := exitErr.ExitCode()
			sig, signalled := exitSignal(exitErr)
			// SIGINT on Unix, 0xC000013A on Windows (STATUS_CONTROL_C_EXIT)
			if (signalled && sig == syscall.SIGINT) || (runtime.GOOS == "windows" && exitCode == 3221225786) {
				fmt.Fprintf(ui.out, "%s interrupted by user.\n", filename)
			} else {
				if signalled {
					// Shell convention, e.g. 137 for SIGKILL.
					exitCode = 128 + int(sig)
				}
				fmt.Fprintf(ui.out, "%s exited with an error code: %d\n", filename, exitCode)
			}
		}
	}

	signal.Stop(sigCh)
	signal.Reset(syscall.SIGINT)

	fmt.Fprintln(ui.out)
	fmt.Fprintln(ui.out, promptText)

	return ui.waitPrompt(nil)
}

// sigInterrupt converts a SIGINT notification channel into a cancel channel
// for waitPromptKey: the returned channel is closed when Ctrl+C is pressed.
// Call the returned stop func once the prompt finishes so the goroutine exits.
func sigInterrupt(sigCh <-chan os.Signal) (cancel <-chan struct{}, stop func()) {
	c := make(chan struct{})
	done := make(chan struct{})
	go func() {
		select {
		case <-sigCh:
			close(c)
		case <-done:
		}
	}()
	return c, func() { close(done) }
}

// background tracks the .pyw scripts that are still running so they can be
// stopped when Runny exits. On Windows the job object would kill them anyway;
// on Unix nothing else does on a normal exit.
var background = struct {
	sync.Mutex
	procs map[*os.Process]struct{}
}{procs: make(map[*os.Process]struct{})}

// stopBackground kills every background script that is still running.
func stopBackground() {
	background.Lock()
	defer background.Unlock()
	for p := range background.procs {
		_ = p.Kill()
	}
}

// runBackground starts a .pyw script as a managed background process.
// The script stays a child of Runny: pressing Ctrl+C or R at the prompt kills
// it, and it is killed when Runny exits.
func runBackground(ui *uiIO, pythonExe, script, filename, promptText string) input.Action {
	cmd := exec.Command(pythonExe, script)
	cmd.Dir = filepath.Dir(script)
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.Stdin = nil

	err := cmd.Start()
	if err != nil {
		fmt.Fprintf(ui.out, "Failed to start %s: %v\n", filename, err)
		return ui.waitPrompt(nil)
	}

	background.Lock()
	background.procs[cmd.Process] = struct{}{}
	background.Unlock()

	// Reap the child process in a goroutine to prevent zombies on Unix
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		background.Lock()
		delete(background.procs, cmd.Process)
		background.Unlock()
		close(exited)
	}()
	fmt.Fprintf(ui.out, "%s started as a background task.\n", filename)

	// Catch Ctrl+C. On Windows it arrives as a console control event rather
	// than console input, so route it through a cancel channel that
	// waitPromptKey can observe. Enter/Esc leave the script running.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT)
	cancel, stop := sigInterrupt(sigCh)
	action := ui.waitPrompt(cancel)
	stop()
	signal.Stop(sigCh)
	signal.Reset(syscall.SIGINT)

	if action == input.ActionRestart {
		// Restart replaces the running copy rather than adding another one.
		killAndWait(cmd.Process, exited)
		return action
	}
	if action != input.ActionInterrupt {
		return action
	}

	// Ctrl+C: kill the managed script, then show the same prompt as a
	// foreground .py (Enter returns, R restarts, Esc exits).
	killAndWait(cmd.Process, exited)
	fmt.Fprintln(ui.out)
	fmt.Fprintln(ui.out, promptText)
	return ui.waitPrompt(nil)
}

// killAndWait kills p and waits until it has been reaped (exited is closed),
// so a restarted script never overlaps the copy it replaces. If the kill
// itself fails for any reason other than the process having already exited,
// it returns without waiting rather than risk blocking forever.
func killAndWait(p *os.Process, exited <-chan struct{}) {
	if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return
	}
	<-exited
}
