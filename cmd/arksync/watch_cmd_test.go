package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arksync/internal/watcher"
)

// fakeServiceDepsForTest builds an in-memory watcher.ServiceDeps rooted at a
// temp dir, with a fake systemctl that never shells out — so these tests
// never touch this machine's real ~/.config/systemd/user or a real systemd
// --user session (see the incident this guarded against: before this seam
// existed, this suite's own "watch install" test actually installed and
// started a real arksync-watch.service pointing at the `go test` binary).
func fakeServiceDepsForTest(t *testing.T) (configDir string, deps watcher.ServiceDeps, systemctlCalls *[]string) {
	t.Helper()
	dir := t.TempDir()
	calls := []string{}
	deps = watcher.ServiceDeps{
		UserConfigDir: func() (string, error) { return dir, nil },
		MkdirAll:      os.MkdirAll,
		WriteFile:     os.WriteFile,
		Remove:        os.Remove,
		RunSystemctl: func(args ...string) (string, error) {
			calls = append(calls, strings.Join(args, " "))
			return "ok\n", nil
		},
	}
	return dir, deps, &calls
}

func TestCmdWatch_NoArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdWatch(nil, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "usage: arksync watch") {
		t.Fatalf("stderr = %q, want a usage message", stderr.String())
	}
}

