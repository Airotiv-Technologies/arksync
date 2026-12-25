package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"arksync/internal/cardmarker"
	"arksync/internal/i18n"
	"arksync/internal/model"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"
)

// fakeEngine implements SyncEngine for orchestration tests, so cmdSync's
// call order (EnsureDevice -> BuildPlan -> Resolve -> Execute) and error
// handling can be exercised without a real RomM server or EASYROMS card —
// see engine_iface.go's doc comment for why this local interface exists.
type fakeEngine struct {
	ensureDevice  func(ctx context.Context) (model.Device, error)
	buildPlan     func(ctx context.Context) (*syncengine.BuildResult, error)
	execute       func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error)
	buildGamePlan func(ctx context.Context) (*syncengine.GameBuildResult, error)
	executeGames  func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error)

	callOrder *[]string
}

func (f *fakeEngine) EnsureDevice(ctx context.Context) (model.Device, error) {
	if f.callOrder != nil {
		*f.callOrder = append(*f.callOrder, "EnsureDevice")
	}
	return f.ensureDevice(ctx)
}

func (f *fakeEngine) BuildPlan(ctx context.Context) (*syncengine.BuildResult, error) {
	if f.callOrder != nil {
		*f.callOrder = append(*f.callOrder, "BuildPlan")
	}
	return f.buildPlan(ctx)
}

func (f *fakeEngine) Execute(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
	if f.callOrder != nil {
		*f.callOrder = append(*f.callOrder, "Execute")
	}
	return f.execute(ctx, plan)
}

// BuildGamePlan/ExecuteGames default to an empty, no-op game plan/result
// when a test doesn't care about games sync at all (most of this file's
// existing tests predate COR01.2's wiring) — only tests that explicitly set
// buildGamePlan/executeGames exercise the games phase.
func (f *fakeEngine) BuildGamePlan(ctx context.Context) (*syncengine.GameBuildResult, error) {
	if f.callOrder != nil {
		*f.callOrder = append(*f.callOrder, "BuildGamePlan")
	}
	if f.buildGamePlan == nil {
		return &syncengine.GameBuildResult{Plan: &model.GamePlan{}}, nil
	}
	return f.buildGamePlan(ctx)
}

func (f *fakeEngine) ExecuteGames(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
	if f.callOrder != nil {
		*f.callOrder = append(*f.callOrder, "ExecuteGames")
	}
	if f.executeGames == nil {
		return &syncengine.GameExecuteResult{}, nil
	}
	return f.executeGames(ctx, plan)
}

func planWithOneConflict() *model.SyncPlan {
	return &model.SyncPlan{
		Device: model.Device{ID: "dev-1", SessionID: 7},
		Actions: []model.SyncAction{
			{
				Decision: model.DecisionConflict,
				Game:     "Super Metroid.zip",
				Platform: "snes",
				RomID:    2,
				Slot:     "default",
				Conflict: &model.Conflict{
					Game: "Super Metroid.zip", Platform: "snes", RomID: 2, Slot: "default",
					RemoteModifiedAt: time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC),
					Resolution:       model.ResolutionPending,
				},
			},
		},
	}
}

func planWithUploadAndDownload() *model.SyncPlan {
	return &model.SyncPlan{
		Device: model.Device{ID: "dev-1", SessionID: 7},
		Actions: []model.SyncAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes", RomID: 1, Slot: "default", Status: model.ActionPending},
			{Decision: model.DecisionDownload, Game: "Metroid.zip", Platform: "snes", RomID: 2, Slot: "default", Status: model.ActionPending},
		},
	}
}

func newTestDeps(stdout, stderr *bytes.Buffer, engine SyncEngine) syncRunDeps {
	return syncRunDeps{
		engine:       engine,
		stdout:       stdout,
		stderr:       stderr,
		promptIn:     strings.NewReader(""),
		isTerminal:   func() bool { return false },
		saveDeviceID: func(string) error { return nil },
	}
}

func TestRunSync_DryRun_NeverCallsExecute(t *testing.T) {
	var order []string
	eng := &fakeEngine{
		callOrder:    &order,
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithOneConflict(), LogPath: "/tmp/log.json"}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			t.Fatal("Execute must not be called in --dry-run mode")
			return nil, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{dryRun: true}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if got, want := strings.Join(order, ","), "EnsureDevice,BuildPlan,BuildGamePlan"; got != want {
		t.Fatalf("got call order %q, want %q", got, want)
	}
	if !strings.Contains(stdout.String(), "Dry run") {
		t.Fatalf("expected a dry-run banner in output: %s", stdout.String())
	}
}

func TestRunSync_CallOrder_EnsureDeviceThenBuildPlanThenExecute(t *testing.T) {
	var order []string
	eng := &fakeEngine{
		callOrder:    &order,
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithUploadAndDownload(), LogPath: "/tmp/plan.json"}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			for i := range plan.Actions {
				plan.Actions[i].Status = model.ActionSucceeded
			}
			return &syncengine.ExecuteResult{LogPath: "/tmp/exec.json", Succeeded: 2}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if got, want := strings.Join(order, ","), "EnsureDevice,BuildPlan,BuildGamePlan,Execute,ExecuteGames"; got != want {
		t.Fatalf("got call order %q, want %q", got, want)
	}
}

func TestRunSync_ConflictAskWithNoTTY_FailsWithoutExecuting(t *testing.T) {
	executed := false
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithOneConflict()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			executed = true
			return &syncengine.ExecuteResult{}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng) // isTerminal() == false
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitConflictsUnresolved {
		t.Fatalf("got exit code %d, want %d (ExitConflictsUnresolved)", code, ExitConflictsUnresolved)
	}
	if executed {
		t.Fatal("Execute must not be called when a conflict can't be resolved non-interactively")
	}
	if !strings.Contains(stderr.String(), "conflict") {
		t.Fatalf("expected a clear conflict-related error on stderr: %s", stderr.String())
	}
}

func TestRunSync_ConflictKeepLocalPolicy_ResolvesAndExecutes(t *testing.T) {
	var executedPlan *model.SyncPlan
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithOneConflict()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			executedPlan = plan
			return &syncengine.ExecuteResult{Succeeded: 1}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{onConflict: "keep-local"}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if executedPlan == nil {
		t.Fatal("Execute was never called")
	}
	if executedPlan.Actions[0].Decision != model.DecisionUpload {
		t.Fatalf("expected conflict.Resolve to switch Decision to upload for keep-local, got %q", executedPlan.Actions[0].Decision)
	}
	if executedPlan.Actions[0].Conflict.Resolution != model.ResolutionKeepLocal {
		t.Fatalf("expected Conflict.Resolution to be keep_local, got %q", executedPlan.Actions[0].Conflict.Resolution)
	}
}

func TestRunSync_InvalidOnConflictValue_IsGeneralError(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			t.Fatal("BuildPlan must not be called when --on-conflict is invalid")
			return nil, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			t.Fatal("Execute must not be called when --on-conflict is invalid")
			return nil, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{onConflict: "bogus"}, deps)

	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}

