package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"arksync/internal/cardmarker"
	"arksync/internal/conflict"
	"arksync/internal/i18n"
	"arksync/internal/mapping"
	"arksync/internal/model"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"
)

// syncOptions is `sync`'s parsed flag set (LIN01.1/.2/.3).
type syncOptions struct {
	cardPath   string
	dryRun     bool
	onConflict string
	jsonOutput bool
	configPath string
	deviceName string
	account    string

	// onlyGames/onlySaves restrict a sync run to one category (-g/-s): the
	// games phase or the saves phase is skipped entirely. gamesPlatforms/
	// savesPlatforms further restrict that category to one or more RomM
	// platform slugs (e.g. -g gba, or -g gba gbc / -g gba,gbc for several at
	// once), and are only ever set alongside their matching onlyX flag.
	// Passing both -g and -s at once has no sensible "only" meaning, so
	// parseSyncFlags cancels that combination back out to an ordinary full
	// sync instead of treating it as an error.
	onlyGames      bool
	onlySaves      bool
	gamesPlatforms []string
	savesPlatforms []string

	// allDirection is --all's optional origin (SIN01.7): "" syncs games in
	// both directions (today's default, unchanged), "romm" restricts a games
	// sync to downloads only (never uploads anything from the card), "ark"
	// restricts it to uploads only (never downloads anything from RomM). Has
	// no effect on saves, which have no equivalent one-way mode.
	allDirection string
}

// extractOptionalMultiValueFlag scans args for -<name>/--<name>, optionally
// followed by one or more values and returns whether the flag was present,
// its values (none if bare), and args with every matched token removed. The
// standard flag package has no notion of a flag that is boolean when bare
// but can optionally take one or more values, so -g/-s (bare means "all of
// this category"; with values means "only those platforms") are hand-rolled
// here before the rest of args reaches flag.FlagSet.
//
// Values can be given space-separated across several following tokens
// ("-g gba gbc gb"), comma-separated within one token ("-g gba,gbc,gb"), or
// both at once ("-g gba,gbc gb") — every token is split on commas. Value
// collection stops as soon as a "-"-prefixed token is reached, so "-g -s"
// and "-g --dry-run" still leave -s/--dry-run for their own handling instead
// of being swallowed as platform values.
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

// normalizeSyncPlatformType validates a -g/-s platform argument against
// mapping.PlatformTable (the one canonical list of RomM platform slugs this
// codebase knows about) and returns it lowercased, since every Platform
// field elsewhere (model.Save, model.Game, model.SyncAction/GameAction)
// stores the slug lowercase.
func normalizeSyncPlatformType(raw string) (string, error) {
	slug := strings.ToLower(strings.TrimSpace(raw))
	if len(mapping.FoldersForRomMSlug(slug)) == 0 {
		return "", fmt.Errorf(i18n.T().MsgUnknownPlatformTypeFmt, raw)
	}
	return slug, nil
}

// normalizeSyncPlatformTypes applies normalizeSyncPlatformType to every
// value in raw, stopping at the first invalid one.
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

// normalizeSyncDirection validates a --all origin argument: the only two
// accepted values are "romm" and "ark" (see syncOptions.allDirection's doc
// comment), matched case-insensitively.
func normalizeSyncDirection(raw string) (string, error) {
	dir := strings.ToLower(strings.TrimSpace(raw))
	if dir != "romm" && dir != "ark" {
		return "", fmt.Errorf("sync: unknown --all origin %q (expected romm or ark)", raw)
	}
	return dir, nil
}

