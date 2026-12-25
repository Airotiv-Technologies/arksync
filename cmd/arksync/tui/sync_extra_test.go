package tui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"arksync/internal/cardmarker"
	"arksync/internal/conflict"
	"arksync/internal/model"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

// TestNewRealEngine_BuildsWithoutNetworkCall covers newRealEngine's
// production wiring directly: rommclient.NewClientFromConfig and
// syncengine.New are both pure construction (no network/IO), so this is safe
// to call for real rather than needing a fake, same as cmd/arksync's own
// equivalent tests for its SyncEngine builder. Exercises both the
// cfg.DeviceID != "" and deviceName != "" branches.
func TestNewRealEngine_BuildsWithoutNetworkCall(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234", DeviceID: "dev-1"}

	engine, err := newRealEngine(cfg, t.TempDir(), "my-device")
	if err != nil {
		t.Fatalf("newRealEngine: %v", err)
	}
	if engine == nil {
		t.Fatal("expected a non-nil engine")
	}
}

// TestNewRealEngine_InvalidConfig_ReturnsError covers newRealEngine's own
// rommclient.NewClientFromConfig error branch.
func TestNewRealEngine_InvalidConfig_ReturnsError(t *testing.T) {
	_, err := newRealEngine(&rommclient.Config{}, t.TempDir(), "")
	if err == nil {
		t.Fatal("expected an error for a config with no URL/token")
	}
}

// TestResolveEngineBuilder_DefaultsToRealEngine_WhenNotInjected covers the
// m.newEngine == nil fallback (every other test injects a fake).
func TestResolveEngineBuilder_DefaultsToRealEngine_WhenNotInjected(t *testing.T) {
	m := New()
	builder := m.resolveEngineBuilder()

	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}
	engine, err := builder(cfg, t.TempDir(), "")
	if err != nil {
		t.Fatalf("builder(): %v", err)
	}
	if engine == nil {
		t.Fatal("expected a non-nil engine")
	}
}

func TestParseSyncArgs_GamesFlag_ShortEqualsForm(t *testing.T) {
	opts, err := parseSyncArgs([]string{"-g=snes"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.onlyGames || !equalStrings(opts.gamesPlatforms, []string{"snes"}) {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
}

func TestParseSyncArgs_AllFlag_LongEqualsForm(t *testing.T) {
	opts, err := parseSyncArgs([]string{"--all=romm"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.allDirection != "romm" {
		t.Fatalf("got allDirection %q, want %q", opts.allDirection, "romm")
	}
}

func TestParseSyncArgs_UnexpectedPositionalArgument_Errors(t *testing.T) {
	if _, err := parseSyncArgs([]string{"extra"}); err == nil {
		t.Fatal("expected an unexpected-argument error")
	}
}

func TestParseSyncArgs_AllWithMultipleOrigins_Errors(t *testing.T) {
	if _, err := parseSyncArgs([]string{"--all", "romm", "ark"}); err == nil {
		t.Fatal("expected an error for more than one --all origin")
	}
}

func TestParseSyncArgs_SavesOnlyUnknownPlatformType_Errors(t *testing.T) {
	if _, err := parseSyncArgs([]string{"-s", "not-a-real-platform"}); err == nil {
		t.Fatal("expected an unknown-platform-type error")
	}
}

// TestSync_CardFlag_PointsToAFile_ReportsError covers startSync's --card
// validation when the path exists but isn't a directory — distinct from
// TestSync_CardFlag_UnusablePath_ReportsError, which covers a path that
// doesn't exist at all.
func TestSync_CardFlag_PointsToAFile_ReportsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	m := New()
	m.configPath = path

	m, cmd := m.dispatch("sync --card " + path) // path is a file, not a directory
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "is not usable") {
		t.Fatalf("transcript = %q, want an unusable --card error", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "not a directory") {
		t.Fatalf("transcript = %q, want it to explain the path is not a directory", m.transcriptContent)
	}
}

// TestSync_CardMarker_NamesUnknownUser_WarnsAndFallsBackToPrompt covers
// startSync's resolution.Warnings loop: a marker naming a username with no
// usable local account produces a warning but still falls back to the
// normal (ambiguous, 2+ usable accounts) multi-select prompt instead of
// failing outright.
func TestSync_CardMarker_NamesUnknownUser_WarnsAndFallsBackToPrompt(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")

	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}}}
	m := New().withFakeSyncSavedConfig(t, cfg, engine)
	cardDir := t.TempDir()
	m.detectCard = func() (string, error) { return cardDir, nil }

	if err := cardmarker.Save(cardDir, []string{"carol"}); err != nil {
		t.Fatalf("setup cardmarker.Save: %v", err)
	}

	m, _ = m.dispatch("sync")

	if !strings.Contains(m.transcriptContent, "carol") {
		t.Fatalf("transcript = %q, want a warning mentioning the unusable marker username", m.transcriptContent)
	}
	if m.prompt == nil {
		t.Fatal("expected a fallback account picker once the marker alone couldn't resolve it")
	}
}

// TestSync_CardOwnersPrompt_MarkerSaveFails_WarnsButContinues covers
// startCardOwnersPrompt's cardmarker.Save error branch: the chosen
// username(s) must still be used to continue the sync even when persisting
// the marker for next time fails.
func TestSync_CardOwnersPrompt_MarkerSaveFails_WarnsButContinues(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")

	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}}}
	m := New().withFakeSyncSavedConfig(t, cfg, engine)
	missingCardDir := filepath.Join(t.TempDir(), "does-not-exist")
	m.detectCard = func() (string, error) { return missingCardDir, nil }

	m, _ = m.dispatch("sync")
	if m.prompt == nil {
		t.Fatal("expected the multi-select account picker")
	}

	m, cmd := m.selectMultiPromptOptionsCmd(t, "alice")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "could not") && !strings.Contains(m.transcriptContent, "marker") {
		t.Fatalf("transcript = %q, want a warning about the marker failing to save", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Nothing to sync") {
		t.Fatalf("transcript = %q, want the sync to have continued despite the marker-save failure", m.transcriptContent)
	}
}

