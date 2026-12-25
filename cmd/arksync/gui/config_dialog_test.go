package gui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"arksync/internal/rommclient"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

// fakeNavigator is defined once, in workspace_test.go (see logs_test.go's
// comment for why — all _test.go files in this package share one scope, so
// redeclaring it here would be a compile error).

func TestLoadConfigForDialog_MissingFileReturnsBlankConfig(t *testing.T) {
	t.Setenv("ROMM_SYNC_URL", "")
	t.Setenv("ROMM_SYNC_TOKEN", "")

	cfg, err := loadConfigForDialogAt(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg == nil {
		t.Fatal("expected a non-nil blank config")
	}
	if cfg.URL != "" || cfg.Token != "" {
		t.Fatalf("expected blank fields, got %+v", cfg)
	}
}

func TestLoadConfigForDialog_MissingFileWithEnvOverrideIsApplied(t *testing.T) {
	t.Setenv("ROMM_SYNC_URL", "https://romm.example.lan")
	t.Setenv("ROMM_SYNC_TOKEN", "tok123")

	cfg, err := loadConfigForDialogAt(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.URL != "https://romm.example.lan" || cfg.Token != "tok123" {
		t.Fatalf("expected env overrides applied, got %+v", cfg)
	}
}

func TestLoadConfigForDialog_PropagatesOtherErrors(t *testing.T) {
	t.Setenv("ROMM_SYNC_URL", "")
	t.Setenv("ROMM_SYNC_TOKEN", "")

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := loadConfigForDialogAt(path)
	if err == nil {
		t.Fatal("expected an error for invalid JSON")
	}
}

func TestLoadConfigForDialog_ExistingValidFileIsLoaded(t *testing.T) {
	t.Setenv("ROMM_SYNC_URL", "")
	t.Setenv("ROMM_SYNC_TOKEN", "")

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	content := `{"url":"https://romm.example.lan","token":"secret-token","device_id":"dev-1"}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfigForDialogAt(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.URL != "https://romm.example.lan" || cfg.Token != "secret-token" || cfg.DeviceID != "dev-1" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

// TestLoadConfigForDialog_PropagatesDefaultConfigPathError covers
// loadConfigForDialog's own rommclient.DefaultConfigPath() error branch, as
// opposed to loadConfigForDialogAt's errors (tested above against an
// explicit path).
func TestLoadConfigForDialog_PropagatesDefaultConfigPathError(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")

	_, err := loadConfigForDialog()
	if err == nil {
		t.Fatal("expected an error when DefaultConfigPath() itself fails")
	}
}

func TestValidateConfigFormInput_EmptyURLOrToken(t *testing.T) {
	if err := validateConfigFormInput("", "tok"); err == nil {
		t.Fatal("expected error for empty URL")
	}
	if err := validateConfigFormInput("http://x", ""); err == nil {
		t.Fatal("expected error for empty token")
	}
	if err := validateConfigFormInput("http://x", "tok"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestNewConfigScreen_DoesNotPanicWithNoExistingConfig(t *testing.T) {
	test.NewApp()
	win := test.NewWindow(nil)
	defer win.Close()
	nav := &fakeNavigator{win: win}

	// Must not panic even with no config.local.json present on this machine.
	if content := newConfigScreen(nav); content == nil {
		t.Fatal("expected non-nil content")
	}
}

func TestTestRomMConnection_SucceedsAgainstFakeServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/users/me" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":1,"username":"alex"}`))
	}))
	defer srv.Close()

	cfg := &rommclient.Config{URL: srv.URL, Token: "tok"}
	if err := testRomMConnection(context.Background(), cfg, rommclient.WithAllowInsecureTransport()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestTestRomMConnection_ReturnsErrorOnServerFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	cfg := &rommclient.Config{URL: srv.URL, Token: "bad-token"}
	if err := testRomMConnection(context.Background(), cfg, rommclient.WithAllowInsecureTransport()); err == nil {
		t.Fatal("expected an error for an unauthorized response")
	}
}

func TestTestRomMConnection_InvalidConfigReturnsValidationError(t *testing.T) {
	if err := testRomMConnection(context.Background(), &rommclient.Config{}); err == nil {
		t.Fatal("expected an error for a config with no URL/token")
	}
}

func TestTestRomMConnection_RejectsPlainHTTPByDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()

	cfg := &rommclient.Config{URL: srv.URL, Token: "tok"}
	if err := testRomMConnection(context.Background(), cfg); err == nil {
		t.Fatal("expected plain http:// to be rejected by default, matching the rest of the app's security policy")
	}
}

func TestPlainLanguageConfigError_StripsRommclientPrefix(t *testing.T) {
	err := errors.New("rommclient: base URL is empty")
	if got := plainLanguageConfigError(err); got != "base URL is empty" {
		t.Fatalf("plainLanguageConfigError(%v) = %q, want %q", err, got, "base URL is empty")
	}
}