func TestRunSync_APIErrorFromBuildPlan_MapsToNetworkError(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return nil, &rommclient.APIError{Kind: rommclient.KindServer, Op: "ListROMs", StatusCode: 500}
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitNetworkError {
		t.Fatalf("got exit code %d, want %d (ExitNetworkError)", code, ExitNetworkError)
	}
}

func TestRunSync_GenericErrorFromEnsureDevice_MapsToGeneralError(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{}, errors.New("boom") },
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}

func TestRunSync_ExecuteReportsFailedActions_MapsToGeneralError(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithUploadAndDownload()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{Succeeded: 1, Failed: 1}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d (one failed action should not be exit 0)", code, ExitGeneralError)
	}
}

// gamePlanWithUploadAndDownload mirrors planWithUploadAndDownload but for
// games — used by COR01.2's regression tests below.
func gamePlanWithUploadAndDownload() *model.GamePlan {
	return &model.GamePlan{
		Actions: []model.GameAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes", Status: model.ActionPending},
			{Decision: model.DecisionDownload, Game: "Metroid.zip", Platform: "snes", RomID: 2, Status: model.ActionPending},
		},
	}
}

// TestRunSync_CallsBuildGamePlanAndExecuteGames is COR01.2's regression
// test: before this fix, `sync` never called BuildGamePlan/ExecuteGames at
// all (confirmed by reading cmd/arksync/sync_cmd.go and the SyncEngine
// interface — neither method existed on it), so ROM sync silently never ran
// from the CLI even though internal/syncengine's implementation worked and
// was already covered by its own direct tests (SIN01.1/.3).
func TestRunSync_CallsBuildGamePlanAndExecuteGames(t *testing.T) {
	var executedGamePlan *model.GamePlan
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithUploadAndDownload()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{Succeeded: 2}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return &syncengine.GameBuildResult{Plan: gamePlanWithUploadAndDownload()}, nil
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			executedGamePlan = plan
			for i := range plan.Actions {
				plan.Actions[i].Status = model.ActionSucceeded
			}
			return &syncengine.GameExecuteResult{Succeeded: 2}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if executedGamePlan == nil {
		t.Fatal("ExecuteGames was never called")
	}
	if len(executedGamePlan.Actions) != 2 {
		t.Fatalf("ExecuteGames got %d actions, want 2", len(executedGamePlan.Actions))
	}
	if !strings.Contains(stdout.String(), "Games:") || !strings.Contains(stdout.String(), "Zelda.zip") {
		t.Fatalf("expected the games plan to be rendered in text output, got: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "Games succeeded: 2") {
		t.Fatalf("expected a games summary line, got: %s", stdout.String())
	}
}

// TestRunSync_GameFailure_MapsToGeneralError mirrors
// TestRunSync_ExecuteReportsFailedActions_MapsToGeneralError for games: a
// failed game action must not be silently swallowed as exit 0.
func TestRunSync_GameFailure_MapsToGeneralError(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: &model.SyncPlan{}}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return &syncengine.GameBuildResult{Plan: gamePlanWithUploadAndDownload()}, nil
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			return &syncengine.GameExecuteResult{Succeeded: 1, Failed: 1}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d (one failed game action should not be exit 0)", code, ExitGeneralError)
	}
}

// TestRunSync_BuildGamePlanFailure_IsWarningNotFatal: a games-plan build
// failure (e.g. a transient ListROMs hiccup) must not turn an otherwise
// successful save sync into a failed command — see runSync's own comment on
// why.
func TestRunSync_BuildGamePlanFailure_IsWarningNotFatal(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: &model.SyncPlan{}}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return nil, errors.New("listing RomM library: boom")
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			t.Fatal("ExecuteGames must not be called when BuildGamePlan failed")
			return nil, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitSuccess {
		t.Fatalf("a BuildGamePlan failure must not fail the overall sync; got exit code %d, stdout: %s", code, stdout.String())
	}
	if !strings.Contains(stdout.String(), "games: building game plan") {
		t.Fatalf("expected a games warning in output: %s", stdout.String())
	}
}

// TestRunSync_OnlyGames_SkipsSaveActions covers -g (opts.onlyGames) with no
// platform type: the save plan must still build (BuildPlan/Execute are both
// still called, matching the existing always-build-both-phases shape) but
// end up executing zero actions, while the games phase runs unaffected.
func TestRunSync_OnlyGames_SkipsSaveActions(t *testing.T) {
	var executedPlan *model.SyncPlan
	var executedGamePlan *model.GamePlan
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithUploadAndDownload()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			executedPlan = plan
			return &syncengine.ExecuteResult{}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return &syncengine.GameBuildResult{Plan: gamePlanWithUploadAndDownload()}, nil
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			executedGamePlan = plan
			return &syncengine.GameExecuteResult{Succeeded: len(plan.Actions)}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{onlyGames: true}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if len(executedPlan.Actions) != 0 {
		t.Fatalf("got %d executed save actions, want 0 (-g skips saves entirely)", len(executedPlan.Actions))
	}
	if len(executedGamePlan.Actions) != 2 {
		t.Fatalf("got %d executed game actions, want 2 (unfiltered)", len(executedGamePlan.Actions))
	}
}

// TestRunSync_OnlySaves_SkipsGameActions is -g's counterpart for -s
// (opts.onlySaves).
func TestRunSync_OnlySaves_SkipsGameActions(t *testing.T) {
	var executedPlan *model.SyncPlan
	var executedGamePlan *model.GamePlan
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithUploadAndDownload()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			executedPlan = plan
			return &syncengine.ExecuteResult{Succeeded: len(plan.Actions)}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return &syncengine.GameBuildResult{Plan: gamePlanWithUploadAndDownload()}, nil
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			executedGamePlan = plan
			return &syncengine.GameExecuteResult{}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{onlySaves: true}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if len(executedPlan.Actions) != 2 {
		t.Fatalf("got %d executed save actions, want 2 (unfiltered)", len(executedPlan.Actions))
	}
	if len(executedGamePlan.Actions) != 0 {
		t.Fatalf("got %d executed game actions, want 0 (-s skips games entirely)", len(executedGamePlan.Actions))
	}
}

// mixedPlatformPlan/mixedPlatformGamePlan give platform-filter tests two
// actions on different platforms, unlike planWithUploadAndDownload/
// gamePlanWithUploadAndDownload (both all-snes) which can't distinguish "no
// filter" from "filtered to the only platform present".
func mixedPlatformPlan() *model.SyncPlan {
	return &model.SyncPlan{
		Actions: []model.SyncAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"},
			{Decision: model.DecisionUpload, Game: "Metroid Fusion.zip", Platform: "gba"},
		},
	}
}

func mixedPlatformGamePlan() *model.GamePlan {
	return &model.GamePlan{
		Actions: []model.GameAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"},
			{Decision: model.DecisionUpload, Game: "Metroid Fusion.zip", Platform: "gba"},
		},
	}
}

