package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/ncruces/zenity"
)

// SearchPaths represents one or more directories to search for scripts.
// In JSON, it can be unmarshalled from either a single string or an array of strings.
type SearchPaths []string

// UnmarshalJSON unmarshals either a JSON string or a JSON array of strings into SearchPaths,
// preserving path values as written.
func (s *SearchPaths) UnmarshalJSON(data []byte) error {
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		if single == "" {
			*s = nil
		} else {
			*s = SearchPaths{single}
		}
		return nil
	}

	var list []string
	if err := json.Unmarshal(data, &list); err == nil {
		var paths SearchPaths
		for _, item := range list {
			if item != "" {
				paths = append(paths, item)
			}
		}
		*s = paths
		return nil
	}

	return fmt.Errorf("search_directory must be a string or list of strings")
}

// MarshalJSON marshals SearchPaths as a single string if there is at most one path,
// or as an array of strings if there are multiple paths.
func (s SearchPaths) MarshalJSON() ([]byte, error) {
	if len(s) == 0 {
		return json.Marshal("")
	}
	if len(s) == 1 {
		return json.Marshal(s[0])
	}
	return json.Marshal([]string(s))
}

// VenvDirs is the venv_dir option: one directory name or a list of them. Like
// SearchPaths it accepts a JSON string or array and writes a single entry back
// as a plain string, so configs from before lists were allowed stay unchanged.
type VenvDirs []string

// UnmarshalJSON accepts a JSON string or array of strings; empty entries are dropped.
func (v *VenvDirs) UnmarshalJSON(data []byte) error {
	var paths SearchPaths
	if err := paths.UnmarshalJSON(data); err != nil {
		return fmt.Errorf("venv_dir must be a string or list of strings")
	}
	*v = VenvDirs(paths)
	return nil
}

// MarshalJSON writes a single entry as a string and several as an array.
func (v VenvDirs) MarshalJSON() ([]byte, error) {
	return SearchPaths(v).MarshalJSON()
}

// Config represents the persistent configuration for Runny.
type Config struct {
	SearchDirectory    SearchPaths `json:"search_directory"`
	ExcludedDirs       []string    `json:"excluded_dirs"` // names at any depth, or paths relative to SearchDirectory
	IncludedExtensions []string    `json:"included_extensions"`
	VenvDir            VenvDirs    `json:"venv_dir"`
	PythonExecutable   string      `json:"python_executable"`
	AutoRefresh        *bool       `json:"auto_refresh"`
}

// DefaultExcludedDirs returns the built-in directory names skipped during
// script discovery, used when excluded_dirs is absent from the config file.
func DefaultExcludedDirs() []string {
	return []string{
		".venv",
		"venv",
		"env",
		".env",
		"Lib",
		"lib",
		"site-packages",
		"__pycache__",
		".git",
		"node_modules",
		".tox",
		".mypy_cache",
		".pytest_cache",
	}
}

// DefaultIncludedExtensions returns the script file extensions Runny
// discovers, used when included_extensions is absent or invalid.
func DefaultIncludedExtensions() []string {
	return []string{".py", ".pyw"}
}

// DefaultVenvDirs returns the virtual environment directory names searched
// for, in order, while resolving the Python interpreter.
func DefaultVenvDirs() VenvDirs {
	return VenvDirs{".venv", "venv"}
}

// DefaultAutoRefresh is whether the script list is automatically refreshed in the background.
const DefaultAutoRefresh = true

// applyDefaults fills in defaults for any option fields that are absent
// from the config file, keeping old config files working unchanged.
func (c *Config) applyDefaults() {
	if c.ExcludedDirs == nil {
		c.ExcludedDirs = DefaultExcludedDirs()
	}
	if len(c.IncludedExtensions) == 0 {
		c.IncludedExtensions = DefaultIncludedExtensions()
	}
	if len(c.VenvDir) == 0 {
		c.VenvDir = DefaultVenvDirs()
	}
	if c.AutoRefresh == nil {
		v := DefaultAutoRefresh
		c.AutoRefresh = &v
	}
	// PythonExecutable intentionally has no default: an empty value means
	// auto-detect the interpreter (venv walk, then system Python).
}

