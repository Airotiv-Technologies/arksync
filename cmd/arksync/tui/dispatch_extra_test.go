package tui

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arksync/internal/rommclient"

	tea "github.com/charmbracelet/bubbletea"
)

// withUnavailableDefaultConfigDir makes rommclient.DefaultConfigPath() (and
// so every resolveConfigPath/resolveConfigPathOverride call that falls back
// to it, i.e. every command run with an empty m.configPath and no --config
// override) fail the same way it would on a machine with neither
// $XDG_CONFIG_HOME nor $HOME set — os.UserConfigDir's own error in that
// case. t.Setenv restores both afterward.
func withUnavailableDefaultConfigDir(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
}

// TestDispatch_ResolveConfigPath_Unavailable_ReportsErrorEverywhere covers
// every dispatch-level command that falls back to
// rommclient.DefaultConfigPath() when neither m.configPath nor a --config
// override is given, and that default itself can't be resolved (no
// $XDG_CONFIG_HOME/$HOME) — resolveConfigPath/resolveConfigPathOverride's own
// error branch, reached from several different call sites.
func TestDispatch_ResolveConfigPath_Unavailable_ReportsErrorEverywhere(t *testing.T) {
	withUnavailableDefaultConfigDir(t)

	for _, cmdLine := range []string{
		"config show",
		"devices",
		"config users",
		"config users refresh",
		"config users default bob",
	} {
		t.Run(cmdLine, func(t *testing.T) {
			m := New()
			m, cmd := m.dispatch(cmdLine)
			m = runCmd(t, m, cmd)
			if !strings.Contains(m.transcriptContent, "config dir") {
				t.Fatalf("transcript = %q, want the unresolvable-config-dir error", m.transcriptContent)
			}
		})
	}
}

// TestDispatch_ConfigUsersSetToken_ResolveConfigPath_Unavailable covers the
// same resolveConfigPathOverride error branch, but reached from inside the
// token prompt's own continuation (startAddAccountToken), not synchronously
// from dispatch.
func TestDispatch_ConfigUsersSetToken_ResolveConfigPath_Unavailable(t *testing.T) {
	withUnavailableDefaultConfigDir(t)

	m := New()
	m, _ = m.dispatch("config users set-token bob")
	if m.prompt == nil {
		t.Fatal("expected a token prompt for bob")
	}
	updated, _ := m.updatePromptWithFreeText("rmm_bobtoken1234")
	m = updated

	if !strings.Contains(m.transcriptContent, "config dir") {
		t.Fatalf("transcript = %q, want the unresolvable-config-dir error", m.transcriptContent)
	}
}

// TestDispatch_ConfigInit_ResolveConfigPath_Unavailable_FinishStep covers
// finishConfigInit's own resolveConfigPath call (separate from
// startConfigInit's, which silently falls through to startConfigInitFlow on
// error rather than reporting anything — see startConfigInit's doc comment).
func TestDispatch_ConfigInit_ResolveConfigPath_Unavailable_FinishStep(t *testing.T) {
	withUnavailableDefaultConfigDir(t)

	m := New()
	m, _ = m.dispatch("config init")
	m = m.selectPromptOption(t, "https")
	updated, _ := m.updatePromptWithFreeText("romm.local")
	m = updated
	updated, _ = m.updatePromptWithFreeText("rmm_abcdefgh1234")
	m = updated

	if !strings.Contains(m.transcriptContent, "config dir") {
		t.Fatalf("transcript = %q, want the unresolvable-config-dir error", m.transcriptContent)
	}
}

// TestDispatch_SetToken_ResolveConfigPath_Unavailable covers startSetToken's
// own resolveConfigPath call, reached from inside its token prompt's
// continuation.
func TestDispatch_SetToken_ResolveConfigPath_Unavailable(t *testing.T) {
	withUnavailableDefaultConfigDir(t)

	m := New()
	m, _ = m.dispatch("config set-token")
	updated, _ := m.updatePromptWithFreeText("rmm_newtoken5678")
	m = updated

	if !strings.Contains(m.transcriptContent, "config dir") {
		t.Fatalf("transcript = %q, want the unresolvable-config-dir error", m.transcriptContent)
	}
}