func parseSyncFlags(args []string, stderr io.Writer) (*syncOptions, error) {
	gamesTypes, gamesPresent, args := extractOptionalMultiValueFlag(args, "g")
	savesTypes, savesPresent, args := extractOptionalMultiValueFlag(args, "s")
	allTypes, allPresent, args := extractOptionalMultiValueFlag(args, "all")

	t := i18n.T()
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	opts := &syncOptions{}
	fs.StringVar(&opts.cardPath, "card", "", t.FlagCardUsage)
	fs.BoolVar(&opts.dryRun, "dry-run", false, t.FlagDryRunUsage)
	fs.StringVar(&opts.onConflict, "on-conflict", "", t.FlagOnConflictUsage)
	fs.BoolVar(&opts.jsonOutput, "json", false, t.FlagJSONUsage)
	fs.StringVar(&opts.configPath, "config", "", t.FlagConfigPathUsage)
	fs.StringVar(&opts.deviceName, "device-name", "", t.FlagDeviceNameUsage)
	fs.StringVar(&opts.account, "account", "", t.FlagAccountUsage)
	fs.Usage = func() {
		fmt.Fprintln(stderr, t.UsageSyncHeader)
		fmt.Fprintln(stderr, "  -g [type...]")
		fmt.Fprintln(stderr, "    \t"+t.UsageSyncGDesc)
		fmt.Fprintln(stderr, "  -s [type...]")
		fmt.Fprintln(stderr, "    \t"+t.UsageSyncSDesc)
		fmt.Fprintln(stderr, "  --all [romm|ark]")
		fmt.Fprintln(stderr, "    \trestrict games sync to one direction: --all romm only downloads from RomM (never uploads from the card), --all ark only uploads to RomM (never downloads); bare --all syncs both directions (the default)")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		err := fmt.Errorf(t.MsgUnexpectedArgsFmt, fs.Args())
		fmt.Fprintln(stderr, err)
		return nil, err
	}

	if allPresent {
		switch len(allTypes) {
		case 0:
			// Bare --all: both directions, already the default (SIN01.6).
		case 1:
			dir, err := normalizeSyncDirection(allTypes[0])
			if err != nil {
				fmt.Fprintln(stderr, err)
				return nil, err
			}
			opts.allDirection = dir
		default:
			err := fmt.Errorf("sync: --all takes at most one origin, got %v", allTypes)
			fmt.Fprintln(stderr, err)
			return nil, err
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
				fmt.Fprintln(stderr, err)
				return nil, err
			}
			opts.gamesPlatforms = norm
		}
	case savesPresent:
		opts.onlySaves = true
		if len(savesTypes) > 0 {
			norm, err := normalizeSyncPlatformTypes(savesTypes)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return nil, err
			}
			opts.savesPlatforms = norm
		}
	}

	return opts, nil
}

// resolveSyncAccountConfig is sync's only account-aware touch point. A
// config that hasn't opted into multi-account support (len(cfg.Accounts)
// == 0) comes back completely unchanged — today's exact single-account
// behavior, unconditionally. Otherwise it resolves which account to use via
// cfg.ResolveSyncAccount and returns a copy of cfg with Token set to that
// account's (never mutating the caller's own cfg) — or an actionable error
// if that's ambiguous (see ResolveSyncAccount's doc comment for exactly
// when that happens).
//
// Deliberately NOT localized, unlike most of this file's other direct CLI
// prose (INT02): this error's own .Error() text can flow all the way into
// `sync --json`'s "error" field (via reportSyncFailure, reached both from
// cmdSync's single-account path and cmdSyncMultiUser's per-user loop) as
// well as stderr text. --json's output is machine interface and must stay
// English and stable regardless of the active UI language (see
// internal/i18n's package doc) — so this specific error's message is kept
// as a plain English literal rather than drawn from the catalog, the same
// way an underlying rommclient/syncengine error's own text is never
// localized. It still reaches a human via a localized "config error: %v" /
// "erro de configuração: %v" wrapper in text mode (see cmdSync).
func resolveSyncAccountConfig(cfg *rommclient.Config, requestedUsername string) (*rommclient.Config, error) {
	if len(cfg.Accounts) == 0 {
		return cfg, nil
	}
	if acct, ok := cfg.ResolveSyncAccount(requestedUsername); ok {
		return cfg.WithToken(acct.Token), nil
	}
	if requestedUsername != "" {
		return nil, fmt.Errorf("unknown or tokenless account %q (see `arksync config users`)", requestedUsername)
	}
	usable := cfg.UsableAccounts()
	if len(usable) == 0 {
		return nil, errors.New("no RomM account has a token yet; run `arksync config users set-token <username>`")
	}
	names := make([]string, len(usable))
	for i, a := range usable {
		names[i] = a.Username
	}
	return nil, fmt.Errorf(
		"multiple RomM accounts are configured (%s) and no default is set; pass -account <username> or run `arksync config users default <username>`",
		strings.Join(names, ", "),
	)
}

