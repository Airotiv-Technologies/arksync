package i18n

import (
	"sync/atomic"
)

// Catalog is every translatable string arksync's TUI, readable CLI output,
// and internal/conflict's prompts use. Every field is a plain string (most
// are fmt verb templates, e.g. "%s: %v") — never itself untrusted input, so
// there is no format-string injection risk: callers always pass the
// catalog's own field as fmt's format argument and any runtime data (a
// username, a path, an error) only ever appears as a %s/%q/%d/%v *argument*,
// never concatenated into the template itself. catalog_test.go checks every
// locale defines every field (reflection-based completeness) and that each
// locale's field uses the same set of fmt verbs as English's (catching a
// translation that drops/reorders a placeholder, which would otherwise only
// surface as a runtime "%!s(MISSING)" or a panic).
type Catalog struct {
	// --- Common / shared across surfaces ---

	Yes string // the affirmative choice in a yes/no prompt (also compared against the typed answer — see cmd/arksync/tui/dispatch.go's startConfigInit)
	No  string // the negative choice in a yes/no prompt (same dual display/comparison use)

	StatusFullyConfigured string // an account that has a token
	StatusNoToken         string // "fully configured"'s counterpart: a known-but-tokenless account
	SuffixDefault         string // appended to an account's status when it's the implicit/explicit default, e.g. ", default"

	MsgNothingToSync   string // the whole plan (or game plan) has zero actions
	MsgWarningFmt      string // "warning: %v" wrapper used around a handful of non-fatal issues
	MsgConfigErrorFmt  string // "config error: %v" wrapper, the most common CLI/TUI failure prefix
	MsgCommandErrorFmt string // "%s: %v" — generic "<command>: <error>" wrapper used where the command name itself varies
	MsgErrorFmt        string // "error: %v" — sync_cmd.go's reportSyncFailure's own generic error line

	// LabelSucceeded/Failed/Skipped feed the "Succeeded: %d  Failed: %d
	// Skipped: %d" summary lines (sync_cmd.go's renderSyncResult, tui/sync.go's
	// onSyncDone/onSyncGamesDone) — kept as a single formatted template per
	// surface (MsgSyncSummaryFmt/MsgGamesSyncSummaryFmt below) rather than
	// composed from these three, since English word order ("Succeeded: N
	// Failed: N Skipped: N") doesn't translate the same way into every
	// language; these three alone exist for places that show one count in
	// isolation.
	MsgSyncSummaryFmt      string // "Succeeded: %d  Failed: %d  Skipped: %d"
	MsgGamesSyncSummaryFmt string // the games-phase counterpart, distinct wording from the CLI's own plain "Games succeeded: ..." line — see MsgCLIGamesSyncSummaryFmt
	LabelSessionLogFmt     string // "Session log: %s"

	// --- internal/conflict (DescribeConflict/TerminalPrompt/DescribeBackup) ---

	ConflictPlayedOnBothFmt  string // "%s (%s) was played on both this device and the server since the last sync.\n"
	ConflictLocalChangedFmt  string // "  This device's save was last changed: %s\n"
	ConflictRemoteChangedFmt string // "  The server's save was last changed:  %s\n"
	ConflictOverwriteNote    string // "Keeping one version will overwrite the other (a backup of the one that gets overwritten is kept automatically).\n"
	ConflictTimeUnknown      string // formatTime's zero-time fallback, "unknown"
	ConflictWhatToDo         string // "What would you like to do?"
	ConflictOptionKeepLocal  string // "  1) Keep this device's version (replace the server's with it)"
	ConflictOptionKeepRemote string // "  2) Keep the server's version (replace this device's with it)"
	ConflictOptionSkip       string // "  3) Skip for now (leave both as they are; ask again next sync)"
	ConflictInvalidChoice    string // "Please enter 1, 2, or 3."
	ConflictBackupSavedFmt   string // DescribeBackup: "The previous version of %s was saved to %s before being replaced."

	// --- cmd/arksync/tui/prompt.go ---

	PromptFreeTextPlaceholder string // textinput.Placeholder for a free-text Prompt, e.g. config init's address/token
	PromptMultiSelectAll      string // the synthetic "select/deselect all" row 0 label in a MultiSelect Prompt
	PromptMultiSelectHint     string // the "(space to toggle, Enter to confirm)" footer line
	PromptFreeTextOptionLabel string // the trailing "type something else..." row label when AllowFreeText is set alongside real options

	// --- cmd/arksync/tui/dispatch.go ---

	UnknownCommandFmt string // "unknown command: %q (type `help` for the full list)"
	HelpHeader        string // "Available commands:" — runHelp's banner

	HelpSync                string
	HelpSyncGamesOnly       string
	HelpSyncSavesOnly       string
	HelpKeepLocalAll        string
	HelpKeepRemoteAll       string
	HelpSkipAll             string
	HelpConfigShow          string
	HelpConfigInit          string
	HelpConfigSetToken      string
	HelpConfigUsers         string
	HelpConfigUsersRefresh  string
	HelpConfigUsersSetToken string
	HelpConfigUsersDefault  string
	HelpDevices             string
	HelpWatchInstall        string
	HelpWatchUninstall      string
	HelpVersion             string
	HelpHelp                string
	HelpQuit                string

	LineConfigFileFmt              string // "Config file: %s"
	LineRommURLFmt                 string // "RomM URL:    %s"
	LineTokenFmt                   string // "Token:       %s"
	LineDeviceIDFmt                string // "Device ID:   %s"
	LineDeviceIDNotRegistered      string // "Device ID:   (not yet registered; run `sync` once)"
	LineDeviceNameNotRegisteredFmt string // "Device name: %s (not yet registered; run `sync` once to register)"
	LineDeviceIDAndNameFmt         string // "Device ID:   %s\nDevice name: %s"

	HeaderRommAccounts  string // "RomM accounts:" (no path — TUI's own listing)
	MsgNoAccountsYetTUI string // "No RomM accounts known yet. Run `config init` (it tries to label its own token automatically) to get started."
	QAddTokenForUser    string // "Do you want to add a token for one of these users now?"

	DescRecommended       string // schemeOptions' "recommended" hint on https
	DescKeepCurrentConfig string // overwriteOptions' "no" description
	DescReplaceConfig     string // overwriteOptions' "yes" description

	QConfigAlreadyExistsFmt      string // "You already have a config for %s. Do you want to replace it?"
	MsgConfigInitCancelled       string // "config init: cancelled, the current config was kept"
	QScheme                      string // "RomM instance protocol?"
	QAddressFmt                  string // "Address (without %q, e.g. romm.example.lan or romm.example.lan:8080)?"
	MsgAddressEmpty              string // "config init: address cannot be empty"
	QToken                       string // "Client API Token?"
	MsgTokenEmptyInit            string // "config init: token cannot be empty"
	MsgTestingConnectionFmt      string // "Testing connection to %s..."
	MsgConfigInitVerifyFailedFmt string // "config init: could not confirm the connection to %s: %v"
	MsgSuccess                   string // "SUCCESS!!!"
	MsgWroteConfigURLFmt         string // "Wrote config to %s (mode 0600). URL: %s Token: %s"

	QNewToken                  string // "New Client API Token?"
	MsgSetTokenEmpty           string // "config set-token: token cannot be empty"
	MsgSetTokenVerifyFailedFmt string // "config set-token: could not confirm the connection with the new token: %v"
	MsgUpdatedTokenFmt         string // "Updated token in %s. Token: %s"

	QTokenForFmt                   string // "Client API Token for %s?"
	MsgAccountTokenEmpty           string // "config users: token cannot be empty"
	MsgAccountTokenVerifyFailedFmt string // "config users: could not confirm this token: %v"
	MsgAccountTokenWrongUserFmt    string // "config users: this token belongs to %q, not %q — it was not saved"
	MsgTokenSavedForFmt            string // "Token saved for %s."
	MsgTestingConnectionAsFmt      string // "Testing connection as %s..."

	MsgFetchedUsersFmt      string // "Fetched %d user(s) from RomM, %d new."
	MsgSignedInAsFmt        string // "Signed in as %s."
	MsgAlsoFoundUsersFmt    string // "Also found %d RomM user(s) on this server — run `config users` to see them."
	MsgDefaultAccountNowFmt string // "Default sync account is now %s."

	MsgSyncAlreadyInProgress string // "sync: already in progress"

	// --- cmd/arksync/tui/sync.go ---

	QCardNoMarker                 string // "This card doesn't have an owner marker yet. Which account(s) does it belong to?"
	MsgMultiUserSyncDone          string // "Multi-user sync complete."
	MsgBuildingPlan               string // "Building the sync plan..."
	MsgConflictsPendingFmt        string // "%d conflict(s) left to resolve — use ↑/↓ + Enter on \"Changes\" to pick one at a time, or type keep-local-all / keep-remote-all / skip-all."
	MsgDryRunPlanHeader           string // "Dry run — sync plan (nothing has been changed):"
	MsgDryRunNothingToSync        string // "Dry run: nothing to sync." (TUI formatDryRunPlan's empty-plan case)
	MsgSyncingGames               string // "Syncing games (ROMs)..."
	DescKeepLocal                 string // conflict-resolution option description: "Keep this device's version"
	DescKeepRemote                string // "Keep the server's version"
	DescSkipConflict              string // "Leave unresolved (asks again next sync)"
	MsgUnexpectedAnswerFmt        string // "sync: unexpected answer %q"
	MsgNoSyncInProgress           string // "sync: no sync in progress"
	MsgNoConflictsPending         string // "sync: no conflicts to resolve"
	MsgConflictsResolvedAsFmt     string // "sync: %d conflict(s) resolved as %q"
	MsgSyncing                    string // "Syncing..."
	MsgSyncingActionFmt           string // "Syncing: [%s] %s (%s)..."
	MsgGamesSyncErrorFmt          string // "sync (games): %v"
	MsgWarnCouldNotSaveMarkerFmt  string // "could not save this card's owner marker: %v" (wrapped by MsgWarningFmt)
	MsgWarnPersistDeviceIDFmt     string // "could not persist the registered device ID: %v" (wrapped by MsgWarningFmt)
	MsgConfigErrorCardDetectFmt   string // "config error: could not auto-detect the EASYROMS card: %v"
	MsgConfigErrorCardUnusableFmt string // "config error: --card %q is not usable: %v"
	MsgUnknownAccountFmt          string // "unknown or tokenless account %q (see `config users`)"

	// --- cmd/arksync main.go ---

	AppTagline           string // printUsage's opening description line
	UsageGDescFmt        string // the "-g/-s restrict..." explanatory line in printUsage
	WatchRunNote         string // printUsage's "watch run is normally only invoked by..." line
	UsageLangLine        string // printUsage's "--lang LANG   UI language: ..." line (INT02.4)
	UsageSeeDocsFmt      string // printUsage's trailing "See docs-work/..." line
	MsgUnknownCommandFmt string // "arksync: unknown command %q"
	MsgTUIErrorFmt       string // "arksync: tui error: %v"
	MsgGUIErrorFmt       string // "arksync: gui error: %v"

	// --- cmd/arksync/sync_cmd.go ---

	FlagCardUsage       string
	FlagDryRunUsage     string
	FlagOnConflictUsage string
	FlagJSONUsage       string
	FlagConfigPathUsage string // shared by every "--config" flag across commands
	FlagDeviceNameUsage string
	FlagAccountUsage    string
	UsageSyncHeader     string // "Usage of sync:"
	UsageSyncGDesc      string
	UsageSyncSDesc      string

	MsgUnknownPlatformTypeFmt        string // "sync: unknown platform type %q"
	MsgUnexpectedArgsFmt             string // "sync: unexpected argument(s): %v"
	HintConfigInitAtFmt              string // "hint: run `arksync config init` to create a config file at %s"
	MsgCardNoMarkerNonInteractiveFmt string // the ask-mode-with-no-terminal ambiguous-card error
	MsgDryRunShowingPlan             string // "Dry run: showing the plan, nothing has been changed."
	LabelGamesHeader                 string // "\nGames:"
	MsgCLIGamesSyncSummaryFmt        string // "Games succeeded: %d  Failed: %d  Skipped: %d"

	// --- cmd/arksync/mar01_multiuser.go ---

	PromptCardOwnersIntro     string // "This card has no owner marker yet. Which account(s) does it belong to?"
	PromptCardOwnersHint      string // "Type the numbers separated by spaces or commas, or \"all\"."
	MsgPickAtLeastOne         string // "sync: pick at least one account."
	MsgInvalidNumberFmt       string // "%q is not a valid number (1-%d)"
	MsgUnknownAccountNameFmt  string // "unknown account: %q"
	MsgROMDuplicateOfflineFmt string // the non-interactive decline warning in confirmROMDuplicate
	QROMDuplicateFmt          string // the interactive yes/no question in confirmROMDuplicate
	MsgPleaseAnswerYN         string // "please answer y or n"

	// --- cmd/arksync/config_cmd.go ---

	UsageConfig             string // "usage: arksync config <show|init|set-token|users> [flags]"
	MsgUnknownSubcommandFmt string // "%s: unknown subcommand %q (want: %s)"
	HintConfigInitURL       string // "hint: run `arksync config init --url <romm-url>` to create one"
	HintConfigInitURLFirst  string // "hint: run `arksync config init --url <romm-url>` first"
	HintConfigInitFirst     string // "hint: run `arksync config init` first"
	HintConfigInitCreate    string // "hint: run `arksync config init` to create one"
	HintTUIConfigInitCreate string // "hint: run `config init` to create one" (TUI phrasing, no arksync prefix)
	HintTUIConfigInitFirst  string // "hint: run `config init` first" (TUI phrasing, no arksync prefix)
	LinePinnedCertPathFmt   string
	LinePinnedCertSHA256Fmt string

	FlagURLUsage              string
	FlagTokenUsage            string
	FlagPinnedCertPathUsage   string
	FlagPinnedCertSHA256Usage string
	FlagRefreshTokenUsage     string
	FlagSetTokenUsage         string

	MsgURLRequired         string // "config init: --url is required, e.g. --url https://romm.example.lan"
	MsgWroteConfigTokenFmt string // "Wrote config to %s (mode 0600). Token: %s"

	MsgNoAccountsInPathFmt  string // "No RomM accounts known in %s yet."
	HintConfigUsersSetToken string
	HeaderRommAccountsAtFmt string // "RomM accounts (%s):"

	MsgListUsersFailedFmt string // "config users refresh: could not list users (this token needs RomM's \"users.read\"/admin permission): %v"

	UsageConfigUsersVerbFmt string // "usage: arksync config users %s <username> %s[-config PATH]"
	MsgVerifyTokenFailedFmt string // "config users set-token: could not verify this token: %v"
	MsgTokenWrongUserCLIFmt string // "config users set-token: this token belongs to %q, not %q — refusing to save it under the wrong username"
	MsgSavedTokenForFmt     string // "Saved token for %s. Token: %s"

	PromptEnterToken string // "Enter RomM Client API Token (not echoed-suppressed; prefer piping it in): "
	ErrNoTokenGiven  string // "no token given (stdin closed without input)"
	ErrEmptyToken    string // "empty token given"

	// --- cmd/arksync/devices_cmd.go ---

	LineDeviceIDNoneYet           string // "Device ID:   (none yet; run `arksync sync` once to register)"
	LineDeviceNameFmt             string // "Device name: %s (this installation's local label; used at registration time)"
	NoteDeviceListingUnavailable1 string
	NoteDeviceListingUnavailable2 string

	// --- cmd/arksync/watch_cmd.go ---

	UsageWatch                       string // "usage: arksync watch <install|uninstall|run>"
	FlagOnInsertUsage                string
	MsgOnInsertInvalidFmt            string // "%s: --on-insert must be \"gui\", \"tui\", or \"sync\", got %q"
	MsgWatchInstallExecPathFailedFmt string
	MsgWatchExecArgFmt               string // "watch uninstall: unexpected argument %q"
	MsgWatchDetectedSyncFmt          string // "watch: EASYROMS card detected at %s — syncing now"
	MsgWatchDetectedTUIFmt           string // "watch: EASYROMS card detected at %s — opening the TUI"
	MsgWatchDetectedGUIFmt           string // "watch: EASYROMS card detected at %s — opening the GUI and syncing"
	MsgWatchGUIErrorFmt              string // "watch: gui error: %v"
	MsgWatchTUIErrorFmt              string // "watch: tui error: %v"
	MsgWatchWatching                 string // "watch: watching for the EASYROMS card (Ctrl+C to stop)"

	// --- cmd/arksync/card.go ---

	ErrCardSymlinkMissingFmt   string // DetectCard's primary "could not find an EASYROMS card" explanation
	ErrCardSymlinkEmptyFmt     string
	ErrCardMountsUnreadableFmt string
	ErrCardNotUsableDirFmt     string
}

