package syncengine

import (
	"context"
	"fmt"
	"sort"

	"arksync/internal/mapping"
	"arksync/internal/model"
)

// GameBuildResult is BuildGamePlan's return value — the games counterpart to
// BuildResult. There is no LogPath here: unlike BuildPlan, a game plan is
// not yet persisted to the session log (see BuildGamePlan's doc comment for
// why).
type GameBuildResult struct {
	Plan     *model.GamePlan
	Warnings []error
}

// BuildGamePlan is SIN01.1: it scans the local card's ROM inventory
// (ScanLocalGames) and RomM's library (ListROMs), matches them by platform +
// filename-derived key (internal/mapping's Matcher — the same matcher
// BuildPlan builds for saves), and produces a model.GamePlan: one
// GameAction per local ROM not found on RomM (DecisionUpload), one per
// remote ROM not found locally (DecisionDownload), and one per ROM matched
// on both sides (DecisionNoOp).
//
// Unlike BuildPlan, this never calls the server: RomM's Device Sync
// Protocol (POST /api/sync/negotiate) only covers saves, confirmed while
// researching SIN01.1 against docs-work/romm-openapi-reference.json — there
// is no equivalent negotiate endpoint for ROMs, so the plan is a plain
// client-side presence comparison rather than a server-adjudicated decision.
// This also means no device registration or sync session is required to
// call this method, unlike BuildPlan.
//
// A game plan is not written to the session log the way BuildPlan's save
// plan is (writeSessionLog's on-disk shape is save-specific — Slot,
// RemoteSaveID, Conflict — and games have none of those). ExecuteGames
// (SIN01.3) does not write one either: a games-shaped session log is left as
// unaddressed follow-up work, not solved by this pass — see
// docs-work/TODO-CONTEXT.md's SIN01 notes.
func (e *Engine) BuildGamePlan(ctx context.Context) (*GameBuildResult, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	localGames, warnings := ScanLocalGames(e.scan)

	roms, err := e.client.ListROMs(ctx)
	if err != nil {
		return nil, fmt.Errorf("syncengine: listing RomM library: %w", err)
	}
	matchGames := make([]mapping.RomMGame, 0, len(roms))
	for _, r := range roms {
		matchGames = append(matchGames, mapping.RomMGame{RomID: r.RomID, Platform: r.Platform, FileName: r.FileName})
	}
	matcher := mapping.NewMatcher(matchGames)

	matchedRomIDs := make(map[int64]bool, len(localGames))
	var actions []model.GameAction

	for _, g := range localGames {
		romID, _, ok := matcher.Match(g.Platform, g.MatchKey)
		if !ok {
			actions = append(actions, model.GameAction{
				Decision:  model.DecisionUpload,
				Game:      g.MatchKey,
				Platform:  g.Platform,
				LocalGame: g,
				Status:    model.ActionPending,
			})
			continue
		}
		matchedRomIDs[romID] = true
		actions = append(actions, model.GameAction{
			Decision:  model.DecisionNoOp,
			Game:      g.MatchKey,
			Platform:  g.Platform,
			RomID:     romID,
			LocalGame: g,
			Status:    model.ActionPending,
		})
	}

	for _, r := range roms {
		if matchedRomIDs[r.RomID] {
			continue
		}
		if gameScanExcludedSlugs[r.Platform] {
			// Don't offer to download onto a platform ScanLocalGames never
			// scans in the first place (see gameScanExcludedFolders) — the
			// card may well already have this game sitting in that folder;
			// this plan has no way to know, and proposing a download it
			// can't act on correctly (execute has no destination-folder
			// logic for these multi-file formats) is worse than staying
			// silent about it.
			continue
		}
		game := r.FileName
		if game == "" {
			game = fmt.Sprintf("rom_id %d", r.RomID)
		}
		actions = append(actions, model.GameAction{
			Decision:        model.DecisionDownload,
			Game:            game,
			Platform:        r.Platform,
			RomID:           r.RomID,
			RemoteFileName:  r.FileName,
			RemoteSizeBytes: r.SizeBytes,
			RemoteMD5Hash:   r.MD5Hash,
			RemoteMultiFile: r.MultiFile,
			Status:          model.ActionPending,
		})
	}

	// Deterministic ordering for display, matching BuildPlan's own
	// not-load-bearing sort.
	sort.SliceStable(actions, func(i, j int) bool {
		if actions[i].Platform != actions[j].Platform {
			return actions[i].Platform < actions[j].Platform
		}
		return actions[i].Game < actions[j].Game
	})

	return &GameBuildResult{
		Plan:     &model.GamePlan{CreatedAt: e.now(), Actions: actions},
		Warnings: warnings,
	}, nil
}
