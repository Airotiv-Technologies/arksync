package main

import (
	"fmt"
	"os"
	"os/exec"
)

// terminalLaunchers is, in preference order, every terminal emulator this
// package knows how to launch a command in. Each has its own flag for "run
// this command and keep the window open" — there's no common convention —
// so each entry pairs the binary name with how to spell that for it.
var terminalLaunchers = []struct {
	name string
	args func(command []string) []string
}{
	{"kitty", passThrough},
	{"foot", passThrough},
	{"alacritty", withExecFlag},
	{"wezterm", func(c []string) []string { return append([]string{"start", "--"}, c...) }},
	{"gnome-terminal", func(c []string) []string { return append([]string{"--"}, c...) }},
	{"konsole", withExecFlag},
	{"xfce4-terminal", withXFlag},
	{"terminator", withXFlag},
	{"xterm", withExecFlag},
}

func passThrough(command []string) []string { return command }
func withExecFlag(command []string) []string {
	return append([]string{"-e"}, command...)
}
func withXFlag(command []string) []string {
	return append([]string{"-x"}, command...)
}

// findTerminal locates a terminal emulator to run command in: $TERMINAL (its
// value is itself resolved via lookPath) takes priority if it's actually
// runnable, falling back to the first of terminalLaunchers found on $PATH.
// Nothing here assumes any particular desktop or distro — any of these may
// or may not be installed on a given machine, which is exactly why there's a
// list instead of a single hardcoded choice.
func findTerminal(lookPath func(string) (string, error), termEnv string) (binary string, argsFor func([]string) []string, err error) {
	if termEnv != "" {
		if path, lerr := lookPath(termEnv); lerr == nil {
			for _, t := range terminalLaunchers {
				if t.name == termEnv {
					return path, t.args, nil
				}
			}
			// $TERMINAL set to something not in the table above: assume the
			// most common convention (the command passed straight through).
			return path, passThrough, nil
		}
	}
	for _, t := range terminalLaunchers {
		if path, lerr := lookPath(t.name); lerr == nil {
			return path, t.args, nil
		}
	}
	return "", nil, fmt.Errorf(
		"no terminal emulator found: set $TERMINAL, or install one of kitty, foot, alacritty, wezterm, gnome-terminal, konsole, xfce4-terminal, terminator, xterm",
	)
}

// runTUIInTerminal launches this same arksync binary's TUI, pre-running a
// sync for mountPoint (SHE01.4's `sync --card` — the TUI pre-runs whatever
// initial command line it's given, see cmd/arksync/tui.Run), inside a new
// terminal window. This exists because `watch run --on-insert=tui` (VIG01.6)
// is a systemd --user service with no terminal of its own to run the TUI in.
//
// syncArgs is parseOnInsert's -g/-s/--all argv (e.g. []string{"-s"}),
// appended as-is to the pre-run sync command line, so a card insertion
// configured with --on-insert=tui -s opens the TUI already scoped to saves
// only, the same way --on-insert=sync -s scopes the automatic sync.
func runTUIInTerminal(mountPoint string, syncArgs []string) error {
	execPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolving this executable's own path: %w", err)
	}

	binary, argsFor, err := findTerminal(exec.LookPath, os.Getenv("TERMINAL"))
	if err != nil {
		return err
	}

	command := append([]string{execPath, "sync", "--card", mountPoint}, syncArgs...)
	cmd := exec.Command(binary, argsFor(command)...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launching %s: %w", binary, err)
	}
	// This service outlives any one TUI session by design (it keeps
	// watching for the next insertion) — reap the child in the background
	// instead of blocking on it, so repeated insertions don't accumulate
	// zombie processes.
	go func() { _ = cmd.Wait() }()
	return nil
}
