package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func keyMsg(t tea.KeyType) tea.KeyMsg { return tea.KeyMsg{Type: t} }

func TestPrompt_EnterOnOption_ResolvesWithItsLabel(t *testing.T) {
	p := NewPrompt("Conflito em Pokémon Red — o que fazer?", []PromptOption{
		{Label: "keep-local", Description: "manter a versão local"},
		{Label: "keep-remote", Description: "manter a versão do servidor"},
		{Label: "skip", Description: "ignorar por agora"},
	}, false)

	resolved, value, _ := p.Update(keyMsg(tea.KeyEnter))
	if !resolved || value != "keep-local" {
		t.Fatalf("Update(Enter) on first option = resolved=%v value=%q, want true, %q", resolved, value, "keep-local")
	}
}

func TestPrompt_DownThenEnter_ResolvesWithSecondOption(t *testing.T) {
	p := NewPrompt("q", []PromptOption{{Label: "a"}, {Label: "b"}}, false)

	p.Update(keyMsg(tea.KeyDown))
	resolved, value, _ := p.Update(keyMsg(tea.KeyEnter))

	if !resolved || value != "b" {
		t.Fatalf("got resolved=%v value=%q, want true, %q", resolved, value, "b")
	}
}

func TestPrompt_Down_ClampsAtLastOption_WhenNoFreeText(t *testing.T) {
	p := NewPrompt("q", []PromptOption{{Label: "a"}, {Label: "b"}}, false)

	p.Update(keyMsg(tea.KeyDown))
	p.Update(keyMsg(tea.KeyDown))
	p.Update(keyMsg(tea.KeyDown))
	resolved, value, _ := p.Update(keyMsg(tea.KeyEnter))

	if !resolved || value != "b" {
		t.Fatalf("got resolved=%v value=%q, want true, %q (cursor should clamp at the last option)", resolved, value, "b")
	}
}

func TestPrompt_Up_ClampsAtFirstOption(t *testing.T) {
	p := NewPrompt("q", []PromptOption{{Label: "a"}, {Label: "b"}}, false)

	p.Update(keyMsg(tea.KeyUp))
	resolved, value, _ := p.Update(keyMsg(tea.KeyEnter))

	if !resolved || value != "a" {
		t.Fatalf("got resolved=%v value=%q, want true, %q", resolved, value, "a")
	}
}

