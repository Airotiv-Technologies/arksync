package tui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"arksync/internal/rommclient"
	"arksync/internal/watcher"

	tea "github.com/charmbracelet/bubbletea"
)

// fakeConfigVerifier is the tui package's own side of the configVerifier
// seam (dispatch.go) — the same unit-test pattern cmd/arksync's
// engine_iface.go documents for SyncEngine: lets config init/set-token's
// tests exercise "verify before persisting" without a real (or even
// fake-HTTPS) RomM server. CurrentUser/ListUsers default to erroring out
// (errNoCurrentUser/errNoListUsers) so tests that don't care about account
// discovery — the overwhelming majority — get the pre-discovery behavior
// (accountDiscovery.ok stays false, nothing extra gets saved or reported)
// without having to configure anything.
type fakeConfigVerifier struct {
	err error

	me    rommclient.User
	meErr error

	users    []rommclient.User
	usersErr error
}

var (
	errNoCurrentUser = errors.New("fakeConfigVerifier: CurrentUser not configured")
	errNoListUsers   = errors.New("fakeConfigVerifier: ListUsers not configured")
)

func (f fakeConfigVerifier) ListROMs(ctx context.Context) ([]rommclient.ROM, error) {
	return nil, f.err
}

func (f fakeConfigVerifier) CurrentUser(ctx context.Context) (rommclient.User, error) {
	if f.meErr != nil {
		return rommclient.User{}, f.meErr
	}
	return f.me, nil
}

func (f fakeConfigVerifier) ListUsers(ctx context.Context) ([]rommclient.User, error) {
	if f.usersErr != nil {
		return nil, f.usersErr
	}
	return f.users, nil
}

// withFakeVerifier sets m.newClient to always hand back a fake
// configVerifier whose ListROMs returns err (nil for "connection succeeds")
// and whose CurrentUser/ListUsers are left unconfigured (discovery off) —
// see fakeConfigVerifier's doc comment.
func (m Model) withFakeVerifier(err error) Model {
	m.newClient = func(cfg *rommclient.Config) (configVerifier, error) {
		return fakeConfigVerifier{err: err, meErr: errNoCurrentUser, usersErr: errNoListUsers}, nil
	}
	return m
}

// withFakeVerifierAndAccount is withFakeVerifier plus a working
// CurrentUser/ListUsers, for the tests that specifically exercise account
// discovery during config init/set-token.
func (m Model) withFakeVerifierAndAccount(err error, me rommclient.User, users []rommclient.User) Model {
	m.newClient = func(cfg *rommclient.Config) (configVerifier, error) {
		return fakeConfigVerifier{err: err, me: me, users: users}, nil
	}
	return m
}

// updatePromptWithFreeText drives the active free-text prompt the way a
// human would: each rune of text, then Enter to submit it. No leading Enter
// to "start typing" — config init/set-token's prompts have no options, so
// NewPrompt already starts them in typing mode (see prompt.go's NewPrompt
// doc comment: otherwise typing right after the prompt appears does
// nothing, which looks like the shell has frozen).
//
// If submitting produces a tea.Cmd (finishConfigInit/startSetToken's
// connection verification), it's run synchronously here and its message fed
// straight back through Update — the real tea.Program would do this too,
// just asynchronously; tests don't need the asynchrony, only the end state.
func (m Model) updatePromptWithFreeText(text string) (Model, tea.Cmd) {
	var updated tea.Model
	var cmd tea.Cmd
	for _, r := range text {
		updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
	}
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if cmd != nil {
		updated, cmd = m.Update(cmd())
		m = updated.(Model)
	}
	return m, cmd
}

// selectPromptOption drives the active option-based prompt by moving the
// cursor down until it reaches the option labeled label, then pressing
// Enter — for prompts with no free text (e.g. startConfigInit's protocol
// picker), which updatePromptWithFreeText can't drive.
func (m Model) selectPromptOption(t *testing.T, label string) Model {
	t.Helper()
	if m.prompt == nil {
		t.Fatal("selectPromptOption: no active prompt")
	}
	for _, opt := range m.prompt.Options {
		if opt.Label == label {
			break
		}
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m = updated.(Model)
	}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return updated.(Model)
}

// selectPromptOptionCmd is selectPromptOption plus the resolving Enter's own
// tea.Cmd, for the (rarer) case where that specific selection's continuation
// returns real work to run — e.g. sync's account picker's final "always
// sync this account?" answer kicking off buildPlanCmd — which plain
// selectPromptOption would otherwise silently discard.
func (m Model) selectPromptOptionCmd(t *testing.T, label string) (Model, tea.Cmd) {
	t.Helper()
	if m.prompt == nil {
		t.Fatal("selectPromptOptionCmd: no active prompt")
	}
	for _, opt := range m.prompt.Options {
		if opt.Label == label {
			break
		}
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m = updated.(Model)
	}
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return updated.(Model), cmd
}

func TestSubmit_Quit_ProducesQuitCommand(t *testing.T) {
	m := New()
	m, _ = typeString(m, "quit")

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	if cmd == nil {
		t.Fatal("expected a quit command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg, got %T", cmd())
	}
}

