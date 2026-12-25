package main

import "os"

// stdinIsTerminal reports whether os.Stdin looks like an interactive
// terminal, using only the standard library (checking os.ModeCharDevice on
// its os.FileMode) rather than pulling in golang.org/x/term, consistent with
// this project's stdlib-only preference. This is the standard, if slightly
// approximate, stdlib technique for TTY detection on Unix-like systems (the
// only platform this project currently targets, per docs-work/DOC-SYN01.md):
// a real terminal's stdin is a character device, while a pipe, redirected
// file, or /dev/null is not.
//
// Used by `sync` to detect the case LIN01.4 calls out explicitly:
// --on-conflict=ask (the default) with no human attached to answer a prompt
// would otherwise hang forever; detecting a non-terminal stdin lets the
// command fail fast with ExitConflictsUnresolved instead.
func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// stdoutIsTerminal is stdinIsTerminal's counterpart for os.Stdout, used by
// shouldUseTUI (SHE01.1): the TUI needs a real terminal on both ends, not
// just an interactive stdin — piping `arksync sync`'s output to a file or
// another program must still get today's plain text, never TUI escape
// sequences.
func stdoutIsTerminal() bool {
	info, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
