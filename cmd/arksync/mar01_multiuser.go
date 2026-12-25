// MAR01.3/.4/.5's CLI-side pieces: the interactive multi-select prompt that
// marks a card (MAR01.3's counterpart to cmd/arksync/tui's NewMultiPrompt),
// the per-user sync loop (MAR01.4), and the ROM-duplicate confirmation
// prompt (MAR01.5). Kept in its own file per this codebase's "one file per
// responsibility" convention (see INT01's notes in docs-work/TODO-CONTEXT.md)
// rather than growing sync_cmd.go further.
package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"arksync/internal/conflict"
	"arksync/internal/i18n"
	"arksync/internal/model"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"
)

// promptCardOwners asks, via stdin/stdout, which of candidates (this
// installation's usable RomM accounts) own the card at hand — MAR01.3's CLI
// counterpart to the TUI's NewMultiPrompt: a numbered checklist, "all" as a
// one-word shortcut for everyone, otherwise a space/comma separated list of
// numbers and/or exact usernames. Loops until it gets a non-empty, valid
// selection; the only way out is a read error (EOF on a closed stdin, say),
// which it reports rather than looping forever.
//
// Text comes from the active internal/i18n catalog (INT02), same as the
// rest of the CLI's own interactive prompts (internal/conflict.TerminalPrompt)
// and every other sync_cmd.go message.
func promptCardOwners(in io.Reader, out io.Writer, candidates []rommclient.Account) ([]string, error) {
	t := i18n.T()
	fmt.Fprintln(out, t.PromptCardOwnersIntro)
	for i, a := range candidates {
		fmt.Fprintf(out, "  %d) %s\n", i+1, a.Username)
	}
	fmt.Fprintln(out, t.PromptCardOwnersHint)

	reader := bufio.NewReader(in)
	for {
		fmt.Fprint(out, "> ")
		line, err := reader.ReadString('\n')
		if err != nil && line == "" {
			return nil, fmt.Errorf("reading answer: %w", err)
		}
		line = strings.TrimSpace(line)

		// "all"/"todos" are always accepted regardless of the active UI
		// language (see TestPromptCardOwners_TodosAlias) — a small
		// forgiving-input touch, not the primary (now per-locale) wording
		// promptCardOwnersIntro/Hint print.
		if strings.EqualFold(line, "all") || strings.EqualFold(line, "todos") {
			names := make([]string, len(candidates))
			for i, a := range candidates {
				names[i] = a.Username
			}
			return names, nil
		}

		chosen, perr := parseCardOwnerSelection(line, candidates)
		if perr != nil {
			fmt.Fprintf(out, t.MsgCommandErrorFmt+"\n", "sync", perr)
			continue
		}
		if len(chosen) == 0 {
			fmt.Fprintln(out, t.MsgPickAtLeastOne)
			continue
		}
		return chosen, nil
	}
}

