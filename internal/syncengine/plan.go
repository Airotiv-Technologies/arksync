package syncengine

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"arksync/internal/mapping"
	"arksync/internal/model"
	"arksync/internal/rommclient"
)

// BuildResult is BuildPlan's return value: the plan itself, the session-log
// path it was persisted to (MOT01.4 — a plan is logged whether or not it's
// ever executed, so "what did the last sync do" also answers "what did the
// last dry run show"), and any non-fatal warnings encountered while
// scanning the card or matching saves to RomM games (e.g. one corrupted
// save file, or the root ext4 partition being unreadable) that didn't stop
// the overall build. A non-empty Warnings does not mean BuildPlan failed —
// only a non-nil error return (with Plan == nil) means that.
type BuildResult struct {
	Plan     *model.SyncPlan
	LogPath  string
	Warnings []error
}

// negotiateKey indexes a matched local save by the (rom_id, slot) pair it
// was sent to negotiate under, so each returned NegotiateDecision can be
// paired back up with the model.Save it describes.
type negotiateKey struct {
	romID int64
	slot  string
}

// resolveRestoreDestination is COR01.1's follow-up fix (2026-10-31): a
// RestoreUnlisted decision with no matching local save previously always
// became an honest-but-inert ActionSkipped (see the loop below) — true even
// when the ROM itself is already sitting on the card and the only thing
// missing is the save file next to it, which is the common, actionable
// case a real user hits (a save was deleted, never created, or only exists
// because another device/the RomM web UI produced it first).
//
// This only resolves the one case it can do safely without guessing: the
// ROM is found locally (via lookupLocalGame, keyed the same way
// mapping.Matcher pairs a save to a rom_id) AND that ROM's ArkOS folder
// uses exactly one save convention, ConventionRetroArchFlat (same
// directory, same basename as the ROM — see ScanRetroArchFlat's own doc
// comment). Every other convention — DraStic's backup/ subfolder, PPSSPP's
// virtual memory-stick tree, arcade's nvram/hi subfolders, DuckStation's
// resume state on the root ext4 partition — needs convention-specific
// placement logic this pass does not implement (each would need its own
// "where would this convention's scanner have put a file for this ROM"
// inverse, which does not exist in internal/mapping today); ok is false for
// all of those, and the caller falls back to the existing skip.
//
// The destination basename reuses the local ROM's own on-disk basename
// (not RomM's reported save/ROM file name) minus its extension, with the
// save extension taken from d.RemoteFileName — this is deliberate, not
// incidental: ScanRetroArchFlat/mapping.MatchKeyFromFilename derive a
// save's match key from its own filename the same way they derive one for
// the ROM, so naming the restored file any other way (e.g. RomM's own
// reported save file_name, which may have been produced by a differently-
// named ROM on another device) risks it not re-matching this exact ROM on
// the very next scan.
//
// lookupLocalGame resolves a local ROM by rom_id — see BuildPlan's
// lookupLocalGame closure, which builds this index via mapping.Matcher
// (exact + loose fallback), not a hand-rolled exact-only (platform,
// matchKey) map. That distinction matters and is not incidental: a second
// follow-up fix (2026-10-31, found against a real card/server) corrected an
// earlier version of this function that recomputed a match key from RomM's
// reported ROM file name and looked it up in an exact-only map — which
// missed real cards where RomM's reported fs_name for a ROM isn't
// byte-for-byte identical to the on-disk filename (different casing, an
// extra revision tag, stray whitespace), exactly the mismatch class
// mapping.Matcher's own loose index already exists to absorb for every
// other matching path in this package (saves, games). Resolving by rom_id
// through the same Matcher the rest of BuildPlan already uses, instead of
// re-deriving a match key here, keeps this one matching algorithm instead
// of two that can disagree.
func resolveRestoreDestination(
	easyromsRoot, platform string,
	d rommclient.NegotiateDecision,
	lookupLocalGame func(romID int64) (model.Game, bool),
) (model.Save, bool) {
	if d.Decision != model.DecisionDownload || d.RemoteFileName == "" {
		return model.Save{}, false
	}
	// Only the one slot name every scanner in this package actually produces
	// has a well-defined destination under ConventionRetroArchFlat (same
	// ROM, same directory, same basename — see mapping.DefaultSyncSlot's doc
	// comment). A decision for any other slot (e.g. RomM's own "autosave")
	// would resolve to that exact same path, colliding with the real save
	// instead of restoring something distinct — found against a real
	// server where that collision silently discarded a newer save.
	if d.Slot != mapping.DefaultSyncSlot {
		return model.Save{}, false
	}
	saveExt := filepath.Ext(d.RemoteFileName)
	if !mapping.IsRetroArchSaveExtension(saveExt) {
		return model.Save{}, false
	}

	game, ok := lookupLocalGame(d.RomID)
	if !ok || game.Path == "" {
		return model.Save{}, false
	}

	rel, err := filepath.Rel(easyromsRoot, game.Path)
	if err != nil {
		return model.Save{}, false
	}
	folder := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
	pm, ok := mapping.LookupFolder(folder)
	if !ok || len(pm.Conventions) != 1 || pm.Conventions[0] != model.ConventionRetroArchFlat {
		return model.Save{}, false
	}

	base := strings.TrimSuffix(filepath.Base(game.Path), filepath.Ext(game.Path))
	destPath := filepath.Join(filepath.Dir(game.Path), base+saveExt)

	return model.Save{
		Platform:   platform,
		MatchKey:   game.MatchKey,
		RomID:      d.RomID,
		Slot:       d.Slot,
		Convention: model.ConventionRetroArchFlat,
		Paths:      []string{destPath},
	}, true
}