// TestSync_ResolveConfigPath_Unavailable_ReportsError covers startSync's own
// resolveConfigPathOverride error branch — the sync.go counterpart of
// TestDispatch_ResolveConfigPath_Unavailable_ReportsErrorEverywhere above.
func TestSync_ResolveConfigPath_Unavailable_ReportsError(t *testing.T) {
	withUnavailableDefaultConfigDir(t)

	m := New()
	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "config dir") {
		t.Fatalf("transcript = %q, want the unresolvable-config-dir error", m.transcriptContent)
	}
}

// TestDispatch_EmptyLine_ReturnsUnchanged covers dispatch's own
// "no tokens at all" guard — submit() already filters this out before ever
// calling dispatch, so dispatch itself is called directly here (white-box)
// to exercise it.
func TestDispatch_EmptyLine_ReturnsUnchanged(t *testing.T) {
	m := New()
	before := m.transcriptContent

	updated, cmd := m.dispatch("   ")

	if cmd != nil {
		t.Fatal("expected no command")
	}
	if updated.transcriptContent != before {
		t.Fatalf("transcript changed: %q", updated.transcriptContent)
	}
}

// TestDispatch_ConfigUsers_DeclineAddingPlaceholderToken_DoesNothing covers
// runConfigUsers's own "answered no" branch of its add-a-token prompt.
func TestDispatch_ConfigUsers_DeclineAddingPlaceholderToken_DoesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	m := New()
	m.configPath = path
	m, _ = m.dispatch("config users")
	if m.prompt == nil {
		t.Fatal("expected a prompt offering to add bob's token")
	}

	m = m.selectPromptOption(t, "no")

	if m.prompt != nil {
		t.Fatal("expected no further prompt after declining")
	}
	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if bob, ok := got.AccountFor("bob"); !ok || bob.HasToken() {
		t.Fatalf("AccountFor(bob) = %+v, %v; want it to remain a tokenless placeholder", bob, ok)
	}
}

// TestDispatch_ConfigUsersRefresh_ListUsersFails_ReportsError covers
// onUsersRefreshed's own err != nil branch.
func TestDispatch_ConfigUsersRefresh_ListUsersFails_ReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	m := New().withFakeVerifier(nil) // ListROMs ok; ListUsers left unconfigured (fails)
	m.configPath = path
	m, cmd := m.dispatch("config users refresh")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, errNoListUsers.Error()) {
		t.Fatalf("transcript = %q, want the ListUsers failure reported", m.transcriptContent)
	}
}

// TestDispatch_ConfigUsersDefault_MissingConfig_ReportsHint covers
// runConfigUsersDefault's own LoadConfig error branch.
func TestDispatch_ConfigUsersDefault_MissingConfig_ReportsHint(t *testing.T) {
	m := New()
	m.configPath = filepath.Join(t.TempDir(), "does-not-exist.json")
	m, _ = m.dispatch("config users default bob")

	if !strings.Contains(m.transcriptContent, "config init") {
		t.Fatalf("transcript = %q, want a hint to run config init", m.transcriptContent)
	}
}

// TestDispatch_ConfigInit_EmptyAddress_ReportsError covers
// startConfigInitFlow's own blank-address guard.
func TestDispatch_ConfigInit_EmptyAddress_ReportsError(t *testing.T) {
	m := New().withFakeVerifier(nil)
	m.configPath = filepath.Join(t.TempDir(), "config.json")
	m, _ = m.dispatch("config init")
	m = m.selectPromptOption(t, "https")

	updated, _ := m.updatePromptWithFreeText("   ") // trims to empty
	m = updated

	if !strings.Contains(m.transcriptContent, "empty") {
		t.Fatalf("transcript = %q, want an empty-address error", m.transcriptContent)
	}
	if m.prompt != nil {
		t.Fatal("expected no further prompt after a blank address")
	}
}

