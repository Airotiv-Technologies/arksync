package tui

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"arksync/internal/conflict"
	"arksync/internal/i18n"
	"arksync/internal/rommclient"
	"arksync/internal/watcher"

	tea "github.com/charmbracelet/bubbletea"
)

// verifyTimeout bounds how long config init/set-token's connection check
// waits for the server before giving up and reporting it as unreachable.
const verifyTimeout = 10 * time.Second

// defaultDeviceName mirrors cmd/arksync's own default (devices_cmd.go) —
// display-only duplicate, same reasoning as that file's own comment: not
// worth an exported getter on syncengine just for this.
const defaultDeviceName = "arksync"

// baseCommands is dispatch's own prefix table (SHE01.3's flag-parity
// extension): every multi-word command gets its exact words listed here, so
// matchBaseCommand can tell "config show" the command from "show" an
// argument, and so that flags/arguments typed after any of these are never
// mistaken for part of the command name itself.
var baseCommands = []string{
	"config show",
	"config init",
	"config set-token",
	"config users refresh",
	"config users set-token",
	"config users default",
	"config users",
	"keep-local-all",
	"keep-remote-all",
	"skip-all",
	"sync",
	"devices",
	"watch install",
	"watch uninstall",
	"version",
	"clear",
	"help",
	"?",
	"man",
}

// matchBaseCommand finds the entry of baseCommands whose words are an exact
// prefix of tokens, returning what's left as that command's own
// arguments/flags. Word-by-word comparison (not a string-prefix check) is
// what keeps "sync" from matching "synchronize", or bare "config" from
// matching "config show".
func matchBaseCommand(tokens []string) (base string, rest []string, ok bool) {
	for _, cand := range baseCommands {
		words := strings.Fields(cand)
		if len(tokens) < len(words) {
			continue
		}
		matched := true
		for i, w := range words {
			if tokens[i] != w {
				matched = false
				break
			}
		}
		if matched {
			return cand, tokens[len(words):], true
		}
	}
	return "", nil, false
}

// parseConfigOnlyArgs parses the one flag "config show"/"devices"/"config
// users" (bare listing form) support: --config. --json has no TUI
// equivalent, so typing it surfaces flag's own "not defined" error, same as
// any other unsupported flag.
func parseConfigOnlyArgs(args []string) (string, error) {
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var configPath string
	fs.StringVar(&configPath, "config", "", "")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if fs.NArg() > 0 {
		return "", fmt.Errorf("unexpected argument(s): %v", fs.Args())
	}
	return configPath, nil
}

// parseWatchInstallArgs parses "watch install"'s own flags, mirroring
// cmd/arksync/watch_cmd.go's parseOnInsert: --on-insert (same three valid
// values: gui/tui/sync), plus the same -g/-s/--all flags "sync" itself
// takes, pre-extracted the same way parseSyncArgs does before the rest
// reaches a flag.FlagSet. Kept as a separate, package-local copy rather than
// shared code since package tui can't import package main, same reasoning
// as parseUsernameArgs's own duplication note above.
//
// syncArgs is the exact argv (e.g. []string{"-s"}) built from -g/-s/--all:
// with onInsert "sync" it's forwarded to the automatic sync, with "tui" it
// scopes the sync the TUI opens with, and with "gui" it's accepted and
// stored but currently unused (see parseOnInsert's own doc comment).
func parseWatchInstallArgs(args []string) (onInsert string, syncArgs []string, err error) {
	gamesTypes, gamesPresent, args := extractOptionalMultiValueFlag(args, "g")
	savesTypes, savesPresent, args := extractOptionalMultiValueFlag(args, "s")
	allTypes, allPresent, args := extractOptionalMultiValueFlag(args, "all")

	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	onInsert = "gui"
	fs.StringVar(&onInsert, "on-insert", "gui", "")
	if err := fs.Parse(args); err != nil {
		return "", nil, err
	}
	if fs.NArg() > 0 {
		return "", nil, fmt.Errorf("unexpected argument(s): %v", fs.Args())
	}
	if onInsert != "gui" && onInsert != "tui" && onInsert != "sync" {
		return "", nil, fmt.Errorf("--on-insert must be \"gui\", \"tui\", or \"sync\", got %q", onInsert)
	}

	if !gamesPresent && !savesPresent && !allPresent {
		return onInsert, nil, nil
	}
	if gamesPresent {
		norm, err := normalizeSyncPlatformTypes(gamesTypes)
		if err != nil {
			return "", nil, err
		}
		syncArgs = append(syncArgs, "-g")
		syncArgs = append(syncArgs, norm...)
	}
	if savesPresent {
		norm, err := normalizeSyncPlatformTypes(savesTypes)
		if err != nil {
			return "", nil, err
		}
		syncArgs = append(syncArgs, "-s")
		syncArgs = append(syncArgs, norm...)
	}
	if allPresent {
		syncArgs = append(syncArgs, "--all")
		switch len(allTypes) {
		case 0:
			// Bare --all: both directions, same as sync's own default.
		case 1:
			dir, err := normalizeSyncDirection(allTypes[0])
			if err != nil {
				return "", nil, err
			}
			syncArgs = append(syncArgs, dir)
		default:
			return "", nil, fmt.Errorf("--all takes at most one origin, got %v", allTypes)
		}
	}
	return onInsert, syncArgs, nil
}