// BuildPlan is MOT01.1: it scans local saves (ScanLocal), fetches RomM's
// library (ListROMs) to build an internal/mapping.Matcher, resolves each
// save's RomID, negotiates with the server, and turns the result into a
// model.SyncPlan — one model.SyncAction per matched save, plus one
// model.SyncAction per unmatched save (see below). It never uploads,
// downloads, or writes any save file: negotiate alone doesn't change any
// RomM-side or local state, so calling BuildPlan and then simply not
// calling Execute is a complete, side-effect-free dry run (MOT01.3) — there
// is no separate "dry run flag" in this API because the two-step
// BuildPlan/Execute split already gives that for free.
//
// A save that doesn't match any RomM game at all (internal/mapping's
// Matcher returns ok == false) still gets its own SyncAction, with
// Status == model.ActionSkipped and a human-readable Err explaining why,
// rather than being silently dropped — the user needs to know "this save
// wasn't synced and here's why."
//
// EnsureDevice must have been called (directly, or via WithDevice at
// construction) before BuildPlan: it returns an error otherwise, since
// Negotiate requires a device_id.
func (e *Engine) BuildPlan(ctx context.Context) (*BuildResult, error) {
	if e.device.ID == "" {
		return nil, fmt.Errorf("syncengine: no device registered; call EnsureDevice first")
	}

	saves, warnings := ScanLocal(e.scan)

	roms, err := e.client.ListROMs(ctx)
	if err != nil {
		return nil, fmt.Errorf("syncengine: listing RomM library: %w", err)
	}
	games := make([]mapping.RomMGame, 0, len(roms))
	romByID := make(map[int64]rommclient.ROM, len(roms))
	for _, r := range roms {
		games = append(games, mapping.RomMGame{RomID: r.RomID, Platform: r.Platform, FileName: r.FileName})
		romByID[r.RomID] = r
	}
	matcher := mapping.NewMatcher(games)

	var actions []model.SyncAction
	var toNegotiate []rommclient.NegotiateSaveInput
	matched := make(map[negotiateKey]*model.Save)

	// romIDs collects every RomID this call matched a local save to, sent
	// back to the server as NegotiateOptions.RomIDs (COR01.1) — per
	// docs-work/DOC-SYN01.md section 10, this scopes which ROMs the server
	// will consider offering a download decision for at all, regardless of
	// what Negotiate's own hash/timestamp comparison for an already-listed
	// save would otherwise conclude.
	romIDSeen := make(map[int64]bool)
	var romIDs []int64

	for i := range saves {
		s := &saves[i]
		if _, ok := matcher.ResolveSave(s); !ok {
			actions = append(actions, model.SyncAction{
				Game:      s.MatchKey,
				Platform:  s.Platform,
				LocalSave: *s,
				Status:    model.ActionSkipped,
				Err: fmt.Sprintf(
					"no matching RomM game found for this save (platform %q, match key %q) — not synced",
					s.Platform, s.MatchKey,
				),
			})
			continue
		}
		key := negotiateKey{s.RomID, s.Slot}
		matched[key] = s
		if !romIDSeen[s.RomID] {
			romIDSeen[s.RomID] = true
			romIDs = append(romIDs, s.RomID)
		}
		// file_name is a required field on the real negotiate wire shape
		// (ClientSaveState.file_name — see docs-work/DOC-SYN01.md section
		// 10). For a multi-file save unit (e.g. PPSSPP's SAVEDATA folder)
		// this is the first path's basename, a representative name only —
		// the real content identity for negotiate purposes is ContentHash,
		// not this display name.
		fileName := s.MatchKey
		if len(s.Paths) > 0 {
			fileName = filepath.Base(s.Paths[0])
		}
		toNegotiate = append(toNegotiate, rommclient.NegotiateSaveInput{
			RomID:         s.RomID,
			FileName:      fileName,
			Slot:          s.Slot,
			ContentHash:   s.ContentHash,
			UpdatedAt:     s.ModifiedAt,
			FileSizeBytes: s.SizeBytes,
		})
	}

	plan := &model.SyncPlan{Device: e.device, CreatedAt: e.now()}

	// Negotiate is now called unconditionally (COR01.1), even when
	// toNegotiate is empty (e.g. a freshly-flashed card with no local saves
	// at all yet): RestoreUnlisted below asks the server to offer downloads
	// for saves that exist on RomM but that this device has never produced
	// a local file for — those can only ever be discovered by actually
	// calling negotiate, never by looking at what's already on the card.
	result, nerr := e.client.Negotiate(ctx, e.device.ID, toNegotiate, rommclient.NegotiateOptions{
		RomIDs:          romIDs,
		RestoreUnlisted: true,
	})
	if nerr != nil {
		return nil, fmt.Errorf("syncengine: negotiate: %w", nerr)
	}
	e.device.SessionID = result.SessionID
	plan.Device.SessionID = result.SessionID

	// localGamesByRomID indexes ScanLocalGames' output by rom_id, resolved
	// via the SAME matcher (exact, then loose region-tag/case-insensitive
	// fallback) already built above for saves — not a separate hand-rolled
	// exact (platform, matchKey) index, which a real-world --dry-run run
	// found missed ROMs whose RomM-reported fs_name differs from the local
	// filename only in casing/an extra tag/whitespace (COR01.1 follow-up,
	// 2026-10-31 — see resolveRestoreDestination's doc comment). Built
	// lazily, at most once, only the first time a decision actually has no
	// matched local save (the common path, where every decision pairs with
	// a scanned save, never needs it at all).
	var localGamesByRomID map[int64]model.Game
	lookupLocalGame := func(romID int64) (model.Game, bool) {
		if localGamesByRomID == nil {
			localGames, gwarnings := ScanLocalGames(e.scan)
			warnings = append(warnings, gwarnings...)
			localGamesByRomID = make(map[int64]model.Game, len(localGames))
			for _, g := range localGames {
				if id, _, ok := matcher.Match(g.Platform, g.MatchKey); ok {
					localGamesByRomID[id] = g
				}
			}
		}
		g, ok := localGamesByRomID[romID]
		return g, ok
	}

	for _, d := range result.Decisions {
		s, ok := matched[negotiateKey{d.RomID, d.Slot}]
		if !ok {
			// No local save to pair this decision with. Before COR01.1 this
			// was silently discarded as an internal-only warning the user
			// never saw; now that RestoreUnlisted is actually requested
			// above, this is the *expected* shape of "RomM has a save for a
			// game this device has no local file for yet" (a fresh card, or
			// a game only ever played on another device).
			game := fmt.Sprintf("rom_id %d", d.RomID)
			platform := ""
			if rom, ok := romByID[d.RomID]; ok {
				platform = rom.Platform
				if rom.FileName != "" {
					game = rom.FileName
				}
			}

			if restored, rok := resolveRestoreDestination(e.scan.EASYROMSRoot, platform, d, lookupLocalGame); rok {
				// The common, actionable case: the ROM is already on the
				// card, so there's a real, safe destination to download
				// into — a genuine SyncAction, not just a notice.
				actions = append(actions, model.SyncAction{
					Decision:         d.Decision,
					Game:             game,
					Platform:         platform,
					RomID:            d.RomID,
					Slot:             d.Slot,
					LocalSave:        restored,
					RemoteSaveID:     d.RemoteSaveID,
					RemoteHash:       d.RemoteHash,
					RemoteModifiedAt: d.RemoteModifiedAt,
					Status:           model.ActionPending,
					NoLocalFile:      true,
				})
				continue
			}

			// Can't safely resolve a destination (no local ROM found, or its
			// platform uses a save convention this pass doesn't know how to
			// place a brand-new file for — see resolveRestoreDestination's
			// doc comment) — surfaced as its own skipped action so the user
			// can see RomM has something for this game, rather than it
			// vanishing the way it did before COR01.1.
			actions = append(actions, model.SyncAction{
				Decision:         d.Decision,
				Game:             game,
				Platform:         platform,
				RomID:            d.RomID,
				Slot:             d.Slot,
				RemoteSaveID:     d.RemoteSaveID,
				RemoteHash:       d.RemoteHash,
				RemoteModifiedAt: d.RemoteModifiedAt,
				Status:           model.ActionSkipped,
				NoLocalFile:      true,
				Err: fmt.Sprintf(
					"RomM has a %s for this game that this device has no local file for yet — restoring a save with no existing local file to place it in isn't supported yet",
					d.Decision,
				),
			})
			continue
		}
		game := s.MatchKey
		if rom, ok := romByID[d.RomID]; ok && rom.FileName != "" {
			game = rom.FileName
		}

		action := model.SyncAction{
			Decision:         d.Decision,
			Game:             game,
			Platform:         s.Platform,
			RomID:            d.RomID,
			Slot:             d.Slot,
			LocalSave:        *s,
			RemoteSaveID:     d.RemoteSaveID,
			RemoteHash:       d.RemoteHash,
			RemoteModifiedAt: d.RemoteModifiedAt,
			Status:           model.ActionPending,
		}

		switch {
		case !d.Decision.Valid():
			action.Status = model.ActionSkipped
			action.Err = fmt.Sprintf("unrecognized decision %q from server; not executed", string(d.Decision))
		case d.Decision == model.DecisionConflict:
			action.Conflict = &model.Conflict{
				Game:             game,
				Platform:         s.Platform,
				RomID:            d.RomID,
				Slot:             d.Slot,
				LocalSave:        *s,
				RemoteModifiedAt: d.RemoteModifiedAt,
				RemoteHash:       d.RemoteHash,
				RemoteSaveID:     d.RemoteSaveID,
				Resolution:       model.ResolutionPending,
			}
		}
		actions = append(actions, action)
	}

	// Deterministic ordering for display and session-log readability; not
	// load-bearing for correctness.
	sort.SliceStable(actions, func(i, j int) bool {
		if actions[i].Platform != actions[j].Platform {
			return actions[i].Platform < actions[j].Platform
		}
		return actions[i].Game < actions[j].Game
	})
	plan.Actions = actions

	logPath, logErr := e.writeSessionLog(plan, "planned", nil)
	if logErr != nil {
		warnings = append(warnings, fmt.Errorf("syncengine: writing session log: %w", logErr))
	}

	return &BuildResult{Plan: plan, LogPath: logPath, Warnings: warnings}, nil
}
