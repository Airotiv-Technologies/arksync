package tui

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"arksync/internal/cardmarker"
	"arksync/internal/model"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"

	tea "github.com/charmbracelet/bubbletea"
)

// fakeSyncEngine is sync.go's own seam for a fake engine — the same pattern
// dispatch_test.go's fakeConfigVerifier uses for the newClient seam: tests
// drive the plan/conflict/progress flow against canned data instead of a
// real RomM server or EASYROMS card.
type fakeSyncEngine struct {
	device          model.Device
	ensureDeviceErr error

	buildResult *syncengine.BuildResult
	buildErr    error

	executeErr error
	logPath    string

	// gamePlan/gamePlanErr/gameExecuteResult/gameExecuteErr are COR01.2's
	// games-sync counterpart, defaulting to an empty, successful no-op
	// (matching cmd/arksync's own fakeEngine default) so existing tests that
	// don't care about games sync at all don't need to set them.
	gamePlan          *syncengine.GameBuildResult
	gamePlanErr       error
	gameExecuteResult *syncengine.GameExecuteResult
	gameExecuteErr    error

	// executedPlan/executedGamePlan capture whatever ExecuteWithProgress/
	// ExecuteGames were actually called with, so -g/-s platform-filter tests
	// can assert on the (possibly reduced) Actions slice the TUI ended up
	// executing, not just the canned result counts above.
	executedPlan     *model.SyncPlan
	executedGamePlan *model.GamePlan
}

func (f *fakeSyncEngine) EnsureDevice(ctx context.Context) (model.Device, error) {
	return f.device, f.ensureDeviceErr
}

func (f *fakeSyncEngine) BuildPlan(ctx context.Context) (*syncengine.BuildResult, error) {
	return f.buildResult, f.buildErr
}

// ExecuteWithProgress is a minimal stand-in for the real engine's: it
// "succeeds" every upload/download/no_op action (in plan order) and reports
// each one via onProgress as it goes, mirroring Execute's own per-action
// mutate-then-notify shape closely enough to exercise the TUI's handling of
// it without a real network/filesystem.
func (f *fakeSyncEngine) ExecuteWithProgress(ctx context.Context, plan *model.SyncPlan, onProgress syncengine.ProgressFunc) (*syncengine.ExecuteResult, error) {
	f.executedPlan = plan
	if f.executeErr != nil {
		return nil, f.executeErr
	}
	result := &syncengine.ExecuteResult{LogPath: f.logPath}
	for i := range plan.Actions {
		a := &plan.Actions[i]
		switch a.Decision {
		case model.DecisionUpload, model.DecisionDownload, model.DecisionNoOp:
			a.Status = model.ActionSucceeded
			result.Succeeded++
		default:
			a.Status = model.ActionSkipped
			result.Skipped++
		}
		if onProgress != nil {
			onProgress(a)
		}
	}
	return result, nil
}

func (f *fakeSyncEngine) BuildGamePlan(ctx context.Context) (*syncengine.GameBuildResult, error) {
	if f.gamePlanErr != nil {
		return nil, f.gamePlanErr
	}
	if f.gamePlan != nil {
		return f.gamePlan, nil
	}
	return &syncengine.GameBuildResult{Plan: &model.GamePlan{}}, nil
}

// ExecuteGamesWithProgress mirrors ExecuteWithProgress above: it "succeeds"
// every upload/download/no_op game action (in plan order) and reports each
// one via onProgress as it goes.
func (f *fakeSyncEngine) ExecuteGamesWithProgress(ctx context.Context, plan *model.GamePlan, onProgress syncengine.GameProgressFunc) (*syncengine.GameExecuteResult, error) {
	f.executedGamePlan = plan
	if f.gameExecuteErr != nil {
		return nil, f.gameExecuteErr
	}
	if f.gameExecuteResult != nil {
		return f.gameExecuteResult, nil
	}
	result := &syncengine.GameExecuteResult{}
	for i := range plan.Actions {
		a := &plan.Actions[i]
		switch a.Decision {
		case model.DecisionUpload, model.DecisionDownload, model.DecisionNoOp:
			a.Status = model.ActionSucceeded
			result.Succeeded++
		default:
			a.Status = model.ActionSkipped
			result.Skipped++
		}
		if onProgress != nil {
			onProgress(a)
		}
	}
	return result, nil
}

// withFakeSync wires a Model up to run "sync" entirely against fakes: a real
// config file on disk at a temp path (startSync loads it for real, same as
// the CLI), a canned card path, and engine.
func (m Model) withFakeSync(t *testing.T, engine syncEngine) Model {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	return m.withFakeSyncConfig(t, path, engine)
}

// withFakeSyncSavedConfig is withFakeSync but for a config the test wants to
// control directly (e.g. one with multiple Accounts) — cfg is saved to a
// temp path first, same as withFakeSync's own single-account config.
func (m Model) withFakeSyncSavedConfig(t *testing.T, cfg *rommclient.Config, engine syncEngine) Model {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	return m.withFakeSyncConfig(t, path, engine)
}

// withFakeSyncConfig is withFakeSync/withFakeSyncSavedConfig's shared tail:
// point the model at path (already written) and fake the card/engine seams.
func (m Model) withFakeSyncConfig(t *testing.T, path string, engine syncEngine) Model {
	t.Helper()
	m.configPath = path
	m.detectCard = func() (string, error) { return t.TempDir(), nil }
	m.newEngine = func(cfg *rommclient.Config, cardPath, deviceName string) (syncEngine, error) { return engine, nil }
	return m
}

// runCmd drains a chain of tea.Cmd/Update calls to completion (cmd == nil) —
// the general form of dispatch_test.go's updatePromptWithFreeText, needed
// here because a sync run produces a whole stream of messages
// (syncBuildMsg, then one syncProgressMsg per action, then syncDoneMsg), not
// just one.
func runCmd(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	for cmd != nil {
		msg := cmd()
		updated, next := m.Update(msg)
		m = updated.(Model)
		cmd = next
	}
	return m
}

func TestSync_NoConfig_ReportsHint(t *testing.T) {
	m := New()
	m.configPath = filepath.Join(t.TempDir(), "does-not-exist.json")

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "config init") {
		t.Fatalf("transcript = %q, want a hint to run config init", m.transcriptContent)
	}
	if m.sync != nil {
		t.Fatal("expected no sync left in progress after a config error")
	}
}

func TestSync_CardDetectionFails_ReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	m := New()
	m.configPath = path
	m.detectCard = func() (string, error) { return "", errors.New("no EASYROMS card found") }

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "no EASYROMS card found") {
		t.Fatalf("transcript = %q, want the card detection error", m.transcriptContent)
	}
}

func TestSync_NothingToSync_ReportsIt(t *testing.T) {
	m := New().withFakeSync(t, &fakeSyncEngine{
		buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}},
	})

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "Nothing to sync.") {
		t.Fatalf("transcript = %q, want \"Nothing to sync.\"", m.transcriptContent)
	}
	if m.sync != nil {
		t.Fatal("expected sync to be cleared once nothing needs doing")
	}
}

