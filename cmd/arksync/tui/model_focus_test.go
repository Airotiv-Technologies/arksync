package tui

import (
	"strings"
	"testing"

	"arksync/internal/model"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

func TestWithVersion_OverridesVersion(t *testing.T) {
	m := New().WithVersion("v9.9.9")
	if m.version != "v9.9.9" {
		t.Fatalf("version = %q, want %q", m.version, "v9.9.9")
	}
}

func TestWithDetectCard_SetsDetectCard(t *testing.T) {
	called := false
	m := New().WithDetectCard(func() (string, error) {
		called = true
		return "/mnt/card", nil
	})

	path, err := m.detectCard()
	if err != nil {
		t.Fatalf("detectCard: %v", err)
	}
	if path != "/mnt/card" || !called {
		t.Fatalf("got path=%q called=%v, want /mnt/card, true", path, called)
	}
}

func TestInit_NoInitialCommand_ReturnsNonNilCmd(t *testing.T) {
	m := New()
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("expected a non-nil command (textinput.Blink)")
	}
}

// TestInit_WithInitialCommand_BatchesItAlongsideBlink covers RunInitial's
// stashed initCmd being picked up and run from Init, not just discarded.
func TestInit_WithInitialCommand_BatchesItAlongsideBlink(t *testing.T) {
	m := New()
	ran := false
	m.initCmd = func() tea.Msg {
		ran = true
		return nil
	}

	cmd := m.Init()
	if cmd == nil {
		t.Fatal("expected a non-nil batched command")
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("got %T, want tea.BatchMsg", msg)
	}
	for _, c := range batch {
		if c != nil {
			c()
		}
	}
	if !ran {
		t.Fatal("expected the stashed initCmd to have run")
	}
}

// TestModel_RightArrow_AtEndOfInput_WithSidePanelItems_MovesFocusToSidePanel
// covers Update's KeyRight branch and focusSidePanelPane.
func TestModel_RightArrow_AtEndOfInput_WithSidePanelItems_MovesFocusToSidePanel(t *testing.T) {
	m := New()
	m.sidePanel.SetItems([]list.Item{planItem{action: model.SyncAction{Game: "Mario"}}})
	m, _ = typeString(m, "x")

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(Model)

	if m.focus != focusSidePanel {
		t.Fatalf("focus = %v, want focusSidePanel", m.focus)
	}
	if m.input.Focused() {
		t.Fatal("expected the input to be blurred once focus moves to the side panel")
	}
}

// TestModel_LeftArrow_WhileSidePanelFocused_ReturnsFocusToInput covers
// Update's KeyLeft branch and focusInputPane.
func TestModel_LeftArrow_WhileSidePanelFocused_ReturnsFocusToInput(t *testing.T) {
	m := New().focusSidePanelPane()

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	m = updated.(Model)

	if m.focus != focusInput {
		t.Fatalf("focus = %v, want focusInput", m.focus)
	}
	if !m.input.Focused() {
		t.Fatal("expected the input to be re-focused")
	}
}

// TestModel_Esc_WhileSidePanelFocused_ReturnsFocusToInput covers the same
// branch reached via Esc instead of Left.
func TestModel_Esc_WhileSidePanelFocused_ReturnsFocusToInput(t *testing.T) {
	m := New().focusSidePanelPane()

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = updated.(Model)

	if m.focus != focusInput {
		t.Fatalf("focus = %v, want focusInput", m.focus)
	}
}

// TestModel_KeyUp_SidePanelFocused_MovesSidePanelCursor covers Update's
// KeyUp branch when the side panel (rather than history) should respond.
func TestModel_KeyUp_SidePanelFocused_MovesSidePanelCursor(t *testing.T) {
	m := New().focusSidePanelPane()
	m.sidePanel.SetItems([]list.Item{
		planItem{index: 0, action: model.SyncAction{Game: "Mario"}},
		planItem{index: 1, action: model.SyncAction{Game: "Zelda"}},
	})
	m.sidePanel.CursorDown()

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("expected no command")
	}
	if m.focus != focusSidePanel {
		t.Fatal("expected focus to remain on the side panel")
	}
	if m.sidePanel.Index() != 0 {
		t.Fatalf("side panel cursor = %d, want 0 after Up", m.sidePanel.Index())
	}
}

