package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"arksync/internal/cardmarker"
	"arksync/internal/rommclient"
	"arksync/internal/syncengine"
)

// --- parseCardOwnerSelection / promptCardOwners -----------------------------

func testCandidates() []rommclient.Account {
	return []rommclient.Account{
		{Username: "gui", Token: "t1"},
		{Username: "vi", Token: "t2"},
		{Username: "ze", Token: "t3"},
	}
}

func TestParseCardOwnerSelection_ByIndex(t *testing.T) {
	got, err := parseCardOwnerSelection("1,3", testCandidates())
	if err != nil {
		t.Fatalf("parseCardOwnerSelection: %v", err)
	}
	if len(got) != 2 || got[0] != "gui" || got[1] != "ze" {
		t.Fatalf("got %v, want [gui ze]", got)
	}
}

func TestParseCardOwnerSelection_ByUsername(t *testing.T) {
	got, err := parseCardOwnerSelection("vi gui", testCandidates())
	if err != nil {
		t.Fatalf("parseCardOwnerSelection: %v", err)
	}
	// Order follows candidates' order, not typed order.
	if len(got) != 2 || got[0] != "gui" || got[1] != "vi" {
		t.Fatalf("got %v, want [gui vi]", got)
	}
}

func TestParseCardOwnerSelection_MixedAndDeduped(t *testing.T) {
	got, err := parseCardOwnerSelection("1, gui, 2", testCandidates())
	if err != nil {
		t.Fatalf("parseCardOwnerSelection: %v", err)
	}
	if len(got) != 2 || got[0] != "gui" || got[1] != "vi" {
		t.Fatalf("got %v, want [gui vi] (deduped)", got)
	}
}

func TestParseCardOwnerSelection_InvalidIndex(t *testing.T) {
	if _, err := parseCardOwnerSelection("9", testCandidates()); err == nil {
		t.Fatal("want error for an out-of-range index")
	}
}

func TestParseCardOwnerSelection_UnknownUsername(t *testing.T) {
	if _, err := parseCardOwnerSelection("nope", testCandidates()); err == nil {
		t.Fatal("want error for an unknown username")
	}
}

func TestPromptCardOwners_All(t *testing.T) {
	in := strings.NewReader("all\n")
	var out bytes.Buffer
	got, err := promptCardOwners(in, &out, testCandidates())
	if err != nil {
		t.Fatalf("promptCardOwners: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %v, want all 3 usernames", got)
	}
}

// TestPromptCardOwners_TodosAlias covers the Portuguese "todos" accepted as
// an alias for "all" — a small forgiving-input touch, not the primary
// (English) wording promptCardOwners prints.
func TestPromptCardOwners_TodosAlias(t *testing.T) {
	in := strings.NewReader("todos\n")
	var out bytes.Buffer
	got, err := promptCardOwners(in, &out, testCandidates())
	if err != nil {
		t.Fatalf("promptCardOwners: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %v, want all 3 usernames", got)
	}
}

func TestPromptCardOwners_RetriesOnBadInputThenAccepts(t *testing.T) {
	in := strings.NewReader("\nbananas\n1\n")
	var out bytes.Buffer
	got, err := promptCardOwners(in, &out, testCandidates())
	if err != nil {
		t.Fatalf("promptCardOwners: %v", err)
	}
	if len(got) != 1 || got[0] != "gui" {
		t.Fatalf("got %v, want [gui]", got)
	}
}

// --- confirmROMDuplicate -------------------------------------------------

func testCollision() syncengine.SaveCollision {
	return syncengine.SaveCollision{RomID: 2, Platform: "gba", Game: "Pokemon FireRed.zip", Usernames: []string{"gui", "vi"}}
}

func TestConfirmROMDuplicate_NonInteractive_DeclinesAutomatically(t *testing.T) {
	var stdout, stderr bytes.Buffer
	confirm := confirmROMDuplicate(strings.NewReader(""), &stdout, &stderr, func() bool { return false })
	ok, err := confirm(testCollision(), "vi", 1000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Fatal("expected a non-interactive run to decline automatically")
	}
	if !strings.Contains(stderr.String(), "vi") {
		t.Fatalf("stderr = %q, want it to mention the asked-about username", stderr.String())
	}
}

func TestConfirmROMDuplicate_Interactive_YesAnswer(t *testing.T) {
	var stdout, stderr bytes.Buffer
	confirm := confirmROMDuplicate(strings.NewReader("yes\n"), &stdout, &stderr, func() bool { return true })
	ok, err := confirm(testCollision(), "vi", 142_000_000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Fatal("expected \"yes\" to confirm the duplicate")
	}
	if !strings.Contains(stdout.String(), "142.0 MB") {
		t.Fatalf("stdout = %q, want the human-readable extra size", stdout.String())
	}
}

