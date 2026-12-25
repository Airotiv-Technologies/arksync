package main

import "strings"

// tuiRouteInput captures everything the TUI-vs-classic decision depends on,
// decoupled from live OS state (stdinIsTerminal, os.Args, os.Getenv), so the
// decision itself is unit-testable without a real terminal or environment.
type tuiRouteInput struct {
	args        []string
	stdinIsTTY  bool
	stdoutIsTTY bool
	noTUIEnv    string // value of ARKSYNC_NO_TUI; empty means unset
}

// shouldUseTUI reports whether run should hand off to the interactive TUI
// (SHE01) instead of today's plain-text/JSON dispatch.
//
// The TUI is opt-out, not opt-in: it activates whenever nothing says
// otherwise. Anything that isn't a human at a real terminal must opt out
// explicitly (--json, --no-tui, ARKSYNC_NO_TUI) or simply not have a
// terminal attached — this is what keeps scripts, CI, and VIG01's watcher
// (which runs `sync` unattended via `watch run --on-insert=sync`) working
// unchanged (see docs-work/TODO-CONTEXT.md's SHE01 section).
func shouldUseTUI(in tuiRouteInput) bool {
	if len(in.args) > 0 && in.args[0] == "gui" {
		return false
	}
	if !in.stdinIsTTY || !in.stdoutIsTTY {
		return false
	}
	if in.noTUIEnv != "" {
		return false
	}
	for _, a := range in.args {
		if isFlag(a, "no-tui") || isFlag(a, "json") {
			return false
		}
	}
	return true
}

// stripNoTUIFlag removes any "--no-tui"/"-no-tui" from args before the
// classic (non-TUI) dispatch sees them: it's shouldUseTUI's own escape
// hatch, not a flag any subcommand's flag.FlagSet knows about, so left in
// place it would fail with "flag provided but not defined."
func stripNoTUIFlag(args []string) []string {
	var out []string
	for _, a := range args {
		if isFlag(a, "no-tui") {
			continue
		}
		out = append(out, a)
	}
	return out
}

// isFlag reports whether arg is Go's flag package spelling of name: "-name"
// or "--name", optionally followed by "=value" (the forms flag.FlagSet
// itself accepts).
func isFlag(arg, name string) bool {
	for _, prefix := range [...]string{"--" + name, "-" + name} {
		if arg == prefix || strings.HasPrefix(arg, prefix+"=") {
			return true
		}
	}
	return false
}