// TestDispatch_ConfigInit_EmptyToken_ReportsError covers finishConfigInit's
// own blank-token guard.
func TestDispatch_ConfigInit_EmptyToken_ReportsError(t *testing.T) {
	m := New().withFakeVerifier(nil)
	m.configPath = filepath.Join(t.TempDir(), "config.json")
	m, _ = m.dispatch("config init")
	m = m.selectPromptOption(t, "https")
	updated, _ := m.updatePromptWithFreeText("romm.local")
	m = updated

	updated, _ = m.updatePromptWithFreeText("   ")
	m = updated

	if !strings.Contains(m.transcriptContent, "empty") {
		t.Fatalf("transcript = %q, want an empty-token error", m.transcriptContent)
	}
}

// TestDispatch_SetToken_EmptyToken_ReportsError covers startSetToken's own
// blank-token guard.
func TestDispatch_SetToken_EmptyToken_ReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	m := New()
	m.configPath = path
	m, _ = m.dispatch("config set-token")

	updated, _ := m.updatePromptWithFreeText("   ")
	m = updated

	if !strings.Contains(m.transcriptContent, "empty") {
		t.Fatalf("transcript = %q, want an empty-token error", m.transcriptContent)
	}
}

// TestDispatch_SetToken_MissingConfig_ReportsHint covers startSetToken's own
// LoadConfig error branch.
func TestDispatch_SetToken_MissingConfig_ReportsHint(t *testing.T) {
	m := New()
	m.configPath = filepath.Join(t.TempDir(), "does-not-exist.json")
	m, _ = m.dispatch("config set-token")

	updated, _ := m.updatePromptWithFreeText("rmm_newtoken5678")
	m = updated

	if !strings.Contains(m.transcriptContent, "config init") {
		t.Fatalf("transcript = %q, want a hint to run config init", m.transcriptContent)
	}
}

func TestMaskToken(t *testing.T) {
	cases := []struct {
		name  string
		token string
		want  string
	}{
		{name: "empty token", token: "", want: "(none)"},
		{name: "short token below minShown", token: "rmm_abc", want: "****"},
		{name: "rmm_ prefixed token", token: "rmm_abcdefgh1234", want: "rmm_****...1234"},
		{name: "non-rmm_ prefixed token uses its own first 4 chars", token: "sk-abcdefgh1234", want: "sk-a****...1234"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := maskToken(tc.token); got != tc.want {
				t.Errorf("maskToken(%q) = %q, want %q", tc.token, got, tc.want)
			}
		})
	}
}

func TestParseConfigOnlyArgs_BadFlag_ReturnsParseError(t *testing.T) {
	if _, err := parseConfigOnlyArgs([]string{"--bogus"}); err == nil {
		t.Fatal("expected a flag-parse error for an unrecognized flag")
	}
}

func TestDispatch_Devices_BadFlag_ReportsParseError(t *testing.T) {
	m := New()
	m, _ = m.dispatch("devices --bogus")

	if !strings.Contains(m.transcriptContent, "flag provided but not defined") {
		t.Fatalf("transcript = %q, want the flag-parse error", m.transcriptContent)
	}
}

func TestDispatch_Devices_NoConfigFile_ReportsHint(t *testing.T) {
	m := New()
	m.configPath = filepath.Join(t.TempDir(), "does-not-exist.json")

	m, _ = m.dispatch("devices")

	if !strings.Contains(m.transcriptContent, "config init") {
		t.Fatalf("transcript = %q, want a hint to run config init", m.transcriptContent)
	}
}

func TestParseWatchInstallArgs_BadFlag_ReturnsParseError(t *testing.T) {
	if _, _, err := parseWatchInstallArgs([]string{"--bogus"}); err == nil {
		t.Fatal("expected a flag-parse error for an unrecognized flag")
	}
}

func TestParseWatchInstallArgs_GamesFlag_UnknownPlatform_Errors(t *testing.T) {
	if _, _, err := parseWatchInstallArgs([]string{"-g", "not-a-real-platform"}); err == nil {
		t.Fatal("expected an unknown-platform-type error")
	}
}

