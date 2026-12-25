package tui

import (
	"strings"
	"testing"

	"arksync/internal/i18n"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// TestWrapToWidth_JapaneseNeverExceedsDisplayWidth is INT02.5's regression
// test: Japanese (and other CJK) characters occupy two terminal columns, not
// one (docs-work/TODO-CONTEXT.md's INT02 note) — wrapToWidth must wrap on
// *display* columns, not rune count, or long Japanese catalog strings would
// overflow the side panel's fixed-width column and corrupt the layout (see
// wrapToWidth's own doc comment on why View() depends on this).
//
// This asserts the actual, measured behavior of the lipgloss/charmbracelet-x
// stack this package builds on (cellbuf.Wrap, via lipgloss.Style.Width),
// rather than assuming it — see docs-work/TODO-CONTEXT.md's INT02 section
// for the empirical verification this test locks in: lipgloss.Width
// (backed by charmbracelet/x/ansi's grapheme-cluster-aware StringWidth)
// already treats a CJK rune as 2 columns, and cellbuf.Wrap wraps on that
// same display width, so no extra rune-width handling was needed in
// wrapToWidth itself.
func TestWrapToWidth_JapaneseNeverExceedsDisplayWidth(t *testing.T) {
	restoreLang(t)
	i18n.SetLang(i18n.Japanese)

	// A deliberately long Japanese sentence (longer, in display columns,
	// than any single reasonable terminal width) with no spaces for
	// wrapToWidth to break on — the worst case for a width assumption bug,
	// since it forces mid-word wrapping entirely driven by column counting.
	long := strings.Repeat(i18n.T().MsgMultiUserSyncDone, 10)

	for _, width := range []int{10, 20, 32, 41, 80} {
		wrapped := wrapToWidth(long, width)
		for i, line := range strings.Split(wrapped, "\n") {
			if w := lipgloss.Width(line); w > width {
				t.Errorf("width=%d: line %d display-width = %d (%q), want <= %d", width, i, w, line, width)
			}
		}
	}
}

// TestWrapToWidth_JapaneseHelpText_FitsTranscriptWidth exercises the same
// property end to end through the real command the TUI runs ("help"),
// rather than a synthetic string — runHelp's column-aligned layout
// (fmt.Fprintf's "%-*s") is itself computed in rune counts (len(c.name)),
// but command names are always ASCII (see commandHelp's own doc comment:
// they're literal command syntax, never translated), so only the
// descriptions — which can be Japanese — need wrapToWidth's own display-width
// correctness, checked here against a realistic transcript width.
func TestWrapToWidth_JapaneseHelpText_FitsTranscriptWidth(t *testing.T) {
	restoreLang(t)
	i18n.SetLang(i18n.Japanese)

	m := New()
	m = m.resize(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = m.runHelp()

	wrapped := wrapToWidth(m.transcriptContent, m.transcript.Width)
	for i, line := range strings.Split(wrapped, "\n") {
		if w := lipgloss.Width(line); w > m.transcript.Width {
			t.Errorf("line %d display-width = %d (%q), want <= transcript width %d", i, w, line, m.transcript.Width)
		}
	}
}

// restoreLang resets the i18n package's active language back to its default
// once the calling test finishes, so a test that switches languages (to
// check non-English rendering) can't leak that choice into whichever test
// the `go test` binary happens to run next — i18n.SetLang is process-global
// state (see internal/i18n's own doc comment on why), same reasoning
// TestSetLangAndT's own t.Cleanup uses in internal/i18n's package tests.
func restoreLang(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { i18n.SetLang(i18n.Default) })
}
