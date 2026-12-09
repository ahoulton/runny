// Package tests contains the formal test suite that Runny must always pass
// (run with `go test ./tests`). It exercises the exported behaviour of the
// src/core package: configuration loading/defaults/auto-upgrade/saving.
package tests

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"runny/src/core"
)

// writeConfigFile is a helper that writes a config file with slash-normalised
// values for use in a test.
func writeConfigFile(t *testing.T, dir string, content string) string {
	t.Helper()
	configPath := filepath.Join(dir, "runny_config.json")
	if err := os.WriteFile(configPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return configPath
}

// mustParseConfig parses an on-disk config file into a core.Config.
func mustParseConfig(t *testing.T, path string) core.Config {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg core.Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("config file is not valid JSON (%v):\n%s", err, data)
	}
	return cfg
}

// TestDefaultsAppliedWhenConfigMissing checks that loading with no config
// file at all yields the built-in defaults in memory (and creates nothing).
func TestDefaultsAppliedWhenConfigMissing(t *testing.T) {
	dir := t.TempDir()

	cfg, _ := core.LoadConfig(dir)

	if len(cfg.SearchDirectory) != 0 {
		t.Fatalf("SearchDirectory = %v, want empty", cfg.SearchDirectory)
	}
	if !slices.Equal(cfg.VenvDir, core.DefaultVenvDirs()) {
		t.Fatalf("VenvDir = %q, want %q", cfg.VenvDir, core.DefaultVenvDirs())
	}
	if len(cfg.ExcludedDirs) != len(core.DefaultExcludedDirs()) {
		t.Fatalf("ExcludedDirs = %v, want built-in defaults", cfg.ExcludedDirs)
	}
	if len(cfg.IncludedExtensions) != len(core.DefaultIncludedExtensions()) {
		t.Fatalf("IncludedExtensions = %v, want built-in defaults", cfg.IncludedExtensions)
	}
	if cfg.PythonExecutable != "" {
		t.Fatalf("PythonExecutable = %q, want empty (auto-detect)", cfg.PythonExecutable)
	}
	if cfg.AutoRefresh == nil || !*cfg.AutoRefresh {
		t.Fatalf("AutoRefresh = %v, want true", cfg.AutoRefresh)
	}

	if _, err := os.Stat(filepath.Join(dir, "runny_config.json")); !os.IsNotExist(err) {
		t.Fatalf("LoadConfig must not create a config file when none exists")
	}
}

// TestOldConfigAutoUpgradesOnDisk checks that a pre-2026 config file
// (search_directory only) gains the newer option keys with defaults the
// first time it is loaded, and is left alone on subsequent loads.
func TestOldConfigAutoUpgradesOnDisk(t *testing.T) {
	dir := t.TempDir()
	scriptDir := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(scriptDir, 0755); err != nil {
		t.Fatal(err)
	}
	configPath := writeConfigFile(t, dir,
		`{"search_directory": "`+filepath.ToSlash(scriptDir)+`"}`)

	cfg, _ := core.LoadConfig(dir)

	if !slices.Equal(cfg.VenvDir, core.DefaultVenvDirs()) || len(cfg.IncludedExtensions) == 0 || len(cfg.ExcludedDirs) == 0 || cfg.AutoRefresh == nil || !*cfg.AutoRefresh {
		t.Fatalf("defaults not applied in memory: %+v", cfg)
	}
	if len(cfg.SearchDirectory) != 1 || cfg.SearchDirectory[0] != scriptDir {
		t.Fatalf("SearchDirectory = %v, want [%q]", cfg.SearchDirectory, scriptDir)
	}

	disk := mustParseConfig(t, configPath)
	if len(disk.SearchDirectory) != 1 || disk.SearchDirectory[0] != filepath.ToSlash(scriptDir) {
		t.Fatalf("upgrade must preserve search_directory on disk, got %v", disk.SearchDirectory)
	}
	if !slices.Equal(disk.VenvDir, core.DefaultVenvDirs()) || len(disk.ExcludedDirs) == 0 || len(disk.IncludedExtensions) == 0 || disk.AutoRefresh == nil || !*disk.AutoRefresh {
		t.Fatalf("config file not upgraded with defaults:\n%s", mustReadAll(t, configPath))
	}

	infoBefore, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)

	before := mustReadAll(t, configPath)
	_, _ = core.LoadConfig(dir)
	if after := mustReadAll(t, configPath); before != after {
		t.Fatalf("config rewritten despite all options present:\n%s\n===\n%s", before, after)
	}
	infoAfter, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !infoBefore.ModTime().Equal(infoAfter.ModTime()) {
		t.Fatalf("config file was rewritten on disk during second load: modtime changed from %v to %v",
			infoBefore.ModTime(), infoAfter.ModTime())
	}
}