// TestFinishMultiUserStep_UnresolvableAccount_SkipsAndContinues covers
// finishMultiUserStep's own resolveAccountConfigForUsername error branch
// directly: an unknown username in the queue must be reported and skipped
// rather than stopping the rest of MAR01.4's queue — exercised here against
// m.multiUser set up directly (white-box), since the normal account-picker
// flow can never itself produce an unresolvable username (its candidates are
// always already-usable accounts of the same cfg).
func TestFinishMultiUserStep_UnresolvableAccount_SkipsAndContinues(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.local"}
	cfg.SetAccount("bob", 2, "rmm_bob")
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}}}

	m := New()
	m.newEngine = func(cfg *rommclient.Config, cardPath, deviceName string) (syncEngine, error) { return engine, nil }
	m.multiUser = &multiUserQueue{
		cfgPath:   filepath.Join(t.TempDir(), "config.json"),
		cfg:       cfg,
		cardPath:  t.TempDir(),
		opts:      &syncArgs{},
		remaining: []string{"ghost", "bob"},
	}

	m, cmd := m.finishMultiUserStep()
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "ghost") {
		t.Fatalf("transcript = %q, want the unresolvable username reported", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Nothing to sync") {
		t.Fatalf("transcript = %q, want the queue to have continued to bob's run", m.transcriptContent)
	}
}

// TestSync_EngineBuildFails_ReportsErrorAndClearsSync covers
// continueStartSync's engine-build error branch.
func TestSync_EngineBuildFails_ReportsErrorAndClearsSync(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	m := New()
	m.configPath = path
	m.detectCard = func() (string, error) { return t.TempDir(), nil }
	m.newEngine = func(cfg *rommclient.Config, cardPath, deviceName string) (syncEngine, error) {
		return nil, errors.New("engine build failed")
	}

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "engine build failed") {
		t.Fatalf("transcript = %q, want the engine-build error", m.transcriptContent)
	}
	if m.sync != nil {
		t.Fatal("expected no sync left in progress")
	}
}

// TestSync_EnsureDeviceFails_ReportsError covers buildPlanCmd's
// EnsureDevice error branch.
func TestSync_EnsureDeviceFails_ReportsError(t *testing.T) {
	engine := &fakeSyncEngine{ensureDeviceErr: errors.New("ensure device failed")}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "ensure device failed") {
		t.Fatalf("transcript = %q, want the EnsureDevice error", m.transcriptContent)
	}
	if m.sync != nil {
		t.Fatal("expected no sync left in progress")
	}
}

