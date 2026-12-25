package watcher

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeServiceDeps is an in-memory ServiceDeps: no real file ever touches
// disk and no real systemctl is ever invoked, so these tests never mutate
// the machine they run on (a hard requirement for anything touching a
// user's actual systemd --user session).
type fakeServiceDeps struct {
	configDir string
	files     map[string]string
	systemctl []string // every "systemctl --user <args...>" call, joined
	failOn    map[string]error
}

func newFakeServiceDeps(t *testing.T) (*fakeServiceDeps, ServiceDeps) {
	t.Helper()
	f := &fakeServiceDeps{
		configDir: t.TempDir(),
		files:     map[string]string{},
		failOn:    map[string]error{},
	}
	deps := ServiceDeps{
		UserConfigDir: func() (string, error) { return f.configDir, nil },
		MkdirAll:      os.MkdirAll,
		WriteFile: func(path string, data []byte, perm os.FileMode) error {
			f.files[path] = string(data)
			return os.WriteFile(path, data, perm)
		},
		Remove: func(path string) error {
			delete(f.files, path)
			return os.Remove(path)
		},
		RunSystemctl: func(args ...string) (string, error) {
			joined := strings.Join(args, " ")
			f.systemctl = append(f.systemctl, joined)
			if err, bad := f.failOn[joined]; bad {
				return "systemctl: " + err.Error(), err
			}
			return "ok: " + joined + "\n", nil
		},
	}
	return f, deps
}

func TestInstall_WritesUnitAndEnablesService(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)

	log, err := Install("/usr/local/bin/arksync", InstallOptions{OnInsert: "gui"}, deps)
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	unitPath := filepath.Join(fake.configDir, "systemd", "user", serviceUnitName)
	contents, ok := fake.files[unitPath]
	if !ok {
		t.Fatalf("expected a unit file at %s, got files: %v", unitPath, fake.files)
	}
	if !strings.Contains(contents, `ExecStart="/usr/local/bin/arksync" "watch" "run" "--on-insert=gui"`) {
		t.Errorf("unit file missing expected ExecStart line:\n%s", contents)
	}
	if !strings.Contains(contents, "WantedBy=graphical-session.target") {
		t.Errorf("unit file missing [Install] WantedBy line:\n%s", contents)
	}

	wantCalls := []string{"daemon-reload", "enable --now " + serviceUnitName}
	if len(fake.systemctl) != len(wantCalls) {
		t.Fatalf("systemctl calls = %v, want %v", fake.systemctl, wantCalls)
	}
	for i, want := range wantCalls {
		if fake.systemctl[i] != want {
			t.Errorf("systemctl call %d = %q, want %q", i, fake.systemctl[i], want)
		}
	}

	if !strings.Contains(log, unitPath) {
		t.Errorf("log = %q, want it to mention the unit file path", log)
	}
}

func TestInstall_DefaultsUnrecognizedOnInsertToGUI(t *testing.T) {
	_, deps := newFakeServiceDeps(t)

	log, err := Install("/usr/local/bin/arksync", InstallOptions{OnInsert: "bogus"}, deps)
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if !strings.Contains(log, "on card insertion: gui") {
		t.Errorf("log = %q, want it to report the gui fallback", log)
	}
}

func TestInstall_OnInsertSync(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)

	if _, err := Install("/usr/local/bin/arksync", InstallOptions{OnInsert: "sync"}, deps); err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	unitPath := filepath.Join(fake.configDir, "systemd", "user", serviceUnitName)
	if !strings.Contains(fake.files[unitPath], `"--on-insert=sync"`) {
		t.Errorf("unit file = %q, want --on-insert=sync", fake.files[unitPath])
	}
}

