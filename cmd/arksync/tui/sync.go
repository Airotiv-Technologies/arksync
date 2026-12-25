package tui

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"

	"arksync/internal/cardmarker"
	"arksync/internal/conflict"
	"arksync/internal/i18n"
	"arksync/internal/mapping"
	"arksync/internal/model"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

// syncEngine captures exactly the *syncengine.Engine methods "sync" drives —
// the same seam cmd/arksync's own SyncEngine interface (engine_iface.go)
// gives cmdSync, duplicated here (not imported: package main can't be
// imported by this package) with ExecuteWithProgress in place of Execute, so
// the TUI can stream per-action progress into the transcript as it happens
// instead of only learning results once the whole plan has run.
type syncEngine interface {
	EnsureDevice(ctx context.Context) (model.Device, error)
	BuildPlan(ctx context.Context) (*syncengine.BuildResult, error)
	ExecuteWithProgress(ctx context.Context, plan *model.SyncPlan, onProgress syncengine.ProgressFunc) (*syncengine.ExecuteResult, error)

	// BuildGamePlan/ExecuteGamesWithProgress are the ROM (games) sync
	// counterpart to BuildPlan/ExecuteWithProgress (SIN01), run automatically
	// right after the save sync finishes (startGamesSync) — COR01.2 found
	// "sync" never called either of these from the TUI at all, the same gap
	// cmd/arksync's own SyncEngine interface had. ExecuteGamesWithProgress
	// (rather than plain ExecuteGames) lets startGamesSync stream each game's
	// upload/download into the transcript as it happens, the same reason
	// ExecuteWithProgress is used over Execute above.
	BuildGamePlan(ctx context.Context) (*syncengine.GameBuildResult, error)
	ExecuteGamesWithProgress(ctx context.Context, plan *model.GamePlan, onProgress syncengine.GameProgressFunc) (*syncengine.GameExecuteResult, error)
}

// compile-time assertion that the real engine satisfies the interface above.
var _ syncEngine = (*syncengine.Engine)(nil)

// syncFlow is the state one "sync" invocation carries across the several
// messages it takes to finish (build -> resolve conflicts -> execute) — kept
// off Model's other fields since it only exists while a sync is in progress.
type syncFlow struct {
	cfgPath string
	cfg     *rommclient.Config
	engine  syncEngine

	plan    *model.SyncPlan
	logPath string

	// dryRun and policy carry the "sync" invocation's own --dry-run/
	// --on-conflict (via startSync's opts) across into onSyncBuilt, which is
	// where the plan actually becomes available to act on: dryRun stops
	// before any conflict review/execution happens at all, and policy (when
	// not conflict.PolicyAsk) auto-resolves pending conflicts the same way
	// typing keep-local-all/keep-remote-all/skip-all would, instead of
	// opening interactive review.
	dryRun bool
	policy conflict.ResolutionPolicy

	// onlyGames/onlySaves/gamesPlatforms/savesPlatforms are this invocation's
	// -g/-s (see syncArgs' doc comment) carried across into onSyncBuilt,
	// onSyncDone, and startGamesSync — the same places dryRun/policy are
	// threaded through, for the same reason: syncFlow is this command's
	// only state that survives across those separate messages.
	onlyGames      bool
	onlySaves      bool
	gamesPlatforms []string
	savesPlatforms []string
	allDirection   string

	// nextItem is the plan.Actions index the next syncProgressMsg applies
	// to. Tracked this way, rather than re-reading plan.Actions once
	// execution has started, because plan is at that point being mutated
	// concurrently by the goroutine running ExecuteWithProgress — reading
	// it from Update without synchronization would race with those writes.
	// Every syncProgressMsg instead carries its own copy of the action it
	// describes (made synchronously, inside the same goroutine, right after
	// Execute finishes mutating it — see startExecute).
	nextItem int

	// visibleItems is the side panel's current contents: a subset of
	// plan.Actions (see sidePanelVisible) kept as our own copy rather than
	// derived from plan.Actions on the fly, since plan.Actions can't be
	// safely re-read while ExecuteWithProgress is mutating it concurrently
	// (same reasoning as nextItem). refreshPlanItems rebuilds it from
	// scratch (safe pre-execution); onSyncProgress appends to it as
	// successes stream in.
	visibleItems []list.Item

	// events carries syncProgressMsg/syncDoneMsg from the background
	// ExecuteWithProgress goroutine back into Update via waitForSyncEvent.
	events chan tea.Msg
}

// newRealEngine builds the real *syncengine.Engine "sync" uses in
// production: a rommclient.Client from cfg, plus the engine itself scoped to
// cardPath and (if given) labeled deviceName. It is Model's default
// newEngine (nil means use this).
func newRealEngine(cfg *rommclient.Config, cardPath, deviceName string) (syncEngine, error) {
	client, err := rommclient.NewClientFromConfig(cfg)
	if err != nil {
		return nil, err
	}
	var opts []syncengine.Option
	if cfg.DeviceID != "" {
		opts = append(opts, syncengine.WithDevice(model.Device{ID: cfg.DeviceID}))
	}
	if deviceName != "" {
		opts = append(opts, syncengine.WithDeviceName(deviceName))
	}
	return syncengine.New(client, syncengine.ScanOptions{EASYROMSRoot: cardPath}, opts...)
}

// resolveCardPath finds the EASYROMS card's mount point via m.detectCard —
// the fallback startSync uses when "sync" wasn't given its own --card
// override.
func (m Model) resolveCardPath() (string, error) {
	if m.detectCard == nil {
		return "", fmt.Errorf("card auto-detection isn't available")
	}
	return m.detectCard()
}

func (m Model) resolveEngineBuilder() func(cfg *rommclient.Config, cardPath, deviceName string) (syncEngine, error) {
	if m.newEngine != nil {
		return m.newEngine
	}
	return newRealEngine
}