// parseUsernameArgs pops a leading positional <username>, then parses
// --config from what's left — the shape "config users set-token <username>"/
// "config users default <username>" both need. Duplicated from
// cmd/arksync/config_cmd.go's popUsername+flag.FlagSet combo (unexported
// there, package tui can't import package main), for the same "username
// first, flags after" reason: flag.FlagSet alone stops parsing at the first
// non-flag token and treats everything after it as positional, so a flag
// given after the username would otherwise never be recognized.
func parseUsernameArgs(args []string) (username, configPath string, err error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", "", fmt.Errorf("usage: config users <set-token|default> <username> [--config PATH]")
	}
	configPath, err = parseConfigOnlyArgs(args[1:])
	return args[0], configPath, err
}

// dispatch runs one submitted command line (SHE01.3). "quit"/"q" are handled
// by submit itself, since quitting needs a tea.Cmd this method doesn't
// return. Most commands finish synchronously (nil tea.Cmd); "sync" kicks off
// background work (SHE01.4) and returns a tea.Cmd to start it.
//
// Flags: "sync" accepts the same flags as the CLI's `arksync sync` (see
// parseSyncArgs); "config show"/"devices"/"config users"/"config users
// refresh"/"config users set-token <username>"/"config users default
// <username>" accept --config; "man" takes an optional command name (e.g.
// "man sync") and prints that command's manPages entry. Every other command
// takes no flags/arguments of its own — a stray one after them is reported
// the same way an unrecognized command is, not silently ignored.
func (m Model) dispatch(line string) (Model, tea.Cmd) {
	tokens := strings.Fields(line)
	if len(tokens) == 0 {
		return m, nil
	}
	unknown := func() (Model, tea.Cmd) {
		return m.appendOutput(fmt.Sprintf(i18n.T().UnknownCommandFmt, line)), nil
	}

	base, rest, ok := matchBaseCommand(tokens)
	if !ok {
		return unknown()
	}

	switch base {
	case "version":
		if len(rest) > 0 {
			return unknown()
		}
		return m.appendOutput("arksync " + m.version), nil
	case "clear":
		if len(rest) > 0 {
			return unknown()
		}
		return m.clearTranscript(), nil
	case "devices":
		path, err := parseConfigOnlyArgs(rest)
		if err != nil {
			return m.appendOutput(fmt.Sprintf(i18n.T().MsgCommandErrorFmt, "devices", err)), nil
		}
		return m.runDevices(path), nil
	case "config show":
		path, err := parseConfigOnlyArgs(rest)
		if err != nil {
			return m.appendOutput(fmt.Sprintf(i18n.T().MsgCommandErrorFmt, "config show", err)), nil
		}
		return m.runConfigShow(path), nil
	case "config init":
		if len(rest) > 0 {
			return unknown()
		}
		return m.startConfigInit(), nil
	case "config set-token":
		if len(rest) > 0 {
			return unknown()
		}
		return m.startSetToken(), nil
	case "config users":
		path, err := parseConfigOnlyArgs(rest)
		if err != nil {
			return m.appendOutput(fmt.Sprintf(i18n.T().MsgCommandErrorFmt, "config users", err)), nil
		}
		return m.runConfigUsers(path), nil
	case "config users refresh":
		path, err := parseConfigOnlyArgs(rest)
		if err != nil {
			return m.appendOutput(fmt.Sprintf(i18n.T().MsgCommandErrorFmt, "config users refresh", err)), nil
		}
		return m.startConfigUsersRefresh(path)
	case "config users set-token":
		username, path, err := parseUsernameArgs(rest)
		if err != nil {
			return m.appendOutput(fmt.Sprintf(i18n.T().MsgCommandErrorFmt, "config users set-token", err)), nil
		}
		return m.startAddAccountToken(username, path)
	case "config users default":
		username, path, err := parseUsernameArgs(rest)
		if err != nil {
			return m.appendOutput(fmt.Sprintf(i18n.T().MsgCommandErrorFmt, "config users default", err)), nil
		}
		return m.runConfigUsersDefault(username, path), nil
	case "watch install":
		onInsert, syncArgs, err := parseWatchInstallArgs(rest)
		if err != nil {
			return m.appendOutput(fmt.Sprintf("watch install: %v", err)), nil
		}
		return m.runWatchInstall(onInsert, syncArgs), nil
	case "watch uninstall":
		if len(rest) > 0 {
			return unknown()
		}
		return m.runWatchUninstall(), nil
	case "sync":
		opts, err := parseSyncArgs(rest)
		if err != nil {
			return m.appendOutput(fmt.Sprintf(i18n.T().MsgCommandErrorFmt, "sync", err)), nil
		}
		return m.startSync(opts)
	case "keep-local-all":
		if len(rest) > 0 {
			return unknown()
		}
		return m.resolveAllConflicts(conflict.PolicyKeepLocal)
	case "keep-remote-all":
		if len(rest) > 0 {
			return unknown()
		}
		return m.resolveAllConflicts(conflict.PolicyKeepRemote)
	case "skip-all":
		if len(rest) > 0 {
			return unknown()
		}
		return m.resolveAllConflicts(conflict.PolicySkip)
	case "help", "?":
		if len(rest) > 0 {
			return unknown()
		}
		return m.runHelp(), nil
	case "man":
		return m.runMan(rest), nil
	default:
		return unknown()
	}
}