// TestSubmit_Q_IsAQuitAlias covers the side panel's old (and since removed)
// "q quit" help footer: it advertised "q" as a way to quit, but nothing
// actually wired that key up. "q" now does what the footer always implied.
func TestSubmit_Q_IsAQuitAlias(t *testing.T) {
	m := New()
	m, _ = typeString(m, "q")

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	if cmd == nil {
		t.Fatal("expected a quit command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg, got %T", cmd())
	}
}

// TestDispatch_Help_ListsEveryCommand covers the other half of the side
// panel's old "? more" footer: it advertised "?" as a way to see more, but
// — same as "q" — nothing was wired up to actually show anything. "?"/"help"
// now print the full command list where the user is looking: the transcript.
func TestDispatch_Help_ListsEveryCommand(t *testing.T) {
	for _, cmdName := range []string{"help", "?"} {
		t.Run(cmdName, func(t *testing.T) {
			m := New()
			m, _ = m.dispatch(cmdName)

			for _, want := range []string{"sync", "config show", "config init", "config set-token", "devices", "version", "clear", "quit"} {
				if !strings.Contains(m.transcriptContent, want) {
					t.Fatalf("help output = %q, want it to mention %q", m.transcriptContent, want)
				}
			}
		})
	}
}

// TestDispatch_Man_Sync_ExplainsEachFlag covers the "man sync" case the
// terse "help" one-liner points to (see its "do `man sync`" hint) — every
// flag sync's help entry mentions should get its own detailed explanation.
func TestDispatch_Man_Sync_ExplainsEachFlag(t *testing.T) {
	m := New()

	m, _ = m.dispatch("man sync")

	for _, want := range []string{"-g [type...]", "-s [type...]", "--all", "--card", "--dry-run", "--on-conflict", "--config", "--device-name", "--account"} {
		if !strings.Contains(m.transcriptContent, want) {
			t.Fatalf("man sync output = %q, want it to mention %q", m.transcriptContent, want)
		}
	}
}

func TestDispatch_Man_WatchInstall_ExplainsOnInsert(t *testing.T) {
	m := New()

	m, _ = m.dispatch("man watch install")

	if !strings.Contains(m.transcriptContent, "--on-insert") {
		t.Fatalf("man watch install output = %q, want it to mention --on-insert", m.transcriptContent)
	}
}

func TestDispatch_Man_UnknownCommand_ReportsItWithoutCrashing(t *testing.T) {
	m := New()

	m, _ = m.dispatch("man frobnicate")

	if !strings.Contains(m.transcriptContent, "frobnicate") {
		t.Fatalf("transcript = %q, want it to mention the unknown man page", m.transcriptContent)
	}
}

func TestDispatch_Man_NoArgument_ListsAvailablePages(t *testing.T) {
	m := New()

	m, _ = m.dispatch("man")

	if !strings.Contains(m.transcriptContent, "sync") {
		t.Fatalf("transcript = %q, want it to list \"sync\" as an available man page", m.transcriptContent)
	}
}

func TestDispatch_Help_MentionsManForSync(t *testing.T) {
	m := New()

	m, _ = m.dispatch("help")

	if !strings.Contains(m.transcriptContent, "man sync") {
		t.Fatalf("help output = %q, want it to point to `man sync`", m.transcriptContent)
	}
}

func TestDispatch_Version_AppendsVersionLine(t *testing.T) {
	m := New()
	m.version = "v9.9.9"

	m, _ = m.dispatch("version")

	if !strings.Contains(m.transcriptContent, "arksync v9.9.9") {
		t.Fatalf("transcript = %q, want it to contain %q", m.transcriptContent, "arksync v9.9.9")
	}
}

func TestDispatch_UnknownCommand_ReportsItWithoutCrashing(t *testing.T) {
	m := New()

	m, _ = m.dispatch("frobnicate")

	if !strings.Contains(m.transcriptContent, "frobnicate") {
		t.Fatalf("transcript = %q, want it to mention the unknown command", m.transcriptContent)
	}
}

func TestDispatch_ConfigShow_NoConfigFile_ReportsHint(t *testing.T) {
	m := New()
	m.configPath = filepath.Join(t.TempDir(), "does-not-exist.json")

	m, _ = m.dispatch("config show")

	if !strings.Contains(m.transcriptContent, "config init") {
		t.Fatalf("transcript = %q, want a hint to run config init", m.transcriptContent)
	}
}

func TestDispatch_ConfigShow_ExistingConfig_ShowsURLAndMaskedToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}

	m := New()
	m.configPath = path
	m, _ = m.dispatch("config show")

	if !strings.Contains(m.transcriptContent, "https://romm.local") {
		t.Fatalf("transcript = %q, want the configured URL", m.transcriptContent)
	}
	if strings.Contains(m.transcriptContent, "rmm_abcdefgh1234") {
		t.Fatalf("transcript leaked the full token: %q", m.transcriptContent)
	}
}

