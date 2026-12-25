package rommclient

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
)

// UploadSave uploads one save's content to the server:
//
//	POST /api/saves?rom_id=...&slot=...&device_id=...&session_id=...&content_hash=...
//
// Confirmed via docs-work/romm-openapi-reference.json
// (Body_add_save_api_saves_post): the body is multipart/form-data with a
// required field named exactly "saveFile" (the save's bytes) — NOT a raw
// octet-stream body, which is what this client originally, incorrectly,
// sent. content is read in full (bounded by size) into the multipart body;
// callers should pass a size-bounded reader (e.g. an os.File opened on a
// save whose size was already read from disk) — this client does not
// itself cap upload size beyond that, since the caller already knows and
// controls it (unlike a response body, which is attacker/server-controlled
// and IS capped by this package).
//
// slot may be "" (archival/no slot — see model.Save.Slot and
// NegotiateSaveInput.Slot's doc comments); when empty, the slot query
// parameter is omitted entirely rather than sent as a literal empty string.
//
// Query params confirmed against the real API: rom_id (required), emulator,
// slot, device_id, content_hash, session_id (all optional) — plus
// overwrite/autocleanup/autocleanup_limit, which this client does not
// currently expose as configurable (documented gap, not mandatory per the
// correction brief).
func (c *Client) UploadSave(ctx context.Context, deviceID string, sessionID int64, romID int64, slot, contentHash string, content io.Reader, size int64) error {
	q := url.Values{}
	q.Set("rom_id", fmt.Sprintf("%d", romID))
	if slot != "" {
		q.Set("slot", slot)
	}
	if deviceID != "" {
		q.Set("device_id", deviceID)
	}
	if sessionID != 0 {
		q.Set("session_id", fmt.Sprintf("%d", sessionID))
	}
	if contentHash != "" {
		q.Set("content_hash", contentHash)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("saveFile", "save")
	if err != nil {
		return fmt.Errorf("rommclient: building multipart upload body: %w", err)
	}
	if _, err := io.Copy(fw, io.LimitReader(content, size)); err != nil {
		return fmt.Errorf("rommclient: reading local save content for upload: %w", err)
	}
	if err := mw.Close(); err != nil {
		return fmt.Errorf("rommclient: closing multipart upload body: %w", err)
	}

	return c.do(ctx, "UploadSave", requestOptions{
		method:             http.MethodPost,
		path:               "/api/saves",
		query:              q,
		rawBody:            bytes.NewReader(body.Bytes()),
		rawBodyContentType: mw.FormDataContentType(),
		timeout:            c.transferTimeout,
	}, nil, nil)
}

// DownloadSave fetches one save's content and writes it to dst:
//
//	GET /api/saves/{save_id}/content?device_id=...&session_id=...
//
// The response body is size-limited to c.maxTransferBytes (see
// WithMaxTransferBytes) — a download exceeding that limit returns an
// APIError with Kind == KindResponseTooLarge and dst may have received a
// partial write, which the caller must discard (never trust a partial
// download as the real save content).
//
// Per SECURITY.md section 5, the caller is responsible for writing dst to a
// temporary location, verifying its MD5 against the save's known
// content_hash, and only then moving it into place — that verification is
// internal/syncengine's job (MOT01.2), not this client's, since it requires
// knowing which content_hash was expected (from the negotiate decision) and
// coordinating with the backup-before-overwrite step.
//
// There is also a documented, not-yet-investigated "optimistic" bool query
// param (default true per the real API) — see docs-work/DOC-API01.md's
// "What's genuinely still unconfirmed" note; this client does not send it,
// leaving the server's own default in effect.
//
// Call ConfirmDownload after dst has been fully verified and applied.
func (c *Client) DownloadSave(ctx context.Context, deviceID string, sessionID int64, saveID int64, dst io.Writer) error {
	q := url.Values{}
	q.Set("device_id", deviceID)
	q.Set("session_id", fmt.Sprintf("%d", sessionID))

	return c.do(ctx, "DownloadSave", requestOptions{
		method:  http.MethodGet,
		path:    fmt.Sprintf("/api/saves/%d/content", saveID),
		query:   q,
		timeout: c.transferTimeout,
	}, nil, dst)
}

// confirmDownloadRequestWire is the real wire body for POST
// /api/saves/{id}/downloaded, confirmed via
// docs-work/romm-openapi-reference.json
// (Body_confirm_download_api_saves__id__downloaded_post): a required
// device_id and an optional, nullable content_hash. This endpoint takes NO
// query parameters at all in the real API (not even session_id) — only the
// "id" path parameter and this JSON body.
type confirmDownloadRequestWire struct {
	DeviceID    string  `json:"device_id"`
	ContentHash *string `json:"content_hash,omitempty"`
}

// ConfirmDownload tells the server a downloaded save was received and
// verified: POST /api/saves/{save_id}/downloaded.
//
// contentHash should be the hash this client computed and verified against
// the negotiated content_hash before calling this (internal/syncengine
// already does this verification — see performDownload); pass "" if, for
// some reason, no hash is available (the field is nullable/optional on the
// real API).
//
// sessionID is retained in this method's signature for call-site
// consistency with every other session-scoped method (UploadSave,
// DownloadSave, CompleteSession) and in case a future RomM revision adds it
// to this endpoint, but the real API's confirm-download body/path does not
// include session_id at all (confirmed via
// Body_confirm_download_api_saves__id__downloaded_post) — it is accepted
// here but not sent.
func (c *Client) ConfirmDownload(ctx context.Context, deviceID string, sessionID int64, saveID int64, contentHash string) error {
	_ = sessionID // not part of the real confirm-download wire shape; see doc comment above

	var hashPtr *string
	if contentHash != "" {
		hashPtr = &contentHash
	}

	return c.do(ctx, "ConfirmDownload", requestOptions{
		method: http.MethodPost,
		path:   fmt.Sprintf("/api/saves/%d/downloaded", saveID),
		jsonBody: confirmDownloadRequestWire{
			DeviceID:    deviceID,
			ContentHash: hashPtr,
		},
	}, nil, nil)
}