// syncArgs is "sync"'s parsed command-box flags (SHE01.3's flag-parity
// extension) — the TUI's own copy of cmd/arksync's syncOptions, minus
// --json: it has no meaning inside an interactive session, so typing it
// surfaces flag's own "flag provided but not defined" error, same as any
// other unsupported flag.
type syncArgs struct {
	cardPath   string
	dryRun     bool
	onConflict string
	configPath string
	deviceName string
	account    string

	// onlyGames/onlySaves/gamesPlatforms/savesPlatforms are -g/-s, the TUI's
	// own copy of cmd/arksync's syncOptions fields of the same name — see
	// that type's doc comment for the full semantics, including why both
	// flags at once cancels out to an ordinary full sync instead of being
	// an error.
	onlyGames      bool
	onlySaves      bool
	gamesPlatforms []string
	savesPlatforms []string

	// allDirection is cmd/arksync's --all origin (syncOptions.allDirection),
	// the TUI's own copy for the same reason as onlyGames/gamesPlatforms
	// above — see that field's doc comment for the full semantics.
	allDirection string

	// policy is onConflict already parsed via conflict.ParsePolicy — set by
	// startSync right after parseSyncArgs, so everything it's threaded
	// through from there on (the account picker, continueStartSync,
	// onSyncBuilt) doesn't need to re-parse or re-handle that error.
	policy conflict.ResolutionPolicy
}

// extractOptionalMultiValueFlag is cmd/arksync's function of the same name,
// duplicated here since package tui can't import package main — see
// parseSyncArgs' own doc comment. Keep in sync with
// cmd/arksync/sync_cmd.go's copy if either changes.
func extractOptionalMultiValueFlag(args []string, name string) (values []string, present bool, rest []string) {
	short, long := "-"+name, "--"+name
	rest = make([]string, 0, len(args))
	appendValue := func(raw string) {
		for _, part := range strings.Split(raw, ",") {
			if part = strings.TrimSpace(part); part != "" {
				values = append(values, part)
			}
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == short || a == long:
			present = true
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				appendValue(args[i])
			}
		case strings.HasPrefix(a, short+"="):
			present = true
			appendValue(strings.TrimPrefix(a, short+"="))
		case strings.HasPrefix(a, long+"="):
			present = true
			appendValue(strings.TrimPrefix(a, long+"="))
		default:
			rest = append(rest, a)
		}
	}
	return values, present, rest
}

// normalizeSyncPlatformType is cmd/arksync's function of the same name,
// duplicated here for the same reason as extractOptionalMultiValueFlag above.
func normalizeSyncPlatformType(raw string) (string, error) {
	slug := strings.ToLower(strings.TrimSpace(raw))
	if len(mapping.FoldersForRomMSlug(slug)) == 0 {
		return "", fmt.Errorf("unknown platform type %q", raw)
	}
	return slug, nil
}

// normalizeSyncPlatformTypes is cmd/arksync's function of the same name,
// duplicated here for the same reason as extractOptionalMultiValueFlag above.
func normalizeSyncPlatformTypes(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		norm, err := normalizeSyncPlatformType(r)
		if err != nil {
			return nil, err
		}
		out = append(out, norm)
	}
	return out, nil
}

// normalizeSyncDirection is cmd/arksync's function of the same name,
// duplicated here for the same reason as extractOptionalMultiValueFlag above.
func normalizeSyncDirection(raw string) (string, error) {
	dir := strings.ToLower(strings.TrimSpace(raw))
	if dir != "romm" && dir != "ark" {
		return "", fmt.Errorf("unknown --all origin %q (expected romm or ark)", raw)
	}
	return dir, nil
}

// parseSyncArgs parses "sync"'s own trailing tokens the same way
// cmd/arksync's parseSyncFlags parses argv — a separate flag.FlagSet rather
// than a shared one, since package tui can't import package main (main
// imports tui, not the other way around).
func parseSyncArgs(args []string) (*syncArgs, error) {
	gamesTypes, gamesPresent, args := extractOptionalMultiValueFlag(args, "g")
	savesTypes, savesPresent, args := extractOptionalMultiValueFlag(args, "s")
	allTypes, allPresent, args := extractOptionalMultiValueFlag(args, "all")

	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	opts := &syncArgs{}
	fs.StringVar(&opts.cardPath, "card", "", "")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "")
	fs.StringVar(&opts.onConflict, "on-conflict", "", "")
	fs.StringVar(&opts.configPath, "config", "", "")
	fs.StringVar(&opts.deviceName, "device-name", "", "")
	fs.StringVar(&opts.account, "account", "", "")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected argument(s): %v", fs.Args())
	}

	if allPresent {
		switch len(allTypes) {
		case 0:
			// Bare --all: both directions, already the default (SIN01.6).
		case 1:
			dir, err := normalizeSyncDirection(allTypes[0])
			if err != nil {
				return nil, err
			}
			opts.allDirection = dir
		default:
			return nil, fmt.Errorf("--all takes at most one origin, got %v", allTypes)
		}
	}

	switch {
	case gamesPresent && savesPresent:
		// No sensible "only" meaning; fall back to an ordinary full sync.
	case gamesPresent:
		opts.onlyGames = true
		if len(gamesTypes) > 0 {
			norm, err := normalizeSyncPlatformTypes(gamesTypes)
			if err != nil {
				return nil, err
			}
			opts.gamesPlatforms = norm
		}
	case savesPresent:
		opts.onlySaves = true
		if len(savesTypes) > 0 {
			norm, err := normalizeSyncPlatformTypes(savesTypes)
			if err != nil {
				return nil, err
			}
			opts.savesPlatforms = norm
		}
	}

	return opts, nil
}

func filterGameActionsByPlatform(actions []model.GameAction, platforms []string) []model.GameAction {
	out := actions[:0:0]
	for _, a := range actions {
		if slices.Contains(platforms, a.Platform) {
			out = append(out, a)
		}
	}
	return out
}

func filterSaveActionsByPlatform(actions []model.SyncAction, platforms []string) []model.SyncAction {
	out := actions[:0:0]
	for _, a := range actions {
		if slices.Contains(platforms, a.Platform) {
			out = append(out, a)
		}
	}
	return out
}

