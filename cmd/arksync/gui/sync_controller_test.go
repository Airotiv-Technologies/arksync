package gui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arksync/internal/model"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"
)

// fakeEngine is a syncEngine test double: EnsureDevice always succeeds,
// BuildPlan returns the canned plan, and ExecuteWithProgress marks every
// action succeeded and reports it via onProgress before returning the
// canned result.
type fakeEngine struct {
	plan            *model.SyncPlan
	result          *syncengine.ExecuteResult
	ensureDeviceErr error
	buildPlanErr    error
	executeErr      error
}

func (f *fakeEngine) EnsureDevice(ctx context.Context) (model.Device, error) {
	if f.ensureDeviceErr != nil {
		return model.Device{}, f.ensureDeviceErr
	}
	return model.Device{ID: "dev1"}, nil
}
func (f *fakeEngine) BuildPlan(ctx context.Context) (*syncengine.BuildResult, error) {
	if f.buildPlanErr != nil {
		return nil, f.buildPlanErr
	}
	return &syncengine.BuildResult{Plan: f.plan}, nil
}
func (f *fakeEngine) ExecuteWithProgress(ctx context.Context, plan *model.SyncPlan, onProgress syncengine.ProgressFunc) (*syncengine.ExecuteResult, error) {
	if f.executeErr != nil {
		return nil, f.executeErr
	}
	for i := range plan.Actions {
		plan.Actions[i].Status = model.ActionSucceeded
		if onProgress != nil {
			onProgress(&plan.Actions[i])
		}
	}
	return f.result, nil
}

func TestSyncController_HappyPathNoConflicts(t *testing.T) {
	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Zelda"}}}
	fe := &fakeEngine{plan: plan, result: &syncengine.ExecuteResult{Succeeded: 1}}
	var gotPlan *model.SyncPlan
	var gotDone *syncengine.ExecuteResult
	progressCount := 0
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnPlanBuilt: func(p *model.SyncPlan) { gotPlan = p },
		OnProgress:  func(a *model.SyncAction) { progressCount++ },
		OnDone:      func(r *syncengine.ExecuteResult) { gotDone = r },
		OnError:     func(err error) { t.Fatalf("unexpected error: %v", err) },
	})
	c.newEngine = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	c.Start(context.Background())
	if gotPlan != plan {
		t.Fatal("expected OnPlanBuilt with the built plan")
	}
	if progressCount != 1 {
		t.Fatalf("expected 1 progress call, got %d", progressCount)
	}
	if gotDone != fe.result {
		t.Fatal("expected OnDone with the execute result")
	}
}

func TestSyncController_ResolvesOneConflictThenExecutes(t *testing.T) {
	action := model.SyncAction{Decision: model.DecisionConflict, Game: "Metroid", Conflict: &model.Conflict{}}
	plan := &model.SyncPlan{Actions: []model.SyncAction{action}}
	fe := &fakeEngine{plan: plan, result: &syncengine.ExecuteResult{Succeeded: 1}}
	var conflictAction *model.SyncAction
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnConflict: func(a *model.SyncAction, resolve func(model.ConflictResolution)) {
			conflictAction = a
			resolve(model.ResolutionKeepLocal)
		},
		OnDone:  func(r *syncengine.ExecuteResult) {},
		OnError: func(err error) { t.Fatalf("unexpected error: %v", err) },
	})
	c.newEngine = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	c.Start(context.Background())
	if conflictAction == nil {
		t.Fatal("expected OnConflict to be called")
	}
	if plan.Actions[0].Decision != model.DecisionUpload {
		t.Fatalf("expected conflict.Apply to switch Decision to DecisionUpload, got %v", plan.Actions[0].Decision)
	}
}

func TestSyncController_CardNotDetected(t *testing.T) {
	var gotErr error
	c := newSyncController(func() (string, error) { return "", fmt.Errorf("no card inserted") }, syncCallbacks{
		OnError: func(err error) { gotErr = err },
	})
	c.Start(context.Background())
	if gotErr == nil {
		t.Fatal("expected OnError to be called")
	}
}

