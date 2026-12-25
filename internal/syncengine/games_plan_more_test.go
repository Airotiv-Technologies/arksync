package syncengine

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBuildGamePlan_CancelledContextErrorsImmediately(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := eng.BuildGamePlan(ctx); err == nil {
		t.Fatal("expected an error for an already-cancelled context")
	}
}

func TestBuildGamePlan_ListROMsFailurePropagates(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	fake.failAuth = true
	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	_, err := eng.BuildGamePlan(context.Background())
	if err == nil || !strings.Contains(err.Error(), "listing RomM library") {
		t.Fatalf("err = %v, want a wrapped ListROMs error", err)
	}
}

func TestBuildGamePlan_FallsBackToRomIDWhenFileNameMissing(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	fake.roms = []romWire{{ID: 7, Platform: "gba", FileName: ""}}
	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	result, err := eng.BuildGamePlan(context.Background())
	if err != nil {
		t.Fatalf("BuildGamePlan: %v", err)
	}
	if len(result.Plan.Actions) != 1 {
		t.Fatalf("expected 1 action, got %d", len(result.Plan.Actions))
	}
	if result.Plan.Actions[0].Game != "rom_id 7" {
		t.Errorf("Game = %q, want the rom_id fallback name", result.Plan.Actions[0].Game)
	}
}