// filterGameActionsByDirection is cmd/arksync's function of the same name,
// duplicated here for the same reason as extractOptionalMultiValueFlag above.
func filterGameActionsByDirection(actions []model.GameAction, direction string) []model.GameAction {
	out := actions[:0:0]
	for _, a := range actions {
		switch direction {
		case "romm":
			if a.Decision == model.DecisionUpload {
				continue
			}
		case "ark":
			if a.Decision == model.DecisionDownload {
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

// multiUserQueue holds MAR01.4's remaining work once a card's marker (or a
// fresh multi-select answer) names more than one owner: the TUI's own sync
// machinery (syncFlow) only ever drives one account's sync at a time and is
// cleared well before the very last step (games sync) of a run finishes —
// see onSyncDone/onSyncGamesDone — so this is what "start the next marked
// user's run once this one's done" hangs off instead.
//
// Known gap (documented rather than silently missing — see
// docs-work/TODO-CONTEXT.md's MAR01 section): unlike the CLI
// (cmd/arksync/sync_cmd.go's cmdSyncMultiUser), this queue does not run
// MAR01.5's cross-user ROM-collision pre-pass/duplicate-prompt. A card
// shared by 2+ users synced from the TUI does not get that protection yet;
// use the CLI for that until it's ported.
type multiUserQueue struct {
	cfgPath  string
	cfg      *rommclient.Config // not yet scoped to any one account's token
	cardPath string
	opts     *syncArgs

	// remaining is every marked username still to run, in order — the one
	// currently running (via m.sync) is not in this list.
	remaining []string
}

// resolveAccountConfigForUsername mirrors cmd/arksync's
// resolveSyncAccountConfig, duplicated here for the same reason every other
// cmd/arksync-mirroring helper in this file is (package tui can't import
// package main): a config with no Accounts at all (username == "") is
// returned unchanged; otherwise username must resolve to a usable account
// (Config.ResolveSyncAccount's "explicit request wins outright" branch).
func resolveAccountConfigForUsername(cfg *rommclient.Config, username string) (*rommclient.Config, error) {
	if len(cfg.Accounts) == 0 {
		return cfg, nil
	}
	acct, ok := cfg.ResolveSyncAccount(username)
	if !ok {
		return nil, fmt.Errorf(i18n.T().MsgUnknownAccountFmt, username)
	}
	return cfg.WithToken(acct.Token), nil
}

// startSync begins the "sync" command: resolve config and the card
// (MAR01.2: the card must be known before its own marker can be read), then
// settle which RomM account(s) to sync — automatically for a legacy config,
// a config with exactly one usable account, or the one --account named;
// from the card's own marker file if MAR01.1 one exists naming a usable
// account; via an interactive multi-select otherwise (MAR01.3, replacing
// the old single-select picker) — before handing off to continueStartSync
// (one account) or startMultiUserSync (2+ marked accounts, MAR01.4).
func (m Model) startSync(opts *syncArgs) (Model, tea.Cmd) {
	t := i18n.T()
	if m.sync != nil {
		return m.appendOutput(t.MsgSyncAlreadyInProgress), nil
	}
	policy, err := conflict.ParsePolicy(opts.onConflict)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgCommandErrorFmt, "sync", err)), nil
	}
	opts.policy = policy

	path, err := m.resolveConfigPathOverride(opts.configPath)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err)), nil
	}
	cfg, err := rommclient.LoadConfigWithEnvOverrides(path)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err) + "\n" + t.HintTUIConfigInitCreate), nil
	}

	cardPath := opts.cardPath
	if cardPath == "" {
		cardPath, err = m.resolveCardPath()
		if err != nil {
			return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorCardDetectFmt, err)), nil
		}
	} else if info, err := os.Stat(cardPath); err != nil || !info.IsDir() {
		if err == nil {
			err = fmt.Errorf("%s exists but is not a directory", cardPath)
		}
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorCardUnusableFmt, cardPath, err)), nil
	}

	resolution, err := cardmarker.ResolveCardOwners(cardPath, cfg, opts.account)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err)), nil
	}
	for _, w := range resolution.Warnings {
		m = m.appendOutput(fmt.Sprintf(t.MsgWarningFmt, w))
	}
	if resolution.NeedsPrompt {
		return m.startCardOwnersPrompt(path, cfg, cardPath, opts, resolution.PromptCandidates)
	}
	return m.continueResolvedUsernames(path, cfg, cardPath, opts, resolution.Usernames)
}

// startCardOwnersPrompt asks (MAR01.3, multi-select with a "Todos" shortcut)
// which RomM account(s) this card belongs to — reached only when
// cardmarker.ResolveCardOwners couldn't settle it on its own (no usable
// marker, and Config.ResolveSyncAccount("") is itself ambiguous). The
// answer is saved as the card's marker (MAR01.2's "the answer writes the
// marker" step) before continuing.
func (m Model) startCardOwnersPrompt(path string, cfg *rommclient.Config, cardPath string, opts *syncArgs, candidates []rommclient.Account) (Model, tea.Cmd) {
	t := i18n.T()
	options := make([]PromptOption, 0, len(candidates))
	for _, a := range candidates {
		options = append(options, PromptOption{Label: a.Username})
	}
	m = m.startPrompt(
		NewMultiPrompt(t.QCardNoMarker, options),
		func(m Model, answer string) (Model, tea.Cmd) {
			usernames := strings.Split(answer, ",")
			if err := cardmarker.Save(cardPath, usernames); err != nil {
				m = m.appendOutput(fmt.Sprintf(t.MsgWarningFmt, fmt.Sprintf(t.MsgWarnCouldNotSaveMarkerFmt, err)))
			}
			return m.continueResolvedUsernames(path, cfg, cardPath, opts, usernames)
		},
	)
	return m, nil
}

// continueResolvedUsernames dispatches to the single-account path
// (continueStartSync) or MAR01.4's per-user loop (startMultiUserSync)
// depending on how many usernames were resolved — usernames is empty only
// for a legacy config (len(cfg.Accounts) == 0), in which case cfg is used
// completely unchanged, exactly as before MAR01.
func (m Model) continueResolvedUsernames(path string, cfg *rommclient.Config, cardPath string, opts *syncArgs, usernames []string) (Model, tea.Cmd) {
	if len(usernames) > 1 {
		return m.startMultiUserSync(path, cfg, cardPath, opts, usernames)
	}
	username := ""
	if len(usernames) == 1 {
		username = usernames[0]
	}
	acctCfg, err := resolveAccountConfigForUsername(cfg, username)
	if err != nil {
		return m.appendOutput(fmt.Sprintf(i18n.T().MsgCommandErrorFmt, "sync", err)), nil
	}
	return m.continueStartSync(path, acctCfg, cardPath, opts)
}