// current holds the process-wide active catalog, set once at startup (see
// SetLang) by main.go/tui.Run before any command dispatch happens. It's an
// atomic.Pointer rather than a plain package var guarded by a mutex: reads
// (every call to T()) vastly outnumber writes (exactly one, at startup,
// before any goroutine that could read concurrently is started — sync's own
// background goroutines in cmd/arksync/tui only ever read it), and an atomic
// pointer swap needs no lock for that access pattern.
var current atomic.Pointer[catalogWithLang]

type catalogWithLang struct {
	lang Lang
	cat  *Catalog
}

func init() {
	current.Store(&catalogWithLang{lang: Default, cat: &en})
}

// SetLang makes l the active language for every subsequent T() call. Called
// exactly once per process, early (main.go, before any subcommand/TUI
// dispatch), from the resolved flag/env value — see ResolveLang.
func SetLang(l Lang) {
	current.Store(&catalogWithLang{lang: l, cat: forLang(l)})
}

// CurrentLang reports the active language (for "version"/diagnostics, and
// for tests that want to confirm what ResolveLang picked).
func CurrentLang() Lang {
	return current.Load().lang
}

// T returns the active catalog ("T" for "translate", the conventional short
// name this pattern uses elsewhere) — every TUI/CLI/conflict call site reads
// strings from this, never from a locale's var directly, so they always see
// whatever SetLang last chose.
func T() *Catalog {
	return current.Load().cat
}

// forLang returns l's catalog, falling back to English for anything not in
// Supported() — defensive (ResolveLang/SetLang's own callers should never
// pass an unsupported Lang, but a zero-value Lang{} reaching here must still
// render something instead of a wall of empty strings).
func forLang(l Lang) *Catalog {
	switch l {
	case Portuguese:
		return &pt
	case French:
		return &fr
	case German:
		return &de
	case Japanese:
		return &ja
	default:
		return &en
	}
}