func TestRunSync_OnlyGamesWithPlatform_FiltersToThatPlatform(t *testing.T) {
	var executedGamePlan *model.GamePlan
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: &model.SyncPlan{}}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return &syncengine.GameBuildResult{Plan: mixedPlatformGamePlan()}, nil
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			executedGamePlan = plan
			return &syncengine.GameExecuteResult{}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{onlyGames: true, gamesPlatforms: []string{"gba"}}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if len(executedGamePlan.Actions) != 1 || executedGamePlan.Actions[0].Platform != "gba" {
		t.Fatalf("got executed game actions %+v, want only the gba one", executedGamePlan.Actions)
	}
}

func TestRunSync_OnlySavesWithPlatform_FiltersToThatPlatform(t *testing.T) {
	var executedPlan *model.SyncPlan
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: mixedPlatformPlan()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			executedPlan = plan
			return &syncengine.ExecuteResult{}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{onlySaves: true, savesPlatforms: []string{"gba"}}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if len(executedPlan.Actions) != 1 || executedPlan.Actions[0].Platform != "gba" {
		t.Fatalf("got executed save actions %+v, want only the gba one", executedPlan.Actions)
	}
}

func TestParseSyncFlags_GamesOnlyBare_MeansAllGames(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"-g"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.onlyGames || len(opts.gamesPlatforms) != 0 || opts.onlySaves {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
}

func TestParseSyncFlags_GamesOnlyWithType_SpaceSeparated(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"-g", "gba"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.onlyGames || !slices.Equal(opts.gamesPlatforms, []string{"gba"}) {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
}

func TestParseSyncFlags_SavesOnlyWithType_EqualsForm(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"-s=snes"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.onlySaves || !slices.Equal(opts.savesPlatforms, []string{"snes"}) {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
}

func TestParseSyncFlags_GamesOnlyType_IsCaseInsensitive(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"-g", "GBA"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(opts.gamesPlatforms, []string{"gba"}) {
		t.Fatalf("got gamesPlatforms %+v, want it lowercased to [\"gba\"]", opts.gamesPlatforms)
	}
}

func TestParseSyncFlags_UnknownPlatformType_Errors(t *testing.T) {
	var stderr bytes.Buffer
	_, err := parseSyncFlags([]string{"-g", "not-a-real-platform"}, &stderr)
	if err == nil {
		t.Fatal("expected an error for an unknown platform type")
	}
}

// TestParseSyncFlags_SavesOnlyUnknownPlatformType_Errors is the -s mirror of
// TestParseSyncFlags_UnknownPlatformType_Errors's -g case — parseSyncFlags
// validates savesTypes through its own identical branch.
func TestParseSyncFlags_SavesOnlyUnknownPlatformType_Errors(t *testing.T) {
	var stderr bytes.Buffer
	_, err := parseSyncFlags([]string{"-s", "not-a-real-platform"}, &stderr)
	if err == nil {
		t.Fatal("expected an error for an unknown platform type")
	}
}

func TestParseSyncFlags_BothGamesAndSavesOnly_CancelOutToFullSync(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"-g", "-s"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.onlyGames || opts.onlySaves || len(opts.gamesPlatforms) != 0 || len(opts.savesPlatforms) != 0 {
		t.Fatalf("expected -g and -s together to cancel out to a full sync, got: %+v", opts)
	}
}

// TestParseSyncFlags_GamesFlag_DoesNotConsumeFollowingFlagAsValue guards the
// hand-rolled -g/-s extraction against swallowing the next real flag as if
// it were a platform type: "-g --dry-run" must set onlyGames with no type
// and still let --dry-run reach the ordinary flag.FlagSet.
func TestParseSyncFlags_GamesFlag_DoesNotConsumeFollowingFlagAsValue(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"-g", "--dry-run"}, &stderr)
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

// TestParseSyncFlags_GamesOnlyWithMultipleTypes_SpaceSeparated covers the
// new "-g gba gbc gb" syntax: several space-separated platform slugs after
// one -g, not just a single type.
func TestParseSyncFlags_GamesOnlyWithMultipleTypes_SpaceSeparated(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"-g", "gba", "gbc", "gb"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.onlyGames || !slices.Equal(opts.gamesPlatforms, []string{"gba", "gbc", "gb"}) {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
}

// TestParseSyncFlags_SavesOnlyWithMultipleTypes_CommaSeparated covers
// "-s snes,gba" (comma-separated within one token) as an alternative to the
// space-separated form.
func TestParseSyncFlags_SavesOnlyWithMultipleTypes_CommaSeparated(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"-s", "snes,gba"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !opts.onlySaves || !slices.Equal(opts.savesPlatforms, []string{"snes", "gba"}) {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
}

// TestParseSyncFlags_GamesOnlyWithMultipleTypes_MixedCommaAndSpace covers
// combining both separators in one invocation ("-g gba,gbc gb").
func TestParseSyncFlags_GamesOnlyWithMultipleTypes_MixedCommaAndSpace(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"-g", "gba,gbc", "gb"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(opts.gamesPlatforms, []string{"gba", "gbc", "gb"}) {
		t.Fatalf("got gamesPlatforms %+v, want [gba gbc gb]", opts.gamesPlatforms)
	}
}

// TestParseSyncFlags_GamesOnlyWithMultipleTypes_EqualsFormCommaSeparated
// covers the "-g=gba,gbc" inline form with multiple comma-separated values.
func TestParseSyncFlags_GamesOnlyWithMultipleTypes_EqualsFormCommaSeparated(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"-g=gba,gbc"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(opts.gamesPlatforms, []string{"gba", "gbc"}) {
		t.Fatalf("got gamesPlatforms %+v, want [gba gbc]", opts.gamesPlatforms)
	}
}

// TestParseSyncFlags_MultipleTypes_OneUnknown_Errors covers that every value
// in a multi-platform -g/-s list is validated, not just the first.
func TestParseSyncFlags_MultipleTypes_OneUnknown_Errors(t *testing.T) {
	var stderr bytes.Buffer
	_, err := parseSyncFlags([]string{"-g", "gba", "not-a-real-platform"}, &stderr)
	if err == nil {
		t.Fatal("expected an error for an unknown platform type among several")
	}
}

// TestRunSync_OnlyGamesWithMultiplePlatforms_FiltersToThosePlatforms covers
// filterGameActionsByPlatform with more than one platform: every action on
// any of the requested platforms must survive the filter, unrequested ones
// must not.
func TestRunSync_OnlyGamesWithMultiplePlatforms_FiltersToThosePlatforms(t *testing.T) {
	gamePlan := &model.GamePlan{
		Actions: []model.GameAction{
			{Decision: model.DecisionUpload, Game: "Zelda.zip", Platform: "snes"},
			{Decision: model.DecisionUpload, Game: "Metroid Fusion.zip", Platform: "gba"},
			{Decision: model.DecisionUpload, Game: "Tetris.zip", Platform: "gb"},
		},
	}
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: &model.SyncPlan{}}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return &syncengine.GameBuildResult{Plan: gamePlan}, nil
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			return &syncengine.GameExecuteResult{}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{onlyGames: true, gamesPlatforms: []string{"gba", "gb"}}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	got := make([]string, len(gamePlan.Actions))
	for i, a := range gamePlan.Actions {
		got[i] = a.Platform
	}
	if !slices.Equal(got, []string{"gba", "gb"}) {
		t.Fatalf("got filtered platforms %v, want [gba gb]", got)
	}
}

func TestParseSyncFlags_AllBare_SetsNoDirection(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"--all"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.allDirection != "" {
		t.Fatalf("got allDirection %q, want empty (bare --all means both directions)", opts.allDirection)
	}
}

func TestParseSyncFlags_AllWithRomm_SetsDirection(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"-g", "--all", "romm"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.allDirection != "romm" {
		t.Fatalf("got allDirection %q, want %q", opts.allDirection, "romm")
	}
}

func TestParseSyncFlags_AllWithArk_IsCaseInsensitiveAndEqualsForm(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{"--all=ARK"}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.allDirection != "ark" {
		t.Fatalf("got allDirection %q, want %q", opts.allDirection, "ark")
	}
}

func TestParseSyncFlags_AllWithUnknownOrigin_Errors(t *testing.T) {
	var stderr bytes.Buffer
	_, err := parseSyncFlags([]string{"--all", "xbox"}, &stderr)
	if err == nil {
		t.Fatal("expected an error for an unknown --all origin")
	}
}

func TestParseSyncFlags_AllWithTwoOrigins_Errors(t *testing.T) {
	var stderr bytes.Buffer
	_, err := parseSyncFlags([]string{"--all", "romm", "ark"}, &stderr)
	if err == nil {
		t.Fatal("expected an error for --all given more than one origin")
	}
}

// TestRunSync_AllRomm_KeepsOnlyDownloads covers filterGameActionsByDirection
// end-to-end: gamePlanWithUploadAndDownload has one upload and one download
// action, so "--all romm" (RomM-only, i.e. download-only) must leave exactly
// the download one standing.
func TestRunSync_AllRomm_KeepsOnlyDownloads(t *testing.T) {
	gamePlan := gamePlanWithUploadAndDownload()
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: &model.SyncPlan{}}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return &syncengine.GameBuildResult{Plan: gamePlan}, nil
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			return &syncengine.GameExecuteResult{}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{allDirection: "romm"}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if len(gamePlan.Actions) != 1 || gamePlan.Actions[0].Decision != model.DecisionDownload {
		t.Fatalf("got actions %+v, want exactly one download", gamePlan.Actions)
	}
}

// TestRunSync_AllArk_KeepsOnlyUploads is AllRomm's mirror for upload-only.
func TestRunSync_AllArk_KeepsOnlyUploads(t *testing.T) {
	gamePlan := gamePlanWithUploadAndDownload()
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: &model.SyncPlan{}}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return &syncengine.GameBuildResult{Plan: gamePlan}, nil
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			return &syncengine.GameExecuteResult{}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{allDirection: "ark"}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if len(gamePlan.Actions) != 1 || gamePlan.Actions[0].Decision != model.DecisionUpload {
		t.Fatalf("got actions %+v, want exactly one upload", gamePlan.Actions)
	}
}

// TestRunSync_AllDirection_NeverTouchesSaves: --all restricts games only —
// the save plan must come through completely unfiltered.
func TestRunSync_AllDirection_NeverTouchesSaves(t *testing.T) {
	savePlan := planWithUploadAndDownload()
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: savePlan}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{Succeeded: len(plan.Actions)}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return &syncengine.GameBuildResult{Plan: gamePlanWithUploadAndDownload()}, nil
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			return &syncengine.GameExecuteResult{}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{allDirection: "romm"}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if len(savePlan.Actions) != 2 {
		t.Fatalf("got %d save actions, want 2 (unfiltered — --all only restricts games)", len(savePlan.Actions))
	}
}