// with what dispatch/submit actually handle. Command names (the left column)
// are the literal syntax a person types and are never translated, same as
// any other flag/command name; only the descriptions come from the active
// catalog, except "sync --all"/"clear"/"man <command>" — added after the
// i18n catalog (INT02) was written, so they're plain English literals here
// until a catalog key exists for them. A function rather than a
// package-level var because it must read i18n.T() after SetLang has run,
// not at package-init time.
func commandHelp() []struct{ name, description string } {
	t := i18n.T()
	return []struct{ name, description string }{
		{"sync", t.HelpSync},
		{"sync -g [type...]", t.HelpSyncGamesOnly},
		{"sync -s [type...]", t.HelpSyncSavesOnly},
		{"sync --all [romm|ark]", "restrict games sync to one direction: romm = downloads only, ark = uploads only; bare --all syncs both directions (the default)"},
		{"keep-local-all", t.HelpKeepLocalAll},
		{"keep-remote-all", t.HelpKeepRemoteAll},
		{"skip-all", t.HelpSkipAll},
		{"config show", t.HelpConfigShow},
		{"config init", t.HelpConfigInit},
		{"config set-token", t.HelpConfigSetToken},
		{"config users", t.HelpConfigUsers},
		{"config users refresh", t.HelpConfigUsersRefresh},
		{"config users set-token <user>", t.HelpConfigUsersSetToken},
		{"config users default <user>", t.HelpConfigUsersDefault},
		{"devices", t.HelpDevices},
		{"watch install", t.HelpWatchInstall},
		{"watch uninstall", t.HelpWatchUninstall},
		{"version", t.HelpVersion},
		{"clear", "clear the transcript"},
		{"help, ?", t.HelpHelp},
		{"man <command>", "show a detailed explanation of a command's flags (e.g. `man sync`)"},
		{"quit, q", t.HelpQuit},
	}
}

// manPages holds the long-form, per-flag explanation shown by "man
// <command>" — commandHelp's one-liners stay short for the "help" listing,
// and point here for anything that needs more room (currently just the
// commands that actually take flags: "sync" and "watch install").
var manPages = map[string]string{
	"sync": `sync - build a sync plan and run it against the configured RomM server

  -g [type...]
        Sync only games. Bare -g syncs every configured platform's games;
        give one or more platform slugs (space- or comma-separated, e.g.
        -g gba gbc or -g gba,gbc) to sync only those platforms' games.
  -s [type...]
        Sync only saves, with the same bare/filtered rules as -g (e.g.
        -s snes, -s snes gba, or -s snes,gba).
  --all [romm|ark]
        Restrict games sync to one direction: romm = downloads only (never
        uploads anything from this device), ark = uploads only (never
        downloads anything from RomM). Bare --all, or omitting the flag
        entirely, syncs both directions.
  --card PATH
        Path to an EASYROMS-layout directory, overriding auto-detection of
        the inserted card.
  --dry-run
        Build and show the sync plan without changing anything on disk or
        on the server.
  --on-conflict=ask|keep-local|keep-remote|skip
        How to resolve a file changed on both sides: ask (the default)
        stops and asks about each one; keep-local/keep-remote resolves
        every conflict by keeping that side's version; skip leaves every
        conflict unresolved for a future sync.
  --config PATH
        Path to the credential config file (default: the platform config
        dir; see "config show").
  --device-name NAME
        Label to register this installation under, if it isn't registered
        with the server yet.
  --account USERNAME
        Which RomM account to sync, for a config with more than one known
        account (see "config users"). Only needed when no default account
        is set (see "config users default").`,

	"watch install": `watch install - install the systemd --user service that notices the
EASYROMS card and offers to sync

  --on-insert=gui|tui|sync
        What to do when the card is inserted: gui opens the graphical app
        (the default), tui opens this text interface, sync runs "sync"
        immediately with no prompts.
  -g [type...]
        Restrict to games, the same as sync's own -g. Bare -g syncs every
        configured platform's games; give one or more platform slugs
        (space- or comma-separated, e.g. -g gba gbc or -g gba,gbc) to
        sync only those platforms' games. With --on-insert=sync this
        restricts the automatic sync; with --on-insert=tui it restricts
        the sync the TUI opens with; --on-insert=gui accepts this but
        doesn't use it yet.
  -s [type...]
        Restrict to saves, the same as sync's own -s, with the same
        bare/filtered rules as -g (e.g. -s snes, -s snes gba, or
        -s snes,gba). Example: to sync only saves on card insertion, run
        "watch install --on-insert=sync -s"; to open the TUI already
        scoped to saves only, run "watch install --on-insert=tui -s".
  --all [romm|ark]
        Restrict the games phase to one direction, the same as sync's
        own --all (romm = downloads only, ark = uploads only; bare --all
        syncs both directions). Same --on-insert rules as -g/-s above.`,
}

