package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"runny/src/core"
	"runny/src/input"
	"runny/src/job"
	"runny/src/register"
)

var exeDir string

// configDir holds runny_config.json (see core.ConfigDir).
var configDir string

const defaultPrompt = "Press Enter to return to the launcher, R to restart, or Esc to exit..."
const directRunPrompt = "Press Enter to run again, R to restart, or Esc to exit..."

const usageText = `Usage:
  runny                    interactive launcher
  runny path/to/script.py [args...]
                           run one script directly (passing any arguments
                           on to it), then offer to run it again
  runny --register         associate .py/.pyw with Runny (Windows only)
  runny --unregister       remove those associations (Windows only)
  runny --version, -v      print the version and exit
  runny --help, -h         show this help and exit
`

func main() {
	// Handled before job.Init and openUI so these never touch the terminal or process group.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version", "-version", "-v":
			fmt.Printf("Runny %s\n", version)
			return
		case "--help", "-help", "-h":
			fmt.Print(usageText)
			return
		}
	}

	exit(run())
}

// exit is the only way Runny ends: it stops any background scripts still
// running before exiting, which os.Exit alone (skipping defers) would not do.
func exit(code int) {
	stopBackground()
	os.Exit(code)
}

func run() int {
	// Contain all spawned scripts in a job object so they cannot outlive Runny
	job.Init()

	exe, err := os.Executable()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Failed to determine executable path: %v\n", err)
		return 1
	}
	exeDir = filepath.Dir(exe)
	configDir = core.ConfigDir(exeDir)

	ui := openUI()

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--register", "-register":
			if err := register.Register(); err != nil {
				_, _ = fmt.Fprintf(os.Stderr, "Failed to register file associations: %v\n", err)
				return 1
			}
			fmt.Println("Successfully registered Runny for .py and .pyw files.")
			return 0
		case "--unregister", "-unregister":
			if err := register.Unregister(); err != nil {
				_, _ = fmt.Fprintf(os.Stderr, "Failed to unregister file associations: %v\n", err)
				return 1
			}
			fmt.Println("Successfully unregistered Runny.")
			return 0
		}

		// Direct-run mode
		script, err := filepath.Abs(os.Args[1])
		if err == nil {
			var info os.FileInfo
			if info, err = os.Stat(script); err == nil && info.IsDir() {
				err = errors.New("is a directory")
			}
		}
		if err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "Failed to start %s: %v\n", os.Args[1], err)
			return 1
		}

		// Everything after the script path is passed through to it.
		args := os.Args[2:]
		cfg := loadConfig()
		for {
			action := runScript(ui, script, args, exeDir, directRunPrompt, cfg)
			if action == input.ActionEnter || action == input.ActionRestart {
				continue
			}
			return 0
		}
	}

	mainLoop(ui)
	return 0
}

// loadConfig loads the config, warning once if the file is unreadable or
// malformed (defaults are used and the file is left untouched).
func loadConfig() core.Config {
	cfg, err := core.LoadConfig(configDir)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Using default settings: %v\n", err)
	}
	return cfg
}

// mainLoop runs the interactive script launcher loop.
func mainLoop(ui *uiIO) {
	cfg := loadConfig()
	searchRoots := cfg.SearchDirectory
	if len(searchRoots) == 0 {
		searchRoots = core.SearchPaths{exeDir}
	}

	for {
		scripts := core.FindAllScripts(searchRoots, cfg)

		if len(scripts) == 0 {
			fmt.Fprintf(ui.out, "No Python scripts found in:\n  %s\n\nPlease select a directory to search.\n", strings.Join(searchRoots, "\n  "))

			newDir := core.PickDirectory(ui.in, ui.out)
			if newDir == "" {
				fmt.Fprintln(ui.out, "Exiting launcher.")
				return
			}

			if err := core.SaveSearchDirectory(configDir, newDir); err != nil {
				_, _ = fmt.Fprintf(os.Stderr, "Failed to save search directory: %v\n", err)
			}
			searchRoots = core.SearchPaths{newDir}
			continue
		}

		selected, args, ok := chooseScript(ui, scripts, searchRoots, cfg)
		if !ok {
			fmt.Fprintln(ui.out, "Exiting launcher.")
			return
		}

		for {
			action := runScript(ui, selected, args, exeDir, defaultPrompt, cfg)
			if action == input.ActionRestart {
				continue
			}
			if action == input.ActionEnter {
				break
			}
			fmt.Fprintln(ui.out, "Exiting launcher.")
			return
		}
	}
}