// syncRunDeps are cmdSync's dependencies, factored out so runSync (the
// BuildPlan -> Resolve -> Execute orchestration, LIN01.1's main event) is
// unit-testable against a fake SyncEngine and in-memory I/O, without a real
// RomM server, a real EASYROMS card, or a real terminal. See
// docs-work/DOC-LIN01.md for why engine isn't *syncengine.Engine directly.
type syncRunDeps struct {
	engine     SyncEngine
	stdout     io.Writer
	stderr     io.Writer
	promptIn   io.Reader
	isTerminal func() bool

	// saveDeviceID persists a newly-registered device ID back into config.
	// May be nil (e.g. in tests that don't care about persistence).
	saveDeviceID func(id string) error

	// username is set only by MAR01.4's per-user loop (cmdSyncMultiUser), to
	// tag this run's output: a "== username ==" header line in text mode,
	// and syncJSONResult.Username in JSON mode. Empty for every pre-MAR01
	// call site (the zero value), which is exactly what keeps their output
	// byte-identical to before this field existed.
	username string
}

// cmdSync is the `sync` command's real entry point: it resolves config, the
// card path, and (MAR01.2) this card's own marked owner(s), then either
// builds a single real *syncengine.Engine and hands off to runSync (today's
// behavior, unchanged, for a legacy config or a config with exactly one
// resolvable account) or — MAR01.4, for a card marked with 2+ users — hands
// off to cmdSyncMultiUser to run that same machinery once per marked user.
//
// isTerminal mirrors syncRunDeps.isTerminal's own reasoning: whether a
// multi-select/duplicate-ROM prompt can ask a real human is independent of
// whatever io.Reader stdin happens to be (a test, or a script feeding fixed
// answers, is never "interactive" even with a non-empty stdin) — callers
// pass stdinIsTerminal in production; tests inject a fake so this decision
// is exercisable without a real terminal attached to the test binary.
func cmdSync(args []string, stdout, stderr io.Writer, stdin io.Reader, isTerminal func() bool) int {
	t := i18n.T()
	opts, err := parseSyncFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitSuccess
		}
		return ExitGeneralError
	}

	cfgPath := opts.configPath
	if cfgPath == "" {
		cfgPath, err = rommclient.DefaultConfigPath()
		if err != nil {
			fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
			return ExitConfigError
		}
	}
	cfg, err := rommclient.LoadConfigWithEnvOverrides(cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		fmt.Fprintf(stderr, t.HintConfigInitAtFmt+"\n", cfgPath)
		return ExitConfigError
	}

	// Card path must be known before MAR01.2's marker resolution (the marker
	// lives on the card itself) — resolved here, earlier than it used to be,
	// rather than after account resolution as before MAR01.
	cardPath := opts.cardPath
	if cardPath == "" {
		cardPath, err = DetectCard()
		if err != nil {
			fmt.Fprintf(stderr, t.MsgConfigErrorCardDetectFmt+"\n", err)
			return ExitConfigError
		}
	} else if err := osStatDir(cardPath); err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorCardUnusableFmt+"\n", cardPath, err)
		return ExitConfigError
	}

	resolution, err := cardmarker.ResolveCardOwners(cardPath, cfg, opts.account)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		return ExitConfigError
	}
	for _, w := range resolution.Warnings {
		fmt.Fprintf(stderr, t.MsgWarningFmt+"\n", w)
	}
	if resolution.NeedsPrompt {
		if opts.jsonOutput || !isTerminal() {
			names := make([]string, len(resolution.PromptCandidates))
			for i, a := range resolution.PromptCandidates {
				names[i] = a.Username
			}
			fmt.Fprintf(stderr, t.MsgCardNoMarkerNonInteractiveFmt+"\n", strings.Join(names, ", "))
			return ExitConfigError
		}
		usernames, perr := promptCardOwners(stdin, stdout, resolution.PromptCandidates)
		if perr != nil {
			fmt.Fprintf(stderr, t.MsgCommandErrorFmt+"\n", "sync", perr)
			return ExitGeneralError
		}
		if err := cardmarker.Save(cardPath, usernames); err != nil {
			fmt.Fprintf(stderr, t.MsgWarningFmt+"\n", fmt.Sprintf(t.MsgWarnCouldNotSaveMarkerFmt, err))
		}
		resolution.Usernames = usernames
	}

	if resolution.Multi() {
		return cmdSyncMultiUser(context.Background(), opts, cfg, cardPath, cfgPath, resolution.Usernames, stdout, stderr, stdin, isTerminal)
	}

	// Legacy single-run path: resolution.Usernames is either empty (a config
	// with no Accounts at all — resolveSyncAccountConfig's own
	// len(cfg.Accounts)==0 passthrough applies, cfg unchanged) or exactly one
	// resolved username (from the marker, an existing default, the lone
	// usable account, or an explicit -account) — resolveSyncAccountConfig's
	// "requestedUsername wins outright" branch resolves that into a
	// WithToken'd cfg exactly as -account always has, without any new
	// behavior added here.
	username := ""
	if len(resolution.Usernames) == 1 {
		username = resolution.Usernames[0]
	}
	cfg, err = resolveSyncAccountConfig(cfg, username)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		return ExitConfigError
	}

	_, deps, err := buildSyncRunDeps(cfg, cardPath, cfgPath, opts, stdout, stderr, stdin, "", isTerminal)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		return ExitConfigError
	}

	return runSync(context.Background(), opts, deps)
}