func TestSyncController_EmptyPlanCompletesCleanly(t *testing.T) {
	plan := &model.SyncPlan{} // zero actions
	fe := &fakeEngine{plan: plan, result: &syncengine.ExecuteResult{}}
	var gotDone *syncengine.ExecuteResult
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnDone:  func(r *syncengine.ExecuteResult) { gotDone = r },
		OnError: func(err error) { t.Fatalf("unexpected error: %v", err) },
	})
	c.newEngine = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	c.Start(context.Background())
	if gotDone == nil {
		t.Fatal("expected OnDone even for an empty plan")
	}
}

func TestSyncController_EngineBuildFails(t *testing.T) {
	var gotErr error
	planBuilt := false
	done := false
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnPlanBuilt: func(p *model.SyncPlan) { planBuilt = true },
		OnDone:      func(r *syncengine.ExecuteResult) { done = true },
		OnError:     func(err error) { gotErr = err },
	})
	c.newEngine = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) {
		return nil, fmt.Errorf("could not build engine")
	}
	c.Start(context.Background())
	if gotErr == nil {
		t.Fatal("expected OnError to be called")
	}
	if planBuilt {
		t.Fatal("expected OnPlanBuilt not to be called")
	}
	if done {
		t.Fatal("expected OnDone not to be called")
	}
}

// TestSyncController_EnsureDeviceFails covers the "RomM unreachable" Review
// Focus case: EnsureDevice is the first call that actually talks to the
// network, so a down/unreachable server surfaces here.
func TestSyncController_EnsureDeviceFails(t *testing.T) {
	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Zelda"}}}
	fe := &fakeEngine{plan: plan, ensureDeviceErr: fmt.Errorf("dial tcp: connection refused")}
	var gotErr error
	planBuilt := false
	done := false
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnPlanBuilt: func(p *model.SyncPlan) { planBuilt = true },
		OnDone:      func(r *syncengine.ExecuteResult) { done = true },
		OnError:     func(err error) { gotErr = err },
	})
	c.newEngine = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	c.Start(context.Background())
	if gotErr == nil {
		t.Fatal("expected OnError to be called")
	}
	if planBuilt {
		t.Fatal("expected OnPlanBuilt not to be called")
	}
	if done {
		t.Fatal("expected OnDone not to be called")
	}
}

// TestSyncController_MultipleConflictsResolvedOneAtATime covers Review Focus
// item 4: with two unresolved conflicts, OnConflict must be called for the
// first, and only after its resolve callback runs does the controller move
// on to the second — never both at once.
func TestSyncController_MultipleConflictsResolvedOneAtATime(t *testing.T) {
	plan := &model.SyncPlan{Actions: []model.SyncAction{
		{Decision: model.DecisionConflict, Game: "A", Conflict: &model.Conflict{}},
		{Decision: model.DecisionConflict, Game: "B", Conflict: &model.Conflict{}},
	}}
	fe := &fakeEngine{plan: plan, result: &syncengine.ExecuteResult{Succeeded: 2}}
	var order []string
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnConflict: func(a *model.SyncAction, resolve func(model.ConflictResolution)) {
			order = append(order, a.Game)
			if a.Game == "A" {
				// The other conflict must not have been handed to OnConflict
				// (let alone resolved) yet.
				if plan.Actions[1].Decision != model.DecisionConflict {
					t.Fatal("expected second conflict untouched while first is being resolved")
				}
				resolve(model.ResolutionKeepLocal)
			} else {
				// By now the first conflict must already be resolved.
				if plan.Actions[0].Decision != model.DecisionUpload {
					t.Fatal("expected first conflict already resolved before second is presented")
				}
				resolve(model.ResolutionKeepRemote)
			}
		},
		OnDone:  func(r *syncengine.ExecuteResult) {},
		OnError: func(err error) { t.Fatalf("unexpected error: %v", err) },
	})
	c.newEngine = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	c.Start(context.Background())
	if len(order) != 2 || order[0] != "A" || order[1] != "B" {
		t.Fatalf("expected conflicts resolved in order [A B], got %v", order)
	}
	if plan.Actions[0].Decision != model.DecisionUpload {
		t.Fatalf("expected action A resolved to upload, got %v", plan.Actions[0].Decision)
	}
	if plan.Actions[1].Decision != model.DecisionDownload {
		t.Fatalf("expected action B resolved to download, got %v", plan.Actions[1].Decision)
	}
}

