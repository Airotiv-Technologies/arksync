package model

import "time"

// Game represents one local ROM file discovered on the SD card (SIN01.1),
// the games counterpart to Save. Unlike a Save, a Game is always exactly one
// file — ArkOS lays out ROMs flat inside each platform folder (optionally
// nested under curated sub-collection folders) regardless of which save
// convention that platform uses, per ARKOS-SD-CARD-NOTES.md's "ROM files
// themselves stay flat" finding — so there is no per-convention Game variant
// the way Save has SaveConvention.
type Game struct {
	// Platform is the RomM platform slug this ROM belongs to, after the
	// ArkOS-folder -> RomM-platform mapping (MAP01.1) has been applied. Same
	// meaning as Save.Platform.
	Platform string

	// MatchKey is the key used to find this ROM's game on RomM: the
	// filename stem, via the same internal/mapping.MatchKeyFromFilename
	// logic used for a save's matching key (see mapping.RomMGame's doc
	// comment for why the two share one derivation).
	MatchKey string

	// FileName is the ROM file's base name on disk (e.g.
	// "Advanced Military Commander.zip").
	FileName string

	// Path is the absolute local path to the ROM file.
	Path string

	// SizeBytes is the ROM file's on-disk size.
	SizeBytes int64
}

// GameAction is one planned step for a single game/ROM: the games
// counterpart to SyncAction. Only DecisionUpload, DecisionDownload, and
// DecisionNoOp ever appear here — there is no server-side negotiate
// endpoint for ROMs (confirmed during SIN01.1: RomM's Device Sync Protocol,
// POST /api/sync/negotiate, covers saves only), so a ROM's plan is a plain
// presence comparison between the local card and RomM's library, not a
// content/timestamp conflict decision: only-local means upload, only-remote
// means download, present on both sides means nothing to do. A ROM is
// immutable game data, not a mutable save — it has no "both sides changed"
// case to detect.
type GameAction struct {
	Decision SyncDecision

	Game     string
	Platform string

	// RomID is the RomM numeric rom_id this action concerns. Zero for a
	// DecisionUpload of a game RomM doesn't know about yet.
	RomID int64

	// LocalGame is the local file info for this action. It is the zero
	// value for a DecisionDownload where no local file exists yet.
	LocalGame Game

	// RemoteFileName is RomM's own reported file name for this rom_id, used
	// as the download destination's file name. Empty for a DecisionUpload of
	// a game RomM doesn't know about yet (there is no remote file name to
	// report).
	RemoteFileName string

	// RemoteSizeBytes/RemoteMD5Hash/RemoteMultiFile mirror RomM's reported
	// state for a DecisionDownload (rommclient.ROM's SizeBytes/MD5Hash/
	// MultiFile) — zero/empty/false for a DecisionUpload or DecisionNoOp,
	// which never read a remote ROM's content. RemoteMD5Hash drives the
	// executor's (SIN01.3) post-download integrity check the same way a
	// save's RemoteHash does; RemoteMultiFile tells it to skip the download
	// instead of fetching only one part of a multi-file ROM (see
	// rommclient.ROM.MultiFile's doc comment).
	RemoteSizeBytes int64
	RemoteMD5Hash   string
	RemoteMultiFile bool

	// Status and Err are populated by the plan executor (SIN01.3); both are
	// zero/empty for an unexecuted (dry-run) plan.
	Status ActionStatus
	Err    string

	// BackupPath mirrors SyncAction.BackupPath: the path the executor backed
	// up a pre-existing local file to before a download overwrote it, if
	// any. Empty when nothing existed at the destination yet (the expected
	// case: DecisionDownload only fires when BuildGamePlan found no local
	// match) or the action was never executed.
	BackupPath string
}

// GamePlan is the full set of game actions for one sync run, built by
// comparing the local card's ROM inventory against RomM's library — the
// games counterpart to SyncPlan. Unlike SyncPlan, it carries no Device: ROM
// planning needs no device registration or sync session, since there is no
// server-side negotiate call involved (see GameAction's doc comment).
type GamePlan struct {
	CreatedAt time.Time
	Actions   []GameAction
}
