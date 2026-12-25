package gui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

// isolateSessionLogDir points defaultSessionLogDir() at a fresh, empty temp
// dir (via XDG_DATA_HOME), the same env-var seam
// session_log_reader_test.go's TestDefaultSessionLogDir_XDGDataHomeOverride
// exercises directly — used here so newLogsScreen's three branches
// (load-error / empty / non-empty) are deterministic, unlike reading
// whatever the real machine's XDG_DATA_HOME/HOME happens to contain.
func isolateSessionLogDir(t *testing.T) (logDir string) {
	t.Helper()
	xdg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdg)
	return filepath.Join(xdg, "arksync", "sync-log")
}

// fakeNavigator is defined once, in workspace_test.go (the Task 2/3/4
// convention called for each task to define its own byte-for-byte copy, but
// Task 2 landed first in this worktree and a second declaration in the same
// package would be a compile error — fakeNavigator redeclared in this
// block — so this file reuses that one instead of duplicating it).

func TestNewLogsScreen_ShowsEmptyStateWithNoSessions(t *testing.T) {
	test.NewApp()
	isolateSessionLogDir(t) // dir doesn't exist yet -> readSessionLogs returns (nil, nil)
	nav := &fakeNavigator{win: test.NewWindow(nil)}
	content := newLogsScreen(nav)
	if content == nil {
		t.Fatal("expected non-nil content")
	}
	label := findLabelWithText(content, "Ainda não há histórico de sincronizações.")
	if label == nil {
		t.Fatal("expected the empty-state label")
	}
}

// TestNewLogsScreen_ShowsLoadErrorMessage covers newLogsScreen's loadErr
// branch: with neither XDG_DATA_HOME nor HOME set, defaultSessionLogDir()
// itself fails (see session_log_reader_test.go's
// TestDefaultSessionLogDir_ErrorsWhenNeitherXDGNorHomeIsSet), and
// newLogsScreen must show that failure rather than panicking or silently
// treating it as "no sessions yet."
func TestNewLogsScreen_ShowsLoadErrorMessage(t *testing.T) {
	test.NewApp()
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "")
	nav := &fakeNavigator{win: test.NewWindow(nil)}

	content := newLogsScreen(nav)
	label := findLabelWithText(content, "Não foi possível carregar o histórico de sincronizações")
	if label == nil {
		t.Fatal("expected a load-error label")
	}
}

// TestNewLogsScreen_ShowsSessionListWhenLogsExist covers newLogsScreen's
// default (non-empty) branch, isolated from whatever the real machine's log
// dir happens to contain.
func TestNewLogsScreen_ShowsSessionListWhenLogsExist(t *testing.T) {
	test.NewApp()
	dir := isolateSessionLogDir(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	writeTestLog(t, dir, "20260101T000000.000000000Z.json", `{"kind":"executed","timestamp":"2026-01-01T00:00:00Z","summary":{"Succeeded":1,"Failed":0,"Skipped":0},"actions":[{"game":"Zelda","platform":"snes","status":"succeeded"}]}`)
	nav := &fakeNavigator{win: test.NewWindow(nil)}

	content := newLogsScreen(nav)
	var list *widget.List
	walkObjects(content, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.List); ok {
			list = l
		}
	})
	if list == nil {
		t.Fatal("expected a *widget.List of sessions")
	}
	if got := list.Length(); got != 1 {
		t.Fatalf("list.Length() = %d, want 1", got)
	}
}

// labelTexts collects every *widget.Label's text found by walking o and its
// children (see workspace_test.go's walkObjects).
func labelTexts(o fyne.CanvasObject) []string {
	var out []string
	walkObjects(o, func(c fyne.CanvasObject) {
		if l, ok := c.(*widget.Label); ok {
			out = append(out, l.Text)
		}
	})
	return out
}

func TestSessionSummaryBadgeKind(t *testing.T) {
	if got := sessionSummaryBadgeKind(sessionLogSummary{Failed: 0}); got != badgeSuccess {
		t.Fatalf("expected badgeSuccess when Failed == 0, got %v", got)
	}
	if got := sessionSummaryBadgeKind(sessionLogSummary{Failed: 1}); got != badgeError {
		t.Fatalf("expected badgeError when Failed > 0, got %v", got)
	}
}

func TestSessionLogRows_HeaderPlusOneRowPerAction(t *testing.T) {
	entry := sessionLogSummary{
		Timestamp: time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC),
		Succeeded: 0, Failed: 1, Skipped: 0,
		Actions: []sessionLogAction{{Game: "Metroid", Platform: "snes", Status: "failed", Err: "boom"}},
	}
	rows := sessionLogRows(entry)
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows (1 header + 1 action), got %d", len(rows))
	}

	var labels []string
	for _, r := range rows {
		labels = append(labels, labelTexts(r)...)
	}
	if len(labels) != 2 {
		t.Fatalf("expected 2 labels, got %d: %v", len(labels), labels)
	}
	if !strings.Contains(labels[0], "Jan 2, 2026 at 10:00 AM") {
		t.Fatalf("expected the header to use the plain-language timestamp format, got %q", labels[0])
	}
	if !strings.Contains(labels[1], "Metroid") || !strings.Contains(labels[1], "boom") {
		t.Fatalf("expected the action row to show the game and error, got %q", labels[1])
	}
}

func TestNewSessionLogList_OneItemPerSessionWithPerActionRows(t *testing.T) {
	test.NewApp()
	logs := []sessionLogSummary{
		{
			Timestamp: time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC),
			Failed:    1,
			Actions:   []sessionLogAction{{Game: "Metroid", Platform: "snes", Status: "failed", Err: "boom"}},
		},
		{
			Timestamp: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC),
			Succeeded: 2,
			Actions: []sessionLogAction{
				{Game: "Zelda", Platform: "snes", Status: "succeeded"},
				{Game: "Mario", Platform: "snes", Status: "succeeded"},
			},
		},
	}

	content := newSessionLogList(logs)
	list, ok := content.(*widget.List)
	if !ok {
		t.Fatalf("expected newSessionLogList to return a *widget.List, got %T", content)
	}
	if got := list.Length(); got != len(logs) {
		t.Fatalf("expected Length() %d, got %d", len(logs), got)
	}

	// Each session's item has a header row plus one row per action, even
	// though the number of actions differs between items — the list must
	// not collapse an item's content to a fixed/zero height per item.
	for id, entry := range logs {
		obj := list.CreateItem()
		list.UpdateItem(widget.ListItemID(id), obj)
		labels := labelTexts(obj)
		want := 1 + len(entry.Actions)
		if len(labels) != want {
			t.Fatalf("item %d: expected %d labels (header + actions), got %d: %v", id, want, len(labels), labels)
		}
	}
}