// TestSyncController_ProgressReceivesSnapshotNotLivePlanPointer is a
// regression test for a data race a reviewer found: ExecuteWithProgress's
// onProgress wrapper used to hand cb.OnProgress a pointer aliasing the live
// plan.Actions backing array, which the engine goroutine keeps mutating
// (writing later actions) right after the call returns. workspace.go defers
// its own use of that argument into a fyne.Do closure that runs
// asynchronously, on a different goroutine — an unsynchronized read of a
// concurrently-written array. The fix is to copy the action synchronously,
// in the same goroutine ExecuteWithProgress calls back on, before handing it
// to cb.OnProgress, so the pointer a callback receives is never an alias
// into the live plan at all.
func TestSyncController_ProgressReceivesSnapshotNotLivePlanPointer(t *testing.T) {
	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Zelda"}}}
	fe := &fakeEngine{plan: plan, result: &syncengine.ExecuteResult{Succeeded: 1}}
	var gotPtr *model.SyncAction
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnProgress: func(a *model.SyncAction) { gotPtr = a },
		OnDone:     func(r *syncengine.ExecuteResult) {},
		OnError:    func(err error) { t.Fatalf("unexpected error: %v", err) },
	})
	c.newEngine = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	c.Start(context.Background())
	if gotPtr == nil {
		t.Fatal("expected OnProgress to be called")
	}
	if gotPtr == &plan.Actions[0] {
		t.Fatal("expected OnProgress to receive a snapshot copy, never a pointer aliasing plan.Actions directly")
	}
	if gotPtr.Game != "Zelda" {
		t.Fatalf("expected the snapshot to carry the action's data, got Game=%q", gotPtr.Game)
	}
}

// TestSyncController_PersistDeviceID_SavesWhenChanged is a regression test
// for a reviewer finding: EnsureDevice's returned model.Device was being
// discarded entirely, so a config with no pre-existing DeviceID would
// re-register a brand-new device with the RomM server on every single sync.
// persistDeviceID is Start's extracted fix (mirroring
// cmd/arksync/tui/sync.go's onSyncBuilt): when the returned device ID is new
// or different, persist it back to the config file it came from.
func TestSyncController_PersistDeviceID_SavesWhenChanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234"}
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}

	c := &syncController{}
	c.persistDeviceID(cfg, path, model.Device{ID: "dev-123"})

	if cfg.DeviceID != "dev-123" {
		t.Fatalf("expected cfg.DeviceID updated in memory, got %q", cfg.DeviceID)
	}
	saved, err := rommclient.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if saved.DeviceID != "dev-123" {
		t.Fatalf("expected persisted DeviceID %q, got %q", "dev-123", saved.DeviceID)
	}
}

// TestSyncController_PersistDeviceID_NoopWhenUnchanged asserts persistDeviceID
// doesn't rewrite the config file when the device ID hasn't actually changed
// (the common case: every sync after the first one).
func TestSyncController_PersistDeviceID_NoopWhenUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_abcdefgh1234", DeviceID: "dev-123"}
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}

	c := &syncController{}
	c.persistDeviceID(cfg, path, model.Device{ID: "dev-123"})

	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("expected no re-write when the device ID is unchanged")
	}
}

// TestSyncController_PersistDeviceID_NoopWhenConfigNil asserts
// persistDeviceID never panics or touches the filesystem when cfg is nil —
// the case when c.newEngine was injected (the test seam) and Start never
// resolved a real config at all.
func TestSyncController_PersistDeviceID_NoopWhenConfigNil(t *testing.T) {
	c := &syncController{}
	c.persistDeviceID(nil, "", model.Device{ID: "dev-123"}) // must not panic
}

// writeConfigDialogOwnerFile writes an owner.md naming nickname at dir's
// root, as a card would carry it.
func writeOwnerFile(t *testing.T, dir, nickname string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "owner.md"), []byte(nickname+"\n"), 0o644); err != nil {
		t.Fatalf("writing owner.md: %v", err)
	}
}

// withIsolatedConfigHome points os.UserConfigDir (and so
// rommclient.DefaultConfigPath, which resolveConfig calls directly) at a
// fresh temp dir, so these tests never touch the real machine's config.
func withIsolatedConfigHome(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
}

