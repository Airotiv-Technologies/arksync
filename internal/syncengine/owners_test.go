package syncengine

import (
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"arksync/internal/model"
)

func TestDetectSaveCollisions_FindsSharedRomID(t *testing.T) {
	plans := map[string]*model.SyncPlan{
		"gui": {Actions: []model.SyncAction{
			{RomID: 1, Game: "Pokemon FireRed", Platform: "gba", Decision: model.DecisionNoOp},
			{RomID: 2, Game: "Solo Game", Platform: "gba", Decision: model.DecisionUpload},
		}},
		"vi": {Actions: []model.SyncAction{
			{RomID: 1, Game: "Pokemon FireRed", Platform: "gba", Decision: model.DecisionDownload},
		}},
	}
	got := DetectSaveCollisions(plans)
	if len(got) != 1 {
		t.Fatalf("DetectSaveCollisions = %+v, want exactly one collision", got)
	}
	c := got[0]
	if c.RomID != 1 || c.Game != "Pokemon FireRed" || c.Platform != "gba" {
		t.Errorf("collision = %+v, want rom_id 1 / Pokemon FireRed / gba", c)
	}
	if len(c.Usernames) != 2 || c.Usernames[0] != "gui" || c.Usernames[1] != "vi" {
		t.Errorf("collision.Usernames = %v, want [gui vi]", c.Usernames)
	}
}

func TestDetectSaveCollisions_NoCollisionWhenDisjoint(t *testing.T) {
	plans := map[string]*model.SyncPlan{
		"gui": {Actions: []model.SyncAction{{RomID: 1, Game: "A", Platform: "gba"}}},
		"vi":  {Actions: []model.SyncAction{{RomID: 2, Game: "B", Platform: "gba"}}},
	}
	if got := DetectSaveCollisions(plans); len(got) != 0 {
		t.Fatalf("DetectSaveCollisions = %+v, want none", got)
	}
}

func TestDetectSaveCollisions_IgnoresUnmatchedActions(t *testing.T) {
	plans := map[string]*model.SyncPlan{
		"gui": {Actions: []model.SyncAction{{RomID: 0, Game: "Unmatched", Platform: "gba"}}},
		"vi":  {Actions: []model.SyncAction{{RomID: 0, Game: "Unmatched", Platform: "gba"}}},
	}
	if got := DetectSaveCollisions(plans); len(got) != 0 {
		t.Fatalf("DetectSaveCollisions = %+v, want none (RomID==0 means no match, not a collision)", got)
	}
}

func TestDetectSaveCollisions_SingleUserNotACollision(t *testing.T) {
	plans := map[string]*model.SyncPlan{
		"gui": {Actions: []model.SyncAction{{RomID: 1, Game: "A", Platform: "gba"}}},
	}
	if got := DetectSaveCollisions(plans); len(got) != 0 {
		t.Fatalf("DetectSaveCollisions = %+v, want none for a single marked user", got)
	}
}

func TestResolveCanonicalROMFileName(t *testing.T) {
	plan := &model.GamePlan{Actions: []model.GameAction{
		{RomID: 1, LocalGame: model.Game{FileName: "Local.zip", SizeBytes: 100}},
		{RomID: 2, RemoteFileName: "Remote.zip", RemoteSizeBytes: 200},
	}}
	if name, size, ok := ResolveCanonicalROMFileName(plan, 1); !ok || name != "Local.zip" || size != 100 {
		t.Errorf("ResolveCanonicalROMFileName(1) = %q, %d, %v", name, size, ok)
	}
	if name, size, ok := ResolveCanonicalROMFileName(plan, 2); !ok || name != "Remote.zip" || size != 200 {
		t.Errorf("ResolveCanonicalROMFileName(2) = %q, %d, %v", name, size, ok)
	}
	if _, _, ok := ResolveCanonicalROMFileName(plan, 999); ok {
		t.Error("ResolveCanonicalROMFileName(999) = ok, want not found")
	}
	if _, _, ok := ResolveCanonicalROMFileName(nil, 1); ok {
		t.Error("ResolveCanonicalROMFileName(nil plan) = ok, want not found")
	}
}

func TestDuplicateROMForUser_DownloadsUnderRenamedFile(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	content := []byte("pokemon-firered-bytes")
	fake.romContent[1] = content

	eng := newTestEngine(t, srv, token, root, time.Now)

	destPath, size, err := eng.DuplicateROMForUser(context.Background(), 1, "gba", "Pokemon FireRed.zip", "vi")
	if err != nil {
		t.Fatalf("DuplicateROMForUser: %v", err)
	}
	if size != int64(len(content)) {
		t.Errorf("size = %d, want %d", size, len(content))
	}
	wantPath := filepath.Join(root, "gba", "Pokemon FireRed_vi.zip")
	if destPath != wantPath {
		t.Errorf("destPath = %q, want %q", destPath, wantPath)
	}
	got, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("reading duplicated ROM: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("content = %q, want %q", got, content)
	}
}