// TestCmdWatch_DispatchesToInstall/Uninstall/Run cover cmdWatch's own
// switch statement actually reaching its "install"/"uninstall"/"run" case
// lines (previously only exercised by calling cmdWatchInstall/Uninstall/
// Run directly) — using a flag-validation failure to stay within the same
// no-real-side-effect guarantee those direct-wrapper tests rely on (see
// the "real (non-With) top wrappers" comment below): invalid
// --on-insert/extra positional args, so cmdWatch's call never reaches
// watcher.DefaultServiceDeps() doing anything for real.
func TestCmdWatch_DispatchesToInstall(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdWatch([]string{"install", "--on-insert=bogus"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "--on-insert must be") {
		t.Fatalf("stderr = %q, want cmdWatchInstallWith's own validation message", stderr.String())
	}
}

func TestCmdWatch_DispatchesToUninstall(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdWatch([]string{"uninstall", "unexpected-arg"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
}

func TestCmdWatch_DispatchesToRun(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdWatch([]string{"run", "--on-insert=bogus"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "--on-insert must be") {
		t.Fatalf("stderr = %q, want cmdWatchRunWith's own validation message", stderr.String())
	}
}

func TestCmdWatch_UnknownSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdWatch([]string{"frobnicate"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), `unknown subcommand "frobnicate"`) {
		t.Fatalf("stderr = %q, want an unknown-subcommand message", stderr.String())
	}
}

func TestCmdWatchInstallWith_HappyPath(t *testing.T) {
	configDir, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	executable := func() (string, error) { return "/opt/arksync/arksync", nil }
	code := cmdWatchInstallWith(nil, &stdout, &stderr, executable, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q, want %d", code, stderr.String(), ExitSuccess)
	}

	unitPath := filepath.Join(configDir, "systemd", "user", "arksync-watch.service")
	contents, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("reading installed unit file: %v", err)
	}
	if !strings.Contains(string(contents), `"/opt/arksync/arksync" "watch" "run" "--on-insert=gui"`) {
		t.Errorf("unit file = %q, want the default gui ExecStart line", contents)
	}
	if want := []string{"daemon-reload", "enable --now arksync-watch.service"}; !equalStrings(*calls, want) {
		t.Errorf("systemctl calls = %v, want %v", *calls, want)
	}
	if !strings.Contains(stdout.String(), unitPath) {
		t.Errorf("stdout = %q, want it to mention the unit file path", stdout.String())
	}
}

func TestCmdWatchInstallWith_OnInsertSync(t *testing.T) {
	configDir, deps, _ := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=sync"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}

	contents, _ := os.ReadFile(filepath.Join(configDir, "systemd", "user", "arksync-watch.service"))
	if !strings.Contains(string(contents), "--on-insert=sync") {
		t.Errorf("unit file = %q, want --on-insert=sync", contents)
	}
}

func TestCmdWatchInstallWith_OnInsertTUI(t *testing.T) {
	configDir, deps, _ := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=tui"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}

	contents, _ := os.ReadFile(filepath.Join(configDir, "systemd", "user", "arksync-watch.service"))
	if !strings.Contains(string(contents), "--on-insert=tui") {
		t.Errorf("unit file = %q, want --on-insert=tui", contents)
	}
}

// TestCmdWatchInstallWith_OnInsertSync_WithSavesOnly covers the "watch -s"
// shorthand: --on-insert=sync -s should bake "sync -s" into the unit file's
// ExecStart, so card insertion only ever syncs saves.
func TestCmdWatchInstallWith_OnInsertSync_WithSavesOnly(t *testing.T) {
	configDir, deps, _ := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=sync", "-s"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}

	contents, _ := os.ReadFile(filepath.Join(configDir, "systemd", "user", "arksync-watch.service"))
	if !strings.Contains(string(contents), `ExecStart="/opt/arksync/arksync" "watch" "run" "--on-insert=sync" "-s"`) {
		t.Errorf("unit file = %q, want an ExecStart forwarding -s", contents)
	}
	if !strings.Contains(stdout.String(), "sync -s") {
		t.Errorf("stdout = %q, want it to report \"sync -s\" as the on-insert action", stdout.String())
	}
}

func TestCmdWatchInstallWith_OnInsertSync_WithPlatformFilteredGames(t *testing.T) {
	configDir, deps, _ := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=sync", "-g", "gba,gbc"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}

	contents, _ := os.ReadFile(filepath.Join(configDir, "systemd", "user", "arksync-watch.service"))
	if !strings.Contains(string(contents), `ExecStart="/opt/arksync/arksync" "watch" "run" "--on-insert=sync" "-g" "gba" "gbc"`) {
		t.Errorf("unit file = %q, want an ExecStart forwarding -g gba gbc", contents)
	}
}

// TestCmdWatchInstallWith_OnInsertGUI_WithSavesOnly covers the gui/tui side
// of "watch -s": -s is accepted (and baked into the unit file) even though
// --on-insert defaults to "gui", which doesn't use it yet.
func TestCmdWatchInstallWith_OnInsertGUI_WithSavesOnly(t *testing.T) {
	configDir, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"-s"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q, want %d", code, stderr.String(), ExitSuccess)
	}
	if len(*calls) == 0 {
		t.Errorf("systemctl calls = %v, want install to proceed", *calls)
	}

	contents, _ := os.ReadFile(filepath.Join(configDir, "systemd", "user", "arksync-watch.service"))
	if !strings.Contains(string(contents), `ExecStart="/opt/arksync/arksync" "watch" "run" "--on-insert=gui" "-s"`) {
		t.Errorf("unit file = %q, want -s baked in even for the default --on-insert=gui", contents)
	}
}

// TestCmdWatchInstallWith_OnInsertTUI_WithSavesOnly covers --on-insert=tui
// -s: the flag must be accepted and baked into the unit file the same way
// --on-insert=sync -s is, since "watch run" now threads it into the TUI's
// pre-run sync command (see runTUIInTerminal).
func TestCmdWatchInstallWith_OnInsertTUI_WithSavesOnly(t *testing.T) {
	configDir, deps, _ := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=tui", "-s"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}

	contents, _ := os.ReadFile(filepath.Join(configDir, "systemd", "user", "arksync-watch.service"))
	if !strings.Contains(string(contents), `ExecStart="/opt/arksync/arksync" "watch" "run" "--on-insert=tui" "-s"`) {
		t.Errorf("unit file = %q, want an ExecStart forwarding -s", contents)
	}
	if !strings.Contains(stdout.String(), "tui -s") {
		t.Errorf("stdout = %q, want it to report \"tui -s\" as the on-insert action", stdout.String())
	}
}

func TestCmdWatchInstallWith_Help(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--help"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none for --help", *calls)
	}
}

