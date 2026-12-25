package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arksync/internal/rommclient"
)

// pinnedFingerprint computes srv's leaf certificate's SHA-256 fingerprint,
// hex-encoded — what Config.PinnedCertSHA256 needs to trust an
// httptest.NewTLSServer's self-signed certificate the same way a real
// self-signed LAN RomM instance would be pinned (SECURITY.md section 2).
// This also means these tests exercise the actual certificate-pinning code
// path, not a test-only bypass: rommclient.NewClient rejects a plain
// http:// base URL by default (SECURITY.md section 2), so a bare
// httptest.NewServer wouldn't work here at all.
func pinnedFingerprint(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	sum := sha256.Sum256(srv.Certificate().Raw)
	return hex.EncodeToString(sum[:])
}

// fakeUsersServer is a minimal stand-in for RomM's /api/users/me and
// /api/users endpoints, just enough for "config users"'s discovery/refresh
// tests: validates the bearer token, serves me as /api/users/me's response,
// and users as /api/users's. A request with a different token gets 401, the
// same auth-failure shape the real server would send for an unrecognized
// token.
func fakeUsersServer(t *testing.T, token string, me rommclient.User, users []rommclient.User) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	checkAuth := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("/api/users/me", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": me.ID, "username": me.Username})
	})
	mux.HandleFunc("/api/users", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		type wire struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
		}
		out := make([]wire, 0, len(users))
		for _, u := range users {
			out = append(out, wire{ID: u.ID, Username: u.Username})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestMaskToken(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "(none)"},
		{"rmm_abcdefgh1234", "rmm_****...1234"},
		{"short", "****"},
		// Long enough to show a prefix/tail (> minShown) but not actually
		// starting with "rmm_" — covers maskToken's "head = token[:4]"
		// fallback branch (a token that doesn't follow the usual rmm_
		// prefix convention still gets safely masked, not echoed whole).
		{"notrmmtoken12345678", "notr****...5678"},
	}
	for _, c := range cases {
		if got := maskToken(c.in); got != c.want {
			t.Errorf("maskToken(%q) = %q, want %q", c.in, got, c.want)
		}
		if c.in != "" && strings.Contains(maskToken(c.in), c.in) {
			t.Errorf("maskToken(%q) leaked the full token: %q", c.in, maskToken(c.in))
		}
	}
}

func TestConfigInit_WritesFileWithRestrictivePermsAndNeverLeaksTokenToStdout(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")

	var stdout, stderr bytes.Buffer
	code := cmdConfigInit(
		[]string{"--config", path, "--url", "https://romm.example.lan", "--token", "rmm_supersecrettoken1234"},
		&stdout, &stderr, strings.NewReader(""),
	)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if strings.Contains(stdout.String(), "rmm_supersecrettoken1234") {
		t.Fatalf("stdout leaked the full token: %s", stdout.String())
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("config file was not created: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config file has mode %#o, want 0600", perm)
	}

	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("could not load the written config: %v", err)
	}
	if cfg.URL != "https://romm.example.lan" {
		t.Fatalf("got URL %q, want https://romm.example.lan", cfg.URL)
	}
	if cfg.Token != "rmm_supersecrettoken1234" {
		t.Fatalf("token was not written correctly")
	}
}

func TestConfigInit_ReadsTokenFromStdinWhenFlagOmitted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")

	var stdout, stderr bytes.Buffer
	code := cmdConfigInit(
		[]string{"--config", path, "--url", "https://romm.example.lan"},
		&stdout, &stderr, strings.NewReader("rmm_fromstdin1234\n"),
	)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}

	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("could not load the written config: %v", err)
	}
	if cfg.Token != "rmm_fromstdin1234" {
		t.Fatalf("got token %q, want rmm_fromstdin1234", cfg.Token)
	}
}

func TestConfigInit_RequiresURL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")

	var stdout, stderr bytes.Buffer
	code := cmdConfigInit([]string{"--config", path, "--token", "rmm_x"}, &stdout, &stderr, strings.NewReader(""))
	if code == ExitSuccess {
		t.Fatal("expected a nonzero exit code when --url is missing")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("no config file should have been written when validation failed")
	}
}

