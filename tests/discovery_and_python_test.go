// Extension filtering, discovery recursion, and Python interpreter
// resolution tests for the suite Runny must always pass.
package tests

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"runny/src/core"
)

// TestIncludedExtensionsNormalise checks that extension input is normalised
// (lowercase, leading dot) and that discovery only accepts configured types.
func TestIncludedExtensionsNormalise(t *testing.T) {
	dir := t.TempDir()
	scriptDir := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(scriptDir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.py", "b.PYW", "c.pyi", "d.txt", "e.pyw"} {
		if err := os.WriteFile(filepath.Join(scriptDir, name), []byte(""), 0644); err != nil {
			t.Fatal(err)
		}
	}

	cfg, _ := core.LoadConfig(dir)
	cfg.SearchDirectory = core.SearchPaths{scriptDir}
	cfg.IncludedExtensions = []string{" PYW ", ".PYI", "", "   "} // whitespace, no leading dots, mixed case, blanks

	base := map[string]bool{}
	for _, s := range core.FindScripts(scriptDir, cfg) {
		base[filepath.Base(s)] = true
	}
	if !base["e.pyw"] || !base["b.PYW"] || !base["c.pyi"] {
		t.Fatalf("configured extensions not honoured (case/leading-dot normalisation): %v", base)
	}
	if base["a.py"] || base["d.txt"] {
		t.Fatalf("non-configured extensions discovered: %v", base)
	}
}

// TestDiscoveryIsRecursiveAndSorted checks that scripts are found at depth and
// returned in sorted absolute-path order.
func TestDiscoveryIsRecursiveAndSorted(t *testing.T) {
	dir := t.TempDir()
	scriptDir := filepath.Join(dir, "scripts")
	deep := filepath.Join(scriptDir, "proj", "sub")
	if err := os.MkdirAll(deep, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scriptDir, "b.py"), []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deep, "a.py"), []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deep, "readme.md"), []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, _ := core.LoadConfig(dir)
	cfg.SearchDirectory = core.SearchPaths{scriptDir}
	got := core.FindScripts(scriptDir, cfg)

	want := []string{
		filepath.Join(scriptDir, "b.py"),
		filepath.Join(deep, "a.py"),
	}
	if len(got) != len(want) {
		t.Fatalf("found %d scripts, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %q, want %q (scripts = %v)", i, got[i], want[i], got)
		}
	}
}