func TestCmdWatchInstallWith_RejectsUnknownFlag(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--does-not-exist"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none for a rejected flag", *calls)
	}
}

func TestCmdWatchInstallWith_RejectsExtraPositionalArgs(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"extra-positional-arg"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "unexpected argument") {
		t.Fatalf("stderr = %q, want an unexpected-argument message", stderr.String())
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none for an unexpected positional argument", *calls)
	}
}

func TestCmdWatchInstallWith_RejectsSavesBadPlatformSlug(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=sync", "-s", "not-a-real-platform"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none for a rejected platform slug", *calls)
	}
}

func TestCmdWatchInstallWith_RejectsAllWithTwoOrigins(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=sync", "--all", "romm", "ark"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none for --all given two origins", *calls)
	}
}

func TestCmdWatchInstallWith_RejectsAllWithUnknownOrigin(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=sync", "--all", "xbox"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none for an unknown --all origin", *calls)
	}
}

func TestCmdWatchInstallWith_AcceptsBareAll(t *testing.T) {
	configDir, deps, _ := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=sync", "--all"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	contents, _ := os.ReadFile(filepath.Join(configDir, "systemd", "user", "arksync-watch.service"))
	if !strings.Contains(string(contents), "--all") {
		t.Errorf("unit file = %q, want --all baked in", contents)
	}
}

func TestCmdWatchInstallWith_AcceptsAllWithOrigin(t *testing.T) {
	configDir, deps, _ := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=sync", "--all", "romm"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	contents, _ := os.ReadFile(filepath.Join(configDir, "systemd", "user", "arksync-watch.service"))
	if !strings.Contains(string(contents), `"--all" "romm"`) {
		t.Errorf("unit file = %q, want --all romm baked in", contents)
	}
}

func TestCmdWatchInstallWith_RejectsBadPlatformSlug(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=sync", "-g", "not-a-real-platform"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none for a rejected platform slug", *calls)
	}
}

func TestCmdWatchInstallWith_RejectsBadOnInsert(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith([]string{"--on-insert=bogus"}, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "--on-insert must be") {
		t.Fatalf("stderr = %q, want a clear flag-validation error", stderr.String())
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none for a rejected flag", *calls)
	}
}

func TestCmdWatchInstallWith_ExecutablePathFailure(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith(nil, &stdout, &stderr,
		func() (string, error) { return "", errors.New("os.Executable failed") }, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "os.Executable failed") {
		t.Fatalf("stderr = %q, want the underlying error", stderr.String())
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none when the executable path can't be resolved", *calls)
	}
}