func TestSync_NoConflicts_RunsToCompletionWithLiveProgress(t *testing.T) {
	plan := &model.SyncPlan{
		Actions: []model.SyncAction{
			{Decision: model.DecisionUpload, Game: "Mario", Platform: "snes"},
			{Decision: model.DecisionDownload, Game: "Zelda", Platform: "snes"},
		},
	}
	engine := &fakeSyncEngine{
		buildResult: &syncengine.BuildResult{Plan: plan},
		logPath:     "/tmp/fake-session.log",
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	for _, want := range []string{
		"[upload] Mario (snes) -> succeeded",
		"[download] Zelda (snes) -> succeeded",
		"Succeeded: 2  Failed: 0  Skipped: 0",
		"Session log: /tmp/fake-session.log",
	} {
		if !strings.Contains(m.transcriptContent, want) {
			t.Fatalf("transcript = %q, want it to contain %q", m.transcriptContent, want)
		}
	}
	// The progress lines must appear in the order Execute produced them —
	// upload before download — not all bunched up after the fact in some
	// other order.
	uploadIdx := strings.Index(m.transcriptContent, "[upload] Mario")
	downloadIdx := strings.Index(m.transcriptContent, "[download] Zelda")
	doneIdx := strings.Index(m.transcriptContent, "Succeeded: 2")
	if !(uploadIdx < downloadIdx && downloadIdx < doneIdx) {
		t.Fatalf("expected upload, then download, then the summary, got transcript: %q", m.transcriptContent)
	}
	if m.sync != nil {
		t.Fatal("expected sync to be cleared once execution finished")
	}
}

// TestSync_AnnouncesEachActionBeforeItStarts covers the "looks frozen"
// complaint a long upload/download otherwise causes: before this, the
// transcript only ever showed a result once an action had *finished*, so a
// slow transfer gave no feedback at all until it was done. Each
// upload/download action (still at its real BuildPlan-assigned
// ActionPending status, matching production) must now also get an "A
// sincronizar: ..." line right before Execute starts on it.
func TestSync_AnnouncesEachActionBeforeItStarts(t *testing.T) {
	plan := &model.SyncPlan{
		Actions: []model.SyncAction{
			{Decision: model.DecisionUpload, Game: "Mario", Platform: "snes", Status: model.ActionPending},
			{Decision: model.DecisionDownload, Game: "Zelda", Platform: "snes", Status: model.ActionPending},
		},
	}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	for _, want := range []string{
		"Syncing: [upload] Mario (snes)...",
		"Syncing: [download] Zelda (snes)...",
	} {
		if !strings.Contains(m.transcriptContent, want) {
			t.Fatalf("transcript = %q, want it to contain %q", m.transcriptContent, want)
		}
	}
	// Mario's announcement must come before its own result, and before
	// Zelda's announcement (strictly in plan order).
	marioStart := strings.Index(m.transcriptContent, "Syncing: [upload] Mario")
	marioDone := strings.Index(m.transcriptContent, "[upload] Mario (snes) -> succeeded")
	zeldaStart := strings.Index(m.transcriptContent, "Syncing: [download] Zelda")
	if !(marioStart >= 0 && marioStart < marioDone && marioDone < zeldaStart) {
		t.Fatalf("expected Mario's announcement, then its result, then Zelda's announcement, got: %q", m.transcriptContent)
	}
}

// TestSync_RunsGamesPhaseAfterSaveSync is COR01.2's TUI regression test:
// before this fix, "sync" in the TUI never called BuildGamePlan/ExecuteGames
// at all (the syncEngine interface in sync.go didn't even declare them), so
// ROM sync silently never ran. The games phase's own BuildGamePlan/
// ExecuteGames-internal correctness is covered by internal/syncengine's own
// tests — this only checks that the TUI actually drives them and reports
// the outcome.
func TestSync_RunsGamesPhaseAfterSaveSync(t *testing.T) {
	plan := &model.SyncPlan{
		Actions: []model.SyncAction{
			{Decision: model.DecisionUpload, Game: "Mario", Platform: "snes"},
		},
	}
	gamePlan := &model.GamePlan{
		Actions: []model.GameAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"},
		},
	}
	engine := &fakeSyncEngine{
		buildResult:       &syncengine.BuildResult{Plan: plan},
		gamePlan:          &syncengine.GameBuildResult{Plan: gamePlan},
		gameExecuteResult: &syncengine.GameExecuteResult{Succeeded: 1},
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	for _, want := range []string{
		"Succeeded: 1  Failed: 0  Skipped: 0",
		"Syncing games (ROMs)...",
		"Games — Succeeded: 1  Failed: 0  Skipped: 0",
	} {
		if !strings.Contains(m.transcriptContent, want) {
			t.Fatalf("transcript = %q, want it to contain %q", m.transcriptContent, want)
		}
	}
}

// TestSync_GamesPhaseFailure_IsReportedNotFatal: a games-build/execute
// failure must still be reported to the transcript (not silently dropped)
// without crashing the TUI or leaving it in a stuck state.
func TestSync_GamesPhaseFailure_IsReportedNotFatal(t *testing.T) {
	plan := &model.SyncPlan{
		Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Mario", Platform: "snes"}},
	}
	engine := &fakeSyncEngine{
		buildResult: &syncengine.BuildResult{Plan: plan},
		gamePlanErr: errors.New("listing RomM library: boom"),
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "sync (games)") || !strings.Contains(m.transcriptContent, "boom") {
		t.Fatalf("transcript = %q, want the games-phase error reported", m.transcriptContent)
	}
}

func TestSync_DeviceIDPersisted_WhenNewlyRegistered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	engine := &fakeSyncEngine{
		device:      model.Device{ID: "dev-123"},
		buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}},
	}
	m := New()
	m.configPath = path
	m.detectCard = func() (string, error) { return t.TempDir(), nil }
	m.newEngine = func(cfg *rommclient.Config, cardPath, deviceName string) (syncEngine, error) { return engine, nil }

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.DeviceID != "dev-123" {
		t.Fatalf("got DeviceID=%q, want dev-123 to have been persisted", cfg.DeviceID)
	}
}

// conflictPlan builds a plan with a single pending conflict, for the
// conflict-resolution tests below.
func conflictPlan() *model.SyncPlan {
	return &model.SyncPlan{
		Actions: []model.SyncAction{
			{
				Decision: model.DecisionConflict,
				Game:     "Chrono Trigger",
				Platform: "snes",
				Conflict: &model.Conflict{
					Game:       "Chrono Trigger",
					Platform:   "snes",
					Resolution: model.ResolutionPending,
				},
			},
		},
	}
}

func TestSync_WithConflict_ReportsPendingCount(t *testing.T) {
	plan := conflictPlan()
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "1 conflict(s) left to resolve") {
		t.Fatalf("transcript = %q, want a count of pending conflicts", m.transcriptContent)
	}
	if !m.inConflictReview() {
		t.Fatal("expected the model to be in conflict review mode")
	}
}

func TestSync_MassResolve_KeepLocalAll_ThenExecutes(t *testing.T) {
	plan := conflictPlan()
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	m, cmd = m.dispatch("keep-local-all")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, `resolved as "keep-local"`) {
		t.Fatalf("transcript = %q, want confirmation of the mass resolution", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Succeeded: 1  Failed: 0  Skipped: 0") {
		t.Fatalf("transcript = %q, want execution to have run after resolving the conflict", m.transcriptContent)
	}
	if m.inConflictReview() || m.sync != nil {
		t.Fatal("expected sync to have finished after the mass resolution")
	}
}

