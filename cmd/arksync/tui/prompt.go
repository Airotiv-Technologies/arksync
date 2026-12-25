package tui

import (
	"strings"

	"arksync/internal/i18n"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// PromptOption is one selectable choice in a Prompt.
type PromptOption struct {
	Label       string
	Description string
}

// Prompt is a single interactive question the TUI can ask the user — the
// mechanism SHE01.4 uses for anything today's plain CLI gets via a
// stdin-blocking prompt (config init's RomM URL/token, a sync conflict's
// keep-local/keep-remote/skip). Modeled explicitly on Claude Code's own
// question UI, per the user's brainstorming note: a question, arrow-
// navigable numbered options, and — when AllowFreeText is set — a trailing
// "type something" row for answers that aren't one of a fixed set of
// choices.
//
// Prompt is deliberately not a tea.Model: it's a plain helper the parent
// Model's Update routes key events into while a prompt is active, which
// keeps it trivially unit-testable without a running program.
type Prompt struct {
	Question      string
	Options       []PromptOption
	AllowFreeText bool

	// MultiSelect turns this Prompt into a checkbox-style multi-select
	// (MAR01.3): Space toggles the row under the cursor, Enter resolves with
	// whatever's currently checked (comma-joined, in Options order — Update
	// refuses to resolve an empty selection). Row 0 is a synthetic "Todos"
	// (select/deselect all) toggle, not one of Options. AllowFreeText has no
	// meaning when this is set and must be left false — see NewMultiPrompt.
	MultiSelect bool

	cursor     int
	typingFree bool
	freeText   textinput.Model

	// selected tracks MultiSelect's per-option checked state, indexed the
	// same as Options. Left nil (and never consulted) unless MultiSelect is
	// set — see NewMultiPrompt.
	selected []bool
}

// NewPrompt builds a Prompt ready to receive key events via Update. When
// there are no options — config init's URL/token prompts, config
// set-token's — free text is the only possible answer, so typing starts
// immediately instead of requiring an Enter to "select" the lone free-text
// row first. Without this, typing a letter right after the prompt appears
// does nothing (Update ignores keys other than Up/Down/Enter until typingFree
// is set), which looks like the shell has frozen.
func NewPrompt(question string, options []PromptOption, allowFreeText bool) *Prompt {
	ft := textinput.New()
	ft.Placeholder = i18n.T().PromptFreeTextPlaceholder
	p := &Prompt{
		Question:      question,
		Options:       options,
		AllowFreeText: allowFreeText,
		freeText:      ft,
	}
	if len(options) == 0 && allowFreeText {
		p.typingFree = true
		p.freeText.Focus()
	}
	return p
}

// NewMultiPrompt builds a checkbox-style multi-select Prompt (MAR01.3): used
// wherever the TUI needs more than one answer out of a fixed list at once —
// e.g. "which of this card's RomM accounts own it?" — instead of NewPrompt's
// single pick. "Todos" (row 0) toggles every option on/off together; Space
// toggles the option under the cursor; Enter resolves with whatever's
// currently checked, comma-joined in Options order. Update refuses to
// resolve an empty selection, so Enter is a no-op until at least one option
// is checked — there is no free-text row and no way to "cancel" short of the
// parent Model's own prompt-cancellation handling, same as NewPrompt.
func NewMultiPrompt(question string, options []PromptOption) *Prompt {
	return &Prompt{
		Question:    question,
		Options:     options,
		MultiSelect: true,
		selected:    make([]bool, len(options)),
	}
}

// NewSecretPrompt builds a free-text-only Prompt whose input is masked as
// it's typed (textinput.EchoPassword), for anything that collects a secret
// — e.g. a RomM Client API Token. Plain NewPrompt echoes keystrokes in
// cleartext, which is fine for non-secret answers but shoulder-surfs and
// leaks into terminal scrollback/screen recordings for a token (SEC01
// finding #1).
func NewSecretPrompt(question string) *Prompt {
	p := NewPrompt(question, nil, true)
	p.freeText.EchoMode = textinput.EchoPassword
	p.freeText.EchoCharacter = '•'
	return p
}

// freeTextRow is the cursor position representing the "type something" row,
// one past the last real option.
func (p *Prompt) freeTextRow() int {
	return len(p.Options)
}

func (p *Prompt) lastRow() int {
	if p.AllowFreeText {
		return p.freeTextRow()
	}
	if len(p.Options) == 0 {
		return 0
	}
	return len(p.Options) - 1
}

// Update feeds one key event to the prompt. resolved reports whether the
// prompt now has a final answer (in value); cmd is textinput's own command
// (cursor blink) while the free-text row is active.
func (p *Prompt) Update(msg tea.KeyMsg) (resolved bool, value string, cmd tea.Cmd) {
	if p.MultiSelect {
		return p.updateMultiSelect(msg)
	}
	if p.typingFree {
		switch msg.Type {
		case tea.KeyEnter:
			return true, strings.TrimSpace(p.freeText.Value()), nil
		case tea.KeyEsc:
			// Esc only backs out to the option list when there is one to
			// back out to; with no options, there's nowhere to go, so this
			// falls through to the text input like any other key it ignores.
			if len(p.Options) > 0 {
				p.typingFree = false
				return false, "", nil
			}
		}
		p.freeText, cmd = p.freeText.Update(msg)
		return false, "", cmd
	}

	switch msg.Type {
	case tea.KeyUp:
		if p.cursor > 0 {
			p.cursor--
		}
	case tea.KeyDown:
		if p.cursor < p.lastRow() {
			p.cursor++
		}
	case tea.KeyEnter:
		if p.AllowFreeText && p.cursor == p.freeTextRow() {
			p.typingFree = true
			p.freeText.Focus()
			return false, "", textinput.Blink
		}
		if p.cursor < len(p.Options) {
			return true, p.Options[p.cursor].Label, nil
		}
	}
	return false, "", nil
}

// multiSelectLastRow is updateMultiSelect's bottom navigable row: row 0 is
// the synthetic "Todos" toggle, rows 1..len(Options) are the real options.
func (p *Prompt) multiSelectLastRow() int {
	return len(p.Options)
}

// updateMultiSelect is Update's MultiSelect-mode implementation — see
// NewMultiPrompt's doc comment for the full key behavior.
func (p *Prompt) updateMultiSelect(msg tea.KeyMsg) (resolved bool, value string, cmd tea.Cmd) {
	switch msg.Type {
	case tea.KeyUp:
		if p.cursor > 0 {
			p.cursor--
		}
	case tea.KeyDown:
		if p.cursor < p.multiSelectLastRow() {
			p.cursor++
		}
	case tea.KeySpace:
		p.toggleMultiSelectRow(p.cursor)
	case tea.KeyEnter:
		if !p.anySelected() {
			return false, "", nil
		}
		return true, p.selectedLabels(), nil
	}
	return false, "", nil
}

// toggleMultiSelectRow flips row's checked state: row 0 ("Todos") sets every
// option to the opposite of "currently all selected" (so it acts as a
// select-all/deselect-all toggle rather than only ever selecting), any other
// row toggles just that one option.
func (p *Prompt) toggleMultiSelectRow(row int) {
	if row == 0 {
		next := !p.allSelected()
		for i := range p.selected {
			p.selected[i] = next
		}
		return
	}
	idx := row - 1
	if idx >= 0 && idx < len(p.selected) {
		p.selected[idx] = !p.selected[idx]
	}
}

func (p *Prompt) allSelected() bool {
	if len(p.selected) == 0 {
		return false
	}
	for _, s := range p.selected {
		if !s {
			return false
		}
	}
	return true
}

func (p *Prompt) anySelected() bool {
	for _, s := range p.selected {
		if s {
			return true
		}
	}
	return false
}

// selectedLabels joins every currently-checked option's Label, in Options
// order, with a comma — MultiSelect's resolved value; callers split it back
// apart (e.g. via strings.Split) to get the chosen usernames.
func (p *Prompt) selectedLabels() string {
	var labels []string
	for i, s := range p.selected {
		if s {
			labels = append(labels, p.Options[i].Label)
		}
	}
	return strings.Join(labels, ",")
}

// checkboxMarker renders MultiSelect's per-row "[x] "/"[ ] " prefix.
func checkboxMarker(checked bool) string {
	if checked {
		return "[x] "
	}
	return "[ ] "
}

// viewMultiSelect is View's MultiSelect-mode implementation.
func (p *Prompt) viewMultiSelect() string {
	t := i18n.T()
	var b strings.Builder
	b.WriteString(p.Question)
	b.WriteString("\n")

	b.WriteString(p.rowMarker(0))
	b.WriteString(checkboxMarker(p.allSelected()))
	b.WriteString(t.PromptMultiSelectAll)
	b.WriteString("\n")

	for i, opt := range p.Options {
		row := i + 1
		b.WriteString(p.rowMarker(row))
		b.WriteString(checkboxMarker(p.selected[i]))
		b.WriteString(opt.Label)
		if opt.Description != "" {
			b.WriteString(" - ")
			b.WriteString(opt.Description)
		}
		b.WriteString("\n")
	}
	b.WriteString(t.PromptMultiSelectHint)
	b.WriteString("\n")
	return b.String()
}

// View renders the prompt: the question, each option with a "> " marker on
// the selected row, and the free-text row/input when enabled.
func (p *Prompt) View() string {
	if p.MultiSelect {
		return p.viewMultiSelect()
	}

	var b strings.Builder
	b.WriteString(p.Question)
	b.WriteString("\n")

	for i, opt := range p.Options {
		b.WriteString(p.rowMarker(i))
		b.WriteString(opt.Label)
		if opt.Description != "" {
			b.WriteString(" - ")
			b.WriteString(opt.Description)
		}
		b.WriteString("\n")
	}

	if p.AllowFreeText {
		if len(p.Options) == 0 {
			// Nothing else to pick from, so there's no "Escrever outra
			// coisa..." choice to label — just the input, right under the
			// question. freeText.View() already renders its own "> " prompt.
			b.WriteString(p.freeText.View() + "\n")
			return b.String()
		}
		b.WriteString(p.rowMarker(p.freeTextRow()))
		b.WriteString(i18n.T().PromptFreeTextOptionLabel)
		if p.typingFree {
			b.WriteString("\n  " + p.freeText.View())
		}
		b.WriteString("\n")
	}

	return b.String()
}

func (p *Prompt) rowMarker(row int) string {
	if !p.typingFree && row == p.cursor {
		return "> "
	}
	return "  "
}