// parseCardOwnerSelection parses one line of promptCardOwners' answer: each
// comma/space-separated token is either a 1-based index into candidates or
// an exact (case-sensitive) username. Returns the chosen usernames in
// candidates' own order (not the order typed), de-duplicated, mirroring the
// TUI multi-select Prompt's own Options-order-preserving selectedLabels.
func parseCardOwnerSelection(line string, candidates []rommclient.Account) ([]string, error) {
	fields := strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	chosenIdx := make(map[int]bool, len(fields))
	for _, f := range fields {
		if f == "" {
			continue
		}
		if n, err := strconv.Atoi(f); err == nil {
			if n < 1 || n > len(candidates) {
				return nil, fmt.Errorf(i18n.T().MsgInvalidNumberFmt, f, len(candidates))
			}
			chosenIdx[n-1] = true
			continue
		}
		found := false
		for i, a := range candidates {
			if a.Username == f {
				chosenIdx[i] = true
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf(i18n.T().MsgUnknownAccountNameFmt, f)
		}
	}

	out := make([]string, 0, len(chosenIdx))
	for i, a := range candidates {
		if chosenIdx[i] {
			out = append(out, a.Username)
		}
	}
	return out, nil
}

// confirmROMDuplicate builds the CLI's syncengine.DuplicateConfirmFunc
// (MAR01.5): a yes/no question read from stdin naming the shared game, who's
// being asked, and the extra disk space the duplicate will need. A
// non-interactive run (no terminal attached, or --json) declines
// automatically with a warning rather than hang waiting for an answer that
// can never come — the same rule runSync's own ask-mode conflict resolution
// already enforces for --on-conflict=ask.
func confirmROMDuplicate(stdin io.Reader, stdout, stderr io.Writer, isTerminal func() bool) syncengine.DuplicateConfirmFunc {
	reader := bufio.NewReader(stdin)
	return func(c syncengine.SaveCollision, username string, extraBytes int64) (bool, error) {
		t := i18n.T()
		if !isTerminal() {
			fmt.Fprintf(stderr, t.MsgROMDuplicateOfflineFmt+"\n",
				c.Game, c.RomID, strings.Join(c.Usernames, ", "), username,
			)
			return false, nil
		}

		fmt.Fprintf(stdout, t.QROMDuplicateFmt+"\n",
			c.Game, strings.Join(c.Usernames, ", "), username, formatBytesHuman(extraBytes),
		)
		for {
			fmt.Fprint(stdout, "[y/N] ")
			line, err := reader.ReadString('\n')
			if err != nil && line == "" {
				return false, fmt.Errorf("reading answer: %w", err)
			}
			switch strings.ToLower(strings.TrimSpace(line)) {
			case "y", "yes":
				return true, nil
			case "", "n", "no":
				return false, nil
			default:
				fmt.Fprintln(stdout, t.MsgPleaseAnswerYN)
			}
		}
	}
}

// formatBytesHuman renders a byte count as a short, human-readable size
// (e.g. "142 MB") for MAR01.5's "duplicate this ROM? (~142 MB extra)"
// prompt — plain decimal (SI) units, matching how storage sizes are
// commonly advertised, not binary (KiB/MiB) units.
func formatBytesHuman(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	units := []string{"kB", "MB", "GB", "TB", "PB"}
	if exp >= len(units) {
		exp = len(units) - 1
	}
	return fmt.Sprintf("%.1f %s", float64(n)/float64(div), units[exp])
}

// cmdSyncMultiUser is MAR01.4's per-user loop: build and run the same
// single-account sync machinery (buildSyncRunDeps/buildUserSync/
// executeBuiltSync) once per username in usernames, continuing even if one
// of them fails to build or sync — every other marked user still gets their
// own attempt and their own reported result. MAR01.5's cross-user
// ROM-collision check (runs once, after every user's plan is built, before
// any of them is executed) is skipped entirely for --dry-run: a dry run
// must never duplicate a ROM on disk, only preview what would happen.
//
// Exit code: ExitSuccess only if every user's own run exited ExitSuccess;
// otherwise ExitGeneralError. This is a deliberate new convention — see
// buildSyncRunDeps' doc comment and syncJSONResult.Username's — that applies
// only to this genuinely new (2+ marked users) case; cmdSync's pre-existing
// single-user path never reaches this function, so its own exit codes are
// completely unaffected.
func cmdSyncMultiUser(ctx context.Context, opts *syncOptions, cfg *rommclient.Config, cardPath, cfgPath string, usernames []string, stdout, stderr io.Writer, stdin io.Reader, isTerminal func() bool) int {
	type userRun struct {
		username string
		engine   *syncengine.Engine
		deps     syncRunDeps
		built    *builtUserSync
		buildErr error
	}

	policy, err := conflict.ParsePolicy(opts.onConflict)
	if err != nil {
		fmt.Fprintf(stderr, i18n.T().MsgCommandErrorFmt+"\n", "sync", err)
		return ExitGeneralError
	}

	runs := make([]*userRun, 0, len(usernames))
	plansByUser := make(map[string]*model.SyncPlan, len(usernames))
	var anyGamePlan *model.GamePlan

	for _, username := range usernames {
		// deps.stdout/stderr are set up front, before anything can fail, so
		// reportSyncFailure below always has somewhere to write even when
		// this user never got as far as a real engine.
		run := &userRun{username: username, deps: syncRunDeps{stdout: stdout, stderr: stderr, username: username}}
		runs = append(runs, run)

		userCfg, err := resolveSyncAccountConfig(cfg, username)
		if err != nil {
			run.buildErr = err
			continue
		}
		eng, deps, err := buildSyncRunDeps(userCfg, cardPath, cfgPath, opts, stdout, stderr, stdin, username, isTerminal)
		if err != nil {
			run.buildErr = err
			continue
		}
		run.engine, run.deps = eng, deps

		built, err := buildUserSync(ctx, opts, deps)
		if err != nil {
			run.buildErr = err
			continue
		}
		run.built = built
		plansByUser[username] = built.plan
		if anyGamePlan == nil {
			anyGamePlan = built.gamePlan
		}
	}

	// MAR01.5: resolve any cross-user ROM collision once, against every
	// successfully-built user's plan, before any of them is executed — never
	// for --dry-run, which must not duplicate anything on disk. Any one
	// successfully-built engine can do this (ROMs aren't user-scoped — see
	// DuplicateROMForUser's doc comment), so the first one found is used and
	// the rest are skipped: ResolveOwnerCollisions already mutates
	// plansByUser in place, so running it again would just repeat the same
	// work against an already-resolved map.
	if !opts.dryRun {
		for _, run := range runs {
			if run.engine == nil {
				continue
			}
			confirm := confirmROMDuplicate(stdin, stdout, stderr, isTerminal)
			for _, w := range run.engine.ResolveOwnerCollisions(ctx, plansByUser, anyGamePlan, confirm) {
				fmt.Fprintf(stderr, i18n.T().MsgWarningFmt+"\n", w)
			}
			break
		}
	}

	allOK := true
	for _, run := range runs {
		if !opts.jsonOutput {
			fmt.Fprintf(stdout, "== %s ==\n", run.username)
		}
		var code int
		if run.buildErr != nil {
			code = reportSyncFailure(run.deps, opts.jsonOutput, classifyEngineError(run.buildErr), run.buildErr, nil, "")
		} else {
			code = executeBuiltSync(ctx, opts, run.deps, policy, run.built)
		}
		if code != ExitSuccess {
			allOK = false
		}
	}

	if !allOK {
		return ExitGeneralError
	}
	return ExitSuccess
}
