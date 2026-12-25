// Package tui implements SHE01, arksync's interactive terminal shell: a
// transcript pane, a "changes" side panel for sync plans/conflicts, and a
// command input with autocomplete and history. It is a frontend only — all
// actual work still goes through the same internal/ packages the plain CLI
// (cmd/arksync's other files) already uses.
package tui

import (
	"strings"

	"arksync/internal/rommclient"
	"arksync/internal/watcher"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// sidePanelWidth is fixed rather than proportional: the "changes" list shows
// short per-save action lines (game name + action), which don't benefit
// from extra width the way the transcript's log lines do.
const sidePanelWidth = 32

// dividerWidth is the vertical "│" column separating the transcript from the
// side panel: without it, a wrapped transcript line that exactly fills its
// column runs straight into the side panel's own text on that row with no
// visual break between them.
const dividerWidth = 1

// dividerStyle colors every divider line the same muted gray the input's own
// placeholder text already uses, so they read as one consistent "quiet UI
// chrome" shade rather than introducing a new color.
var dividerStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))

// verticalDivider renders a "│"-per-row column of the given height, for the
// gap between the transcript and the side panel.
func verticalDivider(height int) string {
	if height < 1 {
		return ""
	}
	line := dividerStyle.Render("│")
	lines := make([]string, height)
	for i := range lines {
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// horizontalDivider renders a single "─"-filled row the given width, for the
// gap between the transcript/side panel and the input below them.
func horizontalDivider(width int) string {
	if width < 1 {
		return ""
	}
	return dividerStyle.Render(strings.Repeat("─", width))
}

// inputHeight is the input line's fixed height (border included); the
// transcript and side panel share whatever vertical space is left over.
const inputHeight = 3

// paneFocus tracks which pane — the command input or the side panel —
// currently owns Up/Down/Enter/typing. The zero value (focusInput) is the
// shell's normal state; moving focus to the side panel is how browsing it
// with arrow keys outside of SHE01.4's conflict-review special case, and
// clicking into it, are both implemented.
type paneFocus int

const (
	focusInput paneFocus = iota
	focusSidePanel
)

// Model is the root Bubble Tea model for SHE01's shell: SHE01.2's layout
// skeleton, SHE01.3's command dispatch/autocomplete/history, and SHE01.4's
// sync integration (plan + conflict resolution in the side panel, live
// per-action progress in the transcript — see sync.go).
type Model struct {
	transcript viewport.Model
	// transcriptContent is the transcript's full accumulated text;
	// transcript.View() only renders what currently fits on screen, so this
	// is the source of truth passed to transcript.SetContent on every
	// change (SHE01.3 appends command output here too, not just submitted
	// input lines).
	transcriptContent string

	sidePanel list.Model
	input     textinput.Model

	// history is the ↑/↓-navigable command history (SHE01.3). New starts it
	// empty; whatever wires up the real tea.Program is responsible for
	// seeding it from loadHistoryFile and persisting it with
	// saveHistoryFile on exit — this package stays free of disk I/O.
	history *history

	// suggestions holds matchCommands' current result for the input's
	// value, recomputed after every keystroke so View can render it as an
	// autocomplete dropdown.
	suggestions []string

	// prompt is the active interactive question (SHE01.4), if any — e.g.
	// one step of `config init`, or a sync conflict. While it's set, key
	// events route to it instead of the normal input/dispatch flow.
	prompt     *Prompt
	promptDone promptContinuation

	// version is reported by the "version" command; injected by main.go at
	// construction via WithVersion (defaults to "dev", same default the
	// plain CLI's own version var uses before a release build's -ldflags
	// override it).
	version string

	// configPath overrides rommclient.DefaultConfigPath for "config
	// show"/"config init"/"config set-token" — empty means use the real
	// default. Tests set this directly to a temp path.
	configPath string

	// newClient overrides how config init/set-token's verification step
	// (verifyConnectionCmd) builds the client it tests the URL/token
	// against — nil means the real rommclient.NewClientFromConfig. Tests set
	// this directly to a fake, the same way they set configPath to a temp
	// file: same-package access, no exported hook needed, and it keeps
	// those tests from needing a real (or even fake-HTTPS) RomM server.
	newClient func(cfg *rommclient.Config) (configVerifier, error)

	// detectCard resolves the EASYROMS card's mount point for "sync" when no
	// card is already known — nil means card auto-detection isn't wired up
	// (Run sets this to cmd/arksync's own DetectCard; tests set it to a
	// fake). It mirrors cmd/arksync's own DetectCard, duplicated as a field
	// rather than imported because package main can't be imported by this
	// package — main.go injects its own DetectCard here instead.
	detectCard func() (string, error)

	// newEngine builds the syncEngine "sync" drives, given the loaded
	// config, resolved card path, and --device-name (empty unless the
	// command box's "sync" invocation gave one) — nil means the real
	// rommclient.NewClientFromConfig + syncengine.New. Tests set this
	// directly to a fake engine, the same seam newClient gives config
	// init/set-token.
	newEngine func(cfg *rommclient.Config, cardPath, deviceName string) (syncEngine, error)

	// installWatchService/uninstallWatchService back "watch install"/"watch
	// uninstall" (VIG01.4) — nil means the real
	// internal/watcher.Install/Uninstall against this machine's actual
	// systemd --user session. Tests set these to a fake the same way they
	// fake newClient/newEngine, so they never write a real unit file to
	// ~/.config/systemd/user or shell out to a real systemctl.
	installWatchService   func(execPath string, opts watcher.InstallOptions) (string, error)
	uninstallWatchService func() (string, error)

	// sync holds the in-progress "sync" command's state (nil when no sync
	// is running) — see sync.go.
	sync *syncFlow

	// multiUser holds MAR01.4's remaining per-user sync queue, if a card
	// marked (or just freshly multi-select-answered) for 2+ RomM accounts
	// is being synced — nil for every ordinary single-account run. See
	// sync.go's multiUserQueue/finishMultiUserStep.
	multiUser *multiUserQueue

	// initCmd is RunInitial's dispatch result, consumed exactly once by
	// Init (see RunInitial's doc comment).
	initCmd tea.Cmd

	// focus is which pane currently drives Up/Down/Enter/typing. Right
	// arrow (cursor at the input's end) or a click inside the side panel
	// moves it to focusSidePanel; Left/Esc, clicking elsewhere, or typing
	// again moves it back to focusInput.
	focus paneFocus

	width, height int
}

// promptContinuation runs once its Prompt resolves: m is the model with the
// prompt already cleared, answer is what the user picked/typed. It returns
// the model to continue with — appending output, starting the next prompt
// in a multi-step flow (config init's URL then token), etc. — plus a
// tea.Cmd for continuations that need to do I/O without blocking the UI
// loop (config init/set-token's connection verification).
type promptContinuation func(m Model, answer string) (Model, tea.Cmd)

// New builds an empty Model, ready for an initial tea.WindowSizeMsg to size
// its panes before anything is rendered on screen.
func New() Model {
	ti := textinput.New()
	ti.Placeholder = "sync, config show, devices, version..."
	ti.Focus()

	sp := list.New(nil, list.NewDefaultDelegate(), 0, 0)
	sp.Title = "Changes"
	// This panel is a passive display of sync plan/conflict actions (SHE01.4)
	// — Update never forwards key events to it, so list.Model's defaults
	// (a "q quit"/"? more" help footer, a redundant status-bar item count)
	// would just advertise keybindings that don't do anything here.
	sp.SetShowHelp(false)
	sp.SetShowStatusBar(false)

	vp := viewport.New(0, 0)
	// Mouse reporting is enabled in Run (tea.WithMouseCellMotion) so a wheel
	// scroll arrives here as a tea.MouseMsg instead of being translated into
	// an Up/Down key press — without MouseWheelEnabled, this viewport would
	// ignore that message and Up/Down would keep doing double duty as both
	// scroll and (in Model.Update) command-history navigation.
	vp.MouseWheelEnabled = true

	return Model{
		transcript: vp,
		sidePanel:  sp,
		input:      ti,
		history:    newHistory(nil),
		version:    "dev",
	}
}

// WithVersion overrides the version "version" reports — main.go calls this
// with its own version var when wiring up the real program.
func (m Model) WithVersion(v string) Model {
	m.version = v
	return m
}

// WithHistory seeds the shell's ↑/↓ command history from previously
// persisted entries (oldest first) — Run loads these from disk; this
// package otherwise stays free of its own file I/O side effects on Model.
func (m Model) WithHistory(entries []string) Model {
	m.history = newHistory(entries)
	return m
}

// WithDetectCard wires up "sync"'s EASYROMS card auto-detection — main.go
// calls this with cmd/arksync's own DetectCard when building the real
// program (see Model.detectCard's doc comment for why it's injected rather
// than imported).
func (m Model) WithDetectCard(detect func() (string, error)) Model {
	m.detectCard = detect
	return m
}

// HistoryEntries returns every command entered this session (plus whatever
// WithHistory seeded it with), oldest first — Run persists this back to
// disk when the program exits.
func (m Model) HistoryEntries() []string {
	return m.history.Entries()
}

// RunInitial runs line as if the user had typed it and pressed Enter right
// after the shell opened — how `arksync <command>` opens already running
// that command instead of a blank prompt. A blank line (bare `arksync`)
// does nothing. Any tea.Cmd the command produces (e.g. "sync" kicking off
// its background build) is stashed on the model and returned from Init,
// since tea.Program only ever collects commands through Init/Update, never
// from whatever built the initial model.
func (m Model) RunInitial(line string) Model {
	line = strings.TrimSpace(line)
	if line == "" {
		return m
	}
	m = m.appendOutput("> " + line)
	m.history.Add(line)
	var cmd tea.Cmd
	m, cmd = m.dispatch(line)
	m.initCmd = cmd
	return m
}

func (m Model) Init() tea.Cmd {
	if m.initCmd != nil {
		return tea.Batch(textinput.Blink, m.initCmd)
	}
	return textinput.Blink
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.resize(msg), nil

	case tea.KeyMsg:
		if m.prompt != nil {
			return m.updatePrompt(msg)
		}
		switch msg.Type {
		case tea.KeyCtrlC:
			return m, tea.Quit
		case tea.KeyEnter:
			// Focus on the side panel (explicitly, or implicitly via
			// SHE01.4's conflict review) means Enter acts on whatever's
			// highlighted there instead of submitting the input. An empty
			// input also tries this first — browsing the panel without ever
			// having moved focus onto it (e.g. right after a sync plan
			// lands) shouldn't require Right first. A non-empty input (e.g.
			// typing "keep-local-all") always takes priority.
			if m.sidePanelFocused() || strings.TrimSpace(m.input.Value()) == "" {
				if next, cmd, ok := m.tryResolveSelectedConflict(); ok {
					return next, cmd
				}
			}
			if m.focus == focusSidePanel {
				return m, nil
			}
			return m.submit()
		case tea.KeyUp:
			if m.sidePanelFocused() {
				m.sidePanel.CursorUp()
				return m, nil
			}
			return m.recallHistory(m.history.Prev), nil
		case tea.KeyDown:
			if m.sidePanelFocused() {
				m.sidePanel.CursorDown()
				return m, nil
			}
			return m.recallHistory(m.history.Next), nil
		case tea.KeyRight:
			// Only steals Right from the input when the cursor is already
			// at the end of its value — otherwise this is just the user
			// moving the cursor rightward through what they're typing.
			if m.focus == focusInput && len(m.sidePanel.Items()) > 0 &&
				m.input.Position() == len([]rune(m.input.Value())) {
				return m.focusSidePanelPane(), nil
			}
		case tea.KeyLeft, tea.KeyEsc:
			if m.focus == focusSidePanel {
				next, cmd := m.focusInputPane()
				return next, cmd
			}
		}

		// Any other key while the side panel is focused is the user typing
		// a command again — hand focus (and this keystroke) back to the
		// input instead of silently dropping it: textinput.Update ignores
		// everything, this key included, while blurred.
		var focusCmd tea.Cmd
		if m.focus == focusSidePanel {
			m, focusCmd = m.focusInputPane()
		}

		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.suggestions = matchCommands(m.input.Value(), knownCommands)
		return m, tea.Batch(focusCmd, cmd)

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case configVerifiedMsg:
		// Arrives once verifyConnectionCmd's background check finishes —
		// config init/set-token's onDone decides whether to persist the
		// config (success) or just report the error (failure, nothing
		// written).
		return msg.onDone(m, msg.cfg, msg.path, msg.err, msg.discovery), nil

	case accountTokenVerifiedMsg:
		// Arrives once verifyAccountTokenCmd's background check finishes —
		// "config users"'s add-a-token flow's own version of
		// configVerifiedMsg above.
		return msg.onDone(m, msg.cfg, msg.path, msg.username, msg.token, msg.me, msg.err), nil

	case usersRefreshedMsg:
		// Arrives once refreshUsersCmd's background ListUsers call finishes —
		// "config users refresh"'s own version of configVerifiedMsg above.
		return msg.onDone(m, msg.cfg, msg.path, msg.users, msg.err), nil

	case syncBuildMsg:
		return m.onSyncBuilt(msg)

	case syncProgressMsg:
		return m.onSyncProgress(msg)

	case syncDoneMsg:
		return m.onSyncDone(msg)

	case syncGamesProgressMsg:
		return m.onSyncGamesProgress(msg)

	case syncGamesDoneMsg:
		return m.onSyncGamesDone(msg)
	}

	// Anything else (e.g. the textinput cursor's own blink tick) still needs
	// to reach the input so it keeps animating, but must NOT touch
	// suggestions: recomputing them here from the input's current value on
	// every blink would silently resurrect the dropdown a moment after
	// recallHistory deliberately cleared it.
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

// startPrompt makes p the active prompt; done runs once it resolves. Any
// prompt already in progress is replaced (SHE01.4's multi-step flows call
// this again from inside the previous step's own continuation).
func (m Model) startPrompt(p *Prompt, done promptContinuation) Model {
	m.prompt = p
	m.promptDone = done
	return m
}

// updatePrompt routes one key event to the active prompt, resolving it
// (running its continuation and clearing it) when the prompt says it's
// done.
func (m Model) updatePrompt(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	resolved, answer, cmd := m.prompt.Update(msg)
	if !resolved {
		return m, cmd
	}

	done := m.promptDone
	m.prompt = nil
	m.promptDone = nil
	// A resolved prompt hands control back to the input when it was the
	// side panel that opened it (e.g. answering a conflict opened from a
	// side-panel-focused Enter) rather than leaving the side panel focused
	// with nothing left to browse. Gated on m.focus rather than called
	// unconditionally: for the overwhelmingly common case — the input was
	// already focused the whole time a conflict/config prompt ran — Focus()
	// would be a no-op refocus whose only effect is restarting the cursor
	// blink (textinput.Focus's return value), which is wasted work in the
	// real program and, worse, a command a bare-Update test harness can't
	// safely invoke: it blocks forever waiting on bubbles' cursor package's
	// own blink-coordination channel, which only a running tea.Program ever
	// feeds.
	var focusCmd tea.Cmd
	if m.focus == focusSidePanel {
		m, focusCmd = m.focusInputPane()
	}
	var doneCmd tea.Cmd
	if done != nil {
		m, doneCmd = done(m, answer)
	}
	return m, tea.Batch(focusCmd, doneCmd)
}

// appendOutput adds a line to the transcript — used both for the "> value"
// echo of a submitted command and for whatever that command's dispatch
// produces as output.
func (m Model) appendOutput(line string) Model {
	if m.transcriptContent != "" {
		m.transcriptContent += "\n"
	}
	m.transcriptContent += line
	m.transcript.SetContent(wrapToWidth(m.transcriptContent, m.transcript.Width))
	m.transcript.GotoBottom()
	return m
}

// clearTranscript wipes the transcript back to empty — the "clear" command's
// whole job, the TUI's equivalent of a terminal's clear/cls. Unlike
// appendOutput, it leaves nothing behind to scroll to.
func (m Model) clearTranscript() Model {
	m.transcriptContent = ""
	m.transcript.SetContent("")
	m.transcript.GotoTop()
	return m
}

// wrapToWidth word-wraps s to width columns. The viewport doesn't wrap its
// own content, and View() joins the transcript and side panel horizontally
// line by line — so a line longer than the transcript's own width (a long
// config error's file path, help text, ...) would otherwise run past the
// join boundary and visually corrupt the side panel on that row. width <= 0
// means the window hasn't been sized yet (e.g. in tests that skip the
// initial WindowSizeMsg); there's nothing to wrap to yet, so leave s as is.
//
// INT02.5: this used to delegate entirely to
// lipgloss.NewStyle().Width(width).Render(s). That is rune-width-aware in
// general (lipgloss.Width/ansi.StringWidth correctly count a CJK rune as 2
// columns, not 1 — verified empirically, see docs-work/TODO-CONTEXT.md's
// INT02 section), but its underlying word-wrapper
// (github.com/charmbracelet/x/cellbuf.Wrap) has a real off-by-one: fed a run
// of double-width runes with no spaces to break on (ordinary, unpunctuated
// Japanese prose has none), it can emit a line 1-2 columns *wider* than the
// requested limit, and lipgloss then pads every other wrapped line out to
// match that too-wide one — corrupting the whole block, not just one line
// (see TestWrapToWidth_JapaneseHelpText_FitsTranscriptWidth, which caught
// this against real translated catalog text). wrapToWidth now does its own
// wrapping, measuring each rune's real terminal width via go-runewidth
// (promoted from an indirect to a direct dependency for exactly this —
// see go.mod) rather than lipgloss's own word-wrapper, so a line's width
// can never exceed the budget: every rune is accounted for before it's
// appended, not after.
func wrapToWidth(s string, width int) string {
	if width <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, wrapLineToWidth(line, width)...)
	}
	return strings.Join(out, "\n")
}