// TestSync_BuildPlanFails_ReportsError covers buildPlanCmd's BuildPlan error
// branch.
func TestSync_BuildPlanFails_ReportsError(t *testing.T) {
	engine := &fakeSyncEngine{buildErr: errors.New("build plan failed")}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "build plan failed") {
		t.Fatalf("transcript = %q, want the BuildPlan error", m.transcriptContent)
	}
	if m.sync != nil {
		t.Fatal("expected no sync left in progress")
	}
}

// TestOnSyncBuilt_NoSyncInFlight_IsANoOp covers onSyncBuilt's own defensive
// m.sync == nil guard.
func TestOnSyncBuilt_NoSyncInFlight_IsANoOp(t *testing.T) {
	m := New()
	updated, cmd := m.Update(syncBuildMsg{result: &syncengine.BuildResult{Plan: &model.SyncPlan{}}})
	m2 := updated.(Model)
	if cmd != nil {
		t.Fatal("expected no command when no sync is in flight")
	}
	if m2.sync != nil {
		t.Fatal("expected sync to stay nil")
	}
}

// TestSync_PersistDeviceIDFails_WarnsButContinues covers onSyncBuilt's own
// SaveConfig error branch when persisting a newly-registered device ID.
func TestSync_PersistDeviceIDFails_WarnsButContinues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	chmodReadOnly(t, path)

	engine := &fakeSyncEngine{
		device:      model.Device{ID: "dev-99"},
		buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}},
	}
	m := New().withFakeSyncConfig(t, path, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "permission denied") {
		t.Fatalf("transcript = %q, want a permission-denied warning", m.transcriptContent)
	}
	if !strings.Contains(m.transcriptContent, "Nothing to sync") {
		t.Fatalf("transcript = %q, want the sync to have continued despite the failed persist", m.transcriptContent)
	}
}

// TestSync_BuildResultWarnings_AreReported covers onSyncBuilt's own
// msg.result.Warnings loop.
func TestSync_BuildResultWarnings_AreReported(t *testing.T) {
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{
		Plan:     &model.SyncPlan{},
		Warnings: []error{errors.New("plan warning: something odd")},
	}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "plan warning: something odd") {
		t.Fatalf("transcript = %q, want the build-result warning", m.transcriptContent)
	}
}

// TestSync_OnlySavesFlag_NothingToSync_SkipsGamesPhaseEntirely covers
// onSyncBuilt's onlySaves branch when there's nothing to sync at all: the
// games phase must never even start (not just finish with nothing to do),
// unlike plain "sync" with an empty save plan.
func TestSync_OnlySavesFlag_NothingToSync_SkipsGamesPhaseEntirely(t *testing.T) {
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync -s")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "Nothing to sync") {
		t.Fatalf("transcript = %q, want \"Nothing to sync.\"", m.transcriptContent)
	}
	if engine.executedGamePlan != nil {
		t.Fatal("expected the games phase to never run at all for -s")
	}
}

// TestSync_DryRun_EmptyPlan_ReportsNothingToSync covers formatDryRunPlan's
// own empty-plan branch.
func TestSync_DryRun_EmptyPlan_ReportsNothingToSync(t *testing.T) {
	engine := &fakeSyncEngine{buildResult: &syncengine.BuildResult{Plan: &model.SyncPlan{}}}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync --dry-run")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "nothing to sync") {
		t.Fatalf("transcript = %q, want the dry-run nothing-to-sync message", m.transcriptContent)
	}
}

// TestRefreshPlanItems_NoSync_ClearsSidePanel covers refreshPlanItems's own
// "no sync in progress" branch — every other test calls it with m.sync (and
// its plan) already set.
func TestRefreshPlanItems_NoSync_ClearsSidePanel(t *testing.T) {
	m := New()
	m.sidePanel.SetItems([]list.Item{planItem{index: 0, action: model.SyncAction{Game: "stale"}}})

	m = m.refreshPlanItems()

	if len(m.sidePanel.Items()) != 0 {
		t.Fatalf("sidePanel.Items() = %v, want empty", m.sidePanel.Items())
	}
}

