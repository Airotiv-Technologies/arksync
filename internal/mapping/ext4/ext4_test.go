package ext4

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// duckstation_root.img is a REAL ext4 filesystem image, built with the
// system's mkfs.ext4 + debugfs (e2fsprogs) exactly as MAP01.4 directs —
// not a hand-constructed byte slice shaped to match this package's own
// assumptions. It contains a directory tree shaped like ArkOS's actual
// root partition layout:
//
//	/home/ark/.config/duckstation/savestates/SCUS-94424_resume.sav
//	/home/ark/.config/duckstation/savestates/SLCS-12345_resume.sav
//
// Regenerate it with (see docs-work/DOC-MAP01.md for the full recipe):
//
//	dd if=/dev/zero of=img bs=1M count=8
//	mkfs.ext4 -F -O ^64bit,^metadata_csum,^metadata_csum_seed -b 1024 -q img
//	debugfs -w -R "mkdir /home" img   (... and so on for each path segment)
//	debugfs -w -R "write localfile /home/ark/.../SCUS-94424_resume.sav" img
func openFixture(t *testing.T) *FS {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "duckstation_root.img"))
	if err != nil {
		t.Fatalf("opening fixture image: %v", err)
	}
	t.Cleanup(func() { f.Close() })
	st, err := f.Stat()
	if err != nil {
		t.Fatalf("stat fixture image: %v", err)
	}
	fs, err := Open(f, st.Size())
	if err != nil {
		t.Fatalf("Open() on real ext4 fixture: %v", err)
	}
	return fs
}

func TestReadFile_RealExt4Fixture_DuckStationResume(t *testing.T) {
	fs := openFixture(t)

	data, err := fs.ReadFile("/home/ark/.config/duckstation/savestates/SCUS-94424_resume.sav")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	want := "FAKE_DUCKSTATION_RESUME_SAVE_STATE_BYTES_0123456789ABCDEF"
	if string(data) != want {
		t.Fatalf("content mismatch:\ngot:  %q\nwant: %q", string(data), want)
	}
}

func TestReadFile_RealExt4Fixture_SecondResumeFile(t *testing.T) {
	fs := openFixture(t)

	data, err := fs.ReadFile("/home/ark/.config/duckstation/savestates/SLCS-12345_resume.sav")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "ANOTHER_FAKE_RESUME_SAVE_SLCS-12345" {
		t.Fatalf("unexpected content: %q", string(data))
	}
}

func TestReadFile_RealExt4Fixture_PathVariants(t *testing.T) {
	fs := openFixture(t)

	// A leading/trailing slash should behave the same way.
	if _, err := fs.ReadFile("home/ark/.config/duckstation/savestates/SCUS-94424_resume.sav"); err != nil {
		t.Fatalf("path without leading slash: %v", err)
	}
	if _, err := fs.ReadFile("/home/ark/.config/duckstation/savestates/SCUS-94424_resume.sav/"); err != nil {
		t.Fatalf("path with trailing slash: %v", err)
	}
}

func TestReadFile_RealExt4Fixture_NotFound(t *testing.T) {
	fs := openFixture(t)

	_, err := fs.ReadFile("/home/ark/.config/duckstation/savestates/NOPE-00000_resume.sav")
	if err == nil {
		t.Fatal("expected an error for a nonexistent file, got nil")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected a not-found-shaped error, got: %v", err)
	}
}

func TestReadFile_RealExt4Fixture_DirectoryNotAFile(t *testing.T) {
	fs := openFixture(t)

	_, err := fs.ReadFile("/home/ark/.config/duckstation/savestates")
	if err == nil {
		t.Fatal("expected an error reading a directory as a file")
	}
}

func TestReadFile_RealExt4Fixture_ComponentThroughAFile(t *testing.T) {
	fs := openFixture(t)

	// Treating a regular file as if it were an intermediate directory
	// component must fail cleanly, not panic.
	_, err := fs.ReadFile("/home/ark/.config/duckstation/savestates/SCUS-94424_resume.sav/extra")
	if err == nil {
		t.Fatal("expected an error walking through a regular file as a directory")
	}
}

// --- Corruption / hostility handling (SECURITY.md section 3; see
// DOC-SYN01.md section 7.1's threat model) -----------------------------

