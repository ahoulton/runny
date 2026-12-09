package core

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// FindPythonForScript returns the interpreter used to run script. If the
// config specifies an explicit python_executable, it is returned verbatim and
// no detection happens. Otherwise it walks upwards from the script's directory
// to exeDir, trying each configured venv directory in order at every level,
// and falls back to SystemPython.
func FindPythonForScript(script, appExeDir string, usePythonW bool, cfg Config) string {
	// Explicit interpreter override from the config takes precedence.
	if cfg.PythonExecutable != "" {
		return cfg.PythonExecutable
	}

	scriptDir := filepath.Dir(script)
	currentDir := scriptDir

	normExeDir, _ := filepath.Abs(appExeDir)

	for {
		for _, venvDir := range cfg.VenvDir {
			var venvPython string
			if runtime.GOOS == "windows" {
				if usePythonW {
					venvPython = filepath.Join(currentDir, venvDir, "Scripts", "pythonw.exe")
				} else {
					venvPython = filepath.Join(currentDir, venvDir, "Scripts", "python.exe")
				}
			} else {
				venvPython = filepath.Join(currentDir, venvDir, "bin", "python3")
			}

			if isFile(venvPython) {
				return venvPython
			}
		}

		normCurrent, _ := filepath.Abs(currentDir)
		if strings.EqualFold(normCurrent, normExeDir) {
			break
		}

		parent := filepath.Dir(currentDir)
		if parent == currentDir {
			break
		}
		currentDir = parent
	}

	return SystemPython(runtime.GOOS, usePythonW, DefaultSystemEnv())
}

// SystemEnv is what SystemPython needs from the machine, so tests can
// substitute fakes.
type SystemEnv struct {
	LookPath     func(file string) (string, error)
	LocalAppData string
	// ProbeLauncher asks the py launcher at path for the interpreter it would
	// run (sys.executable).
	ProbeLauncher func(path string) (string, error)
	IsFile        func(path string) bool
}

// DefaultSystemEnv returns the real SystemEnv for this machine.
func DefaultSystemEnv() SystemEnv {
	return SystemEnv{
		LookPath:      exec.LookPath,
		LocalAppData:  os.Getenv("LOCALAPPDATA"),
		ProbeLauncher: probeLauncher,
		IsFile:        isFile,
	}
}

// SystemPython returns the interpreter used when no venv or override applies:
// python3 outside Windows. On Windows, in order:
//  1. python.exe (pythonw.exe for windowed scripts) found on PATH, unless it
//     is under %LOCALAPPDATA%\Microsoft\WindowsApps, where it is usually the
//     Store stub that opens the Store instead of running anything. This keeps
//     an activated venv, conda, pyenv-win or Scoop Python in charge.
//  2. The interpreter the py launcher reports for -3, run directly rather than
//     through the launcher so Runny's process is the script itself (killing it
//     on R or Ctrl+C really stops the script). For windowed scripts the
//     pythonw.exe beside it is used when present.
//  3. Bare python.exe / pythonw.exe, as before.
func SystemPython(goos string, usePythonW bool, env SystemEnv) string {
	if goos != "windows" {
		return "python3"
	}
	name := "python.exe"
	if usePythonW {
		name = "pythonw.exe"
	}

	if path, err := env.LookPath(name); err == nil && path != "" && !isStoreAlias(path, env.LocalAppData) {
		return path
	}

	if launcher, err := env.LookPath("py"); err == nil && launcher != "" {
		if exe, err := env.ProbeLauncher(launcher); err == nil && filepath.IsAbs(exe) && env.IsFile(exe) {
			if usePythonW {
				if w := filepath.Join(filepath.Dir(exe), "pythonw.exe"); env.IsFile(w) {
					return w
				}
			}
			return exe
		}
	}

	return name
}

// isStoreAlias reports whether path is inside the WindowsApps directory that
// holds Microsoft Store app execution aliases. With LOCALAPPDATA unset nothing
// is treated as an alias.
func isStoreAlias(path, localAppData string) bool {
	if localAppData == "" {
		return false
	}
	aliasDir := strings.ToLower(filepath.Clean(filepath.Join(localAppData, "Microsoft", "WindowsApps")))
	dir := strings.ToLower(filepath.Clean(filepath.Dir(path)))
	return dir == aliasDir || strings.HasPrefix(dir, aliasDir+string(filepath.Separator))
}

// probeLauncher runs the py launcher once to find the Python 3 interpreter it
// would use. Stdin is closed and the call is bounded so a launcher that wants
// to prompt (e.g. to install a runtime) cannot hang Runny: the timeout kills
// py.exe, and WaitDelay then closes the pipes even if the Python it started
// still holds them. The path is written as UTF-8 bytes because a pipe on
// Windows otherwise gets the ANSI code page, mangling non-ASCII user folders.
func probeLauncher(launcher string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, launcher, "-3", "-c", "import sys; sys.stdout.buffer.write((sys.executable or '').encode('utf-8'))")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
