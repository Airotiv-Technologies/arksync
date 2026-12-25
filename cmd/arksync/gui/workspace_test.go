package gui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"arksync/internal/model"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

// TestActionBadgeKind covers every branch of actionBadgeKind's spec
// (see its own doc comment): succeeded/failed look only at Status; an
// unresolved conflict and an in-flight download are distinguished by
// Decision/Conflict; anything else (e.g. a resolved-but-not-yet-executed
// upload) falls back to badgeConflict.
func TestActionBadgeKind(t *testing.T) {
	cases := []struct {
		name   string
		action model.SyncAction
		want   badgeKind
	}{
		{
			name:   "succeeded status wins regardless of decision",
			action: model.SyncAction{Status: model.ActionSucceeded, Decision: model.DecisionDownload},
			want:   badgeSuccess,
		},
		{
			name:   "failed status wins regardless of decision",
			action: model.SyncAction{Status: model.ActionFailed, Decision: model.DecisionUpload},
			want:   badgeError,
		},
		{
			name: "unresolved conflict",
			action: model.SyncAction{
				Decision: model.DecisionConflict,
				Conflict: &model.Conflict{Resolution: model.ResolutionPending},
			},
			want: badgeConflict,
		},
		{
			name:   "in-flight download",
			action: model.SyncAction{Decision: model.DecisionDownload},
			want:   badgeInfo,
		},
		{
			name:   "anything else falls back to badgeConflict",
			action: model.SyncAction{Decision: model.DecisionUpload},
			want:   badgeConflict,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := actionBadgeKind(c.action); got != c.want {
				t.Errorf("actionBadgeKind(%+v) = %v, want %v", c.action, got, c.want)
			}
		})
	}
}

// fakeNavigator is the Task 2/3/4 convention: each task defines its own
// byte-for-byte copy of this in its own test file (no shared non-test helper
// for three parallel agents to collide on).
type fakeNavigator struct {
	win                                    fyne.Window
	workspaceShown, configShown, logsShown bool
}

func (f *fakeNavigator) Window() fyne.Window { return f.win }
func (f *fakeNavigator) ShowWorkspace()      { f.workspaceShown = true }
func (f *fakeNavigator) ShowConfig()         { f.configShown = true }
func (f *fakeNavigator) ShowLogs()           { f.logsShown = true }

func TestNewWorkspaceScreen_ShowsSyncButton(t *testing.T) {
	test.NewApp()
	nav := &fakeNavigator{win: test.NewWindow(nil)}
	content := newWorkspaceScreen(nav, "dev", func() (string, error) { return "/mnt/card", nil }, false)
	if content == nil {
		t.Fatal("expected non-nil content")
	}

	found := false
	walkObjects(content, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == "Sincronizar" {
			found = true
		}
	})
	if !found {
		t.Fatal("expected a button labeled \"Sincronizar\"")
	}
}

// TestNewWorkspaceScreen_AutoStartTriggersSyncImmediately locks in the
// watch run --on-insert=gui fix: with autoStart true, the screen must start
// a sync the moment it's built, without waiting for a tap on "Sincronizar"
// — the same synchronous side effects (button disabled, status text set)
// startSync performs before it spawns the actual background sync goroutine.
// That goroutine is not under this test's control once it starts: whatever
// it reports back (success or failure) comes through fyne.Do, into the very
// same statusLabel/syncButton this test inspects. Letting it run free would
// make this test's outcome a genuine race against its own assertions — one
// a fast-failing detectCard reliably *wins*, overwriting that state before
// the test ever reads it. syncRunGate holds the goroutine back until this
// test has made its assertions; syncRunDone then lets it wait for that
// goroutine to actually finish before returning, rather than leaving it
// loose to race the next test over Fyne's process-global renderer/font
// caches (see workspace.go's own comments on both for the data race this
// avoids). detectCard errors so that, once released, the goroutine fails at
// syncController.Start's very first line — never reaching resolveConfig's
// real os.UserConfigDir()-based lookup, which could hit a real config file
// (and from there a real, possibly slow/unreachable RomM server) depending
// on what happens to be on the machine running this test.
func TestNewWorkspaceScreen_AutoStartTriggersSyncImmediately(t *testing.T) {
	test.NewApp()
	release := make(chan struct{})
	done := make(chan struct{})
	syncRunGate = func() { <-release }
	syncRunDone = func() { close(done) }
	t.Cleanup(func() {
		syncRunGate = func() {}
		syncRunDone = nil
	})

	nav := &fakeNavigator{win: test.NewWindow(nil)}
	noCard := func() (string, error) { return "", errors.New("no card for this test") }
	content := newWorkspaceScreen(nav, "dev", noCard, true)
	defer func() {
		close(release)
		<-done
	}()

	var syncButton *widget.Button
	var statusLabel *widget.Label
	walkObjects(content, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == "Sincronizar" {
			syncButton = b
		}
	})
	walkObjects(content, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok && strings.Contains(l.Text, "A sincronizar") {
			statusLabel = l
		}
	})
	if syncButton == nil {
		t.Fatal("expected a button labeled \"Sincronizar\"")
	}
	if !syncButton.Disabled() {
		t.Error("expected the sync button to already be disabled, since autoStart = true should have started a sync immediately")
	}
	if statusLabel == nil {
		t.Error("expected a status label reading \"A sincronizar...\" once autoStart kicked off a sync")
	}
}