// buildSyncRunDeps builds the real *syncengine.Engine for cfg/cardPath and
// wraps it into a syncRunDeps — cmdSync's own engine-construction block
// (unchanged from before MAR01: NewClientFromConfig, then syncengine.New
// with the same options), factored out so it exists in exactly one place
// instead of being duplicated once per marked user by MAR01.4's loop
// (cmdSyncMultiUser). The concrete *syncengine.Engine is also returned
// directly (not just wrapped in the deps.engine SyncEngine interface, which
// only exposes the narrow seam runSync itself needs) because MAR01.5's
// ResolveOwnerCollisions/DuplicateROMForUser aren't part of that interface.
func buildSyncRunDeps(cfg *rommclient.Config, cardPath, cfgPath string, opts *syncOptions, stdout, stderr io.Writer, stdin io.Reader, username string, isTerminal func() bool) (*syncengine.Engine, syncRunDeps, error) {
	client, err := rommclient.NewClientFromConfig(cfg)
	if err != nil {
		// Deliberately not reclassified as a network error: an invalid URL
		// scheme (rommclient's own http:// rejection), a bad pinned-cert
		// path, or a malformed URL are all local configuration mistakes,
		// not something that happened on the wire. See SECURITY.md section
		// 2 and this task's brief: let rommclient's own scheme-rejection do
		// its job and surface it as the config error it is.
		return nil, syncRunDeps{}, err
	}

	var engOpts []syncengine.Option
	if cfg.DeviceID != "" {
		engOpts = append(engOpts, syncengine.WithDevice(model.Device{ID: cfg.DeviceID}))
	}
	if opts.deviceName != "" {
		engOpts = append(engOpts, syncengine.WithDeviceName(opts.deviceName))
	}
	eng, err := syncengine.New(client, syncengine.ScanOptions{EASYROMSRoot: cardPath}, engOpts...)
	if err != nil {
		return nil, syncRunDeps{}, err
	}

	deps := syncRunDeps{
		engine:     eng,
		stdout:     stdout,
		stderr:     stderr,
		promptIn:   stdin,
		isTerminal: isTerminal,
		username:   username,
		saveDeviceID: func(id string) error {
			if id == "" || id == cfg.DeviceID {
				return nil
			}
			cfg.DeviceID = id
			return rommclient.SaveConfig(cfgPath, cfg)
		},
	}
	return eng, deps, nil
}

