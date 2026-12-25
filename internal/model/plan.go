package model

import "time"

// ActionStatus tracks a SyncAction's execution outcome. Zero value
// (ActionPending) before internal/syncengine's plan executor (MOT01.2) has
// run the action.
type ActionStatus string

const (
	ActionPending   ActionStatus = "pending"
	ActionSucceeded ActionStatus = "succeeded"
	ActionFailed    ActionStatus = "failed"
	ActionSkipped   ActionStatus = "skipped"
)

// SyncAction is one planned — and, after execution, executed — step for a
// single save. The sync engine (MOT01.1) builds one SyncAction per save
// from the server's negotiate response. It carries enough information both
// to execute the step (MOT01.2) and to render it in a dry-run/preview
// display (MOT01.3), so the CLI's --dry-run flag and the GUI's pre-sync
// preview screen can share one rendering of the same data instead of each
// inventing its own.
type SyncAction struct {
	Decision SyncDecision

	Game     string
	Platform string
	RomID    int64
	Slot     string

	// LocalSave is the local file info for this action. It is the zero
	// value for a DecisionDownload where no local file exists yet.
	LocalSave Save

	// RemoteSaveID/RemoteHash/RemoteModifiedAt mirror the server's side of
	// this save, as reported by negotiate. Zero values when there is no
	// remote save yet (e.g. a fresh DecisionUpload).
	RemoteSaveID     int64
	RemoteHash       string
	RemoteModifiedAt time.Time

	// Conflict is set when Decision == DecisionConflict, carrying the
	// detail internal/conflict needs to let the user choose. Nil for every
	// other decision.
	Conflict *Conflict

	// Status and Err are populated by the plan executor (MOT01.2); both are
	// zero/empty for an unexecuted (dry-run) plan.
	Status ActionStatus
	Err    string

	// BackupPath is the path internal/syncengine's executor backed up the
	// local file to before overwriting it (SECURITY.md section 9), if any
	// overwrite happened for this action. Empty when no local file existed
	// to back up (e.g. a DecisionDownload with no prior local save) or the
	// action was never executed. Populated directly on the action (added
	// 2026-10-29) rather than requiring a caller to re-parse the session
	// log, specifically so internal/conflict can surface "the previous
	// version was saved to <path>" after resolving and executing a
	// conflict, without reaching into syncengine's on-disk log format.
	BackupPath string

	// NoLocalFile is true when BuildPlan had no local save at all to pair
	// this decision with (COR01.1 follow-up, 2026-10-31): the decision came
	// back from negotiate (typically via RestoreUnlisted) for a rom_id/slot
	// this device never sent in its own save inventory — e.g. the ROM is
	// already on the card but its save was deleted/never created, or the
	// game has only ever been played on another device. This is the
	// opposite direction from the far more common "no matching RomM game
	// found for this save" skip (which does have a LocalSave, just no
	// remote match) — a caller that wants to surface "RomM has something
	// Ark doesn't" prominently (e.g. a UI's filtered change list) should key
	// off this flag rather than Status alone, since both a resolved
	// download (Status ends up Succeeded/Failed, see
	// internal/syncengine.resolveRestoreDestination) and an unresolved one
	// (Status stays Skipped) set it.
	NoLocalFile bool
}

// SyncPlan is the full set of actions for one sync run: built from a
// negotiate response, optionally shown as a dry-run preview, then executed
// as a unit by internal/syncengine. Both the CLI and GUI operate on the
// same SyncPlan so sync behavior (including cancellation, MOT01.5) is
// identical regardless of frontend.
type SyncPlan struct {
	Device    Device
	CreatedAt time.Time
	Actions   []SyncAction
}

// Conflicts returns pointers to the plan's actions that are unresolved
// conflicts (DecisionConflict with a Conflict whose Resolution is still
// ResolutionPending), for internal/conflict to present to the user. The
// returned pointers alias p.Actions, so setting Conflict.Resolution through
// them updates the plan in place.
func (p *SyncPlan) Conflicts() []*SyncAction {
	var out []*SyncAction
	for i := range p.Actions {
		a := &p.Actions[i]
		if a.Decision == DecisionConflict && a.Conflict != nil && a.Conflict.Resolution == ResolutionPending {
			out = append(out, a)
		}
	}
	return out
}
