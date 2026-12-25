// Package syncengine is MOT01: the orchestration layer connecting
// internal/rommclient (talks to the RomM server) and internal/mapping
// (knows where local ArkOS saves live). It builds a model.SyncPlan from a
// negotiate round-trip (BuildPlan) and executes it (Execute), with
// post-transfer content-integrity verification, backup-before-overwrite,
// session logging, and cancellation safety built in. See
// docs-work/DOC-MOT01.md for the full design writeup (plan-building flow,
// execution flow, the exact backup scheme, the session-log format, and
// cancellation semantics).
//
// This package has zero UI-specific code — both the CLI (LIN01) and GUI
// (INT01) are meant to depend on it directly, never on each other (see
// docs-work/DOC-SYN01.md section 3's package DAG: model -> rommclient +
// mapping -> syncengine -> conflict -> cli/gui). The public surface is
// deliberately small:
//
//   - New(client, scanOpts, opts...) (*Engine, error)
//   - (*Engine).EnsureDevice(ctx) (model.Device, error)
//   - (*Engine).BuildPlan(ctx) (*BuildResult, error)       — side-effect-free by construction; this IS the dry-run mode (MOT01.3)
//   - (*Engine).Execute(ctx, plan) (*ExecuteResult, error) — performs the plan; never touches a DecisionConflict action
//   - (*Engine).ExecuteWithProgress(ctx, plan, onProgress) (*ExecuteResult, error) — Execute, plus a callback invoked after each action finishes, for a caller (the TUI, SHE01.4) that wants to stream progress instead of only seeing it once the whole plan has run
//   - (*Engine).OverwriteLocalFile(root, destPath, content) (string, error) — exported so internal/conflict (RES01) can apply a conflict resolution through the exact same backup+atomic-write path Execute uses for an ordinary download (see the RES01.4 ruling in docs-work/TODO-CONTEXT.md)
//   - ScanLocal(scanOpts) ([]model.Save, []error)           — local-inventory scan on its own, exposed in case a caller wants it standalone (e.g. a future CLI debug command)
//
// MAR01.5 (owners.go) adds a small, separate surface for detecting and
// resolving a save shared between a card's marked users (see
// docs-work/DOC-MAR01.md section 6): DetectSaveCollisions compares several
// already-built SyncPlans by rom_id; (*Engine).ResolveOwnerCollisions and
// DuplicateROMForUser act on what it finds, via the same client/backup
// primitives the rest of this package already uses — no new engine type.
//
// # Security
//
// See docs-work/DOC-MOT01.md's "Cybersecurity considerations" section for
// the specifics of what SECURITY.md items this package implements: every
// downloaded save's MD5 is verified against the negotiated content_hash
// before it is ever written to the real save location (section 5); every
// local file about to be overwritten by any sync action is backed up first,
// not just in a conflict (section 9, per the RES01.4 ruling that this
// mechanism lives here); every destination path is validated to stay inside
// the configured EASYROMS root before being opened for write (section 4);
// and Execute never leaves a half-written file in place of a good one on
// cancellation (temp-file-then-atomic-rename, MOT01.5).
package syncengine
