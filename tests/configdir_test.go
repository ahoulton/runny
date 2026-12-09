package tests

import (
	"os"
	"path/filepath"
	"runtime"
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

// TestConfigDirPortableByDefault checks the first run: with no config
// anywhere and a writable executable directory, the config goes next to the
// executable and the user config directory is never created.
func TestConfigDirPortableByDefault(t *testing.T) {
	userDir := setUserConfigDir(t)
	exeDir := t.TempDir()

	got := core.ConfigDir(exeDir)
	if got != exeDir {
		t.Fatalf("ConfigDir = %q, want the executable's directory %q", got, exeDir)
	}
	if entries, err := os.ReadDir(exeDir); err != nil || len(entries) != 0 {
		t.Fatalf("write check left files behind in %s: %v %v", exeDir, entries, err)
	}
	if err := core.SaveSearchDirectory(got, t.TempDir()); err != nil {
		t.Fatalf("SaveSearchDirectory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(exeDir, "runny_config.json")); err != nil {
		t.Fatalf("config not written next to the executable: %v", err)
	}
	if _, err := os.Stat(userDir); !os.IsNotExist(err) {
		t.Fatalf("user config directory %s was created", userDir)
	}
	if again := core.ConfigDir(exeDir); again != exeDir {
		t.Fatalf("second run ConfigDir = %q, want %q", again, exeDir)
	}
}

// TestConfigDirKeepsExistingUserConfig checks that a config already in the
// user config directory (from 1.2.0/1.2.1) keeps being used even though the
// executable's directory is writable.
func TestConfigDirKeepsExistingUserConfig(t *testing.T) {
	userDir := setUserConfigDir(t)
	if err := os.MkdirAll(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeConfigFile(t, userDir, `{"venv_dir":"mine"}`)
	exeDir := t.TempDir()
	if got := core.ConfigDir(exeDir); got != userDir {
		t.Fatalf("ConfigDir = %q, want the existing user config directory %q", got, userDir)
	}
}

// TestConfigDirPrefersExeWhenBothExist checks the documented tie-break: a
// config next to the executable wins over one in the user config directory.
func TestConfigDirPrefersExeWhenBothExist(t *testing.T) {
	userDir := setUserConfigDir(t)
	if err := os.MkdirAll(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeConfigFile(t, userDir, `{}`)
	exeDir := t.TempDir()
	writeConfigFile(t, exeDir, `{}`)
	if got := core.ConfigDir(exeDir); got != exeDir {
		t.Fatalf("ConfigDir = %q, want %q", got, exeDir)
	}
}

// TestConfigDirReadOnlyExeDir checks that when nothing can be written next to
// the executable, the user config directory is used and created on save.
func TestConfigDirReadOnlyExeDir(t *testing.T) {
	userDir := setUserConfigDir(t)
	exeDir := t.TempDir()
	if err := os.Chmod(exeDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(exeDir, 0o755) })
	if f, err := os.CreateTemp(exeDir, "probe-*"); err == nil {
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
		t.Skip("directory is still writable (running as root or on Windows), cannot simulate a read-only install")
	}

	got := core.ConfigDir(exeDir)
	if got != userDir {
		t.Fatalf("ConfigDir = %q, want %q", got, userDir)
	}
	if err := core.SaveSearchDirectory(got, t.TempDir()); err != nil {
		t.Fatalf("SaveSearchDirectory: %v", err)
	}
	if again := core.ConfigDir(exeDir); again != userDir {
		t.Fatalf("second run ConfigDir = %q, want %q", again, userDir)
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

// TestConfigDirRelativeXDGIgnored checks that on Linux and other XDG systems
// a relative $XDG_CONFIG_HOME is ignored in favour of ~/.config, as the XDG
// Base Directory spec requires.
func TestConfigDirRelativeXDGIgnored(t *testing.T) {
	switch runtime.GOOS {
	case "windows", "darwin", "ios", "plan9":
		t.Skip("XDG_CONFIG_HOME is not used on " + runtime.GOOS)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "relative/config")
	want := filepath.Join(home, ".config", "runny")
	if err := os.MkdirAll(want, 0o700); err != nil {
		t.Fatal(err)
	}
	writeConfigFile(t, want, `{}`)
	if got := core.ConfigDir(t.TempDir()); got != want {
		t.Fatalf("ConfigDir = %q, want %q", got, want)
	}
}

// TestConfigDirUnreadableUserDirStaysPortable checks that a user config
// directory that cannot be read (e.g. a root-owned ~/.config) does not stop a
// writable executable directory from being used.
func TestConfigDirUnreadableUserDirStaysPortable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("APPDATA", filepath.Join(home, ".config"))
	locked := filepath.Join(home, ".config")
	if err := os.MkdirAll(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if _, err := os.Stat(filepath.Join(locked, "runny", "runny_config.json")); err == nil || os.IsNotExist(err) {
		t.Skip("directory permissions are not enforced here (running as root or on Windows)")
	}

	exeDir := t.TempDir()
	if got := core.ConfigDir(exeDir); got != exeDir {
		t.Fatalf("ConfigDir = %q, want the writable executable directory %q", got, exeDir)
	}
}