func TestRunSync_JSONOutputShape(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithUploadAndDownload(), LogPath: "/tmp/plan.json"}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			plan.Actions[1].BackupPath = "/tmp/backups/snes/Metroid.srm.bak"
			return &syncengine.ExecuteResult{LogPath: "/tmp/exec.json", Succeeded: 2}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return &syncengine.GameBuildResult{Plan: gamePlanWithUploadAndDownload()}, nil
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			for i := range plan.Actions {
				plan.Actions[i].Status = model.ActionSucceeded
			}
			return &syncengine.GameExecuteResult{Succeeded: 2}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{jsonOutput: true}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}

	var res syncJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("output was not valid JSON: %v (%s)", err, stdout.String())
	}
	if !res.OK || res.Mode != "executed" || res.ExitCode != ExitSuccess {
		t.Fatalf("unexpected top-level fields: %+v", res)
	}
	if res.Summary == nil || res.Summary.Succeeded != 2 {
		t.Fatalf("unexpected summary: %+v", res.Summary)
	}
	if len(res.Actions) != 2 {
		t.Fatalf("got %d actions, want 2", len(res.Actions))
	}
	if res.Actions[1].BackupPath == "" {
		t.Fatalf("expected the download action's backup_path to be populated in JSON: %+v", res.Actions[1])
	}
	if res.GameSummary == nil || res.GameSummary.Succeeded != 2 {
		t.Fatalf("unexpected game_summary: %+v", res.GameSummary)
	}
	if len(res.GameActions) != 2 {
		t.Fatalf("got %d game_actions, want 2: %+v", len(res.GameActions), res.GameActions)
	}
	// In --json mode, the human "previous version was saved to ..." line
	// must not also be printed (it would corrupt the JSON stream).
	if strings.Contains(stdout.String(), "was saved to") {
		t.Fatalf("--json output must be pure JSON, got extra text: %s", stdout.String())
	}
}

func TestRunSync_PersistsRegisteredDeviceID(t *testing.T) {
	var savedID string
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-new"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: &model.SyncPlan{Device: model.Device{ID: "dev-new"}}}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	deps.saveDeviceID = func(id string) error {
		savedID = id
		return nil
	}
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if savedID != "dev-new" {
		t.Fatalf("got saved device ID %q, want dev-new", savedID)
	}
}