func TestConfirmROMDuplicate_Interactive_ShortYAnswer(t *testing.T) {
	confirm := confirmROMDuplicate(strings.NewReader("y\n"), &bytes.Buffer{}, &bytes.Buffer{}, func() bool { return true })
	ok, err := confirm(testCollision(), "vi", 500)
	if err != nil || !ok {
		t.Fatalf("got (%v, %v), want (true, nil)", ok, err)
	}
}

func TestConfirmROMDuplicate_Interactive_EmptyAnswerDeclines(t *testing.T) {
	confirm := confirmROMDuplicate(strings.NewReader("\n"), &bytes.Buffer{}, &bytes.Buffer{}, func() bool { return true })
	ok, err := confirm(testCollision(), "vi", 500)
	if err != nil || ok {
		t.Fatalf("got (%v, %v), want (false, nil) for an empty (default-no) answer", ok, err)
	}
}

func TestConfirmROMDuplicate_Interactive_NoAnswer(t *testing.T) {
	confirm := confirmROMDuplicate(strings.NewReader("no\n"), &bytes.Buffer{}, &bytes.Buffer{}, func() bool { return true })
	ok, err := confirm(testCollision(), "vi", 500)
	if err != nil || ok {
		t.Fatalf("got (%v, %v), want (false, nil)", ok, err)
	}
}

func TestConfirmROMDuplicate_Interactive_RetriesOnInvalidThenAccepts(t *testing.T) {
	var stdout bytes.Buffer
	confirm := confirmROMDuplicate(strings.NewReader("bananas\ny\n"), &stdout, &bytes.Buffer{}, func() bool { return true })
	ok, err := confirm(testCollision(), "vi", 500)
	if err != nil || !ok {
		t.Fatalf("got (%v, %v), want (true, nil) after retrying past an invalid answer", ok, err)
	}
}

func TestConfirmROMDuplicate_Interactive_ReadError(t *testing.T) {
	confirm := confirmROMDuplicate(erroringReader{}, &bytes.Buffer{}, &bytes.Buffer{}, func() bool { return true })
	_, err := confirm(testCollision(), "vi", 500)
	if err == nil {
		t.Fatal("expected an error when the underlying reader fails")
	}
}

// --- formatBytesHuman --------------------------------------------------

func TestFormatBytesHuman(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{500, "500 B"},
		{1000, "1.0 kB"},
		{142_000_000, "142.0 MB"},
		{1_500_000_000, "1.5 GB"},
		// 1000^6 pushes exp past len(units)-1 (PB is the largest unit this
		// function knows), exercising the "exp >= len(units)" clamp.
		{1_000_000_000_000_000_000, "1.0 PB"},
	}
	for _, c := range cases {
		if got := formatBytesHuman(c.n); got != c.want {
			t.Errorf("formatBytesHuman(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

// --- a minimal fake RomM HTTPS server for MAR01.4/.5 end-to-end tests ------
//
// cmd/arksync cannot import internal/syncengine's or internal/rommclient's
// own test-only fake servers (unexported to their respective _test.go
// files), so — matching the same pattern internal/syncengine's engine_test.go
// already uses for its own package-local fake — this gets its own minimal
// stand-in, implementing just the endpoints MAR01.4's per-user loop and
// MAR01.5's collision duplication actually exercise.
type marFakeServer struct {
	mu sync.Mutex

	roms          []map[string]any
	negotiateResp map[string]any
	romContent    map[int64][]byte
}

func newMarFakeServer() *marFakeServer {
	return &marFakeServer{romContent: map[int64][]byte{}}
}

func (f *marFakeServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/devices", func(w http.ResponseWriter, r *http.Request) {
		writeJSONTest(w, map[string]string{"device_id": "dev-1"})
	})
	mux.HandleFunc("/api/sync/negotiate", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		resp := f.negotiateResp
		f.mu.Unlock()
		if resp == nil {
			resp = map[string]any{"session_id": 1, "operations": []any{}}
		}
		writeJSONTest(w, resp)
	})
	mux.HandleFunc("/api/roms", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		items := f.roms
		f.mu.Unlock()
		writeJSONTest(w, map[string]any{"items": items, "total": len(items)})
	})
	mux.HandleFunc("/api/roms/", func(w http.ResponseWriter, r *http.Request) {
		// Path shape: /api/roms/{id}/content/{file_name}
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/api/roms/"), "/", 3)
		if len(parts) != 3 || parts[1] != "content" {
			http.NotFound(w, r)
			return
		}
		var id int64
		fmt.Sscanf(parts[0], "%d", &id)
		f.mu.Lock()
		content := f.romContent[id]
		f.mu.Unlock()
		w.Write(content)
	})
	return mux
}