// TestSync_MassResolve_KeepRemoteAll_ThenExecutes and
// TestSync_MassResolve_SkipAll_ReportsSkippedWithoutExecutingAnAction are
// KeepLocalAll's siblings (SHE01.6): resolveAllConflicts is shared code
// parameterized by conflict.ResolutionPolicy, but until now only
// keep-local-all was ever exercised through the TUI's own dispatch commands,
// leaving two of the three mass-resolution commands a user can actually type
// with no coverage of their own — a copy/paste mistake swapping which
// policy a command maps to would have gone undetected.
func TestSync_MassResolve_KeepRemoteAll_ThenExecutes(t *testing.T) {
	plan := conflictPlan()
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	m, cmd = m.dispatch("keep-remote-all")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, `resolved as "keep-remote"`) {
		t.Fatalf("transcript = %q, want confirmation of the mass resolution", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "[download] Chrono Trigger (snes) -> succeeded") {
		t.Fatalf("transcript = %q, want the conflict resolved to a download and executed", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Succeeded: 1  Failed: 0  Skipped: 0") {
		t.Fatalf("transcript = %q, want execution to have run after resolving the conflict", m.transcriptContent)
	}
	if m.inConflictReview() || m.sync != nil {
		t.Fatal("expected sync to have finished after the mass resolution")
	}
}

// TestSync_MassResolve_SkipAll_ReportsSkippedWithoutExecutingAnAction is
// "skip-all"'s own counterpart — conflict.Apply's PolicySkip branch, unlike
// keep-local/keep-remote, never changes action.Decision away from
// DecisionConflict (it only sets Status to ActionSkipped), so this exercises
// a different path through ExecuteWithProgress than the other two mass
// commands: the fake/real engine's "default" (non-upload/download/no_op)
// branch, which announceSyncStart never announces ahead of time (it only
// announces still-ActionPending upload/download actions) and which
// onSyncProgress reports as already-finished rather than "about to start".
func TestSync_MassResolve_SkipAll_ReportsSkippedWithoutExecutingAnAction(t *testing.T) {
	plan := conflictPlan()
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	m, cmd = m.dispatch("skip-all")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, `resolved as "skip"`) {
		t.Fatalf("transcript = %q, want confirmation of the mass skip", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "[conflict] Chrono Trigger (snes) -> skipped") {
		t.Fatalf("transcript = %q, want the skipped conflict reported with its decision left unchanged", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Succeeded: 0  Failed: 0  Skipped: 1") {
		t.Fatalf("transcript = %q, want the execution summary to count the skip", m.transcriptContent)
	}
	if m.inConflictReview() || m.sync != nil {
		t.Fatal("expected sync to have finished after the mass skip")
	}
	if len(plan.Conflicts()) != 0 {
		t.Fatalf("expected no pending conflicts left, got %+v", plan.Conflicts())
	}
}

func TestSync_MassResolve_NoSyncInProgress_ReportsIt(t *testing.T) {
	m := New()
	m, cmd := m.dispatch("keep-local-all")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "no sync in progress") {
		t.Fatalf("transcript = %q, want it to say there's no sync in progress", m.transcriptContent)
	}
}

func TestSync_ConflictPrompt_ArrowsAndEnter_ResolvesPerGame(t *testing.T) {
	plan := conflictPlan()
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	// Blank input + Enter while browsing the side panel opens the
	// highlighted conflict's resolution prompt — not a blank submit.
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.prompt == nil {
		t.Fatalf("expected Enter on a pending conflict to open its resolution prompt, transcript: %q", m.transcriptContent)
	}

	// Navigate to and choose "keep-remote" (Down, Down, Enter: local, remote,
	// skip, free-text-disabled prompt with no free text row here).
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(Model)
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	m = runCmd(t, m, cmd)

	if m.prompt != nil {
		t.Fatal("expected the prompt to have resolved")
	}
	if !strings.Contains(m.transcriptContent, "keep_remote") {
		t.Fatalf("transcript = %q, want the chosen resolution reported", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Succeeded: 1  Failed: 0  Skipped: 0") {
		t.Fatalf("transcript = %q, want execution to have run after resolving the only conflict", m.transcriptContent)
	}
}

// TestSync_ConflictPrompt_PlainEnter_ResolvesAsKeepLocal closes out the
// individual (per-conflict) side of the resolution matrix: "keep-remote" and
// "skip" were already covered via arrow navigation
// (TestSync_ConflictPrompt_ArrowsAndEnter_ResolvesPerGame and
// TestSync_ConflictPanel_DownArrow_SelectsSecondConflict respectively), but
// nothing exercised plain Enter resolving as "keep-local" — the prompt's
// first/default option, needing no Down press at all.
func TestSync_ConflictPrompt_PlainEnter_ResolvesAsKeepLocal(t *testing.T) {
	plan := conflictPlan()
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	// Enter opens the prompt for the highlighted (only) conflict...
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.prompt == nil {
		t.Fatalf("expected Enter on a pending conflict to open its resolution prompt, transcript: %q", m.transcriptContent)
	}

	// ...and a second Enter, with no Down presses at all, picks the first
	// option ("keep-local") without needing to navigate to it.
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	m = runCmd(t, m, cmd)

	if m.prompt != nil {
		t.Fatal("expected the prompt to have resolved")
	}
	if !strings.Contains(m.transcriptContent, "keep_local") {
		t.Fatalf("transcript = %q, want the chosen resolution reported", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "[upload] Chrono Trigger (snes) -> succeeded") {
		t.Fatalf("transcript = %q, want the conflict resolved to an upload (keep-local) and executed", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Succeeded: 1  Failed: 0  Skipped: 0") {
		t.Fatalf("transcript = %q, want execution to have run after resolving the only conflict", m.transcriptContent)
	}
}

func TestSync_ConflictPanel_DownArrow_SelectsSecondConflict(t *testing.T) {
	plan := &model.SyncPlan{
		Actions: []model.SyncAction{
			{
				Decision: model.DecisionConflict, Game: "First Game", Platform: "snes",
				Conflict: &model.Conflict{Game: "First Game", Platform: "snes", Resolution: model.ResolutionPending},
			},
			{
				Decision: model.DecisionConflict, Game: "Second Game", Platform: "snes",
				Conflict: &model.Conflict{Game: "Second Game", Platform: "snes", Resolution: model.ResolutionPending},
			},
		},
	}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	// Give the side panel a real size so pagination/selection behave as they
	// would in the actual program (resize already happens via WindowSizeMsg
	// before any of this is reachable for real).
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m = updated.(Model)

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(Model)

	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.prompt == nil {
		t.Fatal("expected Enter to open a prompt for the second conflict")
	}
	if !strings.Contains(m.prompt.Question, "Second Game") {
		t.Fatalf("prompt question = %q, want it to be about Second Game (the Down arrow should have selected it)", m.prompt.Question)
	}

	// Resolve it as "skip" (third option) and check the first conflict is
	// still untouched/pending.
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(Model)
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(Model)
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	m = runCmd(t, m, cmd)

	if len(plan.Conflicts()) != 1 || plan.Conflicts()[0].Game != "First Game" {
		t.Fatalf("expected only First Game's conflict to remain pending, got: %+v", plan.Conflicts())
	}
}

// sidePanelTitles is a test helper returning the "Changes" side panel's
// current item titles, in display order.
func sidePanelTitles(m Model) []string {
	items := m.sidePanel.Items()
	titles := make([]string, len(items))
	for i, it := range items {
		titles[i] = it.(planItem).Title()
	}
	return titles
}

func TestSync_SidePanel_HidesSkippedAndFailed_ShowsSucceeded(t *testing.T) {
	plan := &model.SyncPlan{
		Actions: []model.SyncAction{
			{Game: "No Match", Platform: "genesis", Status: model.ActionSkipped, Err: "no matching RomM game found for this save"},
			{Decision: model.DecisionUpload, Game: "Mario", Platform: "snes"},
			{Decision: model.DecisionDelete, Game: "Old Save", Platform: "psx"},
		},
	}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	titles := sidePanelTitles(m)
	if len(titles) != 1 || !strings.Contains(titles[0], "Mario") {
		t.Fatalf("side panel titles = %v, want only the succeeded Mario upload", titles)
	}
	// The transcript, unlike the side panel, still logs everything.
	for _, want := range []string{"No Match", "Mario", "Old Save"} {
		if !strings.Contains(m.transcriptContent, want) {
			t.Fatalf("transcript = %q, want it to still mention %q", m.transcriptContent, want)
		}
	}
}

// TestSidePanelVisible_ShowsNoLocalFileDiscoveries is COR01.1's follow-up
// regression test (2026-10-31, user report: "Changes: No items" even though
// the user is certain RomM has saves Ark doesn't): a model.SyncAction
// discovered via RestoreUnlisted (NoLocalFile == true) must be visible in
// the "Changes" side panel even when it couldn't be auto-resolved (Skipped)
// or the download attempt failed (Failed) — unlike the generic "no matching
// RomM game found" skip, which must stay hidden (see
// TestSync_SidePanel_HidesSkippedAndFailed_ShowsSucceeded), since burying
// hundreds of those is the whole reason the panel filters at all.
func TestSidePanelVisible_ShowsNoLocalFileDiscoveries(t *testing.T) {
	cases := []struct {
		name string
		a    model.SyncAction
		want bool
	}{
		{
			name: "ordinary no-match skip stays hidden",
			a:    model.SyncAction{Status: model.ActionSkipped, Err: "no matching RomM game found for this save"},
			want: false,
		},
		{
			name: "succeeded action is shown",
			a:    model.SyncAction{Status: model.ActionSucceeded},
			want: true,
		},
		{
			name: "pending conflict is shown",
			a: model.SyncAction{
				Decision: model.DecisionConflict,
				Conflict: &model.Conflict{Resolution: model.ResolutionPending},
			},
			want: true,
		},
		{
			name: "NoLocalFile skip is shown even though Status is Skipped",
			a:    model.SyncAction{Decision: model.DecisionDownload, Status: model.ActionSkipped, NoLocalFile: true, Err: "RomM has a download for this game..."},
			want: true,
		},
		{
			name: "NoLocalFile failed download is shown",
			a:    model.SyncAction{Decision: model.DecisionDownload, Status: model.ActionFailed, NoLocalFile: true, Err: "boom"},
			want: true,
		},
		{
			name: "NoLocalFile still pending (not executed yet) is not shown",
			a:    model.SyncAction{Decision: model.DecisionDownload, Status: model.ActionPending, NoLocalFile: true},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sidePanelVisible(tc.a); got != tc.want {
				t.Errorf("sidePanelVisible(%+v) = %v, want %v", tc.a, got, tc.want)
			}
		})
	}
}

func TestSync_SidePanel_ShowsPendingConflictBeforeResolution(t *testing.T) {
	plan := conflictPlan()
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	titles := sidePanelTitles(m)
	if len(titles) != 1 || !strings.Contains(titles[0], "Chrono Trigger") {
		t.Fatalf("side panel titles = %v, want the pending conflict to be visible", titles)
	}
}

func TestSync_AlreadyInProgress_RefusesSecondSync(t *testing.T) {
	plan := conflictPlan() // stays pending — no fake execute needed for this test
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	m, cmd = m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "already in progress") {
		t.Fatalf("transcript = %q, want it to refuse a second concurrent sync", m.transcriptContent)
	}
}

func TestSync_SingleUsableAccount_NoPromptNeeded(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "") // placeholder, doesn't count

	plan := &model.SyncPlan{} // nothing to sync — simplest possible successful build
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSyncSavedConfig(t, cfg, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if m.prompt != nil {
		t.Fatal("expected no account picker with only one usable account")
	}
	if !strings.Contains(m.transcriptContent, "Nothing to sync") {
		t.Fatalf("transcript = %q, want the sync to have actually run", m.transcriptContent)
	}
}

// selectMultiPromptOptionsCmd drives the active MultiPrompt (MAR01.3) by
// toggling (Space) each named label in turn, then confirming with Enter —
// the multi-select counterpart to selectPromptOption/selectPromptOptionCmd
// above. Row 0 ("Todos") is skipped over; rows 1..len(Options) are the real
// options, visited in Options' own order.
func (m Model) selectMultiPromptOptionsCmd(t *testing.T, labels ...string) (Model, tea.Cmd) {
	t.Helper()
	if m.prompt == nil {
		t.Fatal("selectMultiPromptOptionsCmd: no active prompt")
	}
	want := make(map[string]bool, len(labels))
	for _, l := range labels {
		want[l] = true
	}
	for _, opt := range m.prompt.Options {
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m = updated.(Model)
		if want[opt.Label] {
			updated, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
			m = updated.(Model)
		}
	}
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return updated.(Model), cmd
}

// TestSync_MultipleAccounts_NoMarker_MultiSelectWritesMarkerAndRunsChosenOne
// covers MAR01.2/.3: with no card marker yet and 2+ ambiguous accounts, the
// TUI's multi-select prompt (replacing the old single-select picker +
// "always sync this account?" follow-up) writes the card's own marker file,
// not Config.ActiveUsername — see cardmarker.ResolveCardOwners' doc comment
// for why this is now the card's own answer, not the installation's.
func TestSync_MultipleAccounts_NoMarker_MultiSelectWritesMarkerAndRunsChosenOne(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")

	plan := &model.SyncPlan{}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSyncSavedConfig(t, cfg, engine)
	path := m.configPath
	cardDir := t.TempDir()
	m.detectCard = func() (string, error) { return cardDir, nil }

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if m.prompt == nil {
		t.Fatal("expected a multi-select prompt with two usable accounts and no marker/default")
	}
	m, cmd = m.selectMultiPromptOptionsCmd(t, "bob")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "Nothing to sync") {
		t.Fatalf("transcript = %q, want the sync to have run as bob after the prompt", m.transcriptContent)
	}

	// Config's own ActiveUsername must NOT be touched by this flow anymore
	// — MAR01.2 moved persistence to the card's marker file instead.
	got, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got.ActiveUsername != "" {
		t.Fatalf("ActiveUsername = %q, want it left unset (persistence is the card marker now)", got.ActiveUsername)
	}

	marker, err := cardmarker.Load(cardDir)
	if err != nil {
		t.Fatalf("cardmarker.Load: %v", err)
	}
	if got := cardmarker.UsernamesOf(marker); len(got) != 1 || got[0] != "bob" {
		t.Fatalf("marker usernames = %v, want [bob]", got)
	}
}

// TestSync_MultipleAccounts_NoMarker_MultiSelectTodos_RunsBothUsersInTurn
// covers MAR01.4: choosing "Todos" marks the card for every usable account
// and runs each one's sync in turn (continuing automatically from one to
// the next — see finishMultiUserStep), not just the first.
func TestSync_MultipleAccounts_NoMarker_MultiSelectTodos_RunsBothUsersInTurn(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")

	plan := &model.SyncPlan{}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSyncSavedConfig(t, cfg, engine)
	cardDir := t.TempDir()
	m.detectCard = func() (string, error) { return cardDir, nil }

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)
	if m.prompt == nil {
		t.Fatal("expected a multi-select prompt")
	}

	// Row 0 is "Todos" — the cursor starts there already.
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeySpace})
	m = updated.(Model)
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = runCmd(t, updated.(Model), cmd)

	if m.multiUser != nil {
		t.Fatal("expected the multi-user queue to be fully drained")
	}
	transcript := m.transcriptContent
	if strings.Count(transcript, "Nothing to sync") != 2 {
		t.Fatalf("transcript = %q, want both alice and bob to have each run a sync", transcript)
	}
	if !strings.Contains(transcript, "== alice ==") || !strings.Contains(transcript, "== bob ==") {
		t.Fatalf("transcript = %q, want per-user headers for both alice and bob", transcript)
	}

	marker, err := cardmarker.Load(cardDir)
	if err != nil {
		t.Fatalf("cardmarker.Load: %v", err)
	}
	if got := cardmarker.UsernamesOf(marker); len(got) != 2 {
		t.Fatalf("marker usernames = %v, want both alice and bob", got)
	}
}

