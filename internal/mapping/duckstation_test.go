package mapping

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"arksync/internal/mapping/ext4"
	"arksync/internal/model"
)

// This reuses the REAL ext4 image fixture built for the ext4 package itself
// (see internal/mapping/ext4/ext4_test.go's doc comment for how it was
// generated with mkfs.ext4/debugfs) rather than a second copy, since it
// already contains exactly the directory shape MAP01.4 needs:
// /home/ark/.config/duckstation/savestates/{SCUS-94424,SLCS-12345}_resume.sav
func openDuckStationFixture(t *testing.T) *ext4.FS {
	t.Helper()
	f, err := os.Open(filepath.Join("ext4", "testdata", "duckstation_root.img"))
	if err != nil {
		t.Fatalf("opening shared ext4 fixture: %v", err)
	}
	t.Cleanup(func() { f.Close() })
	st, err := f.Stat()
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	fs, err := ext4.Open(f, st.Size())
	if err != nil {
		t.Fatalf("ext4.Open: %v", err)
	}
	return fs
}

func TestScanDuckStationResume_RealImage(t *testing.T) {
	fs := openDuckStationFixture(t)
	saves, errs := ScanDuckStationResume(fs, "psx")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 2 {
		t.Fatalf("got %d saves, want 2: %+v", len(saves), saves)
	}

	keys := []string{}
	for _, s := range saves {
		keys = append(keys, s.MatchKey)
		if s.Convention != model.ConventionDuckStationResume {
			t.Errorf("Convention = %q, want duckstation_resume", s.Convention)
		}
		if s.Platform != "psx" {
			t.Errorf("Platform = %q, want psx", s.Platform)
		}
		if s.ContentHash == "" {
			t.Error("ContentHash is empty")
		}
		if s.SizeBytes == 0 {
			t.Error("SizeBytes is zero")
		}
	}
	sort.Strings(keys)
	if keys[0] != "SCUS-94424" || keys[1] != "SLCS-12345" {
		t.Fatalf("MatchKeys = %v, want [SCUS-94424 SLCS-12345] (the disc serials)", keys)
	}
}

func openEdgeCasesFixture(t *testing.T) *ext4.FS {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "duckstation_edge_cases.img"))
	if err != nil {
		t.Fatalf("opening edge-cases fixture: %v", err)
	}
	t.Cleanup(func() { f.Close() })
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	fs, err := ext4.Open(f, st.Size())
	if err != nil {
		t.Fatalf("ext4.Open: %v", err)
	}
	return fs
}

// TestScanDuckStationResume_SkipsSubdirsAndNonMatchingFiles uses a fixture
// (duckstation_edge_cases.img, built the same debugfs way as
// duckstation_root.img) whose savestates/ directory deliberately also
// contains a subdirectory and a non-"<serial>_resume.sav"-shaped file
// alongside one real resume file, to exercise the "e.IsDir: continue" and
// "not a resume file: continue" branches that duckstation_root.img's
// cleaner fixture never reaches.
func TestScanDuckStationResume_SkipsSubdirsAndNonMatchingFiles(t *testing.T) {
	fs := openEdgeCasesFixture(t)
	saves, errs := ScanDuckStationResume(fs, "psx")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(saves) != 1 {
		t.Fatalf("got %d saves, want exactly 1 (subdir and readme.txt must be skipped): %+v", len(saves), saves)
	}
	if saves[0].MatchKey != "SCUS-94424" {
		t.Errorf("MatchKey = %q, want SCUS-94424", saves[0].MatchKey)
	}
}

// TestScanDuckStationResume_SavestatesPathIsNotADirectory uses a fixture
// where .../duckstation/savestates is itself a regular file, not a
// directory — exercising the "any other error" branch (not ErrNotFound)
// that wraps and returns ext4.ErrNotDirectory instead of swallowing it.
func TestScanDuckStationResume_SavestatesPathIsNotADirectory(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "duckstation_savestates_is_file.img"))
	if err != nil {
		t.Fatalf("opening fixture: %v", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	fs, err := ext4.Open(f, st.Size())
	if err != nil {
		t.Fatalf("ext4.Open: %v", err)
	}

	saves, errs := ScanDuckStationResume(fs, "psx")
	if len(saves) != 0 {
		t.Fatalf("got %d saves, want 0: %+v", len(saves), saves)
	}
	if len(errs) != 1 {
		t.Fatalf("got %d errs, want exactly 1 explaining savestates isn't a directory: %v", len(errs), errs)
	}
}

// failRangeReaderAt wraps a backing io.ReaderAt and fails any read whose
// range overlaps [failOffset, failOffset+failLen) — everything else (the
// superblock, group descriptors, directory blocks) passes through
// untouched. Used to simulate one specific file's data blocks becoming
// unreadable (a bad sector, a truncated image) without needing to corrupt
// the directory listing itself, which must keep succeeding so
// ScanDuckStationResume reaches its fs.ReadFile call and has to handle
// that one call's error.
type failRangeReaderAt struct {
	underlying          io.ReaderAt
	failOffset, failLen int64
}

func (f *failRangeReaderAt) ReadAt(p []byte, off int64) (int, error) {
	end := off + int64(len(p))
	if off < f.failOffset+f.failLen && end > f.failOffset {
		return 0, errors.New("simulated bad sector")
	}
	return f.underlying.ReadAt(p, off)
}

func TestScanDuckStationResume_FileReadErrorIsReportedNotSwallowed(t *testing.T) {
	// SCUS-94424_resume.sav's single data extent on duckstation_edge_cases.img
	// is physical block 1624 (confirmed via `debugfs stat`), block size
	// 1024 -> byte range [1624*1024, 1625*1024). The directory entries
	// themselves live in different blocks, so ReadDir still succeeds and
	// ScanDuckStationResume reaches its fs.ReadFile call for this one file.
	path := filepath.Join("testdata", "duckstation_edge_cases.img")
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("opening fixture: %v", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	wrapped := &failRangeReaderAt{underlying: f, failOffset: 1624 * 1024, failLen: 1024}
	fs, err := ext4.Open(wrapped, st.Size())
	if err != nil {
		t.Fatalf("ext4.Open: %v", err)
	}

	saves, errs := ScanDuckStationResume(fs, "psx")
	if len(saves) != 0 {
		t.Fatalf("got %d saves, want 0 (the only resume file's read failed): %+v", len(saves), saves)
	}
	if len(errs) != 1 {
		t.Fatalf("got %d errs, want exactly 1 reporting the failed read: %v", len(errs), errs)
	}
}

func TestScanDuckStationResume_MissingDirectoryIsNotAnError(t *testing.T) {
	// A real, freshly-formatted, otherwise-empty ext4 image — no
	// /home/ark/.config/duckstation/savestates at all, simulating a card
	// where DuckStation was never used. Built the same way as the other
	// fixture (mkfs.ext4 + debugfs), just with nothing written to it.
	f, err := os.Open(filepath.Join("testdata", "empty_root.img"))
	if err != nil {
		t.Fatalf("opening empty-root fixture: %v", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	fs, err := ext4.Open(f, st.Size())
	if err != nil {
		t.Fatalf("ext4.Open: %v", err)
	}

	saves, errs := ScanDuckStationResume(fs, "psx")
	if len(saves) != 0 || len(errs) != 0 {
		t.Fatalf("expected no saves/errors for a missing directory, got saves=%v errs=%v", saves, errs)
	}
}