func TestCmdWatchUninstallWith_HappyPath(t *testing.T) {
	configDir, deps, calls := fakeServiceDepsForTest(t)
	unitPath := filepath.Join(configDir, "systemd", "user", "arksync-watch.service")
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unitPath, []byte("placeholder"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdWatchUninstallWith(nil, &stdout, &stderr, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Errorf("expected the unit file to be removed, stat err = %v", err)
	}
	if want := []string{"disable --now arksync-watch.service", "daemon-reload"}; !equalStrings(*calls, want) {
		t.Errorf("systemctl calls = %v, want %v", *calls, want)
	}
}

// TestCmdWatchInstallWith_SystemctlFailure_IsGeneralError covers
// watcher.Install itself returning an error (the unit file got written,
// but `systemctl enable --now` failed) propagating out as
// ExitGeneralError, not just the flag-validation failures above.
func TestCmdWatchInstallWith_SystemctlFailure_IsGeneralError(t *testing.T) {
	_, deps, _ := fakeServiceDepsForTest(t)
	deps.RunSystemctl = func(args ...string) (string, error) {
		return "", errors.New("systemctl: unit not found")
	}
	var stdout, stderr bytes.Buffer

	code := cmdWatchInstallWith(nil, &stdout, &stderr,
		func() (string, error) { return "/opt/arksync/arksync", nil }, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "systemctl: unit not found") {
		t.Fatalf("stderr = %q, want the underlying watcher.Install error", stderr.String())
	}
}

func TestCmdWatchUninstallWith_Help(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchUninstallWith([]string{"--help"}, &stdout, &stderr, deps)
	if code != ExitSuccess {
		t.Fatalf("code = %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none for --help", *calls)
	}
}

func TestCmdWatchUninstallWith_RejectsUnknownFlag(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchUninstallWith([]string{"--does-not-exist"}, &stdout, &stderr, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none for a rejected flag", *calls)
	}
}

func TestCmdWatchUninstallWith_RejectsExtraArgs(t *testing.T) {
	_, deps, calls := fakeServiceDepsForTest(t)
	var stdout, stderr bytes.Buffer

	code := cmdWatchUninstallWith([]string{"bogus"}, &stdout, &stderr, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if len(*calls) != 0 {
		t.Errorf("systemctl calls = %v, want none for a rejected invocation", *calls)
	}
}

// TestCmdWatchUninstallWith_SystemctlFailure_IsGeneralError is
// TestCmdWatchInstallWith_SystemctlFailure_IsGeneralError's uninstall
// counterpart.
func TestCmdWatchUninstallWith_SystemctlFailure_IsGeneralError(t *testing.T) {
	_, deps, _ := fakeServiceDepsForTest(t)
	deps.RunSystemctl = func(args ...string) (string, error) {
		return "", errors.New("systemctl: connection refused")
	}
	var stdout, stderr bytes.Buffer

	code := cmdWatchUninstallWith(nil, &stdout, &stderr, deps)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "systemctl: connection refused") {
		t.Fatalf("stderr = %q, want the underlying watcher.Uninstall error", stderr.String())
	}
}

func TestCmdWatchRunWith_OnInsertGUI_OpensGUIWithCardPreselected(t *testing.T) {
	var stdout, stderr bytes.Buffer
	var guiCalledWith string
	var guiAutoStart bool
	var syncCalled bool

	runWatcher := func(ctx context.Context, detectCard func() (string, error), onSyncRequested func(string)) error {
		onSyncRequested("/mnt/easyroms")
		return nil
	}
	runGUI := func(version string, detectCard func() (string, error), autoStart bool) error {
		mp, _ := detectCard()
		guiCalledWith = mp
		guiAutoStart = autoStart
		return nil
	}
	runSync := func(args []string, stdout, stderr io.Writer, stdin io.Reader, isTerminal func() bool) int {
		syncCalled = true
		return ExitSuccess
	}

	code := cmdWatchRunWith(nil, &stdout, &stderr, strings.NewReader(""),
		runWatcher,
		func() (string, error) { return "", nil },
		runGUI,
		func(string, []string) error { t.Fatal("the TUI must not be opened for --on-insert=gui"); return nil },
		runSync,
	)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if guiCalledWith != "/mnt/easyroms" {
		t.Errorf("gui was opened with detectCard() = %q, want /mnt/easyroms", guiCalledWith)
	}
	if !guiAutoStart {
		t.Error("gui was opened with autoStart = false, want true so the sync starts without a second manual click")
	}
	if syncCalled {
		t.Error("runSync was called, want only the GUI to open for --on-insert=gui (the default)")
	}
}

// TestCmdWatchRunWith_OnInsertGUI_WithSavesOnly_DoesNotError documents the
// gui side of "watch -s": -s must no longer be rejected just because
// --on-insert is (explicitly or by default) "gui" — it's accepted and
// simply has no effect yet, since the GUI doesn't support a scoped sync.
func TestCmdWatchRunWith_OnInsertGUI_WithSavesOnly_DoesNotError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	var guiCalled bool

	runWatcher := func(ctx context.Context, detectCard func() (string, error), onSyncRequested func(string)) error {
		onSyncRequested("/mnt/easyroms")
		return nil
	}
	runGUI := func(version string, detectCard func() (string, error), autoStart bool) error {
		guiCalled = true
		return nil
	}

	code := cmdWatchRunWith([]string{"-s"}, &stdout, &stderr, strings.NewReader(""),
		runWatcher,
		func() (string, error) { return "", nil },
		runGUI,
		func(string, []string) error { t.Fatal("the TUI must not be opened for --on-insert=gui"); return nil },
		func(args []string, out, errOut io.Writer, stdin io.Reader, isTerminal func() bool) int {
			t.Fatal("sync must not run directly for --on-insert=gui")
			return ExitSuccess
		},
	)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q, want %d", code, stderr.String(), ExitSuccess)
	}
	if !guiCalled {
		t.Error("the GUI was not opened")
	}
}