// wrapLineToWidth wraps one line (no embedded "\n") to width display
// columns. It prefers breaking at the most recent space that still leaves a
// non-empty line (ordinary word-wrap, for the common case of English/Latin
// prose read today), falling back to a hard mid-character break when no
// space is available to break at — the only option for CJK text, which has
// none at all. Every rune's width is counted via go-runewidth.RuneWidth
// before it is appended, so no emitted line can ever exceed width (barring
// a single rune whose own width already exceeds it, which no wrapping
// algorithm can split further).
func wrapLineToWidth(line string, width int) []string {
	if runewidth.StringWidth(line) <= width {
		return []string{line}
	}

	var result []string
	var cur []rune
	curWidth := 0
	lastSpace := -1 // index into cur of the most recent ' ', or -1 if none yet

	flush := func(upTo int) {
		result = append(result, strings.TrimRight(string(cur[:upTo]), " "))
		rest := cur[upTo:]
		// Drop a single leading space the break itself consumed, so the next
		// line doesn't start with it.
		if len(rest) > 0 && rest[0] == ' ' {
			rest = rest[1:]
		}
		cur = append([]rune(nil), rest...)
		curWidth = runewidth.StringWidth(string(cur))
		lastSpace = -1
		for i, r := range cur {
			if r == ' ' {
				lastSpace = i
			}
		}
	}

	for _, r := range line {
		rw := runewidth.RuneWidth(r)
		if curWidth+rw > width && len(cur) > 0 {
			if lastSpace >= 0 {
				flush(lastSpace)
			} else {
				flush(len(cur))
			}
		}
		cur = append(cur, r)
		curWidth += rw
		if r == ' ' {
			lastSpace = len(cur) - 1
		}
	}
	if len(cur) > 0 {
		result = append(result, string(cur))
	}
	return result
}

