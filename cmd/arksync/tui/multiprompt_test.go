package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestMultiPrompt_EnterWithNothingChecked_DoesNotResolve(t *testing.T) {
	p := NewMultiPrompt("Que utilizador(es)?", []PromptOption{{Label: "gui"}, {Label: "vi"}})

	resolved, _, _ := p.Update(keyMsg(tea.KeyEnter))
	if resolved {
		t.Fatal("Update(Enter) with nothing checked: want resolved=false")
	}
}

func TestMultiPrompt_SpaceTogglesThenEnterResolves(t *testing.T) {
	p := NewMultiPrompt("Que utilizador(es)?", []PromptOption{{Label: "gui"}, {Label: "vi"}})

	// cursor starts at row 0 ("Todos"); move to "gui" (row 1) and check it.
	p.Update(keyMsg(tea.KeyDown))
	p.Update(keyMsg(tea.KeySpace))

	resolved, value, _ := p.Update(keyMsg(tea.KeyEnter))
	if !resolved || value != "gui" {
		t.Fatalf("got resolved=%v value=%q, want true, %q", resolved, value, "gui")
	}
}

func TestMultiPrompt_MultipleToggles_ResolveInOptionsOrder(t *testing.T) {
	p := NewMultiPrompt("q", []PromptOption{{Label: "a"}, {Label: "b"}, {Label: "c"}})

	// Check "c" (row 3) first, then "a" (row 1) — the resolved value must
	// still list them in Options order (a, c), not toggle order.
	p.cursor = 3
	p.Update(keyMsg(tea.KeySpace))
	p.cursor = 1
	p.Update(keyMsg(tea.KeySpace))

	resolved, value, _ := p.Update(keyMsg(tea.KeyEnter))
	if !resolved || value != "a,c" {
		t.Fatalf("got resolved=%v value=%q, want true, %q", resolved, value, "a,c")
	}
}

func TestMultiPrompt_ToggleTwice_Unchecks(t *testing.T) {
	p := NewMultiPrompt("q", []PromptOption{{Label: "a"}, {Label: "b"}})

	p.Update(keyMsg(tea.KeyDown))
	p.Update(keyMsg(tea.KeySpace)) // check a
	p.Update(keyMsg(tea.KeySpace)) // uncheck a

	resolved, _, _ := p.Update(keyMsg(tea.KeyEnter))
	if resolved {
		t.Fatal("after toggling the only checked option back off, Enter must not resolve")
	}
}

func TestMultiPrompt_TodosSelectsAllThenEnterResolvesWithAll(t *testing.T) {
	p := NewMultiPrompt("q", []PromptOption{{Label: "gui"}, {Label: "vi"}, {Label: "ze"}})

	// cursor starts on row 0, "Todos".
	p.Update(keyMsg(tea.KeySpace))

	resolved, value, _ := p.Update(keyMsg(tea.KeyEnter))
	if !resolved || value != "gui,vi,ze" {
		t.Fatalf("got resolved=%v value=%q, want true, %q", resolved, value, "gui,vi,ze")
	}
}

func TestMultiPrompt_TodosTwice_DeselectsAll(t *testing.T) {
	p := NewMultiPrompt("q", []PromptOption{{Label: "gui"}, {Label: "vi"}})

	p.Update(keyMsg(tea.KeySpace)) // Todos: select all
	p.Update(keyMsg(tea.KeySpace)) // Todos: deselect all

	resolved, _, _ := p.Update(keyMsg(tea.KeyEnter))
	if resolved {
		t.Fatal("after Todos selects then deselects everyone, Enter must not resolve")
	}
}

func TestMultiPrompt_CursorClampsAtBounds(t *testing.T) {
	p := NewMultiPrompt("q", []PromptOption{{Label: "a"}, {Label: "b"}})

	for i := 0; i < 5; i++ {
		p.Update(keyMsg(tea.KeyUp))
	}
	if p.cursor != 0 {
		t.Fatalf("cursor = %d after repeated Up at the top, want 0", p.cursor)
	}

	for i := 0; i < 5; i++ {
		p.Update(keyMsg(tea.KeyDown))
	}
	if p.cursor != p.multiSelectLastRow() {
		t.Fatalf("cursor = %d after repeated Down at the bottom, want %d", p.cursor, p.multiSelectLastRow())
	}
}

func TestMultiPrompt_View_ShowsCheckboxesAndTodos(t *testing.T) {
	p := NewMultiPrompt("Que utilizador(es)?", []PromptOption{{Label: "gui"}, {Label: "vi"}})
	view := p.View()

	for _, want := range []string{"Que utilizador(es)?", "All", "gui", "vi", "[ ]"} {
		if !strings.Contains(view, want) {
			t.Errorf("View() missing %q:\n%s", want, view)
		}
	}
}

// TestMultiPrompt_DownThenUp_DecrementsCursor covers updateMultiSelect's own
// KeyUp decrement branch — TestMultiPrompt_CursorClampsAtBounds only ever
// presses Up starting from cursor 0, which never decrements anything.
func TestMultiPrompt_DownThenUp_DecrementsCursor(t *testing.T) {
	p := NewMultiPrompt("q", []PromptOption{{Label: "a"}, {Label: "b"}})

	p.Update(keyMsg(tea.KeyDown))
	p.Update(keyMsg(tea.KeyDown))
	p.Update(keyMsg(tea.KeyUp))

	if p.cursor != 1 {
		t.Fatalf("cursor = %d after Down, Down, Up, want 1", p.cursor)
	}
}

// TestMultiPrompt_View_ShowsCheckedBoxAndDescription covers checkboxMarker's
// checked branch and viewMultiSelect's own Description-appending branch.
func TestMultiPrompt_View_ShowsCheckedBoxAndDescription(t *testing.T) {
	p := NewMultiPrompt("q", []PromptOption{{Label: "gui", Description: "the GUI user"}})
	p.Update(keyMsg(tea.KeyDown))
	p.Update(keyMsg(tea.KeySpace))

	view := p.View()
	if !strings.Contains(view, "[x]") {
		t.Fatalf("view = %q, want the checked checkbox marker", view)
	}
	if !strings.Contains(view, "the GUI user") {
		t.Fatalf("view = %q, want the option's description", view)
	}
}

// TestMultiPrompt_AllSelected_NoOptions_IsFalse covers allSelected's own
// "nothing to select" guard.
func TestMultiPrompt_AllSelected_NoOptions_IsFalse(t *testing.T) {
	p := NewMultiPrompt("q", nil)
	if p.allSelected() {
		t.Fatal("allSelected() with no options should be false")
	}
}
