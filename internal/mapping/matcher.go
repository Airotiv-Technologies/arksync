package mapping

import (
	"regexp"
	"strings"

	"arksync/internal/model"
)

// MAP01.6 — rom_id matching.
//
// PROVISIONAL: everything in this file is best-effort, written against
// IDEA.md's current best-known (unvalidated) understanding of RomM's API,
// not a confirmed contract. It genuinely depends on two things neither of
// which exist yet in this repository: API01's real HTTP client/response
// types, and SYN01.2/API01.5's validation against a live RomM instance.
// See the "Open questions" doc comment below and docs-work/DOC-MAP01.md's
// "rom_id matching" section for what specifically needs revisiting once
// those land.

// RomMGame is the minimal shape this package's matcher needs from a RomM
// game record. It intentionally does NOT import anything from
// internal/rommclient — mapping must not depend on rommclient (see the
// project's package dependency DAG in docs-work's condensed context: model
// has no deps, rommclient and mapping both depend only on model, neither on
// each other). Whatever calls both packages (internal/syncengine) is
// responsible for adapting rommclient's real GET /api/roms response shape
// into this struct.
type RomMGame struct {
	// RomID is the numeric rom_id.
	RomID int64

	// Platform is the RomM platform slug this game belongs to (must match
	// model.Save.Platform's value, i.e. the RomMSlug side of this package's
	// PlatformMapping table, for Match to even consider it).
	Platform string

	// FileName is the ROM's own filename as RomM reports it (e.g.
	// "Advanced Military Commander.zip", "mslug.zip"). The matcher derives
	// a match key from this the same way MAP01.3's MatchKeyFromFilename
	// derives one from a save's filename, so the hash-suffixed-megadrive
	// case and the arcade-short-name case both resolve correctly: neither
	// the ROM's filename nor the save's filename carries megadrive's hash
	// segment, and an arcade ROM's filename stem IS the short/set name.
	FileName string
}

// matchIndexKey is how games are indexed: platform-scoped so the same
// short name on two different platforms (unlikely for arcade, but not
// impossible in principle) never cross-matches.
type matchIndexKey struct {
	platform string
	key      string
}

// Matcher resolves a model.Save's MatchKey to a RomM rom_id, scoped by
// platform, built from a snapshot of RomM's known games (as fetched by
// whatever API01 call ends up being the right one — GET /api/roms or
// equivalent; this package does not fetch anything itself).
type Matcher struct {
	exact map[matchIndexKey]int64
	loose map[matchIndexKey]int64 // normalized (region-tag-stripped, case-folded) fallback index
}

// NewMatcher builds a Matcher from a snapshot of RomM's games. Games whose
// FileName is empty are skipped (nothing to derive a key from).
//
// Collisions (two games on the same platform producing the same match key)
// are resolved by "last one wins" for both indexes — this is a known,
// documented limitation (see docs-work/DOC-MAP01.md "Open questions"), not
// a silent correctness guarantee. A real implementation once API01.5 lands
// should decide whether RomM itself ever allows such a collision and, if
// so, surface it as an ambiguous-match condition rather than picking one
// arbitrarily.
func NewMatcher(games []RomMGame) *Matcher {
	m := &Matcher{
		exact: make(map[matchIndexKey]int64),
		loose: make(map[matchIndexKey]int64),
	}
	for _, g := range games {
		if g.FileName == "" {
			continue
		}
		key, _ := MatchKeyFromFilename(g.FileName)
		m.exact[matchIndexKey{g.Platform, key}] = g.RomID
		m.loose[matchIndexKey{g.Platform, normalizeLoose(key)}] = g.RomID
	}
	return m
}

// regionTagPattern strips common region/revision/language tags such as
// "(USA)", "(Europe) (Rev 1)", "[!]", "(En,Fr,De)" — a best-effort
// normalization for the case where a save's matching key and RomM's
// canonical filename differ only in these decorative tags. This is a
// heuristic, not a confirmed requirement — see Open questions below.
var regionTagPattern = regexp.MustCompile(`[\(\[][^\)\]]*[\)\]]`)

func normalizeLoose(key string) string {
	s := regionTagPattern.ReplaceAllString(key, "")
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Join(strings.Fields(s), " ") // collapse repeated whitespace left behind by tag removal
	return s
}

// Match looks up a (platform, matchKey) pair and returns the matched
// rom_id. It tries an exact match first, falling back to the normalized
// ("loose") index only if no exact match exists.
func (m *Matcher) Match(platform, matchKey string) (romID int64, matchedLoosely bool, ok bool) {
	if id, found := m.exact[matchIndexKey{platform, matchKey}]; found {
		return id, false, true
	}
	if id, found := m.loose[matchIndexKey{platform, normalizeLoose(matchKey)}]; found {
		return id, true, true
	}
	return 0, false, false
}

// ResolveSave attempts to match s against the Matcher's known games and, on
// success, sets s.RomID in place. It returns whether a match was found.
// s.Slot is deliberately left untouched — each scanner (scan_retroarch.go,
// scan_drastic.go, scan_arcade.go, scan_ppsspp.go, duckstation.go) already
// sets the Slot it means at scan time (see defaultSyncSlot in common.go and
// model.Save.Slot's doc comment for the confirmed semantics and the
// per-convention design decision), so matching never needs to touch it.
func (m *Matcher) ResolveSave(s *model.Save) (matchedLoosely bool, ok bool) {
	romID, loose, found := m.Match(s.Platform, s.MatchKey)
	if !found {
		return false, false
	}
	s.RomID = romID
	return loose, true
}

// Open questions (PROVISIONAL, tracked here so they're not lost — see
// docs-work/DOC-MAP01.md for the full writeup):
//
//  1. RESOLVED (2026-10-29, API01.5 correction pass). Slot semantics are
//     confirmed: a non-null, stable slot name pairs a save with the same
//     server-side save across negotiations; a null/"" slot is
//     archival/manual-upload and always negotiates as "upload."
//     ConventionDuckStationResume deliberately uses "" (archival) rather
//     than being forced into the same stable-slot pairing as a memory-card
//     save — see duckstation.go's own comment and model.Save.Slot's doc
//     comment for the full reasoning.
//  2. Server-side search. It's unknown whether RomM exposes an endpoint to
//     resolve a rom_id directly from a filename/hash/platform/short-name
//     server-side, which would make this client-side index unnecessary (or
//     just a cache) — or whether GET /api/roms + client-side matching, as
//     implemented here, is actually the intended approach.
//  3. Ambiguous/duplicate matches. See NewMatcher's doc comment — "last one
//     wins" on a collision is a placeholder, not a considered design.
//  4. Fuzzy matching scope. normalizeLoose's region-tag stripping is a
//     guess at what mismatches are likely in practice (RomM's canonical
//     filename vs. ArkOS's on-card filename for the same game); it has not
//     been validated against real data from a live instance.