func TestRunSync_SaveDeviceIDFailure_IsWarningNotFatal(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-new"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: &model.SyncPlan{Device: model.Device{ID: "dev-new"}}}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	deps.saveDeviceID = func(string) error { return errors.New("disk full") }
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitSuccess {
		t.Fatalf("a device-ID persistence failure must not fail the sync; got exit code %d, stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "warning") {
		t.Fatalf("expected a warning about the persistence failure on stderr: %s", stderr.String())
	}
}

func TestParseSyncFlags_ParsesAllFlags(t *testing.T) {
	var stderr bytes.Buffer
	opts, err := parseSyncFlags([]string{
		"--card", "/mnt/card",
		"--dry-run",
		"--on-conflict", "skip",
		"--json",
		"--config", "/tmp/cfg.json",
		"--device-name", "my-pc",
	}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.cardPath != "/mnt/card" || !opts.dryRun || opts.onConflict != "skip" || !opts.jsonOutput ||
		opts.configPath != "/tmp/cfg.json" || opts.deviceName != "my-pc" {
		t.Fatalf("unexpected parsed options: %+v", opts)
	}
}

func TestParseSyncFlags_RejectsUnknownFlag(t *testing.T) {
	var stderr bytes.Buffer
	_, err := parseSyncFlags([]string{"--does-not-exist"}, &stderr)
	if err == nil {
		t.Fatal("expected an error for an unknown flag")
	}
}

func TestParseSyncFlags_RejectsUnexpectedPositionalArgs(t *testing.T) {
	var stderr bytes.Buffer
	_, err := parseSyncFlags([]string{"extra-positional-arg"}, &stderr)
	if err == nil {
		t.Fatal("expected an error for an unexpected positional argument")
	}
}

func TestClassifyEngineError(t *testing.T) {
	if got := classifyEngineError(&rommclient.APIError{Kind: rommclient.KindAuth}); got != ExitNetworkError {
		t.Errorf("APIError should classify as ExitNetworkError, got %d", got)
	}
	if got := classifyEngineError(errors.New("something else")); got != ExitGeneralError {
		t.Errorf("a generic error should classify as ExitGeneralError, got %d", got)
	}
}

func TestResolveSyncAccountConfig_LegacyConfigUnchanged(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_legacy"}
	got, err := resolveSyncAccountConfig(cfg, "")
	if err != nil {
		t.Fatalf("resolveSyncAccountConfig: %v", err)
	}
	if got != cfg {
		t.Fatal("expected the exact same *Config back for a config with no Accounts at all")
	}
}

func TestResolveSyncAccountConfig_SingleUsableAccountIsImplicit(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_old"}
	cfg.SetAccount("alice", 1, "rmm_alice")

	got, err := resolveSyncAccountConfig(cfg, "")
	if err != nil {
		t.Fatalf("resolveSyncAccountConfig: %v", err)
	}
	if got.Token != "rmm_alice" {
		t.Fatalf("Token = %q, want alice's token", got.Token)
	}
	if cfg.Token != "rmm_old" {
		t.Fatalf("original cfg.Token = %q, want it left untouched (WithToken must not mutate)", cfg.Token)
	}
}

func TestResolveSyncAccountConfig_ExplicitAccountFlagWins(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.example.lan"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")
	cfg.ActiveUsername = "alice"

	got, err := resolveSyncAccountConfig(cfg, "bob")
	if err != nil {
		t.Fatalf("resolveSyncAccountConfig: %v", err)
	}
	if got.Token != "rmm_bob" {
		t.Fatalf("Token = %q, want bob's token (explicit -account overrides the default)", got.Token)
	}
}

func TestResolveSyncAccountConfig_UnknownAccountFlagErrors(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.example.lan"}
	cfg.SetAccount("alice", 1, "rmm_alice")

	if _, err := resolveSyncAccountConfig(cfg, "nobody"); err == nil {
		t.Fatal("expected an error for an unknown -account value")
	}
}

func TestResolveSyncAccountConfig_AmbiguousWithNoDefaultErrors(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.example.lan"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")

	_, err := resolveSyncAccountConfig(cfg, "")
	if err == nil {
		t.Fatal("expected an error when two accounts are usable and no default is set")
	}
	if !strings.Contains(err.Error(), "alice") || !strings.Contains(err.Error(), "bob") {
		t.Fatalf("error = %q, want it to list both account names", err.Error())
	}
}

func TestResolveSyncAccountConfig_NoUsableAccountsErrors(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.example.lan"}
	cfg.SetAccount("bob", 2, "") // placeholder, no token

	if _, err := resolveSyncAccountConfig(cfg, ""); err == nil {
		t.Fatal("expected an error when no account has a token yet")
	}
}

// TestRunSync_JSONOutput_UnaffectedByLanguage is INT02.6's explicit
// regression test for the hard requirement in docs-work/TODO-CONTEXT.md's
// INT02 section: `sync --json`'s output is arksync's machine interface and
// must stay English and stable no matter which UI language is active. It
// drives the exact non-interactive-conflict failure path
// TestRunSync_ConflictAskWithNoTTY_FailsWithoutExecuting exercises in text
// mode, but with --json and a non-English active language, and asserts the
// JSON body's "error" text is still the plain English message — not
// Portuguese — while the exit code is unaffected either way. This is a real
// regression test, not a tautology: an earlier draft of INT02 localized
// this exact error (and resolveSyncAccountConfig's own errors) via the
// catalog, which silently leaked translated text into this field whenever
// a non-English --lang was active; this test would have caught that.
func TestRunSync_JSONOutput_UnaffectedByLanguage(t *testing.T) {
	i18n.SetLang(i18n.Portuguese)
	defer i18n.SetLang(i18n.Default)

	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithOneConflict()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			t.Fatal("Execute must not be called when a conflict can't be resolved non-interactively")
			return nil, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng) // isTerminal() == false
	code := runSync(context.Background(), &syncOptions{jsonOutput: true}, deps)

	if code != ExitConflictsUnresolved {
		t.Fatalf("got exit code %d, want %d (ExitConflictsUnresolved) — exit codes must be unaffected by the active language", code, ExitConflictsUnresolved)
	}

	var res syncJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("output was not valid JSON: %v (%s)", err, stdout.String())
	}
	if res.OK {
		t.Fatalf("expected OK=false, got %+v", res)
	}
	if !strings.Contains(res.Error, "conflict(s) need a decision") {
		t.Fatalf("res.Error = %q, want the plain English message regardless of the active language (Portuguese was active)", res.Error)
	}
	if strings.Contains(res.Error, "conflito") {
		t.Fatalf("res.Error = %q, leaked Portuguese text into the --json contract", res.Error)
	}
}

// TestRunSyncMultiUser_JSONOutput_UnaffectedByLanguage is
// TestRunSync_JSONOutput_UnaffectedByLanguage's counterpart for
// cmdSyncMultiUser's per-user loop (MAR01.4), which reports each user's
// failure through the same reportSyncFailure/syncJSONResult machinery —
// resolveSyncAccountConfig's own errors (deliberately not localized; see
// its doc comment) must stay English in the JSON body here too.
func TestRunSyncMultiUser_JSONOutput_UnaffectedByLanguage(t *testing.T) {
	i18n.SetLang(i18n.Japanese)
	defer i18n.SetLang(i18n.Default)

	cfg := &rommclient.Config{URL: "https://romm.example.lan"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	// "bob" is marked on the card (passed in usernames below) but has no
	// token yet — resolveSyncAccountConfig must fail for him specifically.

	var stdout, stderr bytes.Buffer
	code := cmdSyncMultiUser(context.Background(), &syncOptions{jsonOutput: true}, cfg, t.TempDir(), t.TempDir()+"/config.json",
		[]string{"alice", "bob"}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })

	if code == ExitSuccess {
		t.Fatal("expected a nonzero exit code: bob has no usable token")
	}

	dec := json.NewDecoder(&stdout)
	var sawBobError bool
	for dec.More() {
		var res syncJSONResult
		if err := dec.Decode(&res); err != nil {
			t.Fatalf("output was not a stream of valid JSON objects: %v", err)
		}
		if res.Username == "bob" {
			sawBobError = true
			if res.OK {
				t.Fatalf("expected bob's result to report failure, got %+v", res)
			}
			if !isASCII(res.Error) {
				t.Fatalf("res.Error = %q, want plain ASCII English text — a non-ASCII byte means translated (Japanese) text leaked into the --json contract", res.Error)
			}
		}
	}
	if !sawBobError {
		t.Fatalf("expected a JSON result for bob in the output stream: %s", stdout.String())
	}
}

