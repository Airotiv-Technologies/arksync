package rommclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
)

// romUploadChunkBytes is the chunk size UploadROM splits a ROM's content
// into for the chunked upload API (SIN01.3). ROM files range from a few MB
// (GBA) to several hundred MB (PSX/PSP discs) — far too large to read into
// memory in one piece the way UploadSave does for saves — so UploadROM
// streams fixed-size chunks straight off the caller's io.Reader instead.
// 8 MiB is a middle ground between request count (a 700 MB disc image is
// ~88 chunks) and per-chunk memory use.
const romUploadChunkBytes = 8 << 20

// startUploadResponseWire is the response of POST /api/roms/upload/start.
//
// PROVISIONAL: docs-work/romm-openapi-reference.json documents this
// response only as `{"type": "object", "additionalProperties": true}` — an
// opaque object, not a pinned-down field list. "upload_id" is this client's
// best-effort guess at the field name, based on it matching the upload_id
// path parameter every other chunked-upload endpoint uses. This needs
// confirming against a real RomM instance the same way API01.5 validated
// the save-sync wire shapes; until then, treat chunked ROM upload as "a
// validar," matching API01's own original caveat for every negotiate/save
// shape before that validation pass.
type startUploadResponseWire struct {
	UploadID string `json:"upload_id"`
}

// uploadTargetPayloadWire is the optional JSON body of POST
// /api/roms/upload/start (UploadTargetPayload in the schema). RomID is
// deliberately not exposed by this client: UploadROM only ever uploads a
// game RomM doesn't know about yet (internal/syncengine.BuildGamePlan only
// produces a DecisionUpload action when no matching rom_id was found), so
// there is never an existing ROM folder to target — every upload goes into
// the platform's own folder, per the schema's "Upload into this ROM's
// folder instead of the platform folder" doc comment on rom_id (i.e. the
// behavior when rom_id is omitted).
type uploadTargetPayloadWire struct {
	Folder    string  `json:"folder"`
	Filename  *string `json:"filename,omitempty"`
	Overwrite bool    `json:"overwrite"`
}

// headerSafeFilename returns name unchanged if every rune fits in Latin-1
// (ISO-8859-1), which is all the x-upload-filename header can carry per
// UploadTargetPayload's own doc comment ("Takes precedence over the header,
// which cannot carry characters outside Latin-1"). Otherwise it returns a
// generic placeholder, preserving the extension when that alone is
// Latin-1-safe: the real name is always sent in the request body's
// "filename" field too (see UploadROM), which per that same doc comment
// takes precedence — this header value only needs to be present and
// well-formed, not meaningful, whenever the real name can't fit.
func headerSafeFilename(name string) string {
	if isLatin1(name) {
		return name
	}
	if i := lastDot(name); i >= 0 && isLatin1(name[i:]) {
		return "upload" + name[i:]
	}
	return "upload"
}

func isLatin1(s string) bool {
	for _, r := range s {
		if r > 0xFF {
			return false
		}
	}
	return true
}

func lastDot(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '.' {
			return i
		}
	}
	return -1
}

// UploadROM uploads a ROM's content to RomM's platform folder for
// platformID, using the chunked upload API (POST /api/roms/upload/start,
// PUT /api/roms/upload/{upload_id} per chunk, POST
// /api/roms/upload/{upload_id}/complete) — the real API's only documented
// way to upload a ROM, confirmed via docs-work/romm-openapi-reference.json
// while researching SIN01.1. Unlike UploadSave, content is streamed in
// romUploadChunkBytes-sized pieces rather than read in full, since ROM
// files are routinely far larger than any save.
//
// size must be the exact byte count UploadROM will read from content; it is
// sent up front (x-upload-total-size) and used to compute
// x-upload-total-chunks, both required headers on the real API.
//
// If any step fails after the upload session was started, UploadROM
// best-effort cancels it (POST .../cancel) so RomM cleans up its temp
// files — the cancel's own result is not surfaced as an additional error,
// matching this package's existing best-effort-cleanup style (see
// execute.go's session-close call in internal/syncengine for the same
// pattern applied to a different cleanup step).
func (c *Client) UploadROM(ctx context.Context, platformID int64, fileName string, size int64, content io.Reader) error {
	if size <= 0 {
		return fmt.Errorf("rommclient: UploadROM: size must be positive, got %d", size)
	}

	totalChunks := int((size + romUploadChunkBytes - 1) / romUploadChunkBytes)

	var startResp startUploadResponseWire
	realName := fileName
	err := c.do(ctx, "StartROMUpload", requestOptions{
		method: http.MethodPost,
		path:   "/api/roms/upload/start",
		headers: map[string]string{
			"x-upload-platform":     fmt.Sprintf("%d", platformID),
			"x-upload-filename":     headerSafeFilename(fileName),
			"x-upload-total-size":   fmt.Sprintf("%d", size),
			"x-upload-total-chunks": fmt.Sprintf("%d", totalChunks),
		},
		jsonBody: uploadTargetPayloadWire{Filename: &realName},
		timeout:  c.smallTimeout,
	}, &startResp, nil)
	if err != nil {
		return fmt.Errorf("rommclient: starting chunked ROM upload: %w", err)
	}
	uploadID := startResp.UploadID
	if uploadID == "" {
		return fmt.Errorf("rommclient: starting chunked ROM upload: server did not return an upload_id")
	}

	succeeded := false
	defer func() {
		if !succeeded {
			cancelCtx, cancel := context.WithTimeout(context.Background(), c.smallTimeout)
			defer cancel()
			_ = c.do(cancelCtx, "CancelROMUpload", requestOptions{
				method: http.MethodPost,
				path:   fmt.Sprintf("/api/roms/upload/%s/cancel", uploadID),
			}, nil, nil)
		}
	}()

	buf := make([]byte, romUploadChunkBytes)
	remaining := size
	for i := 0; i < totalChunks; i++ {
		n := int64(romUploadChunkBytes)
		if remaining < n {
			n = remaining
		}
		chunk := buf[:n]
		if _, rerr := io.ReadFull(content, chunk); rerr != nil {
			return fmt.Errorf("rommclient: reading chunk %d/%d of local ROM content: %w", i+1, totalChunks, rerr)
		}
		remaining -= n

		if perr := c.do(ctx, "UploadROMChunk", requestOptions{
			method:             http.MethodPut,
			path:               fmt.Sprintf("/api/roms/upload/%s", uploadID),
			headers:            map[string]string{"x-chunk-index": fmt.Sprintf("%d", i)},
			rawBody:            bytes.NewReader(chunk),
			rawBodyContentType: "application/octet-stream",
			timeout:            c.transferTimeout,
		}, nil, nil); perr != nil {
			return fmt.Errorf("rommclient: uploading chunk %d/%d: %w", i+1, totalChunks, perr)
		}
	}

	if cerr := c.do(ctx, "CompleteROMUpload", requestOptions{
		method:  http.MethodPost,
		path:    fmt.Sprintf("/api/roms/upload/%s/complete", uploadID),
		timeout: c.smallTimeout,
	}, nil, nil); cerr != nil {
		return fmt.Errorf("rommclient: completing chunked ROM upload: %w", cerr)
	}

	succeeded = true
	return nil
}