// TestSync_CardMarker_ResolvesAutomaticallyOnNextInsertion covers MAR01.2's
// whole point: once a card has a marker (written by a previous run, or
// pre-seeded here the way a card inserted on another machine would arrive),
// a config with 2+ ambiguous accounts and no marker-independent default
// still resolves automatically — no prompt at all.
func TestSync_CardMarker_ResolvesAutomaticallyOnNextInsertion(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")

	plan := &model.SyncPlan{}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSyncSavedConfig(t, cfg, engine)
	cardDir := t.TempDir()
	m.detectCard = func() (string, error) { return cardDir, nil }

	if err := cardmarker.Save(cardDir, []string{"bob"}); err != nil {
		t.Fatalf("setup cardmarker.Save: %v", err)
	}

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if m.prompt != nil {
		t.Fatal("expected no prompt at all once the card already has a marker")
	}
	if !strings.Contains(m.transcriptContent, "Nothing to sync") {
		t.Fatalf("transcript = %q, want the sync to have run as the marked user (bob)", m.transcriptContent)
	}
}

func TestSync_PersistedDefaultAccount_SkipsPicker(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.local"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")
	if err := cfg.SetActiveAccount("bob"); err != nil {
		t.Fatalf("setup SetActiveAccount: %v", err)
	}

	plan := &model.SyncPlan{}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSyncSavedConfig(t, cfg, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if m.prompt != nil {
		t.Fatal("expected no account picker once a default is already persisted")
	}
	if !strings.Contains(m.transcriptContent, "Nothing to sync") {
		t.Fatalf("transcript = %q, want the sync to have run directly as the default account", m.transcriptContent)
	}
}