// runHelp prints every command dispatch/submit understand — the "?"/"help"
// commands' whole job, and what a real "? more" (unlike the side panel's old
// unwired list-widget footer) should actually do: show the help where the
// user is looking, in the transcript.
func (m Model) runHelp() Model {
	help := commandHelp()
	width := 0
	for _, c := range help {
		if len(c.name) > width {
			width = len(c.name)
		}
	}
	var b strings.Builder
	b.WriteString(i18n.T().HelpHeader)
	for _, c := range help {
		fmt.Fprintf(&b, "\n  %-*s  %s", width, c.name, c.description)
	}
	return m.appendOutput(b.String())
}

// runMan backs "man <command>": with no argument it lists which commands
// have a man page (only the ones that actually take flags — everything else
// is already fully explained by its one-liner in "help"); with one it prints
// that command's manPages entry, or an error naming the typo if there isn't
// one.
func (m Model) runMan(rest []string) Model {
	if len(rest) == 0 {
		names := make([]string, 0, len(manPages))
		for name := range manPages {
			names = append(names, name)
		}
		sort.Strings(names)
		return m.appendOutput("usage: man <command>\navailable man pages: " + strings.Join(names, ", "))
	}
	name := strings.Join(rest, " ")
	page, ok := manPages[name]
	if !ok {
		return m.appendOutput(fmt.Sprintf("man: no manual entry for %q (type `help` for the full command list)", name))
	}
	return m.appendOutput(page)
}

// resolveConfigPath is configPath if set (tests use this), or the real
// platform default otherwise.
func (m Model) resolveConfigPath() (string, error) {
	if m.configPath != "" {
		return m.configPath, nil
	}
	return rommclient.DefaultConfigPath()
}

// resolveConfigPathOverride is resolveConfigPath, but override — a
// command's own --config flag, typed in the command box for that one
// invocation — takes priority over m.configPath when non-empty.
func (m Model) resolveConfigPathOverride(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	return m.resolveConfigPath()
}

func (m Model) runConfigShow(override string) Model {
	t := i18n.T()
	path, err := m.resolveConfigPathOverride(override)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err))
	}
	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err) + "\n" + t.HintTUIConfigInitCreate)
	}

	lines := []string{
		fmt.Sprintf(t.LineConfigFileFmt, path),
		fmt.Sprintf(t.LineRommURLFmt, cfg.URL),
		fmt.Sprintf(t.LineTokenFmt, maskToken(cfg.Token)),
	}
	if cfg.DeviceID != "" {
		lines = append(lines, fmt.Sprintf(t.LineDeviceIDFmt, cfg.DeviceID))
	} else {
		lines = append(lines, t.LineDeviceIDNotRegistered)
	}
	return m.appendOutput(strings.Join(lines, "\n"))
}

func (m Model) runDevices(override string) Model {
	t := i18n.T()
	path, err := m.resolveConfigPathOverride(override)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err))
	}
	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err) + "\n" + t.HintTUIConfigInitFirst)
	}
	if cfg.DeviceID == "" {
		return m.appendOutput(fmt.Sprintf(t.LineDeviceNameNotRegisteredFmt, defaultDeviceName))
	}
	return m.appendOutput(fmt.Sprintf(t.LineDeviceIDAndNameFmt, cfg.DeviceID, defaultDeviceName))
}

// runWatchInstall/runWatchUninstall back "watch install"/"watch uninstall"
// (VIG01.4), sharing internal/watcher's install logic with the plain CLI's
// own `arksync watch install`/`watch uninstall` (cmd/arksync/watch_cmd.go)
// rather than reimplementing the unit-file/systemctl plumbing here. Both are
// synchronous Model methods, not tea.Cmd-driven like the network-calling
// commands above — same reasoning as runDevices/runConfigShow: this is
// local file + subprocess work, not a network round-trip worth keeping the
// UI responsive during.
//
// onInsert and syncArgs are whatever parseWatchInstallArgs already validated
// (gui/tui/sync, plus syncArgs' own -g/-s/--all tokens when onInsert is
// "sync") — same flags and same semantics as the CLI's own
// `watch install --on-insert`/-g/-s/--all.
func (m Model) runWatchInstall(onInsert string, syncArgs []string) Model {
	install := m.installWatchService
	if install == nil {
		install = func(execPath string, opts watcher.InstallOptions) (string, error) {
			return watcher.Install(execPath, opts, watcher.DefaultServiceDeps())
		}
	}
	execPath, err := os.Executable()
	if err != nil {
		return m.appendOutput(fmt.Sprintf(i18n.T().MsgWatchInstallExecPathFailedFmt, err))
	}
	log, err := install(execPath, watcher.InstallOptions{OnInsert: onInsert, SyncArgs: syncArgs})
	if err != nil {
		return m.appendOutput(strings.TrimRight(log, "\n") + "\n" + fmt.Sprintf(i18n.T().MsgCommandErrorFmt, "watch install", err))
	}
	return m.appendOutput(strings.TrimRight(log, "\n"))
}

func (m Model) runWatchUninstall() Model {
	uninstall := m.uninstallWatchService
	if uninstall == nil {
		uninstall = func() (string, error) { return watcher.Uninstall(watcher.DefaultServiceDeps()) }
	}
	log, err := uninstall()
	if err != nil {
		return m.appendOutput(strings.TrimRight(log, "\n") + "\n" + fmt.Sprintf(i18n.T().MsgCommandErrorFmt, "watch uninstall", err))
	}
	return m.appendOutput(strings.TrimRight(log, "\n"))
}