func TestNewWorkspaceScreen_ShowsVerHistoricoButton(t *testing.T) {
	test.NewApp()
	nav := &fakeNavigator{win: test.NewWindow(nil)}
	content := newWorkspaceScreen(nav, "dev", func() (string, error) { return "/mnt/card", nil }, false)

	var historicoBtn *widget.Button
	walkObjects(content, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == "Ver histórico" {
			historicoBtn = b
		}
	})
	if historicoBtn == nil {
		t.Fatal("expected a button labeled \"Ver histórico\"")
	}
	historicoBtn.OnTapped()
	if !nav.logsShown {
		t.Fatal("expected tapping \"Ver histórico\" to call nav.ShowLogs()")
	}
}

func TestNewWorkspaceScreen_ShowsCardStatusFromDetectCard(t *testing.T) {
	test.NewApp()
	nav := &fakeNavigator{win: test.NewWindow(nil)}
	called := 0
	detect := func() (string, error) { called++; return "/mnt/card", nil }
	content := newWorkspaceScreen(nav, "dev", detect, false)

	foundCardPath := false
	walkObjects(content, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok && strings.Contains(l.Text, "/mnt/card") {
			foundCardPath = true
		}
	})
	if called != 1 {
		t.Fatalf("expected detectCard to be called exactly once at construction, got %d", called)
	}
	if !foundCardPath {
		t.Fatal("expected a label showing the detected card path")
	}
}

// walkObjects recurses through o and everything contained in it (a
// *fyne.Container's children, or — the common case for widgets — the
// renderer's Objects()), calling fn on each node. fyne/test's own
// widget.Walk-equivalent isn't publicly exported in this version, so this
// minimal recursive walk (traversal left to the implementer, per the brief)
// is enough to find labeled buttons/labels in workspace.go's layout.
func walkObjects(o fyne.CanvasObject, fn func(fyne.CanvasObject)) {
	if o == nil {
		return
	}
	fn(o)
	switch v := o.(type) {
	case *fyne.Container:
		for _, c := range v.Objects {
			walkObjects(c, fn)
		}
	case fyne.Widget:
		for _, c := range v.CreateRenderer().Objects() {
			walkObjects(c, fn)
		}
	}
}

func TestNewWorkspaceScreen_RescanButtonRefreshesCardStatus(t *testing.T) {
	test.NewApp()
	nav := &fakeNavigator{win: test.NewWindow(nil)}
	called := 0
	detect := func() (string, error) { called++; return "/mnt/card", nil }
	content := newWorkspaceScreen(nav, "dev", detect, false)

	var rescanBtn *widget.Button
	walkObjects(content, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == "Verificar novamente" {
			rescanBtn = b
		}
	})
	if rescanBtn == nil {
		t.Fatal("expected a button labeled \"Verificar novamente\"")
	}
	if called != 1 {
		t.Fatalf("expected detectCard called once at construction, got %d", called)
	}
	rescanBtn.OnTapped()
	if called != 2 {
		t.Fatalf("expected tapping \"Verificar novamente\" to call detectCard again, got %d calls", called)
	}
}

func TestNewWorkspaceScreen_SettingsButtonCallsShowConfig(t *testing.T) {
	test.NewApp()
	nav := &fakeNavigator{win: test.NewWindow(nil)}
	content := newWorkspaceScreen(nav, "dev", func() (string, error) { return "/mnt/card", nil }, false)

	var settingsBtn *widget.Button
	walkObjects(content, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == "Configuração" {
			settingsBtn = b
		}
	})
	if settingsBtn == nil {
		t.Fatal("expected a button labeled \"Configuração\"")
	}
	settingsBtn.OnTapped()
	if !nav.configShown {
		t.Fatal("expected tapping \"Configuração\" to call nav.ShowConfig()")
	}
}

