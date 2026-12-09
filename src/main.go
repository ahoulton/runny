package main

import (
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

const defaultPrompt = "Press Enter to return to the launcher, R to restart, or Esc to exit..."
const directRunPrompt = "Press Enter to run again, R to restart, or Esc to exit..."

const usageText = `Usage:
  runny                    interactive launcher
  runny path/to/script.py  run one script directly, then offer to run it again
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

	// Contain all spawned scripts in a job object so they cannot outlive Runny
	job.Init()

	exe, err := os.Executable()
	if err != nil {
		_, err := fmt.Fprintf(os.Stderr, "Failed to determine executable path: %v\n", err)
		if err != nil {
			return
		}
		os.Exit(1)
	}
	exeDir = filepath.Dir(exe)

	ui := openUI()

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--register", "-register":
			if err := register.Register(); err != nil {
				_, err := fmt.Fprintf(os.Stderr, "Failed to register file associations: %v\n", err)
				if err != nil {
					return
				}
				os.Exit(1)
			}
			fmt.Println("Successfully registered Runny for .py and .pyw files.")
			return
		case "--unregister", "-unregister":
			if err := register.Unregister(); err != nil {
				_, err := fmt.Fprintf(os.Stderr, "Failed to unregister file associations: %v\n", err)
				if err != nil {
					return
				}
				os.Exit(1)
			}
			fmt.Println("Successfully unregistered Runny.")
			return
		}

		// Direct-run mode
		script, err := filepath.Abs(os.Args[1])
		if err == nil {
			if info, err := os.Stat(script); err == nil && !info.IsDir() {
				cfg := core.LoadConfig(exeDir)
				for {
					action := runScript(ui, script, exeDir, directRunPrompt, cfg)
					if action == input.ActionEnter || action == input.ActionRestart {
						continue
					}
					break
				}
				return
			}
		}
	}

	mainLoop(ui)
}

// mainLoop runs the interactive script launcher loop.
func mainLoop(ui *uiIO) {
	cfg := core.LoadConfig(exeDir)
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

			core.SaveSearchDirectory(exeDir, newDir)
			searchRoots = core.SearchPaths{newDir}
			continue
		}

		selected, ok := chooseScript(ui, scripts, searchRoots, cfg)
		if !ok {
			fmt.Fprintln(ui.out, "Exiting launcher.")
			return
		}

		for {
			action := runScript(ui, selected, exeDir, defaultPrompt, cfg)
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
