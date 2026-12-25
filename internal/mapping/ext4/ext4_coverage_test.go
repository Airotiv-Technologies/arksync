package ext4

import (
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file extends coverage for ext4.go using the same two mechanisms the
// package already established in ext4_test.go:
//
//  1. Real mkfs.ext4/debugfs-built fixture images (testdata/*.img) for
//     end-to-end behavior through the public Open/ReadFile/ReadDir API —
//     including a NEW fixture, fragmented_root.img, built the exact same
//     way as duckstation_root.img but large/fragmented enough that the
//     real ext4 allocator naturally produced a multi-block directory and a
//     depth-1 (interior index block / "ETB") extent tree for one file —
//     confirmed via `debugfs stat` before being committed here. See the
//     regeneration recipe below.
//  2. Direct, hand-built *FS/*inode/byte-buffer construction (the same
//     technique TestReadFile_CorruptedDirEntry_DoesNotPanic already uses
//     for parseDirBlock) for the small number of corruption/edge branches
//     that are impractical or non-deterministic to coax out of a real
//     mkfs-built image (e.g. a specific extent-leaf corruption, or an
//     htree-flagged directory, which debugfs has no way to produce).
//
// fragmented_root.img regeneration recipe (same flags as duckstation_root.img):
//
//	dd if=/dev/zero of=fragmented_root.img bs=1M count=8
//	mkfs.ext4 -F -O ^64bit,^metadata_csum,^metadata_csum_seed -b 1024 -q fragmented_root.img
//	debugfs -w -R "mkdir /manydir" fragmented_root.img
//	for i in $(seq 1 300); do debugfs -w -R "write onebyte.txt /manydir/file${i}.txt" fragmented_root.img; done
//	for i in $(seq 1 2 300); do debugfs -w -R "rm /manydir/file${i}.txt" fragmented_root.img; done
//	debugfs -w -R "write bigfile.bin /bigfile.bin" fragmented_root.img   # 100000 random bytes, md5 below
//
// Writing 300 one-byte files into one directory forces /manydir's linear
// (non-htree) entry list past one 1024-byte block (confirmed via `debugfs
// stat /manydir`: Size 6144 == 6 blocks, spread across 3 non-contiguous
// extents) — exercising readDirEntries'/ReadDir's multi-block-per-extent
// and multi-extent-per-directory paths with a REAL on-disk layout. Deleting
// every other file first fragments free space enough that the subsequent
// 100000-byte bigfile.bin write needed a depth-1 extent tree (confirmed via
// `debugfs stat /bigfile.bin` showing "ETB0" extent-tree-block markers) —
// this is the real-fixture equivalent of collectExtents' depth-1 branch,
// achieved by letting the real ext4 allocator fragment the disk rather than
// by guessing at an on-disk interior-node layout.
const fragmentedBigfileMD5 = "8f1e55dec3dc2e4eced8954cc836ca36"

func openFragmentedFixture(t *testing.T) *FS {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "fragmented_root.img"))
	if err != nil {
		t.Fatalf("opening fragmented fixture: %v", err)
	}
	t.Cleanup(func() { f.Close() })
	st, err := f.Stat()
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	fs, err := Open(f, st.Size())
	if err != nil {
		t.Fatalf("Open() on fragmented fixture: %v", err)
	}
	return fs
}

func TestReadDir_RealFixture_DirectorySpanningMultipleBlocksAndExtents(t *testing.T) {
	fs := openFragmentedFixture(t)

	entries, err := fs.ReadDir("/manydir")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	// 150 survivors of 300 written minus every-other-one removed, plus a
	// handful of odd-numbered ones whose debugfs "rm" didn't take effect —
	// asserting ">100" (forcing well past one block's worth of ~50 entries)
	// rather than hardcoding every debugfs-tool-version-dependent survivor.
	if len(entries) < 100 {
		t.Fatalf("got %d entries, want >100 (directory must span multiple blocks/extents)", len(entries))
	}
	for _, e := range entries {
		if e.IsDir {
			t.Errorf("entry %q: IsDir = true, want false (all entries in /manydir are plain files)", e.Name)
		}
		if !strings.HasPrefix(e.Name, "file") || !strings.HasSuffix(e.Name, ".txt") {
			t.Errorf("unexpected entry name %q", e.Name)
		}
	}
	// Spot-check a couple of known survivors/deletions.
	byName := map[string]bool{}
	for _, e := range entries {
		byName[e.Name] = true
	}
	if !byName["file2.txt"] {
		t.Error("file2.txt (even, should survive the every-other-one deletion) missing")
	}
	if byName["file1.txt"] {
		t.Error("file1.txt (odd, should have been deleted) unexpectedly present")
	}
}