// findPlanList walks content for the single *widget.List the workspace
// screen's "Registo de execução" card holds.
func findPlanList(content fyne.CanvasObject) *widget.List {
	var list *widget.List
	walkObjects(content, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.List); ok {
			list = l
		}
	})
	return list
}

// waitForSyncRun arranges for the test to be able to block, via the
// returned function, until the next startSync-spawned goroutine's
// controller.Start call has fully returned — using syncRunDone, the exact
// completion hook workspace.go's own doc comments describe (see
// syncRunGate/syncRunDone) and TestNewWorkspaceScreen_AutoStartTriggersSyncImmediately
// already relies on. syncRunGate is left at its production no-op default
// (these tests don't need to hold the goroutine back before it starts,
// only to know when it's done).
func waitForSyncRun(t *testing.T) (wait func()) {
	t.Helper()
	done := make(chan struct{})
	syncRunGate = func() {}
	syncRunDone = func() { close(done) }
	t.Cleanup(func() {
		syncRunGate = func() {}
		syncRunDone = nil
	})
	return func() {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for the background sync run to finish")
		}
	}
}

// TestNewWorkspaceScreen_FullSyncRunUpdatesActionsListAndStatus drives a
// full, successful sync through newWorkspaceScreen's own startSync (via
// workspaceEngineBuilder, the test-only seam added alongside
// syncRunGate/syncRunDone — see its doc comment), exercising
// OnPlanBuilt/OnProgress/OnDone end to end: the plan snapshot lands in the
// screen's own `actions` slice, the execution-log list's CreateItem/
// UpdateItem render that snapshot, and the status label reflects the
// successful outcome.
func TestNewWorkspaceScreen_FullSyncRunUpdatesActionsListAndStatus(t *testing.T) {
	test.NewApp()
	nav := &fakeNavigator{win: test.NewWindow(nil)}

	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Zelda", Platform: "snes"}}}
	fe := &fakeEngine{plan: plan, result: &syncengine.ExecuteResult{Succeeded: 1}}
	workspaceEngineBuilder = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	t.Cleanup(func() { workspaceEngineBuilder = nil })
	wait := waitForSyncRun(t)

	content := newWorkspaceScreen(nav, "dev", func() (string, error) { return "/mnt/card", nil }, true)
	wait()

	var statusLabel *widget.Label
	var syncButton *widget.Button
	walkObjects(content, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok && strings.Contains(l.Text, "sincronizad") {
			statusLabel = l
		}
		if b, ok := o.(*widget.Button); ok && b.Text == "Sincronizar" {
			syncButton = b
		}
	})
	if statusLabel == nil {
		t.Fatal("expected a status label reporting the sync summary")
	}
	if statusLabel.Importance != widget.SuccessImportance {
		t.Errorf("statusLabel.Importance = %v, want SuccessImportance", statusLabel.Importance)
	}
	if syncButton == nil || syncButton.Disabled() {
		t.Fatal("expected the sync button re-enabled once the run finished")
	}

	list := findPlanList(content)
	if list == nil {
		t.Fatal("expected to find the execution-log widget.List")
	}
	if got := list.Length(); got != 1 {
		t.Fatalf("list.Length() = %d, want 1", got)
	}
	row := list.CreateItem()
	list.UpdateItem(0, row)
	var platformLabel, gameLabel, statusText *widget.Label
	var dot *canvas.Circle
	left := row.(*fyne.Container).Objects[0].(*fyne.Container)
	platformLabel = left.Objects[0].(*widget.Label)
	gameLabel = left.Objects[1].(*widget.Label)
	right := row.(*fyne.Container).Objects[1].(*fyne.Container)
	dotWrap := right.Objects[0].(*fyne.Container)
	dot = dotWrap.Objects[0].(*canvas.Circle)
	statusText = right.Objects[1].(*widget.Label)

	if platformLabel.Text != "snes" || gameLabel.Text != "Zelda" {
		t.Fatalf("row labels = (%q, %q), want (%q, %q)", platformLabel.Text, gameLabel.Text, "snes", "Zelda")
	}
	if statusText.Text != "sincronizado" {
		t.Fatalf("row status text = %q, want %q", statusText.Text, "sincronizado")
	}
	if dot.FillColor != badgeColor(badgeSuccess) {
		t.Fatalf("row dot color = %v, want badgeSuccess's color", dot.FillColor)
	}
}

