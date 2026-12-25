package rommclient

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// ROM is one RomM library entry, the minimal shape internal/mapping's
// Matcher needs (as mapping.RomMGame) to resolve a save's MatchKey to a
// rom_id. rommclient does not import internal/mapping (see the project's
// package DAG: mapping and rommclient both depend only on model, neither on
// each other) — whatever calls both packages (internal/syncengine) converts
// a ROM into a mapping.RomMGame with a one-line field copy.
//
// Confirmed against the real RomM instance's openapi.json
// (docs-work/romm-openapi-reference.json): GET /api/roms exists, is
// paginated via limit/offset, and its envelope is
// CustomLimitOffsetPage[SimpleRomSchema] — {items, total, limit, offset,
// char_index, rom_id_index, filter_values}. Only id/platform_slug/fs_name/
// fs_size_bytes/md5_hash/has_multiple_files are consumed here (the last
// three added for SIN01.3's game sync); the rest of SimpleRomSchema's 70+
// fields (platform metadata, scrape IDs, save_target/save_target_layout —
// see docs-work/DOC-SYN01.md section 10.3, out of scope for this pass) are
// left unparsed, which is harmless since this type does not set
// DisallowUnknownFields.
type ROM struct {
	RomID    int64
	Platform string
	FileName string

	// SizeBytes is RomM's reported file size (SimpleRomSchema.fs_size_bytes),
	// used by SIN01.3 only for display/sanity-checking — never to decide
	// whether a download succeeded (the integrity check is MD5Hash, or the
	// transport-level size cap, not this field).
	SizeBytes int64

	// MD5Hash is RomM's reported MD5 of the ROM's content
	// (SimpleRomSchema.md5_hash), used by SIN01.3 to verify a downloaded
	// ROM's integrity the same way save downloads are verified (see
	// internal/syncengine's performDownload). Empty when RomM hasn't
	// computed/stored a hash for this ROM yet (the field is nullable on the
	// wire) — SIN01.3 falls back to a successful, size-bounded transfer as
	// its only integrity signal in that case, since there is nothing else to
	// compare against.
	MD5Hash string

	// MultiFile reports whether RomM considers this ROM to be made of more
	// than one file (SimpleRomSchema.has_multiple_files) — e.g. a multi-disc
	// game or a format RomM stores as several parts. FetchROMContent's
	// single GET /api/roms/{id}/content/{file_name} call only ever fetches
	// one file, so SIN01.3 skips downloading a MultiFile ROM rather than
	// silently fetching just one part of it and calling that "the game."
	MultiFile bool
}

// romItemWire is one entry of listROMsResponseWire's Items array. Named
// (rather than left as an inline anonymous struct) so client_test.go can
// build fixture responses against it directly instead of repeating the full
// field list at every call site.
type romItemWire struct {
	ID       int64  `json:"id"`
	Platform string `json:"platform_slug"`
	// FileName's wire field is "fs_name", NOT "file_name" — confirmed
	// via SimpleRomSchema in the real openapi.json. This was the one
	// per-item field name this client originally got wrong.
	FileName         string  `json:"fs_name"`
	SizeBytes        int64   `json:"fs_size_bytes"`
	MD5Hash          *string `json:"md5_hash"`
	HasMultipleFiles bool    `json:"has_multiple_files"`
}

type listROMsResponseWire struct {
	Items []romItemWire `json:"items"`
	Total int           `json:"total"`
}

const (
	// romListPageSize is the page size requested per ListROMs call.
	romListPageSize = 250

	// maxROMListPages bounds ListROMs' pagination loop so a misbehaving or
	// compromised server that keeps reporting a full page forever can't
	// force an unbounded number of requests (SECURITY.md section 6,
	// network client hygiene) — not an expected real-world library size.
	maxROMListPages = 1000
)

// ListROMs fetches RomM's full ROM library by paging through GET /api/roms,
// for building internal/mapping's Matcher. Pagination stops when a page
// returns fewer than romListPageSize items, or at maxROMListPages,
// whichever comes first.
func (c *Client) ListROMs(ctx context.Context) ([]ROM, error) {
	var all []ROM
	for page := 0; page < maxROMListPages; page++ {
		var resp listROMsResponseWire
		err := c.do(ctx, "ListROMs", requestOptions{
			method: http.MethodGet,
			path:   "/api/roms",
			query: url.Values{
				"limit":  []string{fmt.Sprintf("%d", romListPageSize)},
				"offset": []string{fmt.Sprintf("%d", page*romListPageSize)},
			},
		}, &resp, nil)
		if err != nil {
			return nil, err
		}
		for _, item := range resp.Items {
			rom := ROM{
				RomID:     item.ID,
				Platform:  item.Platform,
				FileName:  item.FileName,
				SizeBytes: item.SizeBytes,
				MultiFile: item.HasMultipleFiles,
			}
			if item.MD5Hash != nil {
				rom.MD5Hash = *item.MD5Hash
			}
			all = append(all, rom)
		}
		if len(resp.Items) < romListPageSize {
			break
		}
	}
	return all, nil
}

// FetchROMContent downloads a ROM's file content and writes it to dst, per
// IDEA.md step 6:
//
//	GET /api/roms/{rom_id}/content/{file_name}
//
// fileName is the exact file name RomM reports for the ROM (not a local
// path) — callers must not pass anything derived from local filesystem
// scanning here without going through whatever path-safety validation
// internal/mapping/internal/syncengine applies when they turn this into an
// on-disk destination (see SECURITY.md section 4; that validation is the
// caller's responsibility, not this client's, since this client only moves
// bytes and never itself writes to a filesystem path).
//
// Like DownloadSave, the response is size-limited to c.maxTransferBytes —
// a ROM exceeding that limit returns an APIError with Kind ==
// KindResponseTooLarge, and any partial write to dst must be discarded by
// the caller.
func (c *Client) FetchROMContent(ctx context.Context, romID int64, fileName string, dst io.Writer) error {
	return c.do(ctx, "FetchROMContent", requestOptions{
		method: http.MethodGet,
		// fileName is escaped as a single path segment so it can never
		// introduce an extra "/" (or "..") into the request path, even
		// though it nominally comes from RomM's own reported metadata
		// rather than arbitrary user input.
		path:    fmt.Sprintf("/api/roms/%d/content/%s", romID, url.PathEscape(fileName)),
		timeout: c.transferTimeout,
	}, nil, dst)
}