func TestDispatch_Devices_NoDeviceRegistered_SaysSo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}

	m := New()
	m.configPath = path
	m, _ = m.dispatch("devices")

	if !strings.Contains(m.transcriptContent, "not yet registered") {
		t.Fatalf("transcript = %q, want it to say no device is registered yet", m.transcriptContent)
	}
}

func TestDispatch_ConfigInit_PromptsThenWritesConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	m := New().withFakeVerifier(nil) // connection succeeds
	m.configPath = path
	m, _ = m.dispatch("config init")

	if m.prompt == nil {
		t.Fatal("expected config init to start a prompt for the protocol")
	}

	// pick the protocol
	m = m.selectPromptOption(t, "https")

	if m.prompt == nil {
		t.Fatal("expected a prompt for the address after the protocol")
	}

	// answer the address prompt
	updated, _ := m.updatePromptWithFreeText("romm.local")
	m = updated

	if m.prompt == nil {
		t.Fatal("expected a prompt for the token after the address")
	}

	// answer the token prompt
	updated, _ = m.updatePromptWithFreeText("rmm_abcdefgh1234")
	m = updated

	if m.prompt != nil {
		t.Fatal("expected no more prompts after the token")
	}

	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("expected config to have been written: %v", err)
	}
	if cfg.URL != "https://romm.local" || cfg.Token != "rmm_abcdefgh1234" {
		t.Fatalf("got URL=%q Token=%q, want https://romm.local / rmm_abcdefgh1234", cfg.URL, cfg.Token)
	}
	if !strings.Contains(m.transcriptContent, "https://romm.local") {
		t.Fatalf("expected confirmation output in transcript, got %q", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Testing connection") {
		t.Fatalf("expected a 'testing connection' progress line, got %q", m.transcriptContent)
	}
}

// TestDispatch_ConfigInit_ExistingConfig_AsksBeforeOverwriting covers
// startConfigInit's overwrite guard: running "config init" again over a
// working config must not silently walk into new prompts and clobber it —
// it has to ask first.
func TestDispatch_ConfigInit_ExistingConfig_AsksBeforeOverwriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_oldtoken1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}

	m := New()
	m.configPath = path
	m, _ = m.dispatch("config init")

	if m.prompt == nil {
		t.Fatal("expected config init to ask before overwriting an existing config")
	}
	if !strings.Contains(m.prompt.Question, "https://romm.local") {
		t.Fatalf("overwrite prompt = %q, want it to mention the existing URL", m.prompt.Question)
	}
}

// TestDispatch_ConfigInit_ExistingConfig_No_KeepsOldConfig covers answering
// "não": the flow must stop there, with the old config untouched and no
// further prompts.
func TestDispatch_ConfigInit_ExistingConfig_No_KeepsOldConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_oldtoken1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}

	m := New().withFakeVerifier(nil)
	m.configPath = path
	m, _ = m.dispatch("config init")
	m = m.selectPromptOption(t, "no")

	if m.prompt != nil {
		t.Fatal("expected no further prompts after declining to overwrite")
	}
	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.URL != "https://romm.local" || cfg.Token != "rmm_oldtoken1234" {
		t.Fatalf("expected the old config to be untouched, got URL=%q Token=%q", cfg.URL, cfg.Token)
	}
}

// TestDispatch_ConfigInit_ExistingConfig_Yes_ProceedsToOverwrite covers
// answering "sim": the usual protocol/address/token flow must start, and on
// success it replaces the old config.
func TestDispatch_ConfigInit_ExistingConfig_Yes_ProceedsToOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_oldtoken1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}

	m := New().withFakeVerifier(nil)
	m.configPath = path
	m, _ = m.dispatch("config init")
	m = m.selectPromptOption(t, "yes")

	if m.prompt == nil {
		t.Fatal("expected the protocol prompt to start after confirming the overwrite")
	}
	m = m.selectPromptOption(t, "https")
	updated, _ := m.updatePromptWithFreeText("romm.new")
	m = updated
	updated, _ = m.updatePromptWithFreeText("rmm_newtoken5678")
	m = updated

	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.URL != "https://romm.new" || cfg.Token != "rmm_newtoken5678" {
		t.Fatalf("expected the config to have been overwritten, got URL=%q Token=%q", cfg.URL, cfg.Token)
	}
}

// TestDispatch_ConfigInit_BadConnection_DoesNotWriteConfig is the bug this
// whole verification step exists for: config init used to accept any string
// — "xixi", an unreachable host, a wrong token — as a "working" URL and
// write it straight to disk with no check at all.
func TestDispatch_ConfigInit_BadConnection_DoesNotWriteConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	verifyErr := errors.New("connection refused")

	m := New().withFakeVerifier(verifyErr)
	m.configPath = path
	m, _ = m.dispatch("config init")

	m = m.selectPromptOption(t, "https")
	updated, _ := m.updatePromptWithFreeText("xixi")
	m = updated
	updated, _ = m.updatePromptWithFreeText("rmm_abcdefgh1234")
	m = updated

	if m.prompt != nil {
		t.Fatal("expected no more prompts after a failed verification")
	}
	if _, err := rommclient.LoadConfig(path); err == nil {
		t.Fatal("expected no config file to have been written after a failed connection check")
	}
	if !strings.Contains(m.transcriptContent, "connection refused") {
		t.Fatalf("expected the verification error in the transcript, got %q", m.transcriptContent)
	}
}