func TestOpen_RejectsTooSmallImage(t *testing.T) {
	buf := make([]byte, 100)
	_, err := Open(&byteReaderAt{buf}, int64(len(buf)))
	if err == nil {
		t.Fatal("expected an error opening an image too small to hold a superblock")
	}
}

func TestOpen_RejectsBadMagic(t *testing.T) {
	buf := make([]byte, 4096)
	// Leave everything zero — magic at offset 1024+56 will be 0, not 0xEF53.
	_, err := Open(&byteReaderAt{buf}, int64(len(buf)))
	if err == nil {
		t.Fatal("expected an error for bad superblock magic")
	}
}

func TestOpen_RejectsTruncatedRealImage(t *testing.T) {
	full, err := os.ReadFile(filepath.Join("testdata", "duckstation_root.img"))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	// Truncate to just past the superblock: the superblock itself parses
	// (magic etc. are all within the first 2048 bytes), but its own
	// s_blocks_count claims far more data than is actually present, and
	// the group descriptor table living beyond the truncation point must
	// be rejected rather than read out of bounds.
	truncated := full[:4096]
	_, err = Open(&byteReaderAt{truncated}, int64(len(truncated)))
	if err == nil {
		t.Fatal("expected an error opening a truncated image whose superblock claims more data than exists")
	}
}

func TestOpen_RejectsCorruptedBlockSizeExponent(t *testing.T) {
	full, err := os.ReadFile(filepath.Join("testdata", "duckstation_root.img"))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	corrupt := append([]byte(nil), full...)
	// s_log_block_size lives at superblock offset 24 (absolute 1024+24).
	corrupt[1024+24] = 0xFF
	corrupt[1024+25] = 0xFF
	corrupt[1024+26] = 0xFF
	corrupt[1024+27] = 0xFF
	_, err = Open(&byteReaderAt{corrupt}, int64(len(corrupt)))
	if err == nil {
		t.Fatal("expected an error for an implausible block size exponent, not a huge allocation or panic")
	}
}

func TestOpen_Rejects64BitFeature(t *testing.T) {
	full, err := os.ReadFile(filepath.Join("testdata", "duckstation_root.img"))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	corrupt := append([]byte(nil), full...)
	// s_feature_incompat lives at superblock offset 96 (absolute 1024+96).
	// Set the 64BIT bit (0x80) in addition to whatever is already there.
	corrupt[1024+96] |= 0x80
	_, err = Open(&byteReaderAt{corrupt}, int64(len(corrupt)))
	if err == nil {
		t.Fatal("expected an explicit unsupported-layout error for the 64BIT feature")
	}
}

func TestReadFile_CorruptedDirEntry_DoesNotPanic(t *testing.T) {
	// A directory entry with rec_len == 0 would spin forever in a naive
	// implementation; one with rec_len running past the block end would
	// slice out of bounds. Exercise both via a synthetic single-block
	// filesystem image crafted just enough to reach readDirEntries.
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("parseDirBlock panicked on corrupted input: %v", r)
		}
	}()
	block := make([]byte, 1024)
	// Entry 1: rec_len = 0 — must be rejected, not loop forever.
	block[4] = 0
	block[5] = 0
	out := make(map[string]dirEnt)
	if err := parseDirBlock(block, out); err == nil {
		t.Fatal("expected an error for rec_len == 0")
	}

	block2 := make([]byte, 1024)
	// inode=1 (nonzero), rec_len = 0xFFFF (runs past block end), name_len=5.
	block2[0] = 1
	block2[4] = 0xFF
	block2[5] = 0xFF
	block2[6] = 5
	out2 := make(map[string]dirEnt)
	if err := parseDirBlock(block2, out2); err == nil {
		t.Fatal("expected an error for rec_len running past the block end")
	}
}

// byteReaderAt adapts a byte slice to io.ReaderAt for synthetic corruption
// tests that don't need a real file on disk.
type byteReaderAt struct{ buf []byte }

func (b *byteReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(b.buf)) {
		return 0, os.ErrInvalid
	}
	n := copy(p, b.buf[off:])
	if n < len(p) {
		return n, io.ErrUnexpectedEOF
	}
	return n, nil
}
