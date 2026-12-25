package syncengine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"arksync/internal/mapping"
	"arksync/internal/model"
	"arksync/internal/pathsafe"
)

// SaveCollision is one rom_id that two or more of a card's marked users
// (MAR01.1) each have a real sync action for in their own, independently
// built SyncPlan — the situation MAR01.5 exists to catch: every marked
// user's per-account sync shares the exact same local save file for that
// game (internal/mapping has no notion of "whose" a save is), so running
// each user's sync in a loop would otherwise overwrite one user's save with
// another's.
type SaveCollision struct {
	RomID    int64
	Platform string
	Game     string

	// Usernames is every marked user with a real action for RomID, sorted.
	// Always at least 2 — that's what makes it a collision.
	Usernames []string
}

// DetectSaveCollisions compares every marked user's already-built (not yet
// executed) SyncPlan — keyed by username — and returns one SaveCollision per
// rom_id that more than one of them has a real action for. "Real" means any
// action with a nonzero RomID: even a DecisionNoOp with a matched rom_id
// means this user's account is already paired with that save server-side,
// which is exactly the shared-file risk this function exists to surface —
// not just the more obviously dangerous DecisionUpload/DecisionDownload/
// DecisionConflict cases.
//
// Detection is purely local (no RomM calls of its own): it reuses whatever
// internal/mapping.Matcher already resolved while building each plan, per
// MAR01's decision to compare rom_id — never just a file name, which could
// produce false positives/negatives between differently-named dumps of
// "the same" game — see docs-work/TODO-CONTEXT.md's MAR01 section.
func DetectSaveCollisions(plansByUser map[string]*model.SyncPlan) []SaveCollision {
	type seen struct {
		platform, game string
		usernames      map[string]bool
	}
	byRomID := make(map[int64]*seen)

	for _, username := range sortedKeys(plansByUser) {
		plan := plansByUser[username]
		if plan == nil {
			continue
		}
		for _, a := range plan.Actions {
			if a.RomID == 0 {
				continue
			}
			s, ok := byRomID[a.RomID]
			if !ok {
				s = &seen{platform: a.Platform, game: a.Game, usernames: map[string]bool{}}
				byRomID[a.RomID] = s
			}
			s.usernames[username] = true
		}
	}

	var out []SaveCollision
	for romID, s := range byRomID {
		if len(s.usernames) < 2 {
			continue
		}
		usernames := make([]string, 0, len(s.usernames))
		for u := range s.usernames {
			usernames = append(usernames, u)
		}
		sort.Strings(usernames)
		out = append(out, SaveCollision{
			RomID:     romID,
			Platform:  s.platform,
			Game:      s.game,
			Usernames: usernames,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RomID < out[j].RomID })
	return out
}

// sortedKeys returns plansByUser's keys in sorted order, so iteration order
// (and therefore which username ends up "primary" when resolving a
// collision — see ResolveOwnerCollisions) is deterministic rather than
// depending on Go's randomized map iteration.
func sortedKeys(plansByUser map[string]*model.SyncPlan) []string {
	keys := make([]string, 0, len(plansByUser))
	for k := range plansByUser {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ResolveCanonicalROMFileName looks up gamePlan for the game matched to
// romID and returns its file name and size, for MAR01.5's "how much extra
// space will the duplicate need" confirmation message. The file name/size
// come from whichever side of a GameAction is populated: RemoteFileName/
// RemoteSizeBytes for a game this device doesn't have locally yet (the
// ROM would be fetched fresh for the duplicate too — see
// (*Engine).DuplicateROMForUser), otherwise LocalGame's.
func ResolveCanonicalROMFileName(gamePlan *model.GamePlan, romID int64) (fileName string, sizeBytes int64, ok bool) {
	if gamePlan == nil {
		return "", 0, false
	}
	for _, a := range gamePlan.Actions {
		if a.RomID != romID {
			continue
		}
		if a.LocalGame.FileName != "" {
			return a.LocalGame.FileName, a.LocalGame.SizeBytes, true
		}
		if a.RemoteFileName != "" {
			return a.RemoteFileName, a.RemoteSizeBytes, true
		}
	}
	return "", 0, false
}

// DuplicateConfirmFunc asks whether to duplicate+rename a locally shared ROM
// for one marked user, given the extra disk space the duplicate will need
// (collision.Platform/Game identify which game; extraBytes is the ROM's
// reported size) — implemented differently by the CLI (a yes/no stdin
// prompt) and the TUI (a Prompt), never assumed here.
type DuplicateConfirmFunc func(collision SaveCollision, username string, extraBytes int64) (bool, error)

// ResolveOwnerCollisions is MAR01.5's entry point: run once, before MAR01.4
// actually executes any marked user's plan, for a card marked with 2+
// users. plansByUser must already hold every marked user's freshly built
// (not yet executed) SyncPlan; gamePlan is any one marked user's built
// GamePlan (ROMs aren't user-scoped — see DuplicateROMForUser — so any of
// them has the rom_id -> file name/size mapping this needs).
//
// For every SaveCollision found, DetectSaveCollisions' sorted
// c.Usernames[0] keeps the original (unrenamed) file; every other marked
// user sharing that rom_id is offered a duplicate via confirm. A "yes"
// duplicates the ROM under that user's name (DuplicateROMForUser) and marks
// that user's own colliding SyncAction as skipped in plansByUser — so this
// run doesn't repeat the very overwrite the warning is about, not just
// future ones — and the ROM/save separation is in place for subsequent
// runs, once the user has actually played the renamed copy. A "no", or a
// failure duplicating, leaves that user's action untouched and is recorded
// in the returned warnings rather than failing the whole run: MAR01.4's
// per-user loop continuing on failure applies here too.
func (e *Engine) ResolveOwnerCollisions(ctx context.Context, plansByUser map[string]*model.SyncPlan, gamePlan *model.GamePlan, confirm DuplicateConfirmFunc) []string {
	collisions := DetectSaveCollisions(plansByUser)
	if len(collisions) == 0 || confirm == nil {
		return nil
	}

	var warnings []string
	for _, c := range collisions {
		primary := c.Usernames[0]
		fileName, sizeBytes, ok := ResolveCanonicalROMFileName(gamePlan, c.RomID)

		for _, username := range c.Usernames[1:] {
			confirmed, err := confirm(c, username, sizeBytes)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf(
					"%s (rom_id %d): asking %s whether to duplicate the ROM: %v", c.Game, c.RomID, username, err,
				))
				continue
			}
			if !confirmed {
				warnings = append(warnings, fmt.Sprintf(
					"%s (rom_id %d): %s chose not to duplicate — this save is still shared with %s and future syncs may overwrite one with the other's",
					c.Game, c.RomID, username, primary,
				))
				continue
			}
			if !ok {
				warnings = append(warnings, fmt.Sprintf(
					"%s (rom_id %d): could not determine the ROM's file name/size; skipping the duplicate for %s", c.Game, c.RomID, username,
				))
				continue
			}

			destPath, _, err := e.DuplicateROMForUser(ctx, c.RomID, c.Platform, fileName, username)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf(
					"%s (rom_id %d): duplicating the ROM for %s: %v", c.Game, c.RomID, username, err,
				))
				continue
			}

			skipCollidingAction(plansByUser[username], c.RomID)
			warnings = append(warnings, fmt.Sprintf(
				"%s: duplicated as %q for %s (kept %q for %s) so their saves no longer share one file",
				c.Game, filepath.Base(destPath), username, fileName, primary,
			))
		}
	}
	return warnings
}