// startMultiUserSync is MAR01.4's entry point: queue every marked username
// after the first (sorted, for determinism) on m.multiUser, then start the
// first one's run via continueStartSync — finishMultiUserStep (called from
// onSyncDone/onSyncGamesDone, and from this function's own failure path)
// advances the queue once each user's run fully finishes, continuing even if
// one user's account fails to resolve or its engine fails to build.
func (m Model) startMultiUserSync(path string, cfg *rommclient.Config, cardPath string, opts *syncArgs, usernames []string) (Model, tea.Cmd) {
	sorted := append([]string(nil), usernames...)
	sort.Strings(sorted)

	m.multiUser = &multiUserQueue{cfgPath: path, cfg: cfg, cardPath: cardPath, opts: opts, remaining: sorted}
	return m.finishMultiUserStep()
}

// finishMultiUserStep advances MAR01.4's per-user queue: starts the next
// marked user's run if any remain, otherwise reports the queue as done and
// clears it. A no-op (returns m unchanged, nil cmd) when no multi-user sync
// is in progress at all — every pre-MAR01 single-account call site that
// reaches this (onSyncDone, onSyncGamesDone) does so unconditionally, so
// this must stay inert for them.
func (m Model) finishMultiUserStep() (Model, tea.Cmd) {
	q := m.multiUser
	if q == nil {
		return m, nil
	}
	if len(q.remaining) == 0 {
		m.multiUser = nil
		return m.appendOutput(i18n.T().MsgMultiUserSyncDone), nil
	}

	next := q.remaining[0]
	q.remaining = q.remaining[1:]
	acctCfg, err := resolveAccountConfigForUsername(q.cfg, next)
	if err != nil {
		// Continue on failure (MAR01.4): one user's account not resolving
		// must not stop the rest of the queue.
		m = m.appendOutput(fmt.Sprintf(i18n.T().MsgCommandErrorFmt, "sync", err))
		return m.finishMultiUserStep()
	}

	m = m.appendOutput(fmt.Sprintf("== %s ==", next))
	return m.continueStartSync(q.cfgPath, acctCfg, q.cardPath, q.opts)
}

// continueStartSync is startSync's (or finishMultiUserStep's) actual work,
// once which RomM account to use and which card to use are both settled:
// build the engine for cardPath, then kick off BuildPlan in the background
// (buildPlanCmd) so the UI stays responsive while it talks to the network.
// A failure building the engine still advances MAR01.4's queue (via
// finishMultiUserStep), if one is in progress, rather than stalling it.
func (m Model) continueStartSync(path string, cfg *rommclient.Config, cardPath string, opts *syncArgs) (Model, tea.Cmd) {
	t := i18n.T()
	engine, err := m.resolveEngineBuilder()(cfg, cardPath, opts.deviceName)
	if err != nil {
		m = m.appendOutput(fmt.Sprintf(t.MsgConfigErrorFmt, err))
		return m.finishMultiUserStep()
	}

	m.sync = &syncFlow{
		cfgPath: path, cfg: cfg, engine: engine, dryRun: opts.dryRun, policy: opts.policy,
		onlyGames: opts.onlyGames, onlySaves: opts.onlySaves,
		gamesPlatforms: opts.gamesPlatforms, savesPlatforms: opts.savesPlatforms,
		allDirection: opts.allDirection,
	}
	m = m.appendOutput(t.MsgBuildingPlan)
	return m, buildPlanCmd(engine)
}

// syncBuildMsg carries EnsureDevice+BuildPlan's outcome back to Update —
// err is set on failure (result is then nil).
type syncBuildMsg struct {
	device model.Device
	result *syncengine.BuildResult
	err    error
}

func buildPlanCmd(engine syncEngine) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		dev, err := engine.EnsureDevice(ctx)
		if err != nil {
			return syncBuildMsg{err: err}
		}
		result, err := engine.BuildPlan(ctx)
		if err != nil {
			return syncBuildMsg{err: err}
		}
		return syncBuildMsg{device: dev, result: result}
	}
}

// onSyncBuilt handles syncBuildMsg: persist a newly-registered device ID,
// show the plan, and either report "nothing to sync", wait for the user to
// resolve conflicts, or — if there are none — go straight to execution.
func (m Model) onSyncBuilt(msg syncBuildMsg) (Model, tea.Cmd) {
	t := i18n.T()
	if m.sync == nil {
		return m, nil // defensive: no sync in flight to apply this to
	}
	if msg.err != nil {
		m.sync = nil
		m = m.appendOutput(fmt.Sprintf(t.MsgCommandErrorFmt, "sync", msg.err))
		return m.finishMultiUserStep()
	}

	if msg.device.ID != "" && msg.device.ID != m.sync.cfg.DeviceID {
		m.sync.cfg.DeviceID = msg.device.ID
		if err := rommclient.SaveConfig(m.sync.cfgPath, m.sync.cfg); err != nil {
			m = m.appendOutput(fmt.Sprintf(t.MsgWarningFmt, fmt.Sprintf(t.MsgWarnPersistDeviceIDFmt, err)))
		}
	}

	plan := msg.result.Plan
	switch {
	case m.sync.onlyGames:
		plan.Actions = nil
	case len(m.sync.savesPlatforms) > 0:
		plan.Actions = filterSaveActionsByPlatform(plan.Actions, m.sync.savesPlatforms)
	}
	m.sync.plan = plan
	m.sync.logPath = msg.result.LogPath
	for _, w := range msg.result.Warnings {
		m = m.appendOutput(fmt.Sprintf(t.MsgWarningFmt, w))
	}
	m = m.refreshPlanItems()

	if m.sync.dryRun {
		m = m.appendOutput(formatDryRunPlan(plan))
		m.sync = nil
		return m.finishMultiUserStep()
	}

	if len(plan.Actions) == 0 {
		m = m.appendOutput(t.MsgNothingToSync)
		engine := m.sync.engine
		onlySaves := m.sync.onlySaves
		gamesPlatforms := m.sync.gamesPlatforms
		allDirection := m.sync.allDirection
		m.sync = nil
		if onlySaves {
			return m.finishMultiUserStep()
		}
		// Still run the games (ROM) phase (COR01.2): "nothing to sync" only
		// describes the save plan — a card can easily have zero pending save
		// changes while still having ROMs to upload/download.
		m = m.appendOutput(t.MsgSyncingGames)
		return m, startGamesSync(engine, gamesPlatforms, allDirection)
	}

	if conflicts := plan.Conflicts(); len(conflicts) > 0 {
		if policy := m.sync.policy; policy != "" && policy != conflict.PolicyAsk {
			return m.resolveAllConflicts(policy)
		}
		m = m.appendOutput(fmt.Sprintf(t.MsgConflictsPendingFmt, len(conflicts)))
		return m, nil
	}

	return m.startExecute()
}