func TestConfigShow_MasksTokenInTextAndJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{
		URL: "https://romm.example.lan", Token: "rmm_abcdefgh1234", DeviceID: "dev-1",
	}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigShow([]string{"--config", path}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if strings.Contains(stdout.String(), "rmm_abcdefgh1234") {
		t.Fatalf("text output leaked the full token: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "dev-1") {
		t.Fatalf("expected device ID in output: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = cmdConfigShow([]string{"--config", path, "--json"}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatalf("output was not valid JSON: %v (%s)", err, stdout.String())
	}
	if strings.Contains(stdout.String(), "rmm_abcdefgh1234") {
		t.Fatalf("JSON output leaked the full token: %s", stdout.String())
	}
	if parsed["device_id"] != "dev-1" {
		t.Fatalf("got device_id %v, want dev-1", parsed["device_id"])
	}
}

func TestConfigShow_MissingFileIsConfigError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigShow([]string{"--config", "/nonexistent/config.local.json"}, &stdout, &stderr)
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError)", code, ExitConfigError)
	}
}

func TestConfigSetToken_UpdatesExistingConfigOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{
		URL: "https://romm.example.lan", Token: "rmm_old1234", DeviceID: "dev-1",
	}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigSetToken([]string{"--config", path, "--token", "rmm_newtoken5678"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}

	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("could not reload config: %v", err)
	}
	if cfg.Token != "rmm_newtoken5678" {
		t.Fatalf("token was not updated")
	}
	if cfg.URL != "https://romm.example.lan" || cfg.DeviceID != "dev-1" {
		t.Fatalf("set-token must not disturb other fields; got %+v", cfg)
	}
}

func TestConfigSetToken_MissingConfigIsConfigError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigSetToken([]string{"--config", "/nonexistent/config.local.json", "--token", "rmm_x"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError)", code, ExitConfigError)
	}
}

func TestConfigUsersList_NoAccountsYet_PrintsHint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if !strings.Contains(stdout.String(), "No RomM accounts known") {
		t.Fatalf("stdout = %q, want a hint that no accounts are known yet", stdout.String())
	}
}

func TestConfigUsersList_ShowsStatusAndDefaultMarker(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	cfg := &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "") // placeholder, no token
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "alice") || !strings.Contains(out, "fully configured") || !strings.Contains(out, "default") {
		t.Fatalf("stdout = %q, want alice marked fully configured + default (sole usable account)", out)
	}
	if !strings.Contains(out, "bob") || !strings.Contains(out, "doesn't have token") {
		t.Fatalf("stdout = %q, want bob marked as not having a token", out)
	}
}

func TestConfigUsersList_JSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	cfg := &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"--config", path, "--json"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	var parsed []map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatalf("output was not valid JSON: %v (%s)", err, stdout.String())
	}
	if len(parsed) != 1 || parsed[0]["username"] != "alice" || parsed[0]["has_token"] != true {
		t.Fatalf("parsed JSON = %+v, unexpected", parsed)
	}
	if strings.Contains(stdout.String(), "rmm_alice") {
		t.Fatalf("JSON output leaked the full token: %s", stdout.String())
	}
}

func TestConfigUsersRefresh_AddsPlaceholdersForNewUsers(t *testing.T) {
	srv := fakeUsersServer(t, "rmm_admin", rommclient.User{ID: 1, Username: "admin"}, []rommclient.User{
		{ID: 1, Username: "admin"},
		{ID: 2, Username: "bob"},
		{ID: 3, Username: "carol"},
	})

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	cfg := &rommclient.Config{URL: srv.URL, Token: "rmm_admin", PinnedCertSHA256: pinnedFingerprint(t, srv)}
	cfg.SetAccount("admin", 1, "rmm_admin")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"refresh", "--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}

	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(got.Accounts) != 3 {
		t.Fatalf("Accounts = %+v, want 3 (admin + 2 new placeholders)", got.Accounts)
	}
	bob, ok := got.AccountFor("bob")
	if !ok || bob.HasToken() {
		t.Fatalf("AccountFor(bob) = %+v, %v; want a tokenless placeholder", bob, ok)
	}
	admin, ok := got.AccountFor("admin")
	if !ok || admin.Token != "rmm_admin" {
		t.Fatalf("AccountFor(admin) = %+v, %v; refresh must not clobber an existing token", admin, ok)
	}
}