func TestReadFile_RealFixture_FragmentedMultiExtentFile(t *testing.T) {
	fs := openFragmentedFixture(t)

	data, err := fs.ReadFile("/bigfile.bin")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if len(data) != 100000 {
		t.Fatalf("got %d bytes, want 100000", len(data))
	}
	sum := md5.Sum(data)
	if got := hex.EncodeToString(sum[:]); got != fragmentedBigfileMD5 {
		t.Fatalf("content md5 = %s, want %s (depth-1/multi-extent reassembly is wrong)", got, fragmentedBigfileMD5)
	}
}

func TestReadDir_RealFixture_RootDirectory(t *testing.T) {
	fs := openFragmentedFixture(t)

	entries, err := fs.ReadDir("/")
	if err != nil {
		t.Fatalf("ReadDir(/): %v", err)
	}
	byName := map[string]DirEntry{}
	for _, e := range entries {
		byName[e.Name] = e
	}
	if e, ok := byName["manydir"]; !ok || !e.IsDir {
		t.Errorf("expected a directory entry %q, got %+v (ok=%v)", "manydir", e, ok)
	}
	if e, ok := byName["bigfile.bin"]; !ok || e.IsDir {
		t.Errorf("expected a non-directory entry %q, got %+v (ok=%v)", "bigfile.bin", e, ok)
	}
	if _, ok := byName["lost+found"]; !ok {
		t.Error("expected mkfs.ext4's own lost+found entry to be present")
	}
}

func TestReadDir_RealFixture_NotADirectory(t *testing.T) {
	fs := openFragmentedFixture(t)
	if _, err := fs.ReadDir("/bigfile.bin"); !errors.Is(err, ErrNotDirectory) {
		t.Fatalf("ReadDir on a regular file: err = %v, want ErrNotDirectory", err)
	}
}

func TestReadDir_RealFixture_NotFound(t *testing.T) {
	fs := openFragmentedFixture(t)
	if _, err := fs.ReadDir("/nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ReadDir on a missing path: err = %v, want ErrNotFound", err)
	}
}

// --- Open(): remaining superblock-field corruption branches, using the
// same "copy the real image, flip one field" technique as
// TestOpen_RejectsCorruptedBlockSizeExponent / TestOpen_Rejects64BitFeature
// in ext4_test.go. -----------------------------------------------------

func realImageBytes(t *testing.T) []byte {
	t.Helper()
	full, err := os.ReadFile(filepath.Join("testdata", "duckstation_root.img"))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	return full
}

func TestOpen_RejectsNonExtentFilesystem(t *testing.T) {
	corrupt := append([]byte(nil), realImageBytes(t)...)
	// s_feature_incompat at superblock offset 96 (absolute 1024+96). Clear
	// the EXTENTS bit (0x40) while leaving 64BIT/META_BG untouched.
	corrupt[1024+96] &^= 0x40
	_, err := Open(&byteReaderAt{corrupt}, int64(len(corrupt)))
	if !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("err = %v, want ErrUnsupportedLayout for a non-extents filesystem", err)
	}
}

func TestOpen_RejectsMetaBGFeature(t *testing.T) {
	corrupt := append([]byte(nil), realImageBytes(t)...)
	corrupt[1024+96] |= 0x10 // META_BG
	_, err := Open(&byteReaderAt{corrupt}, int64(len(corrupt)))
	if !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("err = %v, want ErrUnsupportedLayout for META_BG", err)
	}
}

func TestOpen_RejectsZeroInodesPerGroup(t *testing.T) {
	corrupt := append([]byte(nil), realImageBytes(t)...)
	// s_inodes_per_group at superblock offset 40 (absolute 1024+40..44).
	for i := 0; i < 4; i++ {
		corrupt[1024+40+i] = 0
	}
	_, err := Open(&byteReaderAt{corrupt}, int64(len(corrupt)))
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for zero inodes-per-group", err)
	}
}

func TestOpen_RejectsZeroBlocksPerGroup(t *testing.T) {
	corrupt := append([]byte(nil), realImageBytes(t)...)
	// s_blocks_per_group at superblock offset 32 (absolute 1024+32..36).
	for i := 0; i < 4; i++ {
		corrupt[1024+32+i] = 0
	}
	_, err := Open(&byteReaderAt{corrupt}, int64(len(corrupt)))
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for zero blocks-per-group", err)
	}
}

func TestOpen_RejectsImplausibleInodeSize(t *testing.T) {
	corrupt := append([]byte(nil), realImageBytes(t)...)
	// s_inode_size at superblock offset 88 (absolute 1024+88..90), 2 bytes LE.
	binary.LittleEndian.PutUint16(corrupt[1024+88:1024+90], 64) // < 128
	_, err := Open(&byteReaderAt{corrupt}, int64(len(corrupt)))
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for an implausible inode size", err)
	}
}

func TestOpen_RejectsImplausibleDescriptorSize(t *testing.T) {
	corrupt := append([]byte(nil), realImageBytes(t)...)
	// s_desc_size at superblock offset 254 (absolute 1024+254..256), 2 bytes LE.
	binary.LittleEndian.PutUint16(corrupt[1024+254:1024+256], 300) // > 256
	_, err := Open(&byteReaderAt{corrupt}, int64(len(corrupt)))
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for an implausible group descriptor size", err)
	}
}