func TestParseWatchInstallArgs_SavesFlag_UnknownPlatform_Errors(t *testing.T) {
	if _, _, err := parseWatchInstallArgs([]string{"-s", "not-a-real-platform"}); err == nil {
		t.Fatal("expected an unknown-platform-type error")
	}
}

func TestParseWatchInstallArgs_AllBare_SetsNoDirection(t *testing.T) {
	_, syncArgs, err := parseWatchInstallArgs([]string{"--all"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := []string{"--all"}; !equalStrings(syncArgs, want) {
		t.Fatalf("syncArgs = %v, want %v", syncArgs, want)
	}
}

func TestParseWatchInstallArgs_AllWithRomm_SetsDirection(t *testing.T) {
	_, syncArgs, err := parseWatchInstallArgs([]string{"--all", "romm"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := []string{"--all", "romm"}; !equalStrings(syncArgs, want) {
		t.Fatalf("syncArgs = %v, want %v", syncArgs, want)
	}
}

func TestParseWatchInstallArgs_AllWithUnknownOrigin_Errors(t *testing.T) {
	if _, _, err := parseWatchInstallArgs([]string{"--all", "xbox"}); err == nil {
		t.Fatal("expected an unknown --all origin error")
	}
}

func TestParseWatchInstallArgs_AllWithMultipleOrigins_Errors(t *testing.T) {
	if _, _, err := parseWatchInstallArgs([]string{"--all", "romm", "ark"}); err == nil {
		t.Fatal("expected an error for more than one --all origin")
	}
}

func TestDispatch_ConfigInit_ExtraArgs_ReportsUnknown(t *testing.T) {
	m := New()
	m, _ = m.dispatch("config init extra")

	if !strings.Contains(m.transcriptContent, "unknown command") {
		t.Fatalf("transcript = %q, want an unknown-command error", m.transcriptContent)
	}
	if m.prompt != nil {
		t.Fatal("expected no prompt to have started")
	}
}

func TestDispatch_ConfigSetToken_ExtraArgs_ReportsUnknown(t *testing.T) {
	m := New()
	m, _ = m.dispatch("config set-token extra")

	if !strings.Contains(m.transcriptContent, "unknown command") {
		t.Fatalf("transcript = %q, want an unknown-command error", m.transcriptContent)
	}
	if m.prompt != nil {
		t.Fatal("expected no prompt to have started")
	}
}

func TestDispatch_ConfigUsers_BadFlag_ReportsParseError(t *testing.T) {
	m := New()
	m, _ = m.dispatch("config users --bogus")

	if !strings.Contains(m.transcriptContent, "flag provided but not defined") {
		t.Fatalf("transcript = %q, want the flag-parse error", m.transcriptContent)
	}
}

func TestDispatch_ConfigUsersRefresh_BadFlag_ReportsParseError(t *testing.T) {
	m := New()
	m, _ = m.dispatch("config users refresh --bogus")

	if !strings.Contains(m.transcriptContent, "flag provided but not defined") {
		t.Fatalf("transcript = %q, want the flag-parse error", m.transcriptContent)
	}
}

func TestDispatch_ConfigUsersRefresh_MissingConfig_ReportsHint(t *testing.T) {
	m := New()
	m.configPath = filepath.Join(t.TempDir(), "does-not-exist.json")
	m, cmd := m.dispatch("config users refresh")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "config init") {
		t.Fatalf("transcript = %q, want a hint to run config init", m.transcriptContent)
	}
}

func TestDispatch_ConfigUsersDefault_MissingUsername_ReportsUsage(t *testing.T) {
	m := New()
	m, _ = m.dispatch("config users default")

	if !strings.Contains(m.transcriptContent, "usage") {
		t.Fatalf("transcript = %q, want a usage hint", m.transcriptContent)
	}
}

func TestDispatch_WatchUninstall_ExtraArgs_ReportsUnknown(t *testing.T) {
	m := New()
	m, _ = m.dispatch("watch uninstall extra")

	if !strings.Contains(m.transcriptContent, "unknown command") {
		t.Fatalf("transcript = %q, want an unknown-command error", m.transcriptContent)
	}
}

func TestDispatch_KeepLocalAll_ExtraArgs_ReportsUnknown(t *testing.T) {
	m := New()
	m, _ = m.dispatch("keep-local-all extra")

	if !strings.Contains(m.transcriptContent, "unknown command") {
		t.Fatalf("transcript = %q, want an unknown-command error", m.transcriptContent)
	}
}

func TestDispatch_KeepRemoteAll_ExtraArgs_ReportsUnknown(t *testing.T) {
	m := New()
	m, _ = m.dispatch("keep-remote-all extra")

	if !strings.Contains(m.transcriptContent, "unknown command") {
		t.Fatalf("transcript = %q, want an unknown-command error", m.transcriptContent)
	}
}

func TestDispatch_SkipAll_ExtraArgs_ReportsUnknown(t *testing.T) {
	m := New()
	m, _ = m.dispatch("skip-all extra")

	if !strings.Contains(m.transcriptContent, "unknown command") {
		t.Fatalf("transcript = %q, want an unknown-command error", m.transcriptContent)
	}
}

func TestDispatch_Help_ExtraArgs_ReportsUnknown(t *testing.T) {
	m := New()
	m, _ = m.dispatch("help extra")

	if !strings.Contains(m.transcriptContent, "unknown command") {
		t.Fatalf("transcript = %q, want an unknown-command error", m.transcriptContent)
	}
}

// TestDispatch_ConfigUsersSetToken_EmptyTokenAnswer_ReportsItWithoutSaving
// covers startAddAccountToken's own "answer is blank" guard — separate from
// Prompt's own empty-Enter resolution (which is allowed; validation here is
// this flow's job, same as finishConfigInit/startSetToken's own empty-token
// checks).
func TestDispatch_ConfigUsersSetToken_EmptyTokenAnswer_ReportsItWithoutSaving(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	m := New()
	m.configPath = path
	m, _ = m.dispatch("config users set-token bob")
	if m.prompt == nil {
		t.Fatal("expected a token prompt for bob")
	}

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // submit with nothing typed
	m = updated.(Model)

	if !strings.Contains(m.transcriptContent, "empty") {
		t.Fatalf("transcript = %q, want an empty-token error", m.transcriptContent)
	}
	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, ok := got.AccountFor("bob"); ok {
		t.Fatal("expected no account to have been created for an empty token")
	}
}

// TestDispatch_ConfigUsersSetToken_LoadConfigFails_ReportsError covers
// startAddAccountToken's continuation hitting a LoadConfig failure that
// resolveConfigPathOverride itself didn't (the override path resolves fine —
// it's just not a usable config file by the time the token is submitted).
func TestDispatch_ConfigUsersSetToken_LoadConfigFails_ReportsError(t *testing.T) {
	m := New()
	m.configPath = t.TempDir() // a directory, not a config file
	m, _ = m.dispatch("config users set-token bob")
	if m.prompt == nil {
		t.Fatal("expected a token prompt for bob")
	}

	updated, _ := m.updatePromptWithFreeText("rmm_bobtoken1234")
	m = updated

	if !strings.Contains(m.transcriptContent, "config") {
		t.Fatalf("transcript = %q, want a config error", m.transcriptContent)
	}
}

// TestDispatch_ConfigUsersSetToken_CurrentUserVerifyFails_ReportsError
// covers onAccountTokenVerified's own err != nil branch: CurrentUser itself
// failing (not just a username mismatch, which
// TestDispatch_ConfigUsers_AddToken_RejectsUsernameMismatch already covers).
func TestDispatch_ConfigUsersSetToken_CurrentUserVerifyFails_ReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	m := New().withFakeVerifier(nil) // ListROMs ok; CurrentUser left unconfigured (fails)
	m.configPath = path
	m, _ = m.dispatch("config users set-token bob")
	updated, _ := m.updatePromptWithFreeText("rmm_bobtoken1234")
	m = updated

	if !strings.Contains(m.transcriptContent, errNoCurrentUser.Error()) {
		t.Fatalf("transcript = %q, want the CurrentUser verification failure", m.transcriptContent)
	}
	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, ok := got.AccountFor("bob"); ok {
		t.Fatal("expected no account saved when verification itself failed")
	}
}

// chmodReadOnly makes path read-only (owner read permission only) and
// registers a cleanup restoring a writable mode, so t.TempDir()'s own
// cleanup can still remove it.
func chmodReadOnly(t *testing.T, path string) {
	t.Helper()
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

// TestDispatch_ConfigUsersSetToken_SaveConfigFails_ReportsError covers
// onAccountTokenVerified's SaveConfig error branch: verification succeeds,
// but persisting the newly-verified token fails (file no longer writable).
func TestDispatch_ConfigUsersSetToken_SaveConfigFails_ReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	chmodReadOnly(t, path)

	m := New().withFakeVerifierAndAccount(nil, rommclient.User{ID: 1, Username: "bob"}, nil)
	m.configPath = path
	m, _ = m.dispatch("config users set-token bob")
	updated, _ := m.updatePromptWithFreeText("rmm_bobtoken1234")
	m = updated

	if !strings.Contains(m.transcriptContent, "permission denied") {
		t.Fatalf("transcript = %q, want a permission error from the failed save", m.transcriptContent)
	}
}

// TestDispatch_ConfigUsersRefresh_SaveConfigFails_ReportsError covers
// onUsersRefreshed's SaveConfig error branch, the refresh flow's counterpart
// to the set-token test above.
func TestDispatch_ConfigUsersRefresh_SaveConfigFails_ReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}
	chmodReadOnly(t, path)

	m := New().withFakeVerifierAndAccount(nil, rommclient.User{ID: 1, Username: "alice"},
		[]rommclient.User{{ID: 1, Username: "alice"}, {ID: 2, Username: "bob"}})
	m.configPath = path
	m, cmd := m.dispatch("config users refresh")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "permission denied") {
		t.Fatalf("transcript = %q, want a permission error from the failed save", m.transcriptContent)
	}
}