// formatDryRunPlan renders --dry-run's whole report: every planned action,
// one per line, in the same "[decision] game (platform)" shape
// onSyncProgress uses for live progress — just without a status, since
// nothing has actually run.
func formatDryRunPlan(plan *model.SyncPlan) string {
	t := i18n.T()
	if len(plan.Actions) == 0 {
		return t.MsgDryRunNothingToSync
	}
	var b strings.Builder
	b.WriteString(t.MsgDryRunPlanHeader)
	for _, a := range plan.Actions {
		fmt.Fprintf(&b, "\n  [%s] %s (%s)", a.Decision, a.Game, a.Platform)
	}
	return b.String()
}

// inConflictReview reports whether Up/Down/Enter should drive the side
// panel's conflict-resolution navigation instead of history/submit.
func (m Model) inConflictReview() bool {
	return m.sync != nil && m.sync.plan != nil && len(m.sync.plan.Conflicts()) > 0
}

// sidePanelVisible reports whether an action belongs in the "Changes" side
// panel: a sync that actually succeeded, a conflict still waiting on a
// decision, or a RomM-only save this device has no local file for
// (model.SyncAction.NoLocalFile — COR01.1 follow-up, 2026-10-31). Everything
// else — the generic "no matching RomM game found" skip, an unresolved
// delete, etc. — is left out: on a real card, the vast majority of actions
// are exactly that kind of skip, and burying the handful of conflicts/
// successes/RomM-only discoveries under hundreds of those defeats the
// panel's purpose. The transcript still logs every action unfiltered.
//
// NoLocalFile is deliberately shown even when Status is Skipped or Failed
// (not just Succeeded, unlike every other skip/failure reason): before this
// fix, a user with real RomM-only saves had no way to see they existed at
// all from the TUI — the "Changes" panel said "No items" even though the
// transcript (easy to miss, dozens of lines long on a real card) mentioned
// them. This is exactly the "RomM -> Ark" direction the panel exists to
// surface, so it must never disappear into transcript-only noise the way an
// ordinary "no match" skip is allowed to.
func sidePanelVisible(a model.SyncAction) bool {
	if a.Status == model.ActionSucceeded {
		return true
	}
	if a.Decision == model.DecisionConflict && a.Conflict != nil && a.Conflict.Resolution == model.ResolutionPending {
		return true
	}
	return a.NoLocalFile && (a.Status == model.ActionSkipped || a.Status == model.ActionFailed)
}

// refreshPlanItems rebuilds the side panel's items from m.sync.plan.Actions,
// filtered through sidePanelVisible. Only safe to call before execution
// starts (or, for the conflict-resolution phase, synchronously on the UI
// goroutine in between — never concurrently with the background
// ExecuteWithProgress goroutine; see syncFlow.nextItem).
func (m Model) refreshPlanItems() Model {
	if m.sync == nil || m.sync.plan == nil {
		m.sidePanel.SetItems(nil)
		return m
	}
	var items []list.Item
	for i, a := range m.sync.plan.Actions {
		if sidePanelVisible(a) {
			items = append(items, planItem{index: i, action: a})
		}
	}
	m.sync.visibleItems = items
	m.sidePanel.SetItems(items)
	return m
}

// actionForPlanItem returns the live *model.SyncAction a planItem describes
// — a pointer aliasing m.sync.plan.Actions, so conflict.Apply mutates the
// real plan (needed for plan.Conflicts() and ExecuteWithProgress to see the
// resolution afterward).
func (m Model) actionForPlanItem(item planItem) *model.SyncAction {
	if m.sync == nil || m.sync.plan == nil || item.index < 0 || item.index >= len(m.sync.plan.Actions) {
		return nil
	}
	return &m.sync.plan.Actions[item.index]
}

// tryResolveSelectedConflict opens a per-conflict Prompt for whatever's
// currently highlighted in the side panel, if it's an unresolved conflict.
// ok is false (nothing done) when there's no sync in progress, nothing
// selected, or the selected item isn't a pending conflict — callers fall
// back to normal Enter handling (submit) in that case.
func (m Model) tryResolveSelectedConflict() (Model, tea.Cmd, bool) {
	if m.sync == nil {
		return m, nil, false
	}
	item, ok := m.sidePanel.SelectedItem().(planItem)
	if !ok {
		return m, nil, false
	}
	action := m.actionForPlanItem(item)
	if action == nil || action.Conflict == nil || action.Conflict.Resolution != model.ResolutionPending {
		return m, nil, false
	}

	t := i18n.T()
	question := conflict.DescribeConflict(conflict.NewConflictInfo(action)) + t.ConflictWhatToDo
	options := []PromptOption{
		{Label: "keep-local", Description: t.DescKeepLocal},
		{Label: "keep-remote", Description: t.DescKeepRemote},
		{Label: "skip", Description: t.DescSkipConflict},
	}
	m = m.startPrompt(NewPrompt(question, options, false), func(m Model, answer string) (Model, tea.Cmd) {
		return m.applyConflictResolution(action, answer)
	})
	return m, nil, true
}

// resolutionLabels maps a Prompt's chosen option label back onto a
// model.ConflictResolution value — the labels are the user-facing spelling
// (hyphenated, matching keep-local-all/keep-remote-all/skip-all), distinct
// from model.ConflictResolution's own wire spelling (keep_local, ...).
var resolutionLabels = map[string]model.ConflictResolution{
	"keep-local":  model.ResolutionKeepLocal,
	"keep-remote": model.ResolutionKeepRemote,
	"skip":        model.ResolutionSkip,
}