// runSync is LIN01.1's main orchestration: EnsureDevice -> BuildPlan ->
// (unless --dry-run) resolve conflicts -> Execute -> report, then the same
// BuildGamePlan -> Execute shape for ROMs (COR01.2 — see SyncEngine's doc
// comment on why that second half was missing until this fix). It is the
// exact call order docs-work/DOC-MOT01.md and docs-work/DOC-RES01.md specify
// for wiring the sync engine and the conflict package together, with the
// games phase appended since ROMs have no conflict concept of their own
// (BuildGamePlan never produces a DecisionConflict — see model.GameAction's
// doc comment) and so never need the conflict-resolution step in between.
func runSync(ctx context.Context, opts *syncOptions, deps syncRunDeps) int {
	policy, err := conflict.ParsePolicy(opts.onConflict)
	if err != nil {
		return reportSyncFailure(deps, opts.jsonOutput, ExitGeneralError, err, nil, "")
	}

	built, err := buildUserSync(ctx, opts, deps)
	if err != nil {
		return reportSyncFailure(deps, opts.jsonOutput, classifyEngineError(err), err, nil, "")
	}

	return executeBuiltSync(ctx, opts, deps, policy, built)
}

// builtUserSync holds one EnsureDevice -> BuildPlan -> BuildGamePlan pass's
// result, before any conflict resolution or execution has happened —
// MAR01.4/MAR01.5's seam: the per-user loop needs every marked user's plan
// built (so MAR01.5's cross-user ROM-collision check has something to
// compare) before any single one of them is executed, which this split from
// runSync's previous single monolithic body makes possible without changing
// runSync's own externally-visible behavior at all.
type builtUserSync struct {
	device   model.Device
	plan     *model.SyncPlan
	gamePlan *model.GamePlan
	logPath  string
	warnings []error
}

// buildUserSync runs EnsureDevice -> BuildPlan -> BuildGamePlan against
// deps.engine and applies opts' -g/-s category filter — exactly the first
// half of what runSync used to do inline, extracted so MAR01.4's per-user
// loop can call it once per marked user before any of them reach
// executeBuiltSync.
func buildUserSync(ctx context.Context, opts *syncOptions, deps syncRunDeps) (*builtUserSync, error) {
	dev, err := deps.engine.EnsureDevice(ctx)
	if err != nil {
		return nil, err
	}
	if deps.saveDeviceID != nil {
		if err := deps.saveDeviceID(dev.ID); err != nil {
			t := i18n.T()
			fmt.Fprintf(deps.stderr, t.MsgWarningFmt+"\n", fmt.Sprintf(t.MsgWarnPersistDeviceIDFmt, err))
		}
	}

	br, err := deps.engine.BuildPlan(ctx)
	if err != nil {
		return nil, err
	}
	plan := br.Plan

	// Built alongside the save plan regardless of --dry-run, so a dry run
	// previews both halves of what `sync` would do. A failure here is
	// surfaced as a warning rather than aborting the whole command: the
	// save plan the user actually asked to see/run is still valid on its
	// own (see BuildGamePlan's own doc comment on why it needs no device
	// registration or session — it genuinely is an independent, optional
	// extra step).
	var gamePlan *model.GamePlan
	warnings := br.Warnings
	if gbr, gerr := deps.engine.BuildGamePlan(ctx); gerr != nil {
		warnings = append(warnings, fmt.Errorf("games: building game plan: %w", gerr))
	} else {
		gamePlan = gbr.Plan
		warnings = append(warnings, gbr.Warnings...)
	}

	filterSyncActionsByCategory(plan, gamePlan, opts)

	return &builtUserSync{device: dev, plan: plan, gamePlan: gamePlan, logPath: br.LogPath, warnings: warnings}, nil
}

