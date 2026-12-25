package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestModel_WindowResize_SetsPaneDimensions(t *testing.T) {
	m := New()

	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m = updated.(Model)

	if m.transcript.Width <= 0 || m.transcript.Height <= 0 {
		t.Fatalf("transcript viewport not sized: width=%d height=%d", m.transcript.Width, m.transcript.Height)
	}
	if m.sidePanel.Width() <= 0 {
		t.Fatalf("side panel not sized: width=%d", m.sidePanel.Width())
	}
	if m.input.Width <= 0 {
		t.Fatalf("input not sized: width=%d", m.input.Width)
	}
}

func TestModel_TypingUpdatesInputValue(t *testing.T) {
	m := New()
	m, _ = typeString(m, "sync")

	if got := m.input.Value(); got != "sync" {
		t.Fatalf("input value = %q, want %q", got, "sync")
	}
}

func TestModel_EnterAppendsToTranscriptAndClearsInput(t *testing.T) {
	m := New()
	m, _ = typeString(m, "sync")

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	if m.input.Value() != "" {
		t.Fatalf("input not cleared after submit, got %q", m.input.Value())
	}
	if !strings.Contains(m.transcriptContent, "sync") {
		t.Fatalf("transcript does not contain submitted command, content=%q", m.transcriptContent)
	}
}

func TestModel_EnterOnEmptyInputDoesNothing(t *testing.T) {
	m := New()

	before := m.transcriptContent
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	if m.transcriptContent != before {
		t.Fatalf("transcript changed on empty submit: before=%q after=%q", before, m.transcriptContent)
	}
}

// TestModel_View_FitsWithinWindowHeight guards against a layout bug where
// the transcript and side panel were joined vertically ("\n"-concatenated)
// instead of side by side, even though resize() splits their *widths*
// for exactly that side-by-side layout. The combined output ended up
// roughly twice the window's height, which pushed the transcript — where
// every command's output goes — off the top of the screen before the
// terminal ever drew it, making commands look like they did nothing.
func TestModel_View_FitsWithinWindowHeight(t *testing.T) {
	m := New()
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = updated.(Model)
	m, _ = typeString(m, "config show")
	m = pressKey(m, tea.KeyEnter)

	lines := strings.Split(m.View(), "\n")
	if len(lines) > m.height {
		t.Fatalf("View() produced %d lines, want <= window height %d (transcript and side panel must render side by side, not stacked)", len(lines), m.height)
	}
}

// TestModel_View_ShowsActivePrompt guards against the active prompt never
// being rendered at all: View() built its output from the transcript, side
// panel, suggestions, and input only, with no reference to m.prompt — so
// config init/set-token's question was entirely invisible while still
// capturing every keystroke via updatePrompt.
func TestModel_View_ShowsActivePrompt(t *testing.T) {
	m := New()
	m = m.startPrompt(NewPrompt("URL da instância RomM?", nil, true), func(m Model, answer string) (Model, tea.Cmd) {
		return m, nil
	})

	if !strings.Contains(m.View(), "URL da instância RomM?") {
		t.Fatalf("View() does not show the active prompt's question:\n%s", m.View())
	}
}

// TestModel_View_HasDividers checks for the "│" column between the
// transcript and side panel, and the "─" row above the input — without them
// a transcript line that exactly fills its width runs straight into the
// side panel's text with no visual break.
func TestModel_View_HasDividers(t *testing.T) {
	m := New()
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = updated.(Model)

	view := m.View()
	if !strings.Contains(view, "│") {
		t.Fatalf("View() does not contain a vertical divider:\n%s", view)
	}
	if !strings.Contains(view, "───") {
		t.Fatalf("View() does not contain a horizontal divider:\n%s", view)
	}
}

// TestModel_View_InputRowStaysFixed_WhenSuggestionsAppear guards against the
// input line shifting down by a row the moment autocomplete suggestions
// appear: the suggestions row must always be emitted (blank when there are
// none), since resize's paneHeight already reserves a fixed 3 rows below the
// panes (divider + suggestions slot + input) regardless of whether
// suggestions are currently showing.
func TestModel_View_InputRowStaysFixed_WhenSuggestionsAppear(t *testing.T) {
	m := New()
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = updated.(Model)

	idleLines := strings.Split(m.View(), "\n")

	m, _ = typeString(m, "s")
	typingLines := strings.Split(m.View(), "\n")

	if len(idleLines) != len(typingLines) {
		t.Fatalf("View() line count changed when suggestions appeared: idle=%d typing=%d (input row must stay fixed)", len(idleLines), len(typingLines))
	}
	if !strings.HasPrefix(idleLines[len(idleLines)-1], "> ") || !strings.HasPrefix(typingLines[len(typingLines)-1], "> ") {
		t.Fatalf("input is not on the last rendered row: idle=%q typing=%q", idleLines[len(idleLines)-1], typingLines[len(typingLines)-1])
	}
}

func TestModel_CtrlC_QuitsProgram(t *testing.T) {
	m := New()

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Fatal("expected a quit command, got nil")
	}
	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg, got %T", msg)
	}
}

// typeString feeds each rune of s into the model as a key press, the same
// way a real terminal would deliver typed input one tea.KeyMsg at a time.
func typeString(m Model, s string) (Model, tea.Cmd) {
	var cmd tea.Cmd
	for _, r := range s {
		updated, c := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = updated.(Model)
		cmd = c
	}
	return m, cmd
}