// TestVenvWalksUpwardsFromScript checks that the configured venv_dir is found
// walking upwards from the script directory.
func TestVenvWalksUpwardsFromScript(t *testing.T) {
	dir := t.TempDir()
	var venvPython string
	if runtime.GOOS == "windows" {
		venvPython = filepath.Join(dir, "virtual", "Scripts", "python.exe")
	} else {
		venvPython = filepath.Join(dir, "virtual", "bin", "python3")
	}
	if err := os.MkdirAll(filepath.Dir(venvPython), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(venvPython, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, _ := core.LoadConfig(dir)
	cfg.VenvDir = core.VenvDirs{"virtual"}
	script := filepath.Join(dir, "proj", "s.py")

	if got := core.FindPythonForScript(script, dir, false, cfg); got != venvPython {
		t.Fatalf("venv lookup = %q, want %q", got, venvPython)
	}

	defaultCfg, _ := core.LoadConfig(dir)
	wantFallback := systemPython(false)
	if got := core.FindPythonForScript(script, dir, false, defaultCfg); got != wantFallback {
		t.Fatalf("default venv_dir lookup = %q, want fallback %q", got, wantFallback)
	}
}

// TestWalkStopsAtExeDir checks that the venv walk never looks above the
// application exe directory: a venv at the exe directory's parent must not be
// found for scripts living inside the exe directory tree.
func TestWalkStopsAtExeDir(t *testing.T) {
	base := t.TempDir()
	exeDir := filepath.Join(base, "app")
	scriptDir := filepath.Join(exeDir, "proj")
	if err := os.MkdirAll(scriptDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Venv lives at base (the exe directory's parent) — outside the boundary.
	sibling := filepath.Join(base, "virtual")
	if err := os.MkdirAll(sibling, 0755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if err := os.MkdirAll(filepath.Join(sibling, "Scripts"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sibling, "Scripts", "python.exe"), []byte(""), 0644); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.MkdirAll(filepath.Join(sibling, "bin"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sibling, "bin", "python3"), []byte(""), 0644); err != nil {
			t.Fatal(err)
		}
	}

	cfg, _ := core.LoadConfig(exeDir)
	cfg.VenvDir = core.VenvDirs{"virtual"}
	script := filepath.Join(scriptDir, "s.py")

	want := systemPython(false)
	if got := core.FindPythonForScript(script, exeDir, false, cfg); got != want {
		t.Fatalf("walk did not stop at exeDir boundary: got %q, want fallback %q", got, want)
	}
}

// TestPythonExecutableOverrideWins checks that a non-empty python_executable
// is used verbatim and disables venv/system detection.
func TestPythonExecutableOverrideWins(t *testing.T) {
	dir := t.TempDir()
	for _, parts := range [][]string{{"virtual", "Scripts", "python.exe"}, {"virtual", "bin", "python3"}} {
		full := filepath.Join(dir, filepath.Join(parts...))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(""), 0644); err != nil {
			t.Fatal(err)
		}
	}

	cfg, _ := core.LoadConfig(dir)
	cfg.VenvDir = core.VenvDirs{"virtual"}
	cfg.PythonExecutable = "C:/tools/python.exe"

	if got := core.FindPythonForScript(filepath.Join(dir, "s.py"), dir, false, cfg); got != "C:/tools/python.exe" {
		t.Fatalf("python_executable override not honoured: %q", got)
	}
}

// TestFallbackToSystemPython checks that with no venv anywhere the system
// interpreter name is returned (platform-specific).
func TestFallbackToSystemPython(t *testing.T) {
	dir := t.TempDir()
	cfg, _ := core.LoadConfig(dir)
	script := filepath.Join(dir, "s.py")

	wantDefault := systemPython(false)
	wantPyw := systemPython(true)

	if got := core.FindPythonForScript(script, dir, false, cfg); got != wantDefault {
		t.Fatalf("fallback (foreground) = %q, want %q", got, wantDefault)
	}
	if got := core.FindPythonForScript(script, dir, true, cfg); got != wantPyw {
		t.Fatalf("fallback (usePythonW) = %q, want %q", got, wantPyw)
	}
}

// TestVenvPythonW checks that resolving a venv interpreter for .pyw scripts
// (usePythonW=true) resolves pythonw.exe on Windows and python3 on Unix.
func TestVenvPythonW(t *testing.T) {
	dir := t.TempDir()
	var venvPython string
	if runtime.GOOS == "windows" {
		venvPython = filepath.Join(dir, "virtual", "Scripts", "pythonw.exe")
	} else {
		venvPython = filepath.Join(dir, "virtual", "bin", "python3")
	}
	if err := os.MkdirAll(filepath.Dir(venvPython), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(venvPython, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, _ := core.LoadConfig(dir)
	cfg.VenvDir = core.VenvDirs{"virtual"}
	script := filepath.Join(dir, "proj", "s.pyw")

	if got := core.FindPythonForScript(script, dir, true, cfg); got != venvPython {
		t.Fatalf("venv pythonw lookup = %q, want %q", got, venvPython)
	}
}

// systemPython is the fallback FindPythonForScript should return on this
// machine, which on Windows depends on what is installed.
func systemPython(usePythonW bool) string {
	return core.SystemPython(runtime.GOOS, usePythonW, core.DefaultSystemEnv())
}

// TestSystemPython checks the interpreter fallback order with a fake machine:
// on Windows a real python.exe/pythonw.exe on PATH wins, a Store alias in
// %LOCALAPPDATA%\Microsoft\WindowsApps does not, then the interpreter the py
// launcher reports (its pythonw.exe sibling for windowed scripts), then the
// bare name; python3 everywhere else.
func TestSystemPython(t *testing.T) {
	root := t.TempDir()
	local := filepath.Join(root, "Local")
	aliases := filepath.Join(local, "Microsoft", "WindowsApps")
	conda := filepath.Join(root, "conda")
	install := filepath.Join(root, "Python313")
	windows := filepath.Join(root, "Windows")

	type machine struct {
		onPath    map[string]string // name -> path found on PATH
		files     []string
		probe     string
		probeErr  error
		noLocalAD bool
	}
	env := func(m machine) (core.SystemEnv, *int) {
		probes := 0
		files := map[string]bool{}
		for _, f := range m.files {
			files[f] = true
		}
		local := local
		if m.noLocalAD {
			local = ""
		}
		return core.SystemEnv{
			LookPath: func(name string) (string, error) {
				if p, ok := m.onPath[name]; ok {
					return p, nil
				}
				return "", exec.ErrNotFound
			},
			LocalAppData: local,
			ProbeLauncher: func(string) (string, error) {
				probes++
				return m.probe, m.probeErr
			},
			IsFile: func(p string) bool { return files[p] },
		}, &probes
	}

	launcher := filepath.Join(windows, "py.exe")
	realPy := filepath.Join(install, "python.exe")
	realPyw := filepath.Join(install, "pythonw.exe")
	withLauncher := machine{
		onPath: map[string]string{"py": launcher},
		files:  []string{realPy, realPyw},
		probe:  realPy,
	}

	cases := []struct {
		name       string
		goos       string
		usePythonW bool
		m          machine
		want       string
		wantProbes int
	}{
		{"unix ignores everything", "linux", false, withLauncher, "python3", 0},
		{"darwin windowed", "darwin", true, withLauncher, "python3", 0},
		{"real python on PATH wins over py", "windows", false, machine{
			onPath: map[string]string{"python.exe": filepath.Join(conda, "python.exe"), "py": launcher},
			probe:  realPy, files: []string{realPy},
		}, filepath.Join(conda, "python.exe"), 0},
		{"real pythonw on PATH wins", "windows", true, machine{
			onPath: map[string]string{"pythonw.exe": filepath.Join(conda, "pythonw.exe"), "py": launcher},
		}, filepath.Join(conda, "pythonw.exe"), 0},
		{"store alias skipped for py", "windows", false, machine{
			onPath: map[string]string{"python.exe": filepath.Join(aliases, "python.exe"), "py": launcher},
			probe:  realPy, files: []string{realPy},
		}, realPy, 1},
		{"store alias subfolder, any case", "windows", false, machine{
			onPath: map[string]string{"python.exe": strings.ToUpper(filepath.Join(aliases, "PythonSoftwareFoundation.Python.3.13_x", "python.exe")), "py": launcher},
			probe:  realPy, files: []string{realPy},
		}, realPy, 1},
		{"no LOCALAPPDATA means no alias check", "windows", false, machine{
			onPath:    map[string]string{"python.exe": filepath.Join(aliases, "python.exe"), "py": launcher},
			noLocalAD: true,
		}, filepath.Join(aliases, "python.exe"), 0},
		{"py launcher resolved", "windows", false, withLauncher, realPy, 1},
		{"py launcher windowed uses pythonw sibling", "windows", true, withLauncher, realPyw, 1},
		{"py launcher windowed without pythonw sibling", "windows", true, machine{
			onPath: map[string]string{"py": launcher}, files: []string{realPy}, probe: realPy,
		}, realPy, 1},
		{"probe fails", "windows", false, machine{
			onPath: map[string]string{"py": launcher}, probeErr: errors.New("no runtime"),
		}, "python.exe", 1},
		{"probe returns relative path", "windows", false, machine{
			onPath: map[string]string{"py": launcher}, probe: "python.exe", files: []string{"python.exe"},
		}, "python.exe", 1},
		{"probe returns missing file", "windows", true, machine{
			onPath: map[string]string{"py": launcher}, probe: realPy,
		}, "pythonw.exe", 1},
		{"nothing installed", "windows", false, machine{}, "python.exe", 0},
		{"nothing installed windowed", "windows", true, machine{}, "pythonw.exe", 0},
	}
	for _, c := range cases {
		e, probes := env(c.m)
		if got := core.SystemPython(c.goos, c.usePythonW, e); got != c.want {
			t.Errorf("%s: SystemPython = %q, want %q", c.name, got, c.want)
		}
		if *probes != c.wantProbes {
			t.Errorf("%s: launcher probed %d times, want %d", c.name, *probes, c.wantProbes)
		}
	}
}

// TestVenvDirListTriedInOrder checks that every venv_dir entry is tried at
// each level, in order, before moving up a directory.
func TestVenvDirListTriedInOrder(t *testing.T) {
	dir := t.TempDir()
	rel := filepath.Join("bin", "python3")
	if runtime.GOOS == "windows" {
		rel = filepath.Join("Scripts", "python.exe")
	}
	proj := filepath.Join(dir, "proj")
	for _, p := range []string{
		filepath.Join(dir, ".venv", rel),  // higher up: must lose to proj/venv
		filepath.Join(proj, "venv", rel),  // second entry, nearest level
		filepath.Join(dir, "second", rel), // only reachable via the parent level
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	cfg, _ := core.LoadConfig(dir)
	script := filepath.Join(proj, "s.py")

	if got, want := core.FindPythonForScript(script, dir, false, cfg), filepath.Join(proj, "venv", rel); got != want {
		t.Fatalf("default list: got %q, want %q", got, want)
	}
	cfg.VenvDir = core.VenvDirs{"missing", ".venv", "venv"}
	if got, want := core.FindPythonForScript(script, dir, false, cfg), filepath.Join(proj, "venv", rel); got != want {
		t.Fatalf("custom list: got %q, want %q", got, want)
	}
	cfg.VenvDir = core.VenvDirs{"second"}
	if got, want := core.FindPythonForScript(script, dir, false, cfg), filepath.Join(dir, "second", rel); got != want {
		t.Fatalf("walk up: got %q, want %q", got, want)
	}
}

// TestFindScriptsNonExistentDirectory checks that scanning an invalid, missing,
// or empty root returns an empty slice without error or panic.
func TestFindScriptsNonExistentDirectory(t *testing.T) {
	dir := t.TempDir()
	cfg, _ := core.LoadConfig(dir)

	nonExistent := filepath.Join(dir, "missing")
	if got := core.FindScripts(nonExistent, cfg); len(got) != 0 {
		t.Fatalf("FindScripts on missing dir returned %v, want empty", got)
	}
	if got := core.FindScripts("", cfg); len(got) != 0 {
		t.Fatalf("FindScripts on empty string returned %v, want empty", got)
	}
}

// TestFindScriptsDirectoryWithExtensionIgnored verifies that a directory whose
// name ends with a script extension (e.g. dir.py/) is recursed into but not
// returned as a script itself.
func TestFindScriptsDirectoryWithExtensionIgnored(t *testing.T) {
	dir := t.TempDir()
	scriptDir := filepath.Join(dir, "scripts")
	dirWithExt := filepath.Join(scriptDir, "pkg.py")
	if err := os.MkdirAll(dirWithExt, 0755); err != nil {
		t.Fatal(err)
	}
	nestedScript := filepath.Join(dirWithExt, "main.py")
	if err := os.WriteFile(nestedScript, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, _ := core.LoadConfig(dir)
	cfg.SearchDirectory = core.SearchPaths{scriptDir}
	got := core.FindScripts(scriptDir, cfg)

	if len(got) != 1 || got[0] != nestedScript {
		t.Fatalf("FindScripts returned %v, want [%q]", got, nestedScript)
	}
}

// TestFindAllScriptsMultipleRoots checks that FindAllScripts discovers scripts across
// multiple search roots and deduplicates any overlaps.
func TestFindAllScriptsMultipleRoots(t *testing.T) {
	dir := t.TempDir()
	root1 := filepath.Join(dir, "root1")
	root2 := filepath.Join(dir, "root2")
	if err := os.MkdirAll(root1, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root2, 0755); err != nil {
		t.Fatal(err)
	}

	s1 := filepath.Join(root1, "alpha.py")
	s2 := filepath.Join(root2, "beta.py")
	if err := os.WriteFile(s1, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s2, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, _ := core.LoadConfig(dir)
	got := core.FindAllScripts([]string{root1, root2}, cfg)
	want := []string{s1, s2}
	if len(got) != 2 || got[0] != s1 || got[1] != s2 {
		t.Fatalf("FindAllScripts = %v, want %v", got, want)
	}

	gotOverlap := core.FindAllScripts([]string{root1, root1, root2}, cfg)
	if len(gotOverlap) != 2 || gotOverlap[0] != s1 || gotOverlap[1] != s2 {
		t.Fatalf("FindAllScripts deduplication failed: %v", gotOverlap)
	}
}

// TestGetRelPathDotDotPrefixedFolder checks that a folder whose name merely
// starts with ".." (e.g. "..hidden") is still treated as inside the root.
func TestGetRelPathDotDotPrefixedFolder(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "..hidden", "a.py")

	if got, want := core.GetRelPath(script, []string{root}), "..hidden/a.py"; got != want {
		t.Fatalf("GetRelPath = %q, want %q", got, want)
	}

	outside := filepath.Join(filepath.Dir(root), "a.py")
	if got, want := core.GetRelPath(outside, []string{root}), filepath.ToSlash(outside); got != want {
		t.Fatalf("GetRelPath(outside) = %q, want %q", got, want)
	}
}

// TestGetRelPathDisambiguation checks that GetRelPath prefixes colliding relative
// paths with root identity, while keeping unique relative paths clean.
func TestGetRelPathDisambiguation(t *testing.T) {
	dir := t.TempDir()
	root1 := filepath.Join(dir, "Python")
	root2 := filepath.Join(dir, "example-secondary")
	if err := os.MkdirAll(filepath.Join(root1, "tools"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root2, "tools"), 0755); err != nil {
		t.Fatal(err)
	}

	s1 := filepath.Join(root1, "tools", "build.py")
	s2 := filepath.Join(root2, "tools", "build.py")
	s3 := filepath.Join(root1, "unique.py")

	if err := os.WriteFile(s1, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s2, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s3, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	roots := []string{root1, root2}

	got1 := core.GetRelPath(s1, roots)
	want1 := "[Python] tools/build.py"
	if got1 != want1 {
		t.Fatalf("GetRelPath(s1) = %q, want %q", got1, want1)
	}

	got2 := core.GetRelPath(s2, roots)
	want2 := "[example-secondary] tools/build.py"
	if got2 != want2 {
		t.Fatalf("GetRelPath(s2) = %q, want %q", got2, want2)
	}

	got3 := core.GetRelPath(s3, roots)
	want3 := "unique.py"
	if got3 != want3 {
		t.Fatalf("GetRelPath(s3) = %q, want %q", got3, want3)
	}

	gotSingle := core.GetRelPath(s1, []string{root1})
	if gotSingle != "tools/build.py" {
		t.Fatalf("GetRelPath single root = %q, want %q", gotSingle, "tools/build.py")
	}

	rootA := filepath.Join(dir, "repoA", "scripts")
	rootB := filepath.Join(dir, "repoB", "scripts")
	if err := os.MkdirAll(rootA, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rootB, 0755); err != nil {
		t.Fatal(err)
	}
	sa := filepath.Join(rootA, "run.py")
	sb := filepath.Join(rootB, "run.py")
	if err := os.WriteFile(sa, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sb, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	rootsDup := []string{rootA, rootB}
	gotA := core.GetRelPath(sa, rootsDup)
	wantA := "[" + filepath.ToSlash(filepath.Clean(rootA)) + "] run.py"
	if gotA != wantA {
		t.Fatalf("GetRelPath(sa) = %q, want %q", gotA, wantA)
	}
	gotB := core.GetRelPath(sb, rootsDup)
	wantB := "[" + filepath.ToSlash(filepath.Clean(rootB)) + "] run.py"
	if gotB != wantB {
		t.Fatalf("GetRelPath(sb) = %q, want %q", gotB, wantB)
	}
}
