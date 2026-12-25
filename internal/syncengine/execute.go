package syncengine

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"arksync/internal/mapping/ext4"
	"arksync/internal/model"
	"arksync/internal/pathsafe"
)

// maxLocalReadBytes caps how much of a local save file this package will
// read into memory for an upload. Mirrors internal/mapping's own
// maxSaveFileBytes cap: SECURITY.md section 3's "never trust a length to be
// reasonable implicitly" principle applies here too, even though the file
// is on a card the user physically controls — a half-written or corrupted
// card can still report an absurd size, and this package has no reason to
// trust it either.
const maxLocalReadBytes = 64 * 1024 * 1024

// ExecuteResult summarizes one Execute call: per-status counts and the
// session-log path the run was persisted to (MOT01.4).
type ExecuteResult struct {
	LogPath   string
	Succeeded int
	Failed    int
	Skipped   int
}

// ProgressFunc is called once per plan.Actions[i], right after Execute has
// finished with it (succeeded, failed, or skipped) and before moving on to
// the next one. The *model.SyncAction passed in is the same pointer Execute
// just finished mutating for that action — Status/Err/BackupPath already
// set. Added for SHE01.4 (the TUI's live, per-save progress log) so a caller
// can stream results as they actually happen instead of only learning the
// outcome once the whole plan has executed; Execute itself passes nil, so
// this has no effect on its existing behavior or callers.
//
// A ProgressFunc must not retain the pointer or anything reachable from it
// beyond the call — Execute goes on to mutate the surrounding plan
// immediately afterward.
type ProgressFunc func(*model.SyncAction)

// Execute is ExecuteWithProgress with no progress callback — see that
// method's doc comment for the full behavior.
func (e *Engine) Execute(ctx context.Context, plan *model.SyncPlan) (*ExecuteResult, error) {
	return e.ExecuteWithProgress(ctx, plan, nil)
}