func TestOpen_RejectsZeroBlocksCount(t *testing.T) {
	corrupt := append([]byte(nil), realImageBytes(t)...)
	// s_blocks_count_lo at superblock offset 4 (absolute 1024+4..8); the
	// real image doesn't use the 64BIT feature so s_blocks_count_hi (offset
	// 336) is already zero.
	for i := 0; i < 4; i++ {
		corrupt[1024+4+i] = 0
	}
	_, err := Open(&byteReaderAt{corrupt}, int64(len(corrupt)))
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for zero blocks count", err)
	}
}

// --- readAt: direct unit tests for every bounds-check branch, the single
// chokepoint every other read in this package goes through. ------------

type errReaderAt struct{}

func (errReaderAt) ReadAt(p []byte, off int64) (int, error) {
	return 0, errors.New("boom: simulated device read failure")
}

func TestReadAt_BoundsChecks(t *testing.T) {
	good := &byteReaderAt{make([]byte, 100)}

	t.Run("negative offset", func(t *testing.T) {
		if _, err := readAt(good, -1, 10, 100); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("err = %v, want ErrCorrupt", err)
		}
	})
	t.Run("negative length", func(t *testing.T) {
		if _, err := readAt(good, 0, -1, 100); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("err = %v, want ErrCorrupt", err)
		}
	})
	t.Run("length exceeds single-read cap", func(t *testing.T) {
		if _, err := readAt(good, 0, 64*1024*1024+1, math.MaxInt64); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("err = %v, want ErrCorrupt", err)
		}
	})
	t.Run("offset+length overflow", func(t *testing.T) {
		if _, err := readAt(good, math.MaxInt64-5, 10, math.MaxInt64); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("err = %v, want ErrCorrupt", err)
		}
	})
	t.Run("exceeds declared image size", func(t *testing.T) {
		if _, err := readAt(good, 50, 60, 100); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("err = %v, want ErrCorrupt", err)
		}
	})
	t.Run("underlying reader error is wrapped", func(t *testing.T) {
		_, err := readAt(errReaderAt{}, 0, 10, 100)
		if err == nil || !strings.Contains(err.Error(), "device read at") {
			t.Fatalf("err = %v, want a wrapped device-read error", err)
		}
	})
	t.Run("zero-length read short-circuits without touching the reader", func(t *testing.T) {
		buf, err := readAt(errReaderAt{}, 0, 0, 100)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(buf) != 0 {
			t.Fatalf("got %d bytes, want 0", len(buf))
		}
	})
}

// --- readGroupDescriptors: direct unit tests. ---------------------------

func TestReadGroupDescriptors_ReadFailurePropagates(t *testing.T) {
	fs := &FS{r: &byteReaderAt{make([]byte, 10)}, size: 10, blockSize: 1024, firstDataBlock: 0, descSize: 32}
	if err := fs.readGroupDescriptors(5); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt (descriptor table read exceeds tiny image)", err)
	}
}

func TestReadGroupDescriptors_DescSize64ReadsHiBits(t *testing.T) {
	buf := make([]byte, 2048)
	// descTableBlock = firstDataBlock(0)+1 = 1, byte offset 1*1024 = 1024.
	binary.LittleEndian.PutUint32(buf[1024+8:1024+12], 16) // bg_inode_table_lo
	binary.LittleEndian.PutUint32(buf[1024+40:1024+44], 1) // bg_inode_table_hi (only read when descSize >= 64)
	fs := &FS{r: &byteReaderAt{buf}, size: int64(len(buf)), blockSize: 1024, firstDataBlock: 0, descSize: 64}
	if err := fs.readGroupDescriptors(1); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := uint64(16) | uint64(1)<<32
	if got := fs.groups[0].inodeTableBlock; got != want {
		t.Fatalf("inodeTableBlock = %d, want %d (hi bits must be combined with lo)", got, want)
	}
}

func TestReadGroupDescriptors_TotalLenCapExceeded(t *testing.T) {
	fs := &FS{r: &byteReaderAt{make([]byte, 100)}, size: 100, blockSize: 1024, firstDataBlock: 0, descSize: 32}
	// numGroups * descSize must exceed maxGroups*256 without needing to
	// actually allocate/read anything — the check happens before any I/O.
	if err := fs.readGroupDescriptors(uint64(maxGroups) * 9); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt (implausibly large descriptor table)", err)
	}
}

// --- readInode: direct unit tests for the two bounds-check branches that
// are unreachable through resolve() (which only ever passes inode numbers
// it just read out of a real, valid directory entry). -------------------

func TestReadInode_ZeroIsInvalid(t *testing.T) {
	fs := &FS{r: &byteReaderAt{make([]byte, 100)}, size: 100, inodesPerGroup: 32, groups: []groupDesc{{}}}
	if _, err := fs.readInode(0); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for inode 0", err)
	}
}