// TestPrompt_FreeText_NoOptions_StartsTypingImmediately covers the bug this
// guards against: with no options, free text is the only possible answer,
// so typing must work right away. Requiring an Enter to "select" the lone
// free-text row first meant typing a letter immediately after the prompt
// appeared did nothing, which looked like the shell had frozen.
func TestPrompt_FreeText_NoOptions_StartsTypingImmediately(t *testing.T) {
	p := NewPrompt("URL do RomM?", nil, true)

	for _, r := range "https://romm.local" {
		p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	resolved, value, _ := p.Update(keyMsg(tea.KeyEnter))

	if !resolved || value != "https://romm.local" {
		t.Fatalf("got resolved=%v value=%q, want true, %q", resolved, value, "https://romm.local")
	}
}

// TestPrompt_FreeText_NoOptions_EmptyEnterResolvesEmpty documents the other
// side of starting in typing mode immediately: pressing Enter without
// typing anything submits an empty answer right away rather than merely
// "selecting" the free-text row — downstream validation (e.g.
// finishConfigInit's "URL não pode ser vazio") is what rejects it.
func TestPrompt_FreeText_NoOptions_EmptyEnterResolvesEmpty(t *testing.T) {
	p := NewPrompt("URL do RomM?", nil, true)

	resolved, value, _ := p.Update(keyMsg(tea.KeyEnter))
	if !resolved || value != "" {
		t.Fatalf("got resolved=%v value=%q, want true, \"\"", resolved, value)
	}
}

func TestPrompt_FreeText_Esc_CancelsBackToOptions_NotResolved(t *testing.T) {
	p := NewPrompt("q", []PromptOption{{Label: "a"}}, true)
	p.Update(keyMsg(tea.KeyDown))  // move to the free-text row
	p.Update(keyMsg(tea.KeyEnter)) // enter typing mode

	resolved, _, _ := p.Update(keyMsg(tea.KeyEsc))
	if resolved {
		t.Fatal("Esc while typing free text should cancel, not resolve")
	}

	// back in option-selection mode (still on the free-text row): moving
	// up to the real option and confirming it resolves normally.
	p.Update(keyMsg(tea.KeyUp))
	resolved, value, _ := p.Update(keyMsg(tea.KeyEnter))
	if !resolved || value != "a" {
		t.Fatalf("after Esc+Up, Update(Enter) = resolved=%v value=%q, want true, %q", resolved, value, "a")
	}
}

func TestPrompt_View_ShowsQuestionOptionsAndCursor(t *testing.T) {
	p := NewPrompt("Conflito em X — o que fazer?", []PromptOption{
		{Label: "keep-local", Description: "manter local"},
		{Label: "keep-remote", Description: "manter remoto"},
	}, false)
	p.Update(keyMsg(tea.KeyDown))

	view := p.View()
	if !strings.Contains(view, "Conflito em X") {
		t.Fatalf("view missing question: %q", view)
	}
	if !strings.Contains(view, "> keep-remote") {
		t.Fatalf("view missing selected-cursor marker on keep-remote: %q", view)
	}
	if !strings.Contains(view, "keep-local") {
		t.Fatalf("view missing first option: %q", view)
	}
}

func TestNewSecretPrompt_View_MasksTypedCharacters(t *testing.T) {
	p := NewSecretPrompt("Client API Token?")

	for _, r := range "sekret-token" {
		p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}

	view := p.View()
	if strings.Contains(view, "sekret-token") {
		t.Fatalf("secret prompt view leaked the typed token in cleartext: %q", view)
	}
	if !strings.Contains(view, "••••••••••••") {
		t.Fatalf("secret prompt view did not render the masked token: %q", view)
	}
}

// TestPrompt_LastRow_NoOptionsNoFreeText_IsZero covers lastRow's own
// "no options at all" branch, distinct from NewPrompt's no-options
// AllowFreeText case (which starts typingFree immediately and never reaches
// lastRow's option-navigation code at all).
func TestPrompt_LastRow_NoOptionsNoFreeText_IsZero(t *testing.T) {
	p := NewPrompt("q", nil, false)
	if got := p.lastRow(); got != 0 {
		t.Fatalf("lastRow() = %d, want 0", got)
	}
}

// TestPrompt_View_FreeTextRow_WhileTyping_ShowsInput covers View's
// AllowFreeText branch with real Options present, while typingFree is
// active — distinct from the no-Options free-text case already covered by
// TestPrompt_FreeText_NoOptions_StartsTypingImmediately's View behavior.
func TestPrompt_View_FreeTextRow_WhileTyping_ShowsInput(t *testing.T) {
	p := NewPrompt("q", []PromptOption{{Label: "a"}}, true)
	p.Update(keyMsg(tea.KeyDown))  // move to the free-text row
	p.Update(keyMsg(tea.KeyEnter)) // enter typing mode
	for _, r := range "hello" {
		p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}

	view := p.View()
	if !strings.Contains(view, "hello") {
		t.Fatalf("view = %q, want the typed free text shown", view)
	}
}

func TestNewSecretPrompt_ResolvesWithRealValue_DespiteMaskedDisplay(t *testing.T) {
	p := NewSecretPrompt("Client API Token?")

	for _, r := range "sekret-token" {
		p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	resolved, value, _ := p.Update(keyMsg(tea.KeyEnter))

	if !resolved || value != "sekret-token" {
		t.Fatalf("got resolved=%v value=%q, want true, %q", resolved, value, "sekret-token")
	}
}
