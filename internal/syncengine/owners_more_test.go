package syncengine

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"arksync/internal/model"
)

func TestDetectSaveCollisions_NilPlanEntryIsSkipped(t *testing.T) {
	plans := map[string]*model.SyncPlan{
		"gui": nil,
		"vi":  {Actions: []model.SyncAction{{RomID: 1, Game: "A", Platform: "gba"}}},
	}
	if got := DetectSaveCollisions(plans); len(got) != 0 {
		t.Fatalf("DetectSaveCollisions = %+v, want none (one plan is nil)", got)
	}
}

// TestDetectSaveCollisions_SortsMultipleCollisionsByRomID exercises the
// final sort.Slice's comparator with 2+ elements (a single collision never
// calls the less-func in a way that distinguishes two different RomIDs).
func TestDetectSaveCollisions_SortsMultipleCollisionsByRomID(t *testing.T) {
	plans := map[string]*model.SyncPlan{
		"a": {Actions: []model.SyncAction{
			{RomID: 20, Game: "Second", Platform: "gba"},
			{RomID: 10, Game: "First", Platform: "gba"},
		}},
		"b": {Actions: []model.SyncAction{
			{RomID: 20, Game: "Second", Platform: "gba"},
			{RomID: 10, Game: "First", Platform: "gba"},
		}},
	}
	got := DetectSaveCollisions(plans)
	if len(got) != 2 {
		t.Fatalf("got %+v, want 2 collisions", got)
	}
	if got[0].RomID != 10 || got[1].RomID != 20 {
		t.Fatalf("collisions not sorted by RomID: %+v", got)
	}
}

func TestSkipCollidingAction_NilPlanIsNoOp(t *testing.T) {
	// Must not panic.
	skipCollidingAction(nil, 1)
}

func TestResolveOwnerCollisions_UnresolvableCanonicalNameIsWarning(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	plans := map[string]*model.SyncPlan{
		"gui": {Actions: []model.SyncAction{{RomID: 1, Game: "Shared Game", Platform: "gba"}}},
		"vi":  {Actions: []model.SyncAction{{RomID: 1, Game: "Shared Game", Platform: "gba"}}},
	}
	// gamePlan has no entry for rom_id 1, so ResolveCanonicalROMFileName
	// returns ok == false.
	gamePlan := &model.GamePlan{}

	confirm := func(c SaveCollision, username string, extraBytes int64) (bool, error) { return true, nil }
	warnings := eng.ResolveOwnerCollisions(context.Background(), plans, gamePlan, confirm)
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want exactly one", warnings)
	}
	if plans["vi"].Actions[0].Status == model.ActionSkipped {
		t.Error("an unresolvable canonical name must not skip the action")
	}
}

func TestResolveOwnerCollisions_DuplicateFailureIsWarningNotPanic(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	eng := newTestEngine(t, srv, token, t.TempDir(), time.Now)

	plans := map[string]*model.SyncPlan{
		"gui": {Actions: []model.SyncAction{{RomID: 1, Game: "Shared Game", Platform: "not-a-real-platform"}}},
		"vi":  {Actions: []model.SyncAction{{RomID: 1, Game: "Shared Game", Platform: "not-a-real-platform"}}},
	}
	gamePlan := &model.GamePlan{Actions: []model.GameAction{
		{RomID: 1, RemoteFileName: "Shared Game.zip", RemoteSizeBytes: 10},
	}}

	confirm := func(c SaveCollision, username string, extraBytes int64) (bool, error) { return true, nil }
	warnings := eng.ResolveOwnerCollisions(context.Background(), plans, gamePlan, confirm)
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want exactly one", warnings)
	}
	if plans["vi"].Actions[0].Status == model.ActionSkipped {
		t.Error("a failed duplicate must not skip the action")
	}
}

func TestDuplicateROMForUser_EmptyCanonicalFileNameErrors(t *testing.T) {
	eng := newTestEngineNoServer(t, t.TempDir())
	_, _, err := eng.DuplicateROMForUser(context.Background(), 1, "gba", "", "vi")
	if err == nil {
		t.Fatal("expected an error for an empty canonical file name")
	}
}