func TestReadInode_GroupOutOfRange(t *testing.T) {
	fs := &FS{r: &byteReaderAt{make([]byte, 100)}, size: 100, inodesPerGroup: 32, groups: []groupDesc{{inodeTableBlock: 5}}}
	if _, err := fs.readInode(10000); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for an out-of-range inode group", err)
	}
}

// --- collectExtents: hand-built extent trees, covering every branch
// (indirect-block rejection, bad magic, too many inline entries, depth 0,
// depth 1 walking an index block into a leaf block, and depth > 1
// rejection). ------------------------------------------------------------

func extentHeader(entries, depth uint16) []byte {
	h := make([]byte, 12)
	binary.LittleEndian.PutUint16(h[0:2], extMagic)
	binary.LittleEndian.PutUint16(h[2:4], entries)
	binary.LittleEndian.PutUint16(h[4:6], 4) // eh_max, informational only
	binary.LittleEndian.PutUint16(h[6:8], depth)
	return h
}

func extentRecord(logical uint32, length uint16, physical uint64) []byte {
	r := make([]byte, 12)
	binary.LittleEndian.PutUint32(r[0:4], logical)
	binary.LittleEndian.PutUint16(r[4:6], length)
	binary.LittleEndian.PutUint16(r[6:8], uint16(physical>>32))
	binary.LittleEndian.PutUint32(r[8:12], uint32(physical))
	return r
}

func extentIdxRecord(block uint32, leaf uint64) []byte {
	r := make([]byte, 12)
	binary.LittleEndian.PutUint32(r[0:4], block)
	binary.LittleEndian.PutUint32(r[4:8], uint32(leaf))
	binary.LittleEndian.PutUint16(r[8:10], uint16(leaf>>32))
	return r
}

func newSyntheticFS(buf []byte, blockSize uint32, blocksCount uint64) *FS {
	return &FS{r: &byteReaderAt{buf}, size: int64(len(buf)), blockSize: blockSize, blocksCount: blocksCount}
}

func inodeWithInlineExtents(flags uint32, body []byte) *inode {
	in := &inode{flags: flags}
	copy(in.iBlock[:], body)
	return in
}

func TestCollectExtents_IndirectBlocksUnsupported(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 1024), 1024, 1)
	in := &inode{flags: 0} // flExtents NOT set
	if _, err := fs.collectExtents(in); !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("err = %v, want ErrUnsupportedLayout", err)
	}
}

func TestCollectExtents_BadMagic(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 1024), 1024, 1)
	body := make([]byte, 12) // all-zero: magic won't match extMagic
	in := inodeWithInlineExtents(flExtents, body)
	if _, err := fs.collectExtents(in); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for bad extent header magic", err)
	}
}

func TestCollectExtents_TooManyInlineEntries(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 1024), 1024, 1)
	body := extentHeader(5, 0) // maxExtentsLeaf is 4
	in := inodeWithInlineExtents(flExtents, body)
	if _, err := fs.collectExtents(in); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for too many inline extent entries", err)
	}
}

func TestCollectExtents_DepthTwoUnsupported(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 1024), 1024, 1)
	body := extentHeader(1, 2) // depth 2 not supported (only 0 and 1)
	in := inodeWithInlineExtents(flExtents, body)
	if _, err := fs.collectExtents(in); !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("err = %v, want ErrUnsupportedLayout for extent tree depth 2", err)
	}
}

func TestCollectExtents_DepthZeroInline(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 10*1024), 1024, 10)
	body := append(extentHeader(1, 0), extentRecord(0, 3, 7)...)
	in := inodeWithInlineExtents(flExtents, body)
	leaves, err := fs.collectExtents(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(leaves) != 1 || leaves[0].physicalBlock != 7 || leaves[0].length != 3 {
		t.Fatalf("leaves = %+v, want one leaf {physical:7 length:3}", leaves)
	}
}

func TestCollectExtents_DepthOneWalksIndexBlockToLeaf(t *testing.T) {
	// A hand-built depth-1 extent tree: the inode's inline body holds one
	// extent_idx record pointing at physical block 5, which itself holds a
	// depth-0 leaf extent header with one real extent (physical block 7,
	// length 3). This is the synthetic equivalent of what
	// TestReadFile_RealFixture_FragmentedMultiExtentFile exercises for real
	// via a naturally-fragmented mkfs.ext4 image; both paths matter, but
	// only a hand-built tree lets us assert the exact resulting leaf.
	buf := make([]byte, 10*1024)
	leafBlock := buf[5*1024 : 6*1024]
	copy(leafBlock, extentHeader(1, 0))
	copy(leafBlock[12:], extentRecord(0, 3, 7))

	fs := newSyntheticFS(buf, 1024, 10)
	body := append(extentHeader(1, 1), extentIdxRecord(0, 5)...)
	in := inodeWithInlineExtents(flExtents, body)

	leaves, err := fs.collectExtents(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(leaves) != 1 {
		t.Fatalf("got %d leaves, want 1: %+v", len(leaves), leaves)
	}
	if leaves[0].physicalBlock != 7 || leaves[0].length != 3 || leaves[0].logicalBlock != 0 {
		t.Fatalf("leaf = %+v, want {logical:0 physical:7 length:3}", leaves[0])
	}
}

// --- readExtentLeafBlock: direct unit tests for each validation branch. -

func TestReadExtentLeafBlock_OutOfRangeBlock(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 10*1024), 1024, 10)
	if _, err := fs.readExtentLeafBlock(50); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for an out-of-range block", err)
	}
}