// applyConflictResolution is tryResolveSelectedConflict's Prompt
// continuation: apply the user's choice to action, report it, and move on
// to execution once no conflicts remain.
func (m Model) applyConflictResolution(action *model.SyncAction, answer string) (Model, tea.Cmd) {
	t := i18n.T()
	resolution, ok := resolutionLabels[answer]
	if !ok {
		return m.appendOutput(fmt.Sprintf(t.MsgUnexpectedAnswerFmt, answer)), nil
	}
	if err := conflict.Apply(action, resolution); err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgCommandErrorFmt, "sync", err)), nil
	}
	m = m.appendOutput(fmt.Sprintf("[%s] %s (%s) -> %s", action.Decision, action.Game, action.Platform, resolution))
	m = m.refreshPlanItems()
	return m.maybeStartExecute()
}

// resolveAllConflicts is the "keep-local-all"/"keep-remote-all"/"skip-all"
// mass commands: the same non-interactive policies --on-conflict already
// offers the CLI, applied to every pending conflict in the current plan at
// once.
func (m Model) resolveAllConflicts(policy conflict.ResolutionPolicy) (Model, tea.Cmd) {
	t := i18n.T()
	if m.sync == nil || m.sync.plan == nil {
		return m.appendOutput(t.MsgNoSyncInProgress), nil
	}
	conflicts := m.sync.plan.Conflicts()
	if len(conflicts) == 0 {
		return m.appendOutput(t.MsgNoConflictsPending), nil
	}
	if err := conflict.Resolve(conflicts, policy, nil); err != nil {
		return m.appendOutput(fmt.Sprintf(t.MsgCommandErrorFmt, "sync", err)), nil
	}
	m = m.appendOutput(fmt.Sprintf(t.MsgConflictsResolvedAsFmt, len(conflicts), string(policy)))
	m = m.refreshPlanItems()
	return m.maybeStartExecute()
}

// maybeStartExecute starts execution once every conflict in the current plan
// has a resolution; otherwise it's a no-op (more remain to be resolved).
func (m Model) maybeStartExecute() (Model, tea.Cmd) {
	if m.sync == nil || m.sync.plan == nil || len(m.sync.plan.Conflicts()) > 0 {
		return m, nil
	}
	return m.startExecute()
}

// syncProgressMsg carries either an action announceSyncStart says is about
// to start (Status still its initial model.ActionPending) or one that just
// finished, as a value copy — see syncFlow.nextItem's doc comment for why a
// copy, not the *model.SyncAction ExecuteWithProgress's callback is handed.
type syncProgressMsg struct {
	action model.SyncAction
}

// syncDoneMsg carries ExecuteWithProgress's final result.
type syncDoneMsg struct {
	result *syncengine.ExecuteResult
	err    error
}

// startExecute runs the (now conflict-free) plan via ExecuteWithProgress in
// a background goroutine, streaming each action's result back through
// events as it finishes (syncProgressMsg), finishing with syncDoneMsg.
func (m Model) startExecute() (Model, tea.Cmd) {
	m.sync.nextItem = 0
	// Every conflict is resolved by the time execution starts (maybeStartExecute
	// guarantees it), so refreshPlanItems's filtered list going into execution
	// holds no items yet — the panel fills in as successes stream back.
	m = m.refreshPlanItems()
	events := make(chan tea.Msg)
	m.sync.events = events

	engine, plan := m.sync.engine, m.sync.plan
	go func() {
		// idx tracks which plan.Actions entry is about to run next, purely to
		// announce it (announceSyncStart) before Execute actually starts on
		// it — a long upload/download otherwise gives no feedback at all
		// until it finishes, which from the transcript looks like the TUI
		// has frozen. Safe to read plan.Actions[idx] from this same
		// goroutine, before ExecuteWithProgress's callback for it fires:
		// nothing else touches plan.Actions concurrently with this
		// goroutine (see this method's own doc comment and syncFlow.nextItem's).
		idx := 0
		announceSyncStart(events, plan.Actions, idx)
		result, err := engine.ExecuteWithProgress(context.Background(), plan, func(a *model.SyncAction) {
			// Copied synchronously, inside this same goroutine, right after
			// Execute finished mutating a and before it moves on to the
			// next action — see ProgressFunc's own doc comment. The copy
			// then crosses goroutines safely via the channel send.
			events <- syncProgressMsg{action: *a}
			idx++
			announceSyncStart(events, plan.Actions, idx)
		})
		events <- syncDoneMsg{result: result, err: err}
	}()

	m = m.appendOutput(i18n.T().MsgSyncing)
	return m, waitForSyncEvent(events)
}

// announceSyncStart sends a syncProgressMsg for actions[idx] — if it exists
// and is an upload/download still at its initial ActionPending status (not
// pre-decided as skipped/conflict/delete) — before Execute actually starts
// on it. onSyncProgress recognizes the still-pending status as "about to
// start" rather than "just finished" and reports it accordingly. A no-op for
// anything else (NoOp/conflict/delete/skip all finish instantly, so
// announcing them first would only double the noise with no benefit).
func announceSyncStart(events chan tea.Msg, actions []model.SyncAction, idx int) {
	if idx >= len(actions) {
		return
	}
	a := actions[idx]
	if a.Status != model.ActionPending {
		return
	}
	if a.Decision != model.DecisionUpload && a.Decision != model.DecisionDownload {
		return
	}
	events <- syncProgressMsg{action: a}
}

// waitForSyncEvent is the classic Bubble Tea "listen on a channel" command:
// it blocks for exactly one message from events and returns it, re-armed by
// onSyncProgress after every syncProgressMsg so the stream keeps flowing
// until syncDoneMsg ends it.
func waitForSyncEvent(events chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		return <-events
	}
}

func (m Model) onSyncProgress(msg syncProgressMsg) (Model, tea.Cmd) {
	a := msg.action
	if a.Status == model.ActionPending {
		// Sent by announceSyncStart right before Execute actually starts on
		// this action — not a finished result, so it must not touch
		// nextItem/the side panel the way a real finish does below.
		m = m.appendOutput(fmt.Sprintf(i18n.T().MsgSyncingActionFmt, a.Decision, a.Game, a.Platform))
		if m.sync == nil {
			return m, nil
		}
		return m, waitForSyncEvent(m.sync.events)
	}

	line := fmt.Sprintf("[%s] %s (%s) -> %s", a.Decision, a.Game, a.Platform, a.Status)
	if a.Err != "" {
		line += ": " + a.Err
	}
	m = m.appendOutput(line)

	if m.sync != nil {
		if sidePanelVisible(a) {
			m.sync.visibleItems = append(m.sync.visibleItems, planItem{index: m.sync.nextItem, action: a})
			m.sidePanel.SetItems(m.sync.visibleItems)
		}
		m.sync.nextItem++
	}

	if m.sync == nil {
		return m, nil
	}
	return m, waitForSyncEvent(m.sync.events)
}