// ExecuteWithProgress is MOT01.2/MOT01.5: it performs every plan.Actions[i] whose
// Decision is upload or download, verifying content integrity after every
// download and backing up any local file before it is overwritten. It
// mutates plan.Actions in place (Status/Err per action) so the caller's
// existing *model.SyncPlan reflects what happened, and persists the same
// per-action record to a session log afterward (MOT01.4).
//
// Two decisions are never auto-executed here:
//
//   - DecisionConflict: per IDEA.md's product decision (never auto-resolve
//     a conflict), these are left exactly as BuildPlan produced them —
//     Status becomes ActionSkipped, but Conflict.Resolution stays
//     ResolutionPending, so model.SyncPlan.Conflicts() still finds them for
//     internal/conflict (RES01) to resolve later. OverwriteLocalFile is
//     exported precisely so RES01 can reuse the same backup+verify+
//     atomic-write path this method uses for an ordinary download, once it
//     decides a resolution.
//   - DecisionDelete: which side should delete, and under what condition,
//     is unconfirmed against the real API (see model.DecisionDelete's own
//     PROVISIONAL doc comment) — auto-deleting a user's save file on an
//     unconfirmed protocol detail is exactly the kind of guess
//     docs-work/DOC-SYN01.md warns against building on. Marked
//     ActionSkipped with an explanatory Err instead.
//
// Cancellation (MOT01.5): ctx is checked before starting each action; once
// it is Done, no further actions are started and Execute returns promptly.
// Actions not yet reached are left at whatever Status BuildPlan gave them
// (ActionPending for anything that was going to be attempted — the
// zero-ish "not completed" state). An action that was actively transferring
// when ctx was cancelled is marked ActionFailed (never ActionSucceeded),
// and any temp file it had open is discarded, never renamed over the real
// target — see performDownload.
func (e *Engine) ExecuteWithProgress(ctx context.Context, plan *model.SyncPlan, onProgress ProgressFunc) (*ExecuteResult, error) {
	if plan == nil {
		return nil, fmt.Errorf("syncengine: nil plan")
	}

	result := &ExecuteResult{}

	for i := range plan.Actions {
		action := &plan.Actions[i]

		if ctx.Err() != nil {
			break
		}

		switch {
		case action.Status == model.ActionSkipped:
			result.Skipped++

		case action.Decision == model.DecisionConflict:
			action.Status = model.ActionSkipped
			action.Err = "conflict: never auto-resolved by syncengine; see internal/conflict"
			result.Skipped++

		case action.Decision == model.DecisionDelete:
			action.Status = model.ActionSkipped
			action.Err = "delete decisions are not auto-executed in v1 (protocol semantics unconfirmed — see model.DecisionDelete)"
			result.Skipped++

		case action.Decision == model.DecisionNoOp:
			action.Status = model.ActionSucceeded
			result.Succeeded++

		case action.Decision == model.DecisionUpload:
			if err := e.performUpload(ctx, plan, action); err != nil {
				action.Status = model.ActionFailed
				action.Err = err.Error()
				result.Failed++
			} else {
				action.Status = model.ActionSucceeded
				result.Succeeded++
			}

		case action.Decision == model.DecisionDownload:
			backupPath, err := e.performDownload(ctx, plan, action)
			if err != nil {
				action.Status = model.ActionFailed
				action.Err = err.Error()
				result.Failed++
			} else {
				action.Status = model.ActionSucceeded
				result.Succeeded++
				action.BackupPath = backupPath
			}

		default:
			action.Status = model.ActionSkipped
			action.Err = fmt.Sprintf("unrecognized decision %q", string(action.Decision))
			result.Skipped++
		}

		if onProgress != nil {
			onProgress(action)
		}
	}

	// Best-effort session close, attempted even after cancellation or
	// partial failure: rommclient.CompleteSession's own doc comment says to
	// call it once every planned action has been attempted (failures
	// included) so RomM's session bookkeeping doesn't leave it open
	// indefinitely. Uses its own short-lived context, independent of ctx,
	// since ctx may already be cancelled by the time we get here and this
	// is cleanup, not data-safety-critical.
	if plan.Device.SessionID != 0 {
		closeCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = e.client.CompleteSession(closeCtx, plan.Device.SessionID, result.Succeeded, result.Failed)
		cancel()
	}

	if logPath, err := e.writeSessionLog(plan, "executed", result); err == nil {
		result.LogPath = logPath
	}
	// A session-log write failure is not surfaced as an Execute error: the
	// sync itself already happened (or was safely skipped/cancelled) by
	// this point, and losing the log record must not be reported as "the
	// sync failed."

	return result, nil
}

// performUpload reads the local save's current content, verifies it still
// matches what was negotiated (defense against the file changing on disk
// between BuildPlan and Execute — e.g. the user played the game again in
// between), and uploads it.
func (e *Engine) performUpload(ctx context.Context, plan *model.SyncPlan, action *model.SyncAction) error {
	if len(action.LocalSave.Paths) != 1 {
		return fmt.Errorf(
			"uploading a %d-file save unit isn't supported yet (multi-file save formats like PPSSPP SAVEDATA have no confirmed single-blob upload shape — see docs-work/DOC-MAP01.md)",
			len(action.LocalSave.Paths),
		)
	}

	content, err := e.readLocalSaveContent(action.LocalSave)
	if err != nil {
		return fmt.Errorf("reading local save: %w", err)
	}

	sum := md5.Sum(content)
	gotHash := hex.EncodeToString(sum[:])
	if gotHash != action.LocalSave.ContentHash {
		return fmt.Errorf(
			"local file changed since the plan was built (expected hash %s, found %s) — re-run sync",
			action.LocalSave.ContentHash, gotHash,
		)
	}

	return e.client.UploadSave(ctx, plan.Device.ID, plan.Device.SessionID, action.RomID, action.Slot, gotHash, bytes.NewReader(content), int64(len(content)))
}