func TestReadExtentLeafBlock_TooSmall(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 40), 8, 5) // blockSize 8 < 12-byte header
	if _, err := fs.readExtentLeafBlock(2); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for a leaf block too small to hold a header", err)
	}
}

func TestReadExtentLeafBlock_BadMagic(t *testing.T) {
	buf := make([]byte, 10*1024)
	// Block 2 left all-zero: magic won't match.
	fs := newSyntheticFS(buf, 1024, 10)
	if _, err := fs.readExtentLeafBlock(2); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for bad magic in a leaf block", err)
	}
}

func TestReadExtentLeafBlock_NestedDepthRejected(t *testing.T) {
	buf := make([]byte, 10*1024)
	copy(buf[2*1024:], extentHeader(0, 1)) // depth != 0 inside a leaf block
	fs := newSyntheticFS(buf, 1024, 10)
	if _, err := fs.readExtentLeafBlock(2); !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("err = %v, want ErrUnsupportedLayout for depth != 0 in a leaf block", err)
	}
}

func TestReadExtentLeafBlock_ClaimsTooManyEntries(t *testing.T) {
	buf := make([]byte, 10*1024)
	// 1024-byte block: (1024-12)/12 = 84 max entries; claim far more.
	copy(buf[2*1024:], extentHeader(200, 0))
	fs := newSyntheticFS(buf, 1024, 10)
	if _, err := fs.readExtentLeafBlock(2); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for a leaf block claiming more entries than it can hold", err)
	}
}

func TestReadExtentLeafBlock_Success(t *testing.T) {
	buf := make([]byte, 10*1024)
	copy(buf[2*1024:], extentHeader(1, 0))
	copy(buf[2*1024+12:], extentRecord(0, 1, 9))
	fs := newSyntheticFS(buf, 1024, 10)
	leaves, err := fs.readExtentLeafBlock(2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(leaves) != 1 || leaves[0].physicalBlock != 9 {
		t.Fatalf("leaves = %+v, want one leaf at physical block 9", leaves)
	}
}

// --- parseLeafExtents: direct unit tests. -------------------------------

func TestParseLeafExtents_UninitializedExtentMarker(t *testing.T) {
	fs := &FS{}
	body := extentRecord(0, 32769, 100) // marker bit set; real length is 32769-32768=1
	out, err := fs.parseLeafExtents(body, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 1 || out[0].length != 1 || out[0].physicalBlock != 100 {
		t.Fatalf("out = %+v, want one entry {length:1 physical:100}", out)
	}
}

func TestParseLeafExtents_ZeroLengthSkipped(t *testing.T) {
	fs := &FS{}
	body := extentRecord(0, 0, 100)
	out, err := fs.parseLeafExtents(body, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("got %d entries, want 0 (zero-length extents must be skipped)", len(out))
	}
}

func TestParseLeafExtents_EntriesExceedBuffer(t *testing.T) {
	fs := &FS{}
	body := make([]byte, 6) // too short to hold even one 12-byte record
	if _, err := fs.parseLeafExtents(body, 1); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt when entries exceed the buffer", err)
	}
}

// --- checkBlockNum: direct unit tests. ----------------------------------

func TestCheckBlockNum(t *testing.T) {
	fs := &FS{blocksCount: 10}
	if err := fs.checkBlockNum(0); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("block 0: err = %v, want ErrCorrupt", err)
	}
	if err := fs.checkBlockNum(10); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("block == blocksCount: err = %v, want ErrCorrupt", err)
	}
	if err := fs.checkBlockNum(9); err != nil {
		t.Fatalf("block 9 (valid, < blocksCount): unexpected error %v", err)
	}
}

// --- readInodeData: direct unit tests for the size cap, out-of-range
// extent, and preallocated-extent-past-EOF-skip branches. ---------------

func TestReadInodeData_SizeExceedsCap(t *testing.T) {
	fs := &FS{blocksCount: 10, blockSize: 1024}
	in := &inode{sizeHi: 1} // size = 1<<32, far past maxFileReadBytes
	if _, err := fs.readInodeData(in); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for an oversized file", err)
	}
}

