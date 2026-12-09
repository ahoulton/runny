package tests

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"runny/src/core"
)

// setUserConfigDir points os.UserConfigDir at a temporary directory on every
// platform (XDG_CONFIG_HOME on Linux, HOME on macOS, APPDATA on Windows) and
// returns the directory Runny should use inside it.
func setUserConfigDir(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	userDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(userDir, "runny")
}

// TestConfigDirKeepsExistingConfigNextToExe checks backwards compatibility:
// a runny_config.json already beside the executable keeps being used.
func TestConfigDirKeepsExistingConfigNextToExe(t *testing.T) {
	setUserConfigDir(t)
	exeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(exeDir, "runny_config.json"), []byte(`{"venv_dir":"old"}`), 0644); err != nil {
		t.Fatal(err)
	}
	if got := core.ConfigDir(exeDir); got != exeDir {
		t.Fatalf("ConfigDir = %q, want the executable's directory %q", got, exeDir)
	}
}

// TestConfigDirUsesUserConfigDir checks that without a config beside the
// executable the per-user config directory is used, and that the first save
// creates it.
func TestConfigDirUsesUserConfigDir(t *testing.T) {
	want := setUserConfigDir(t)
	exeDir := t.TempDir()

	got := core.ConfigDir(exeDir)
	if got != want {
		t.Fatalf("ConfigDir = %q, want %q", got, want)
	}

	cfg, err := core.LoadConfig(got)
	if err != nil {
		t.Fatalf("LoadConfig on a missing directory: %v", err)
	}
	if _, err := os.Stat(got); !os.IsNotExist(err) {
		t.Fatalf("LoadConfig created %s; only a save should", got)
	}
	if !slices.Equal(cfg.VenvDir, core.DefaultVenvDirs()) {
		t.Fatalf("VenvDir = %q, want default", cfg.VenvDir)
	}

	scripts := t.TempDir()
	if err := core.SaveSearchDirectory(got, scripts); err != nil {
		t.Fatalf("SaveSearchDirectory: %v", err)
	}
	cfg, err = core.LoadConfig(got)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.SearchDirectory) != 1 || cfg.SearchDirectory[0] != scripts {
		t.Fatalf("SearchDirectory = %q, want %q", cfg.SearchDirectory, scripts)
	}
	if _, err := os.Stat(filepath.Join(exeDir, "runny_config.json")); !os.IsNotExist(err) {
		t.Fatal("a config was written next to the executable")
	}
}

// TestConfigDirFallsBackToExeDir checks that the executable's directory is
// still used when no per-user config directory can be determined.
func TestConfigDirFallsBackToExeDir(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("APPDATA", "")
	exeDir := t.TempDir()
	if got := core.ConfigDir(exeDir); got != exeDir {
		t.Fatalf("ConfigDir = %q, want %q", got, exeDir)
	}
}