// formatAccountsList renders cfg's known RomM accounts one per line, each
// marked "fully configured" (has a token) or "doesn't have token" (a
// placeholder, typically discovered via another account's admin-scoped
// ListUsers call), plus ", default" for whichever one ResolveSyncAccount("")
// would actually pick right now.
func formatAccountsList(cfg *rommclient.Config) string {
	t := i18n.T()
	usable := cfg.UsableAccounts()
	var b strings.Builder
	b.WriteString(t.HeaderRommAccounts)
	for _, a := range cfg.Accounts {
		status := t.StatusNoToken
		if a.HasToken() {
			status = t.StatusFullyConfigured
		}
		isDefault := cfg.ActiveUsername == a.Username || (cfg.ActiveUsername == "" && len(usable) == 1 && a.HasToken())
		if isDefault {
			status += t.SuffixDefault
		}
		fmt.Fprintf(&b, "\n  %-20s (%s)", a.Username, status)
	}
	return b.String()
}

// placeholderUsernames returns every known-but-tokenless account's
// username, in cfg.Accounts order.
func placeholderUsernames(cfg *rommclient.Config) []string {
	var names []string
	for _, a := range cfg.Accounts {
		if !a.HasToken() {
			names = append(names, a.Username)
		}
	}
	return names
}

// runConfigUsers is "config users"'s whole job: list every known account,
// then — if any are still tokenless placeholders — offer to add one of
// their tokens right now, the TUI's conversational equivalent of the CLI's
// `config users set-token <username>`.
func (m Model) runConfigUsers(override string) Model {
	t := i18n.T()
	path, err := m.resolveConfigPathOverride(override)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err))
	}
	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err) + "\n" + t.HintTUIConfigInitCreate)
	}
	if len(cfg.Accounts) == 0 {
		return m.appendOutput(t.MsgNoAccountsYetTUI)
	}
	m = m.appendOutput(formatAccountsList(cfg))

	placeholders := placeholderUsernames(cfg)
	if len(placeholders) == 0 {
		return m
	}
	options := make([]PromptOption, 0, len(placeholders)+1)
	for _, u := range placeholders {
		options = append(options, PromptOption{Label: u})
	}
	noOption := t.No
	options = append(options, PromptOption{Label: noOption})
	m = m.startPrompt(
		NewPrompt(t.QAddTokenForUser, options, false),
		func(m Model, answer string) (Model, tea.Cmd) {
			if answer == noOption {
				return m, nil
			}
			return m.startAddAccountToken(answer, override)
		},
	)
	return m
}

// startAddAccountToken asks for username's own Client API Token, then
// verifies (via CurrentUser) that it really belongs to username before
// saving it — the same "never mislabel an account" rule
// cmdConfigUsersSetToken enforces on the CLI side. It also implements
// "config users set-token <username>" directly, reached from dispatch with
// no prior "config users" listing. override is this one invocation's
// --config, if given (see resolveConfigPathOverride).
func (m Model) startAddAccountToken(username, override string) (Model, tea.Cmd) {
	t := i18n.T()
	return m.startPrompt(
		NewSecretPrompt(fmt.Sprintf(t.QTokenForFmt, username)),
		func(m Model, token string) (Model, tea.Cmd) {
			if strings.TrimSpace(token) == "" {
				return m.appendOutput(t.MsgAccountTokenEmpty), nil
			}
			path, err := m.resolveConfigPathOverride(override)
			if err != nil {
				return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err)), nil
			}
			cfg, err := rommclient.LoadConfig(path)
			if err != nil {
				return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err)), nil
			}
			m = m.appendOutput(fmt.Sprintf(t.MsgTestingConnectionAsFmt, username))
			return m, verifyAccountTokenCmd(cfg, path, username, token, m.newClient, onAccountTokenVerified)
		},
	), nil
}

// accountTokenVerifiedMsg carries verifyAccountTokenCmd's result back to
// Update — "config users"'s own version of configVerifiedMsg, confirming a
// token's real username via CurrentUser before it's ever saved under one.
type accountTokenVerifiedMsg struct {
	cfg      *rommclient.Config
	path     string
	username string
	token    string
	me       rommclient.User
	err      error
	onDone   func(m Model, cfg *rommclient.Config, path, username, token string, me rommclient.User, err error) Model
}

// verifyAccountTokenCmd builds a client scoped to token (cfg.WithToken,
// leaving cfg itself untouched) and confirms it really belongs to username
// via CurrentUser — the one network round trip this flow needs.
func verifyAccountTokenCmd(cfg *rommclient.Config, path, username, token string, newClient func(*rommclient.Config) (configVerifier, error), onDone func(Model, *rommclient.Config, string, string, string, rommclient.User, error) Model) tea.Cmd {
	if newClient == nil {
		newClient = func(cfg *rommclient.Config) (configVerifier, error) {
			return rommclient.NewClientFromConfig(cfg)
		}
	}
	return func() tea.Msg {
		client, err := newClient(cfg.WithToken(token))
		var me rommclient.User
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), verifyTimeout)
			defer cancel()
			me, err = client.CurrentUser(ctx)
		}
		return accountTokenVerifiedMsg{cfg: cfg, path: path, username: username, token: token, me: me, err: err, onDone: onDone}
	}
}