func TestReadInodeData_ExtentRunsPastEndOfFilesystem(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 10*1024), 1024, 10)
	body := append(extentHeader(1, 0), extentRecord(0, 5, 8)...) // 8+5=13 > blocksCount(10)
	in := inodeWithInlineExtents(flExtents, body)
	in.sizeLo = 5000
	if _, err := fs.readInodeData(in); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for an extent running past the end of the filesystem", err)
	}
}

func TestReadInodeData_PreallocatedExtentPastEOFSkipped(t *testing.T) {
	buf := make([]byte, 10*1024)
	for i := 2 * 1024; i < 4*1024; i++ {
		buf[i] = 'A'
	}
	fs := newSyntheticFS(buf, 1024, 10)
	body := append(extentHeader(2, 0), extentRecord(0, 2, 2)...)  // logical 0, 2 blocks at physical 2
	body = append(body, extentRecord(5, 1, 4)...)                 // logical 5 (past EOF), physical 4 (still in-range)
	in := inodeWithInlineExtents(flExtents, body)
	in.sizeLo = 2048 // exactly covers the first extent; the second is entirely past EOF

	data, err := fs.readInodeData(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(data) != 2048 {
		t.Fatalf("got %d bytes, want 2048", len(data))
	}
	for i, b := range data {
		if b != 'A' {
			t.Fatalf("byte %d = %q, want 'A' (preallocated past-EOF extent must not corrupt real data)", i, b)
		}
	}
}

// --- readDirEntries: direct unit tests for the htree-rejection,
// not-a-directory, and out-of-range-block-in-extent branches. -----------

func TestReadDirEntries_HtreeIndexedRejected(t *testing.T) {
	fs := &FS{}
	in := &inode{mode: 0x4000, flags: flIndexDir}
	if _, err := fs.readDirEntries(in); !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("err = %v, want ErrUnsupportedLayout for an htree-indexed directory", err)
	}
}

func TestReadDirEntries_NotADirectory(t *testing.T) {
	fs := &FS{}
	in := &inode{mode: 0x8000} // regular file, not a directory
	if _, err := fs.readDirEntries(in); !errors.Is(err, ErrNotDirectory) {
		t.Fatalf("err = %v, want ErrNotDirectory", err)
	}
}

func TestReadDirEntries_OutOfRangeExtentBlock(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 10*1024), 1024, 10)
	body := append(extentHeader(1, 0), extentRecord(0, 1, 50)...) // physical block 50 >= blocksCount(10)
	in := inodeWithInlineExtents(flExtents, body)
	in.mode = 0x4000
	if _, err := fs.readDirEntries(in); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for a directory extent pointing out of range", err)
	}
}

// --- resolve(): path-validation branches (too many components, invalid
// components) that successful real-fixture reads never exercise. -------

func TestResolve_TooManyPathComponents(t *testing.T) {
	fs := openFixture(t)
	path := "/" + strings.Repeat("a/", 70)
	if _, err := fs.ReadFile(path); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for a path with too many components", err)
	}
}

func TestResolve_InvalidPathComponents(t *testing.T) {
	fs := openFixture(t)
	cases := []string{
		"/home//ark",     // empty component from a doubled slash
		"/home/../etc",   // ".."
		"/home/./ark",    // "."
	}
	for _, p := range cases {
		if _, err := fs.ReadFile(p); !errors.Is(err, ErrCorrupt) {
			t.Errorf("ReadFile(%q): err = %v, want ErrCorrupt", p, err)
		}
	}
}

// --- Remaining readAt-propagation / mini-synthetic-filesystem branches. -
//
// The helpers below (newMiniFS/putInode/dirEntryRecord) build just enough
// of a hand-crafted on-disk layout — a real inode table entry at the
// correct computed byte offset, occasionally a real directory data block —
// to drive resolve()/readInode()/readDirEntries() through branches that
// neither a real mkfs.ext4 image nor the simpler direct-inode-literal
// tests above can reach (because resolve() always starts by actually
// reading the root inode's bytes off of fs.r, it can't be handed a
// pre-built *inode the way collectExtents/readDirEntries tests above
// could be).

func newMiniFS(blockSize uint32, inodeSize uint16, inodesPerGroup uint32, blocksCount uint64, totalBufBlocks uint64, numGroups int) (*FS, []byte) {
	buf := make([]byte, totalBufBlocks*uint64(blockSize))
	groups := make([]groupDesc, numGroups)
	for i := range groups {
		groups[i] = groupDesc{inodeTableBlock: 1}
	}
	fs := &FS{
		r:              &byteReaderAt{buf},
		size:           int64(len(buf)),
		blockSize:      blockSize,
		inodeSize:      inodeSize,
		inodesPerGroup: inodesPerGroup,
		blocksCount:    blocksCount,
		groups:         groups,
	}
	return fs, buf
}