// TestAnnounceSyncStart_NonTransferDecision_SendsNothing covers
// announceSyncStart's own "not an upload/download" branch — a pending
// no_op/delete/conflict action must never be announced as "about to start".
func TestAnnounceSyncStart_NonTransferDecision_SendsNothing(t *testing.T) {
	events := make(chan tea.Msg, 1)
	announceSyncStart(events, []model.SyncAction{{Status: model.ActionPending, Decision: model.DecisionNoOp}}, 0)

	select {
	case msg := <-events:
		t.Fatalf("expected no event sent for a non-transfer decision, got %v", msg)
	default:
	}
}

func TestActionForPlanItem_NoSync_ReturnsNil(t *testing.T) {
	m := New()
	if got := m.actionForPlanItem(planItem{index: 0}); got != nil {
		t.Fatalf("got %+v, want nil", got)
	}
}

func TestTryResolveSelectedConflict_NoSync_ReturnsNotOK(t *testing.T) {
	m := New()
	_, cmd, ok := m.tryResolveSelectedConflict()
	if ok || cmd != nil {
		t.Fatalf("got ok=%v cmd=%v, want ok=false cmd=nil", ok, cmd)
	}
}

func TestTryResolveSelectedConflict_NothingSelected_ReturnsNotOK(t *testing.T) {
	m := New()
	m.sync = &syncFlow{}

	_, _, ok := m.tryResolveSelectedConflict()
	if ok {
		t.Fatal("expected ok=false with nothing selected in the side panel")
	}
}

func TestTryResolveSelectedConflict_SelectedNotPendingConflict_ReturnsNotOK(t *testing.T) {
	m := New()
	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Mario"}}}
	m.sync = &syncFlow{plan: plan}
	m.sidePanel.SetItems([]list.Item{planItem{index: 0, action: plan.Actions[0]}})

	_, _, ok := m.tryResolveSelectedConflict()
	if ok {
		t.Fatal("expected ok=false when the selected item isn't a pending conflict")
	}
}

func TestApplyConflictResolution_UnexpectedAnswer_ReportsError(t *testing.T) {
	m := New()
	plan := conflictPlan()
	action := &plan.Actions[0]

	m, cmd := m.applyConflictResolution(action, "not-a-real-choice")
	if cmd != nil {
		t.Fatal("expected no command")
	}
	if !strings.Contains(m.transcriptContent, "not-a-real-choice") {
		t.Fatalf("transcript = %q, want the unexpected-answer error", m.transcriptContent)
	}
}

func TestApplyConflictResolution_ActionHasNoConflict_ReportsError(t *testing.T) {
	m := New()
	action := &model.SyncAction{Decision: model.DecisionUpload, Game: "Mario"} // Conflict left nil

	m, cmd := m.applyConflictResolution(action, "keep-local")
	if cmd != nil {
		t.Fatal("expected no command")
	}
	if !strings.Contains(m.transcriptContent, "no pending conflict") {
		t.Fatalf("transcript = %q, want conflict.Apply's own error", m.transcriptContent)
	}
}

func TestResolveAllConflicts_NoConflictsPending_ReportsIt(t *testing.T) {
	m := New()
	m.sync = &syncFlow{plan: &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionUpload}}}}

	m, cmd := m.resolveAllConflicts(conflict.PolicyKeepLocal)
	if cmd != nil {
		t.Fatal("expected no command")
	}
	if !strings.Contains(m.transcriptContent, "no conflicts to resolve") {
		t.Fatalf("transcript = %q, want the no-conflicts-pending message", m.transcriptContent)
	}
}

func TestResolveAllConflicts_ResolveFails_ReportsError(t *testing.T) {
	m := New()
	m.sync = &syncFlow{plan: conflictPlan()}

	// PolicyAsk with a nil PromptFunc is conflict.Resolve's own error case —
	// unreachable through dispatch (which only ever passes
	// Keep{Local,Remote}/Skip for "*-all"), so called directly here.
	m, cmd := m.resolveAllConflicts(conflict.PolicyAsk)
	if cmd != nil {
		t.Fatal("expected no command")
	}
	if !strings.Contains(m.transcriptContent, "PolicyAsk") {
		t.Fatalf("transcript = %q, want conflict.Resolve's own error", m.transcriptContent)
	}
}

func TestAnnounceSyncStart_IndexOutOfRange_SendsNothing(t *testing.T) {
	events := make(chan tea.Msg, 1)
	announceSyncStart(events, nil, 0)

	select {
	case msg := <-events:
		t.Fatalf("expected no event sent for an out-of-range index, got %v", msg)
	default:
	}
}