func TestSyncController_ResolveConfig_CardOwnerUsedWhenNoDefault(t *testing.T) {
	withIsolatedConfigHome(t)
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	cardPath := t.TempDir()
	writeOwnerFile(t, cardPath, "bob")

	c := &syncController{}
	got, _, err := c.resolveConfig(cardPath)
	if err != nil {
		t.Fatalf("resolveConfig: %v", err)
	}
	if got.Token != "rmm_bob" {
		t.Fatalf("Token = %q, want bob's token (from owner.md)", got.Token)
	}
}

func TestSyncController_ResolveConfig_CardOwnerBeatsPersistedDefault(t *testing.T) {
	withIsolatedConfigHome(t)
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	cfg := &rommclient.Config{URL: "https://romm.local"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")
	if err := cfg.SetActiveAccount("alice"); err != nil {
		t.Fatalf("setup SetActiveAccount: %v", err)
	}
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	cardPath := t.TempDir()
	writeOwnerFile(t, cardPath, "bob")

	c := &syncController{}
	got, _, err := c.resolveConfig(cardPath)
	if err != nil {
		t.Fatalf("resolveConfig: %v", err)
	}
	if got.Token != "rmm_bob" {
		t.Fatalf("Token = %q, want bob's token (owner.md overrides the persisted default)", got.Token)
	}
}

func TestSyncController_ResolveConfig_UnknownCardOwnerErrors(t *testing.T) {
	withIsolatedConfigHome(t)
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	cardPath := t.TempDir()
	writeOwnerFile(t, cardPath, "carol")

	c := &syncController{}
	_, _, err = c.resolveConfig(cardPath)
	if err == nil {
		t.Fatal("expected an error for an owner.md naming an unusable account")
	}
	if !strings.Contains(err.Error(), "owner.md") || !strings.Contains(err.Error(), "carol") {
		t.Fatalf("error = %q, want it to mention owner.md and the offending name", err.Error())
	}
}

func TestSyncController_ResolveConfig_NoOwnerFile_FallsBackToDefault(t *testing.T) {
	withIsolatedConfigHome(t)
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	cardPath := t.TempDir() // no owner.md

	c := &syncController{}
	got, _, err := c.resolveConfig(cardPath)
	if err != nil {
		t.Fatalf("resolveConfig: %v", err)
	}
	if got.Token != "rmm_alice" {
		t.Fatalf("Token = %q, want alice's token (sole usable account, no owner.md)", got.Token)
	}
}

// TestSyncController_ResolveConfig_NoAccountsReturnsConfigDirectly covers
// the len(cfg.Accounts) == 0 short-circuit: a config with just a bare
// URL/Token (no per-account entries at all — the common single-user setup)
// is returned as-is, without ever consulting owner.md.
func TestSyncController_ResolveConfig_NoAccountsReturnsConfigDirectly(t *testing.T) {
	withIsolatedConfigHome(t)
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_solo"}
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	cardPath := t.TempDir() // no owner.md; irrelevant here anyway

	c := &syncController{}
	got, gotPath, err := c.resolveConfig(cardPath)
	if err != nil {
		t.Fatalf("resolveConfig: %v", err)
	}
	if got.Token != "rmm_solo" {
		t.Fatalf("Token = %q, want %q", got.Token, "rmm_solo")
	}
	if gotPath != path {
		t.Fatalf("path = %q, want %q", gotPath, path)
	}
}

// TestSyncController_ResolveConfig_DefaultConfigPathFails covers the
// rommclient.DefaultConfigPath() error branch: with neither
// XDG_CONFIG_HOME nor HOME set, os.UserConfigDir() itself fails.
func TestSyncController_ResolveConfig_DefaultConfigPathFails(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")

	c := &syncController{}
	_, _, err := c.resolveConfig(t.TempDir())
	if err == nil {
		t.Fatal("expected an error when DefaultConfigPath() itself fails")
	}
}

// TestSyncController_ResolveConfig_LoadConfigInvalidJSONErrors covers the
// rommclient.LoadConfigWithEnvOverrides error branch: an existing but
// invalid-JSON config.local.json must surface as an error here too, not
// just through the Server Configuration screen's own loadConfigForDialog
// (see config_dialog_test.go's TestLoadConfigForDialog_PropagatesOtherErrors).
func TestSyncController_ResolveConfig_LoadConfigInvalidJSONErrors(t *testing.T) {
	withIsolatedConfigHome(t)
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	c := &syncController{}
	_, _, err = c.resolveConfig(t.TempDir())
	if err == nil {
		t.Fatal("expected an error for an invalid-JSON config file")
	}
}

// TestSyncController_ResolveConfig_CardOwnerUsernameErrors covers
// cardowner.Username's error branch (as opposed to its "no owner.md" ("",
// nil) case already covered elsewhere): owner.md existing as a directory
// instead of a file makes it fail to read as one.
func TestSyncController_ResolveConfig_CardOwnerUsernameErrors(t *testing.T) {
	withIsolatedConfigHome(t)
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	cardPath := t.TempDir()
	if err := os.Mkdir(filepath.Join(cardPath, "owner.md"), 0o755); err != nil {
		t.Fatalf("Mkdir owner.md: %v", err)
	}

	c := &syncController{}
	_, _, err = c.resolveConfig(cardPath)
	if err == nil {
		t.Fatal("expected an error when owner.md can't be read as a file")
	}
}

// TestSyncController_ResolveConfig_AmbiguousMultipleAccountsNoOwnerNoDefault
// covers the final fallback error: multiple accounts configured, no
// owner.md on the card, and no persisted default — nothing can settle
// which account to use, so this must be a plain error (Review Focus: no
// account-picker UI in this task's scope).
func TestSyncController_ResolveConfig_AmbiguousMultipleAccountsNoOwnerNoDefault(t *testing.T) {
	withIsolatedConfigHome(t)
	path, err := rommclient.DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath: %v", err)
	}
	cfg := &rommclient.Config{URL: "https://romm.local", Token: "rmm_alice"}
	cfg.SetAccount("alice", 1, "rmm_alice")
	cfg.SetAccount("bob", 2, "rmm_bob")
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		t.Fatalf("setup SaveConfig: %v", err)
	}
	cardPath := t.TempDir() // no owner.md

	c := &syncController{}
	_, _, err = c.resolveConfig(cardPath)
	if err == nil {
		t.Fatal("expected an ambiguous-accounts error")
	}
	if !strings.Contains(err.Error(), "multiple") {
		t.Fatalf("error = %q, want it to mention the ambiguity", err.Error())
	}
}