// LoadConfig reads the config file and returns it with defaults applied for
// any missing option. If the on-disk file lacks one of the newer options, the
// completed set of options is written back to the file so the user can see
// and edit them. The saved search_directory value is preserved verbatim —
// even when it points to a directory that no longer exists (it is only
// dropped at load time, not erased from disk).
//
// If the file exists but cannot be read or parsed, LoadConfig returns the
// built-in defaults together with a non-nil error and never writes to the
// file, so a typo cannot wipe the user's settings.
func LoadConfig(dir string) (Config, error) {
	cfg, needsUpgrade, err := readConfig(dir)
	if err != nil {
		cfg = Config{}
		cfg.applyDefaults()
		return cfg, err
	}

	// Remember the on-disk search_directory so the upgrade write-back below,
	// and nothing else, loses it when the directory is temporarily missing.
	savedSearch := slices.Clone(cfg.SearchDirectory)

	// Convert forward slashes back to OS-specific path and validate that
	// directories still exist; otherwise drop them in memory (the launcher will
	// prompt for one if none remain).
	var validDirs SearchPaths
	for _, p := range cfg.SearchDirectory {
		nativePath := filepath.FromSlash(p)
		if nativePath != "" {
			info, err := os.Stat(nativePath)
			if err == nil && info.IsDir() {
				validDirs = append(validDirs, nativePath)
			}
		}
	}
	cfg.SearchDirectory = validDirs
	if needsUpgrade {
		upgraded := cfg
		upgraded.SearchDirectory = savedSearch
		// Best-effort: a failed upgrade is retried on the next launch.
		_ = SaveConfig(dir, upgraded)
	}

	return cfg, nil
}

// readConfig parses the config file with defaults applied, leaving
// search_directory exactly as written. needsUpgrade reports whether an existing
// file lacks any of the newer option keys. A missing file is not an error;
// an unreadable or malformed one is, and the caller must not write the file
// back in that case.
func readConfig(dir string) (cfg Config, needsUpgrade bool, err error) {
	configPath := filepath.Join(dir, configFileName)

	data, err := os.ReadFile(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		cfg.applyDefaults()
		return cfg, false, nil
	}
	if err != nil {
		return Config{}, false, fmt.Errorf("cannot read %s: %w", configPath, err)
	}

	// Editors such as older Windows Notepad prefix UTF-8 files with a BOM,
	// which encoding/json rejects.
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))

	// An empty file holds no settings to lose, so treat it as "{}".
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("{}")
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return Config{}, false, fmt.Errorf("cannot parse %s: %w", configPath, err)
	}
	if raw == nil {
		return Config{}, false, fmt.Errorf("cannot parse %s: top-level value must be a JSON object", configPath)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, false, fmt.Errorf("cannot parse %s: %w", configPath, err)
	}

	// Auto-upgrade: an old config (or any config missing an option) gets the
	// newer option keys added with their defaults, once, in LoadConfig.
	_, hasPythonExe := raw["python_executable"]
	_, hasAutoRefresh := raw["auto_refresh"]
	needsUpgrade = cfg.ExcludedDirs == nil || len(cfg.IncludedExtensions) == 0 || len(cfg.VenvDir) == 0 || !hasPythonExe || !hasAutoRefresh
	cfg.applyDefaults()
	return cfg, needsUpgrade, nil
}

// ConfigDir returns the directory that holds runny_config.json. Portable is
// the default: the config lives next to the executable, and the per-user
// config directory (os.UserConfigDir()/runny) is only used when Runny cannot
// write next to the executable (e.g. /usr/local/bin or Program Files). In
// order:
//  1. A config that already exists next to the executable (every install from
//     before 1.2.0, and any portable install).
//  2. A config that already exists in the user config directory (created by
//     1.2.0/1.2.1, or by an earlier run where the exe directory was read-only).
//  3. No config anywhere yet: the executable's directory if a file can be
//     created there, otherwise the user config directory.
//
// If the user config directory cannot be determined, the executable's
// directory is used.
func ConfigDir(exeDir string) string {
	// Anything other than "does not exist" (including a permission error)
	// counts as existing, so its error is reported instead of silently
	// switching away from the portable config.
	if exists(filepath.Join(exeDir, configFileName)) {
		return exeDir
	}
	userDir, err := userConfigDir()
	if err != nil || !filepath.IsAbs(userDir) {
		return exeDir
	}
	userDir = filepath.Join(userDir, "runny")
	// Unlike the exe side, only a config that is definitely there counts: an
	// unreadable user config dir (e.g. a root-owned ~/.config) must not stop
	// a writable exe dir from being used.
	if _, err := os.Stat(filepath.Join(userDir, configFileName)); err == nil {
		return userDir
	}
	if dirWritable(exeDir) {
		return exeDir
	}
	return userDir
}