func TestConfigUsersRefresh_UsesExplicitTokenWhenNoSavedAccountHasOne(t *testing.T) {
	srv := fakeUsersServer(t, "rmm_bootstrap", rommclient.User{ID: 9, Username: "whoever"}, []rommclient.User{
		{ID: 1, Username: "alice"},
	})

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: srv.URL, Token: "rmm_notused", PinnedCertSHA256: pinnedFingerprint(t, srv)}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"refresh", "--config", path, "--token", "rmm_bootstrap"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, ok := got.AccountFor("alice"); !ok {
		t.Fatalf("Accounts = %+v, want alice discovered via the explicit -token", got.Accounts)
	}
}

func TestConfigUsersSetToken_SavesAccountWhenUsernameMatches(t *testing.T) {
	srv := fakeUsersServer(t, "rmm_bob", rommclient.User{ID: 2, Username: "bob"}, nil)

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: srv.URL, Token: "rmm_admin", PinnedCertSHA256: pinnedFingerprint(t, srv)}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"set-token", "bob", "--config", path, "--token", "rmm_bob"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if strings.Contains(stdout.String(), "rmm_bob") {
		t.Fatalf("stdout leaked the full token: %s", stdout.String())
	}

	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	bob, ok := got.AccountFor("bob")
	if !ok || bob.Token != "rmm_bob" || bob.UserID != 2 {
		t.Fatalf("AccountFor(bob) = %+v, %v, want {bob 2 rmm_bob}", bob, ok)
	}
}

func TestConfigUsersSetToken_RejectsUsernameMismatch(t *testing.T) {
	srv := fakeUsersServer(t, "rmm_actually_carol", rommclient.User{ID: 3, Username: "carol"}, nil)

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: srv.URL, Token: "rmm_admin", PinnedCertSHA256: pinnedFingerprint(t, srv)}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"set-token", "bob", "--config", path, "--token", "rmm_actually_carol"}, &stdout, &stderr, strings.NewReader(""))
	if code == ExitSuccess {
		t.Fatal("expected a nonzero exit code when the token belongs to a different username")
	}
	if !strings.Contains(stderr.String(), "carol") {
		t.Fatalf("stderr = %q, want it to mention the actual username the token belongs to", stderr.String())
	}
	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, ok := got.AccountFor("bob"); ok {
		t.Fatal("expected no \"bob\" account to have been saved after a username mismatch")
	}
}

func TestConfigUsersDefault_SetsActiveUsername(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	cfg := &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"default", "bob", "--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}

	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got.ActiveUsername != "bob" {
		t.Fatalf("ActiveUsername = %q, want bob", got.ActiveUsername)
	}
	if got.Token != "rmm_bob" {
		t.Fatalf("Token = %q, want mirrored from bob's account", got.Token)
	}
}

func TestConfigUsersDefault_UnknownUsernameFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"default", "nobody", "--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code == ExitSuccess {
		t.Fatal("expected a nonzero exit code for an unknown username")
	}
}

// --- cmdConfig's own dispatch --------------------------------------------