// executeBuiltSync is runSync's previous second half, extracted so MAR01.4's
// per-user loop can run it once per marked user's already-built plan
// (possibly adjusted by MAR01.5's collision resolution in between) instead
// of only ever being reachable through one top-to-bottom runSync call.
func executeBuiltSync(ctx context.Context, opts *syncOptions, deps syncRunDeps, policy conflict.ResolutionPolicy, built *builtUserSync) int {
	plan, gamePlan := built.plan, built.gamePlan

	if opts.dryRun {
		return renderSyncResult(deps, opts.jsonOutput, "dry_run", plan, gamePlan, built.logPath, nil, nil, built.warnings, ExitSuccess)
	}

	if conflicts := plan.Conflicts(); len(conflicts) > 0 {
		if policy == conflict.PolicyAsk && !deps.isTerminal() {
			// Not localized, same reasoning as resolveSyncAccountConfig's own
			// doc comment: this error's .Error() text can flow into
			// `sync --json`'s "error" field via reportSyncFailure, which must
			// stay English regardless of the active UI language.
			err := fmt.Errorf(
				"%d conflict(s) need a decision, but --on-conflict=ask (the default) was used with no interactive terminal attached to stdin; "+
					"pass --on-conflict=keep-local, --on-conflict=keep-remote, or --on-conflict=skip for unattended/scripted runs",
				len(conflicts),
			)
			return reportSyncFailure(deps, opts.jsonOutput, ExitConflictsUnresolved, err, plan, built.logPath)
		}
		var prompt conflict.PromptFunc
		if policy == conflict.PolicyAsk {
			prompt = conflict.TerminalPrompt(deps.promptIn, deps.stdout)
		}
		if err := conflict.Resolve(conflicts, policy, prompt); err != nil {
			return reportSyncFailure(deps, opts.jsonOutput, ExitGeneralError, err, plan, built.logPath)
		}
	}

	result, err := deps.engine.Execute(ctx, plan)
	if err != nil {
		return reportSyncFailure(deps, opts.jsonOutput, classifyEngineError(err), err, plan, "")
	}

	// Games phase: only attempted if BuildGamePlan above actually produced a
	// plan (gamePlan stays nil on a BuildGamePlan failure, already recorded
	// as a warning) — executing a nil plan would otherwise need its own
	// nil-plan error path for no benefit.
	var gameResult *syncengine.GameExecuteResult
	if gamePlan != nil {
		gameResult, err = deps.engine.ExecuteGames(ctx, gamePlan)
		if err != nil {
			built.warnings = append(built.warnings, fmt.Errorf("games: executing game plan: %w", err))
		}
	}

	if !opts.jsonOutput {
		for i := range plan.Actions {
			a := &plan.Actions[i]
			if a.BackupPath != "" {
				fmt.Fprintln(deps.stdout, conflict.DescribeBackup(a, a.BackupPath))
			}
		}
	}

	exitCode := ExitSuccess
	if result.Failed > 0 || (gameResult != nil && gameResult.Failed > 0) {
		exitCode = ExitGeneralError
	}
	return renderSyncResult(deps, opts.jsonOutput, "executed", plan, gamePlan, result.LogPath, result, gameResult, built.warnings, exitCode)
}