// TestSyncController_BuildPlanFails covers Start's BuildPlan error branch.
func TestSyncController_BuildPlanFails(t *testing.T) {
	fe := &fakeEngine{buildPlanErr: fmt.Errorf("could not build plan")}
	var gotErr error
	done := false
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnDone:  func(r *syncengine.ExecuteResult) { done = true },
		OnError: func(err error) { gotErr = err },
	})
	c.newEngine = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	c.Start(context.Background())
	if gotErr == nil {
		t.Fatal("expected OnError to be called")
	}
	if done {
		t.Fatal("expected OnDone not to be called")
	}
}

// TestSyncController_ExecuteFails covers Start's ExecuteWithProgress error
// branch.
func TestSyncController_ExecuteFails(t *testing.T) {
	plan := &model.SyncPlan{Actions: []model.SyncAction{{Decision: model.DecisionUpload, Game: "Zelda"}}}
	fe := &fakeEngine{plan: plan, executeErr: fmt.Errorf("transfer failed")}
	var gotErr error
	done := false
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnDone:  func(r *syncengine.ExecuteResult) { done = true },
		OnError: func(err error) { gotErr = err },
	})
	c.newEngine = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	c.Start(context.Background())
	if gotErr == nil {
		t.Fatal("expected OnError to be called")
	}
	if done {
		t.Fatal("expected OnDone not to be called")
	}
}

// TestSyncController_NoConflictHandlerConfiguredErrors covers both Start's
// resolveConflicts-error branch and resolveConflicts' own
// "c.cb.OnConflict == nil" branch directly: a plan with an unresolved
// conflict but no OnConflict callback configured must fail outright rather
// than silently skip the conflict.
func TestSyncController_NoConflictHandlerConfiguredErrors(t *testing.T) {
	plan := &model.SyncPlan{Actions: []model.SyncAction{
		{Decision: model.DecisionConflict, Game: "Metroid", Conflict: &model.Conflict{}},
	}}
	fe := &fakeEngine{plan: plan, result: &syncengine.ExecuteResult{Succeeded: 1}}
	var gotErr error
	done := false
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnDone:  func(r *syncengine.ExecuteResult) { done = true },
		OnError: func(err error) { gotErr = err },
	})
	c.newEngine = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	c.Start(context.Background())
	if gotErr == nil {
		t.Fatal("expected OnError to be called")
	}
	if !strings.Contains(gotErr.Error(), "no conflict handler is configured") {
		t.Fatalf("error = %q, want it to mention the missing conflict handler", gotErr.Error())
	}
	if done {
		t.Fatal("expected OnDone not to be called")
	}

	// Also exercise resolveConflicts directly, in isolation from Start.
	c2 := &syncController{}
	if err := c2.resolveConflicts(plan); err == nil {
		t.Fatal("expected resolveConflicts itself to error with no OnConflict configured")
	}
}