func TestDuplicateROMForUser_MkdirAllFailsWhenDestDirParentIsAFile(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineWithScanOptions(t, ScanOptions{EASYROMSRoot: root})

	// "gba" resolves to a folder under root; make root itself unable to
	// hold that folder by pre-creating a file at root/gba.
	writeFile(t, filepath.Join(root, "gba"), []byte("blocking file, not a dir"))

	_, _, err := eng.DuplicateROMForUser(context.Background(), 1, "gba", "Game.zip", "vi")
	if err == nil {
		t.Fatal("expected an error creating the platform folder")
	}
}

func TestDuplicateROMForUser_CreateTempFailsWhenDirUnwritable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits don't block writes")
	}
	root := t.TempDir()
	eng := newTestEngineWithScanOptions(t, ScanOptions{EASYROMSRoot: root})

	destDir := filepath.Join(root, "gba")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(destDir, 0o500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	defer os.Chmod(destDir, 0o755)

	_, _, err := eng.DuplicateROMForUser(context.Background(), 1, "gba", "Game.zip", "vi")
	if err == nil {
		t.Fatal("expected an error creating the temp file in a read-only directory")
	}
}

// TestDuplicateROMForUser_RejectsEscapingRenamedDestination covers the
// pathsafe.Join(destDir, renamedFileName) error branch: a canonical file
// name crafted (or corrupted) to contain ".." segments must not be allowed
// to resolve the renamed-duplicate's destination outside destDir.
func TestDuplicateROMForUser_RejectsEscapingRenamedDestination(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineWithScanOptions(t, ScanOptions{EASYROMSRoot: root})

	_, _, err := eng.DuplicateROMForUser(context.Background(), 1, "gba", "../../escape.zip", "vi")
	if err == nil {
		t.Fatal("expected a path-safety error for an escaping canonical file name")
	}
}

func TestDuplicateROMForUser_FetchROMContentFailurePropagates(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineWithScanOptions(t, ScanOptions{EASYROMSRoot: root})

	// No romContent registered for rom_id 999 -> fake server 404s.
	_, _, err := eng.DuplicateROMForUser(context.Background(), 999, "gba", "Game.zip", "vi")
	if err == nil {
		t.Fatal("expected an error when FetchROMContent fails")
	}
}

func TestDuplicateROMForUser_CancelledRightAfterFetch_DiscardsResult(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	eng := newTestEngine(t, srv, token, root, time.Now)
	fake.romContent[1] = []byte("rom-bytes")

	_, _, err := eng.DuplicateROMForUser(alwaysErrCtx{context.Background()}, 1, "gba", "Game.zip", "vi")
	if err == nil {
		t.Fatal("expected the cancellation to be surfaced as an error")
	}
	if _, statErr := os.Stat(filepath.Join(root, "gba", "Game_vi.zip")); statErr == nil {
		t.Fatal("the duplicated ROM must not have been placed despite cancellation at the finish line")
	}
}

func TestDuplicateROMForUser_BackupCollisionWraps(t *testing.T) {
	const token = "tok"
	fake := newFakeServer(token)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	fixedNow := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	eng := newTestEngine(t, srv, token, root, func() time.Time { return fixedNow })
	fake.romContent[1] = []byte("rom-bytes")

	destPath := filepath.Join(root, "gba", "Game_vi.zip")
	// Something must already exist at destPath for backupExisting to have
	// anything to back up in the first place.
	writeFile(t, destPath, []byte("already-duplicated-once"))
	collision := BackupPathFor(root, eng.backupDir, destPath, fixedNow)
	writeFile(t, collision, []byte("pre-existing backup"))

	_, _, err := eng.DuplicateROMForUser(context.Background(), 1, "gba", "Game.zip", "vi")
	if err == nil {
		t.Fatal("expected a wrapped 'placing' error from the backup collision")
	}
}