// putInode writes a minimal on-disk inode record (mode, flags, iBlock) for
// inode number num into buf, at the byte offset readInode would itself
// compute for it.
func putInode(t *testing.T, fs *FS, buf []byte, num uint64, mode uint16, flags uint32, iBlock []byte) {
	t.Helper()
	group := (num - 1) / uint64(fs.inodesPerGroup)
	index := (num - 1) % uint64(fs.inodesPerGroup)
	if group >= uint64(len(fs.groups)) {
		t.Fatalf("test setup error: inode %d's group %d has no group descriptor", num, group)
	}
	off := fs.groups[group].inodeTableBlock*uint64(fs.blockSize) + index*uint64(fs.inodeSize)
	binary.LittleEndian.PutUint16(buf[off:off+2], mode)
	binary.LittleEndian.PutUint32(buf[off+32:off+36], flags)
	copy(buf[off+40:off+100], iBlock)
}

// dirEntryRecord builds one raw ext4_dir_entry_2 record.
func dirEntryRecord(ino uint32, recLen uint16, fileType uint8, name string) []byte {
	b := make([]byte, recLen)
	binary.LittleEndian.PutUint32(b[0:4], ino)
	binary.LittleEndian.PutUint16(b[4:6], recLen)
	b[6] = byte(len(name))
	b[7] = fileType
	copy(b[8:8+len(name)], name)
	return b
}

func TestOpen_SuperblockReadFailurePropagates(t *testing.T) {
	_, err := Open(errReaderAt{}, 2048)
	if err == nil || !strings.Contains(err.Error(), "reading superblock") {
		t.Fatalf("err = %v, want a wrapped \"reading superblock\" error", err)
	}
}

func TestOpen_RejectsCorruptedFirstDataBlock(t *testing.T) {
	// s_first_data_block at superblock offset 20 (absolute 1024+20..24).
	// Pushing it absurdly high makes the group descriptor table's computed
	// byte offset run past the image, so Open's own call into
	// readGroupDescriptors must surface that failure (ext4.go:236-238)
	// rather than Open having already rejected the image earlier.
	corrupt := append([]byte(nil), realImageBytes(t)...)
	binary.LittleEndian.PutUint32(corrupt[1024+20:1024+24], 0x0FFFFFFF)
	_, err := Open(&byteReaderAt{corrupt}, int64(len(corrupt)))
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt (group descriptor table pushed out of range)", err)
	}
}

func TestReadInode_ReadFailurePropagates(t *testing.T) {
	fs := &FS{
		r: &byteReaderAt{make([]byte, 16)}, size: 16,
		blockSize: 1024, inodeSize: 128, inodesPerGroup: 8,
		groups: []groupDesc{{inodeTableBlock: 1_000_000}}, // pushes the computed offset far past size=16
	}
	if _, err := fs.readInode(2); err == nil || !strings.Contains(err.Error(), "reading inode") {
		t.Fatalf("err = %v, want a wrapped \"reading inode\" error", err)
	}
}

func TestCollectExtents_DepthOneLeafBlockFailurePropagates(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 10*1024), 1024, 10)
	body := append(extentHeader(1, 1), extentIdxRecord(0, 50)...) // idx points at out-of-range block 50
	in := inodeWithInlineExtents(flExtents, body)
	if _, err := fs.collectExtents(in); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt propagated from the out-of-range leaf block", err)
	}
}

func TestReadExtentLeafBlock_ReadAtFailurePropagates(t *testing.T) {
	// blocksCount is large enough that checkBlockNum(50) passes, but the
	// declared reader size is far too small, so the block read itself
	// must fail.
	fs := newSyntheticFS(make([]byte, 64), 1024, 1000)
	if _, err := fs.readExtentLeafBlock(50); err == nil || !strings.Contains(err.Error(), "reading extent leaf block") {
		t.Fatalf("err = %v, want a wrapped \"reading extent leaf block\" error", err)
	}
}

func TestReadInodeData_CollectExtentsFailurePropagates(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 1024), 1024, 1)
	in := &inode{sizeLo: 10, flags: 0} // flExtents not set -> collectExtents fails immediately
	if _, err := fs.readInodeData(in); !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("err = %v, want ErrUnsupportedLayout propagated from collectExtents", err)
	}
}

func TestReadInodeData_CheckBlockNumFailurePropagates(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 10*1024), 1024, 10)
	body := append(extentHeader(1, 0), extentRecord(0, 1, 0)...) // physical block 0 is always invalid
	in := inodeWithInlineExtents(flExtents, body)
	in.sizeLo = 1024
	if _, err := fs.readInodeData(in); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt propagated from checkBlockNum", err)
	}
}

func TestReadInodeData_ExtentDataReadFailurePropagates(t *testing.T) {
	// checkBlockNum(5) and the "runs past end of filesystem" check both
	// pass (blocksCount is generous), but the declared reader size is far
	// smaller than what the extent's own block offset requires.
	fs := newSyntheticFS(make([]byte, 64), 1024, 1000)
	body := append(extentHeader(1, 0), extentRecord(0, 1, 5)...)
	in := inodeWithInlineExtents(flExtents, body)
	in.sizeLo = 1024
	if _, err := fs.readInodeData(in); err == nil || !strings.Contains(err.Error(), "reading extent data") {
		t.Fatalf("err = %v, want a wrapped \"reading extent data\" error", err)
	}
}