// TestInstall_OnInsertSync_WithSyncArgs covers "watch -s"-style installs:
// SyncArgs must be baked into the ExecStart line so the service forwards
// them to the sync it runs on every future card insertion, and the returned
// log should say so too.
func TestInstall_OnInsertSync_WithSyncArgs(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)

	log, err := Install("/usr/local/bin/arksync", InstallOptions{OnInsert: "sync", SyncArgs: []string{"-s"}}, deps)
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	unitPath := filepath.Join(fake.configDir, "systemd", "user", serviceUnitName)
	if !strings.Contains(fake.files[unitPath], `ExecStart="/usr/local/bin/arksync" "watch" "run" "--on-insert=sync" "-s"`+"\n") {
		t.Errorf("unit file = %q, want an ExecStart forwarding -s", fake.files[unitPath])
	}
	if !strings.Contains(log, "on card insertion: sync -s") {
		t.Errorf("log = %q, want it to report \"sync -s\" as the on-insert action", log)
	}
}

// TestInstall_DoesNotValidateSyncArgsAgainstOnInsert documents that Install
// itself doesn't enforce "SyncArgs only with OnInsert=sync" — the CLI/TUI
// callers already refuse that combination before Install is ever reached —
// so a caller that somehow passes both still gets a well-formed unit file,
// not a validation error buried in this package.
func TestInstall_DoesNotValidateSyncArgsAgainstOnInsert(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)

	if _, err := Install("/usr/local/bin/arksync", InstallOptions{OnInsert: "gui", SyncArgs: []string{"-s"}}, deps); err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	unitPath := filepath.Join(fake.configDir, "systemd", "user", serviceUnitName)
	if !strings.Contains(fake.files[unitPath], `ExecStart="/usr/local/bin/arksync" "watch" "run" "--on-insert=gui" "-s"`+"\n") {
		t.Errorf("unit file = %q, want -s still appended verbatim (caller's job to have refused this)", fake.files[unitPath])
	}
}

func TestInstall_OnInsertTUI(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)

	if _, err := Install("/usr/local/bin/arksync", InstallOptions{OnInsert: "tui"}, deps); err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	unitPath := filepath.Join(fake.configDir, "systemd", "user", serviceUnitName)
	if !strings.Contains(fake.files[unitPath], `"--on-insert=tui"`) {
		t.Errorf("unit file = %q, want --on-insert=tui", fake.files[unitPath])
	}
}

func TestInstall_DaemonReloadFailure_StopsBeforeEnabling(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)
	fake.failOn["daemon-reload"] = errors.New("systemctl not found")

	_, err := Install("/usr/local/bin/arksync", InstallOptions{}, deps)
	if err == nil {
		t.Fatal("expected an error when daemon-reload fails")
	}
	if len(fake.systemctl) != 1 {
		t.Fatalf("systemctl calls = %v, want only daemon-reload attempted", fake.systemctl)
	}
}

func TestUninstall_RemovesUnitAndDisablesService(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)
	if _, err := Install("/usr/local/bin/arksync", InstallOptions{}, deps); err != nil {
		t.Fatalf("setup Install failed: %v", err)
	}
	fake.systemctl = nil // reset so Uninstall's own calls are what's asserted

	log, err := Uninstall(deps)
	if err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}

	unitPath := filepath.Join(fake.configDir, "systemd", "user", serviceUnitName)
	if _, exists := fake.files[unitPath]; exists {
		t.Error("expected the unit file to be removed")
	}
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Errorf("unit file still exists on disk: %v", err)
	}

	wantCalls := []string{"disable --now " + serviceUnitName, "daemon-reload"}
	if len(fake.systemctl) != len(wantCalls) {
		t.Fatalf("systemctl calls = %v, want %v", fake.systemctl, wantCalls)
	}
	if !strings.Contains(log, "uninstalled") {
		t.Errorf("log = %q, want it to confirm uninstall", log)
	}
}

func TestUninstall_NeverInstalled_StillCleansUpAndSucceeds(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)
	fake.failOn["disable --now "+serviceUnitName] = errors.New("Unit arksync-watch.service not loaded")

	log, err := Uninstall(deps)
	if err != nil {
		t.Fatalf("Uninstall should not fail just because the service was never installed: %v", err)
	}
	if !strings.Contains(log, "note:") {
		t.Errorf("log = %q, want a note about the disable failure", log)
	}
}

func TestUninstall_DaemonReloadFailure_IsReported(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)
	if _, err := Install("/usr/local/bin/arksync", InstallOptions{}, deps); err != nil {
		t.Fatalf("setup Install failed: %v", err)
	}
	fake.failOn["daemon-reload"] = errors.New("systemctl not found")

	_, err := Uninstall(deps)
	if err == nil {
		t.Fatal("expected an error when daemon-reload fails during uninstall")
	}
}