func TestCmdConfig_DispatchesToShow(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	var stdout, stderr bytes.Buffer
	code := cmdConfig([]string{"show", "--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if !strings.Contains(stdout.String(), "romm.example.lan") {
		t.Fatalf("stdout = %q, want the configured URL", stdout.String())
	}
}

func TestCmdConfig_DispatchesToInit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	var stdout, stderr bytes.Buffer
	code := cmdConfig([]string{"init", "--config", path, "--url", "https://romm.example.lan", "--token", "rmm_x"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected cmdConfig to have delegated to cmdConfigInit and written the file: %v", err)
	}
}

func TestCmdConfig_DispatchesToSetToken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_old"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	var stdout, stderr bytes.Buffer
	code := cmdConfig([]string{"set-token", "--config", path, "--token", "rmm_new12345"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	cfg, err := rommclient.LoadConfig(path)
	if err != nil || cfg.Token != "rmm_new12345" {
		t.Fatalf("expected cmdConfig to have delegated to cmdConfigSetToken: cfg=%+v err=%v", cfg, err)
	}
}

func TestCmdConfig_DispatchesToUsers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	var stdout, stderr bytes.Buffer
	code := cmdConfig([]string{"users", "--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if !strings.Contains(stdout.String(), "No RomM accounts known") {
		t.Fatalf("stdout = %q, want it to have delegated to cmdConfigUsersList", stdout.String())
	}
}

func TestCmdConfig_UnknownSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfig([]string{"frobnicate"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "frobnicate") {
		t.Fatalf("stderr = %q, want the unknown subcommand name", stderr.String())
	}
}

func TestCmdConfig_NoSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfig(nil, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}

// --- loadConfigOrDefault --------------------------------------------------

func TestLoadConfigOrDefault_EmptyPath_UsesDefaultConfigPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	wantPath := filepath.Join(dir, "arksync", "config.local.json")
	if err := rommclient.SaveConfig(wantPath, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	gotPath, cfg, err := loadConfigOrDefault("")
	if err != nil {
		t.Fatalf("loadConfigOrDefault: %v", err)
	}
	if gotPath != wantPath {
		t.Fatalf("got path %q, want %q", gotPath, wantPath)
	}
	if cfg.URL != "https://romm.example.lan" {
		t.Fatalf("got URL %q, unexpected", cfg.URL)
	}
}

func TestLoadConfigOrDefault_EmptyPath_DefaultConfigPathResolutionFails(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")

	if _, _, err := loadConfigOrDefault(""); err == nil {
		t.Fatal("expected an error when neither $XDG_CONFIG_HOME nor $HOME is set")
	}
}

// --- cmdConfigShow ---------------------------------------------------------

func TestCmdConfigShow_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigShow([]string{"--help"}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdConfigShow_RejectsUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigShow([]string{"--does-not-exist"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}

func TestCmdConfigShow_DeviceNotRegistered(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigShow([]string{"--config", path}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if !strings.Contains(stdout.String(), "not yet registered") {
		t.Fatalf("stdout = %q, want a clear \"not yet registered\" line", stdout.String())
	}
}

func TestCmdConfigShow_PinnedCertFieldsPrinted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{
		URL: "https://romm.example.lan", Token: "rmm_x", PinnedCertPath: "/etc/arksync/romm.pem",
	}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigShow([]string{"--config", path}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if !strings.Contains(stdout.String(), "/etc/arksync/romm.pem") {
		t.Fatalf("stdout = %q, want the pinned cert path printed", stdout.String())
	}
}

func TestCmdConfigShow_PinnedCertSHA256Printed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{
		URL: "https://romm.example.lan", Token: "rmm_x", PinnedCertSHA256: "deadbeef",
	}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigShow([]string{"--config", path}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if !strings.Contains(stdout.String(), "deadbeef") {
		t.Fatalf("stdout = %q, want the pinned cert fingerprint printed", stdout.String())
	}
}

// makeFileReadOnly chmods path to owner-read-only (0400), so a subsequent
// rommclient.SaveConfig(path, ...) fails at its os.OpenFile(O_WRONLY, ...)
// step — the one SaveConfig-overwrite failure mode reachable without
// needing to run as root (LoadConfig's own permission check only rejects
// wider-than-0600 modes, so 0400 still loads fine first).
func makeFileReadOnly(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o600) })
}

// --- cmdConfigInit -----------------------------------------------------

func TestCmdConfigInit_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigInit([]string{"--help"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdConfigInit_RejectsUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigInit([]string{"--does-not-exist"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}

func TestCmdConfigInit_DefaultConfigPath_Success(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	wantPath := filepath.Join(dir, "arksync", "config.local.json")

	var stdout, stderr bytes.Buffer
	code := cmdConfigInit([]string{"--url", "https://romm.example.lan", "--token", "rmm_x"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if !strings.Contains(stdout.String(), wantPath) {
		t.Fatalf("stdout = %q, want it to mention the default config path %q", stdout.String(), wantPath)
	}
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("expected a config file at the default path: %v", err)
	}
}

func TestCmdConfigInit_DefaultConfigPath_ResolutionFails(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")

	var stdout, stderr bytes.Buffer
	code := cmdConfigInit([]string{"--url", "https://romm.example.lan", "--token", "rmm_x"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError)", code, ExitConfigError)
	}
}

func TestCmdConfigInit_EmptyStdinToken_IsConfigError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")

	var stdout, stderr bytes.Buffer
	code := cmdConfigInit([]string{"--config", path, "--url", "https://romm.example.lan"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("no config file should have been written when no token was ever obtained")
	}
}

// TestCmdConfigInit_SaveConfigFailure forces rommclient.SaveConfig's own
// os.MkdirAll to fail (the parent segment "blocker" exists as a regular
// file, not a directory, so no directory can ever be created under it) —
// the one SaveConfig failure mode reachable without relying on root
// bypassing permission bits.
func TestCmdConfigInit_SaveConfigFailure(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	path := filepath.Join(blocker, "sub", "config.local.json")

	var stdout, stderr bytes.Buffer
	code := cmdConfigInit([]string{"--config", path, "--url", "https://romm.example.lan", "--token", "rmm_x"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

// --- cmdConfigSetToken ---------------------------------------------------

func TestCmdConfigSetToken_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigSetToken([]string{"--help"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdConfigSetToken_RejectsUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigSetToken([]string{"--does-not-exist"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}

func TestCmdConfigSetToken_SaveConfigFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_old"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	makeFileReadOnly(t, path)

	var stdout, stderr bytes.Buffer
	code := cmdConfigSetToken([]string{"--config", path, "--token", "rmm_new12345"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

func TestCmdConfigSetToken_EmptyStdin_IsConfigError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_old"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigSetToken([]string{"--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

func TestCmdConfigUsers_UnknownSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"frobnicate"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "frobnicate") {
		t.Fatalf("stderr = %q, want the unknown subcommand name", stderr.String())
	}
}

// --- cmdConfigUsersList ----------------------------------------------------

func TestCmdConfigUsersList_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersList([]string{"--help"}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdConfigUsersList_RejectsUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersList([]string{"--does-not-exist"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}

func TestCmdConfigUsersList_MissingConfigIsConfigError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersList([]string{"--config", "/nonexistent/config.local.json"}, &stdout, &stderr)
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError)", code, ExitConfigError)
	}
}

// --- cmdConfigUsersRefresh -------------------------------------------------

func TestCmdConfigUsersRefresh_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersRefresh([]string{"--help"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdConfigUsersRefresh_RejectsUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersRefresh([]string{"--does-not-exist"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}

func TestCmdConfigUsersRefresh_MissingConfigIsConfigError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersRefresh([]string{"--config", "/nonexistent/config.local.json"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError)", code, ExitConfigError)
	}
}

// TestCmdConfigUsersRefresh_FallsBackToLegacyTopLevelToken covers the
// legacy-Token fallback branch: no explicit -token flag and no Accounts at
// all yet (so UsableAccounts() is empty), but cfg.Token itself is set —
// refresh should use that rather than prompting for stdin.
func TestCmdConfigUsersRefresh_FallsBackToLegacyTopLevelToken(t *testing.T) {
	srv := fakeUsersServer(t, "rmm_legacy", rommclient.User{ID: 1, Username: "admin"}, []rommclient.User{
		{ID: 1, Username: "admin"},
	})

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: srv.URL, Token: "rmm_legacy", PinnedCertSHA256: pinnedFingerprint(t, srv)}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersRefresh([]string{"--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdConfigUsersRefresh_RejectsInsecureHTTPURL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "http://insecure.example.lan", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersRefresh([]string{"--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

func TestCmdConfigUsersRefresh_SaveConfigFailure(t *testing.T) {
	srv := fakeUsersServer(t, "rmm_admin", rommclient.User{ID: 1, Username: "admin"}, []rommclient.User{
		{ID: 1, Username: "admin"},
	})

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	cfg := &rommclient.Config{URL: srv.URL, Token: "rmm_admin", PinnedCertSHA256: pinnedFingerprint(t, srv)}
	cfg.SetAccount("admin", 1, "rmm_admin")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}
	makeFileReadOnly(t, path)

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersRefresh([]string{"--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

// Note: cmdConfigUsersRefresh's final fallback — reading a token from
// stdin when lookupToken is still "" after checking an explicit -token
// flag, every usable account, and cfg.Token — is not covered here. It's
// unreachable through loadConfigOrDefault as written: rommclient.LoadConfig
// calls Config.Validate(), which requires a non-empty top-level Token
// before a config file is accepted at all, so by the time
// cmdConfigUsersRefresh has a *rommclient.Config in hand, cfg.Token can
// never actually be empty. This is defensive dead code given that
// invariant, not a missing test seam.

// TestCmdConfigUsersRefresh_APIError_ClassifiesAsNetworkError covers
// ListUsers failing (an invalid/rejected token) mapping through
// classifyRommError to ExitNetworkError.
func TestCmdConfigUsersRefresh_APIError_ClassifiesAsNetworkError(t *testing.T) {
	srv := fakeUsersServer(t, "rmm_good", rommclient.User{ID: 1, Username: "admin"}, nil)

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: srv.URL, Token: "rmm_wrong", PinnedCertSHA256: pinnedFingerprint(t, srv)}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersRefresh([]string{"--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitNetworkError {
		t.Fatalf("got exit code %d, want %d (ExitNetworkError); stderr: %s", code, ExitNetworkError, stderr.String())
	}
}

// --- usersVerbUsage / popUsername ------------------------------------------

func TestPopUsername_NoArgs(t *testing.T) {
	username, rest, ok := popUsername(nil)
	if ok || username != "" || len(rest) != 0 {
		t.Fatalf("got (%q, %v, %v), want (\"\", [], false)", username, rest, ok)
	}
}

func TestPopUsername_LeadingFlag(t *testing.T) {
	_, rest, ok := popUsername([]string{"-token", "x"})
	if ok {
		t.Fatalf("got ok=true for a leading flag, want false")
	}
	if len(rest) != 2 || rest[0] != "-token" {
		t.Fatalf("got rest=%v, want args unchanged", rest)
	}
}

func TestPopUsername_LeadingUsername(t *testing.T) {
	username, rest, ok := popUsername([]string{"bob", "-token", "x"})
	if !ok || username != "bob" {
		t.Fatalf("got (%q, %v), want (\"bob\", true)", username, ok)
	}
	if len(rest) != 2 || rest[0] != "-token" || rest[1] != "x" {
		t.Fatalf("got rest=%v, want [-token x]", rest)
	}
}

func TestCmdConfigUsersSetToken_MissingUsername_PrintsUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"set-token"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "set-token") {
		t.Fatalf("stderr = %q, want usersVerbUsage's usage text mentioning set-token", stderr.String())
	}
}

func TestCmdConfigUsersDefault_MissingUsername_PrintsUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsers([]string{"default"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "default") {
		t.Fatalf("stderr = %q, want usersVerbUsage's usage text mentioning default", stderr.String())
	}
}

// --- cmdConfigUsersSetToken ------------------------------------------------

func TestCmdConfigUsersSetToken_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersSetToken([]string{"bob", "--help"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdConfigUsersSetToken_RejectsUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersSetToken([]string{"bob", "--does-not-exist"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}

func TestCmdConfigUsersSetToken_RejectsExtraPositionalArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersSetToken([]string{"bob", "extra-arg"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "set-token") {
		t.Fatalf("stderr = %q, want usersVerbUsage's text", stderr.String())
	}
}

func TestCmdConfigUsersSetToken_MissingConfigIsConfigError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersSetToken([]string{"bob", "--config", "/nonexistent/config.local.json", "--token", "rmm_x"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError)", code, ExitConfigError)
	}
}

func TestCmdConfigUsersSetToken_EmptyStdinToken_IsConfigError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_admin"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersSetToken([]string{"bob", "--config", path}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

func TestCmdConfigUsersSetToken_RejectsInsecureHTTPURL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "http://insecure.example.lan", Token: "rmm_admin"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersSetToken([]string{"bob", "--config", path, "--token", "rmm_bob"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

func TestCmdConfigUsersSetToken_SaveConfigFailure(t *testing.T) {
	srv := fakeUsersServer(t, "rmm_bob", rommclient.User{ID: 2, Username: "bob"}, nil)

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: srv.URL, Token: "rmm_admin", PinnedCertSHA256: pinnedFingerprint(t, srv)}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	makeFileReadOnly(t, path)

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersSetToken([]string{"bob", "--config", path, "--token", "rmm_bob"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

func TestCmdConfigUsersSetToken_ReadsTokenFromStdin(t *testing.T) {
	srv := fakeUsersServer(t, "rmm_frombstdin", rommclient.User{ID: 5, Username: "carol"}, nil)

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: srv.URL, Token: "rmm_admin", PinnedCertSHA256: pinnedFingerprint(t, srv)}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersSetToken([]string{"carol", "--config", path}, &stdout, &stderr, strings.NewReader("rmm_frombstdin\n"))
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdConfigUsersSetToken_APIError_ClassifiesAsNetworkError(t *testing.T) {
	srv := fakeUsersServer(t, "rmm_good", rommclient.User{ID: 1, Username: "bob"}, nil)

	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: srv.URL, Token: "rmm_admin", PinnedCertSHA256: pinnedFingerprint(t, srv)}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersSetToken([]string{"bob", "--config", path, "--token", "rmm_wrong"}, &stdout, &stderr, strings.NewReader(""))
	if code != ExitNetworkError {
		t.Fatalf("got exit code %d, want %d (ExitNetworkError); stderr: %s", code, ExitNetworkError, stderr.String())
	}
}

// --- cmdConfigUsersDefault ---------------------------------------------

func TestCmdConfigUsersDefault_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersDefault([]string{"bob", "--help"}, &stdout, &stderr)
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdConfigUsersDefault_RejectsUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersDefault([]string{"bob", "--does-not-exist"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}

func TestCmdConfigUsersDefault_RejectsExtraPositionalArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersDefault([]string{"bob", "extra-arg"}, &stdout, &stderr)
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
	if !strings.Contains(stderr.String(), "default") {
		t.Fatalf("stderr = %q, want usersVerbUsage's text", stderr.String())
	}
}

func TestCmdConfigUsersDefault_SaveConfigFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	cfg := &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}
	makeFileReadOnly(t, path)

	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersDefault([]string{"bob", "--config", path}, &stdout, &stderr)
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

func TestCmdConfigUsersDefault_MissingConfigIsConfigError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdConfigUsersDefault([]string{"bob", "--config", "/nonexistent/config.local.json"}, &stdout, &stderr)
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError)", code, ExitConfigError)
	}
}

// --- classifyRommError -----------------------------------------------------

func TestClassifyRommError(t *testing.T) {
	if got := classifyRommError(&rommclient.APIError{Kind: rommclient.KindAuth}); got != ExitNetworkError {
		t.Errorf("APIError should classify as ExitNetworkError, got %d", got)
	}
	if got := classifyRommError(errors.New("something else")); got != ExitGeneralError {
		t.Errorf("a generic error should classify as ExitGeneralError, got %d", got)
	}
}

// --- readTokenFromStdin ----------------------------------------------------

func TestReadTokenFromStdin_EOF_IsError(t *testing.T) {
	var stderr bytes.Buffer
	_, err := readTokenFromStdin(strings.NewReader(""), &stderr)
	if err == nil {
		t.Fatal("expected an error when stdin has no input at all")
	}
	if stderr.Len() == 0 {
		t.Fatal("expected the \"enter token\" prompt to still be printed")
	}
}

func TestReadTokenFromStdin_WhitespaceOnlyLine_IsError(t *testing.T) {
	var stderr bytes.Buffer
	_, err := readTokenFromStdin(strings.NewReader("   \n"), &stderr)
	if err == nil {
		t.Fatal("expected an error for a whitespace-only line")
	}
}

func TestReadTokenFromStdin_TrimsWhitespace(t *testing.T) {
	var stderr bytes.Buffer
	got, err := readTokenFromStdin(strings.NewReader("  rmm_abc123  \n"), &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "rmm_abc123" {
		t.Fatalf("got %q, want rmm_abc123", got)
	}
}

// erroringReader always fails its Read, so bufio.Scanner.Err() returns a
// non-nil, non-EOF error — exercising readTokenFromStdin's genuine
// read-error branch, as opposed to a clean EOF with nothing read.
type erroringReader struct{}

func (erroringReader) Read(p []byte) (int, error) {
	return 0, errors.New("simulated stdin read failure")
}

func TestReadTokenFromStdin_ReadError(t *testing.T) {
	var stderr bytes.Buffer
	_, err := readTokenFromStdin(erroringReader{}, &stderr)
	if err == nil {
		t.Fatal("expected an error when the underlying reader fails")
	}
	if !strings.Contains(err.Error(), "simulated stdin read failure") {
		t.Fatalf("err = %v, want it to wrap the underlying read error", err)
	}
}