func TestDispatch_ConfigSetToken_VerifiesBeforeUpdating(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_oldtoken1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}

	m := New().withFakeVerifier(nil) // connection succeeds
	m.configPath = path
	m, _ = m.dispatch("config set-token")

	updated, _ := m.updatePromptWithFreeText("rmm_newtoken5678")
	m = updated

	if m.prompt != nil {
		t.Fatal("expected no more prompts after the token")
	}
	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("expected config to still load: %v", err)
	}
	if cfg.Token != "rmm_newtoken5678" {
		t.Fatalf("got Token=%q, want rmm_newtoken5678", cfg.Token)
	}
}

// TestDispatch_ConfigSetToken_BadConnection_DoesNotOverwriteToken mirrors
// TestDispatch_ConfigInit_BadConnection_DoesNotWriteConfig for set-token: a
// token that fails verification must not replace the one that was working.
func TestDispatch_ConfigSetToken_BadConnection_DoesNotOverwriteToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_oldtoken1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	verifyErr := errors.New("401 unauthorized")

	m := New().withFakeVerifier(verifyErr)
	m.configPath = path
	m, _ = m.dispatch("config set-token")

	updated, _ := m.updatePromptWithFreeText("xixi")
	m = updated

	if m.prompt != nil {
		t.Fatal("expected no more prompts after a failed verification")
	}
	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("expected config to still load: %v", err)
	}
	if cfg.Token != "rmm_oldtoken1234" {
		t.Fatalf("got Token=%q, want the old token to be left in place (rmm_oldtoken1234)", cfg.Token)
	}
	if !strings.Contains(m.transcriptContent, "401 unauthorized") {
		t.Fatalf("expected the verification error in the transcript, got %q", m.transcriptContent)
	}
}

func TestDispatch_ConfigInit_DiscoversOwnUsernameAndOtherUsers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	m := New().withFakeVerifierAndAccount(nil,
		rommclient.User{ID: 1, Username: "alice"},
		[]rommclient.User{{ID: 1, Username: "alice"}, {ID: 2, Username: "bob"}},
	)
	m.configPath = path
	m, _ = m.dispatch("config init")
	m = m.selectPromptOption(t, "https")
	updated, _ := m.updatePromptWithFreeText("romm.local")
	m = updated
	updated, _ = m.updatePromptWithFreeText("rmm_abcdefgh1234")
	m = updated

	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	alice, ok := cfg.AccountFor("alice")
	if !ok || alice.Token != "rmm_abcdefgh1234" {
		t.Fatalf("AccountFor(alice) = %+v, %v; want the token labeled with its own username", alice, ok)
	}
	if _, ok := cfg.AccountFor("bob"); !ok {
		t.Fatal("expected bob to be discovered as a placeholder account")
	}
	if !strings.Contains(m.transcriptContent, "Signed in as alice") {
		t.Fatalf("transcript = %q, want it to report the discovered identity", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Also found") {
		t.Fatalf("transcript = %q, want it to mention the other discovered user", m.transcriptContent)
	}
}

func TestDispatch_ConfigInit_DiscoveryFailureIsSilent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	m := New().withFakeVerifier(nil) // ListROMs succeeds; CurrentUser/ListUsers left unconfigured (fail)
	m.configPath = path
	m, _ = m.dispatch("config init")
	m = m.selectPromptOption(t, "https")
	updated, _ := m.updatePromptWithFreeText("romm.local")
	m = updated
	updated, _ = m.updatePromptWithFreeText("rmm_abcdefgh1234")
	m = updated

	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(cfg.Accounts) != 0 {
		t.Fatalf("Accounts = %+v, want none when CurrentUser fails (discovery is best-effort)", cfg.Accounts)
	}
	if strings.Contains(m.transcriptContent, "Signed in as") {
		t.Fatalf("transcript = %q, should not mention a signed-in identity when discovery failed", m.transcriptContent)
	}
}

func TestDispatch_ConfigUsers_MissingConfig_ReportsHint(t *testing.T) {
	m := New()
	m.configPath = filepath.Join(t.TempDir(), "missing-config.json")
	m, _ = m.dispatch("config users")
	if !strings.Contains(m.transcriptContent, "config init") {
		t.Fatalf("transcript = %q, want a hint to run config init", m.transcriptContent)
	}
}

func TestDispatch_ConfigUsers_NoAccountsYet_ReportsHint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	m := New()
	m.configPath = path
	m, _ = m.dispatch("config users")
	if !strings.Contains(m.transcriptContent, "No RomM accounts known") {
		t.Fatalf("transcript = %q, want the no-accounts hint", m.transcriptContent)
	}
	if m.prompt != nil {
		t.Fatal("expected no prompt when there are no accounts at all")
	}
}