// skipCollidingAction marks plan's SyncAction for romID (if any) as skipped,
// with an explanatory Err, so Execute's existing "already skipped" branch
// (execute.go) leaves it alone instead of repeating the very overwrite
// ResolveOwnerCollisions just offered to fix.
func skipCollidingAction(plan *model.SyncPlan, romID int64) {
	if plan == nil {
		return
	}
	for i := range plan.Actions {
		a := &plan.Actions[i]
		if a.RomID == romID {
			a.Status = model.ActionSkipped
			a.Err = "skipped: this save is shared with another marked user on this card (MAR01.5); re-run sync after playing the duplicated ROM"
		}
	}
}

// DuplicateROMForUser fetches romID's content fresh from RomM (the same
// endpoint an ordinary game download already uses — see
// performGameDownload) and writes it under a per-user renamed copy
// (mapping.RenamedROMFileName) in platform's preferred write folder,
// implementing MAR01.5's "duplicate and rename" fix. The content is always
// re-fetched from RomM rather than copied from any existing local file: the
// card's existing copy may not even exist yet for a user who's never
// downloaded this game (a DecisionDownload collision), and re-fetching
// guarantees the duplicate matches what RomM actually has regardless.
//
// canonicalFileName is the ROM's own (un-renamed) file name, as reported by
// RomM or found locally — see ResolveCanonicalROMFileName.
func (e *Engine) DuplicateROMForUser(ctx context.Context, romID int64, platform, canonicalFileName, username string) (destPath string, sizeBytes int64, err error) {
	if canonicalFileName == "" {
		return "", 0, fmt.Errorf("syncengine: no canonical file name for rom_id %d", romID)
	}
	folder, ok := mapping.PreferredWriteFolderForRomMSlug(platform)
	if !ok {
		return "", 0, fmt.Errorf("syncengine: no known ArkOS folder for RomM platform %q", platform)
	}

	destDir, err := pathsafe.Join(e.scan.EASYROMSRoot, folder)
	if err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", 0, fmt.Errorf("creating platform folder %s: %w", destDir, err)
	}

	renamedFileName := mapping.RenamedROMFileName(canonicalFileName, username)
	destPath, err = pathsafe.Join(destDir, renamedFileName)
	if err != nil {
		return "", 0, err
	}
	// Defense in depth, same as every other on-card write in this package:
	// never trust a just-built destination path without re-checking it,
	// even though pathsafe.Join above should already guarantee this.
	if err := pathsafe.WithinRoot(e.scan.EASYROMSRoot, destPath); err != nil {
		return "", 0, err
	}

	tmp, err := os.CreateTemp(destDir, ".arksync-tmp-*")
	if err != nil {
		return "", 0, fmt.Errorf("creating temp file in %s: %w", destDir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	// Unlike performGameDownload, there is no RemoteMD5Hash available here to
	// verify against (this function's callers only have a file name/size —
	// see ResolveCanonicalROMFileName), so there is nothing to hash against;
	// the transfer is still size-bounded by the client's own
	// maxTransferBytes, same integrity floor every other download gets.
	if err := e.client.FetchROMContent(ctx, romID, canonicalFileName, tmp); err != nil {
		return "", 0, fmt.Errorf("downloading ROM: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", 0, fmt.Errorf("closing temp file: %w", err)
	}

	if ctx.Err() != nil {
		return "", 0, ctx.Err()
	}

	st, err := os.Stat(tmpPath)
	if err != nil {
		return "", 0, fmt.Errorf("stat temp file: %w", err)
	}
	sizeBytes = st.Size()

	if _, err := e.backupThenRename(destPath, tmpPath); err != nil {
		return "", 0, fmt.Errorf("placing %s: %w", destPath, err)
	}
	cleanup = false
	return destPath, sizeBytes, nil
}
