# Runny

A terminal launcher for Python scripts. Runny scans a directory tree for `.py`/`.pyw` files, lets you pick one with an arrow-key menu and type-to-filter search, then runs it with the right interpreter (project `.venv` first, system Python as fallback).

Cross-platform: Windows, Linux, macOS.

## Download

Grab the binary for your platform from the [latest release](https://github.com/ahoulton/runny/releases/latest):

| Platform | Asset |
|---|---|
| Windows x64 | `runny_<version>_windows_amd64.exe` |
| Windows ARM64 | `runny_<version>_windows_arm64.exe` |
| Linux x64 | `runny_<version>_linux_amd64` |
| Linux ARM64 | `runny_<version>_linux_arm64` |
| macOS Intel | `runny_<version>_darwin_amd64` |
| macOS Apple Silicon | `runny_<version>_darwin_arm64` |

**Unix (Linux/macOS): the downloaded file is not executable.** Mark it before running:

```sh
chmod +x runny_<version>_linux_amd64
./runny_<version>_linux_amd64
```

macOS additionally quarantines downloaded files; if Gatekeeper blocks it, run `xattr -d com.apple.quarantine <file>`.

## Usage

Run the binary with no arguments to start the launcher.

| Key | Action |
|---|---|
| `↑` / `↓` | Move selection |
| `PgUp` / `PgDn` | Move selection a page at a time |
| `Home` / `End` | Jump to the first / last script |
| `Enter` | Run the selected script |
| `Tab` | Type arguments for the selected script, then `Enter` to run it with them (`Esc` goes back) |
| `F5` | Refresh — re-scan for scripts created or deleted while the menu is open (only available when auto_refresh is disabled) |
| type | Filter by the path shown in the list, so folder names match too (`/` and `\` are interchangeable on Windows) |
| `Backspace` | Delete a filter character |
| `Esc` | Clear the search, or exit if there is none |
| `Ctrl+C` | Exit |

Arguments typed after `Tab` are split on spaces; wrap an argument in single or double quotes to keep spaces in it (`--title "My report"`). Backslashes are kept as typed, so Windows paths need no escaping. An unclosed quote is reported and nothing runs, so wrap arguments containing an apostrophe in double quotes (`"don't"`). `R` at the post-run prompt restarts the script with the same arguments.

After a script finishes you get a prompt: `Enter` returns to the launcher, `R` restarts the script, `Esc` exits.

`.pyw` scripts run in the background (via `pythonw.exe` on Windows): `Enter` leaves the script running, `R` restarts it, and `Ctrl+C` at the prompt kills it. Background scripts still running when Runny exits are stopped.

Scripts run with their own folder as the working directory.

If no scripts are found, Runny asks you to pick a directory (native dialogue, or a text prompt when no GUI is available). Cancelling the dialogue exits. The choice is saved.

### Command line

```sh
runny                       # interactive launcher
runny path/to/script.py     # run one script directly, then offer to run it again (exits with an error if the file does not exist)
runny script.py a b         # anything after the script path is passed to the script
runny --register            # associate .py/.pyw with Runny (Windows only)
runny --unregister          # remove those associations (Windows only)
runny --version             # print the version (also -v)
runny --help                # show usage (also -h)
```

`--register` sets the association to pass extra arguments on as well. If you registered with Runny 1.1 or older, run `runny --register` again to pick that up.

## Configuration

`runny_config.json` is created the first time you pick a search directory. Every field is optional. Where it lives:

- By default it lives **next to the executable** (portable). A config already there is always used.
- Runny only uses your user config directory when it can't write next to the executable (for example in `Program Files` or `/usr/local/bin`): `%AppData%\runny\` on Windows, `$XDG_CONFIG_HOME/runny/` or `~/.config/runny/` on Linux, and `~/Library/Application Support/runny/` on macOS.
- A config already in the user config directory (for example from Runny 1.2.0 or 1.2.1) keeps being used. If configs exist in both places, the one next to the executable wins; move or delete the other to switch.
- If no user config directory can be found, the executable's directory is used.

```json
{
    "search_directory": "C:/Users/me/scripts",
    "excluded_dirs": [".venv", "venv", "env", ".env", "Lib", "lib", "site-packages", "__pycache__", ".git", "node_modules", ".tox", ".mypy_cache", ".pytest_cache"],
    "included_extensions": [".py", ".pyw"],
    "venv_dir": [".venv", "venv"],
    "python_executable": "",
    "auto_refresh": true
}
```

| Field | Meaning |
|---|---|
| `search_directory` | Root directory scanned for scripts (can be a string or a list of directories). |
| `excluded_dirs` | Directories skipped during discovery: bare names match at any depth, paths such as `redirect/core` match relative to `search_directory`; absolute and drive-qualified paths are ignored. Replaces the built-in list entirely; matching is case-insensitive. |
| `included_extensions` | Extensions discovered (`.py`/`.pyw` by default). |
| `venv_dir` | Virtual environment directory name searched for when resolving Python, or a list of names tried in order (default `[".venv", "venv"]`). |
| `python_executable` | When set, used verbatim for every script and disables venv/system detection. If it points at a `.bat`/`.cmd` shim (e.g. pyenv-win), script arguments go through `cmd.exe`, so characters such as `&`, `|` and `^` in them are interpreted. |
| `auto_refresh` | Automatically refresh the script list in the background (default true). When true, manual F5 refresh is removed; when false, background auto-refresh is disabled and F5 manual refresh is used. |

The defaults for `excluded_dirs` and `venv_dir` only apply when the key is absent. Configs created by earlier versions already contain explicit values (`"venv_dir": ".venv"` and the old exclusion list), so they keep them; change `venv_dir` to `[".venv", "venv"]` or add `node_modules`, `.tox`, `.mypy_cache` or `.pytest_cache` yourself if you want the new behaviour.

If the file is not valid JSON (for example a trailing comma), Runny prints a warning, runs with the default settings, and never overwrites the file, so fix it by hand to get your settings back.

Interpreter resolution walks upward from the script's directory (up to the executable's directory) looking for each `venv_dir` entry in turn, then falls back to `python3` (Linux/macOS). On Windows the fallback is, in order: `python.exe` (`pythonw.exe` for `.pyw`) on `PATH`, unless it is the Microsoft Store alias in `%LOCALAPPDATA%\Microsoft\WindowsApps`; the Python 3 interpreter the `py` launcher reports (run directly, using its `pythonw.exe` for `.pyw`); then plain `python.exe`/`pythonw.exe`.

## Build from source

Requires Go 1.27.5 or newer.

```sh
go build -o runny ./src          # ./runny.exe on Windows
go test ./tests
```

Cross-compilation (from any OS):

```sh
GOOS=linux   GOARCH=amd64 CGO_ENABLED=0 go build -o runny_linux_amd64       ./src
GOOS=linux   GOARCH=arm64 CGO_ENABLED=0 go build -o runny_linux_arm64       ./src
GOOS=darwin  GOARCH=amd64 CGO_ENABLED=0 go build -o runny_darwin_amd64      ./src
GOOS=darwin  GOARCH=arm64 CGO_ENABLED=0 go build -o runny_darwin_arm64      ./src
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o runny_windows_amd64.exe ./src
GOOS=windows GOARCH=arm64 CGO_ENABLED=0 go build -o runny_windows_arm64.exe ./src
```

Pushing a `v*` tag triggers `.github/workflows/release.yml`, which verifies, cross-builds all six targets, and publishes them as release assets.

Note: Runny draws its menu inline, below your existing terminal output, and erases it when a script starts. It works with pipes: with `cmd | runny` or `runny | tee log` the menu and prompts use the controlling terminal while the script gets the piped stdin/stdout. With no terminal at all (IDE consoles, CI), it falls back to a numbered menu read line by line from stdin: enter a number to run, text to search, or a blank line to exit; at the post-run prompt, a blank line returns, `r` restarts and `q` exits.