// TestSyncController_ConflictApplyInvalidResolutionErrors covers
// resolveConflicts' "conflict.Apply returned an error" branch: resolving
// with model.ResolutionPending (not a real user choice) must propagate
// conflict.Apply's rejection as Start's own error.
func TestSyncController_ConflictApplyInvalidResolutionErrors(t *testing.T) {
	plan := &model.SyncPlan{Actions: []model.SyncAction{
		{Decision: model.DecisionConflict, Game: "Metroid", Conflict: &model.Conflict{}},
	}}
	fe := &fakeEngine{plan: plan, result: &syncengine.ExecuteResult{Succeeded: 1}}
	var gotErr error
	done := false
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnConflict: func(a *model.SyncAction, resolve func(model.ConflictResolution)) {
			resolve(model.ResolutionPending) // not a real choice -> conflict.Apply rejects it
		},
		OnDone:  func(r *syncengine.ExecuteResult) { done = true },
		OnError: func(err error) { gotErr = err },
	})
	c.newEngine = func(cfg *rommclient.Config, cardPath string) (syncEngine, error) { return fe, nil }
	c.Start(context.Background())
	if gotErr == nil {
		t.Fatal("expected OnError to be called")
	}
	if done {
		t.Fatal("expected OnDone not to be called")
	}
}

// TestSyncController_UsesRealEngineAndResolveConfigWhenNoEngineInjected
// covers Start's "c.newEngine == nil" branch — the production default this
// package's other tests always bypass by injecting a fake. isolating
// XDG_CONFIG_HOME/ROMM_SYNC_* at an empty, fresh config makes
// resolveConfig's own LoadConfigWithEnvOverrides fail deterministically
// (missing URL/token) without any real network access, so Start's
// `builder = newRealEngine` line runs (newRealEngine itself is covered
// directly below) and then fails fast inside resolveConfig, before ever
// reaching newRealEngine's own call.
func TestSyncController_UsesRealEngineAndResolveConfigWhenNoEngineInjected(t *testing.T) {
	withIsolatedConfigHome(t)
	t.Setenv("ROMM_SYNC_URL", "")
	t.Setenv("ROMM_SYNC_TOKEN", "")

	var gotErr error
	c := newSyncController(func() (string, error) { return "/mnt/card", nil }, syncCallbacks{
		OnError: func(err error) { gotErr = err },
	})
	// c.newEngine deliberately left nil.
	c.Start(context.Background())
	if gotErr == nil {
		t.Fatal("expected OnError to be called once resolveConfig fails on a config-less machine")
	}
}

// TestNewRealEngine_InvalidConfigReturnsError covers newRealEngine's
// rommclient.NewClientFromConfig error branch.
func TestNewRealEngine_InvalidConfigReturnsError(t *testing.T) {
	_, err := newRealEngine(&rommclient.Config{}, t.TempDir())
	if err == nil {
		t.Fatal("expected an error for a config with no URL/token")
	}
}

// TestNewRealEngine_ValidConfigWithDeviceIDBuildsEngine covers the rest of
// newRealEngine: a valid https:// config with a DeviceID set exercises the
// WithDevice(...) option branch and the final syncengine.New(...) call —
// no real network access happens at construction (rommclient.NewClient
// only parses/validates the URL; syncengine.New only resolves local
// defaults), so this is safe without a real RomM server.
func TestNewRealEngine_ValidConfigWithDeviceIDBuildsEngine(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.example.lan", Token: "tok123", DeviceID: "dev-1"}
	eng, err := newRealEngine(cfg, t.TempDir())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if eng == nil {
		t.Fatal("expected a non-nil engine")
	}
}