// onAccountTokenVerified is startAddAccountToken's verifyAccountTokenCmd
// callback: only saves the token once CurrentUser confirms it really
// belongs to the username it was added under.
func onAccountTokenVerified(m Model, cfg *rommclient.Config, path, username, token string, me rommclient.User, err error) Model {
	t := i18n.T()
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgAccountTokenVerifyFailedFmt, err))
	}
	if me.Username != username {
		return m.appendOutput(fmt.Sprintf(t.MsgAccountTokenWrongUserFmt, me.Username, username))
	}
	cfg.SetAccount(me.Username, me.ID, token)
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err))
	}
	m = m.appendOutput(t.MsgSuccess)
	return m.appendOutput(fmt.Sprintf(t.MsgTokenSavedForFmt, me.Username))
}

// startConfigUsersRefresh is "config users refresh"'s whole job: ask RomM
// (via ListUsers) who else is on the server using whichever saved account
// already has a token (falling back to the config's own legacy top-level
// token, same as cmd/arksync's cmdConfigUsersRefresh — LoadConfig's
// Validate requires that field non-empty, so this fallback always has
// something to use), label every discovered username as a known account,
// and save.
func (m Model) startConfigUsersRefresh(override string) (Model, tea.Cmd) {
	t := i18n.T()
	path, err := m.resolveConfigPathOverride(override)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err)), nil
	}
	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err) + "\n" + t.HintTUIConfigInitFirst), nil
	}

	lookupToken := cfg.Token
	if usable := cfg.UsableAccounts(); len(usable) > 0 {
		lookupToken = usable[0].Token
	}
	return m, refreshUsersCmd(cfg, path, lookupToken, m.newClient, onUsersRefreshed)
}

// usersRefreshedMsg carries refreshUsersCmd's result back to Update —
// "config users refresh"'s own version of configVerifiedMsg/
// accountTokenVerifiedMsg above.
type usersRefreshedMsg struct {
	cfg    *rommclient.Config
	path   string
	users  []rommclient.User
	err    error
	onDone func(m Model, cfg *rommclient.Config, path string, users []rommclient.User, err error) Model
}

// refreshUsersCmd builds a client scoped to token (cfg.WithToken, leaving
// cfg itself untouched) and lists every RomM user it can see — the one
// network round trip "config users refresh" needs.
func refreshUsersCmd(cfg *rommclient.Config, path, token string, newClient func(*rommclient.Config) (configVerifier, error), onDone func(Model, *rommclient.Config, string, []rommclient.User, error) Model) tea.Cmd {
	if newClient == nil {
		newClient = func(cfg *rommclient.Config) (configVerifier, error) {
			return rommclient.NewClientFromConfig(cfg)
		}
	}
	return func() tea.Msg {
		client, err := newClient(cfg.WithToken(token))
		var users []rommclient.User
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), verifyTimeout)
			defer cancel()
			users, err = client.ListUsers(ctx)
		}
		return usersRefreshedMsg{cfg: cfg, path: path, users: users, err: err, onDone: onDone}
	}
}

// onUsersRefreshed is startConfigUsersRefresh's refreshUsersCmd callback:
// labels every discovered username as a known account (SetAccount never
// clobbers an existing token with the empty one ListUsers alone can
// provide — see rommclient.Config.SetAccount) and persists the result.
func onUsersRefreshed(m Model, cfg *rommclient.Config, path string, users []rommclient.User, err error) Model {
	t := i18n.T()
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgListUsersFailedFmt, err))
	}
	added := 0
	for _, u := range users {
		if _, ok := cfg.AccountFor(u.Username); !ok {
			added++
		}
		cfg.SetAccount(u.Username, u.ID, "")
	}
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err))
	}
	return m.appendOutput(fmt.Sprintf(t.MsgFetchedUsersFmt, len(users), added))
}

// runConfigUsersDefault is "config users default <username>"'s whole job:
// mark username as the account sync uses when none is given explicitly —
// the TUI's equivalent of cmd/arksync's cmdConfigUsersDefault.
func (m Model) runConfigUsersDefault(username, override string) Model {
	t := i18n.T()
	path, err := m.resolveConfigPathOverride(override)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err))
	}
	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err) + "\n" + t.HintTUIConfigInitFirst)
	}
	if err := cfg.SetActiveAccount(username); err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgCommandErrorFmt, "config users default", err))
	}
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err))
	}
	return m.appendOutput(fmt.Sprintf(t.MsgDefaultAccountNowFmt, username))
}

// schemeOptions is the protocol picker startConfigInit opens with — asked
// separately from the address itself (rather than requiring the user to
// type "https://" by hand) because a bare hostname like "romm.local" with no
// scheme at all silently parses as a path with an empty scheme
// (url.Parse's behavior), which rommclient then rejects with a confusing
// "base URL must be http or https, got \"\"" — not obviously about a missing
// scheme unless you already know to look for one.
func schemeOptions() []PromptOption {
	return []PromptOption{
		{Label: "https", Description: i18n.T().DescRecommended},
		{Label: "http"},
	}
}

// overwriteOptions is the yes/no choice startConfigInit opens with when a
// config already exists, instead of silently walking straight into the
// protocol/address/token prompts and overwriting it on success.
func overwriteOptions() []PromptOption {
	t := i18n.T()
	return []PromptOption{
		{Label: t.No, Description: t.DescKeepCurrentConfig},
		{Label: t.Yes, Description: t.DescReplaceConfig},
	}
}