// TestModel_Enter_SidePanelFocused_NothingToResolve_DoesNothing covers
// Update's KeyEnter "focus == focusSidePanel" fallthrough branch, reached
// once tryResolveSelectedConflict has nothing to resolve.
func TestModel_Enter_SidePanelFocused_NothingToResolve_DoesNothing(t *testing.T) {
	m := New().focusSidePanelPane()

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("expected no command")
	}
	if m.focus != focusSidePanel {
		t.Fatal("expected focus to remain on the side panel")
	}
}

// TestModel_TypingWhileSidePanelFocused_ReturnsFocusToInputAndTypes covers
// Update's "any other key while the side panel is focused" fallback.
func TestModel_TypingWhileSidePanelFocused_ReturnsFocusToInputAndTypes(t *testing.T) {
	m := New().focusSidePanelPane()

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	m = updated.(Model)

	if m.focus != focusInput {
		t.Fatalf("focus = %v, want focusInput", m.focus)
	}
	if m.input.Value() != "x" {
		t.Fatalf("input value = %q, want %q", m.input.Value(), "x")
	}
}

// TestModel_PromptResolution_OpenedFromSidePanelFocus_ReturnsFocusToInput
// covers updatePrompt's own "hand focus back to the input" branch.
func TestModel_PromptResolution_OpenedFromSidePanelFocus_ReturnsFocusToInput(t *testing.T) {
	m := New().focusSidePanelPane()
	m = m.startPrompt(NewPrompt("q", []PromptOption{{Label: "a"}}, false), func(m Model, answer string) (Model, tea.Cmd) {
		return m, nil
	})

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)

	if m.focus != focusInput {
		t.Fatalf("focus = %v, want focusInput", m.focus)
	}
	if !m.input.Focused() {
		t.Fatal("expected the input to be re-focused")
	}
}

func resizedModel() Model {
	m := New()
	return m.resize(tea.WindowSizeMsg{Width: 80, Height: 24})
}

// TestModel_Resize_TinyWindow_ClampsPaneDimensionsToAtLeastOne covers
// resize's own minimum-size clamps.
func TestModel_Resize_TinyWindow_ClampsPaneDimensionsToAtLeastOne(t *testing.T) {
	m := New()
	m = m.resize(tea.WindowSizeMsg{Width: 10, Height: 2})

	if m.transcript.Width < 1 {
		t.Fatalf("transcript.Width = %d, want >= 1", m.transcript.Width)
	}
	if m.transcript.Height < 1 {
		t.Fatalf("transcript.Height = %d, want >= 1", m.transcript.Height)
	}
}