func TestDuplicateROMForUser_UnknownPlatformFails(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)
	_, _, err := eng.DuplicateROMForUser(context.Background(), 1, "not-a-real-platform", "Game.zip", "vi")
	if err == nil {
		t.Fatal("DuplicateROMForUser: want error for an unknown platform, got nil")
	}
}

func TestResolveOwnerCollisions_DuplicatesAndSkipsOnConfirm(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	content := []byte("shared-rom-bytes")
	fake.romContent[1] = content

	eng := newTestEngine(t, srv, token, root, time.Now)

	plans := map[string]*model.SyncPlan{
		"gui": {Actions: []model.SyncAction{{RomID: 1, Game: "Shared Game", Platform: "gba", Decision: model.DecisionNoOp}}},
		"vi":  {Actions: []model.SyncAction{{RomID: 1, Game: "Shared Game", Platform: "gba", Decision: model.DecisionDownload}}},
	}
	gamePlan := &model.GamePlan{Actions: []model.GameAction{
		{RomID: 1, RemoteFileName: "Shared Game.zip", RemoteSizeBytes: int64(len(content))},
	}}

	var confirmedFor []string
	confirm := func(c SaveCollision, username string, extraBytes int64) (bool, error) {
		confirmedFor = append(confirmedFor, username)
		if extraBytes != int64(len(content)) {
			t.Errorf("extraBytes = %d, want %d", extraBytes, len(content))
		}
		return true, nil
	}

	warnings := eng.ResolveOwnerCollisions(context.Background(), plans, gamePlan, confirm)
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want exactly one", warnings)
	}
	if len(confirmedFor) != 1 || confirmedFor[0] != "vi" {
		t.Fatalf("confirm called for %v, want just [vi] (gui is the sorted-first primary)", confirmedFor)
	}

	// vi's colliding action must now be pre-skipped so Execute leaves it alone.
	viAction := &plans["vi"].Actions[0]
	if viAction.Status != model.ActionSkipped {
		t.Errorf("vi's action.Status = %q, want %q", viAction.Status, model.ActionSkipped)
	}
	// gui (primary) is untouched.
	guiAction := &plans["gui"].Actions[0]
	if guiAction.Status == model.ActionSkipped {
		t.Error("gui's (primary) action was skipped; want it left alone")
	}

	destPath := filepath.Join(root, "gba", "Shared Game_vi.zip")
	got, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("reading duplicated ROM: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("duplicated content = %q, want %q", got, content)
	}
}

func TestResolveOwnerCollisions_DeclinedLeavesActionAlone(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	plans := map[string]*model.SyncPlan{
		"gui": {Actions: []model.SyncAction{{RomID: 1, Game: "Shared Game", Platform: "gba"}}},
		"vi":  {Actions: []model.SyncAction{{RomID: 1, Game: "Shared Game", Platform: "gba"}}},
	}
	gamePlan := &model.GamePlan{Actions: []model.GameAction{{RomID: 1, RemoteFileName: "Shared Game.zip", RemoteSizeBytes: 10}}}

	confirm := func(c SaveCollision, username string, extraBytes int64) (bool, error) { return false, nil }
	warnings := eng.ResolveOwnerCollisions(context.Background(), plans, gamePlan, confirm)
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want exactly one", warnings)
	}
	if plans["vi"].Actions[0].Status == model.ActionSkipped {
		t.Error("declined duplicate must not skip the action")
	}
}

func TestResolveOwnerCollisions_NoCollisionsIsNoOp(t *testing.T) {
	eng := &Engine{}
	plans := map[string]*model.SyncPlan{
		"gui": {Actions: []model.SyncAction{{RomID: 1, Game: "A", Platform: "gba"}}},
	}
	called := false
	confirm := func(c SaveCollision, username string, extraBytes int64) (bool, error) {
		called = true
		return true, nil
	}
	if warnings := eng.ResolveOwnerCollisions(context.Background(), plans, nil, confirm); warnings != nil {
		t.Fatalf("warnings = %v, want nil", warnings)
	}
	if called {
		t.Error("confirm must not be called when there are no collisions")
	}
}

func TestResolveOwnerCollisions_ConfirmErrorRecordedAsWarning(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	plans := map[string]*model.SyncPlan{
		"gui": {Actions: []model.SyncAction{{RomID: 1, Game: "A", Platform: "gba"}}},
		"vi":  {Actions: []model.SyncAction{{RomID: 1, Game: "A", Platform: "gba"}}},
	}
	confirm := func(c SaveCollision, username string, extraBytes int64) (bool, error) {
		return false, fmt.Errorf("boom")
	}
	warnings := eng.ResolveOwnerCollisions(context.Background(), plans, nil, confirm)
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want exactly one", warnings)
	}
}
