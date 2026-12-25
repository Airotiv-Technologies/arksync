package syncengine

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"

	"arksync/internal/mapping"
	"arksync/internal/model"
	"arksync/internal/pathsafe"
)

// GameExecuteResult summarizes one ExecuteGames call: the games counterpart
// to ExecuteResult. There is no LogPath here — see BuildGamePlan's doc
// comment on why game sync doesn't write to the (save-shaped) session log
// yet.
type GameExecuteResult struct {
	Succeeded int
	Failed    int
	Skipped   int
}

// GameProgressFunc is ExecuteWithProgress's ProgressFunc, for a GameAction
// instead of a SyncAction — called once per plan.Actions[i] right after
// ExecuteGames finishes with it. See ProgressFunc's own doc comment for the
// "must not retain the pointer" contract, which applies identically here.
type GameProgressFunc func(*model.GameAction)

// ExecuteGames is ExecuteGamesWithProgress with no progress callback.
func (e *Engine) ExecuteGames(ctx context.Context, plan *model.GamePlan) (*GameExecuteResult, error) {
	return e.ExecuteGamesWithProgress(ctx, plan, nil)
}

// ExecuteGamesWithProgress is SIN01.3: it performs every plan.Actions[i]
// whose Decision is upload or download, the games counterpart to
// ExecuteWithProgress. A DecisionNoOp is marked succeeded without doing
// anything (both sides already agree); there is no conflict/delete case to
// skip here the way saves have one, since BuildGamePlan never produces
// those decisions for a game (see model.GameAction's doc comment).
//
// A DecisionDownload whose RemoteMultiFile is true is skipped rather than
// attempted: FetchROMContent's one GET only ever fetches a single file, so
// downloading "part of" a multi-file ROM and treating that as the whole game
// would be actively wrong, not just incomplete.
//
// Cancellation: ctx is checked before starting each action, matching
// ExecuteWithProgress's MOT01.5 behavior — once ctx is Done, no further
// actions are started and ExecuteGames returns promptly, leaving unstarted
// actions at whatever Status BuildGamePlan gave them.
func (e *Engine) ExecuteGamesWithProgress(ctx context.Context, plan *model.GamePlan, onProgress GameProgressFunc) (*GameExecuteResult, error) {
	if plan == nil {
		return nil, fmt.Errorf("syncengine: nil plan")
	}

	result := &GameExecuteResult{}

	// platformIDs resolves a local platform slug to RomM's numeric
	// platform_id (required by the chunked upload API's x-upload-platform
	// header) — fetched at most once per call, and only if the plan actually
	// contains an upload, since a plan with no uploads (e.g. a "sync games"
	// run on a card that's already fully synced) shouldn't pay for an API
	// call it doesn't need. A fetch failure is remembered (platformIDsErr)
	// rather than aborting the whole run: every action already processed
	// (no-ops, downloads, earlier uploads) keeps its real result, and only
	// the upload actions that actually needed the platform list are marked
	// failed — matching this package's existing "one failure must not hide
	// every other action's outcome" rule (see ExecuteWithProgress/BuildPlan).
	var (
		platformIDs    map[string]int64
		platformIDsErr error
	)

	for i := range plan.Actions {
		action := &plan.Actions[i]

		if ctx.Err() != nil {
			break
		}

		switch action.Decision {
		case model.DecisionNoOp:
			action.Status = model.ActionSucceeded
			result.Succeeded++

		case model.DecisionUpload:
			if platformIDs == nil && platformIDsErr == nil {
				platformIDs, platformIDsErr = e.platformIDsBySlug(ctx)
			}
			if platformIDsErr != nil {
				action.Status = model.ActionFailed
				action.Err = fmt.Sprintf("listing RomM platforms: %v", platformIDsErr)
				result.Failed++
			} else if err := e.performGameUpload(ctx, platformIDs, action); err != nil {
				action.Status = model.ActionFailed
				action.Err = err.Error()
				result.Failed++
			} else {
				action.Status = model.ActionSucceeded
				result.Succeeded++
			}

		case model.DecisionDownload:
			if action.RemoteMultiFile {
				action.Status = model.ActionSkipped
				action.Err = "RomM reports this ROM as multiple files; downloading a single-file part of it is not supported yet — skipped"
				result.Skipped++
				break
			}
			backupPath, err := e.performGameDownload(ctx, action)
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

	return result, nil
}

// platformIDsBySlug fetches RomM's configured platforms (ListPlatforms) and
// indexes them by slug, for performGameUpload's x-upload-platform header.
func (e *Engine) platformIDsBySlug(ctx context.Context) (map[string]int64, error) {
	platforms, err := e.client.ListPlatforms(ctx)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]int64, len(platforms))
	for _, p := range platforms {
		ids[p.Slug] = p.ID
	}
	return ids, nil
}