// TestOnSyncProgress_PendingAction_NoSyncInFlight_ReturnsNilCmd covers
// onSyncProgress's own m.sync == nil guard in its "about to start" branch.
func TestOnSyncProgress_PendingAction_NoSyncInFlight_ReturnsNilCmd(t *testing.T) {
	m := New()
	updated, cmd := m.Update(syncProgressMsg{action: model.SyncAction{Status: model.ActionPending, Decision: model.DecisionUpload}})
	m2 := updated.(Model)
	if cmd != nil {
		t.Fatal("expected no command when no sync is in flight")
	}
	if m2.sync != nil {
		t.Fatal("expected sync to stay nil")
	}
}

// TestOnSyncProgress_FinishedAction_NoSyncInFlight_ReturnsNilCmd covers the
// same guard in the "just finished" branch.
func TestOnSyncProgress_FinishedAction_NoSyncInFlight_ReturnsNilCmd(t *testing.T) {
	m := New()
	updated, cmd := m.Update(syncProgressMsg{action: model.SyncAction{Status: model.ActionSucceeded, Decision: model.DecisionUpload}})
	m2 := updated.(Model)
	if cmd != nil {
		t.Fatal("expected no command when no sync is in flight")
	}
	if m2.sync != nil {
		t.Fatal("expected sync to stay nil")
	}
}

func TestOnSyncDone_NoSyncInFlight_ReturnsNilCmd(t *testing.T) {
	m := New()
	updated, cmd := m.Update(syncDoneMsg{})
	m2 := updated.(Model)
	if cmd != nil {
		t.Fatal("expected no command when no sync is in flight")
	}
	if m2.sync != nil {
		t.Fatal("expected sync to stay nil")
	}
}

// TestSync_ExecuteFails_ReportsErrorAndStillRunsGamesPhase covers onSyncDone's
// msg.err != nil branch.
func TestSync_ExecuteFails_ReportsErrorAndStillRunsGamesPhase(t *testing.T) {
	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Mario", Platform: "snes"}}}
	engine := &fakeSyncEngine{
		buildResult: &syncengine.BuildResult{Plan: plan},
		executeErr:  errors.New("execute failed"),
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "execute failed") {
		t.Fatalf("transcript = %q, want the execute error", m.transcriptContent)
	}
	if m.sync != nil {
		t.Fatal("expected sync to be cleared")
	}
	if !strings.Contains(m.transcriptContent, "Syncing games") {
		t.Fatalf("transcript = %q, want the games phase to have still run", m.transcriptContent)
	}
}

// TestSync_GamesExecuteFails_ReportsError covers startGamesSync's
// ExecuteGamesWithProgress error branch — distinct from
// TestSync_GamesPhaseFailure_IsReportedNotFatal, which covers BuildGamePlan
// failing instead.
func TestSync_GamesExecuteFails_ReportsError(t *testing.T) {
	gamePlan := &model.GamePlan{Actions: []model.GameAction{{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"}}}
	engine := &fakeSyncEngine{
		buildResult:    &syncengine.BuildResult{Plan: &model.SyncPlan{}},
		gamePlan:       &syncengine.GameBuildResult{Plan: gamePlan},
		gameExecuteErr: errors.New("games execute boom"),
	}
	m := New().withFakeSync(t, engine)

	m, cmd := m.dispatch("sync")
	m = runCmd(t, m, cmd)

	if !strings.Contains(m.transcriptContent, "games execute boom") {
		t.Fatalf("transcript = %q, want the games-execute error", m.transcriptContent)
	}
}

// TestOnSyncGamesProgress_FailedAction_IncludesErrorInLine covers
// onSyncGamesProgress's own Err-appending branch for a finished action.
func TestOnSyncGamesProgress_FailedAction_IncludesErrorInLine(t *testing.T) {
	m := New()
	events := make(chan tea.Msg, 1)

	updated, _ := m.Update(syncGamesProgressMsg{
		action: model.GameAction{Decision: model.DecisionUpload, Game: "Mario.zip", Platform: "snes", Status: model.ActionFailed, Err: "disk full"},
		events: events,
	})
	m = updated.(Model)

	if !strings.Contains(m.transcriptContent, "disk full") {
		t.Fatalf("transcript = %q, want the game action's error included", m.transcriptContent)
	}
}
