package model

// SyncDecision is the server's verdict for one save, returned per-save by
// POST /api/sync/negotiate (IDEA.md). RomM already performs conflict
// detection server-side, by comparing content_hash + updated_at against its
// stored baseline — arksync does not reimplement that comparison, it only
// acts on the decision the server returns.
type SyncDecision string

const (
	// DecisionUpload means the local save is newer/changed and should be
	// pushed to the server.
	DecisionUpload SyncDecision = "upload"

	// DecisionDownload means the server's save is newer/changed and should
	// be pulled down to replace the local file.
	DecisionDownload SyncDecision = "download"

	// DecisionConflict means both sides changed since the last sync. Per
	// IDEA.md's "Conflict handling" decision, this is never auto-resolved —
	// it must be reported to the user (internal/conflict) with both sides'
	// timestamps and hashes so they can choose.
	DecisionConflict SyncDecision = "conflict"

	// DecisionDelete means the slot the client still holds was emptied on
	// the server since the last sync — i.e. a server-side deletion of a
	// previously-synced, slotted save. Confirmed against the real RomM
	// instance's openapi.json (docs-work/romm-openapi-reference.json,
	// SyncOperationSchema.action's description: "'delete' when the slot the
	// client still holds was emptied here" — see docs-work/DOC-SYN01.md
	// section 10). This only applies to slotted saves (model.Save.Slot !=
	// ""); a null-slot (archival) save is never paired with a server save in
	// the first place, so it can never be the subject of a delete decision.
	// internal/syncengine still does not auto-execute this decision in v1
	// (see execute.go) — knowing the meaning doesn't by itself make
	// deleting a user's local save file on sync a safe default behavior to
	// ship without a more deliberate UX around it.
	DecisionDelete SyncDecision = "delete"

	// DecisionNoOp means both sides already match; nothing to do.
	DecisionNoOp SyncDecision = "no_op"
)

// Valid reports whether d is one of the known SyncDecision values. Useful
// for defensively rejecting an unexpected value from the server rather than
// silently treating it as something it isn't.
func (d SyncDecision) Valid() bool {
	switch d {
	case DecisionUpload, DecisionDownload, DecisionConflict, DecisionDelete, DecisionNoOp:
		return true
	default:
		return false
	}
}