// performGameUpload re-validates the local ROM file hasn't changed since
// BuildGamePlan scanned it (by size — ROMs are never content-hashed at scan
// time, see mapping.ScanGames' doc comment on why), then streams it to
// RomM's chunked upload API via UploadROM. The file is opened and streamed
// directly, never read into memory in full, since ROM files can be far
// larger than any save.
func (e *Engine) performGameUpload(ctx context.Context, platformIDs map[string]int64, action *model.GameAction) error {
	g := action.LocalGame
	if g.Path == "" {
		return fmt.Errorf("no local path known for this game")
	}
	platformID, ok := platformIDs[g.Platform]
	if !ok {
		return fmt.Errorf("RomM has no platform configured for %q; cannot upload (add the platform in RomM first)", g.Platform)
	}
	if err := pathsafe.WithinRoot(e.scan.EASYROMSRoot, g.Path); err != nil {
		return err
	}

	st, err := os.Stat(g.Path)
	if err != nil {
		return fmt.Errorf("stat local ROM: %w", err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s: not a regular file", g.Path)
	}
	if st.Size() != g.SizeBytes {
		return fmt.Errorf(
			"local file changed since the plan was built (expected %d bytes, found %d) — re-run sync",
			g.SizeBytes, st.Size(),
		)
	}

	f, err := os.Open(g.Path)
	if err != nil {
		return fmt.Errorf("opening local ROM: %w", err)
	}
	defer f.Close()

	return e.client.UploadROM(ctx, platformID, g.FileName, st.Size(), f)
}

// performGameDownload fetches a ROM's content to a temp file in its
// destination platform folder, verifies its MD5 against action.RemoteMD5Hash
// when RomM reported one (falling back to accepting a successful,
// size-bounded transfer as the only available integrity signal when it
// didn't — see rommclient.ROM.MD5Hash's doc comment), backs up whatever
// currently exists at the destination, and only then atomically replaces
// it — the same temp-file-then-rename, backup-before-overwrite pattern
// performDownload uses for saves (SECURITY.md sections 4, 5, 9).
func (e *Engine) performGameDownload(ctx context.Context, action *model.GameAction) (backupPath string, err error) {
	if action.RemoteFileName == "" {
		return "", fmt.Errorf("no remote file name reported for this ROM")
	}
	folder, ok := mapping.PreferredWriteFolderForRomMSlug(action.Platform)
	if !ok {
		return "", fmt.Errorf("no known ArkOS folder for RomM platform %q; cannot place downloaded ROM", action.Platform)
	}

	destDir, err := pathsafe.Join(e.scan.EASYROMSRoot, folder)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", fmt.Errorf("creating platform folder %s: %w", destDir, err)
	}
	destPath, err := pathsafe.Join(destDir, action.RemoteFileName)
	if err != nil {
		return "", err
	}

	tmp, err := os.CreateTemp(destDir, ".arksync-tmp-*")
	if err != nil {
		return "", fmt.Errorf("creating temp file in %s: %w", destDir, err)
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
	if err := e.client.FetchROMContent(ctx, action.RomID, action.RemoteFileName, mw); err != nil {
		return "", fmt.Errorf("downloading ROM: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("closing temp file: %w", err)
	}

	if action.RemoteMD5Hash != "" {
		gotHash := hex.EncodeToString(h.Sum(nil))
		if gotHash != action.RemoteMD5Hash {
			return "", fmt.Errorf(
				"downloaded content hash mismatch (expected %s, got %s) — not applied; possible corruption or a hostile server",
				action.RemoteMD5Hash, gotHash,
			)
		}
	}

	if ctx.Err() != nil {
		// Verified (or accepted, if no hash was available), but cancelled
		// right at the finish line: discard rather than apply, matching
		// performDownload's own cancellation-safety rule.
		return "", ctx.Err()
	}

	backupPath, err = e.backupThenRename(destPath, tmpPath)
	if err != nil {
		return backupPath, fmt.Errorf("replacing %s: %w", destPath, err)
	}
	cleanup = false // ownership transferred to destPath via rename
	return backupPath, nil
}