// recallHistory applies a history.Prev/history.Next-shaped lookup to the
// input: a miss (ok == false, meaning "no history at all") leaves the input
// untouched instead of clobbering whatever the user was typing. Suggestions
// are cleared rather than recomputed — they're for filtering candidates
// while typing, so showing them while browsing history would just repeat
// the exact line already sitting in the input right above it.
func (m Model) recallHistory(lookup func() (string, bool)) Model {
	value, ok := lookup()
	if !ok {
		return m
	}
	m.input.SetValue(value)
	m.input.CursorEnd()
	m.suggestions = nil
	return m
}

// sidePanelFocused reports whether Up/Down/Enter should drive the side
// panel instead of history/submit: either focus was explicitly moved there
// (Right arrow or a click), or SHE01.4's conflict review implicitly claims
// it regardless of focus.
func (m Model) sidePanelFocused() bool {
	return m.focus == focusSidePanel || m.inConflictReview()
}

// focusSidePanelPane moves focus to the side panel, blurring the input so a
// stray keystroke doesn't land in it while it's not the one being driven.
func (m Model) focusSidePanelPane() Model {
	m.focus = focusSidePanel
	m.input.Blur()
	return m
}

// focusInputPane moves focus back to the input, re-focusing it — needed
// because textinput.Update ignores every message, including the very key
// that triggered this switch, while blurred.
func (m Model) focusInputPane() (Model, tea.Cmd) {
	m.focus = focusInput
	cmd := m.input.Focus()
	return m, cmd
}

