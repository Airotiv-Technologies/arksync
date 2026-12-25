package tui

import (
	"testing"

	"github.com/charmbracelet/bubbles/cursor"
	tea "github.com/charmbracelet/bubbletea"
)

func pressKey(m Model, t tea.KeyType) Model {
	updated, _ := m.Update(tea.KeyMsg{Type: t})
	return updated.(Model)
}

func TestModel_UpArrow_RecallsLastSubmittedCommand(t *testing.T) {
	m := New()
	m, _ = typeString(m, "sync")
	m = pressKey(m, tea.KeyEnter)

	m = pressKey(m, tea.KeyUp)

	if got := m.input.Value(); got != "sync" {
		t.Fatalf("input value after Up = %q, want %q", got, "sync")
	}
}

func TestModel_UpThenDown_ReturnsToBlankLine(t *testing.T) {
	m := New()
	m, _ = typeString(m, "sync")
	m = pressKey(m, tea.KeyEnter)

	m = pressKey(m, tea.KeyUp)
	m = pressKey(m, tea.KeyDown)

	if got := m.input.Value(); got != "" {
		t.Fatalf("input value after Up+Down = %q, want blank", got)
	}
}

func TestModel_UpArrow_WithNoHistory_LeavesInputUnchanged(t *testing.T) {
	m := New()

	m = pressKey(m, tea.KeyUp)

	if got := m.input.Value(); got != "" {
		t.Fatalf("input value = %q, want blank", got)
	}
}

func TestModel_Typing_PopulatesSuggestions(t *testing.T) {
	m := New()
	m, _ = typeString(m, "s")

	if len(m.suggestions) == 0 {
		t.Fatal("expected suggestions after typing 's', got none")
	}
	found := false
	for _, s := range m.suggestions {
		if s == "sync" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected %q among suggestions, got %v", "sync", m.suggestions)
	}
}

func TestModel_ClearingInput_ClearsSuggestions(t *testing.T) {
	m := New()
	m, _ = typeString(m, "s")
	m = pressKey(m, tea.KeyEnter) // "s" isn't a full command; submit still clears input+suggestions

	if len(m.suggestions) != 0 {
		t.Fatalf("expected no suggestions after submit, got %v", m.suggestions)
	}
}

// TestModel_HistoryRecall_SuggestionsSurviveBlinkTick guards against a bug
// where the recalled value reappeared as a duplicate suggestion line a
// moment after Up/Down: the cursor's periodic BlinkMsg used to fall through
// to the same code path as typing, which recomputed suggestions from
// whatever the input currently held — silently undoing recallHistory's
// m.suggestions = nil the next time the cursor blinked.
func TestModel_HistoryRecall_SuggestionsSurviveBlinkTick(t *testing.T) {
	m := New()
	m, _ = typeString(m, "version")
	m = pressKey(m, tea.KeyEnter)
	m = pressKey(m, tea.KeyUp)

	updated, _ := m.Update(cursor.BlinkMsg{})
	m = updated.(Model)

	if len(m.suggestions) != 0 {
		t.Fatalf("suggestions repopulated by a cursor blink tick after history recall: %v", m.suggestions)
	}
}

func TestModel_Submit_AddsToHistory(t *testing.T) {
	m := New()
	m, _ = typeString(m, "sync")
	m = pressKey(m, tea.KeyEnter)

	if got := m.history.Entries(); len(got) != 1 || got[0] != "sync" {
		t.Fatalf("history entries = %v, want [\"sync\"]", got)
	}
}
