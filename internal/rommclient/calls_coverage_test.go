package rommclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// ---- Negotiate (negotiate.go:201, previously 89.3%) ----

func TestNegotiate_SendsEmulatorWhenSet(t *testing.T) {
	var captured map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/api/sync/negotiate", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&captured)
		writeJSON(w, http.StatusOK, negotiateResponseWire{SessionID: 1})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv, "tok")

	_, err := c.Negotiate(context.Background(), "dev-1", []NegotiateSaveInput{
		{RomID: 1, FileName: "g.srm", Slot: "default", Emulator: "mgba", ContentHash: "aaa", UpdatedAt: time.Now(), FileSizeBytes: 5},
	}, NegotiateOptions{})
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	saves, _ := captured["saves"].([]any)
	if len(saves) != 1 {
		t.Fatalf("expected one save in the captured request body, got %v", captured["saves"])
	}
	saveObj, _ := saves[0].(map[string]any)
	if saveObj["emulator"] != "mgba" {
		t.Errorf("emulator in request body = %v, want %q", saveObj["emulator"], "mgba")
	}
}

func TestNegotiate_ServerErrorPropagates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := newTestClient(t, srv, "tok")

	_, err := c.Negotiate(context.Background(), "dev-1", nil, NegotiateOptions{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindServer {
		t.Fatalf("err = %v, want *APIError{Kind: KindServer}", err)
	}
}

// ---- parseOptionalTime (negotiate.go:281, previously 83.3%) ----

func TestParseOptionalTime(t *testing.T) {
	if got := parseOptionalTime(nil); !got.IsZero() {
		t.Errorf("parseOptionalTime(nil) = %v, want zero", got)
	}
	empty := ""
	if got := parseOptionalTime(&empty); !got.IsZero() {
		t.Errorf(`parseOptionalTime(&"") = %v, want zero`, got)
	}
	bad := "not-a-real-timestamp"
	if got := parseOptionalTime(&bad); !got.IsZero() {
		t.Errorf("parseOptionalTime(unparseable) = %v, want zero", got)
	}
	good := "2026-03-04T05:06:07Z"
	want := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	if got := parseOptionalTime(&good); !got.Equal(want) {
		t.Errorf("parseOptionalTime(valid) = %v, want %v", got, want)
	}
}

// ---- ListPlatforms (platforms.go:29, previously 87.5%) ----

func TestListPlatforms_ServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := newTestClient(t, srv, "tok")

	_, err := c.ListPlatforms(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindServer {
		t.Fatalf("err = %v, want *APIError{Kind: KindServer}", err)
	}
}

// ---- UploadROM (roms_upload.go:106, previously 87.9%) ----

func TestUploadROM_StartFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := newTestClient(t, srv, "tok")

	err := c.UploadROM(context.Background(), 1, "Game.zip", 10, bytes.NewReader(make([]byte, 10)))
	if err == nil || !strings.Contains(err.Error(), "starting chunked ROM upload") {
		t.Fatalf("err = %v, want a starting-chunked-ROM-upload error", err)
	}
}

func TestUploadROM_EmptyUploadIDFromServer(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/roms/upload/start", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusCreated, startUploadResponseWire{UploadID: ""})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv, "tok")

	err := c.UploadROM(context.Background(), 1, "Game.zip", 10, bytes.NewReader(make([]byte, 10)))
	if err == nil || !strings.Contains(err.Error(), "did not return an upload_id") {
		t.Fatalf("err = %v, want a missing-upload_id error", err)
	}
}

func TestUploadROM_ChunkUploadFails(t *testing.T) {
	f := newFakeRomM("tok")
	base := f.handler()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		base.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	c := newTestClient(t, srv, "tok")

	err := c.UploadROM(context.Background(), 1, "Game.zip", int64(romUploadChunkBytes), bytes.NewReader(make([]byte, romUploadChunkBytes)))
	if err == nil || !strings.Contains(err.Error(), "uploading chunk") {
		t.Fatalf("err = %v, want an uploading-chunk error", err)
	}
	uploadID, ok := f.soleUploadID()
	if !ok {
		t.Fatalf("expected exactly one upload session")
	}
	f.mu.Lock()
	cancelled := f.uploads[uploadID].cancelled
	f.mu.Unlock()
	if !cancelled {
		t.Errorf("expected the upload session to be cancelled after a chunk upload failure")
	}
}

func TestUploadROM_CompleteFails(t *testing.T) {
	f := newFakeRomM("tok")
	base := f.handler()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/complete") && r.Method == http.MethodPost {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		base.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	c := newTestClient(t, srv, "tok")

	content := bytes.Repeat([]byte("a"), 10)
	err := c.UploadROM(context.Background(), 1, "Game.zip", int64(len(content)), bytes.NewReader(content))
	if err == nil || !strings.Contains(err.Error(), "completing chunked ROM upload") {
		t.Fatalf("err = %v, want a completing-chunked-ROM-upload error", err)
	}
	uploadID, ok := f.soleUploadID()
	if !ok {
		t.Fatalf("expected exactly one upload session")
	}
	f.mu.Lock()
	cancelled := f.uploads[uploadID].cancelled
	f.mu.Unlock()
	if !cancelled {
		t.Errorf("expected the upload session to be cancelled after a complete failure")
	}
}

// ---- UploadSave (saves.go:37, previously 85.0%) ----

type errReader struct{ err error }

func (r errReader) Read(p []byte) (int, error) { return 0, r.err }

func TestUploadSave_ReadError(t *testing.T) {
	f := newFakeRomM("tok")
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	c := newTestClient(t, srv, "tok")

	err := c.UploadSave(context.Background(), "dev-1", 1, 1, "default", "hash", errReader{err: errors.New("disk read failed")}, 10)
	if err == nil || !strings.Contains(err.Error(), "reading local save content for upload") {
		t.Fatalf("err = %v, want a reading-local-save-content error", err)
	}
}

func TestUploadSave_ServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := newTestClient(t, srv, "tok")

	err := c.UploadSave(context.Background(), "dev-1", 1, 1, "default", "hash", bytes.NewReader([]byte("x")), 1)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != KindServer {
		t.Fatalf("err = %v, want *APIError{Kind: KindServer}", err)
	}
}