// TestNewWorkspaceScreen_SyncWithFailuresShowsDangerStatus covers OnDone's
// r.Failed > 0 branch, the one case
// TestNewWorkspaceScreen_FullSyncRunUpdatesActionsListAndStatus's all-succeeded
// run doesn't reach.
func TestNewWorkspaceScreen_SyncWithFailuresShowsDangerStatus(t *testing.T) {
	test.NewApp()
	nav := &fakeNavigator{win: test.NewWindow(nil)}

	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Metroid"}}}
	fe := &fakeEngine{plan: plan, result: &syncengine.ExecuteResult{Succeeded: 0, Failed: 1}}
	workspaceEngineBuilder = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	t.Cleanup(func() { workspaceEngineBuilder = nil })
	wait := waitForSyncRun(t)

	content := newWorkspaceScreen(nav, "dev", func() (string, error) { return "/mnt/card", nil }, true)
	wait()

	var statusLabel *widget.Label
	walkObjects(content, func(o fyne.CanvasObject) {
		if l, ok := o.(*widget.Label); ok && strings.Contains(l.Text, "com erro") {
			statusLabel = l
		}
	})
	if statusLabel == nil {
		t.Fatal("expected a status label mentioning the failure")
	}
	if statusLabel.Importance != widget.DangerImportance {
		t.Errorf("statusLabel.Importance = %v, want DangerImportance", statusLabel.Importance)
	}
}

// TestNewWorkspaceScreen_ConflictDialogResolvesConflict drives a sync whose
// plan has one unresolved conflict all the way through the real
// OnConflict -> showConflictDialog -> user taps a resolution button ->
// conflict.Apply -> ExecuteWithProgress flow: the conflict dialog is a real
// modal overlay on nav.Window()'s canvas (not part of the screen's own
// returned content), so it's found via win.Canvas().Overlays() rather than
// walkObjects(content, ...). fyne/test's driver runs fyne.Do synchronously
// (see thread.go/test/driver.go), so the background sync goroutine blocks,
// mid-Start, on resolveConflicts' channel receive until this test taps a
// button — exactly mirroring how a real user resolves a conflict.
//
// It waits on conflictDialogShown (closing a channel) rather than polling
// win.Canvas().Overlays() in a loop: a polling loop would read that canvas
// state from this (the test's) goroutine concurrently with the background
// sync goroutine's own write to it inside dialog.Show(), with no
// happens-before edge between the two — a genuine data race under `go test
// -race` even on a run where the two never actually collide. Closing
// conflictDialogShown's channel after Show() returns, and receiving from it
// here before touching the canvas at all, establishes that edge.
func TestNewWorkspaceScreen_ConflictDialogResolvesConflict(t *testing.T) {
	test.NewApp()
	win := test.NewWindow(nil)
	defer win.Close()
	nav := &fakeNavigator{win: win}

	plan := &model.SyncPlan{Actions: []model.SyncAction{{
		Decision: model.DecisionConflict, Game: "Metroid", Platform: "snes",
		Conflict: &model.Conflict{},
	}}}
	fe := &fakeEngine{plan: plan, result: &syncengine.ExecuteResult{Succeeded: 1}}
	workspaceEngineBuilder = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	t.Cleanup(func() { workspaceEngineBuilder = nil })
	wait := waitForSyncRun(t)

	shown := make(chan struct{})
	conflictDialogShown = func() { close(shown) }
	t.Cleanup(func() { conflictDialogShown = func() {} })

	content := newWorkspaceScreen(nav, "dev", func() (string, error) { return "/mnt/card", nil }, true)
	_ = content

	select {
	case <-shown:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the conflict dialog to be shown")
	}

	var resolveBtn *widget.Button
	top := win.Canvas().Overlays().Top()
	if top == nil {
		t.Fatal("expected a dialog overlay on the window's canvas")
	}
	walkObjects(top, func(o fyne.CanvasObject) {
		if b, ok := o.(*widget.Button); ok && b.Text == "Manter a versão deste dispositivo" {
			resolveBtn = b
		}
	})
	if resolveBtn == nil {
		t.Fatal("expected a conflict-resolution dialog with a \"Manter a versão deste dispositivo\" button to appear")
	}
	resolveBtn.OnTapped()
	wait()

	if plan.Actions[0].Decision != model.DecisionUpload {
		t.Fatalf("expected the conflict resolved to DecisionUpload (keep-local), got %v", plan.Actions[0].Decision)
	}
}