// onSyncDone handles the save sync's completion. It also kicks off the games
// (ROM) sync phase right after (COR01.2) — m.sync is already cleared by the
// time that happens (games sync needs none of syncFlow's save-specific
// state: no conflicts, no per-action side panel), so the returned tea.Cmd
// runs independently of it.
func (m Model) onSyncDone(msg syncDoneMsg) (Model, tea.Cmd) {
	if m.sync == nil {
		return m, nil
	}
	logPath := m.sync.logPath
	if msg.result != nil && msg.result.LogPath != "" {
		logPath = msg.result.LogPath
	}
	engine := m.sync.engine
	onlySaves := m.sync.onlySaves
	gamesPlatforms := m.sync.gamesPlatforms
	allDirection := m.sync.allDirection

	t := i18n.T()
	if msg.err != nil {
		m = m.appendOutput(fmt.Sprintf(t.MsgCommandErrorFmt, "sync", msg.err))
	} else if msg.result != nil {
		m = m.appendOutput(fmt.Sprintf(t.MsgSyncSummaryFmt, msg.result.Succeeded, msg.result.Failed, msg.result.Skipped))
	}
	if logPath != "" {
		m = m.appendOutput(fmt.Sprintf(t.LabelSessionLogFmt, logPath))
	}

	m.sync = nil
	if onlySaves {
		return m.finishMultiUserStep()
	}
	m = m.appendOutput(t.MsgSyncingGames)
	return m, startGamesSync(engine, gamesPlatforms, allDirection)
}

// syncGamesProgressMsg carries either a game action announceGamesStart says
// is about to start (Status still its initial model.ActionPending — see
// announceSyncStart's doc comment for why) or one that just finished, as a
// value copy (see syncFlow.nextItem's doc comment for why a copy, not the
// *model.GameAction ExecuteGamesWithProgress's callback is handed) — the
// games phase's counterpart to syncProgressMsg, so a `sync -g`/`sync`
// invocation shows which game is actually being uploaded/downloaded as it
// happens (including the one currently in flight, which can otherwise take
// a while with no feedback at all), not just the final counts. events is
// carried on the message itself, rather than kept on Model the way
// syncFlow.events is for the save phase, since the games phase runs with
// m.sync already nil by the time it starts (see onSyncDone/onSyncBuilt's
// "nothing to sync" branch).
type syncGamesProgressMsg struct {
	action model.GameAction
	events chan tea.Msg
}

// syncGamesDoneMsg carries the games (ROM) sync phase's final outcome back to
// Update — the games counterpart to syncDoneMsg. BuildGamePlan needs no
// user-facing conflict-resolution step in between the way the save plan does
// (see model.GameAction's doc comment: BuildGamePlan never produces a
// DecisionConflict), so there is no games counterpart to syncBuildMsg.
type syncGamesDoneMsg struct {
	result *syncengine.GameExecuteResult
	err    error
}

// startGamesSync runs BuildGamePlan -> ExecuteGamesWithProgress in the
// background, streaming each finished game's result back through a channel
// (syncGamesProgressMsg) exactly the way startExecute does for the save
// phase, finishing with syncGamesDoneMsg.
func startGamesSync(engine syncEngine, platforms []string, direction string) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		gbr, err := engine.BuildGamePlan(ctx)
		if err != nil {
			return syncGamesDoneMsg{err: fmt.Errorf("building game plan: %w", err)}
		}
		if len(platforms) > 0 {
			gbr.Plan.Actions = filterGameActionsByPlatform(gbr.Plan.Actions, platforms)
		}
		if direction != "" {
			gbr.Plan.Actions = filterGameActionsByDirection(gbr.Plan.Actions, direction)
		}

		events := make(chan tea.Msg)
		go func() {
			// idx mirrors startExecute's own idx — see announceSyncStart's
			// doc comment for the full reasoning (games/ROMs are usually the
			// larger, slower transfers, so the "looks frozen" problem is
			// most visible here).
			idx := 0
			announceGamesStart(events, gbr.Plan.Actions, idx)
			result, err := engine.ExecuteGamesWithProgress(ctx, gbr.Plan, func(a *model.GameAction) {
				events <- syncGamesProgressMsg{action: *a, events: events}
				idx++
				announceGamesStart(events, gbr.Plan.Actions, idx)
			})
			if err != nil {
				events <- syncGamesDoneMsg{err: fmt.Errorf("executing game plan: %w", err)}
				return
			}
			events <- syncGamesDoneMsg{result: result}
		}()
		return <-events
	}
}

// announceGamesStart is announceSyncStart's games counterpart.
func announceGamesStart(events chan tea.Msg, actions []model.GameAction, idx int) {
	if idx >= len(actions) {
		return
	}
	a := actions[idx]
	if a.Status != model.ActionPending {
		return
	}
	if a.Decision != model.DecisionUpload && a.Decision != model.DecisionDownload {
		return
	}
	events <- syncGamesProgressMsg{action: a, events: events}
}

// gameSidePanelVisible is sidePanelVisible's games counterpart: a finished
// game action belongs in the "Changes" panel once it was an actual transfer
// — an upload or download — that succeeded. Decision is checked alongside
// Status because, unlike a save's plan, BuildGamePlan emits one DecisionNoOp
// action per ROM already present on both sides (see model.GameAction's doc
// comment) and the executor marks every one of those ActionSucceeded too
// (nothing to do counts as trivially successful); on a real card those
// outnumber real transfers many times over (see the no_op-heavy transcript
// in the 2026-11-03 bug report), so showing them here would bury the actual
// uploads/downloads under noise — exactly what sidePanelVisible's filtering
// already avoids on the save side. A failed/skipped upload or download stays
// transcript-only, same as a save's generic "no match" skip.
func gameSidePanelVisible(a model.GameAction) bool {
	if a.Decision != model.DecisionUpload && a.Decision != model.DecisionDownload {
		return false
	}
	return a.Status == model.ActionSucceeded
}