// TestDispatch_ConfigUsersDefault_SaveConfigFails_ReportsError covers
// runConfigUsersDefault's own SaveConfig error branch.
func TestDispatch_ConfigUsersDefault_SaveConfigFails_ReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}
	chmodReadOnly(t, path)

	m := New()
	m.configPath = path
	m, _ = m.dispatch("config users default bob")

	if !strings.Contains(m.transcriptContent, "permission denied") {
		t.Fatalf("transcript = %q, want a permission error from the failed save", m.transcriptContent)
	}
}

// TestDispatch_ConfigInit_SaveConfigFails_ReportsError covers
// onConfigInitVerified's SaveConfig error branch: verification succeeds, but
// the destination directory isn't writable (no pre-existing config file to
// chmod, since this is a fresh init — so the directory itself is made
// read-only instead).
func TestDispatch_ConfigInit_SaveConfigFails_ReportsError(t *testing.T) {
	dir := t.TempDir()
	chmodReadOnly(t, dir)

	m := New().withFakeVerifier(nil) // connection succeeds
	m.configPath = filepath.Join(dir, "config.json")
	m, _ = m.dispatch("config init")
	m = m.selectPromptOption(t, "https")
	updated, _ := m.updatePromptWithFreeText("romm.local")
	m = updated
	updated, _ = m.updatePromptWithFreeText("rmm_abcdefgh1234")
	m = updated

	if !strings.Contains(m.transcriptContent, "permission denied") {
		t.Fatalf("transcript = %q, want a permission error from the failed save", m.transcriptContent)
	}
}