// sidePanelStartX is the first terminal column the side panel occupies, per
// the transcript/divider/side-panel layout resize lays out — used to tell
// whether a mouse event landed on the side panel or the transcript.
func (m Model) sidePanelStartX() int {
	return m.transcript.Width + dividerWidth
}

// handleMouse routes a mouse event by where it landed: a wheel scroll over
// the side panel moves its selection (mirroring Up/Down since bubbles'
// list.Model has no mouse support of its own to delegate to) and focuses
// it, a wheel scroll elsewhere scrolls the transcript, and a plain click
// focuses whichever pane it landed in.
func (m Model) handleMouse(msg tea.MouseMsg) (Model, tea.Cmd) {
	overSidePanel := msg.X >= m.sidePanelStartX()

	switch msg.Button {
	case tea.MouseButtonWheelUp, tea.MouseButtonWheelDown:
		if !overSidePanel {
			var cmd tea.Cmd
			m.transcript, cmd = m.transcript.Update(msg)
			return m, cmd
		}
		m = m.focusSidePanelPane()
		if msg.Button == tea.MouseButtonWheelUp {
			m.sidePanel.CursorUp()
		} else {
			m.sidePanel.CursorDown()
		}
		return m, nil
	}

	if msg.Action != tea.MouseActionPress {
		return m, nil
	}
	if overSidePanel {
		return m.focusSidePanelPane(), nil
	}
	if m.focus == focusSidePanel {
		next, cmd := m.focusInputPane()
		return next, cmd
	}
	return m, nil
}