// TestHandleMouse_WheelOverTranscript_ScrollsTranscript covers handleMouse's
// non-side-panel wheel branch.
func TestHandleMouse_WheelOverTranscript_ScrollsTranscript(t *testing.T) {
	m := resizedModel()

	updated, _ := m.Update(tea.MouseMsg{X: 5, Y: 5, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	m = updated.(Model)

	if m.focus != focusInput {
		t.Fatalf("focus = %v, want focusInput (a transcript scroll must not change focus)", m.focus)
	}
}

// TestHandleMouse_WheelUpOverSidePanel_FocusesAndMovesCursorUp covers
// handleMouse's side-panel wheel-up branch and sidePanelStartX.
func TestHandleMouse_WheelUpOverSidePanel_FocusesAndMovesCursorUp(t *testing.T) {
	m := resizedModel()
	m.sidePanel.SetItems([]list.Item{
		planItem{index: 0, action: model.SyncAction{Game: "Mario"}},
		planItem{index: 1, action: model.SyncAction{Game: "Zelda"}},
	})
	m.sidePanel.CursorDown()
	overSidePanelX := m.sidePanelStartX() + 1

	updated, cmd := m.Update(tea.MouseMsg{X: overSidePanelX, Y: 5, Button: tea.MouseButtonWheelUp})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("expected no command")
	}
	if m.focus != focusSidePanel {
		t.Fatalf("focus = %v, want focusSidePanel", m.focus)
	}
	if m.sidePanel.Index() != 0 {
		t.Fatalf("side panel cursor = %d, want 0 after wheel up", m.sidePanel.Index())
	}
}

// TestHandleMouse_WheelDownOverSidePanel_FocusesAndMovesCursorDown is the
// wheel-down counterpart.
func TestHandleMouse_WheelDownOverSidePanel_FocusesAndMovesCursorDown(t *testing.T) {
	m := resizedModel()
	m.sidePanel.SetItems([]list.Item{
		planItem{index: 0, action: model.SyncAction{Game: "Mario"}},
		planItem{index: 1, action: model.SyncAction{Game: "Zelda"}},
	})
	overSidePanelX := m.sidePanelStartX() + 1

	updated, _ := m.Update(tea.MouseMsg{X: overSidePanelX, Y: 5, Button: tea.MouseButtonWheelDown})
	m = updated.(Model)

	if m.focus != focusSidePanel {
		t.Fatalf("focus = %v, want focusSidePanel", m.focus)
	}
	if m.sidePanel.Index() != 1 {
		t.Fatalf("side panel cursor = %d, want 1 after wheel down", m.sidePanel.Index())
	}
}

// TestHandleMouse_NonPressAction_IsANoOp covers handleMouse's own
// "msg.Action != tea.MouseActionPress" early return.
func TestHandleMouse_NonPressAction_IsANoOp(t *testing.T) {
	m := resizedModel()
	overSidePanelX := m.sidePanelStartX() + 1

	updated, cmd := m.Update(tea.MouseMsg{X: overSidePanelX, Y: 5, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("expected no command")
	}
	if m.focus != focusInput {
		t.Fatalf("focus = %v, want focusInput (a release must not change focus)", m.focus)
	}
}

// TestHandleMouse_PressOverSidePanel_FocusesSidePanel covers handleMouse's
// click-on-side-panel branch.
func TestHandleMouse_PressOverSidePanel_FocusesSidePanel(t *testing.T) {
	m := resizedModel()
	overSidePanelX := m.sidePanelStartX() + 1

	updated, _ := m.Update(tea.MouseMsg{X: overSidePanelX, Y: 5, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m = updated.(Model)

	if m.focus != focusSidePanel {
		t.Fatalf("focus = %v, want focusSidePanel", m.focus)
	}
}

// TestHandleMouse_PressOverTranscript_WhileSidePanelFocused_ReturnsFocus
// covers handleMouse's click-elsewhere-while-side-panel-focused branch.
func TestHandleMouse_PressOverTranscript_WhileSidePanelFocused_ReturnsFocus(t *testing.T) {
	m := resizedModel().focusSidePanelPane()

	updated, _ := m.Update(tea.MouseMsg{X: 5, Y: 5, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m = updated.(Model)

	if m.focus != focusInput {
		t.Fatalf("focus = %v, want focusInput", m.focus)
	}
	if !m.input.Focused() {
		t.Fatal("expected the input to be re-focused")
	}
}

// TestHandleMouse_PressOverTranscript_WhileInputAlreadyFocused_IsANoOp
// covers handleMouse's final fallback return.
func TestHandleMouse_PressOverTranscript_WhileInputAlreadyFocused_IsANoOp(t *testing.T) {
	m := resizedModel()

	updated, cmd := m.Update(tea.MouseMsg{X: 5, Y: 5, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("expected no command")
	}
	if m.focus != focusInput {
		t.Fatalf("focus = %v, want focusInput", m.focus)
	}
}

// TestWrapLineToWidth_MultipleWordsWrapAcrossSeveralLines covers
// wrapLineToWidth's flush helper re-scanning for a later space across
// several wraps (CJK-only test cases never exercise this, since they have
// no spaces at all to find).
func TestWrapLineToWidth_MultipleWordsWrapAcrossSeveralLines(t *testing.T) {
	line := "alpha beta gamma delta epsilon zeta eta theta"
	got := wrapLineToWidth(line, 12)

	if len(got) < 3 {
		t.Fatalf("got %d wrapped line(s), want several: %v", len(got), got)
	}
	for i, l := range got {
		if len(l) > 12 {
			t.Errorf("line %d = %q, width %d exceeds 12", i, l, len(l))
		}
	}
	if rejoined := strings.Join(got, " "); rejoined != line {
		t.Fatalf("rejoined wrapped lines = %q, want original %q", rejoined, line)
	}
}