// isASCII reports whether s contains only ASCII bytes — used to prove a
// --json error/warning field wasn't accidentally built from translated
// (non-ASCII) catalog text, without hardcoding the exact English wording.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > unicode.MaxASCII {
			return false
		}
	}
	return true
}

// --- cmdSync ---------------------------------------------------------

func TestCmdSync_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdSync([]string{"--help"}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
}

func TestCmdSync_RejectsUnknownFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := cmdSync([]string{"--does-not-exist"}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d", code, ExitGeneralError)
	}
}

// TestCmdSync_DefaultConfigPathResolutionFails covers cmdSync's own
// rommclient.DefaultConfigPath() error branch (no --config given, and
// os.UserConfigDir can't resolve one either).
func TestCmdSync_DefaultConfigPathResolutionFails(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")

	var stdout, stderr bytes.Buffer
	code := cmdSync(nil, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

// TestCmdSync_CardDetectionFails_WhenNoCardFlagGiven covers DetectCard()'s
// error path inside cmdSync: this test machine has no EASYROMS card
// present (see card_test.go's own DetectCard test), so omitting --card
// must fail with ExitConfigError rather than panicking or hanging.
func TestCmdSync_CardDetectionFails_WhenNoCardFlagGiven(t *testing.T) {
	if _, err := os.Lstat(easyromsSymlinkPath); err == nil {
		t.Skipf("unexpected: %s exists on this machine", easyromsSymlinkPath)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdSync([]string{"--config", path}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

func TestCmdSync_BadCardPath_IsConfigError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "https://romm.example.lan", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdSync([]string{"--config", path, "--card", "/this/does/not/exist"}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

// TestCmdSync_RejectsInsecureHTTPURL drives cmdSync all the way to
// buildSyncRunDeps/rommclient.NewClientFromConfig's own plain-http://
// rejection (SECURITY.md section 2) for a legacy (no Accounts) config —
// exercising both cmdSync's "config error" handling around
// buildSyncRunDeps and that error branch inside buildSyncRunDeps itself.
func TestCmdSync_RejectsInsecureHTTPURL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, &rommclient.Config{URL: "http://insecure.example.lan", Token: "rmm_x"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdSync([]string{"--config", path, "--card", t.TempDir()}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
	if !strings.Contains(stderr.String(), "http://") {
		t.Fatalf("stderr = %q, want it to mention the rejected plain http:// URL", stderr.String())
	}
}

// TestCmdSync_LegacyConfig_FullRealEngine_Success drives cmdSync end to end
// against a real (fake) RomM HTTPS server for a legacy, single-account
// config (no Accounts at all — cardmarker.ResolveCardOwners' own
// len(cfg.Accounts)==0 passthrough), the exact pre-MAR01 path.
func TestCmdSync_LegacyConfig_FullRealEngine_Success(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	cfg := newMarTestConfig(t, srv)
	cfg.Token = "t1"
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdSync([]string{"--config", path, "--card", t.TempDir()}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stdout:\n%s\nstderr:\n%s", code, ExitSuccess, stdout.String(), stderr.String())
	}
}

// TestCmdSync_ExplicitAccountFlag_BypassesMarkerAndPrompt covers
// cardmarker.ResolveCardOwners' "requestedUsername wins outright" branch
// (via -account), reached through cmdSync with a multi-account config and
// no marker on the card at all — it must never prompt.
func TestCmdSync_ExplicitAccountFlag_BypassesMarkerAndPrompt(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	cfg := newMarTestConfig(t, srv,
		rommclient.Account{Username: "gui", Token: "t1"},
		rommclient.Account{Username: "vi", Token: "t2"},
	)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	stdin := erroringReader{} // must never be read: no prompt should happen
	code := cmdSync([]string{"--config", path, "--card", t.TempDir(), "--account", "gui"}, &stdout, &stderr, stdin, func() bool { return true })
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stdout:\n%s\nstderr:\n%s", code, ExitSuccess, stdout.String(), stderr.String())
	}
}

// TestCmdSync_NeedsPrompt_JSONOutput_IsConfigError covers the
// "opts.jsonOutput" side of cmdSync's "opts.jsonOutput || !isTerminal()"
// short-circuit: even with an interactive terminal, --json must never
// prompt.
func TestCmdSync_NeedsPrompt_JSONOutput_IsConfigError(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	cfg := newMarTestConfig(t, srv,
		rommclient.Account{Username: "gui", Token: "t1"},
		rommclient.Account{Username: "vi", Token: "t2"},
	)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	stdin := erroringReader{} // must never be read: --json must not prompt
	code := cmdSync([]string{"--config", path, "--card", t.TempDir(), "--json"}, &stdout, &stderr, stdin, func() bool { return true })
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
	if !strings.Contains(stderr.String(), "gui") || !strings.Contains(stderr.String(), "vi") {
		t.Fatalf("stderr = %q, want it to list both candidate usernames", stderr.String())
	}
}

// TestCmdSync_NeedsPrompt_NoTTY_IsConfigError is the same branch's other
// half: a non-interactive stdin (no --json) must also refuse to hang
// waiting for a prompt that can never be answered.
func TestCmdSync_NeedsPrompt_NoTTY_IsConfigError(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	cfg := newMarTestConfig(t, srv,
		rommclient.Account{Username: "gui", Token: "t1"},
		rommclient.Account{Username: "vi", Token: "t2"},
	)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	stdin := erroringReader{}
	code := cmdSync([]string{"--config", path, "--card", t.TempDir()}, &stdout, &stderr, stdin, func() bool { return false })
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

// TestCmdSync_PromptReadError_IsGeneralError covers promptCardOwners
// itself failing (a read error on stdin, not just EOF) while interactive —
// cmdSync must report it as a general error, not silently succeed or hang.
func TestCmdSync_PromptReadError_IsGeneralError(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	cfg := newMarTestConfig(t, srv,
		rommclient.Account{Username: "gui", Token: "t1"},
		rommclient.Account{Username: "vi", Token: "t2"},
	)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdSync([]string{"--config", path, "--card", t.TempDir()}, &stdout, &stderr, erroringReader{}, func() bool { return true })
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d (ExitGeneralError); stderr: %s", code, ExitGeneralError, stderr.String())
	}
}

// TestCmdSync_DefaultConfigPath_Success covers cmdSync's "cfgPath == ''"
// success branch (rommclient.DefaultConfigPath() resolving and loading
// fine), run end to end against a real fake RomM server.
func TestCmdSync_DefaultConfigPath_Success(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	xdgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdgDir)
	defaultPath := filepath.Join(xdgDir, "arksync", "config.local.json")

	cfg := newMarTestConfig(t, srv)
	cfg.Token = "t1"
	if err := rommclient.SaveConfig(defaultPath, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdSync([]string{"--card", t.TempDir()}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stdout:\n%s\nstderr:\n%s", code, ExitSuccess, stdout.String(), stderr.String())
	}
}

// TestCmdSync_ExplicitAccountFlag_UnknownAccount_IsConfigError covers
// resolveSyncAccountConfig's error branch reached directly from cmdSync's
// single-run path (as opposed to cmdSyncMultiUser's own copy of the same
// call, already covered): -account bypasses
// cardmarker.ResolveCardOwners' own "usable accounts only" filtering
// entirely (it wins outright, unconditionally — see ResolveCardOwners' own
// doc comment), so naming an account with no token at all here reaches
// resolveSyncAccountConfig, not ResolveCardOwners, with an unusable
// username.
func TestCmdSync_ExplicitAccountFlag_UnknownAccount_IsConfigError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	cfg := &rommclient.Config{URL: "https://romm.example.lan", Token: "t1"}
	cfg.SetAccount("gui", 1, "t1")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdSync([]string{"--config", path, "--card", t.TempDir(), "--account", "nobody"}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitConfigError {
		t.Fatalf("got exit code %d, want %d (ExitConfigError); stderr: %s", code, ExitConfigError, stderr.String())
	}
}

// TestCmdSync_MarkerSaveFailure_IsWarningNotFatal covers cardmarker.Save
// failing after a successful interactive prompt: a non-writable card must
// not fail the whole sync (the answer was still obtained and used for this
// run), just warn that it couldn't be remembered for next time.
func TestCmdSync_MarkerSaveFailure_IsWarningNotFatal(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	cfg := newMarTestConfig(t, srv,
		rommclient.Account{Username: "gui", Token: "t1"},
		rommclient.Account{Username: "vi", Token: "t2"},
	)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	// A card root that exists and is readable/scannable (so detection,
	// resolution, and the real engine's own scan all still work — no save
	// files to find, but that's fine) but not writable: cardmarker.Save
	// creates its temp file directly inside this directory, so chmod'ing
	// it to read+execute-only (no write) makes that specific write fail
	// without disturbing anything else this test needs to read.
	cardPath := filepath.Join(dir, "card-root")
	if err := os.MkdirAll(cardPath, 0o755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.Chmod(cardPath, 0o500); err != nil {
		t.Fatalf("setup: %v", err)
	}
	defer os.Chmod(cardPath, 0o755)

	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader("todos\n")
	code := cmdSync([]string{"--config", path, "--card", cardPath}, &stdout, &stderr, stdin, func() bool { return true })
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d (a marker save failure must not fail the sync); stdout:\n%s\nstderr:\n%s", code, ExitSuccess, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "warning") {
		t.Fatalf("stderr = %q, want a warning about the marker not being saved", stderr.String())
	}
}

// TestCmdSync_MarkerNamesUnusableUser_PrintsWarningButStillSyncsOthers
// covers cardmarker.ResolveCardOwners' Warnings being surfaced by cmdSync's
// own "for _, w := range resolution.Warnings" loop: a card marker naming a
// username this installation has no usable (tokenless) account for must
// warn, not fail, as long as at least one other marked username still
// resolves.
func TestCmdSync_MarkerNamesUnusableUser_PrintsWarningButStillSyncsOthers(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	cfg := newMarTestConfig(t, srv, rommclient.Account{Username: "gui", Token: "t1"})
	// "dave" is marked on the card but has no local account at all.
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	cardPath := t.TempDir()
	if err := cardmarker.Save(cardPath, []string{"gui", "dave"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdSync([]string{"--config", path, "--card", cardPath}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stdout:\n%s\nstderr:\n%s", code, ExitSuccess, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "dave") {
		t.Fatalf("stderr = %q, want a warning naming the unusable marked user \"dave\"", stderr.String())
	}
}

// --- buildSyncRunDeps --------------------------------------------------

// TestBuildSyncRunDeps_SyncEngineNewFails covers syncengine.New's own
// error branch (an empty EASYROMSRoot) propagating straight back out of
// buildSyncRunDeps.
func TestBuildSyncRunDeps_SyncEngineNewFails(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	cfg := newMarTestConfig(t, srv)
	cfg.Token = "t1"

	_, _, err := buildSyncRunDeps(cfg, "", filepath.Join(t.TempDir(), "config.json"),
		&syncOptions{}, &bytes.Buffer{}, &bytes.Buffer{}, strings.NewReader(""), "", func() bool { return false })
	if err == nil {
		t.Fatal("expected an error for an empty card path")
	}
}

func TestBuildSyncRunDeps_AppliesDeviceIDAndDeviceNameOptions(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	cfg := newMarTestConfig(t, srv)
	cfg.Token = "t1"
	cfg.DeviceID = "dev-preexisting"

	eng, deps, err := buildSyncRunDeps(cfg, t.TempDir(), filepath.Join(t.TempDir(), "config.json"),
		&syncOptions{deviceName: "my-custom-device"}, &bytes.Buffer{}, &bytes.Buffer{}, strings.NewReader(""), "", func() bool { return false })
	if err != nil {
		t.Fatalf("buildSyncRunDeps: %v", err)
	}
	if eng == nil {
		t.Fatal("expected a non-nil engine")
	}
	if deps.engine == nil {
		t.Fatal("expected deps.engine to be set")
	}
}

// TestBuildSyncRunDeps_SaveDeviceID_NoOpAndPersist exercises the
// saveDeviceID closure directly: both its "nothing to do" short-circuits
// (empty id, or the id already matches cfg.DeviceID) and its actual
// persist-to-disk path.
func TestBuildSyncRunDeps_SaveDeviceID_NoOpAndPersist(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	cfg := newMarTestConfig(t, srv)
	cfg.Token = "t1"
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("setup: %v", err)
	}

	_, deps, err := buildSyncRunDeps(cfg, t.TempDir(), cfgPath, &syncOptions{}, &bytes.Buffer{}, &bytes.Buffer{}, strings.NewReader(""), "", func() bool { return false })
	if err != nil {
		t.Fatalf("buildSyncRunDeps: %v", err)
	}

	if err := deps.saveDeviceID(""); err != nil {
		t.Fatalf("saveDeviceID(\"\") should be a no-op, got: %v", err)
	}
	cfg.DeviceID = "already-set"
	if err := deps.saveDeviceID("already-set"); err != nil {
		t.Fatalf("saveDeviceID(same id) should be a no-op, got: %v", err)
	}

	cfg.DeviceID = ""
	if err := deps.saveDeviceID("brand-new-id"); err != nil {
		t.Fatalf("saveDeviceID(new id): %v", err)
	}
	got, err := rommclient.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("reloading config: %v", err)
	}
	if got.DeviceID != "brand-new-id" {
		t.Fatalf("persisted DeviceID = %q, want brand-new-id", got.DeviceID)
	}
}

// --- executeBuiltSync: the interactive (isTerminal) conflict-prompt path ---

// TestRunSync_ConflictAskWithTTY_PromptsAndResolves is
// TestRunSync_ConflictAskWithNoTTY_FailsWithoutExecuting's counterpart: with
// an interactive terminal attached, --on-conflict=ask (the default) must
// actually prompt via conflict.TerminalPrompt and resolve according to the
// answer, instead of failing fast.
func TestRunSync_ConflictAskWithTTY_PromptsAndResolves(t *testing.T) {
	var executedPlan *model.SyncPlan
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithOneConflict()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			executedPlan = plan
			return &syncengine.ExecuteResult{Succeeded: 1}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	deps.isTerminal = func() bool { return true }
	deps.promptIn = strings.NewReader("1\n") // "1" = keep local, per conflict.TerminalPrompt
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if executedPlan == nil {
		t.Fatal("Execute was never called")
	}
	if executedPlan.Actions[0].Conflict.Resolution != model.ResolutionKeepLocal {
		t.Fatalf("got resolution %q, want keep_local per the \"1\" answer", executedPlan.Actions[0].Conflict.Resolution)
	}
	if !strings.Contains(stdout.String(), "?") && !strings.Contains(stdout.String(), ">") {
		t.Fatalf("expected the interactive prompt to have been printed to stdout, got: %q", stdout.String())
	}
}

// TestRunSync_ConflictAskWithTTY_PromptReadError_IsGeneralError covers
// conflict.Resolve propagating a genuine prompt read error (not just an
// unattended terminal) back out as ExitGeneralError.
func TestRunSync_ConflictAskWithTTY_PromptReadError_IsGeneralError(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithOneConflict()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			t.Fatal("Execute must not be called when the prompt itself fails")
			return nil, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	deps.isTerminal = func() bool { return true }
	deps.promptIn = erroringReader{}
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d (ExitGeneralError); stderr: %s", code, ExitGeneralError, stderr.String())
	}
}

// TestRunSync_TextMode_PrintsBackupPathLine is the text-output counterpart
// to TestRunSync_JSONOutputShape's explicit check that --json never prints
// it: in plain text mode, a backed-up action's "previous version was saved
// to ..." line must actually appear.
func TestRunSync_TextMode_PrintsBackupPathLine(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithUploadAndDownload()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			plan.Actions[1].BackupPath = "/tmp/backups/snes/Metroid.srm.bak"
			return &syncengine.ExecuteResult{Succeeded: 2}, nil
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	if !strings.Contains(stdout.String(), "/tmp/backups/snes/Metroid.srm.bak") {
		t.Fatalf("expected the backup path to be printed in text mode, got: %s", stdout.String())
	}
}

// TestRunSync_ExecuteError_IsReported covers Execute itself returning an
// error (as opposed to a successful result with Failed > 0, already
// covered by TestRunSync_ExecuteReportsFailedActions_MapsToGeneralError) —
// e.g. the server rejecting the whole batch outright.
func TestRunSync_ExecuteError_IsReported(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: planWithUploadAndDownload()}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return nil, &rommclient.APIError{Kind: rommclient.KindServer, Op: "Execute", StatusCode: 500}
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitNetworkError {
		t.Fatalf("got exit code %d, want %d (ExitNetworkError)", code, ExitNetworkError)
	}
}

// TestRunSync_ExecuteGamesError_IsWarningNotFatal mirrors
// TestRunSync_BuildGamePlanFailure_IsWarningNotFatal, one phase later:
// ExecuteGames itself returning an error must not fail an otherwise
// successful save sync, just warn.
func TestRunSync_ExecuteGamesError_IsWarningNotFatal(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: &model.SyncPlan{}}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return &syncengine.GameBuildResult{Plan: gamePlanWithUploadAndDownload()}, nil
		},
		executeGames: func(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error) {
			return nil, errors.New("RomM rejected the games batch")
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{}, deps)

	if code != ExitSuccess {
		t.Fatalf("an ExecuteGames error must not fail the overall sync; got exit code %d, stdout: %s", code, stdout.String())
	}
	if !strings.Contains(stdout.String(), "games: executing game plan") {
		t.Fatalf("expected a games warning in output: %s", stdout.String())
	}
}

// TestRunSync_JSONOutput_IncludesWarnings covers renderSyncResult's JSON
// warnings loop: a BuildGamePlan failure (recorded as a warning, not
// fatal) must still show up in the JSON body's "warnings" array.
func TestRunSync_JSONOutput_IncludesWarnings(t *testing.T) {
	eng := &fakeEngine{
		ensureDevice: func(ctx context.Context) (model.Device, error) { return model.Device{ID: "dev-1"}, nil },
		buildPlan: func(ctx context.Context) (*syncengine.BuildResult, error) {
			return &syncengine.BuildResult{Plan: &model.SyncPlan{}}, nil
		},
		execute: func(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error) {
			return &syncengine.ExecuteResult{}, nil
		},
		buildGamePlan: func(ctx context.Context) (*syncengine.GameBuildResult, error) {
			return nil, errors.New("listing RomM library: boom")
		},
	}

	var stdout, stderr bytes.Buffer
	deps := newTestDeps(&stdout, &stderr, eng)
	code := runSync(context.Background(), &syncOptions{jsonOutput: true}, deps)

	if code != ExitSuccess {
		t.Fatalf("got exit code %d, want %d; stderr: %s", code, ExitSuccess, stderr.String())
	}
	var res syncJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("output was not valid JSON: %v (%s)", err, stdout.String())
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "listing RomM library") {
		t.Fatalf("res.Warnings = %+v, want one entry mentioning the BuildGamePlan failure", res.Warnings)
	}
}

// --- renderGamePlanText --------------------------------------------------

func TestRenderGamePlanText_EmptyPlan(t *testing.T) {
	var buf bytes.Buffer
	renderGamePlanText(&buf, &model.GamePlan{})
	if !strings.Contains(buf.String(), "Nothing to sync") {
		t.Fatalf("got %q, want the \"nothing to sync\" message", buf.String())
	}
}

func TestRenderGamePlanText_WithStatusAndErrorAction(t *testing.T) {
	var buf bytes.Buffer
	plan := &model.GamePlan{
		Actions: []model.GameAction{
			{Decision: model.DecisionUpload, Game: "Foo.zip", Platform: "snes", Status: model.ActionFailed, Err: "disk full"},
		},
	}
	renderGamePlanText(&buf, plan)
	out := buf.String()
	if !strings.Contains(out, "Foo.zip") || !strings.Contains(out, "failed") || !strings.Contains(out, "disk full") {
		t.Fatalf("got %q, want it to mention the game, status, and error", out)
	}
}