// TestCmdWatchRunWith_OnInsertGUI_ErrorIsReported is
// TestCmdWatchRunWith_OnInsertTUI_ErrorIsReported's gui counterpart.
func TestCmdWatchRunWith_OnInsertGUI_ErrorIsReported(t *testing.T) {
	var stdout, stderr bytes.Buffer

	runWatcher := func(ctx context.Context, detectCard func() (string, error), onSyncRequested func(string)) error {
		onSyncRequested("/mnt/easyroms")
		return nil
	}
	runGUI := func(version string, detectCard func() (string, error), autoStart bool) error {
		return errors.New("fyne: could not open display")
	}

	code := cmdWatchRunWith(nil, &stdout, &stderr, strings.NewReader(""),
		runWatcher,
		func() (string, error) { return "", nil },
		runGUI,
		func(string, []string) error { return nil },
		func(args []string, out, errOut io.Writer, stdin io.Reader, isTerminal func() bool) int { return ExitSuccess },
	)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "fyne: could not open display") {
		t.Fatalf("stderr = %q, want the underlying gui error", stderr.String())
	}
}

func TestCmdWatchRunWith_OnInsertTUI_OpensTUIWithCardPreselected(t *testing.T) {
	var stdout, stderr bytes.Buffer
	var tuiCalledWith string

	runWatcher := func(ctx context.Context, detectCard func() (string, error), onSyncRequested func(string)) error {
		onSyncRequested("/mnt/easyroms")
		return nil
	}
	runGUI := func(version string, detectCard func() (string, error), autoStart bool) error {
		t.Fatal("the GUI must not be opened for --on-insert=tui")
		return nil
	}
	runTUI := func(mountPoint string, syncArgs []string) error {
		tuiCalledWith = mountPoint
		return nil
	}
	runSync := func(args []string, stdout, stderr io.Writer, stdin io.Reader, isTerminal func() bool) int {
		t.Fatal("sync must not run directly for --on-insert=tui")
		return ExitSuccess
	}

	code := cmdWatchRunWith([]string{"--on-insert=tui"}, &stdout, &stderr, strings.NewReader(""),
		runWatcher,
		func() (string, error) { return "", nil },
		runGUI,
		runTUI,
		runSync,
	)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if tuiCalledWith != "/mnt/easyroms" {
		t.Errorf("tui was opened with mountPoint = %q, want /mnt/easyroms", tuiCalledWith)
	}
}

// TestCmdWatchRunWith_OnInsertTUI_ForwardsSyncArgs covers the other half of
// "watch -s" for the TUI: --on-insert=tui -s must still be accepted (not
// rejected the way it used to be) and the resulting -s must reach runTUI, so
// the TUI it opens pre-runs a sync scoped to saves only.
func TestCmdWatchRunWith_OnInsertTUI_ForwardsSyncArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	var tuiSyncArgs []string

	runWatcher := func(ctx context.Context, detectCard func() (string, error), onSyncRequested func(string)) error {
		onSyncRequested("/mnt/easyroms")
		return nil
	}
	runTUI := func(mountPoint string, syncArgs []string) error {
		tuiSyncArgs = syncArgs
		return nil
	}

	code := cmdWatchRunWith([]string{"--on-insert=tui", "-s"}, &stdout, &stderr, strings.NewReader(""),
		runWatcher,
		func() (string, error) { return "", nil },
		func(string, func() (string, error), bool) error {
			t.Fatal("the GUI must not open for --on-insert=tui")
			return nil
		},
		runTUI,
		func(args []string, out, errOut io.Writer, stdin io.Reader, isTerminal func() bool) int {
			t.Fatal("sync must not run directly for --on-insert=tui")
			return ExitSuccess
		},
	)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if want := []string{"-s"}; !equalStrings(tuiSyncArgs, want) {
		t.Errorf("tui syncArgs = %v, want %v", tuiSyncArgs, want)
	}
}