// The tests below cover SHE01's command-box flag parity (COR01 follow-up):
// "sync" typed in the TUI's own shell used to recognize nothing past the
// bare word "sync" itself — every flag the CLI's `arksync sync` takes
// (--dry-run, --card, --on-conflict, --device-name, --account, --config)
// was silently swallowed into an "unknown command" error. These exercise
// each flag's TUI-side behavior against the same fakes the rest of this
// file uses.

func TestSync_DryRun_ShowsPlanWithoutExecuting(t *testing.T) {
	plan := &model.SyncPlan{
		Actions: []model.SyncAction{
			{Decision: model.DecisionUpload, Game: "Mario", Platform: "snes"},
		},
	}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync --dry-run")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "Dry run") {
		t.Fatalf("transcript = %q, want a dry-run report", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Mario") {
		t.Fatalf("transcript = %q, want the planned action listed", m.transcriptContent)
	}
	if strings.Contains(m.transcriptContent, "Syncing...") {
		t.Fatalf("transcript = %q, dry-run must not execute anything", m.transcriptContent)
	}
	if m.sync != nil {
		t.Fatal("expected sync to be cleared after a dry run")
	}
}

func TestSync_DryRun_WithConflicts_DoesNotPromptOrExecute(t *testing.T) {
	plan := conflictPlan()
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync --dry-run")
	m = runCmd(t, m, cmd)

	if m.prompt != nil || m.inConflictReview() {
		t.Fatal("expected dry-run to skip conflict review entirely")
	}
	if !strings.Contains(m.transcriptContent, "Chrono Trigger") {
		t.Fatalf("transcript = %q, want the conflicting action listed", m.transcriptContent)
	}
}

func TestSync_CardFlag_OverridesAutoDetection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	cardDir := t.TempDir()
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}}}
	var gotCardPath string
	m := New()
	m.configPath = path
	m.detectCard = func() (string, error) { return "", errors.New("auto-detect must not run when --card is given") }
	m.newEngine = func(cfg *rommclient.Config, cardPath, deviceName string) (syncEngine, error) {
		gotCardPath = cardPath
		return engine, nil
	}

	m, cmd := m.dispatch("sync --card " + cardDir)
	m = runCmd(t, m, cmd)

	if gotCardPath != cardDir {
		t.Fatalf("engine built with cardPath=%q, want %q", gotCardPath, cardDir)
	}
	if !strings.Contains(m.transcriptContent, "Nothing to sync") {
		t.Fatalf("transcript = %q, want the sync to have run with the given card", m.transcriptContent)
	}
}

func TestSync_CardFlag_UnusablePath_ReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	m := New()
	m.configPath = path

	m, cmd := m.dispatch("sync --card " + filepath.Join(t.TempDir(), "does-not-exist"))
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "is not usable") {
		t.Fatalf("transcript = %q, want an unusable --card error", m.transcriptContent)
	}
}

func TestSync_DeviceNameFlag_PassedToEngineBuilder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}}}
	var gotDeviceName string
	m := New()
	m.configPath = path
	m.detectCard = func() (string, error) { return t.TempDir(), nil }
	m.newEngine = func(cfg *rommclient.Config, cardPath, deviceName string) (syncEngine, error) {
		gotDeviceName = deviceName
		return engine, nil
	}

	m, cmd := m.dispatch("sync --device-name my-steamdeck")
	m = runCmd(t, m, cmd)

	if gotDeviceName != "my-steamdeck" {
		t.Fatalf("engine built with deviceName=%q, want my-steamdeck", gotDeviceName)
	}
}

func TestSync_AccountFlag_SkipsPickerAndUsesRequestedAccount(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")

	plan := &model.SyncPlan{}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	var gotToken string
	m := New().withFakeSyncSavedConfig(t, cfg, engine)
	m.newEngine = func(c *rommclient.Config, cardPath, deviceName string) (syncEngine, error) {
		gotToken = c.Token
		return engine, nil
	}

	m, cmd := m.dispatch("sync --account bob")
	m = runCmd(t, m, cmd)

	if m.prompt != nil {
		t.Fatal("expected --account to skip the interactive account picker")
	}
	if gotToken != "rmm_bob" {
		t.Fatalf("engine built with token=%q, want bob's token", gotToken)
	}
}

func TestSync_AccountFlag_UnknownAccount_ReportsError(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")

	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}}}
	m := New().withFakeSyncSavedConfig(t, cfg, engine)

	m, cmd := m.dispatch("sync --account carol")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, `unknown or tokenless account "carol"`) {
		t.Fatalf("transcript = %q, want an unknown-account error", m.transcriptContent)
	}
}

func TestSync_OnConflictFlag_AutoResolvesWithoutPrompting(t *testing.T) {
	plan := conflictPlan()
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync --on-conflict keep-local")
	m = runCmd(t, m, cmd)

	if m.prompt != nil || m.inConflictReview() {
		t.Fatal("expected --on-conflict to auto-resolve without any prompt")
	}
	if !strings.Contains(m.transcriptContent, `resolved as "keep-local"`) {
		t.Fatalf("transcript = %q, want confirmation of the auto-resolution", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Succeeded: 1  Failed: 0  Skipped: 0") {
		t.Fatalf("transcript = %q, want execution to have run after auto-resolving", m.transcriptContent)
	}
}

func TestSync_OnConflictFlag_InvalidValue_ReportsError(t *testing.T) {
	m := New()

	m, cmd := m.dispatch("sync --on-conflict bogus")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "unknown --on-conflict value") {
		t.Fatalf("transcript = %q, want the invalid-policy error", m.transcriptContent)
	}
}

func TestSync_ConfigFlag_OverridesConfigPathForThisRunOnly(t *testing.T) {
	altPath := filepath.Join(t.TempDir(), "alt-config.json")
	if err := rommclient.SaveConfig(altPath, &rommclient.Config{URL: "https://alt.local", Token: "rmm_alt1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}}}
	m := New()
	m.configPath = filepath.Join(t.TempDir(), "does-not-exist.json")
	m.detectCard = func() (string, error) { return t.TempDir(), nil }
	m.newEngine = func(cfg *rommclient.Config, cardPath, deviceName string) (syncEngine, error) { return engine, nil }

	m, cmd := m.dispatch("sync --config " + altPath)
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "Nothing to sync") {
		t.Fatalf("transcript = %q, want sync to use the --config override and succeed", m.transcriptContent)
	}
	if m.configPath == altPath {
		t.Fatal("expected --config to override this run only, not overwrite m.configPath")
	}
}

func TestSync_UnknownFlag_ReportsErrorWithoutCrashing(t *testing.T) {
	m := New()

	m, cmd := m.dispatch("sync --bogus")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "flag provided but not defined: -bogus") {
		t.Fatalf("transcript = %q, want the flag-parsing error", m.transcriptContent)
	}
}

