package syncengine

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"arksync/internal/model"
)

func TestBuildPlan_NoDeviceRegisteredErrors(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	if _, err := eng.BuildPlan(context.Background()); err == nil || !strings.Contains(err.Error(), "no device registered") {
		t.Fatalf("err = %v, want a 'no device registered' error", err)
	}
}

func TestBuildPlan_ListROMsFailurePropagates(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	if _, err := eng.EnsureDevice(context.Background()); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	fake.mu.Lock()
	fake.failAuth = true
	fake.mu.Unlock()

	if _, err := eng.BuildPlan(context.Background()); err == nil || !strings.Contains(err.Error(), "listing RomM library") {
		t.Fatalf("err = %v, want a wrapped ListROMs error", err)
	}
}

func TestBuildPlan_NegotiateFailurePropagates(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	if _, err := eng.EnsureDevice(context.Background()); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	fake.mu.Lock()
	fake.failNegotiate = true
	fake.mu.Unlock()

	if _, err := eng.BuildPlan(context.Background()); err == nil || !strings.Contains(err.Error(), "negotiate") {
		t.Fatalf("err = %v, want a wrapped negotiate error", err)
	}
}

// TestBuildPlan_UnrecognizedDecisionForMatchedSave covers the "matched"
// branch's own decision-validity check (plan.go's `!d.Decision.Valid()`
// case), distinct from the similarly-named check for an unmatched
// RestoreUnlisted decision.
func TestBuildPlan_UnrecognizedDecisionForMatchedSave(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "snes", "Game.srm"), []byte("content"))
	fake.roms = []romWire{{ID: 1, Platform: "snes", FileName: "Game.zip"}}
	fake.negotiateResp = negotiateRespWire{
		Operations: []negotiateDecisionWire{
			{RomID: 1, Slot: strPtr("default"), Action: "totally-bogus"},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(br.Plan.Actions) != 1 {
		t.Fatalf("expected 1 action, got %d: %+v", len(br.Plan.Actions), br.Plan.Actions)
	}
	a := br.Plan.Actions[0]
	if a.Status != model.ActionSkipped || !strings.Contains(a.Err, "unrecognized decision") {
		t.Fatalf("action = %+v, want an unrecognized-decision skip", a)
	}
}

// TestBuildPlan_SortsAcrossDifferentPlatforms exercises the sort
// comparator's "different platform" branch, which a single-platform plan
// never reaches.
func TestBuildPlan_SortsAcrossDifferentPlatforms(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "snes", "Zelda.srm"), []byte("content"))
	writeFile(t, filepath.Join(root, "gba", "Pokemon.srm"), []byte("content"))
	fake.roms = []romWire{
		{ID: 1, Platform: "snes", FileName: "Zelda.zip"},
		{ID: 2, Platform: "gba", FileName: "Pokemon.zip"},
	}
	fake.negotiateResp = negotiateRespWire{
		Operations: []negotiateDecisionWire{
			{RomID: 1, Slot: strPtr("default"), Action: "no_op"},
			{RomID: 2, Slot: strPtr("default"), Action: "no_op"},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(br.Plan.Actions) != 2 {
		t.Fatalf("expected 2 actions, got %d", len(br.Plan.Actions))
	}
	if br.Plan.Actions[0].Platform != "gba" || br.Plan.Actions[1].Platform != "snes" {
		t.Fatalf("actions not sorted by platform: %+v", br.Plan.Actions)
	}
}

func TestBuildPlan_SessionLogWriteFailureIsWarningNotError(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	if _, err := eng.EnsureDevice(context.Background()); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	// Make the log dir's parent a regular file, so writeSessionLog's
	// MkdirAll fails.
	blocker := filepath.Join(t.TempDir(), "blocker")
	writeFile(t, blocker, []byte("not a directory"))
	eng.logDir = filepath.Join(blocker, "sync-log")

	br, err := eng.BuildPlan(context.Background())
	if err != nil {
		t.Fatalf("BuildPlan: %v (a session-log write failure must not fail the whole build)", err)
	}
	if br.LogPath != "" {
		t.Errorf("LogPath = %q, want empty since the write failed", br.LogPath)
	}
	foundWarning := false
	for _, w := range br.Warnings {
		if strings.Contains(w.Error(), "writing session log") {
			foundWarning = true
		}
	}
	if !foundWarning {
		t.Errorf("warnings = %v, want one mentioning the session-log write failure", br.Warnings)
	}
}

// TestResolveRestoreDestination_GameNotFoundLocally covers the branch where
// the save extension/slot ARE restorable, but the ROM simply isn't present
// locally at all (distinct from the existing "no FileName" test, which
// short-circuits earlier).
func TestBuildPlan_RestoreUnlisted_GameNotFoundLocallyAtAll(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	// No local ROM file at all for rom_id 50.
	fake.roms = []romWire{{ID: 50, Platform: "snes", FileName: "NeverDownloaded.zip"}}
	fake.negotiateResp = negotiateRespWire{
		Operations: []negotiateDecisionWire{
			{RomID: 50, Slot: strPtr("default"), Action: "download", FileName: "Save.srm", SaveID: int64Ptr(1), ServerContentHash: strPtr("deadbeef")},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(br.Plan.Actions) != 1 {
		t.Fatalf("expected 1 action, got %d: %+v", len(br.Plan.Actions), br.Plan.Actions)
	}
	if br.Plan.Actions[0].Status != model.ActionSkipped {
		t.Fatalf("expected an honest skip when the ROM isn't local at all, got %+v", br.Plan.Actions[0])
	}
}

// TestBuildPlan_RestoreUnlisted_SkipsWhenMultipleConventions covers the
// "len(pm.Conventions) != 1" sub-condition of resolveRestoreDestination's
// convention check, using "psp" (which has two conventions) with a
// RetroArch-shaped save extension — distinct from the existing DraStic
// test, which actually short-circuits earlier on the extension check.
func TestBuildPlan_RestoreUnlisted_SkipsWhenMultipleConventions(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "psp", "Game.iso"), []byte("rom-bytes"))
	fake.roms = []romWire{{ID: 1, Platform: "psp", FileName: "Game.iso"}}
	fake.negotiateResp = negotiateRespWire{
		Operations: []negotiateDecisionWire{
			{RomID: 1, Slot: strPtr("default"), Action: "download", FileName: "Game.srm", SaveID: int64Ptr(1), ServerContentHash: strPtr("deadbeef")},
		},
	}

	eng := newTestEngine(t, srv, token, root, time.Now)
	ctx := context.Background()
	if _, err := eng.EnsureDevice(ctx); err != nil {
		t.Fatalf("EnsureDevice: %v", err)
	}
	br, err := eng.BuildPlan(ctx)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if len(br.Plan.Actions) != 1 {
		t.Fatalf("expected 1 action, got %d: %+v", len(br.Plan.Actions), br.Plan.Actions)
	}
	if br.Plan.Actions[0].Status != model.ActionSkipped {
		t.Fatalf("expected a skip for a multi-convention platform, got %+v", br.Plan.Actions[0])
	}
}