// TestUpgradePreservesMissingSearchDir checks the unavailable-drive/USB
// scenario: an on-disk search_directory that points at a directory that no
// longer keeps existing on disk, even though LoadConfig reports it as empty.
func TestUpgradePreservesMissingSearchDir(t *testing.T) {
	dir := t.TempDir()
	goneDir := filepath.Join(dir, "usb-gone")
	configPath := writeConfigFile(t, dir,
		`{"search_directory": "`+filepath.ToSlash(goneDir)+`"}`)

	cfg, _ := core.LoadConfig(dir)

	if len(cfg.SearchDirectory) != 0 {
		t.Fatalf("SearchDirectory = %v, want empty for a missing directory", cfg.SearchDirectory)
	}

	disk := mustParseConfig(t, configPath)
	if len(disk.SearchDirectory) != 1 || disk.SearchDirectory[0] != filepath.ToSlash(goneDir) {
		t.Fatalf("upgrade must not erase an unavailable search_directory, got %v", disk.SearchDirectory)
	}
	if len(disk.ExcludedDirs) == 0 || !slices.Equal(disk.VenvDir, core.DefaultVenvDirs()) {
		t.Fatalf("upgrade options missing:\n%s", mustReadAll(t, configPath))
	}
}

// TestExclusionListFullReplacement checks that a config-supplied excluded_dirs
// replaces the built-in list entirely: custom names are skipped, and previously
// default-excluded names (env, lib) are discovered again.
func TestExclusionListFullReplacement(t *testing.T) {
	dir := t.TempDir()
	scriptDir := filepath.Join(dir, "scripts")
	for _, name := range []string{"node_modules", "lib", "env", "ns", ".git"} {
		if err := os.MkdirAll(filepath.Join(scriptDir, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{
		"top.py",
		"ns/in_ns.py",
		"node_modules/in_nm.py",
		"lib/in_lib.py",
		"env/in_env.py",
		".git/hidden.py",
	} {
		if err := os.WriteFile(filepath.Join(scriptDir, filepath.FromSlash(p)), []byte(""), 0644); err != nil {
			t.Fatal(err)
		}
	}

	cfg, _ := core.LoadConfig(dir) // defaults
	cfg.ExcludedDirs = []string{"node_modules", ".git"}
	cfg.SearchDirectory = core.SearchPaths{scriptDir}

	have := map[string]bool{}
	for _, s := range core.FindScripts(scriptDir, cfg) {
		rel, err := filepath.Rel(scriptDir, s)
		if err != nil {
			t.Fatal(err)
		}
		have[filepath.ToSlash(rel)] = true
	}

	for _, must := range []string{"top.py", "ns/in_ns.py", "lib/in_lib.py", "env/in_env.py"} {
		if !have[must] {
			t.Errorf("%s missing: full replacement must re-include previously-default skipped dirs (have %v)", must, have)
		}
	}
	for _, banned := range []string{"node_modules/in_nm.py", ".git/hidden.py"} {
		if have[banned] {
			t.Errorf("%s must stay excluded by the replacement list (have %v)", banned, have)
		}
	}
}

// TestExcludedDirsCaseInsensitive checks that directory-name exclusion matches
// case-insensitively on every platform.
func TestExcludedDirsCaseInsensitive(t *testing.T) {
	dir := t.TempDir()
	scriptDir := filepath.Join(dir, "scripts")
	for _, name := range []string{"Build", "logs"} {
		if err := os.MkdirAll(filepath.Join(scriptDir, name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(scriptDir, name, "x.py"), []byte(""), 0644); err != nil {
			t.Fatal(err)
		}
	}

	cfg, _ := core.LoadConfig(dir)
	cfg.SearchDirectory = core.SearchPaths{scriptDir}
	cfg.ExcludedDirs = []string{"BUILD", "Logs"}

	if got := core.FindScripts(scriptDir, cfg); len(got) != 0 {
		t.Fatalf("case-insensitive exclusion failed, found: %v", got)
	}
}

// TestExcludedDirsRelativePath checks that an excluded_dirs entry containing a
// separator is matched against the directory's path relative to the scan root:
// it skips that subtree (and only that one), while bare names keep matching at
// any depth.
func TestExcludedDirsRelativePath(t *testing.T) {
	dir := t.TempDir()
	scriptDir := filepath.Join(dir, "scripts")
	for _, p := range []string{
		"redirect/core",
		"redirect/core/child",
		"redirect/other",
		"other/core",
		"other/node_modules",
	} {
		if err := os.MkdirAll(filepath.Join(scriptDir, filepath.FromSlash(p)), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{
		"top.py",
		"redirect/core/in_core.py",
		"redirect/core/child/in_child.py",
		"redirect/other/in_other.py",
		"other/core/in_other_core.py",
		"other/node_modules/in_nm.py",
	} {
		if err := os.WriteFile(filepath.Join(scriptDir, filepath.FromSlash(p)), []byte(""), 0644); err != nil {
			t.Fatal(err)
		}
	}

	writeConfigFile(t, dir,
		`{"search_directory": "`+filepath.ToSlash(scriptDir)+`",`+
			`"excluded_dirs": ["redirect/core", "node_modules"]}`)
	cfg, _ := core.LoadConfig(dir)

	have := map[string]bool{}
	for _, s := range core.FindScripts(scriptDir, cfg) {
		rel, err := filepath.Rel(scriptDir, s)
		if err != nil {
			t.Fatal(err)
		}
		have[filepath.ToSlash(rel)] = true
	}

	for _, must := range []string{
		"top.py",
		"redirect/other/in_other.py",
		"other/core/in_other_core.py",
	} {
		if !have[must] {
			t.Errorf("%s missing: a relative path entry must not exclude same-named dirs elsewhere (have %v)", must, have)
		}
	}
	for _, banned := range []string{
		"redirect/core/in_core.py",
		"redirect/core/child/in_child.py",
		"other/node_modules/in_nm.py",
	} {
		if have[banned] {
			t.Errorf("%s must stay excluded (have %v)", banned, have)
		}
	}
}

// TestExcludedDirsRelativePathNormalised checks that path entries accept
// either separator, a leading "./", a trailing separator, and mixed case.
func TestExcludedDirsRelativePathNormalised(t *testing.T) {
	dir := t.TempDir()
	scriptDir := filepath.Join(dir, "scripts")
	for _, p := range []string{"Redirect/Core", "Redirect/Keep", "Other/Core"} {
		if err := os.MkdirAll(filepath.Join(scriptDir, filepath.FromSlash(p)), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{
		"Redirect/Core/in_core.py",
		"Redirect/Keep/in_keep.py",
		"Other/Core/in_other_core.py",
	} {
		if err := os.WriteFile(filepath.Join(scriptDir, filepath.FromSlash(p)), []byte(""), 0644); err != nil {
			t.Fatal(err)
		}
	}

	cfg, _ := core.LoadConfig(dir)
	cfg.SearchDirectory = core.SearchPaths{scriptDir}
	cfg.ExcludedDirs = []string{`.\Redirect\CORE\`}

	have := map[string]bool{}
	for _, s := range core.FindScripts(scriptDir, cfg) {
		rel, err := filepath.Rel(scriptDir, s)
		if err != nil {
			t.Fatal(err)
		}
		have[filepath.ToSlash(rel)] = true
	}

	if have["Redirect/Core/in_core.py"] {
		t.Errorf("normalised path entry did not exclude Redirect/Core (have %v)", have)
	}
	for _, must := range []string{"Redirect/Keep/in_keep.py", "Other/Core/in_other_core.py"} {
		if !have[must] {
			t.Errorf("%s missing: path entry must match only its relative path (have %v)", must, have)
		}
	}
}

// discoversScript reports whether FindScripts finds script when scanning
// scriptDir with the given excluded_dirs. It goes through LoadConfig so the
// config path (defaults, normalisation) is exercised, not just FindScripts.
func discoversScript(t *testing.T, configDir, scriptDir, script string, excluded []string) bool {
	t.Helper()
	cfg, _ := core.LoadConfig(configDir)
	cfg.SearchDirectory = core.SearchPaths{scriptDir}
	cfg.ExcludedDirs = excluded
	for _, s := range core.FindScripts(scriptDir, cfg) {
		if filepath.Clean(s) == filepath.Clean(script) {
			return true
		}
	}
	return false
}

// TestExcludedDirsAbsolutePathIgnored checks that absolute path entries are
// dropped rather than re-anchored to the scan root: "/redirect/core" (POSIX),
// `\redirect\core` (Windows) and drive-qualified "D:/redirect/core" must not
// exclude scripts/redirect/core, while the relative form of the same path
// still does.
func TestExcludedDirsAbsolutePathIgnored(t *testing.T) {
	dir := t.TempDir()
	scriptDir := filepath.Join(dir, "scripts")
	script := filepath.Join(scriptDir, "redirect", "core", "in_core.py")
	if err := os.MkdirAll(filepath.Dir(script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	for _, entry := range []string{
		"/redirect/core",
		`\redirect\core`,
		"//redirect/core",
		"D:/redirect/core",
		`D:\redirect\core`,
		"d:/redirect/core",
	} {
		if !discoversScript(t, dir, scriptDir, script, []string{entry}) {
			t.Errorf("absolute entry %q must not exclude redirect/core: it cannot match a path relative to the scan root", entry)
		}
	}
	if discoversScript(t, dir, scriptDir, script, []string{"redirect/core"}) {
		t.Errorf("relative entry redirect/core must still exclude redirect/core")
	}
}

// TestExcludedDirsDriveQualifiedIgnored checks the POSIX corner of the same
// rule: "D:" is a legal directory name there, so drive-qualified entries must
// stay unmatched instead of excluding <search_directory>/D:/redirect/core (a
// relative path) or <search_directory>/D:x (a bare name). The "./" prefix opts
// back in to those literal paths.
func TestExcludedDirsDriveQualifiedIgnored(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip(`a directory literally named "D:" cannot be created on Windows`)
	}

	dir := t.TempDir()
	scriptDir := filepath.Join(dir, "scripts")
	// nested: matched through the path branch; D:x has no separator, so it is
	// only reachable through the name branch.
	nested := filepath.Join(scriptDir, "D:", "redirect", "core", "in_core.py")
	bare := filepath.Join(scriptDir, "D:x", "in_bare.py")
	for _, p := range []string{nested, bare} {
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(""), 0644); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct{ entry, script string }{
		{"D:/redirect/core", nested},
		{`D:\redirect\core`, nested},
		{"D:x", bare},
		{"d:x", bare},
	} {
		if !discoversScript(t, dir, scriptDir, tc.script, []string{tc.entry}) {
			t.Errorf("drive-qualified entry %q must be ignored, not matched", tc.entry)
		}
	}
	for _, tc := range []struct{ entry, script string }{
		{"./D:/redirect/core", nested},
		{"./D:x", bare},
	} {
		if discoversScript(t, dir, scriptDir, tc.script, []string{tc.entry}) {
			t.Errorf("%q must still exclude the literal drive-like directory", tc.entry)
		}
	}
}

// TestSavePreservesOptionsAndUpdatesSearchDir checks that re-picking a
// directory never wipes user options, and adds them for a from-scratch config.
func TestSavePreservesOptionsAndUpdatesSearchDir(t *testing.T) {
	dir := t.TempDir()
	scriptDir := filepath.Join(dir, "scripts")
	otherDir := filepath.Join(dir, "other")
	configPath := writeConfigFile(t, dir,
		`{"search_directory": "`+filepath.ToSlash(scriptDir)+`",`+
			`"excluded_dirs": ["node_modules"],`+
			`"included_extensions": [".py"],`+
			`"venv_dir": "virtual",`+
			`"python_executable": "custom.exe"}`)

	_, _ = core.LoadConfig(dir) // triggers the write-back of identical values
	if err := core.SaveSearchDirectory(dir, otherDir); err != nil {
		t.Fatal(err)
	}

	disk := mustParseConfig(t, configPath)
	if len(disk.SearchDirectory) != 1 || disk.SearchDirectory[0] != filepath.ToSlash(otherDir) {
		t.Fatalf("search_directory not updated, got %v", disk.SearchDirectory)
	}
	if len(disk.ExcludedDirs) != 1 || disk.ExcludedDirs[0] != "node_modules" {
		t.Fatalf("excluded_dirs wiped by save: %v", disk.ExcludedDirs)
	}
	if len(disk.IncludedExtensions) != 1 || disk.IncludedExtensions[0] != ".py" {
		t.Fatalf("included_extensions wiped by save: %v", disk.IncludedExtensions)
	}
	if !slices.Equal(disk.VenvDir, core.VenvDirs{"virtual"}) {
		t.Fatalf("venv_dir wiped by save: %q", disk.VenvDir)
	}
	if disk.PythonExecutable != "custom.exe" {
		t.Fatalf("python_executable wiped by save: %q", disk.PythonExecutable)
	}
}

// TestSaveCreatesConfigWithFullOptions checks that saving into a directory
// with no config file writes one containing every option.
func TestSaveCreatesConfigWithFullOptions(t *testing.T) {
	dir := t.TempDir()

	if err := core.SaveSearchDirectory(dir, filepath.Join(dir, "scripts")); err != nil {
		t.Fatal(err)
	}

	disk := mustParseConfig(t, filepath.Join(dir, "runny_config.json"))
	if len(disk.SearchDirectory) == 0 {
		t.Fatal("saved search directory missing")
	}
	if len(disk.ExcludedDirs) == 0 || len(disk.IncludedExtensions) == 0 || !slices.Equal(disk.VenvDir, core.DefaultVenvDirs()) {
		t.Fatalf("saved config incomplete: %+v", disk)
	}
}

// TestSaveConfigDirect checks that SaveConfig directly serialises a Config struct
// with all fields to runny_config.json.
func TestSaveConfigDirect(t *testing.T) {
	dir := t.TempDir()
	autoRefreshVal := false
	cfg := core.Config{
		SearchDirectory:    core.SearchPaths{filepath.ToSlash(filepath.Join(dir, "scripts"))},
		ExcludedDirs:       []string{"custom_skip"},
		IncludedExtensions: []string{".py"},
		VenvDir:            core.VenvDirs{"custom_venv"},
		PythonExecutable:   "C:/custom/python.exe",
		AutoRefresh:        &autoRefreshVal,
	}
	if err := core.SaveConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}

	disk := mustParseConfig(t, filepath.Join(dir, "runny_config.json"))
	if !slices.Equal(disk.SearchDirectory, cfg.SearchDirectory) {
		t.Fatalf("SearchDirectory = %v, want %v", disk.SearchDirectory, cfg.SearchDirectory)
	}
	if len(disk.ExcludedDirs) != 1 || disk.ExcludedDirs[0] != "custom_skip" {
		t.Fatalf("ExcludedDirs = %v, want %v", disk.ExcludedDirs, cfg.ExcludedDirs)
	}
	if len(disk.IncludedExtensions) != 1 || disk.IncludedExtensions[0] != ".py" {
		t.Fatalf("IncludedExtensions = %v, want %v", disk.IncludedExtensions, cfg.IncludedExtensions)
	}
	if !slices.Equal(disk.VenvDir, core.VenvDirs{"custom_venv"}) {
		t.Fatalf("VenvDir = %q, want %q", disk.VenvDir, "custom_venv")
	}
	if disk.PythonExecutable != "C:/custom/python.exe" {
		t.Fatalf("PythonExecutable = %q, want %q", disk.PythonExecutable, "C:/custom/python.exe")
	}
	if disk.AutoRefresh == nil || *disk.AutoRefresh != false {
		t.Fatalf("AutoRefresh = %v, want false", disk.AutoRefresh)
	}
}

// TestLoadConfigMalformedJSON checks that if runny_config.json cannot be
// parsed, LoadConfig reports an error, returns in-memory defaults, and leaves
// the file byte-for-byte unchanged (a typo must never wipe the user's settings).
func TestLoadConfigMalformedJSON(t *testing.T) {
	cases := map[string]string{
		"invalid":        "{invalid-json-content",
		"trailing comma": `{"search_directory":"/home/me/scripts","venv_dir":"venv",}`,
		"wrong type":     `{"search_directory": 5, "venv_dir": "venv"}`,
		"not an object":  `["/home/me/scripts"]`,
		"null":           `null`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			configPath := writeConfigFile(t, dir, content)

			cfg, err := core.LoadConfig(dir)
			if err == nil {
				t.Fatal("LoadConfig error = nil, want a parse error")
			}
			if len(cfg.SearchDirectory) != 0 {
				t.Fatalf("SearchDirectory = %v, want empty", cfg.SearchDirectory)
			}
			if !slices.Equal(cfg.VenvDir, core.DefaultVenvDirs()) {
				t.Fatalf("VenvDir = %q, want %q", cfg.VenvDir, core.DefaultVenvDirs())
			}
			if len(cfg.ExcludedDirs) != len(core.DefaultExcludedDirs()) {
				t.Fatalf("ExcludedDirs = %v, want defaults", cfg.ExcludedDirs)
			}
			if len(cfg.IncludedExtensions) != len(core.DefaultIncludedExtensions()) {
				t.Fatalf("IncludedExtensions = %v, want defaults", cfg.IncludedExtensions)
			}
			if cfg.AutoRefresh == nil || *cfg.AutoRefresh != core.DefaultAutoRefresh {
				t.Fatalf("AutoRefresh = %v, want default", cfg.AutoRefresh)
			}

			if err := core.SaveSearchDirectory(dir, dir); err == nil {
				t.Fatal("SaveSearchDirectory error = nil, want it to refuse to overwrite a malformed config")
			}

			data, err := os.ReadFile(configPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != content {
				t.Fatalf("config file was modified:\n got: %s\nwant: %s", data, content)
			}
		})
	}
}

// TestLoadConfigEmptyFile checks that an empty (or whitespace-only) config file
// holds nothing to lose, so it loads as defaults without error and is upgraded
// to the full option set like any other incomplete config.
func TestLoadConfigEmptyFile(t *testing.T) {
	dir := t.TempDir()
	configPath := writeConfigFile(t, dir, " \n")

	cfg, err := core.LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig error = %v, want nil", err)
	}
	if !slices.Equal(cfg.VenvDir, core.DefaultVenvDirs()) {
		t.Fatalf("VenvDir = %q, want %q", cfg.VenvDir, core.DefaultVenvDirs())
	}
	onDisk := mustParseConfig(t, configPath)
	if !slices.Equal(onDisk.VenvDir, core.DefaultVenvDirs()) || onDisk.AutoRefresh == nil {
		t.Fatalf("empty config was not upgraded on disk: %+v", onDisk)
	}
}

// TestLoadConfigUTF8BOM checks that a config saved with a UTF-8 byte order
// mark (as older Windows Notepad does) still loads normally.
func TestLoadConfigUTF8BOM(t *testing.T) {
	dir := t.TempDir()
	writeConfigFile(t, dir, "\xef\xbb\xbf"+`{"venv_dir": "venv", "python_executable": "", "auto_refresh": false}`)

	cfg, err := core.LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig error = %v, want nil", err)
	}
	if !slices.Equal(cfg.VenvDir, core.VenvDirs{"venv"}) {
		t.Fatalf("VenvDir = %q, want %q", cfg.VenvDir, "venv")
	}
}

// TestSaveConfigAtomicKeepsModeAndSymlink checks that saving replaces the
// file without leaving temporary files behind, keeps the existing permissions,
// writes through a symlinked config instead of replacing the link, and refuses
// to replace a read-only config.
func TestSaveConfigAtomicKeepsModeAndSymlink(t *testing.T) {
	dir := t.TempDir()
	configPath := writeConfigFile(t, dir, `{"venv_dir": "venv"}`)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(configPath, 0640); err != nil {
			t.Fatal(err)
		}
	}

	if err := core.SaveSearchDirectory(dir, dir); err != nil {
		t.Fatal(err)
	}
	if got := mustParseConfig(t, configPath); !slices.Equal(got.VenvDir, core.VenvDirs{"venv"}) || len(got.SearchDirectory) != 1 {
		t.Fatalf("saved config = %+v, want venv_dir kept and search_directory set", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("directory holds %d entries after save, want only the config", len(entries))
	}
	if runtime.GOOS == "windows" {
		return
	}
	if info, err := os.Stat(configPath); err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("config mode = %v (err %v), want 0640", info.Mode().Perm(), err)
	}

	// Symlinked config: the link stays a link and its target is updated.
	exeDir := t.TempDir()
	link := filepath.Join(exeDir, "runny_config.json")
	if err := os.Symlink(configPath, link); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveSearchDirectory(exeDir, exeDir); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("config symlink was replaced (err %v)", err)
	}
	if got := mustParseConfig(t, configPath); len(got.SearchDirectory) != 1 || got.SearchDirectory[0] != filepath.ToSlash(exeDir) {
		t.Fatalf("symlink target search_directory = %v, want %q", got.SearchDirectory, exeDir)
	}

	// Read-only config: refused and left unchanged.
	if err := os.Chmod(configPath, 0444); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(configPath)
	if err := core.SaveSearchDirectory(dir, exeDir+"x"); err == nil {
		t.Fatal("SaveSearchDirectory error = nil, want a read-only config to be refused")
	}
	if after, _ := os.ReadFile(configPath); string(after) != string(before) {
		t.Fatal("read-only config was modified")
	}
}

// TestSaveConfigWritableFileInReadOnlyDir checks that a writable config in a
// directory where temporary files cannot be created is still saved (in place),
// as it was before saves became atomic. Needs a non-root Unix user, since root
// ignores directory permissions.
func TestSaveConfigWritableFileInReadOnlyDir(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a non-root Unix user to make a directory read-only")
	}
	dir := t.TempDir()
	configPath := writeConfigFile(t, dir, `{"venv_dir": "venv"}`)
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0755) })

	if err := core.SaveSearchDirectory(dir, dir); err != nil {
		t.Fatalf("SaveSearchDirectory error = %v, want the in-place fallback to succeed", err)
	}
	if got := mustParseConfig(t, configPath); !slices.Equal(got.VenvDir, core.VenvDirs{"venv"}) || len(got.SearchDirectory) != 1 {
		t.Fatalf("saved config = %+v, want venv_dir kept and search_directory set", got)
	}
}

// TestSaveConfigReportsWriteError checks that a failed write is returned to
// the caller instead of being silently dropped.
func TestSaveConfigReportsWriteError(t *testing.T) {
	// The config directory is created when missing, so make that impossible
	// by putting it under a regular file.
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, nil, 0644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(file, "runny")
	if err := core.SaveSearchDirectory(dir, t.TempDir()); err == nil {
		t.Fatal("SaveSearchDirectory error = nil, want an error when the config directory cannot be created")
	}
}

// TestLoadConfigSearchDirPointsToFile checks that if search_directory points to
// a regular file rather than a directory, LoadConfig treats it as empty in memory.
func TestLoadConfigSearchDirPointsToFile(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "some_file.txt")
	if err := os.WriteFile(filePath, []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}
	configPath := writeConfigFile(t, dir,
		`{"search_directory": "`+filepath.ToSlash(filePath)+`"}`)

	cfg, _ := core.LoadConfig(dir)
	if len(cfg.SearchDirectory) != 0 {
		t.Fatalf("SearchDirectory = %v, want empty when pointing to a regular file", cfg.SearchDirectory)
	}

	disk := mustParseConfig(t, configPath)
	if len(disk.SearchDirectory) != 1 || disk.SearchDirectory[0] != filepath.ToSlash(filePath) {
		t.Fatalf("on-disk search_directory = %v, want %q preserved", disk.SearchDirectory, filepath.ToSlash(filePath))
	}

}

// TestAutoRefreshConfig checks that auto_refresh defaults to true when omitted,
// triggers upgrade on disk with true, and preserves explicit true and false values
// both in memory and on disk.
func TestAutoRefreshConfig(t *testing.T) {
	t.Run("absent key defaults to true and upgrades on disk", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeConfigFile(t, dir, `{
			"search_directory": "",
			"excluded_dirs": [".git"],
			"included_extensions": [".py"],
			"venv_dir": ".venv",
			"python_executable": ""
		}`)

		cfg, _ := core.LoadConfig(dir)
		if cfg.AutoRefresh == nil || !*cfg.AutoRefresh {
			t.Fatalf("in-memory AutoRefresh = %v, want true", cfg.AutoRefresh)
		}

		disk := mustParseConfig(t, configPath)
		if disk.AutoRefresh == nil || !*disk.AutoRefresh {
			t.Fatalf("on-disk AutoRefresh = %v, want true", disk.AutoRefresh)
		}
	})

	t.Run("explicit false preserved in memory and disk", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeConfigFile(t, dir, `{
			"search_directory": "",
			"excluded_dirs": [".git"],
			"included_extensions": [".py"],
			"venv_dir": ".venv",
			"python_executable": "",
			"auto_refresh": false
		}`)

		cfg, _ := core.LoadConfig(dir)
		if cfg.AutoRefresh == nil || *cfg.AutoRefresh != false {
			t.Fatalf("in-memory AutoRefresh = %v, want false", cfg.AutoRefresh)
		}

		disk := mustParseConfig(t, configPath)
		if disk.AutoRefresh == nil || *disk.AutoRefresh != false {
			t.Fatalf("on-disk AutoRefresh = %v, want false", disk.AutoRefresh)
		}
	})

	t.Run("explicit true preserved in memory and disk", func(t *testing.T) {
		dir := t.TempDir()
		configPath := writeConfigFile(t, dir, `{
			"search_directory": "",
			"excluded_dirs": [".git"],
			"included_extensions": [".py"],
			"venv_dir": ".venv",
			"python_executable": "",
			"auto_refresh": true
		}`)

		cfg, _ := core.LoadConfig(dir)
		if cfg.AutoRefresh == nil || *cfg.AutoRefresh != true {
			t.Fatalf("in-memory AutoRefresh = %v, want true", cfg.AutoRefresh)
		}

		disk := mustParseConfig(t, configPath)
		if disk.AutoRefresh == nil || *disk.AutoRefresh != true {
			t.Fatalf("on-disk AutoRefresh = %v, want true", disk.AutoRefresh)
		}
	})
}

// TestSearchDirectoryListConfig checks that search_directory can be configured as a list
// of directories in runny_config.json, supporting multiple folders to sync.
func TestSearchDirectoryListConfig(t *testing.T) {
	t.Run("multiple existing directories loaded and upgraded", func(t *testing.T) {
		dir := t.TempDir()
		dir1 := filepath.Join(dir, "primary")
		dir2 := filepath.Join(dir, "secondary")
		if err := os.MkdirAll(dir1, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir2, 0755); err != nil {
			t.Fatal(err)
		}

		// Pre-upgrade config (no auto_refresh or python_executable) with search_directory list
		configPath := writeConfigFile(t, dir, `{
			"search_directory": ["`+filepath.ToSlash(dir1)+`", "`+filepath.ToSlash(dir2)+`"]
		}`)

		cfg, _ := core.LoadConfig(dir)

		// In memory: both directories present with native slashes
		if len(cfg.SearchDirectory) != 2 {
			t.Fatalf("SearchDirectory length = %d, want 2: %v", len(cfg.SearchDirectory), cfg.SearchDirectory)
		}
		if cfg.SearchDirectory[0] != dir1 || cfg.SearchDirectory[1] != dir2 {
			t.Fatalf("SearchDirectory = %v, want [%q, %q]", cfg.SearchDirectory, dir1, dir2)
		}

		// On disk: list preserved during upgrade
		disk := mustParseConfig(t, configPath)
		wantDisk := []string{filepath.ToSlash(dir1), filepath.ToSlash(dir2)}
		if !slices.Equal(disk.SearchDirectory, wantDisk) {
			t.Fatalf("on-disk search_directory = %v, want %v", disk.SearchDirectory, wantDisk)
		}
		if disk.AutoRefresh == nil || !*disk.AutoRefresh {
			t.Fatalf("auto_refresh not added during upgrade: %s", mustReadAll(t, configPath))
		}
	})

	t.Run("partially missing directories kept on disk but filtered in memory", func(t *testing.T) {
		dir := t.TempDir()
		dir1 := filepath.Join(dir, "exists")
		dir2 := filepath.Join(dir, "missing")
		if err := os.MkdirAll(dir1, 0755); err != nil {
			t.Fatal(err)
		}

		configPath := writeConfigFile(t, dir, `{
			"search_directory": ["`+filepath.ToSlash(dir1)+`", "`+filepath.ToSlash(dir2)+`"]
		}`)

		cfg, _ := core.LoadConfig(dir)

		// In memory: only the existing directory is retained
		if len(cfg.SearchDirectory) != 1 || cfg.SearchDirectory[0] != dir1 {
			t.Fatalf("in-memory SearchDirectory = %v, want [%q]", cfg.SearchDirectory, dir1)
		}

		// On disk: both directories preserved during upgrade write-back
		disk := mustParseConfig(t, configPath)
		wantDisk := []string{filepath.ToSlash(dir1), filepath.ToSlash(dir2)}
		if !slices.Equal(disk.SearchDirectory, wantDisk) {
			t.Fatalf("on-disk search_directory = %v, want %v", disk.SearchDirectory, wantDisk)
		}
	})

	t.Run("all missing directories in list yields empty in memory but preserved on disk", func(t *testing.T) {
		dir := t.TempDir()
		dir1 := filepath.Join(dir, "missing1")
		dir2 := filepath.Join(dir, "missing2")

		configPath := writeConfigFile(t, dir, `{
			"search_directory": ["`+filepath.ToSlash(dir1)+`", "`+filepath.ToSlash(dir2)+`"]
		}`)

		cfg, _ := core.LoadConfig(dir)

		if len(cfg.SearchDirectory) != 0 {
			t.Fatalf("in-memory SearchDirectory = %v, want empty", cfg.SearchDirectory)
		}

		disk := mustParseConfig(t, configPath)
		wantDisk := []string{filepath.ToSlash(dir1), filepath.ToSlash(dir2)}
		if !slices.Equal(disk.SearchDirectory, wantDisk) {
			t.Fatalf("on-disk search_directory = %v, want %v", disk.SearchDirectory, wantDisk)
		}
	})

	t.Run("save search directories persists array", func(t *testing.T) {
		dir := t.TempDir()
		dir1 := filepath.Join(dir, "p1")
		dir2 := filepath.Join(dir, "p2")

		if err := core.SaveSearchDirectories(dir, []string{dir1, dir2}); err != nil {
			t.Fatal(err)
		}

		disk := mustParseConfig(t, filepath.Join(dir, "runny_config.json"))
		wantDisk := []string{filepath.ToSlash(dir1), filepath.ToSlash(dir2)}
		if !slices.Equal(disk.SearchDirectory, wantDisk) {
			t.Fatalf("on-disk search_directory = %v, want %v", disk.SearchDirectory, wantDisk)
		}
	})

	t.Run("configured directory paths with leading or trailing whitespace preserved", func(t *testing.T) {
		dir := t.TempDir()
		spaceDir := filepath.Join(dir, " folder with spaces ")
		if err := os.MkdirAll(spaceDir, 0755); err != nil {
			t.Fatal(err)
		}

		// Single string path with whitespace preserved
		configPath := writeConfigFile(t, dir, `{
			"search_directory": "`+filepath.ToSlash(spaceDir)+`"
		}`)

		cfg, _ := core.LoadConfig(dir)
		if len(cfg.SearchDirectory) != 1 || cfg.SearchDirectory[0] != spaceDir {
			t.Fatalf("SearchDirectory = %v, want [%q]", cfg.SearchDirectory, spaceDir)
		}

		disk := mustParseConfig(t, configPath)
		if len(disk.SearchDirectory) != 1 || disk.SearchDirectory[0] != filepath.ToSlash(spaceDir) {
			t.Fatalf("on-disk search_directory = %v, want [%q]", disk.SearchDirectory, filepath.ToSlash(spaceDir))
		}

		// Array representation with whitespace preserved
		configPath2 := writeConfigFile(t, dir, `{
			"search_directory": ["`+filepath.ToSlash(spaceDir)+`"]
		}`)

		cfg2, _ := core.LoadConfig(dir)
		if len(cfg2.SearchDirectory) != 1 || cfg2.SearchDirectory[0] != spaceDir {
			t.Fatalf("SearchDirectory array = %v, want [%q]", cfg2.SearchDirectory, spaceDir)
		}

		disk2 := mustParseConfig(t, configPath2)
		if len(disk2.SearchDirectory) != 1 || disk2.SearchDirectory[0] != filepath.ToSlash(spaceDir) {
			t.Fatalf("on-disk search_directory array = %v, want [%q]", disk2.SearchDirectory, filepath.ToSlash(spaceDir))
		}
	})
}

// TestReadLineNoReadAhead verifies ReadLine stops at the newline, so the rest
// of a piped stdin is left for the script that runs next.
func TestReadLineNoReadAhead(t *testing.T) {
	r := strings.NewReader("first\r\nsecond")

	line, err := core.ReadLine(r)
	if line != "first" || err != nil {
		t.Fatalf("first ReadLine = %q, %v; want %q, nil", line, err, "first")
	}
	if r.Len() != len("second") {
		t.Fatalf("unread bytes after first line = %d, want %d", r.Len(), len("second"))
	}

	line, err = core.ReadLine(r)
	if line != "second" || err != nil {
		t.Fatalf("second ReadLine = %q, %v; want %q, nil", line, err, "second")
	}

	line, err = core.ReadLine(r)
	if line != "" || err != io.EOF {
		t.Fatalf("ReadLine at end = %q, %v; want \"\", io.EOF", line, err)
	}
}

func mustReadAll(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestVenvDirStringOrList checks venv_dir accepts a string or a list, that
// the auto-upgrade writes a string back as a string, and that missing or
// empty values get the default list.
func TestVenvDirStringOrList(t *testing.T) {
	cases := []struct {
		name     string
		file     string
		want     core.VenvDirs
		wantDisk string
	}{
		{"string kept as string", `{"venv_dir": "virtual"}`, core.VenvDirs{"virtual"}, `"virtual"`},
		{"list kept as list", `{"venv_dir": ["a", "", "b"]}`, core.VenvDirs{"a", "b"}, `["a","b"]`},
		{"missing gets default", `{}`, core.DefaultVenvDirs(), `[".venv","venv"]`},
		{"empty string gets default", `{"venv_dir": ""}`, core.DefaultVenvDirs(), `[".venv","venv"]`},
		{"empty list gets default", `{"venv_dir": []}`, core.DefaultVenvDirs(), `[".venv","venv"]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			writeConfigFile(t, dir, c.file)
			cfg, err := core.LoadConfig(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.VenvDir, c.want) {
				t.Fatalf("VenvDir = %q, want %q", cfg.VenvDir, c.want)
			}
			data, err := os.ReadFile(filepath.Join(dir, "runny_config.json"))
			if err != nil {
				t.Fatal(err)
			}
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(data, &raw); err != nil {
				t.Fatal(err)
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, raw["venv_dir"]); err != nil {
				t.Fatal(err)
			}
			if compact.String() != c.wantDisk {
				t.Fatalf("venv_dir on disk = %s, want %s", compact.String(), c.wantDisk)
			}
		})
	}

	dir := t.TempDir()
	writeConfigFile(t, dir, `{"venv_dir": 5}`)
	if _, err := core.LoadConfig(dir); err == nil {
		t.Fatal("LoadConfig accepted a numeric venv_dir")
	}
}