func writeJSONTest(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func newMarTestConfig(t *testing.T, srv *httptest.Server, accounts ...rommclient.Account) *rommclient.Config {
	t.Helper()
	cert := srv.Certificate()
	sum := sha256.Sum256(cert.Raw)
	return &rommclient.Config{
		URL:              srv.URL,
		Token:            "placeholder", // overwritten per-account by resolveSyncAccountConfig
		PinnedCertSHA256: hex.EncodeToString(sum[:]),
		Accounts:         accounts,
	}
}

// --- end-to-end: MAR01.4's per-user loop + MAR01.5's collision handling ---

func TestCmdSyncMultiUser_TwoUsersNoCollision_BothSucceed(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	cfg := newMarTestConfig(t, srv,
		rommclient.Account{Username: "gui", Token: "t1"},
		rommclient.Account{Username: "vi", Token: "t2"},
	)

	var stdout, stderr bytes.Buffer
	code := cmdSyncMultiUser(context.Background(), &syncOptions{}, cfg, root, filepath.Join(t.TempDir(), "config.json"), []string{"gui", "vi"}, &stdout, &stderr, strings.NewReader(""), func() bool { return true })

	if code != ExitSuccess {
		t.Fatalf("cmdSyncMultiUser exit = %d, want %d; stderr:\n%s", code, ExitSuccess, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "== gui ==") || !strings.Contains(out, "== vi ==") {
		t.Fatalf("stdout missing per-user headers:\n%s", out)
	}
}

func TestCmdSyncMultiUser_OneUserFails_OtherStillRuns(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	cfg := newMarTestConfig(t, srv, rommclient.Account{Username: "gui", Token: "t1"})
	// "vi" is marked on the card but has no usable account configured
	// locally at all (resolveSyncAccountConfig must fail for it) — MAR01.4
	// requires the other marked user's run to still happen.

	var stdout, stderr bytes.Buffer
	code := cmdSyncMultiUser(context.Background(), &syncOptions{}, cfg, root, filepath.Join(t.TempDir(), "config.json"), []string{"gui", "vi"}, &stdout, &stderr, strings.NewReader(""), func() bool { return true })

	if code != ExitGeneralError {
		t.Fatalf("exit = %d, want %d (one user failed)", code, ExitGeneralError)
	}
	out := stdout.String()
	if !strings.Contains(out, "== gui ==") || !strings.Contains(out, "== vi ==") {
		t.Fatalf("stdout missing per-user headers:\n%s", out)
	}
	if !strings.Contains(stderr.String(), "vi") {
		t.Fatalf("stderr should mention the failing user vi:\n%s", stderr.String())
	}
}

func TestCmdSyncMultiUser_CollisionDetectedAndDuplicatedOnConfirm(t *testing.T) {
	fake := newMarFakeServer()
	fake.roms = []map[string]any{
		{"id": 1, "platform_slug": "gba", "fs_name": "Pokemon FireRed.zip", "fs_size_bytes": 20, "has_multiple_files": false},
	}
	fake.negotiateResp = map[string]any{
		"session_id": 1,
		"operations": []map[string]any{
			{"rom_id": 1, "slot": nil, "action": "no_op", "file_name": "Pokemon FireRed.sav", "reason": "match"},
		},
	}
	fake.romContent[1] = []byte("shared-rom-bytes")
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "gba"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "gba", "Pokemon FireRed.sav"), []byte("save-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := newMarTestConfig(t, srv,
		rommclient.Account{Username: "gui", Token: "t1"},
		rommclient.Account{Username: "vi", Token: "t2"},
	)

	var stdout, stderr bytes.Buffer
	// "y\n" answers the ROM-duplicate confirmation prompt for "vi" (the
	// sorted-second, non-primary marked user) with "yes".
	stdin := strings.NewReader("y\n")
	code := cmdSyncMultiUser(context.Background(), &syncOptions{}, cfg, root, filepath.Join(t.TempDir(), "config.json"), []string{"gui", "vi"}, &stdout, &stderr, stdin, func() bool { return true })
	if code != ExitSuccess {
		t.Fatalf("exit = %d, want %d; stdout:\n%s\nstderr:\n%s", code, ExitSuccess, stdout.String(), stderr.String())
	}

	dup := filepath.Join(root, "gba", "Pokemon FireRed_vi.zip")
	got, err := os.ReadFile(dup)
	if err != nil {
		t.Fatalf("reading duplicated ROM: %v (stdout:\n%s)", err, stdout.String())
	}
	if string(got) != "shared-rom-bytes" {
		t.Errorf("duplicated content = %q, want %q", got, "shared-rom-bytes")
	}
}

func TestCmdSyncMultiUser_InvalidOnConflictValue_IsGeneralError(t *testing.T) {
	cfg := &rommclient.Config{URL: "https://romm.example.lan"}
	cfg.SetAccount("gui", 1, "t1")
	cfg.SetAccount("vi", 2, "t2")

	var stdout, stderr bytes.Buffer
	code := cmdSyncMultiUser(context.Background(), &syncOptions{onConflict: "bogus"}, cfg, t.TempDir(), filepath.Join(t.TempDir(), "config.json"),
		[]string{"gui", "vi"}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d (ExitGeneralError); stderr: %s", code, ExitGeneralError, stderr.String())
	}
}

// TestCmdSyncMultiUser_BuildSyncRunDepsFails_AllUsersFail covers the
// per-user loop's buildSyncRunDeps error branch (as opposed to
// resolveSyncAccountConfig's own, already covered by
// TestCmdSyncMultiUser_OneUserFails_OtherStillRuns): every marked user
// shares the same cfg.URL, so a plain http:// URL (rejected by
// rommclient.NewClient per SECURITY.md section 2) makes buildSyncRunDeps
// fail for all of them, never reaching a real engine at all.
func TestCmdSyncMultiUser_BuildSyncRunDepsFails_AllUsersFail(t *testing.T) {
	cfg := &rommclient.Config{URL: "http://insecure.example.lan"}
	cfg.SetAccount("gui", 1, "t1")
	cfg.SetAccount("vi", 2, "t2")

	var stdout, stderr bytes.Buffer
	code := cmdSyncMultiUser(context.Background(), &syncOptions{}, cfg, t.TempDir(), filepath.Join(t.TempDir(), "config.json"),
		[]string{"gui", "vi"}, &stdout, &stderr, strings.NewReader(""), func() bool { return false })
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d (ExitGeneralError); stderr: %s", code, ExitGeneralError, stderr.String())
	}
	if !strings.Contains(stderr.String(), "http://") {
		t.Fatalf("stderr = %q, want it to mention the rejected plain http:// URL", stderr.String())
	}
}

