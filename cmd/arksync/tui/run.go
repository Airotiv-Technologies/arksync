package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// Run starts the interactive shell against the real terminal: builds the
// model, seeds it with any persisted command history, pre-runs
// initialArgs if given (so `arksync sync` opens already running sync
// instead of blank — SHE01.1's "no new command" decision), and persists
// history back to disk when the program exits, regardless of how it
// ended. A missing or unwritable history file is not a failure — it just
// means no history yet, same as a fresh install.
//
// detectCard resolves the EASYROMS card's mount point for "sync" (SHE01.4)
// — main.go passes its own DetectCard; this package can't import it
// directly (package main can't be imported) so it's injected instead.
//
// This function drives a real tea.Program against the real terminal, so
// unlike the rest of this package it isn't unit-tested — RunInitial, which
// holds the actual pre-run logic, is.
func Run(initialArgs []string, version string, detectCard func() (string, error)) error {
	path, _ := defaultHistoryPath()
	entries, _ := loadHistoryFile(path)

	m := New().WithVersion(version).WithHistory(entries).WithDetectCard(detectCard)
	if line := strings.TrimSpace(strings.Join(initialArgs, " ")); line != "" {
		m = m.RunInitial(line)
	}

	// WithMouseCellMotion makes the terminal report wheel scrolls as
	// tea.MouseMsg instead of translating them into Up/Down key presses, so
	// the transcript can scroll independently of Up/Down's other job
	// (command history navigation, conflict-row selection). The tradeoff:
	// the terminal now hands mouse events to this program instead of doing
	// its own native text selection on plain click-drag — selecting text
	// needs a Shift-drag in most terminals instead.
	finalModel, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()

	if fm, ok := finalModel.(Model); ok && path != "" {
		_ = saveHistoryFile(path, fm.HistoryEntries())
	}

	return err
}
