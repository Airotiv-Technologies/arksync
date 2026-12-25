package model

import "time"

// ConflictResolution is the user's choice for one Conflict. Shared verbatim
// between the CLI (RES01.2's --on-conflict=ask|keep-local|keep-remote|skip
// flag) and the GUI (RES01.3's per-game choice buttons) so both drive the
// same execution path in internal/syncengine with the same values.
type ConflictResolution string

const (
	// ResolutionPending is the zero value: no decision has been made yet.
	ResolutionPending ConflictResolution = ""

	// ResolutionKeepLocal means keep the local save and upload it,
	// overwriting the server's version.
	ResolutionKeepLocal ConflictResolution = "keep_local"

	// ResolutionKeepRemote means keep the server's save and download it,
	// overwriting the local version.
	ResolutionKeepRemote ConflictResolution = "keep_remote"

	// ResolutionSkip means leave both sides untouched for this save and
	// revisit it on a future sync.
	ResolutionSkip ConflictResolution = "skip"
)

// Conflict describes one save the server reported as DecisionConflict: both
// local and remote sides changed since the last sync, so per IDEA.md's
// product decision the app must never auto-resolve it. This type is the
// shared data model RES01.1 calls for — both the CLI and GUI render the
// same fields so they present identical facts for the same decision.
//
// Before any overwrite resulting from a Conflict's resolution, RES01.4
// requires backing up the side about to be overwritten — a data-safety
// control noted in SECURITY.md, not just UX.
type Conflict struct {
	// Game is a human-readable display name for the UI (e.g. the RomM game
	// title), not necessarily the same string as LocalSave.MatchKey.
	Game     string
	Platform string
	RomID    int64
	Slot     string

	// LocalSave is the local side of the conflict, including its on-disk
	// path(s) — needed both to display local details and to back up the
	// file if the user chooses ResolutionKeepRemote.
	LocalSave Save

	// RemoteModifiedAt and RemoteHash are the server's reported updated_at/
	// content_hash for its version of this save, per the Device Sync
	// Protocol's negotiate response.
	RemoteModifiedAt time.Time
	RemoteHash       string

	// RemoteSaveID is the RomM save_id for the server-side save, needed for
	// the download/confirm-download calls if the user picks
	// ResolutionKeepRemote.
	//
	// Confirmed against the real RomM instance's openapi.json
	// (docs-work/romm-openapi-reference.json, SyncOperationSchema.save_id;
	// see docs-work/DOC-SYN01.md section 10): the negotiate response's
	// per-operation save_id is nullable and null for upload/delete, which
	// matches this field's zero value (0) for those cases.
	RemoteSaveID int64

	// Resolution is the user's decision. ResolutionPending until RES01's
	// CLI or GUI flow sets it.
	Resolution ConflictResolution
}