// startConfigInit asks for the RomM connection's protocol, then its address,
// then the token, then verifies and writes the config file — the same
// pieces of information cmdConfigInit's flags require, just gathered
// through Prompt instead of --url/stdin. If a config already exists at the
// resolved path, it confirms before starting that flow at all, so a stray
// "config init" doesn't silently clobber a working setup.
func (m Model) startConfigInit() Model {
	t := i18n.T()
	path, pathErr := m.resolveConfigPath()
	if pathErr == nil {
		if existing, err := rommclient.LoadConfig(path); err == nil {
			yes := t.Yes
			return m.startPrompt(
				NewPrompt(fmt.Sprintf(t.QConfigAlreadyExistsFmt, existing.URL), overwriteOptions(), false),
				func(m Model, answer string) (Model, tea.Cmd) {
					if answer != yes {
						return m.appendOutput(t.MsgConfigInitCancelled), nil
					}
					return m.startConfigInitFlow(), nil
				},
			)
		}
	}
	return m.startConfigInitFlow()
}

// startConfigInitFlow is startConfigInit's actual protocol/address/token
// prompt chain, factored out so startConfigInit can gate it behind an
// overwrite confirmation without duplicating it.
func (m Model) startConfigInitFlow() Model {
	t := i18n.T()
	return m.startPrompt(
		NewPrompt(t.QScheme, schemeOptions(), false),
		func(m Model, scheme string) (Model, tea.Cmd) {
			return m.startPrompt(
				NewPrompt(fmt.Sprintf(t.QAddressFmt, scheme+"://"), nil, true),
				func(m Model, address string) (Model, tea.Cmd) {
					address = strings.TrimSpace(address)
					if address == "" {
						return m.appendOutput(t.MsgAddressEmpty), nil
					}
					// The user already picked the scheme; strip one if they
					// typed it again out of habit rather than ending up with
					// "https://https://...".
					address = strings.TrimPrefix(address, "http://")
					address = strings.TrimPrefix(address, "https://")
					url := scheme + "://" + address
					return m.startPrompt(
						NewSecretPrompt(t.QToken),
						func(m Model, token string) (Model, tea.Cmd) {
							return m.finishConfigInit(url, token)
						},
					), nil
				},
			), nil
		},
	)
}

// finishConfigInit verifies the URL/token against the real RomM server
// before writing anything — config init used to accept any string as a
// "working" URL (e.g. "xixi") and write it straight to disk. Verification
// runs as a tea.Cmd so the "A testar..." line is visible immediately rather
// than only after a slow/unreachable server times out.
func (m Model) finishConfigInit(url, token string) (Model, tea.Cmd) {
	t := i18n.T()
	if strings.TrimSpace(token) == "" {
		return m.appendOutput(t.MsgTokenEmptyInit), nil
	}
	path, err := m.resolveConfigPath()
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err)), nil
	}
	cfg := &rommclient.Config{URL: url, Token: token}
	m = m.appendOutput(fmt.Sprintf(t.MsgTestingConnectionFmt, url))
	return m, verifyConnectionCmd(cfg, path, m.newClient, onConfigInitVerified)
}

// onConfigInitVerified is finishConfigInit's verifyConnectionCmd callback:
// on success, write the config; on failure, report it and leave the old
// (or no) config file untouched.
func onConfigInitVerified(m Model, cfg *rommclient.Config, path string, err error, disc accountDiscovery) Model {
	t := i18n.T()
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigInitVerifyFailedFmt, cfg.URL, err))
	}
	applyAccountDiscovery(cfg, disc)
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err))
	}
	m = m.appendOutput(t.MsgSuccess)
	m = m.appendOutput(fmt.Sprintf(t.MsgWroteConfigURLFmt, path, cfg.URL, maskToken(cfg.Token)))
	return m.reportAccountDiscovery(disc)
}

func (m Model) startSetToken() Model {
	t := i18n.T()
	return m.startPrompt(
		NewSecretPrompt(t.QNewToken),
		func(m Model, token string) (Model, tea.Cmd) {
			if strings.TrimSpace(token) == "" {
				return m.appendOutput(t.MsgSetTokenEmpty), nil
			}
			path, err := m.resolveConfigPath()
			if err != nil {
				return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err)), nil
			}
			cfg, err := rommclient.LoadConfig(path)
			if err != nil {
				return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err) + "\n" + t.HintTUIConfigInitFirst), nil
			}
			cfg.Token = token
			m = m.appendOutput(fmt.Sprintf(t.MsgTestingConnectionFmt, cfg.URL))
			return m, verifyConnectionCmd(cfg, path, m.newClient, onSetTokenVerified)
		},
	)
}

// onSetTokenVerified is startSetToken's verifyConnectionCmd callback: on
// success, persist the new token; on failure, report it and leave the old
// token in place.
func onSetTokenVerified(m Model, cfg *rommclient.Config, path string, err error, disc accountDiscovery) Model {
	t := i18n.T()
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgSetTokenVerifyFailedFmt, err))
	}
	applyAccountDiscovery(cfg, disc)
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err))
	}
	m = m.appendOutput(t.MsgSuccess)
	m = m.appendOutput(fmt.Sprintf(t.MsgUpdatedTokenFmt, path, maskToken(cfg.Token)))
	return m.reportAccountDiscovery(disc)
}