// readLocalSaveContent reads a Save's single file. Every convention except
// ConventionDuckStationResume lives directly under EASYROMS and is read
// straight off disk; the DuckStation resume file lives on the root ext4
// image and must be re-opened here, since the ext4.FS used at scan time
// (ScanLocal) is not kept open across the BuildPlan -> Execute boundary.
func (e *Engine) readLocalSaveContent(s model.Save) ([]byte, error) {
	path := s.Paths[0]

	if s.Convention == model.ConventionDuckStationResume {
		if e.scan.RootPartitionImage == "" {
			return nil, fmt.Errorf("root partition image not configured; cannot re-read %s", path)
		}
		f, err := os.Open(e.scan.RootPartitionImage)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return nil, err
		}
		fsys, err := ext4.Open(f, st.Size())
		if err != nil {
			return nil, fmt.Errorf("opening ext4 image: %w", err)
		}
		return fsys.ReadFile(path)
	}

	if err := pathsafe.WithinRoot(e.scan.EASYROMSRoot, path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxLocalReadBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxLocalReadBytes {
		return nil, fmt.Errorf("%s: exceeds %d byte read cap", path, maxLocalReadBytes)
	}
	return data, nil
}

// performDownload fetches the server's content to a temp file, verifies its
// MD5 against the negotiated RemoteHash BEFORE touching the real save file
// (SECURITY.md section 5), backs up whatever currently exists at the
// destination (SECURITY.md section 9), and only then atomically replaces it
// (SECURITY.md section 4's path-safety check applies to the destination;
// the temp-file-then-rename pattern is MOT01.5's cancellation safety — a
// cancellation at any point before the rename leaves the original file,
// not a half-written one).
func (e *Engine) performDownload(ctx context.Context, plan *model.SyncPlan, action *model.SyncAction) (backupPath string, err error) {
	if action.LocalSave.Convention == model.ConventionDuckStationResume {
		return "", fmt.Errorf("downloading would overwrite a file on the root ext4 partition, which this reader cannot write to (read-only by design) — resolve manually")
	}
	if len(action.LocalSave.Paths) != 1 {
		return "", fmt.Errorf("no single local destination path known for this save (%d paths)", len(action.LocalSave.Paths))
	}
	destPath := action.LocalSave.Paths[0]
	if err := pathsafe.WithinRoot(e.scan.EASYROMSRoot, destPath); err != nil {
		return "", err
	}

	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, ".arksync-tmp-*")
	if err != nil {
		return "", fmt.Errorf("creating temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	h := md5.New()
	mw := io.MultiWriter(tmp, h)
	if err := e.client.DownloadSave(ctx, plan.Device.ID, plan.Device.SessionID, action.RemoteSaveID, mw); err != nil {
		return "", fmt.Errorf("downloading save: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("closing temp file: %w", err)
	}

	gotHash := hex.EncodeToString(h.Sum(nil))
	if gotHash != action.RemoteHash {
		return "", fmt.Errorf(
			"downloaded content hash mismatch (expected %s, got %s) — not applied; possible corruption or a hostile server",
			action.RemoteHash, gotHash,
		)
	}

	if ctx.Err() != nil {
		// Verified, but cancelled right at the finish line: discard rather
		// than apply, so a cancelled run never ends with a "succeeded"
		// action.
		return "", ctx.Err()
	}

	backupPath, err = e.backupThenRename(destPath, tmpPath)
	if err != nil {
		return backupPath, fmt.Errorf("replacing %s: %w", destPath, err)
	}
	cleanup = false // ownership transferred to destPath via rename

	confirmCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if cerr := e.client.ConfirmDownload(confirmCtx, plan.Device.ID, plan.Device.SessionID, action.RemoteSaveID, gotHash); cerr != nil {
		// The actual, hash-verified data transfer already succeeded and is
		// safely on disk; failing to tell the server "I received it" is a
		// bookkeeping problem (the save may be re-offered next sync), not a
		// data-safety one — noted on the action rather than turned into a
		// failure.
		action.Err = fmt.Sprintf("downloaded and applied successfully, but confirming receipt with the server failed (it will likely be re-offered next sync): %v", cerr)
	}
	return backupPath, nil
}