// --- systemdQuoteArg ---

func TestSystemdQuoteArg(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "/usr/local/bin/arksync", `"/usr/local/bin/arksync"`},
		{"space", "/home/a b/arksync", `"/home/a b/arksync"`},
		{"percent", "/home/100%/arksync", `"/home/100%%/arksync"`},
		{"quote", `/home/a"b/arksync`, `"/home/a\"b/arksync"`},
		{"backslash", `/home/a\b/arksync`, `"/home/a\\b/arksync"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := systemdQuoteArg(c.in); got != c.want {
				t.Errorf("systemdQuoteArg(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// TestInstall_ExecPathWithSpaceAndPercent_IsQuotedInUnitFile is the
// regression test for docs-work/SEC02-REPORT.md finding #3: an install path
// with a space or a literal '%' (both plausible in a real home directory)
// must not break ExecStart= word-splitting or get silently specifier-
// expanded.
func TestInstall_ExecPathWithSpaceAndPercent_IsQuotedInUnitFile(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)

	execPath := `/home/a user/100%/arksync`
	if _, err := Install(execPath, InstallOptions{OnInsert: "gui"}, deps); err != nil {
		t.Fatalf("Install failed: %v", err)
	}

	unitPath := filepath.Join(fake.configDir, "systemd", "user", serviceUnitName)
	want := `ExecStart="/home/a user/100%%/arksync" "watch" "run" "--on-insert=gui"` + "\n"
	if !strings.Contains(fake.files[unitPath], want) {
		t.Errorf("unit file = %q, want it to contain %q", fake.files[unitPath], want)
	}
}

// --- unitFilePath ---

func TestUnitFilePath_PropagatesUserConfigDirError(t *testing.T) {
	wantErr := errors.New("no home directory")
	deps := ServiceDeps{UserConfigDir: func() (string, error) { return "", wantErr }}

	_, err := unitFilePath(deps)
	if !errors.Is(err, wantErr) {
		t.Fatalf("unitFilePath() error = %v, want it to wrap %v", err, wantErr)
	}
}

// --- Install: the error branches newFakeServiceDeps's happy-path tests above
// never exercise ---

func TestInstall_UserConfigDirFailure(t *testing.T) {
	wantErr := errors.New("no home directory")
	deps := ServiceDeps{UserConfigDir: func() (string, error) { return "", wantErr }}

	_, err := Install("/usr/local/bin/arksync", InstallOptions{}, deps)
	if !errors.Is(err, wantErr) {
		t.Fatalf("Install() error = %v, want it to wrap %v", err, wantErr)
	}
}

func TestInstall_MkdirAllFailure(t *testing.T) {
	_, deps := newFakeServiceDeps(t)
	wantErr := errors.New("permission denied")
	deps.MkdirAll = func(path string, perm os.FileMode) error { return wantErr }

	_, err := Install("/usr/local/bin/arksync", InstallOptions{}, deps)
	if !errors.Is(err, wantErr) {
		t.Fatalf("Install() error = %v, want it to wrap %v", err, wantErr)
	}
}

func TestInstall_WriteFileFailure(t *testing.T) {
	_, deps := newFakeServiceDeps(t)
	wantErr := errors.New("disk full")
	deps.WriteFile = func(path string, data []byte, perm os.FileMode) error { return wantErr }

	_, err := Install("/usr/local/bin/arksync", InstallOptions{}, deps)
	if !errors.Is(err, wantErr) {
		t.Fatalf("Install() error = %v, want it to wrap %v", err, wantErr)
	}
}

func TestInstall_EnableFailure_StopsAfterDaemonReload(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)
	fake.failOn["enable --now "+serviceUnitName] = errors.New("Failed to enable unit")

	log, err := Install("/usr/local/bin/arksync", InstallOptions{}, deps)
	if err == nil {
		t.Fatal("expected an error when systemctl enable --now fails")
	}
	wantCalls := []string{"daemon-reload", "enable --now " + serviceUnitName}
	if len(fake.systemctl) != len(wantCalls) {
		t.Fatalf("systemctl calls = %v, want %v (daemon-reload still attempted, nothing after enable)", fake.systemctl, wantCalls)
	}
	if !strings.Contains(log, "ok: daemon-reload") {
		t.Errorf("log = %q, want it to still report the successful daemon-reload", log)
	}
}

// --- Uninstall: the error branches not covered above ---

func TestUninstall_UserConfigDirFailure(t *testing.T) {
	wantErr := errors.New("no home directory")
	deps := ServiceDeps{UserConfigDir: func() (string, error) { return "", wantErr }}

	_, err := Uninstall(deps)
	if !errors.Is(err, wantErr) {
		t.Fatalf("Uninstall() error = %v, want it to wrap %v", err, wantErr)
	}
}

func TestUninstall_RemoveFailure_NonNotExist(t *testing.T) {
	fake, deps := newFakeServiceDeps(t)
	if _, err := Install("/usr/local/bin/arksync", InstallOptions{}, deps); err != nil {
		t.Fatalf("setup Install failed: %v", err)
	}
	fake.systemctl = nil
	wantErr := errors.New("permission denied")
	deps.Remove = func(path string) error { return wantErr }

	_, err := Uninstall(deps)
	if !errors.Is(err, wantErr) {
		t.Fatalf("Uninstall() error = %v, want it to wrap %v (a non-ENOENT Remove failure must be fatal)", err, wantErr)
	}
	// daemon-reload must never run once Remove has failed fatally.
	if len(fake.systemctl) != 1 || fake.systemctl[0] != "disable --now "+serviceUnitName {
		t.Errorf("systemctl calls = %v, want only disable --now", fake.systemctl)
	}
}

// --- DefaultServiceDeps: the real, OS-backed wiring. This deliberately
// never touches this machine's real ~/.config/systemd/user or mutates its
// real systemd --user state (no daemon-reload/enable/disable/remove is ever
// called here) — it only confirms the returned closures are the genuine
// os.*/exec wiring, not nil or stubbed out, by exercising them against a
// scratch temp dir and a read-only systemctl probe.
func TestDefaultServiceDeps_WiresRealOSFunctions(t *testing.T) {
	deps := DefaultServiceDeps()

	if deps.UserConfigDir == nil || deps.MkdirAll == nil || deps.WriteFile == nil || deps.Remove == nil || deps.RunSystemctl == nil {
		t.Fatal("DefaultServiceDeps left a field nil")
	}

	wantDir, wantErr := os.UserConfigDir()
	gotDir, gotErr := deps.UserConfigDir()
	if gotDir != wantDir || (gotErr == nil) != (wantErr == nil) {
		t.Fatalf("UserConfigDir() = (%q, %v), want (%q, %v) (i.e. the real os.UserConfigDir)", gotDir, gotErr, wantDir, wantErr)
	}

	dir := filepath.Join(t.TempDir(), "nested", "dir")
	if err := deps.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	file := filepath.Join(dir, "probe.txt")
	if err := deps.WriteFile(file, []byte("probe"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "probe" {
		t.Fatalf("WriteFile did not actually write the real file: data=%q err=%v", data, err)
	}
	if err := deps.Remove(file); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("Remove did not actually remove the file: %v", err)
	}

	// RunSystemctl: probe with a read-only, non-mutating `systemctl --user
	// --version` just to confirm the closure genuinely shells out to the
	// real systemctl binary rather than being a stub. Never a
	// daemon-reload/enable/disable that would touch this machine's real
	// systemd --user state. Skipped (not failed) when systemctl isn't
	// installed, e.g. a minimal container without systemd — a genuine
	// environment gap, not a bug in this package.
	if _, err := exec.LookPath("systemctl"); err != nil {
		t.Skipf("systemctl not installed in this environment: %v", err)
	}
	out, err := deps.RunSystemctl("--version")
	if err != nil {
		t.Skipf("systemctl --user --version failed in this environment (likely no systemd --user session available): %v", err)
	}
	if !strings.Contains(out, "systemd") {
		t.Errorf("RunSystemctl(--version) output = %q, want it to mention systemd", out)
	}
}