// TestDispatch_SetToken_SaveConfigFails_ReportsError covers
// onSetTokenVerified's SaveConfig error branch.
func TestDispatch_SetToken_SaveConfigFails_ReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_oldtoken1234"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	chmodReadOnly(t, path)

	m := New().withFakeVerifier(nil)
	m.configPath = path
	m, _ = m.dispatch("config set-token")
	updated, _ := m.updatePromptWithFreeText("rmm_newtoken5678")
	m = updated

	if !strings.Contains(m.transcriptContent, "permission denied") {
		t.Fatalf("transcript = %q, want a permission error from the failed save", m.transcriptContent)
	}
}

// TestVerifyAccountTokenCmd_NilNewClient_UsesRealClient covers the
// production default (m.newClient == nil, meaning "use the real
// rommclient.NewClientFromConfig") — every other test of this seam supplies
// a fake. Pointed at a closed local port so the real client's CurrentUser
// call fails fast (connection refused) with no real network dependency.
func TestVerifyAccountTokenCmd_NilNewClient_UsesRealClient(t *testing.T) {
	addr := closedLocalAddr(t)
	cfg := &rommclient.Config{URL: "http://" + addr, Token: "rmm_abcdefgh1234"}

	cmd := verifyAccountTokenCmd(cfg, "/tmp/unused.json", "bob", "rmm_abcdefgh1234", nil,
		func(m Model, cfg *rommclient.Config, path, username, token string, me rommclient.User, err error) Model {
			if err == nil {
				t.Fatal("expected the real client to fail against a closed port")
			}
			return m.appendOutput("done: " + err.Error())
		},
	)
	msg := cmd()
	result, ok := msg.(accountTokenVerifiedMsg)
	if !ok {
		t.Fatalf("got %T, want accountTokenVerifiedMsg", msg)
	}
	if result.err == nil {
		t.Fatal("expected an error from the real client against a closed port")
	}
}

