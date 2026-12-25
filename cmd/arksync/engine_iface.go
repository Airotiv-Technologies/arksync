package main

import (
	"context"

	"arksync/internal/model"
	"arksync/internal/syncengine"
)

// SyncEngine captures exactly the *syncengine.Engine methods cmdSync drives.
// syncengine.Engine is a concrete struct, not an interface (by design — see
// docs-work/DOC-MOT01.md), so this package defines its own small interface,
// scoped to just what it calls, purely as a unit-test seam: *syncengine.Engine
// satisfies this structurally (Go's implicit interface satisfaction), with
// zero changes needed to internal/syncengine, and tests substitute a fake
// implementation to exercise cmdSync's BuildPlan -> Resolve -> Execute
// orchestration without a real RomM server or a real EASYROMS card.
type SyncEngine interface {
	EnsureDevice(ctx context.Context) (model.Device, error)
	BuildPlan(ctx context.Context) (*syncengine.BuildResult, error)
	Execute(ctx context.Context, plan *model.SyncPlan) (*syncengine.ExecuteResult, error)

	// BuildGamePlan/ExecuteGames are the ROM (games) sync counterpart to
	// BuildPlan/Execute (SIN01), wired into cmdSync's "sync" command by
	// COR01.2 after confirming they were implemented in internal/syncengine
	// but never actually called from any CLI/TUI entry point — `sync` ran
	// save sync only, so ROM sync appeared broken even though the engine
	// code for it worked and was already covered by its own direct tests.
	BuildGamePlan(ctx context.Context) (*syncengine.GameBuildResult, error)
	ExecuteGames(ctx context.Context, plan *model.GamePlan) (*syncengine.GameExecuteResult, error)
}

// compile-time assertion that the real engine satisfies the interface above.
var _ SyncEngine = (*syncengine.Engine)(nil)
