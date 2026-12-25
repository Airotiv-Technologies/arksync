package model

import "time"

// SaveConvention identifies which of the ArkOS save-file layout patterns a
// Save was discovered under. ArkOS has no single save convention — it
// varies per emulator core. See ARKOS-SD-CARD-NOTES.md for the ground-truth
// survey this enum is based on (5 conventions found on a real card).
type SaveConvention string

const (
	// ConventionRetroArchFlat covers libretro cores (the majority of
	// platforms: gba, gbc, snes, n64, psx, ...), which keep the save next
	// to the ROM with the same basename. Extension varies by core (.srm is
	// most common, also .sav, .rtc for RTC-chip games, .fs for flash-save
	// systems like neogeo/cps3). Some cores (e.g. Genesis Plus GX on
	// megadrive) embed a content hash segment in the filename after the
	// basename, so matching can't just strip the extension.
	ConventionRetroArchFlat SaveConvention = "retroarch_flat"

	// ConventionDraStic covers the standalone NDS emulator, which keeps
	// saves in their own subfolder (nds/backup/<name>.dsv), separate from
	// save states (nds/savestates/<name>_0.dss).
	ConventionDraStic SaveConvention = "drastic"

	// ConventionArcadeShortName covers MAME-family arcade boards, where the
	// save is keyed by the ROM set's short/zip name (not the display name
	// shown in RomM/ES-DE), in dedicated subfolders
	// (mame2003/nvram/<setname>.nv, mame2003/hi/<setname>.hi) or at the
	// platform-folder top level (cps1/<setname>.nv, cps2/<setname>.nv,
	// cps3/<setname>.fs, neogeo/<setname>.fs).
	ConventionArcadeShortName SaveConvention = "arcade_short_name"

	// ConventionPPSSPPSaveData covers PPSSPP (the PSP libretro core), which
	// uses its own virtual memory-stick tree rather than a flat file next
	// to the ROM: psp/ppsspp/PSP/SAVEDATA/<GameID><slot>/, one folder per
	// game+save-slot named by the PSP title ID (e.g. ULUS10015GUI). The ROM
	// file itself stays flat in psp/; only the save location is non-flat.
	ConventionPPSSPPSaveData SaveConvention = "ppsspp_savedata"

	// ConventionDuckStationResume covers DuckStation's per-game resume save
	// state, which lives on the root ext4 partition (not EASYROMS) at
	// ~/.config/duckstation/savestates/<disc-serial>_resume.sav. Matched to
	// a game by the disc serial embedded in the filename, not a ROM
	// basename. Read via the pure-Go, read-only ext4 reader decided in
	// SYN01.7 — never via an OS-level mount — so it works without native
	// ext4 support on Windows/macOS. Note DuckStation's regular memory-card
	// saves (the ones that matter for normal game progress) are NOT this
	// convention: those live on EASYROMS under psx/ and follow
	// ConventionRetroArchFlat-like flat placement instead.
	ConventionDuckStationResume SaveConvention = "duckstation_resume"
)

// Save represents one local save file (or, for directory-based conventions
// such as PPSSPP's SAVEDATA folder or DraStic's subfolder layout, the set
// of files that make up one save unit) discovered on the SD card.
//
// A Save may or may not yet be matched to a RomM game: RomID/Slot are the
// zero value until MAP01's matching step (MAP01.6) resolves them.
type Save struct {
	// Platform is the RomM platform slug this save belongs to (e.g. "snes",
	// "psx"), after the ArkOS-folder -> RomM-platform mapping (MAP01.1) has
	// been applied. It is NOT necessarily the raw ArkOS folder name:
	// several ArkOS folders can map to one RomM platform (nes+famicom,
	// snes+sfc are both independently populated on the reference card), or
	// an ArkOS folder can be an empty alias for another (genesis/ is empty;
	// the real content is in megadrive/).
	Platform string

	// MatchKey is the key used to find this save's game on RomM: typically
	// the ROM basename, the ROM basename plus an embedded hash segment
	// (megadrive-style), or an arcade short/set name — depending on
	// Convention. The matching logic itself lives in internal/mapping, not
	// here; this field just carries the key that logic produced.
	MatchKey string

	// RomID is the RomM numeric rom_id this save has been matched to. Zero
	// until matching has resolved it.
	//
	// PROVISIONAL: rom_id as a numeric identifier is confirmed by IDEA.md,
	// but exactly how it should be derived for the arcade short-name and
	// hash-suffixed-filename cases is an open question (see
	// ARKOS-SD-CARD-NOTES.md "Still open") pending SYN01.2's real API docs.
	RomID int64

	// Slot identifies which save slot this is, per the Device Sync
	// Protocol (rom_id + slot together identify one save server-side).
	//
	// Confirmed semantics (docs-work/romm-openapi-reference.json's
	// ClientSaveState.slot, see docs-work/DOC-SYN01.md section 10): slot is
	// nullable on the wire. A non-null, stable slot name (e.g. "autosave")
	// keeps a save paired with the same server-side save across
	// negotiations. A null slot is archival/manual-upload: it is never
	// paired with a slotted server save, so it always negotiates as
	// "upload" even if an identical file already exists on the server under
	// a slot.
	//
	// Design decision (API01.5 correction pass, 2026-10-29): rather than
	// threading a *string through model/mapping/syncengine to represent
	// this nullability, Slot stays a plain string, with the empty string
	// ("") as the in-process sentinel for "no slot / archival." The ""
	// <-> JSON-null translation happens only at the internal/rommclient
	// wire boundary (negotiateSaveWire.Slot *string). This confines the
	// nullability concern to one package instead of rippling a pointer type
	// through every package that touches a Save. See
	// docs-work/DOC-MAP01.md section 2.7 for which internal/mapping
	// scanners send a stable slot vs. "".
	Slot string

	// Convention records which ArkOS save-layout pattern this Save was
	// discovered under; see SaveConvention.
	Convention SaveConvention

	// Paths are the file(s) on disk that make up this save, relative to
	// nothing in particular — callers should store absolute paths. Most
	// conventions have exactly one path; PPSSPP's SAVEDATA folder and
	// DraStic's subfolder layout may involve more than one file treated as
	// a unit.
	Paths []string

	// ContentHash is the MD5 hex digest of the save content, per the
	// Device Sync Protocol's content_hash field. It is used both for sync
	// negotiation (sent to the server) and for post-transfer integrity
	// verification (recomputed and checked after every download/upload —
	// see SECURITY.md's "Content integrity" section; MD5 here is a
	// correctness check for content addressing, not a security signature).
	ContentHash string

	// ModifiedAt is the save's on-disk modification time, sent to the
	// server as part of negotiate (IDEA.md's `updated_at` field).
	ModifiedAt time.Time

	// SizeBytes is the save's on-disk size, sent to the server as part of
	// negotiate (IDEA.md's `file_size_bytes` field).
	SizeBytes int64
}