// onSyncGamesProgress handles syncGamesProgressMsg: report the one game
// action that just finished (or, when it's still at its initial
// ActionPending status, the one announceGamesStart says is about to start —
// see announceSyncStart's doc comment), then keep listening for the next
// event (mirrors onSyncProgress's re-arming of waitForSyncEvent for the save
// phase). A succeeded action is also appended to the "Changes" side panel
// (gameSidePanelVisible) — before this, the games phase never touched the
// side panel at all, so the panel still said "No items" through an entire
// ROM sync even as the transcript streamed successes (user report,
// 2026-11-03: "sucessos deviam aparecer ali em changes").
func (m Model) onSyncGamesProgress(msg syncGamesProgressMsg) (Model, tea.Cmd) {
	a := msg.action
	if a.Status == model.ActionPending {
		m = m.appendOutput(fmt.Sprintf(i18n.T().MsgSyncingActionFmt, a.Decision, a.Game, a.Platform))
		return m, waitForSyncEvent(msg.events)
	}

	line := fmt.Sprintf("[%s] %s (%s) -> %s", a.Decision, a.Game, a.Platform, a.Status)
	if a.Err != "" {
		line += ": " + a.Err
	}
	m = m.appendOutput(line)

	if gameSidePanelVisible(a) {
		m.sidePanel.SetItems(append(m.sidePanel.Items(), gamePlanItem{action: a}))
	}

	return m, waitForSyncEvent(msg.events)
}

// onSyncGamesDone handles syncGamesDoneMsg: report the final games-sync
// counts (or the error that stopped it) to the transcript, then — this is
// the true end of one user's run, save and games sync both done —
// MAR01.4's finishMultiUserStep advances to the next marked user, if any.
func (m Model) onSyncGamesDone(msg syncGamesDoneMsg) (Model, tea.Cmd) {
	t := i18n.T()
	if msg.err != nil {
		m = m.appendOutput(fmt.Sprintf(t.MsgGamesSyncErrorFmt, msg.err))
	} else if msg.result != nil {
		m = m.appendOutput(fmt.Sprintf(t.MsgGamesSyncSummaryFmt, msg.result.Succeeded, msg.result.Failed, msg.result.Skipped))
	}
	return m.finishMultiUserStep()
}

// planItem is one sync plan action rendered in the side panel's list.
type planItem struct {
	index  int
	action model.SyncAction
}

func (i planItem) marker() string {
	if i.action.Decision == model.DecisionConflict && i.action.Conflict != nil && i.action.Conflict.Resolution == model.ResolutionPending {
		return "conflict"
	}
	return string(i.action.Decision)
}

func (i planItem) Title() string {
	return fmt.Sprintf("[%s] %s", i.marker(), i.action.Game)
}

// directionPhrase names where this action's data is actually going, in the
// same "RomM"/"Ark" terms the rest of the app uses — spelled out explicitly
// rather than left implicit in "upload"/"download" jargon, so a user
// checking COR01's bidirectional-sync fix can see at a glance which
// direction each action really went. Empty for decisions with no single
// direction: a no_op moves nothing, and a still-pending conflict hasn't
// been resolved into a direction yet.
func (i planItem) directionPhrase() string {
	switch i.action.Decision {
	case model.DecisionUpload:
		return "into RomM"
	case model.DecisionDownload:
		return "into Ark"
	case model.DecisionDelete:
		return "removed from Ark"
	case model.DecisionConflict:
		// A resolved conflict still carries Decision == DecisionConflict
		// (only Conflict.Resolution records the user's choice — see
		// marker()), but it does end up moving data in a real direction
		// once ExecuteWithProgress applies it, same as a plain
		// upload/download.
		if i.action.Conflict == nil {
			return ""
		}
		switch i.action.Conflict.Resolution {
		case model.ResolutionKeepLocal:
			return "into RomM"
		case model.ResolutionKeepRemote:
			return "into Ark"
		default:
			return ""
		}
	default:
		return ""
	}
}

func (i planItem) Description() string {
	base := i.action.Platform
	if phrase := i.directionPhrase(); phrase != "" {
		base += " (" + phrase + ")"
	}
	if i.action.Status != "" && i.action.Status != model.ActionPending {
		line := fmt.Sprintf("%s -> %s", base, i.action.Status)
		if i.action.Err != "" {
			line += ": " + i.action.Err
		}
		return line
	}
	return base
}

func (i planItem) FilterValue() string { return i.action.Game }

// gamePlanItem is one games (ROM) phase action rendered in the "Changes"
// side panel — the games counterpart to planItem. It carries the
// model.GameAction by value rather than an index back into a plan: unlike a
// save's planItem, nothing ever needs to look it back up (no conflict
// resolution, no re-render off a live *model.GameAction — see
// onSyncGamesProgress, which only ever appends finished, immutable copies).
type gamePlanItem struct {
	action model.GameAction
}

func (i gamePlanItem) Title() string {
	return fmt.Sprintf("[%s] %s", i.action.Decision, i.action.Game)
}

// directionPhrase mirrors planItem.directionPhrase in the same "RomM"/"Ark"
// terms, for the same reason: GameAction only ever carries DecisionUpload or
// DecisionDownload by the time it reaches here (gameSidePanelVisible only
// lets a succeeded action through, and DecisionNoOp never succeeds against
// anything — see BuildGamePlan), so every visible item has a direction.
func (i gamePlanItem) directionPhrase() string {
	switch i.action.Decision {
	case model.DecisionUpload:
		return "into RomM"
	case model.DecisionDownload:
		return "into Ark"
	default:
		return ""
	}
}

func (i gamePlanItem) Description() string {
	base := i.action.Platform
	if phrase := i.directionPhrase(); phrase != "" {
		base += " (" + phrase + ")"
	}
	if i.action.Status != "" && i.action.Status != model.ActionPending {
		line := fmt.Sprintf("%s -> %s", base, i.action.Status)
		if i.action.Err != "" {
			line += ": " + i.action.Err
		}
		return line
	}
	return base
}

func (i gamePlanItem) FilterValue() string { return i.action.Game }