// TestSync_OnlyGamesFlag_SkipsSavesPhase exercises -g end to end through the
// TUI's command box: the save phase must never produce any progress output
// (plan.Actions filtered to empty before execution), while the games phase
// still runs normally.
func TestSync_OnlyGamesFlag_SkipsSavesPhase(t *testing.T) {
	plan := &model.SyncPlan{
		Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Mario", Platform: "snes"}},
	}
	gamePlan := &model.GamePlan{
		Actions: []model.GameAction{{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"}},
	}
	engine := &fakeSyncEngine{
		buildResult:       &syncengine.BuildResult{Plan: plan},
		gamePlan:          &syncengine.GameBuildResult{Plan: gamePlan},
		gameExecuteResult: &syncengine.GameExecuteResult{Succeeded: 1},
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync -g")
	m = runCmd(t, m, cmd)

	if strings.Contains(m.transcriptContent, "[upload] Mario") {
		t.Fatalf("transcript = %q, -g must skip the saves phase entirely", m.transcriptContent)
	}
	for _, want := range []string{"Nothing to sync.", "Syncing games (ROMs)...", "Games — Succeeded: 1  Failed: 0  Skipped: 0"} {
		if !strings.Contains(m.transcriptContent, want) {
			t.Fatalf("transcript = %q, want it to contain %q", m.transcriptContent, want)
		}
	}
	if m.sync != nil {
		t.Fatal("expected sync to be cleared")
	}
}

// TestSync_OnlySavesFlag_SkipsGamesPhase is -g's counterpart: -s must run the
// save phase normally but never start the games phase at all.
func TestSync_OnlySavesFlag_SkipsGamesPhase(t *testing.T) {
	plan := &model.SyncPlan{
		Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Mario", Platform: "snes"}},
	}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync -s")
	m = runCmd(t, m, cmd)

	for _, want := range []string{"[upload] Mario (snes) -> succeeded", "Succeeded: 1  Failed: 0  Skipped: 0"} {
		if !strings.Contains(m.transcriptContent, want) {
			t.Fatalf("transcript = %q, want it to contain %q", m.transcriptContent, want)
		}
	}
	if strings.Contains(m.transcriptContent, "jogos") {
		t.Fatalf("transcript = %q, -s must skip the games phase entirely", m.transcriptContent)
	}
	if m.sync != nil {
		t.Fatal("expected sync to be cleared")
	}
}

// TestSync_GamesFlagWithPlatform_FiltersToThatPlatformOnly covers -g <type>:
// only the matching platform's games actually reach ExecuteGames.
func TestSync_GamesFlagWithPlatform_FiltersToThatPlatformOnly(t *testing.T) {
	gamePlan := &model.GamePlan{
		Actions: []model.GameAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"},
			{Decision: model.DecisionUpload, Game: "Metroid Fusion.zip", Platform: "gba"},
		},
	}
	engine := &fakeSyncEngine{
		buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}},
		gamePlan:    &syncengine.GameBuildResult{Plan: gamePlan},
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync -g gba")
	m = runCmd(t, m, cmd)

	if engine.executedGamePlan == nil {
		t.Fatal("ExecuteGames was never called")
	}
	if len(engine.executedGamePlan.Actions) != 1 || engine.executedGamePlan.Actions[0].Platform != "gba" {
		t.Fatalf("got executed game actions %+v, want only the gba one", engine.executedGamePlan.Actions)
	}
}

// TestSync_GamesPhase_StreamsPerGameProgress covers the live per-game
// progress lines a `sync -g`/`sync` run must show as the games phase goes,
// not just the final "Games — Succeeded/Failed/Skipped" summary — before
// this, the TUI only reported that final count, giving no indication of
// which games were actually being uploaded/downloaded.
func TestSync_GamesPhase_StreamsPerGameProgress(t *testing.T) {
	gamePlan := &model.GamePlan{
		Actions: []model.GameAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes", Status: model.ActionPending},
			{Decision: model.DecisionDownload, Game: "Metroid Fusion.zip", Platform: "gba", Status: model.ActionPending},
		},
	}
	engine := &fakeSyncEngine{
		buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}},
		gamePlan:    &syncengine.GameBuildResult{Plan: gamePlan},
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync -g")
	m = runCmd(t, m, cmd)

	for _, want := range []string{
		"Syncing: [upload] Zelda.zip (snes)...",
		"[upload] Zelda.zip (snes) -> succeeded",
		"Syncing: [download] Metroid Fusion.zip (gba)...",
		"[download] Metroid Fusion.zip (gba) -> succeeded",
		"Games — Succeeded: 2  Failed: 0  Skipped: 0",
	} {
		if !strings.Contains(m.transcriptContent, want) {
			t.Fatalf("transcript = %q, want it to contain %q", m.transcriptContent, want)
		}
	}
	// Zelda's announcement, then its result, then Metroid's own
	// announcement, then the final summary — proving it streamed live (both
	// the "about to start" and the "finished" lines) rather than only being
	// derivable from the end state.
	zeldaStart := strings.Index(m.transcriptContent, "Syncing: [upload] Zelda.zip")
	zeldaDone := strings.Index(m.transcriptContent, "[upload] Zelda.zip (snes) -> succeeded")
	metroidStart := strings.Index(m.transcriptContent, "Syncing: [download] Metroid Fusion.zip")
	summaryIdx := strings.Index(m.transcriptContent, "Games — Succeeded")
	if !(zeldaStart >= 0 && zeldaStart < zeldaDone && zeldaDone < metroidStart && metroidStart < summaryIdx) {
		t.Fatalf("expected Zelda's announcement, its result, Metroid's announcement, then the summary, got: %q", m.transcriptContent)
	}
}

// TestSync_SavesFlagWithPlatform_FiltersToThatPlatformOnly is -g's
// counterpart for -s <type>: only the matching platform's saves reach
// ExecuteWithProgress.
func TestSync_SavesFlagWithPlatform_FiltersToThatPlatformOnly(t *testing.T) {
	plan := &model.SyncPlan{
		Actions: []model.SyncAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"},
			{Decision: model.DecisionUpload, Game: "Metroid Fusion.zip", Platform: "gba"},
		},
	}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync -s gba")
	m = runCmd(t, m, cmd)

	if engine.executedPlan == nil {
		t.Fatal("ExecuteWithProgress was never called")
	}
	if len(engine.executedPlan.Actions) != 1 || engine.executedPlan.Actions[0].Platform != "gba" {
		t.Fatalf("got executed save actions %+v, want only the gba one", engine.executedPlan.Actions)
	}
}

// TestSync_BothOnlyFlags_CancelOutToFullSync: -g and -s together have no
// sensible "only" meaning, so they must fall back to an ordinary full sync
// rather than erroring or syncing nothing.
func TestSync_BothOnlyFlags_CancelOutToFullSync(t *testing.T) {
	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Mario", Platform: "snes"}}}
	gamePlan := &model.GamePlan{Actions: []model.GameAction{{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"}}}
	engine := &fakeSyncEngine{
		buildResult:       &syncengine.BuildResult{Plan: plan},
		gamePlan:          &syncengine.GameBuildResult{Plan: gamePlan},
		gameExecuteResult: &syncengine.GameExecuteResult{Succeeded: 1},
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync -g -s")
	m = runCmd(t, m, cmd)

	for _, want := range []string{"[upload] Mario (snes) -> succeeded", "Games — Succeeded: 1  Failed: 0  Skipped: 0"} {
		if !strings.Contains(m.transcriptContent, want) {
			t.Fatalf("transcript = %q, want it to contain %q (both -g and -s together should cancel out to a full sync)", m.transcriptContent, want)
		}
	}
}

// TestSync_UnknownPlatformType_ReportsError: a -g/-s value that isn't a
// known RomM platform slug must be rejected up front, not silently filter
// everything out.
func TestSync_UnknownPlatformType_ReportsError(t *testing.T) {
	m := New().withFakeSync(t, &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}}})

	m, cmd := m.dispatch("sync -g not-a-real-platform")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "unknown platform type") {
		t.Fatalf("transcript = %q, want an unknown-platform-type error", m.transcriptContent)
	}
	if m.sync != nil {
		t.Fatal("expected no sync left in progress after a flag-parse error")
	}
}

// TestSync_GamesFlagWithMultiplePlatforms_SpaceSeparated covers "-g gba gbc":
// every action on either requested platform must reach ExecuteGames, and
// nothing else.
func TestSync_GamesFlagWithMultiplePlatforms_SpaceSeparated(t *testing.T) {
	gamePlan := &model.GamePlan{
		Actions: []model.GameAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"},
			{Decision: model.DecisionUpload, Game: "Metroid Fusion.zip", Platform: "gba"},
			{Decision: model.DecisionUpload, Game: "Tetris.zip", Platform: "gbc"},
		},
	}
	engine := &fakeSyncEngine{
		buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}},
		gamePlan:    &syncengine.GameBuildResult{Plan: gamePlan},
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync -g gba gbc")
	m = runCmd(t, m, cmd)

	if engine.executedGamePlan == nil {
		t.Fatal("ExecuteGames was never called")
	}
	got := make([]string, len(engine.executedGamePlan.Actions))
	for i, a := range engine.executedGamePlan.Actions {
		got[i] = a.Platform
	}
	if !slices.Equal(got, []string{"gba", "gbc"}) {
		t.Fatalf("got executed game actions platforms %v, want [gba gbc]", got)
	}
}