func TestDispatch_ConfigUsers_ListsAccountsAndOffersPlaceholder(t *testing.T) {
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

	if !strings.Contains(m.transcriptContent, "alice") || !strings.Contains(m.transcriptContent, "fully configured") {
		t.Fatalf("transcript = %q, want alice listed as fully configured", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "bob") || !strings.Contains(m.transcriptContent, "doesn't have token") {
		t.Fatalf("transcript = %q, want bob listed as not having a token", m.transcriptContent)
	}
	if m.prompt == nil {
		t.Fatal("expected a prompt offering to add bob's token")
	}
}

func TestDispatch_ConfigUsers_AddToken_SavesWhenUsernameMatches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	m := New().withFakeVerifierAndAccount(nil, rommclient.User{ID: 2, Username: "bob"}, nil)
	m.configPath = path
	m, _ = m.dispatch("config users")
	m = m.selectPromptOption(t, "bob")

	if m.prompt == nil {
		t.Fatal("expected a token prompt for bob")
	}
	updated, _ := m.updatePromptWithFreeText("rmm_bobtoken1234")
	m = updated

	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	bob, ok := got.AccountFor("bob")
	if !ok || bob.Token != "rmm_bobtoken1234" {
		t.Fatalf("AccountFor(bob) = %+v, %v; want the new token saved", bob, ok)
	}
}

