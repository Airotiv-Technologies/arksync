package gui

import (
	"context"
	"fmt"

	"arksync/internal/cardowner"
	"arksync/internal/conflict"
	"arksync/internal/model"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"
)

// syncEngine captures exactly the *syncengine.Engine methods the Sync
// Workspace screen drives — the same seam cmd/arksync/tui's own syncEngine
// interface gives its Model (tui/sync.go), duplicated here (not imported:
// this package has no reason to depend on tui, and package main can't be
// imported either way) so this controller stays independently testable
// against a fake.
type syncEngine interface {
	EnsureDevice(ctx context.Context) (model.Device, error)
	BuildPlan(ctx context.Context) (*syncengine.BuildResult, error)
	ExecuteWithProgress(ctx context.Context, plan *model.SyncPlan, onProgress syncengine.ProgressFunc) (*syncengine.ExecuteResult, error)
}

// compile-time assertion that the real engine satisfies the interface above.
var _ syncEngine = (*syncengine.Engine)(nil)

// newRealEngine builds the real *syncengine.Engine a production sync run
// uses: a rommclient.Client from cfg, plus the engine itself scoped to
// cardPath. It mirrors cmd/arksync/tui/sync.go's own newRealEngine exactly.
// It is syncController's default newEngine (nil means use this).
func newRealEngine(cfg *rommclient.Config, cardPath string) (syncEngine, error) {
	client, err := rommclient.NewClientFromConfig(cfg)
	if err != nil {
		return nil, err
	}
	var opts []syncengine.Option
	if cfg.DeviceID != "" {
		opts = append(opts, syncengine.WithDevice(model.Device{ID: cfg.DeviceID}))
	}
	return syncengine.New(client, syncengine.ScanOptions{EASYROMSRoot: cardPath}, opts...)
}

// syncCallbacks are the plain, UI-toolkit-agnostic hooks syncController
// drives a sync run through. workspace.go supplies these, wrapping every
// function body in fyne.Do before touching a widget — this package itself
// never imports anything Fyne-specific, so it stays trivially unit-testable
// (see sync_controller_test.go).
type syncCallbacks struct {
	// OnPlanBuilt fires once, right after BuildPlan succeeds, with the full
	// plan (before any conflict is resolved).
	OnPlanBuilt func(*model.SyncPlan)

	// OnConflict fires once per unresolved conflict, in plan order, one at a
	// time: the next conflict is not presented until resolve is called for
	// the current one. resolve must be called exactly once, with one of
	// model.ResolutionKeepLocal, model.ResolutionKeepRemote, or
	// model.ResolutionSkip.
	OnConflict func(action *model.SyncAction, resolve func(model.ConflictResolution))

	// OnProgress fires once per action, right after ExecuteWithProgress
	// finishes it — see syncengine.ProgressFunc's own doc comment: the
	// passed pointer must not be retained past the call.
	OnProgress func(*model.SyncAction)

	// OnDone fires once execution finishes, with ExecuteWithProgress's
	// result.
	OnDone func(*syncengine.ExecuteResult)

	// OnError fires, instead of any other callback for the remainder of the
	// run, the moment any stage fails. Start returns immediately afterward.
	OnError func(error)
}

// syncController drives one Sync Workspace button-click's worth of work:
// resolve config, build the engine, build the plan, resolve conflicts, then
// execute — reporting each stage through cb. It mirrors the orchestration
// cmd/arksync/tui/sync.go's Model drives via Bubble Tea messages, but
// exposed as plain synchronous callbacks instead, so workspace.go's Fyne
// widgets can drive it without this package knowing Fyne exists.
type syncController struct {
	detectCard func() (string, error)
	cb         syncCallbacks

	// newEngine builds the syncEngine for one run. nil means use
	// newRealEngine; tests inject a fake here instead of going through real
	// config/network/filesystem access.
	newEngine func(cfg *rommclient.Config, cardPath string) (syncEngine, error)
}

// newSyncController creates a syncController. detectCard resolves the
// EASYROMS card's mount point (same seam as tui.Model.detectCard).
func newSyncController(detectCard func() (string, error), cb syncCallbacks) *syncController {
	return &syncController{detectCard: detectCard, cb: cb}
}

// fail reports err via cb.OnError, if set, so a test (or a caller) that
// leaves a callback nil never panics.
func (c *syncController) fail(err error) {
	if c.cb.OnError != nil {
		c.cb.OnError(err)
	}
}

// resolveConfig loads arksync's config and settles which RomM account to use
// for this run, mirroring tui/sync.go's startSync decision tree: the card's
// own owner.md (internal/cardowner), if cardPath carries one, overrides this
// machine's configured default — the same precedence as the CLI and TUI, so
// a different card auto-picks a different account here too. Per this task's
// original scope (see sync_controller_test.go's brief), an ambiguous
// multi-account config — nothing (no owner.md, no default) can settle it on
// its own — is surfaced as a plain error rather than an account-picker UI.
// path is returned alongside cfg so a newly-registered device ID can later
// be persisted back to the exact file it was loaded from (see
// persistDeviceID).
func (c *syncController) resolveConfig(cardPath string) (cfg *rommclient.Config, path string, err error) {
	path, err = rommclient.DefaultConfigPath()
	if err != nil {
		return nil, "", err
	}
	cfg, err = rommclient.LoadConfigWithEnvOverrides(path)
	if err != nil {
		return nil, "", err
	}

	if len(cfg.Accounts) == 0 {
		return cfg, path, nil
	}
	cardOwner, err := cardowner.Username(cardPath)
	if err != nil {
		return nil, "", err
	}
	if acct, ok := cfg.ResolveSyncAccount(cardOwner); ok {
		return cfg.WithToken(acct.Token), path, nil
	}
	if cardOwner != "" {
		return nil, "", fmt.Errorf("owner.md on the card names %q, but no such usable account is configured (see `arksync config users`)", cardOwner)
	}
	return nil, "", fmt.Errorf("multiple RomM accounts configured; set a default with `arksync config users default`")
}