func (m Model) View() string {
	// transcript and sidePanel sit side by side (resize splits the width
	// between them for exactly this) — joining them vertically instead would
	// make the combined output roughly twice the terminal's height, pushing
	// the transcript (where every command's output goes) off the top of the
	// screen before the terminal ever draws it.
	divider := verticalDivider(m.transcript.Height)
	panes := lipgloss.JoinHorizontal(lipgloss.Top, m.transcript.View(), divider, m.sidePanel.View())
	view := panes + "\n" + horizontalDivider(m.width) + "\n"

	if m.prompt != nil {
		return view + m.prompt.View()
	}

	// This row is always emitted, blank when there are no suggestions,
	// rather than only appearing when m.suggestions is non-empty: inputHeight
	// (resize's paneHeight = height - inputHeight) already reserves divider +
	// this row + input as 3 fixed rows below the panes. Only adding the row
	// when suggestions exist made the input's own position depend on whether
	// they were showing — one line lower the moment autocomplete appeared —
	// instead of staying pinned to the last row with suggestions appearing
	// above it.
	view += strings.Join(m.suggestions, "  ") + "\n"
	return view + m.input.View()
}

func (m Model) resize(msg tea.WindowSizeMsg) Model {
	m.width, m.height = msg.Width, msg.Height

	transcriptWidth := m.width - sidePanelWidth - dividerWidth
	if transcriptWidth < 1 {
		transcriptWidth = 1
	}
	paneHeight := m.height - inputHeight
	if paneHeight < 1 {
		paneHeight = 1
	}

	m.transcript.Width = transcriptWidth
	m.transcript.Height = paneHeight
	m.transcript.SetContent(wrapToWidth(m.transcriptContent, transcriptWidth))
	m.sidePanel.SetSize(sidePanelWidth, paneHeight)
	m.input.Width = m.width

	return m
}

// submit handles Enter: a blank input does nothing; otherwise the command
// is echoed, added to history, and dispatched.
func (m Model) submit() (Model, tea.Cmd) {
	value := strings.TrimSpace(m.input.Value())
	if value == "" {
		return m, nil
	}

	m = m.appendOutput("> " + value)
	m.history.Add(value)
	m.input.SetValue("")
	m.suggestions = nil

	if value == "quit" || value == "q" {
		return m, tea.Quit
	}
	return m.dispatch(value)
}
