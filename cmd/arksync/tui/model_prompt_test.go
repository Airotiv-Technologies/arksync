package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestModel_PromptResolution_RunsContinuationAndClearsPrompt(t *testing.T) {
	m := New()
	m = m.startPrompt(
		NewPrompt("q", []PromptOption{{Label: "yes"}, {Label: "no"}}, false),
		func(m Model, answer string) (Model, tea.Cmd) {
			return m.appendOutput("got: " + answer), nil
		},
	)

	if m.prompt == nil {
		t.Fatal("expected an active prompt after startPrompt")
	}

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	if m.prompt != nil {
		t.Fatal("expected prompt to be cleared after resolution")
	}
	if !strings.Contains(m.transcriptContent, "got: yes") {
		t.Fatalf("expected continuation's output in transcript, got %q", m.transcriptContent)
	}
}

func TestModel_WhilePromptActive_KeysRouteToPromptNotInput(t *testing.T) {
	m := New()
	m = m.startPrompt(
		NewPrompt("q", []PromptOption{{Label: "a"}, {Label: "b"}}, false),
		func(m Model, answer string) (Model, tea.Cmd) { return m.appendOutput(answer), nil },
	)

	// Down should move the prompt's cursor, not type into the main input.
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(Model)
	if m.input.Value() != "" {
		t.Fatalf("input should be untouched while a prompt is active, got %q", m.input.Value())
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if !strings.Contains(m.transcriptContent, "b") {
		t.Fatalf("expected the prompt's second option to have been selected, transcript=%q", m.transcriptContent)
	}
}