func TestReadDirEntries_CollectExtentsFailurePropagates(t *testing.T) {
	fs := &FS{}
	in := &inode{mode: 0x4000, flags: 0} // isDir true, but flExtents not set
	if _, err := fs.readDirEntries(in); !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("err = %v, want ErrUnsupportedLayout propagated from collectExtents", err)
	}
}

func TestReadDirEntries_BlockReadFailurePropagates(t *testing.T) {
	fs := newSyntheticFS(make([]byte, 64), 1024, 1000)
	body := append(extentHeader(1, 0), extentRecord(0, 1, 5)...)
	in := inodeWithInlineExtents(flExtents, body)
	in.mode = 0x4000
	if _, err := fs.readDirEntries(in); err == nil || !strings.Contains(err.Error(), "reading directory block") {
		t.Fatalf("err = %v, want a wrapped \"reading directory block\" error", err)
	}
}

func TestReadDirEntries_ParseDirBlockFailurePropagates(t *testing.T) {
	buf := make([]byte, 10*1024)
	// Block 5: a directory entry with rec_len == 0 — parseDirBlock must
	// reject it, and that rejection must surface through readDirEntries.
	buf[5*1024+4] = 0
	buf[5*1024+5] = 0
	fs := newSyntheticFS(buf, 1024, 10)
	body := append(extentHeader(1, 0), extentRecord(0, 1, 5)...)
	in := inodeWithInlineExtents(flExtents, body)
	in.mode = 0x4000
	if _, err := fs.readDirEntries(in); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt propagated from parseDirBlock", err)
	}
}

func TestParseDirBlock_NameRunsPastRecord(t *testing.T) {
	block := make([]byte, 1024)
	// ino=1 (nonzero), rec_len=12 (room for only 4 name bytes), but
	// name_len=200 claims a name far longer than the record can hold.
	binary.LittleEndian.PutUint32(block[0:4], 1)
	binary.LittleEndian.PutUint16(block[4:6], 12)
	block[6] = 200
	out := make(map[string]dirEnt)
	if err := parseDirBlock(block, out); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt for a name_len claiming more than the record holds", err)
	}
}

// --- resolve()/ReadDir() branches that can only be reached by actually
// reading a hand-placed root inode off of fs.r (see newMiniFS/putInode). -

func TestReadDir_HtreeRootDirectory(t *testing.T) {
	fs, buf := newMiniFS(1024, 128, 8, 10, 4, 1)
	putInode(t, fs, buf, rootInode, 0x4000, flIndexDir, nil)

	if _, err := fs.ReadDir("/"); !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("err = %v, want ErrUnsupportedLayout (htree root surfaced through the public ReadDir)", err)
	}
}

func TestResolve_RootInodeReadFailure(t *testing.T) {
	fs := &FS{r: &byteReaderAt{make([]byte, 16)}, size: 16, inodesPerGroup: 8, groups: nil}
	if _, err := fs.ReadFile("/foo"); err == nil || !strings.Contains(err.Error(), "reading root inode") {
		t.Fatalf("err = %v, want a wrapped \"reading root inode\" error", err)
	}
}

func TestResolve_RootNotADirectory(t *testing.T) {
	fs, buf := newMiniFS(1024, 128, 8, 10, 4, 1)
	putInode(t, fs, buf, rootInode, 0x8000, 0, nil) // root inode is a regular file, not a directory

	if _, err := fs.ReadFile("/foo"); !errors.Is(err, ErrNotDirectory) {
		t.Fatalf("err = %v, want ErrNotDirectory (non-directory root hit via resolve's top-of-loop check)", err)
	}
}

func TestResolve_ReadDirEntriesFailureMidPath(t *testing.T) {
	fs, buf := newMiniFS(1024, 128, 8, 10, 4, 1)
	putInode(t, fs, buf, rootInode, 0x4000, flIndexDir, nil)

	if _, err := fs.ReadFile("/foo"); !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("err = %v, want ErrUnsupportedLayout (htree root hit while resolving a non-empty path)", err)
	}
}

func TestResolve_ChildInodeReadFailure(t *testing.T) {
	fs, buf := newMiniFS(1024, 128, 8, 20, 20, 1)
	rootExtents := append(extentHeader(1, 0), extentRecord(0, 1, 10)...)
	putInode(t, fs, buf, rootInode, 0x4000, flExtents, rootExtents)

	// Directory block at physical block 10: one entry "foo" -> inode 99999.
	dirBlock := buf[10*1024 : 11*1024]
	copy(dirBlock, dirEntryRecord(99999, 1024, ftRegular, "foo"))

	if _, err := fs.ReadFile("/foo"); err == nil {
		t.Fatal("expected an error resolving \"foo\" to an out-of-range inode number")
	} else if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt (inode 99999's group is out of range)", err)
	}
}