// TestCmdSyncMultiUser_FailingUserFirst_CollisionLoopSkipsIt covers the
// MAR01.5 collision-resolution loop's own "run.engine == nil { continue }"
// branch: it's only reached when a run with no successfully-built engine
// is checked *before* one that does — the existing "one user fails"
// coverage always has the successful user first (so the loop's single
// collision pass + break happens before the failing run is ever reached),
// so this orders the failing user ("vi", no usable account) first instead.
func TestCmdSyncMultiUser_FailingUserFirst_CollisionLoopSkipsIt(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	cfg := newMarTestConfig(t, srv, rommclient.Account{Username: "gui", Token: "t1"})
	// "vi" is marked but has no usable account configured locally.

	var stdout, stderr bytes.Buffer
	code := cmdSyncMultiUser(context.Background(), &syncOptions{}, cfg, t.TempDir(), filepath.Join(t.TempDir(), "config.json"),
		[]string{"vi", "gui"}, &stdout, &stderr, strings.NewReader(""), func() bool { return true })
	if code != ExitGeneralError {
		t.Fatalf("got exit code %d, want %d (vi failed); stderr: %s", code, ExitGeneralError, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "== vi ==") || !strings.Contains(out, "== gui ==") {
		t.Fatalf("stdout missing per-user headers:\n%s", out)
	}
}

func TestCmdSync_NoMarkerYet_PromptsAndWritesMarker(t *testing.T) {
	fake := newMarFakeServer()
	srv := httptest.NewTLSServer(fake.handler())
	defer srv.Close()

	root := t.TempDir()
	cfg := newMarTestConfig(t, srv,
		rommclient.Account{Username: "gui", Token: "t1"},
		rommclient.Account{Username: "vi", Token: "t2"},
	)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := rommclient.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader("todos\n")
	code := cmdSync([]string{"-card", root, "-config", cfgPath}, &stdout, &stderr, stdin, func() bool { return true })

	if code != ExitSuccess {
		t.Fatalf("cmdSync exit = %d, want %d; stdout:\n%s\nstderr:\n%s", code, ExitSuccess, stdout.String(), stderr.String())
	}

	m, err := cardmarker.Load(root)
	if err != nil {
		t.Fatalf("cardmarker.Load: %v", err)
	}
	if m == nil {
		t.Fatal("expected a marker to have been written")
	}
	got := cardmarker.UsernamesOf(m)
	if len(got) != 2 {
		t.Fatalf("marker usernames = %v, want both gui and vi", got)
	}
}