// configVerifier captures exactly the *rommclient.Client methods
// verifyConnectionCmd/verifyAccountTokenCmd need — the same unit-test seam
// cmd/arksync's SyncEngine interface (engine_iface.go) uses for cmdSync:
// *rommclient.Client satisfies this structurally, and tests substitute a
// fake via Model.newClient to exercise "don't persist until it actually
// works" without a real (or even fake-HTTPS) RomM server.
type configVerifier interface {
	ListROMs(ctx context.Context) ([]rommclient.ROM, error)
	CurrentUser(ctx context.Context) (rommclient.User, error)
	ListUsers(ctx context.Context) ([]rommclient.User, error)
}

// accountDiscovery is verifyConnectionCmd's best-effort "who is this token,
// and who else is on this server" result, gathered in the same round trip
// as the connection check: ok is false whenever CurrentUser itself failed
// (a server too old to have it, a token scoped narrower than "me.read",
// ...) — not a hard failure, just nothing to label the account with.
// Others, from ListUsers, is nil unless this particular token also happens
// to carry RomM's admin-ish "users.read" scope (see
// docs-work/romm-user-separation.md); most tokens won't, and that's fine —
// it's bonus discovery, never required.
type accountDiscovery struct {
	me     rommclient.User
	ok     bool
	others []rommclient.User
}

// applyAccountDiscovery merges disc into cfg.Accounts: cfg's own token
// under its real username (always, when disc.ok), plus every other
// discovered username as a tokenless placeholder. A no-op when !disc.ok.
func applyAccountDiscovery(cfg *rommclient.Config, disc accountDiscovery) {
	if !disc.ok {
		return
	}
	cfg.SetAccount(disc.me.Username, disc.me.ID, cfg.Token)
	for _, u := range disc.others {
		cfg.SetAccount(u.Username, u.ID, "")
	}
}

// reportAccountDiscovery appends a short, optional line about what
// accountDiscovery found — silent when CurrentUser itself didn't succeed,
// since that's a non-event (verification already succeeded on its own
// terms; this is purely a bonus).
func (m Model) reportAccountDiscovery(disc accountDiscovery) Model {
	if !disc.ok {
		return m
	}
	t := i18n.T()
	m = m.appendOutput(fmt.Sprintf(t.MsgSignedInAsFmt, disc.me.Username))
	if len(disc.others) > 1 {
		m = m.appendOutput(fmt.Sprintf(t.MsgAlsoFoundUsersFmt, len(disc.others)))
	}
	return m
}

// configVerifiedMsg carries verifyConnectionCmd's result back to Update.
// onDone is supplied by whichever flow (config init vs set-token) kicked the
// verification off, so one message type and one Update case serve both.
type configVerifiedMsg struct {
	cfg       *rommclient.Config
	path      string
	err       error
	discovery accountDiscovery
	onDone    func(m Model, cfg *rommclient.Config, path string, err error, disc accountDiscovery) Model
}

// verifyConnectionCmd checks cfg's URL/token against a real RomM server
// before anything gets persisted. A single authenticated ListROMs call
// exercises both reachability and token validity in one request — there's
// no separate unauthenticated endpoint to test the URL alone, so "testing
// the URL" and "testing the token" happen together. Once that succeeds, it
// also best-effort tries CurrentUser (then ListUsers) on the same client —
// see accountDiscovery's doc comment for why neither failing here is
// treated as the verification itself failing. newClient is nil in
// production (the real rommclient.NewClientFromConfig); tests override it.
func verifyConnectionCmd(cfg *rommclient.Config, path string, newClient func(*rommclient.Config) (configVerifier, error), onDone func(Model, *rommclient.Config, string, error, accountDiscovery) Model) tea.Cmd {
	if newClient == nil {
		newClient = func(cfg *rommclient.Config) (configVerifier, error) {
			return rommclient.NewClientFromConfig(cfg)
		}
	}
	return func() tea.Msg {
		client, err := newClient(cfg)
		var disc accountDiscovery
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), verifyTimeout)
			defer cancel()
			_, err = client.ListROMs(ctx)
			if err == nil {
				if me, meErr := client.CurrentUser(ctx); meErr == nil {
					disc.me, disc.ok = me, true
					if others, usersErr := client.ListUsers(ctx); usersErr == nil {
						disc.others = others
					}
				}
			}
		}
		return configVerifiedMsg{cfg: cfg, path: path, err: err, discovery: disc, onDone: onDone}
	}
}

// maskToken renders a token as a partial, non-reconstructible preview —
// SECURITY.md section 1 ("the token must never appear in ... output ...
// in full"). Duplicated from cmd/arksync/config_cmd.go (unexported there,
// package main can't be imported) rather than exported just for this.
func maskToken(token string) string {
	if token == "" {
		return "(none)"
	}
	const (
		prefix   = "rmm_"
		tailLen  = 4
		minShown = len(prefix) + tailLen
	)
	if len(token) <= minShown {
		return "****"
	}
	head := prefix
	if !strings.HasPrefix(token, prefix) {
		head = token[:4]
	}
	return head + "****..." + token[len(token)-tailLen:]
}