func TestPlainLanguageConfigError_PassesThroughUnprefixedErrors(t *testing.T) {
	err := errors.New("dial tcp: connection refused")
	if got := plainLanguageConfigError(err); got != "dial tcp: connection refused" {
		t.Fatalf("plainLanguageConfigError(%v) = %q, want it unchanged", err, got)
	}
}

func TestPlainLanguageConfigError_MessageNoLongerThanPrefixIsPassedThrough(t *testing.T) {
	// Exercises the len(msg) > len(prefix) guard: a message exactly as long
	// as (or shorter than) "rommclient: " itself must not be sliced.
	err := errors.New("rommclient:")
	if got := plainLanguageConfigError(err); got != "rommclient:" {
		t.Fatalf("plainLanguageConfigError(%v) = %q, want it unchanged", err, got)
	}
}

func TestNewAccountsTable_EmptyShowsPlaceholder(t *testing.T) {
	test.NewApp()
	content := newAccountsTable(&rommclient.Config{})
	label, ok := content.(*widget.Label)
	if !ok {
		t.Fatalf("expected a *widget.Label placeholder, got %T", content)
	}
	if label.Text != "Nenhuma conta adicional configurada." {
		t.Fatalf("label.Text = %q, want the no-accounts placeholder", label.Text)
	}
}

// TestNewConfigScreen_LoadErrorShowsBlankConfigFallback isolates
// XDG_CONFIG_HOME to a fresh temp dir and plants an invalid-JSON
// config.local.json at the exact path loadConfigForDialog() will compute
// (rommclient.DefaultConfigPath()), so loadConfigForDialog() returns a real
// "other" error (not the missing-file case). newConfigScreen must then fall
// back to a blank *rommclient.Config{} — which newConfigScreen's device-ID
// placeholder branch below also depends on being blank.
func TestNewConfigScreen_LoadErrorShowsBlankConfigFallbackAndDeviceIDPlaceholder(t *testing.T) {
	test.NewApp()
	withIsolatedConfigHome(t)
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	win := test.NewWindow(nil)
	defer win.Close()
	nav := &fakeNavigator{win: win}

	content := newConfigScreen(nav)
	if content == nil {
		t.Fatal("expected non-nil content even when the config fails to load")
	}

	foundPlaceholder := false
	foundNoAccounts := false
	walkObjects(content, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok {
			if strings.Contains(l.Text, "ainda não registado") {
				foundPlaceholder = true
			}
			if l.Text == "Nenhuma conta adicional configurada." {
				foundNoAccounts = true
			}
		}
	})
	if !foundPlaceholder {
		t.Error("expected the device-ID placeholder, since the fallback config is blank")
	}
	if !foundNoAccounts {
		t.Error("expected the no-accounts placeholder, since the fallback config has no accounts")
	}
}

// findLabelWithText and findButtonWithText are small walkObjects-based
// finders shared by the testButton/saveButton tests below.
func findLabelWithText(content fyne.CanvasObject, contains string) *widget.Label {
	var found *widget.Label
	walkObjects(content, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok && strings.Contains(l.Text, contains) {
			found = l
		}
	})
	return found
}

func findButtonWithText(content fyne.CanvasObject, text string) *widget.Button {
	var found *widget.Button
	walkObjects(content, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == text {
			found = b
		}
	})
	return found
}

// TestNewConfigScreen_TestConnectionButton_ShowsErrorOnFailure drives
// "Testar ligação" with no URL/token entered, so testRomMConnection fails
// immediately on config validation (no real network access), exercising
// the button's full OnTapped -> goroutine -> testRomMConnection ->
// fyne.Do(error branch) -> Refresh/Enable chain.
//
// It waits on testConnectionDone (closing a channel) rather than polling
// testButton.Disabled() in a loop: the background goroutine writes
// connectionStatus/testButton state with no synchronization against this
// test's own goroutine reading it, so a plain polling loop is a data race
// under `go test -race` even when the two happen not to actually collide
// (see config_dialog.go's testConnectionDone doc comment).
func TestNewConfigScreen_TestConnectionButton_ShowsErrorOnFailure(t *testing.T) {
	test.NewApp()
	withIsolatedConfigHome(t)
	win := test.NewWindow(nil)
	defer win.Close()
	nav := &fakeNavigator{win: win}

	done := make(chan struct{})
	testConnectionDone = func() { close(done) }
	t.Cleanup(func() { testConnectionDone = func() {} })

	content := newConfigScreen(nav)
	testButton := findButtonWithText(content, "Testar ligação")
	if testButton == nil {
		t.Fatal("expected a \"Testar ligação\" button")
	}

	testButton.OnTapped()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the connection test to finish")
	}

	// With no URL/token entered, testRomMConnection fails on
	// rommclient.Config.Validate() before any network access — "rommclient:
	// config is missing \"url\"", with plainLanguageConfigError's prefix
	// stripped.
	status := findLabelWithText(content, `missing "url"`)
	if status == nil {
		t.Fatal(`expected the connection-status label to show the plain-language validation error mentioning missing "url"`)
	}
	if status.Importance != widget.DangerImportance {
		t.Errorf("status.Importance = %v, want DangerImportance", status.Importance)
	}
	if testButton.Disabled() {
		t.Error("expected the button re-enabled once the connection test finished")
	}
}