// persistDeviceID mirrors cmd/arksync/tui/sync.go's onSyncBuilt: when
// EnsureDevice returns a device ID that's new or different from the one
// already in cfg, persist it back to disk so a future sync reuses the same
// registered device instead of RegisterDevice creating a brand-new device
// registration with the server on every single sync.
//
// cfg is nil whenever c.newEngine was injected (the test seam) — this is a
// deliberate no-op in that case, the same way resolveConfig itself never
// touches real config/network/filesystem access when a fake engine is
// injected (see Start's doc comment).
//
// A failure to persist is treated as non-fatal, mirroring onSyncBuilt's own
// behavior (it appends a warning to the TUI's output but does not abort the
// sync). syncCallbacks has no warning channel for this task's scope, so the
// failure is silently swallowed rather than aborting an otherwise-successful
// sync over a best-effort bookkeeping write; the worst case is the next sync
// re-registering a device again, exactly like before this fix.
func (c *syncController) persistDeviceID(cfg *rommclient.Config, path string, device model.Device) {
	if cfg == nil || device.ID == "" || device.ID == cfg.DeviceID {
		return
	}
	cfg.DeviceID = device.ID
	_ = rommclient.SaveConfig(path, cfg)
}

// Start runs one sync to completion: resolve config, build the engine,
// EnsureDevice, BuildPlan, resolve any conflicts one at a time, then
// ExecuteWithProgress. It is synchronous/blocking — it does not spawn its
// own goroutine, so a caller (a test, or workspace.go's `go
// controller.Start(ctx)`) controls whether/how it runs off its own
// goroutine. Any error at any stage calls cb.OnError and returns
// immediately; Start never panics.
//
// Config is only resolved from disk when c.newEngine is nil (i.e. the real
// engine builder, newRealEngine, is going to be used) — an injected
// c.newEngine (the test seam) never sees real config/network/filesystem
// access, since it is only ever handed a fake that ignores its cfg
// argument.
func (c *syncController) Start(ctx context.Context) {
	cardPath, err := c.detectCard()
	if err != nil {
		c.fail(fmt.Errorf("could not auto-detect the EASYROMS card: %w", err))
		return
	}

	builder := c.newEngine
	var cfg *rommclient.Config
	var cfgPath string
	if builder == nil {
		builder = newRealEngine
		cfg, cfgPath, err = c.resolveConfig(cardPath)
		if err != nil {
			c.fail(err)
			return
		}
	}

	engine, err := builder(cfg, cardPath)
	if err != nil {
		c.fail(err)
		return
	}

	device, err := engine.EnsureDevice(ctx)
	if err != nil {
		c.fail(err)
		return
	}
	c.persistDeviceID(cfg, cfgPath, device)

	buildResult, err := engine.BuildPlan(ctx)
	if err != nil {
		c.fail(err)
		return
	}
	plan := buildResult.Plan

	if c.cb.OnPlanBuilt != nil {
		c.cb.OnPlanBuilt(plan)
	}

	if err := c.resolveConflicts(plan); err != nil {
		c.fail(err)
		return
	}

	result, err := engine.ExecuteWithProgress(ctx, plan, func(a *model.SyncAction) {
		if c.cb.OnProgress != nil {
			// Copied synchronously, inside this same (background) call,
			// right after ExecuteWithProgress finished mutating a and
			// before it moves on to mutate the next action — see
			// syncengine.ProgressFunc's own doc comment, and
			// cmd/arksync/tui/sync.go's syncFlow.nextItem doc comment for
			// the identical hazard in the TUI. cb.OnProgress is handed this
			// goroutine-local copy, never a pointer aliasing the live
			// plan.Actions backing array: a caller (workspace.go) that defers
			// reading the action — e.g. inside fyne.Do, which runs
			// asynchronously relative to this goroutine — would otherwise be
			// an unsynchronized concurrent read racing against this same
			// background call's subsequent writes to other actions in the
			// same backing array.
			cp := *a
			c.cb.OnProgress(&cp)
		}
	})
	if err != nil {
		c.fail(err)
		return
	}

	if c.cb.OnDone != nil {
		c.cb.OnDone(result)
	}
}

// resolveConflicts walks plan.Conflicts() in order, presenting each one to
// cb.OnConflict and blocking until its resolve callback has been invoked,
// before moving on to the next — conflicts are resolved one at a time, never
// concurrently (Review Focus: multiple conflicts resolved one at a time).
func (c *syncController) resolveConflicts(plan *model.SyncPlan) error {
	for _, action := range plan.Conflicts() {
		if c.cb.OnConflict == nil {
			return fmt.Errorf("sync: unresolved conflict for %q but no conflict handler is configured", action.Game)
		}

		done := make(chan error, 1)
		c.cb.OnConflict(action, func(r model.ConflictResolution) {
			done <- conflict.Apply(action, r)
		})
		if err := <-done; err != nil {
			return err
		}
	}
	return nil
}