func TestCmdWatchRunWith_OnInsertTUI_ErrorIsReported(t *testing.T) {
	var stdout, stderr bytes.Buffer

	runWatcher := func(ctx context.Context, detectCard func() (string, error), onSyncRequested func(string)) error {
		onSyncRequested("/mnt/easyroms")
		return nil
	}
	runTUI := func(mountPoint string, syncArgs []string) error {
		return errors.New("no terminal emulator found")
	}

	code := cmdWatchRunWith([]string{"--on-insert=tui"}, &stdout, &stderr, strings.NewReader(""),
		runWatcher,
		func() (string, error) { return "", nil },
		func(string, func() (string, error), bool) error { return nil },
		runTUI,
		func(args []string, out, errOut io.Writer, stdin io.Reader, isTerminal func() bool) int { return ExitSuccess },
	)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "no terminal emulator found") {
		t.Fatalf("stderr = %q, want the underlying tui error", stderr.String())
	}
}

func TestCmdWatchRunWith_OnInsertSync_RunsSyncDirectly(t *testing.T) {
	var stdout, stderr bytes.Buffer
	var guiCalled bool
	var syncArgs []string

	runWatcher := func(ctx context.Context, detectCard func() (string, error), onSyncRequested func(string)) error {
		onSyncRequested("/mnt/easyroms")
		return nil
	}
	runGUI := func(version string, detectCard func() (string, error), autoStart bool) error {
		guiCalled = true
		return nil
	}
	runSync := func(args []string, stdout, stderr io.Writer, stdin io.Reader, isTerminal func() bool) int {
		syncArgs = args
		return ExitSuccess
	}

	code := cmdWatchRunWith([]string{"--on-insert=sync"}, &stdout, &stderr, strings.NewReader(""),
		runWatcher,
		func() (string, error) { return "", nil },
		runGUI,
		func(string, []string) error { t.Fatal("the TUI must not be opened for --on-insert=sync"); return nil },
		runSync,
	)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if guiCalled {
		t.Error("the GUI was opened, want only a direct sync for --on-insert=sync")
	}
	if want := []string{"--card", "/mnt/easyroms"}; !equalStrings(syncArgs, want) {
		t.Errorf("sync args = %v, want %v", syncArgs, want)
	}
}

// TestCmdWatchRunWith_OnInsertSync_ForwardsSyncArgs covers the other half of
// "watch -s": once baked into the unit file, "watch run" must actually
// forward the extra flags to the sync it runs on card insertion.
func TestCmdWatchRunWith_OnInsertSync_ForwardsSyncArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	var syncArgs []string

	runWatcher := func(ctx context.Context, detectCard func() (string, error), onSyncRequested func(string)) error {
		onSyncRequested("/mnt/easyroms")
		return nil
	}
	runSync := func(args []string, stdout, stderr io.Writer, stdin io.Reader, isTerminal func() bool) int {
		syncArgs = args
		return ExitSuccess
	}

	code := cmdWatchRunWith([]string{"--on-insert=sync", "-s"}, &stdout, &stderr, strings.NewReader(""),
		runWatcher,
		func() (string, error) { return "", nil },
		func(string, func() (string, error), bool) error {
			t.Fatal("the GUI must not open for --on-insert=sync")
			return nil
		},
		func(string, []string) error { t.Fatal("the TUI must not open for --on-insert=sync"); return nil },
		runSync,
	)
	if code != ExitSuccess {
		t.Fatalf("code = %d, stderr = %q", code, stderr.String())
	}
	if want := []string{"--card", "/mnt/easyroms", "-s"}; !equalStrings(syncArgs, want) {
		t.Errorf("sync args = %v, want %v", syncArgs, want)
	}
}

