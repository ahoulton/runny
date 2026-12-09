package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// FindPythonForScript returns the command (interpreter plus any leading
// arguments) used to run script. If the config specifies an explicit
// python_executable, it is returned verbatim and no detection happens.
// Otherwise it walks upwards from the script's directory to exeDir looking
// for the configured venv directory, and falls back to SystemPythonCommand.
func FindPythonForScript(script, appExeDir string, usePythonW bool, cfg Config) []string {
	// Explicit interpreter override from the config takes precedence.
	if cfg.PythonExecutable != "" {
		return []string{cfg.PythonExecutable}
	}

	scriptDir := filepath.Dir(script)
	currentDir := scriptDir

	normExeDir, _ := filepath.Abs(appExeDir)

	for {
		var venvPython string
		if runtime.GOOS == "windows" {
			if usePythonW {
				venvPython = filepath.Join(currentDir, cfg.VenvDir, "Scripts", "pythonw.exe")
			} else {
				venvPython = filepath.Join(currentDir, cfg.VenvDir, "Scripts", "python.exe")
			}
		} else {
			venvPython = filepath.Join(currentDir, cfg.VenvDir, "bin", "python3")
		}

		if info, err := os.Stat(venvPython); err == nil && !info.IsDir() {
			return []string{venvPython}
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

	return SystemPythonCommand(runtime.GOOS, usePythonW, exec.LookPath)
}

// SystemPythonCommand returns the interpreter command used when no venv or
// override applies. On Windows the py launcher (pyw for windowed scripts) is
// preferred when lookPath finds it, because a bare python.exe is often the
// Microsoft Store stub that opens the Store instead of running anything. The
// explicit -3 also stops the launcher acting on shebang lines.
func SystemPythonCommand(goos string, usePythonW bool, lookPath func(string) (string, error)) []string {
	if goos != "windows" {
		return []string{"python3"}
	}
	launcher, fallback := "py", "python.exe"
	if usePythonW {
		launcher, fallback = "pyw", "pythonw.exe"
	}
	if path, err := lookPath(launcher); err == nil && path != "" {
		return []string{path, "-3"}
	}
	return []string{fallback}
}