// TestSync_SavesFlagWithMultiplePlatforms_CommaSeparated covers "-s
// snes,gba" as an alternative to the space-separated form.
func TestSync_SavesFlagWithMultiplePlatforms_CommaSeparated(t *testing.T) {
	plan := &model.SyncPlan{
		Actions: []model.SyncAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"},
			{Decision: model.DecisionUpload, Game: "Metroid Fusion.zip", Platform: "gba"},
			{Decision: model.DecisionUpload, Game: "Tetris.zip", Platform: "gbc"},
		},
	}
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: plan}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync -s snes,gba")
	m = runCmd(t, m, cmd)

	if engine.executedPlan == nil {
		t.Fatal("ExecuteWithProgress was never called")
	}
	got := make([]string, len(engine.executedPlan.Actions))
	for i, a := range engine.executedPlan.Actions {
		got[i] = a.Platform
	}
	if !slices.Equal(got, []string{"snes", "gba"}) {
		t.Fatalf("got executed save actions platforms %v, want [snes gba]", got)
	}
}

func TestParseSyncArgs_GamesOnlyBare_MeansAllGames(t *testing.T) {
	opts, err := parseSyncArgs([]string{"-g"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.onlyGames || len(opts.gamesPlatforms) != 0 || opts.onlySaves {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
}

func TestParseSyncArgs_GamesOnlyWithType_SpaceSeparated(t *testing.T) {
	opts, err := parseSyncArgs([]string{"-g", "gba"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.onlyGames || !slices.Equal(opts.gamesPlatforms, []string{"gba"}) {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
}

func TestParseSyncArgs_GamesOnlyWithMultipleTypes_SpaceSeparated(t *testing.T) {
	opts, err := parseSyncArgs([]string{"-g", "gba", "gbc", "gb"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.onlyGames || !slices.Equal(opts.gamesPlatforms, []string{"gba", "gbc", "gb"}) {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
}

func TestParseSyncArgs_SavesOnlyWithMultipleTypes_CommaSeparated(t *testing.T) {
	opts, err := parseSyncArgs([]string{"-s", "snes,gba"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.onlySaves || !slices.Equal(opts.savesPlatforms, []string{"snes", "gba"}) {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
}

func TestParseSyncArgs_GamesOnlyWithMultipleTypes_MixedCommaAndSpace(t *testing.T) {
	opts, err := parseSyncArgs([]string{"-g", "gba,gbc", "gb"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(opts.gamesPlatforms, []string{"gba", "gbc", "gb"}) {
		t.Fatalf("got gamesPlatforms %+v, want [gba gbc gb]", opts.gamesPlatforms)
	}
}

func TestParseSyncArgs_BothGamesAndSavesOnly_CancelOutToFullSync(t *testing.T) {
	opts, err := parseSyncArgs([]string{"-g", "-s"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.onlyGames || opts.onlySaves || len(opts.gamesPlatforms) != 0 || len(opts.savesPlatforms) != 0 {
		t.Fatalf("expected -g and -s together to cancel out to a full sync, got: %+v", opts)
	}
}

// TestParseSyncArgs_GamesFlag_DoesNotConsumeFollowingFlagAsValue guards the
// hand-rolled -g/-s extraction against swallowing the next real flag as if
// it were a platform type.
func TestParseSyncArgs_GamesFlag_DoesNotConsumeFollowingFlagAsValue(t *testing.T) {
	opts, err := parseSyncArgs([]string{"-g", "--dry-run"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.onlyGames || len(opts.gamesPlatforms) != 0 {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
	if !opts.dryRun {
		t.Fatal("expected --dry-run to still be parsed normally")
	}
}

func TestParseSyncArgs_UnknownPlatformType_Errors(t *testing.T) {
	_, err := parseSyncArgs([]string{"-g", "not-a-real-platform"})
	if err == nil {
		t.Fatal("expected an error for an unknown platform type")
	}
}

func TestParseSyncArgs_AllBare_SetsNoDirection(t *testing.T) {
	opts, err := parseSyncArgs([]string{"--all"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.allDirection != "" {
		t.Fatalf("got allDirection %q, want empty (bare --all means both directions)", opts.allDirection)
	}
}

func TestParseSyncArgs_AllWithRomm_SetsDirection(t *testing.T) {
	opts, err := parseSyncArgs([]string{"-g", "--all", "romm"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.allDirection != "romm" {
		t.Fatalf("got allDirection %q, want %q", opts.allDirection, "romm")
	}
}

func TestParseSyncArgs_AllWithUnknownOrigin_Errors(t *testing.T) {
	_, err := parseSyncArgs([]string{"--all", "xbox"})
	if err == nil {
		t.Fatal("expected an error for an unknown --all origin")
	}
}

// TestSync_AllRomm_KeepsOnlyDownloads exercises --all end to end through the
// TUI: only the download action must reach ExecuteGames.
func TestSync_AllRomm_KeepsOnlyDownloads(t *testing.T) {
	gamePlan := &model.GamePlan{
		Actions: []model.GameAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"},
			{Decision: model.DecisionDownload, Game: "Metroid.zip", Platform: "snes"},
		},
	}
	engine := &fakeSyncEngine{
		buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}},
		gamePlan:    &syncengine.GameBuildResult{Plan: gamePlan},
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync --all romm")
	m = runCmd(t, m, cmd)

	if engine.executedGamePlan == nil {
		t.Fatal("ExecuteGames was never called")
	}
	if len(engine.executedGamePlan.Actions) != 1 || engine.executedGamePlan.Actions[0].Decision != model.DecisionDownload {
		t.Fatalf("got executed game actions %+v, want only the download one", engine.executedGamePlan.Actions)
	}
}

// TestSync_AllArk_KeepsOnlyUploads is AllRomm's mirror for upload-only.
func TestSync_AllArk_KeepsOnlyUploads(t *testing.T) {
	gamePlan := &model.GamePlan{
		Actions: []model.GameAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"},
			{Decision: model.DecisionDownload, Game: "Metroid.zip", Platform: "snes"},
		},
	}
	engine := &fakeSyncEngine{
		buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}},
		gamePlan:    &syncengine.GameBuildResult{Plan: gamePlan},
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync -g --all ark")
	m = runCmd(t, m, cmd)

	if engine.executedGamePlan == nil {
		t.Fatal("ExecuteGames was never called")
	}
	if len(engine.executedGamePlan.Actions) != 1 || engine.executedGamePlan.Actions[0].Decision != model.DecisionUpload {
		t.Fatalf("got executed game actions %+v, want only the upload one", engine.executedGamePlan.Actions)
	}
}

// TestPlanItem_Description_StatesDirectionExplicitly covers the "Changes"
// side panel explicitly naming which side data is actually moving to/from
// (RomM or Ark) — added after a user reviewing a real sync session asked
// for exactly this, so "[upload]"/"[download]" jargon alone wasn't
// considered clear enough.
func TestPlanItem_Description_StatesDirectionExplicitly(t *testing.T) {
	cases := []struct {
		name   string
		action model.SyncAction
		want   string
	}{
		{
			name:   "upload succeeded goes into RomM",
			action: model.SyncAction{Decision: model.DecisionUpload, Platform: "gba", Status: model.ActionSucceeded},
			want:   "gba (into RomM) -> succeeded",
		},
		{
			name:   "download succeeded goes into Ark",
			action: model.SyncAction{Decision: model.DecisionDownload, Platform: "gba", Status: model.ActionSucceeded},
			want:   "gba (into Ark) -> succeeded",
		},
		{
			name:   "delete removes from Ark",
			action: model.SyncAction{Decision: model.DecisionDelete, Platform: "psx", Status: model.ActionSucceeded},
			want:   "psx (removed from Ark) -> succeeded",
		},
		{
			name:   "no_op has no direction to state",
			action: model.SyncAction{Decision: model.DecisionNoOp, Platform: "snes", Status: model.ActionSucceeded},
			want:   "snes -> succeeded",
		},
		{
			name:   "pending conflict has no direction yet",
			action: model.SyncAction{Decision: model.DecisionConflict, Platform: "gbc", Conflict: &model.Conflict{Resolution: model.ResolutionPending}},
			want:   "gbc",
		},
		{
			name: "conflict resolved keep-local goes into RomM",
			action: model.SyncAction{
				Decision: model.DecisionConflict, Platform: "gbc", Status: model.ActionSucceeded,
				Conflict: &model.Conflict{Resolution: model.ResolutionKeepLocal},
			},
			want: "gbc (into RomM) -> succeeded",
		},
		{
			name: "conflict resolved keep-remote goes into Ark",
			action: model.SyncAction{
				Decision: model.DecisionConflict, Platform: "gbc", Status: model.ActionSucceeded,
				Conflict: &model.Conflict{Resolution: model.ResolutionKeepRemote},
			},
			want: "gbc (into Ark) -> succeeded",
		},
		{
			name:   "conflict decision with no Conflict pointer has no direction",
			action: model.SyncAction{Decision: model.DecisionConflict, Platform: "gbc"},
			want:   "gbc",
		},
		{
			name:   "failed action includes its error",
			action: model.SyncAction{Decision: model.DecisionUpload, Platform: "gba", Status: model.ActionFailed, Err: "disk full"},
			want:   "gba (into RomM) -> failed: disk full",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := planItem{action: tc.action}
			if got := item.Description(); got != tc.want {
				t.Errorf("Description() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPlanItem_FilterValue_ReturnsGameName(t *testing.T) {
	item := planItem{action: model.SyncAction{Game: "Chrono Trigger"}}
	if got := item.FilterValue(); got != "Chrono Trigger" {
		t.Fatalf("FilterValue() = %q, want %q", got, "Chrono Trigger")
	}
}

// gameSidePanelTitles is sidePanelTitles's games counterpart.
func gameSidePanelTitles(m Model) []string {
	items := m.sidePanel.Items()
	titles := make([]string, len(items))
	for i, it := range items {
		titles[i] = it.(gamePlanItem).Title()
	}
	return titles
}

// TestGameSidePanelVisible_ShowsOnlySucceededTransfers is the games phase's
// counterpart to TestSidePanelVisible_ShowsNoLocalFileDiscoveries/
// TestSync_SidePanel_HidesSkippedAndFailed_ShowsSucceeded. It also covers the
// games-specific DecisionNoOp case, which has no save-side equivalent: a real
// games plan carries one DecisionNoOp action per ROM already present on both
// sides, and the executor marks every one of those ActionSucceeded too — so
// filtering on Status alone (as sidePanelVisible briefly did during this
// fix's own development) would flood the panel with no-op noise instead of
// just the real transfers.
func TestGameSidePanelVisible_ShowsOnlySucceededTransfers(t *testing.T) {
	cases := []struct {
		name string
		a    model.GameAction
		want bool
	}{
		{name: "succeeded upload is shown", a: model.GameAction{Decision: model.DecisionUpload, Status: model.ActionSucceeded}, want: true},
		{name: "succeeded download is shown", a: model.GameAction{Decision: model.DecisionDownload, Status: model.ActionSucceeded}, want: true},
		{name: "succeeded no_op stays hidden", a: model.GameAction{Decision: model.DecisionNoOp, Status: model.ActionSucceeded}, want: false},
		{name: "failed upload stays hidden", a: model.GameAction{Decision: model.DecisionUpload, Status: model.ActionFailed}, want: false},
		{name: "skipped download stays hidden", a: model.GameAction{Decision: model.DecisionDownload, Status: model.ActionSkipped}, want: false},
		{name: "still pending upload stays hidden", a: model.GameAction{Decision: model.DecisionUpload, Status: model.ActionPending}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := gameSidePanelVisible(tc.a); got != tc.want {
				t.Errorf("gameSidePanelVisible(%+v) = %v, want %v", tc.a, got, tc.want)
			}
		})
	}
}

// TestGamePlanItem_Description_StatesDirectionExplicitly is
// TestPlanItem_Description_StatesDirectionExplicitly's games counterpart.
func TestGamePlanItem_Description_StatesDirectionExplicitly(t *testing.T) {
	cases := []struct {
		name   string
		action model.GameAction
		want   string
	}{
		{
			name:   "upload succeeded goes into RomM",
			action: model.GameAction{Decision: model.DecisionUpload, Platform: "gba", Status: model.ActionSucceeded},
			want:   "gba (into RomM) -> succeeded",
		},
		{
			name:   "download succeeded goes into Ark",
			action: model.GameAction{Decision: model.DecisionDownload, Platform: "gba", Status: model.ActionSucceeded},
			want:   "gba (into Ark) -> succeeded",
		},
		{
			name:   "no_op decision has no direction",
			action: model.GameAction{Decision: model.DecisionNoOp, Platform: "snes", Status: model.ActionSucceeded},
			want:   "snes -> succeeded",
		},
		{
			name:   "failed action includes its error",
			action: model.GameAction{Decision: model.DecisionUpload, Platform: "gba", Status: model.ActionFailed, Err: "disk full"},
			want:   "gba (into RomM) -> failed: disk full",
		},
		{
			name:   "still-pending action has no status suffix",
			action: model.GameAction{Decision: model.DecisionUpload, Platform: "gba", Status: model.ActionPending},
			want:   "gba (into RomM)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := gamePlanItem{action: tc.action}
			if got := item.Description(); got != tc.want {
				t.Errorf("Description() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGamePlanItem_FilterValue_ReturnsGameName(t *testing.T) {
	item := gamePlanItem{action: model.GameAction{Game: "Zelda.zip"}}
	if got := item.FilterValue(); got != "Zelda.zip" {
		t.Fatalf("FilterValue() = %q, want %q", got, "Zelda.zip")
	}
}

// TestSync_GamesPhase_SidePanelShowsSucceededTransfersOnly is the end-to-end
// regression test for the 2026-11-03 user report: running `sync -g` left the
// "Changes" side panel saying "No items" for the entire games/ROM phase, even
// though the transcript streamed plenty of successes — the games phase never
// touched the side panel at all (it only existed for the save phase). Fixed
// by onSyncGamesProgress appending gameSidePanelVisible actions the same way
// onSyncProgress already does for saves.
func TestSync_GamesPhase_SidePanelShowsSucceededTransfersOnly(t *testing.T) {
	gamePlan := &model.GamePlan{
		Actions: []model.GameAction{
			{Decision: model.DecisionNoOp, Game: "Alien 3 (USA, Europe)", Platform: "gba", Status: model.ActionPending},
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "gba", Status: model.ActionPending},
			{Decision: model.DecisionDownload, Game: "Metroid Fusion.zip", Platform: "gba", Status: model.ActionPending},
		},
	}
	engine := &fakeSyncEngine{
		buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}},
		gamePlan:    &syncengine.GameBuildResult{Plan: gamePlan},
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync -g")
	m = runCmd(t, m, cmd)

	titles := gameSidePanelTitles(m)
	if len(titles) != 2 {
		t.Fatalf("side panel titles = %v, want exactly the two real transfers (no_op excluded)", titles)
	}
	if !strings.Contains(titles[0], "Zelda.zip") || !strings.Contains(titles[1], "Metroid Fusion.zip") {
		t.Fatalf("side panel titles = %v, want Zelda's upload then Metroid's download", titles)
	}

	descriptions := make([]string, len(m.sidePanel.Items()))
	for i, it := range m.sidePanel.Items() {
		descriptions[i] = it.(gamePlanItem).Description()
	}
	if !strings.Contains(descriptions[0], "into RomM") {
		t.Errorf("upload description = %q, want it to say the data went into RomM", descriptions[0])
	}
	if !strings.Contains(descriptions[1], "into Ark") {
		t.Errorf("download description = %q, want it to say the data went into Ark", descriptions[1])
	}
}