// TestNewConfigScreen_SaveButton_ValidationErrorBlocksSave taps "Guardar"
// with a blank URL, exercising validateConfigFormInput's error branch
// inside saveButton.OnTapped — no file should be written.
func TestNewConfigScreen_SaveButton_ValidationErrorBlocksSave(t *testing.T) {
	test.NewApp()
	withIsolatedConfigHome(t)
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}

	win := test.NewWindow(nil)
	defer win.Close()
	nav := &fakeNavigator{win: win}
	content := newConfigScreen(nav)

	saveButton := findButtonWithText(content, "Guardar")
	if saveButton == nil {
		t.Fatal("expected a \"Guardar\" button")
	}
	saveButton.OnTapped()

	feedback := findLabelWithText(content, `missing "url"`)
	if feedback == nil {
		t.Fatal(`expected a validation-error feedback label mentioning missing "url"`)
	}
	if feedback.Importance != widget.DangerImportance {
		t.Errorf("feedback.Importance = %v, want DangerImportance", feedback.Importance)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("expected no config file to be written when validation fails")
	}
}

// TestNewConfigScreen_SaveButton_SavesSuccessfully fills in a valid
// URL/token and taps "Guardar", exercising the success branch: SaveConfig
// actually writes the file.
func TestNewConfigScreen_SaveButton_SavesSuccessfully(t *testing.T) {
	test.NewApp()
	withIsolatedConfigHome(t)
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}

	win := test.NewWindow(nil)
	defer win.Close()
	nav := &fakeNavigator{win: win}
	content := newConfigScreen(nav)

	var urlEntry, tokenEntry *widget.Entry
	walkObjects(content, func(o fyne.CanvasObject) {
		if e, ok := o.(*widget.Entry); ok {
			if e.Password {
				tokenEntry = e
			} else if urlEntry == nil {
				urlEntry = e
			}
		}
	})
	if urlEntry == nil || tokenEntry == nil {
		t.Fatal("expected to find the URL and token entries")
	}
	urlEntry.SetText("https://romm.example.lan")
	tokenEntry.SetText("tok123")

	saveButton := findButtonWithText(content, "Guardar")
	saveButton.OnTapped()

	feedback := findLabelWithText(content, "guardada")
	if feedback == nil {
		t.Fatal("expected the success feedback label")
	}
	if feedback.Importance != widget.SuccessImportance {
		t.Errorf("feedback.Importance = %v, want SuccessImportance", feedback.Importance)
	}
	saved, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("expected the config file to have been written: %v", err)
	}
	if saved.URL != "https://romm.example.lan" || saved.Token != "tok123" {
		t.Fatalf("saved config = %+v, want the entered URL/token", saved)
	}
}

// TestNewConfigScreen_SaveButton_SaveErrorShown isolates XDG_CONFIG_HOME at
// a path that is itself a regular file (not a directory), so
// rommclient.SaveConfig's os.MkdirAll of the config's parent directory
// fails deterministically regardless of OS permissions/uid (ENOTDIR, not a
// permission error that root would sail through) — see this package's own
// research into rommclient.SaveConfig's exact failure mode for this
// technique.
func TestNewConfigScreen_SaveButton_SaveErrorShown(t *testing.T) {
	test.NewApp()
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "blocks-the-config-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", blocker)

	win := test.NewWindow(nil)
	defer win.Close()
	nav := &fakeNavigator{win: win}
	content := newConfigScreen(nav)

	var urlEntry, tokenEntry *widget.Entry
	walkObjects(content, func(o fyne.CanvasObject) {
		if e, ok := o.(*widget.Entry); ok {
			if e.Password {
				tokenEntry = e
			} else if urlEntry == nil {
				urlEntry = e
			}
		}
	})
	urlEntry.SetText("https://romm.example.lan")
	tokenEntry.SetText("tok123")

	saveButton := findButtonWithText(content, "Guardar")
	saveButton.OnTapped()

	feedback := findLabelWithText(content, "creating config dir")
	if feedback == nil {
		t.Fatal("expected a save-error feedback label mentioning the underlying failure")
	}
	if feedback.Importance != widget.DangerImportance {
		t.Errorf("feedback.Importance = %v, want DangerImportance", feedback.Importance)
	}
}