// filterSyncActionsByCategory applies -g/-s (opts.onlyGames/onlySaves,
// gamesPlatforms/savesPlatforms) to an already-built plan/gamePlan pair, in
// place, before conflict resolution and Execute/ExecuteGames ever see them.
// Both onlyGames and onlySaves being true at once never reaches here:
// parseSyncFlags cancels that combination back out to the empty/default
// case first.
func filterSyncActionsByCategory(plan *model.SyncPlan, gamePlan *model.GamePlan, opts *syncOptions) {
	switch {
	case opts.onlyGames:
		plan.Actions = nil
		if gamePlan != nil && len(opts.gamesPlatforms) > 0 {
			gamePlan.Actions = filterGameActionsByPlatform(gamePlan.Actions, opts.gamesPlatforms)
		}
	case opts.onlySaves:
		if gamePlan != nil {
			gamePlan.Actions = nil
		}
		if len(opts.savesPlatforms) > 0 {
			plan.Actions = filterSaveActionsByPlatform(plan.Actions, opts.savesPlatforms)
		}
	}
	if gamePlan != nil && opts.allDirection != "" {
		gamePlan.Actions = filterGameActionsByDirection(gamePlan.Actions, opts.allDirection)
	}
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

// filterGameActionsByDirection applies --all's optional origin (SIN01.7):
// "romm" keeps only downloads (RomM -> card), "ark" keeps only uploads (card
// -> RomM). DecisionNoOp actions always survive either way, since they have
// nothing to do in either direction.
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

func filterSaveActionsByPlatform(actions []model.SyncAction, platforms []string) []model.SyncAction {
	out := actions[:0:0]
	for _, a := range actions {
		if slices.Contains(platforms, a.Platform) {
			out = append(out, a)
		}
	}
	return out
}

// classifyEngineError maps an error from EnsureDevice/BuildPlan/Execute to
// an exit code: a *rommclient.APIError (any kind — auth, network, timeout,
// server, client, response-too-large, redirect-refused, TLS verification)
// is a network/API-layer problem; anything else (an internal invariant,
// e.g. "no device registered") is the general-error catch-all.
func classifyEngineError(err error) int {
	var apiErr *rommclient.APIError
	if errors.As(err, &apiErr) {
		return ExitNetworkError
	}
	return ExitGeneralError
}

// reportSyncFailure prints (as text or JSON, per jsonOutput) an error that
// stopped `sync`, optionally alongside whatever plan had already been built,
// and returns exitCode unchanged (so call sites can `return
// reportSyncFailure(...)` directly).
func reportSyncFailure(deps syncRunDeps, jsonOutput bool, exitCode int, err error, plan *model.SyncPlan, logPath string) int {
	if jsonOutput {
		res := syncJSONResult{OK: false, Error: err.Error(), ExitCode: exitCode, LogPath: logPath, Username: deps.username}
		if plan != nil {
			res.DeviceID = plan.Device.ID
			res.SessionID = plan.Device.SessionID
			res.Actions = buildSyncJSONActions(plan.Actions)
			res.UnresolvedConflicts = len(plan.Conflicts())
		}
		_ = writeJSON(deps.stdout, res)
		return exitCode
	}

	if plan != nil {
		renderPlanText(deps.stdout, plan, "")
	}
	fmt.Fprintf(deps.stderr, i18n.T().MsgErrorFmt+"\n", err)
	return exitCode
}

// renderSyncResult prints a successful (or partially-failed-but-completed)
// sync result and returns exitCode unchanged. gamePlan/gameResult are the
// ROM-sync counterpart to plan/result (COR01.2) — both nil when
// BuildGamePlan itself failed (already recorded in warnings by the caller).
func renderSyncResult(deps syncRunDeps, jsonOutput bool, mode string, plan *model.SyncPlan, gamePlan *model.GamePlan, logPath string, result *syncengine.ExecuteResult, gameResult *syncengine.GameExecuteResult, warnings []error, exitCode int) int {
	if jsonOutput {
		res := syncJSONResult{
			OK:                  exitCode == ExitSuccess,
			Mode:                mode,
			Username:            deps.username,
			DeviceID:            plan.Device.ID,
			SessionID:           plan.Device.SessionID,
			LogPath:             logPath,
			Actions:             buildSyncJSONActions(plan.Actions),
			UnresolvedConflicts: len(plan.Conflicts()),
			ExitCode:            exitCode,
		}
		for _, w := range warnings {
			res.Warnings = append(res.Warnings, w.Error())
		}
		if result != nil {
			res.Summary = &syncJSONSummary{Succeeded: result.Succeeded, Failed: result.Failed, Skipped: result.Skipped}
		}
		if gamePlan != nil {
			res.GameActions = buildSyncJSONGameActions(gamePlan.Actions)
		}
		if gameResult != nil {
			res.GameSummary = &syncJSONSummary{Succeeded: gameResult.Succeeded, Failed: gameResult.Failed, Skipped: gameResult.Skipped}
		}
		_ = writeJSON(deps.stdout, res)
		return exitCode
	}

	t := i18n.T()
	renderPlanText(deps.stdout, plan, mode)
	for _, w := range warnings {
		fmt.Fprintf(deps.stdout, t.MsgWarningFmt+"\n", w)
	}
	if result != nil {
		fmt.Fprintln(deps.stdout)
		fmt.Fprintf(deps.stdout, t.MsgSyncSummaryFmt+"\n", result.Succeeded, result.Failed, result.Skipped)
	}
	if logPath != "" {
		fmt.Fprintf(deps.stdout, t.LabelSessionLogFmt+"\n", logPath)
	}
	if gamePlan != nil {
		fmt.Fprintln(deps.stdout, t.LabelGamesHeader)
		renderGamePlanText(deps.stdout, gamePlan)
		if gameResult != nil {
			fmt.Fprintln(deps.stdout)
			fmt.Fprintf(deps.stdout, t.MsgCLIGamesSyncSummaryFmt+"\n", gameResult.Succeeded, gameResult.Failed, gameResult.Skipped)
		}
	}
	return exitCode
}

// renderPlanText prints one line per action in a plain, scriptable-by-eye
// format. mode == "dry_run" adds a one-line banner; mode == "" (used when
// reporting a mid-run failure) and mode == "executed" print no banner.
func renderPlanText(w io.Writer, plan *model.SyncPlan, mode string) {
	t := i18n.T()
	if mode == "dry_run" {
		fmt.Fprintln(w, t.MsgDryRunShowingPlan)
	}
	if len(plan.Actions) == 0 {
		fmt.Fprintln(w, t.MsgNothingToSync)
		return
	}
	for _, a := range plan.Actions {
		line := fmt.Sprintf("[%s] %s (%s)", a.Decision, a.Game, a.Platform)
		if a.Status != "" && a.Status != model.ActionPending {
			line += fmt.Sprintf(" -> %s", a.Status)
		}
		if a.Err != "" {
			line += fmt.Sprintf(": %s", a.Err)
		}
		fmt.Fprintln(w, line)
	}
}

// renderGamePlanText is renderPlanText's games counterpart (COR01.2): one
// line per model.GameAction, same shape minus the save-specific fields a
// GameAction doesn't have (no Slot, no Conflict).
func renderGamePlanText(w io.Writer, plan *model.GamePlan) {
	if len(plan.Actions) == 0 {
		fmt.Fprintln(w, i18n.T().MsgNothingToSync)
		return
	}
	for _, a := range plan.Actions {
		line := fmt.Sprintf("[%s] %s (%s)", a.Decision, a.Game, a.Platform)
		if a.Status != "" && a.Status != model.ActionPending {
			line += fmt.Sprintf(" -> %s", a.Status)
		}
		if a.Err != "" {
			line += fmt.Sprintf(": %s", a.Err)
		}
		fmt.Fprintln(w, line)
	}
}