// userConfigDir is os.UserConfigDir (%AppData% on Windows,
// ~/Library/Application Support on macOS, $XDG_CONFIG_HOME or ~/.config on
// other Unix systems), except that a relative $XDG_CONFIG_HOME is ignored in
// favour of ~/.config, as the XDG Base Directory spec requires, rather than
// being an error.
func userConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		switch runtime.GOOS {
		case "windows", "darwin", "ios", "plan9":
		default:
			if home := os.Getenv("HOME"); filepath.IsAbs(home) {
				return filepath.Join(home, ".config"), nil
			}
		}
	}
	return dir, err
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// dirWritable reports whether a file can be created in dir, by creating and
// removing a temporary one. Permission bits alone are not enough: Windows ACLs
// (e.g. Program Files) and read-only mounts are only found out by trying.
func dirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".runny-write-test-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// SaveConfig writes the configuration to the config file, preserving any
// user options (search_directory, excluded_dirs, ...) rather than erasing
// them with a fresh struct. dir is created if it does not exist yet.
func SaveConfig(dir string, cfg Config) error {
	data, err := json.MarshalIndent(cfg, "", "    ")
	if err != nil {
		return err
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	return writeFileAtomic(filepath.Join(dir, configFileName), data)
}

// writeFileAtomic replaces path with data via a temporary file in the same
// directory and a rename, so a full disk or a crash mid-write leaves either the
// old file or the new one, never a truncated file (which would load as {} and
// lose the user's settings). A symlinked config is followed so the link
// survives, and an existing file keeps its permissions. A read-only existing
// file is refused, as a plain write would be, rather than silently replaced.
// The one case that still writes in place is an existing writable file in a
// directory where no temporary file can be created.
func writeFileAtomic(path string, data []byte) error {
	mode := fs.FileMode(0644)
	exists := false
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&fs.ModeSymlink != 0 {
			if path, err = filepath.EvalSymlinks(path); err != nil {
				return err
			}
			if info, err = os.Stat(path); err != nil {
				return err
			}
		}
		if !info.Mode().IsRegular() {
			return &fs.PathError{Op: "write", Path: path, Err: errors.New("not a regular file")}
		}
		mode = info.Mode().Perm()
		if mode&0200 == 0 {
			return &fs.PathError{Op: "write", Path: path, Err: fs.ErrPermission}
		}
		exists = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*.tmp")
	if errors.Is(err, fs.ErrPermission) && exists {
		// A writable config in a read-only directory (e.g. pre-created by an
		// admin beside a system-wide install) cannot be replaced by rename, so
		// fall back to writing it in place, as Runny always did.
		return os.WriteFile(path, data, mode)
	}
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		// CreateTemp uses 0600; match the file being replaced (or 0644).
		err = os.Chmod(tmpPath, mode)
	}
	if err == nil {
		err = os.Rename(tmpPath, path)
	}
	if err != nil {
		_ = os.Remove(tmpPath)
	}
	return err
}

// SaveSearchDirectory updates only the search directory in the config file,
// keeping all other user options exactly as they currently are on disk.
func SaveSearchDirectory(dir, searchDir string) error {
	return SaveSearchDirectories(dir, []string{searchDir})
}

// SaveSearchDirectories updates the search directories in the config file,
// keeping all other user options exactly as they currently are on disk. If the
// existing file cannot be read or parsed it is left untouched and the error is
// returned, rather than replacing the user's settings with defaults.
func SaveSearchDirectories(dir string, searchDirs []string) error {
	// Load the on-disk config so custom options survive the save.
	cfg, _, err := readConfig(dir)
	if err != nil {
		return err
	}

	var paths SearchPaths
	for _, searchDir := range searchDirs {
		paths = append(paths, filepath.ToSlash(searchDir))
	}
	cfg.SearchDirectory = paths

	return SaveConfig(dir, cfg)
}

// PickDirectory opens a native directory picker dialogue.
// Returns the selected directory path or an empty string if cancelled.
func PickDirectory(in io.Reader, out io.Writer) string {
	dir, err := zenity.SelectFile(
		zenity.Directory(),
		zenity.Title("Select Python Script Directory"),
	)
	if err == nil && dir != "" {
		return dir
	}
	if errors.Is(err, zenity.ErrCanceled) {
		return ""
	}

	// Fall back to a text prompt on all platforms if the dialogue is unavailable
	fmt.Fprint(out, "Enter directory path to search for scripts (blank to cancel): ")
	line, _ := ReadLine(in)
	line = strings.TrimSpace(line)

	if line == "" {
		return ""
	}

	absPath, err := filepath.Abs(line)
	if err != nil {
		return ""
	}

	info, err := os.Stat(absPath)
	if err != nil || !info.IsDir() {
		fmt.Fprintln(out, "Invalid directory path.")
		return ""
	}

	return absPath
}

// ReadLine reads one line from r a byte at a time so nothing past the newline
// is consumed: when r is a piped stdin, the remainder belongs to the next script.
func ReadLine(r io.Reader) (string, error) {
	var line []byte
	var buf [1]byte
	for {
		n, err := r.Read(buf[:])
		if n > 0 {
			if buf[0] == '\n' {
				break
			}
			line = append(line, buf[0])
		}
		if err != nil {
			if len(line) == 0 {
				return "", err
			}
			break
		}
	}
	if l := len(line); l > 0 && line[l-1] == '\r' {
		line = line[:l-1]
	}
	return string(line), nil
}