// TestRefreshUsersCmd_NilNewClient_UsesRealClient is
// TestVerifyAccountTokenCmd_NilNewClient_UsesRealClient's counterpart for
// refreshUsersCmd's own nil-newClient default.
func TestRefreshUsersCmd_NilNewClient_UsesRealClient(t *testing.T) {
	addr := closedLocalAddr(t)
	cfg := &rommclient.Config{URL: "http://" + addr, Token: "rmm_abcdefgh1234"}

	cmd := refreshUsersCmd(cfg, "/tmp/unused.json", "rmm_abcdefgh1234", nil,
		func(m Model, cfg *rommclient.Config, path string, users []rommclient.User, err error) Model { return m },
	)
	msg := cmd()
	result, ok := msg.(usersRefreshedMsg)
	if !ok {
		t.Fatalf("got %T, want usersRefreshedMsg", msg)
	}
	if result.err == nil {
		t.Fatal("expected an error from the real client against a closed port")
	}
}

// TestVerifyConnectionCmd_NilNewClient_UsesRealClient is the config
// init/set-token counterpart of the two tests above, for verifyConnectionCmd
// itself.
func TestVerifyConnectionCmd_NilNewClient_UsesRealClient(t *testing.T) {
	addr := closedLocalAddr(t)
	cfg := &rommclient.Config{URL: "http://" + addr, Token: "rmm_abcdefgh1234"}

	cmd := verifyConnectionCmd(cfg, "/tmp/unused.json", nil,
		func(m Model, cfg *rommclient.Config, path string, err error, disc accountDiscovery) Model { return m },
	)
	msg := cmd()
	result, ok := msg.(configVerifiedMsg)
	if !ok {
		t.Fatalf("got %T, want configVerifiedMsg", msg)
	}
	if result.err == nil {
		t.Fatal("expected an error from the real client against a closed port")
	}
}

// closedLocalAddr returns a "host:port" string that is guaranteed to have
// nothing listening on it: a real listener is opened and then immediately
// closed, so connecting to it fails fast with "connection refused" — no real
// network dependency, and no risk of flakily hitting something else that
// happens to be listening on a hardcoded port.
func closedLocalAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("closing listener: %v", err)
	}
	return addr
}