// TestDispatch_ConfigShow_ConfigFlag_OverridesPath covers the TUI command
// box's flag-parity extension: "config show --config PATH" must read that
// path for this one invocation, same as the CLI's own --config, instead of
// only ever honoring m.configPath.
func TestDispatch_ConfigShow_ConfigFlag_OverridesPath(t *testing.T) {
	altPath := filepath.Join(t.TempDir(), "alt.json")
	if err := rommclient.SaveConfig(altPath, &rommclient.Config{URL: "https://alt.local", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	m := New()
	m.configPath = filepath.Join(t.TempDir(), "does-not-exist.json")

	m, _ = m.dispatch("config show --config " + altPath)

	if !strings.Contains(m.transcriptContent, "https://alt.local") {
		t.Fatalf("transcript = %q, want the --config override's URL", m.transcriptContent)
	}
}

func TestDispatch_Devices_ConfigFlag_OverridesPath(t *testing.T) {
	altPath := filepath.Join(t.TempDir(), "alt.json")
	if err := rommclient.SaveConfig(altPath, &rommclient.Config{URL: "https://alt.local", Token: "rmm_x", DeviceID: "dev-99"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	m := New()
	m.configPath = filepath.Join(t.TempDir(), "does-not-exist.json")

	m, _ = m.dispatch("devices --config " + altPath)

	if !strings.Contains(m.transcriptContent, "dev-99") {
		t.Fatalf("transcript = %q, want the --config override's device ID", m.transcriptContent)
	}
}

func TestDispatch_ConfigUsers_ConfigFlag_OverridesPath(t *testing.T) {
	altPath := filepath.Join(t.TempDir(), "alt.json")
	cfg := &rommclient.Config{URL: "https://alt.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	if err := rommclient.SaveConfig(altPath, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}
	m := New()
	m.configPath = filepath.Join(t.TempDir(), "does-not-exist.json")

	m, _ = m.dispatch("config users --config " + altPath)

	if !strings.Contains(m.transcriptContent, "alice") {
		t.Fatalf("transcript = %q, want the --config override's accounts listed", m.transcriptContent)
	}
}

// TestDispatch_ConfigShow_UnexpectedArgument_ReportsError covers a stray
// positional argument after a command that only supports flags — it must be
// reported, not silently ignored or treated as part of the command name.
func TestDispatch_ConfigShow_UnexpectedArgument_ReportsError(t *testing.T) {
	m := New()
	m, _ = m.dispatch("config show extra")

	if !strings.Contains(m.transcriptContent, "unexpected argument") {
		t.Fatalf("transcript = %q, want an unexpected-argument error", m.transcriptContent)
	}
}

// TestDispatch_Version_WithExtraArgs_DoesNotCrash covers the other half of
// the same tokenizing change: a command with no flags of its own (version)
// must reject trailing garbage instead of silently running anyway.
func TestDispatch_Version_WithExtraArgs_DoesNotCrash(t *testing.T) {
	m := New()
	m, _ = m.dispatch("version --json")

	if strings.Contains(m.transcriptContent, "arksync dev") {
		t.Fatalf("transcript = %q, version should not accept flags/args", m.transcriptContent)
	}
}

func TestDispatch_Clear_EmptiesTranscript(t *testing.T) {
	m := New()
	m, _ = m.dispatch("version")
	if m.transcriptContent == "" {
		t.Fatal("setup: transcript should be non-empty before clear")
	}

	m, _ = m.dispatch("clear")

	if m.transcriptContent != "" {
		t.Fatalf("transcriptContent = %q, want empty after clear", m.transcriptContent)
	}
	if strings.Contains(m.transcript.View(), "arksync") {
		t.Fatalf("transcript.View() = %q, want the old output gone", m.transcript.View())
	}
}

func TestDispatch_Clear_WithExtraArgs_ReportsUnknown(t *testing.T) {
	m := New()
	m, _ = m.dispatch("version")

	m, _ = m.dispatch("clear extra")

	if !strings.Contains(m.transcriptContent, "unknown command") {
		t.Fatalf("transcript = %q, clear should reject trailing arguments", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "arksync") {
		t.Fatalf("transcript = %q, a rejected clear should not have wiped prior output", m.transcriptContent)
	}
}

func TestDispatch_ConfigUsers_AddToken_RejectsUsernameMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	m := New().withFakeVerifierAndAccount(nil, rommclient.User{ID: 3, Username: "carol"}, nil)
	m.configPath = path
	m, _ = m.dispatch("config users")
	m = m.selectPromptOption(t, "bob")
	updated, _ := m.updatePromptWithFreeText("rmm_actually_carol")
	m = updated

	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if bob, ok := got.AccountFor("bob"); !ok || bob.HasToken() {
		t.Fatalf("AccountFor(bob) = %+v, %v; want it to remain a tokenless placeholder after a username mismatch", bob, ok)
	}
	if _, ok := got.AccountFor("carol"); ok {
		t.Fatal("expected no \"carol\" account to have been created either — the mismatch should save nothing")
	}
	if !strings.Contains(m.transcriptContent, "carol") {
		t.Fatalf("transcript = %q, want it to mention the actual username", m.transcriptContent)
	}
}

// TestDispatch_ConfigUsersSetToken_DirectlyWithUsername covers "config users
// set-token <username>" dispatched directly, with no prior "config users"
// listing — the CLI equivalent needs no listing either.
func TestDispatch_ConfigUsersSetToken_DirectlyWithUsername(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	m := New().withFakeVerifierAndAccount(nil, rommclient.User{ID: 2, Username: "bob"}, nil)
	m.configPath = path
	m, _ = m.dispatch("config users set-token bob")

	if m.prompt == nil {
		t.Fatal("expected a token prompt for bob")
	}
	updated, _ := m.updatePromptWithFreeText("rmm_bobtoken1234")
	m = updated

	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	bob, ok := got.AccountFor("bob")
	if !ok || bob.Token != "rmm_bobtoken1234" {
		t.Fatalf("AccountFor(bob) = %+v, %v; want the new token saved", bob, ok)
	}
}

func TestDispatch_ConfigUsersSetToken_MissingUsername_ReportsUsage(t *testing.T) {
	m := New()
	m, _ = m.dispatch("config users set-token")

	if !strings.Contains(m.transcriptContent, "usage") {
		t.Fatalf("transcript = %q, want a usage hint", m.transcriptContent)
	}
	if m.prompt != nil {
		t.Fatal("expected no prompt without a username")
	}
}

// TestDispatch_ConfigUsersSetToken_ConfigFlag_OverridesPath covers the
// --config flag given after the username, the same "username first, flags
// after" shape the CLI supports.
func TestDispatch_ConfigUsersSetToken_ConfigFlag_OverridesPath(t *testing.T) {
	altPath := filepath.Join(t.TempDir(), "alt.json")
	if err := rommclient.SaveConfig(altPath, &rommclient.Config{URL: "https://alt.local", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	m := New().withFakeVerifierAndAccount(nil, rommclient.User{ID: 1, Username: "bob"}, nil)
	m.configPath = filepath.Join(t.TempDir(), "does-not-exist.json")

	m, _ = m.dispatch("config users set-token bob --config " + altPath)
	if m.prompt == nil {
		t.Fatal("expected a token prompt for bob")
	}
	updated, _ := m.updatePromptWithFreeText("rmm_bobtoken1234")
	m = updated

	got, err := rommclient.LoadConfig(altPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if bob, ok := got.AccountFor("bob"); !ok || bob.Token != "rmm_bobtoken1234" {
		t.Fatalf("AccountFor(bob) = %+v, %v; want the token saved to the --config override path", bob, ok)
	}
}

func TestDispatch_ConfigUsersDefault_SetsActiveAccount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	m := New()
	m.configPath = path
	m, _ = m.dispatch("config users default bob")

	if !strings.Contains(m.transcriptContent, "bob") {
		t.Fatalf("transcript = %q, want confirmation mentioning bob", m.transcriptContent)
	}
	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got.ActiveUsername != "bob" {
		t.Fatalf("ActiveUsername = %q, want bob", got.ActiveUsername)
	}
}

func TestDispatch_ConfigUsersDefault_UnknownUsername_ReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	m := New()
	m.configPath = path
	m, _ = m.dispatch("config users default nobody")

	if !strings.Contains(m.transcriptContent, "config users default") {
		t.Fatalf("transcript = %q, want the config users default error reported", m.transcriptContent)
	}
	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got.ActiveUsername == "nobody" {
		t.Fatal("expected ActiveUsername not to have been set to an unknown username")
	}
}

// TestDispatch_ConfigUsersRefresh_UsesSavedTokenAndAddsPlaceholders covers
// "config users refresh" with a config that already has a usable account: no
// prompt needed, ListUsers runs straight away, and every newly discovered
// username is saved as a tokenless placeholder.
func TestDispatch_ConfigUsersRefresh_UsesSavedTokenAndAddsPlaceholders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	m := New().withFakeVerifierAndAccount(nil, rommclient.User{ID: 1, Username: "alice"},
		[]rommclient.User{{ID: 1, Username: "alice"}, {ID: 2, Username: "bob"}})
	m.configPath = path
	m, cmd := m.dispatch("config users refresh")

	if m.prompt != nil {
		t.Fatal("expected no prompt when a saved account already has a token")
	}
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "Fetched 2 user(s) from RomM, 1 new.") {
		t.Fatalf("transcript = %q, want the fetch summary", m.transcriptContent)
	}
	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, ok := got.AccountFor("bob"); !ok {
		t.Fatal("expected bob to have been saved as a placeholder account")
	}
}

// TestDispatch_ConfigUsersRefresh_NoUsableAccount_FallsBackToLegacyToken
// covers "config users refresh" when no account has a token yet: it falls
// back to the config's own legacy top-level token instead of failing (the
// same fallback cmd/arksync's cmdConfigUsersRefresh uses).
func TestDispatch_ConfigUsersRefresh_NoUsableAccount_FallsBackToLegacyToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_bootstrap"}
	cfg.SetAccount("alice", 1, "")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	m := New().withFakeVerifierAndAccount(nil, rommclient.User{ID: 1, Username: "alice"},
		[]rommclient.User{{ID: 1, Username: "alice"}})
	m.configPath = path
	m, cmd := m.dispatch("config users refresh")

	if m.prompt != nil {
		t.Fatal("expected no prompt — the legacy token fallback must be used directly")
	}
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "Fetched 1 user(s) from RomM, 0 new.") {
		t.Fatalf("transcript = %q, want the fetch summary", m.transcriptContent)
	}
}

func TestDispatch_WatchInstall_InstallsTheService(t *testing.T) {
	m := New()
	m.installWatchService = func(execPath string, opts watcher.InstallOptions) (string, error) {
		if opts.OnInsert != "gui" {
			t.Fatalf("OnInsert = %q, want the TUI's default of \"gui\"", opts.OnInsert)
		}
		return "installed arksync-watch.service", nil
	}
	m, _ = m.dispatch("watch install")

	if !strings.Contains(m.transcriptContent, "installed arksync-watch.service") {
		t.Fatalf("transcript = %q, want the install confirmation", m.transcriptContent)
	}
}

func TestDispatch_WatchInstall_ReportsFailure(t *testing.T) {
	m := New()
	m.installWatchService = func(execPath string, opts watcher.InstallOptions) (string, error) {
		return "wrote the unit file", errors.New("systemctl --user enable failed")
	}
	m, _ = m.dispatch("watch install")

	if !strings.Contains(m.transcriptContent, "systemctl --user enable failed") {
		t.Fatalf("transcript = %q, want the underlying error", m.transcriptContent)
	}
}

func TestDispatch_WatchInstall_RejectsExtraArgs(t *testing.T) {
	m := New()
	m.installWatchService = func(execPath string, opts watcher.InstallOptions) (string, error) {
		t.Fatal("install must not run when extra arguments are rejected")
		return "", nil
	}
	m, _ = m.dispatch("watch install bogus")

	if !strings.Contains(m.transcriptContent, "unexpected argument") {
		t.Fatalf("transcript = %q, want an unexpected-argument error", m.transcriptContent)
	}
}

func TestDispatch_WatchInstall_OnInsertTUI(t *testing.T) {
	m := New()
	m.installWatchService = func(execPath string, opts watcher.InstallOptions) (string, error) {
		if opts.OnInsert != "tui" {
			t.Fatalf("OnInsert = %q, want \"tui\"", opts.OnInsert)
		}
		return "installed arksync-watch.service", nil
	}
	m, _ = m.dispatch("watch install --on-insert=tui")

	if !strings.Contains(m.transcriptContent, "installed arksync-watch.service") {
		t.Fatalf("transcript = %q, want the install confirmation", m.transcriptContent)
	}
}

func TestDispatch_WatchInstall_RejectsBadOnInsert(t *testing.T) {
	m := New()
	m.installWatchService = func(execPath string, opts watcher.InstallOptions) (string, error) {
		t.Fatal("install must not run when --on-insert is invalid")
		return "", nil
	}
	m, _ = m.dispatch("watch install --on-insert=bogus")

	if !strings.Contains(m.transcriptContent, "--on-insert must be") {
		t.Fatalf("transcript = %q, want a clear flag-validation error", m.transcriptContent)
	}
}

// TestDispatch_WatchInstall_OnInsertSync_WithSavesOnly covers the "watch -s"
// shorthand in the TUI shell: --on-insert=sync -s should reach
// watcher.Install with SyncArgs = []string{"-s"}.
func TestDispatch_WatchInstall_OnInsertSync_WithSavesOnly(t *testing.T) {
	m := New()
	m.installWatchService = func(execPath string, opts watcher.InstallOptions) (string, error) {
		if opts.OnInsert != "sync" {
			t.Fatalf("OnInsert = %q, want \"sync\"", opts.OnInsert)
		}
		if want := []string{"-s"}; !equalStrings(opts.SyncArgs, want) {
			t.Fatalf("SyncArgs = %v, want %v", opts.SyncArgs, want)
		}
		return "installed arksync-watch.service", nil
	}
	m, _ = m.dispatch("watch install --on-insert=sync -s")

	if !strings.Contains(m.transcriptContent, "installed arksync-watch.service") {
		t.Fatalf("transcript = %q, want the install confirmation", m.transcriptContent)
	}
}

func TestDispatch_WatchInstall_OnInsertSync_WithPlatformFilteredGames(t *testing.T) {
	m := New()
	m.installWatchService = func(execPath string, opts watcher.InstallOptions) (string, error) {
		if want := []string{"-g", "gba", "gbc"}; !equalStrings(opts.SyncArgs, want) {
			t.Fatalf("SyncArgs = %v, want %v", opts.SyncArgs, want)
		}
		return "installed arksync-watch.service", nil
	}
	m, _ = m.dispatch("watch install --on-insert=sync -g gba,gbc")

	if !strings.Contains(m.transcriptContent, "installed arksync-watch.service") {
		t.Fatalf("transcript = %q, want the install confirmation", m.transcriptContent)
	}
}

// TestDispatch_WatchInstall_OnInsertGUI_WithSavesOnly covers the gui/tui
// side of "watch -s" in the TUI shell: -s must be accepted (not rejected)
// even though --on-insert defaults to "gui", which doesn't use it yet.
func TestDispatch_WatchInstall_OnInsertGUI_WithSavesOnly(t *testing.T) {
	m := New()
	m.installWatchService = func(execPath string, opts watcher.InstallOptions) (string, error) {
		if opts.OnInsert != "gui" {
			t.Fatalf("OnInsert = %q, want \"gui\"", opts.OnInsert)
		}
		if want := []string{"-s"}; !equalStrings(opts.SyncArgs, want) {
			t.Fatalf("SyncArgs = %v, want %v", opts.SyncArgs, want)
		}
		return "installed arksync-watch.service", nil
	}
	m, _ = m.dispatch("watch install -s")

	if !strings.Contains(m.transcriptContent, "installed arksync-watch.service") {
		t.Fatalf("transcript = %q, want the install confirmation", m.transcriptContent)
	}
}

// TestDispatch_WatchInstall_OnInsertTUI_WithSavesOnly covers --on-insert=tui
// -s in the TUI shell: must be accepted and reach watcher.Install the same
// way --on-insert=sync -s does.
func TestDispatch_WatchInstall_OnInsertTUI_WithSavesOnly(t *testing.T) {
	m := New()
	m.installWatchService = func(execPath string, opts watcher.InstallOptions) (string, error) {
		if opts.OnInsert != "tui" {
			t.Fatalf("OnInsert = %q, want \"tui\"", opts.OnInsert)
		}
		if want := []string{"-s"}; !equalStrings(opts.SyncArgs, want) {
			t.Fatalf("SyncArgs = %v, want %v", opts.SyncArgs, want)
		}
		return "installed arksync-watch.service", nil
	}
	m, _ = m.dispatch("watch install --on-insert=tui -s")

	if !strings.Contains(m.transcriptContent, "installed arksync-watch.service") {
		t.Fatalf("transcript = %q, want the install confirmation", m.transcriptContent)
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

func TestDispatch_WatchUninstall_UninstallsTheService(t *testing.T) {
	m := New()
	m.uninstallWatchService = func() (string, error) {
		return "removed arksync-watch.service", nil
	}
	m, _ = m.dispatch("watch uninstall")

	if !strings.Contains(m.transcriptContent, "removed arksync-watch.service") {
		t.Fatalf("transcript = %q, want the uninstall confirmation", m.transcriptContent)
	}
}

func TestDispatch_WatchUninstall_ReportsFailure(t *testing.T) {
	m := New()
	m.uninstallWatchService = func() (string, error) {
		return "", errors.New("systemctl --user daemon-reload failed")
	}
	m, _ = m.dispatch("watch uninstall")

	if !strings.Contains(m.transcriptContent, "systemctl --user daemon-reload failed") {
		t.Fatalf("transcript = %q, want the underlying error", m.transcriptContent)
	}
}

func TestDispatch_WatchUnknownSubcommand_ReportsUnknown(t *testing.T) {
	m := New()
	m, _ = m.dispatch("watch frobnicate")

	if !strings.Contains(m.transcriptContent, "unknown command") {
		t.Fatalf("transcript = %q, want an unknown-command error", m.transcriptContent)
	}
}

// TestDispatch_Help_MentionsNewParityCommands covers the gap this session
// found: "help" used to list far fewer commands than dispatch actually
// understood (config users refresh/set-token/default, watch install/
// uninstall, and sync's -g/-s flags were all missing).
func TestDispatch_Help_MentionsNewParityCommands(t *testing.T) {
	m := New()
	m, _ = m.dispatch("help")

	for _, want := range []string{
		"config users refresh", "config users set-token", "config users default",
		"watch install", "sync -g", "sync -s",
	} {
		if !strings.Contains(m.transcriptContent, want) {
			t.Fatalf("help output = %q, want it to mention %q", m.transcriptContent, want)
		}
	}
}