func TestCmdWatchRunWith_RejectsBadOnInsert(t *testing.T) {
	var stdout, stderr bytes.Buffer
	called := false

	code := cmdWatchRunWith([]string{"--on-insert=bogus"}, &stdout, &stderr, strings.NewReader(""),
		func(ctx context.Context, detectCard func() (string, error), onSyncRequested func(string)) error {
			called = true
			return nil
		},
		func() (string, error) { return "", nil },
		func(string, func() (string, error), bool) error { return nil },
		func(string, []string) error { return nil },
		func(args []string, out, errOut io.Writer, stdin io.Reader, isTerminal func() bool) int {
			return ExitSuccess
		},
	)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if called {
		t.Error("the watcher must never run when flag validation fails")
	}
}

func TestCmdWatchRunWith_WatcherErrorIsReported(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := cmdWatchRunWith(nil, &stdout, &stderr, strings.NewReader(""),
		func(ctx context.Context, detectCard func() (string, error), onSyncRequested func(string)) error {
			return errors.New("system bus connection refused")
		},
		func() (string, error) { return "", nil },
		func(string, func() (string, error), bool) error { return nil },
		func(string, []string) error { return nil },
		func(args []string, out, errOut io.Writer, stdin io.Reader, isTerminal func() bool) int {
			return ExitSuccess
		},
	)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "system bus connection refused") {
		t.Fatalf("stderr = %q, want the underlying watcher error", stderr.String())
	}
}

// --- the real (non-With) top wrappers -------------------------------------
//
// cmdWatchInstall/cmdWatchUninstall/cmdWatchRun each call their own *With
// sibling with os.Executable/os.Stdin and watcher.DefaultServiceDeps() — the
// real ones, since watcher.DefaultServiceDeps isn't a package-level var this
// package can override (see the cardmarker/syncengine-style injected-fakes
// seam used everywhere else in this file: here there genuinely isn't one at
// this top layer). Actually calling watcher.Install/Uninstall or
// watcher.Run for real would write a unit file to this machine's actual
// ~/.config/systemd/user and shell out to a real `systemctl` — exactly what
// main_test.go's own comment on this says VIG01 never does from a test.
//
// What *is* safely testable without touching any of that: a flag-validation
// failure inside parseOnInsert (an unknown --on-insert value) returns
// before cmdWatchInstallWith/cmdWatchUninstallWith/cmdWatchRunWith ever
// reach watcher.Install/Uninstall/Run or os.Executable/the real watcher
// loop — so this confirms each real wrapper correctly delegates argv/
// stdout/stderr through to its *With sibling and gets the right exit code
// back, without any real side effect.

func TestCmdWatchInstall_DelegatesToWithSibling(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdWatchInstall([]string{"--on-insert=bogus"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "--on-insert must be") {
		t.Fatalf("stderr = %q, want cmdWatchInstallWith's own validation message", stderr.String())
	}
}

func TestCmdWatchUninstall_DelegatesToWithSibling(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdWatchUninstall([]string{"unexpected-positional-arg"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
}

func TestCmdWatchRun_DelegatesToWithSibling(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdWatchRun([]string{"--on-insert=bogus"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("code = %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "--on-insert must be") {
		t.Fatalf("stderr = %q, want cmdWatchRunWith's own validation message", stderr.String())
	}
}

func TestWatchRunNeverInteractive_AlwaysFalse(t *testing.T) {
	if watchRunNeverInteractive() {
		t.Fatal("watchRunNeverInteractive must always return false: VIG01's watcher has no terminal attached to answer a prompt")
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
