// Package conflict is RES01: the shared conflict-resolution UX/flow layer
// consumed by both the CLI (LIN01) and, later, the GUI (INT01). The data
// type itself (model.Conflict, model.ConflictResolution) already lives in
// internal/model — this package is the decision flow layered on top of it,
// plus the plain-language presentation of a conflict and, after execution,
// of its backup.
//
// Product decision, fixed from the start (see ../../IDEA.md and
// docs-work/TODO-CONTEXT.md's RES01 section): this app never auto-resolves
// a real sync conflict (both sides changed since the last sync) — it is
// always reported clearly and the user chooses. Nothing in this package
// picks a resolution on its own; PolicyKeepLocal/PolicyKeepRemote/PolicySkip
// are only ever selected by an explicit, named choice the caller already
// made (a CLI flag, a GUI button, a prompt answer) before calling Resolve.
//
// # How a resolved conflict becomes an executable action
//
// internal/syncengine's Execute (see docs-work/DOC-MOT01.md section 3) never
// executes a model.SyncAction whose Decision is model.DecisionConflict,
// regardless of Conflict.Resolution — conflicts are always left exactly as
// BuildPlan produced them, by design, since syncengine must not depend on
// this package (that would be a cycle in the project's package DAG: see
// docs-work/project-context-summary.md's "Package layout" section).
//
// So this package's Apply (and the Resolve loop that calls it per-conflict)
// adapts a resolved conflict into the action shape Execute already knows
// how to run, in place, before the caller hands the plan to Execute:
//
//   - model.ResolutionKeepLocal  -> action.Decision = model.DecisionUpload
//   - model.ResolutionKeepRemote -> action.Decision = model.DecisionDownload
//   - model.ResolutionSkip       -> action.Status = model.ActionSkipped (Decision left as DecisionConflict)
//
// This works because BuildPlan already populates every field a conflict
// action needs for Execute to run it as an upload/download — RomID, Slot,
// LocalSave, RemoteSaveID, RemoteHash, RemoteModifiedAt are all set on a
// DecisionConflict action exactly the same as on a DecisionUpload/
// DecisionDownload one (see internal/syncengine/plan.go); only Decision and
// Conflict differ. Execute's switch statement checks action.Status ==
// model.ActionSkipped before it checks action.Decision, so pre-setting
// Status to ActionSkipped for a skip resolution means Execute counts it and
// leaves it untouched, rather than overwriting it with its own generic
// "conflict: never auto-resolved" message.
//
// Choosing to adapt the action here, rather than changing Execute to also
// look at Conflict.Resolution, keeps the RES01.4 ruling intact (syncengine
// has zero knowledge of this package) and means a ResolutionKeepRemote
// conflict gets backed up and atomically applied through the exact same
// performDownload path (and therefore the exact same backup-before-
// overwrite mechanism) as an ordinary download — no special-cased write
// path for conflict resolutions exists anywhere.
//
// # Backup surfacing (RES01.4)
//
// The backup-before-overwrite mechanism itself lives entirely in
// internal/syncengine (the 2026-10-29 ruling recorded in
// docs-work/TODO-CONTEXT.md) — this package never writes a backup. What
// this package adds is surfacing that a backup happened, in plain language,
// to the user: after Execute returns, read the resolved action's own
// model.SyncAction.BackupPath (populated directly by Execute — see
// docs-work/DOC-MOT01.md) and pass it to DescribeBackup. An earlier version
// of this package had to reverse-parse syncengine's session-log JSON to
// recover this, because BackupPath didn't exist on model.SyncAction yet;
// see docs-work/DOC-RES01.md section 5 for that history, now resolved.
package conflict
