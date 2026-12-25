// Package ext4 implements a minimal, read-only, pure-Go ext4 filesystem
// reader. It exists for exactly one purpose in arksync: walking a known
// absolute path on the ArkOS root partition (e.g.
// ~/.config/duckstation/savestates/<serial>_resume.sav) and reading that
// one file's contents, without depending on an OS-level mount (there is no
// native ext4 support on Windows and it is flaky/extra-driver-dependent on
// macOS — see SYN01.7 / ARKOS-SD-CARD-NOTES.md).
//
// This is deliberately NOT a general-purpose ext4 driver. See the package
// doc comment on Open and the "Explicit limitations" list below for exactly
// what on-disk layouts it does and does not understand. Anything outside
// that scope returns a typed error rather than guessing.
//
// Security note (SECURITY.md section 3): this package parses a filesystem
// image that could be corrupted, truncated, or deliberately malformed (a
// "hostile SD card" is explicitly in scope as a threat model here, even
// though the realistic attacker is "a half-written card", not an
// adversary). Every length/offset/count taken from on-disk structures is
// validated against the actual underlying reader size and against hard
// sanity caps (see the const block below) before it is used to slice,
// seek, or allocate. No code path in this package should be able to make
// Go allocate an attacker/corruption-controlled amount of memory, or read
// outside the bounds of the underlying image.
package ext4

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Explicit limitations (documented here and in docs-work/DOC-MAP01.md):
//
//   - No htree-indexed directory support. A directory inode with the
//     EXT4_INDEX_FL flag set is reported via ErrUnsupportedLayout rather
//     than silently mis-parsed. Directories created by normal small-scale
//     usage (which is all this package ever needs to read — a handful of
//     dotfile config directories) are essentially never htree-indexed in
//     practice (the kernel only builds the index once a directory's linear
//     entry list grows large), but a corrupted or unusual image could still
//     set the flag.
//   - No extended attribute (xattr) parsing. i_file_acl is read but never
//     followed; xattrs are irrelevant to reading a file's data.
//   - No support for the 64BIT feature (blocks/groups/inodes addressed with
//     a 32-bit count only). ArkOS's root partition is a small (~8GB) ext4
//     filesystem; 64BIT is not expected to be needed, but if a given image
//     sets it, Open returns ErrUnsupportedLayout rather than misreading
//     high bits as zero.
//   - No metadata_csum / checksum verification. Checksums are not checked;
//     this reader trusts structural fields but still bounds-checks every
//     length/offset derived from them (corruption is handled by rejecting
//     out-of-range values, not by trusting a checksum to catch it).
//   - Extent trees deeper than one internal level (depth > 1) are rejected
//     with ErrUnsupportedLayout. Depth 0 (extents stored inline in the
//     inode) and depth 1 (one level of index blocks pointing at leaf
//     extent blocks) are supported — enough for any file up to tens of MB
//     on a lightly fragmented filesystem, which comfortably covers a
//     DuckStation resume save (typically well under 1MB).
//   - Indirect-block (non-extent) inodes are not supported — mkfs.ext4
//     has defaulted to extents for well over a decade, and this is a
//     read-only reader for a modern ArkOS image, not a legacy-ext2/3
//     compatibility layer. An indirect-block inode returns
//     ErrUnsupportedLayout.
//   - No symlink following, no hard-link awareness beyond what the
//     directory entry's inode number naturally provides.
//   - No write support of any kind. This package never modifies the image.

var (
	// ErrNotFound is returned when a path component does not exist.
	ErrNotFound = errors.New("ext4: path not found")
	// ErrNotDirectory is returned when a non-final path component is not a directory.
	ErrNotDirectory = errors.New("ext4: not a directory")
	// ErrNotRegularFile is returned when ReadFile's final component is not a regular file.
	ErrNotRegularFile = errors.New("ext4: not a regular file")
	// ErrUnsupportedLayout is returned for on-disk layouts this minimal
	// reader deliberately does not support (see package doc).
	ErrUnsupportedLayout = errors.New("ext4: unsupported on-disk layout")
	// ErrCorrupt is returned when a structural field fails a bounds/sanity
	// check — the image is corrupted, truncated, or hostile.
	ErrCorrupt = errors.New("ext4: corrupt or out-of-range filesystem structure")
)

// Hard sanity caps. These exist purely to stop a corrupted or hostile image
// from making this reader allocate or loop an unbounded amount — see
// SECURITY.md section 3. None of these are "normal" ext4 limits; they are
// generous upper bounds chosen so any real, sane ext4 image is far under
// them, while a corrupted length field that claims something absurd gets
// rejected instead of trusted.
const (
	maxBlockSize      = 64 * 1024         // ext4's own theoretical max block size
	minBlockSize      = 1024              // ext4's own min block size
	maxGroups         = 1 << 20           // >1M block groups is never legitimate for this use case
	maxFileReadBytes  = 256 * 1024 * 1024 // refuse to read a "file" bigger than this
	maxPathComponents = 64
	maxNameLen        = 255     // ext4_dir_entry_2.name_len is a single byte
	maxExtentsLeaf    = 4       // ext4 inline extent header has room for exactly 4 leaf entries
	maxDirBlocks      = 1 << 16 // a directory bigger than this (per block size) is not something this tool expects to walk
)

const (
	sbOffset   = 1024
	sbMagic    = 0xEF53
	extMagic   = 0xF30A
	rootInode  = 2
	ftRegular  = 1
	ftDir      = 2
	flExtents  = 0x80000 // EXT4_EXTENTS_FL
	flIndexDir = 0x1000  // EXT2_INDEX_FL (htree)

	featureIncompatFiletype = 0x0002
	featureIncompatExtents  = 0x0040
	featureIncompat64Bit    = 0x0080
	featureIncompatMetaBG   = 0x0010
)

// FS is an opened, read-only ext4 filesystem.
type FS struct {
	r    io.ReaderAt
	size int64

	blockSize      uint32
	inodeSize      uint16
	inodesPerGroup uint32
	blocksPerGroup uint32
	firstDataBlock uint32
	descSize       uint16
	incompat       uint32
	blocksCount    uint64

	groups []groupDesc
}

type groupDesc struct {
	inodeTableBlock uint64
}

// Open parses the ext4 superblock and block group descriptor table found in
// r, which must expose exactly size bytes (e.g. the raw partition device or
// a partition image file). Open does not read anything beyond the
// superblock/BGDT; the actual directory walk/file read happens in ReadFile.
func Open(r io.ReaderAt, size int64) (*FS, error) {
	if size < sbOffset+1024 {
		return nil, fmt.Errorf("%w: image too small to contain a superblock", ErrCorrupt)
	}
	sbBuf, err := readAt(r, sbOffset, 1024, size)
	if err != nil {
		return nil, fmt.Errorf("reading superblock: %w", err)
	}

	magic := binary.LittleEndian.Uint16(sbBuf[56:58])
	if magic != sbMagic {
		return nil, fmt.Errorf("%w: bad superblock magic", ErrCorrupt)
	}

	logBlockSize := binary.LittleEndian.Uint32(sbBuf[24:28])
	if logBlockSize > 6 { // 1024 << 6 == 64KiB, the ext4 max
		return nil, fmt.Errorf("%w: implausible block size exponent %d", ErrCorrupt, logBlockSize)
	}
	blockSize := uint32(1024) << logBlockSize
	if blockSize < minBlockSize || blockSize > maxBlockSize {
		return nil, fmt.Errorf("%w: block size %d out of range", ErrCorrupt, blockSize)
	}

	blocksCountLo := binary.LittleEndian.Uint32(sbBuf[4:8])
	inodesPerGroup := binary.LittleEndian.Uint32(sbBuf[40:44])
	blocksPerGroup := binary.LittleEndian.Uint32(sbBuf[32:36])
	firstDataBlock := binary.LittleEndian.Uint32(sbBuf[20:24])
	inodeSize := binary.LittleEndian.Uint16(sbBuf[88:90])
	featureIncompat := binary.LittleEndian.Uint32(sbBuf[96:100])
	descSize := uint16(32)
	blocksCountHi := uint32(0)

	if featureIncompat&featureIncompat64Bit != 0 {
		// Explicitly unsupported — see package doc. Rather than silently
		// treat the high 32 bits as zero (which would just be wrong on a
		// real 64BIT filesystem), refuse.
		return nil, fmt.Errorf("%w: 64BIT feature not supported", ErrUnsupportedLayout)
	}
	if featureIncompat&featureIncompatExtents == 0 {
		return nil, fmt.Errorf("%w: filesystem does not use extents (too old/unsupported)", ErrUnsupportedLayout)
	}
	if featureIncompat&featureIncompatMetaBG != 0 {
		return nil, fmt.Errorf("%w: META_BG feature not supported", ErrUnsupportedLayout)
	}
	if len(sbBuf) >= 340 {
		blocksCountHi = binary.LittleEndian.Uint32(sbBuf[336:340])
	}
	if len(sbBuf) >= 256 {
		if ds := binary.LittleEndian.Uint16(sbBuf[254:256]); ds != 0 {
			descSize = ds // only meaningful with 64BIT, but harmless to read
		}
	}
	if descSize < 32 || descSize > 256 {
		return nil, fmt.Errorf("%w: implausible group descriptor size %d", ErrCorrupt, descSize)
	}
	if inodeSize < 128 || inodeSize > 1024 {
		return nil, fmt.Errorf("%w: implausible inode size %d", ErrCorrupt, inodeSize)
	}
	if inodesPerGroup == 0 || blocksPerGroup == 0 {
		return nil, fmt.Errorf("%w: zero inodes/blocks per group", ErrCorrupt)
	}

	blocksCount := uint64(blocksCountLo) | uint64(blocksCountHi)<<32
	// Cross-check the superblock's own claimed size against the reader's
	// actual size — a corrupted blocksCount must not drive later reads
	// past what readAt will bounds-check anyway, but failing fast here
	// gives a clearer error.
	if blocksCount == 0 {
		return nil, fmt.Errorf("%w: zero blocks count", ErrCorrupt)
	}
	claimedBytes := blocksCount * uint64(blockSize)
	if claimedBytes > uint64(size)+uint64(blockSize) { // allow a little slack
		return nil, fmt.Errorf("%w: superblock claims %d bytes, image is only %d", ErrCorrupt, claimedBytes, size)
	}

	numGroups := (blocksCount + uint64(blocksPerGroup) - 1) / uint64(blocksPerGroup)
	if numGroups == 0 || numGroups > maxGroups {
		return nil, fmt.Errorf("%w: implausible group count %d", ErrCorrupt, numGroups)
	}

	fs := &FS{
		r:              r,
		size:           size,
		blockSize:      blockSize,
		inodeSize:      inodeSize,
		inodesPerGroup: inodesPerGroup,
		blocksPerGroup: blocksPerGroup,
		firstDataBlock: firstDataBlock,
		descSize:       descSize,
		incompat:       featureIncompat,
		blocksCount:    blocksCount,
	}

	if err := fs.readGroupDescriptors(numGroups); err != nil {
		return nil, err
	}
	return fs, nil
}

func (fs *FS) readGroupDescriptors(numGroups uint64) error {
	descTableBlock := uint64(fs.firstDataBlock) + 1
	descTableOffset := descTableBlock * uint64(fs.blockSize)
	totalLen := numGroups * uint64(fs.descSize)
	if totalLen > uint64(maxGroups)*256 {
		return fmt.Errorf("%w: group descriptor table implausibly large", ErrCorrupt)
	}
	buf, err := readAt(fs.r, int64(descTableOffset), int(totalLen), fs.size)
	if err != nil {
		return fmt.Errorf("reading group descriptor table: %w", err)
	}
	groups := make([]groupDesc, numGroups)
	for i := uint64(0); i < numGroups; i++ {
		off := i * uint64(fs.descSize)
		lo := binary.LittleEndian.Uint32(buf[off+8 : off+12])
		hi := uint32(0)
		if fs.descSize >= 64 {
			hi = binary.LittleEndian.Uint32(buf[off+40 : off+44])
		}
		groups[i] = groupDesc{inodeTableBlock: uint64(lo) | uint64(hi)<<32}
	}
	fs.groups = groups
	return nil
}

// readAt reads exactly n bytes at offset off from r, which exposes limit
// total bytes. It is the single chokepoint every other read in this package
// goes through, so every bounds check lives here once (SECURITY.md section
// 3): negative/overflowing offsets or lengths, lengths exceeding the
// declared image size, and a hard cap no single structural read should ever
// need to exceed.
func readAt(r io.ReaderAt, off int64, n int, limit int64) ([]byte, error) {
	if off < 0 || n < 0 {
		return nil, fmt.Errorf("%w: negative offset/length", ErrCorrupt)
	}
	if n > 64*1024*1024 { // no single structural read in this package legitimately needs more than this
		return nil, fmt.Errorf("%w: refusing to allocate %d bytes for a single structure read", ErrCorrupt, n)
	}
	end := off + int64(n)
	if end < off { // overflow
		return nil, fmt.Errorf("%w: offset+length overflow", ErrCorrupt)
	}
	if end > limit {
		return nil, fmt.Errorf("%w: read [%d:%d] exceeds image size %d", ErrCorrupt, off, end, limit)
	}
	buf := make([]byte, n)
	if n == 0 {
		return buf, nil
	}
	if _, err := r.ReadAt(buf, off); err != nil {
		return nil, fmt.Errorf("device read at %d: %w", off, err)
	}
	return buf, nil
}

type inode struct {
	mode    uint16
	sizeLo  uint32
	sizeHi  uint32
	flags   uint32
	iBlock  [60]byte
	fileACL uint32
}

func (i *inode) size() uint64 {
	return uint64(i.sizeLo) | uint64(i.sizeHi)<<32
}

func (i *inode) isDir() bool     { return i.mode&0xF000 == 0x4000 }
func (i *inode) isRegular() bool { return i.mode&0xF000 == 0x8000 }

func (fs *FS) readInode(num uint64) (*inode, error) {
	if num == 0 {
		return nil, fmt.Errorf("%w: inode 0 is invalid", ErrCorrupt)
	}
	group := (num - 1) / uint64(fs.inodesPerGroup)
	index := (num - 1) % uint64(fs.inodesPerGroup)
	if group >= uint64(len(fs.groups)) {
		return nil, fmt.Errorf("%w: inode %d's group %d out of range", ErrCorrupt, num, group)
	}
	gd := fs.groups[group]
	tableByteOff := gd.inodeTableBlock*uint64(fs.blockSize) + index*uint64(fs.inodeSize)
	buf, err := readAt(fs.r, int64(tableByteOff), int(fs.inodeSize), fs.size)
	if err != nil {
		return nil, fmt.Errorf("reading inode %d: %w", num, err)
	}

	in := &inode{
		mode:    binary.LittleEndian.Uint16(buf[0:2]),
		sizeLo:  binary.LittleEndian.Uint32(buf[4:8]),
		flags:   binary.LittleEndian.Uint32(buf[32:36]),
		fileACL: binary.LittleEndian.Uint32(buf[104:108]),
		sizeHi:  binary.LittleEndian.Uint32(buf[108:112]),
	}
	copy(in.iBlock[:], buf[40:100])
	return in, nil
}

// extentLeaf is one resolved (logical, physical, length) run of blocks.
type extentLeaf struct {
	logicalBlock  uint32
	physicalBlock uint64
	length        uint32 // in blocks
}

// collectExtents walks an inode's extent tree (inline header in i_block,
// optionally one level of index blocks) and returns every leaf extent in
// logical-block order. Depth > 1 is rejected (ErrUnsupportedLayout) rather
// than guessed at.
func (fs *FS) collectExtents(in *inode) ([]extentLeaf, error) {
	if in.flags&flExtents == 0 {
		return nil, fmt.Errorf("%w: inode does not use extents (indirect blocks unsupported)", ErrUnsupportedLayout)
	}
	header := in.iBlock[:12]
	magic := binary.LittleEndian.Uint16(header[0:2])
	if magic != extMagic {
		return nil, fmt.Errorf("%w: bad extent header magic", ErrCorrupt)
	}
	entries := binary.LittleEndian.Uint16(header[2:4])
	depth := binary.LittleEndian.Uint16(header[6:8])
	if entries > maxExtentsLeaf {
		return nil, fmt.Errorf("%w: inline extent header claims %d entries (max %d)", ErrCorrupt, entries, maxExtentsLeaf)
	}

	body := in.iBlock[12:60]
	if depth == 0 {
		return fs.parseLeafExtents(body, int(entries))
	}
	if depth != 1 {
		return nil, fmt.Errorf("%w: extent tree depth %d not supported", ErrUnsupportedLayout, depth)
	}

	// depth == 1: body holds extent_idx records pointing at leaf blocks.
	var out []extentLeaf
	for i := 0; i < int(entries); i++ {
		rec := body[i*12 : i*12+12]
		leafLo := binary.LittleEndian.Uint32(rec[4:8])
		leafHi := binary.LittleEndian.Uint16(rec[8:10])
		leafBlock := uint64(leafLo) | uint64(leafHi)<<32
		leaves, err := fs.readExtentLeafBlock(leafBlock)
		if err != nil {
			return nil, err
		}
		out = append(out, leaves...)
		if len(out) > maxDirBlocks {
			return nil, fmt.Errorf("%w: too many extents for a file this reader expects to handle", ErrCorrupt)
		}
	}
	return out, nil
}

func (fs *FS) readExtentLeafBlock(block uint64) ([]extentLeaf, error) {
	if err := fs.checkBlockNum(block); err != nil {
		return nil, err
	}
	buf, err := readAt(fs.r, int64(block*uint64(fs.blockSize)), int(fs.blockSize), fs.size)
	if err != nil {
		return nil, fmt.Errorf("reading extent leaf block %d: %w", block, err)
	}
	if len(buf) < 12 {
		return nil, fmt.Errorf("%w: extent leaf block too small", ErrCorrupt)
	}
	magic := binary.LittleEndian.Uint16(buf[0:2])
	if magic != extMagic {
		return nil, fmt.Errorf("%w: bad extent header magic in leaf block", ErrCorrupt)
	}
	entries := binary.LittleEndian.Uint16(buf[2:4])
	depth := binary.LittleEndian.Uint16(buf[6:8])
	if depth != 0 {
		return nil, fmt.Errorf("%w: extent tree depth > 1 not supported", ErrUnsupportedLayout)
	}
	maxEntries := (len(buf) - 12) / 12
	if int(entries) > maxEntries {
		return nil, fmt.Errorf("%w: extent leaf block claims more entries than it can hold", ErrCorrupt)
	}
	return fs.parseLeafExtents(buf[12:], int(entries))
}

func (fs *FS) parseLeafExtents(body []byte, n int) ([]extentLeaf, error) {
	if n*12 > len(body) {
		return nil, fmt.Errorf("%w: extent entries exceed buffer", ErrCorrupt)
	}
	out := make([]extentLeaf, 0, n)
	for i := 0; i < n; i++ {
		rec := body[i*12 : i*12+12]
		logical := binary.LittleEndian.Uint32(rec[0:4])
		rawLen := binary.LittleEndian.Uint16(rec[4:6])
		length := uint32(rawLen)
		if length > 32768 {
			length -= 32768 // uninitialized extent marker; length is still valid data on disk for our read-only purposes
		}
		startHi := binary.LittleEndian.Uint16(rec[6:8])
		startLo := binary.LittleEndian.Uint32(rec[8:12])
		physical := uint64(startLo) | uint64(startHi)<<32
		if length == 0 {
			continue
		}
		out = append(out, extentLeaf{logicalBlock: logical, physicalBlock: physical, length: length})
	}
	return out, nil
}

func (fs *FS) checkBlockNum(block uint64) error {
	if block == 0 || block >= fs.blocksCount {
		return fmt.Errorf("%w: block number %d out of range (max %d)", ErrCorrupt, block, fs.blocksCount)
	}
	return nil
}

// readInodeData reads an inode's full data content, following its extent
// tree. size is capped at maxFileReadBytes — a request for anything larger
// is refused rather than attempted (SECURITY.md section 3: never trust an
// on-disk length field to drive an allocation without a hard ceiling).
func (fs *FS) readInodeData(in *inode) ([]byte, error) {
	size := in.size()
	if size > maxFileReadBytes {
		return nil, fmt.Errorf("%w: file size %d exceeds %d byte cap", ErrCorrupt, size, maxFileReadBytes)
	}
	extents, err := fs.collectExtents(in)
	if err != nil {
		return nil, err
	}
	out := make([]byte, size)
	for _, e := range extents {
		if err := fs.checkBlockNum(e.physicalBlock); err != nil {
			return nil, err
		}
		runLen := uint64(e.length) * uint64(fs.blockSize)
		if e.physicalBlock+uint64(e.length) > fs.blocksCount {
			return nil, fmt.Errorf("%w: extent runs past end of filesystem", ErrCorrupt)
		}
		dstStart := uint64(e.logicalBlock) * uint64(fs.blockSize)
		if dstStart >= size {
			continue // extent entirely past EOF (can happen with preallocation); nothing to copy
		}
		dstEnd := dstStart + runLen
		if dstEnd > size {
			dstEnd = size
			runLen = dstEnd - dstStart
		}
		buf, err := readAt(fs.r, int64(e.physicalBlock*uint64(fs.blockSize)), int(runLen), fs.size)
		if err != nil {
			return nil, fmt.Errorf("reading extent data: %w", err)
		}
		copy(out[dstStart:dstEnd], buf)
	}
	return out, nil
}

// readDirEntries returns the (name -> inode number, file type) map for one
// directory inode, by walking its data blocks as a flat (non-htree) list of
// ext4_dir_entry_2 records.
func (fs *FS) readDirEntries(in *inode) (map[string]dirEnt, error) {
	if !in.isDir() {
		return nil, ErrNotDirectory
	}
	if in.flags&flIndexDir != 0 {
		return nil, fmt.Errorf("%w: htree-indexed directory", ErrUnsupportedLayout)
	}
	extents, err := fs.collectExtents(in)
	if err != nil {
		return nil, err
	}
	if len(extents) > maxDirBlocks {
		return nil, fmt.Errorf("%w: directory has implausibly many extents", ErrCorrupt)
	}

	out := make(map[string]dirEnt)
	for _, e := range extents {
		for b := uint64(0); b < uint64(e.length); b++ {
			block := e.physicalBlock + b
			if err := fs.checkBlockNum(block); err != nil {
				return nil, err
			}
			buf, err := readAt(fs.r, int64(block*uint64(fs.blockSize)), int(fs.blockSize), fs.size)
			if err != nil {
				return nil, fmt.Errorf("reading directory block %d: %w", block, err)
			}
			if err := parseDirBlock(buf, out); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

type dirEnt struct {
	inode    uint64
	fileType uint8
}

func parseDirBlock(buf []byte, out map[string]dirEnt) error {
	pos := 0
	for pos+8 <= len(buf) {
		ino := binary.LittleEndian.Uint32(buf[pos : pos+4])
		recLen := binary.LittleEndian.Uint16(buf[pos+4 : pos+6])
		nameLen := buf[pos+6]
		fileType := buf[pos+7]

		if recLen < 8 {
			return fmt.Errorf("%w: directory entry rec_len %d too small", ErrCorrupt, recLen)
		}
		if pos+int(recLen) > len(buf) {
			return fmt.Errorf("%w: directory entry rec_len runs past block end", ErrCorrupt)
		}
		if nameLen > maxNameLen {
			return fmt.Errorf("%w: directory entry name_len %d exceeds max %d", ErrCorrupt, nameLen, maxNameLen)
		}
		if ino != 0 {
			nameStart := pos + 8
			nameEnd := nameStart + int(nameLen)
			if nameEnd > pos+int(recLen) || nameEnd > len(buf) {
				return fmt.Errorf("%w: directory entry name runs past its record", ErrCorrupt)
			}
			name := string(buf[nameStart:nameEnd])
			if name != "." && name != ".." {
				out[name] = dirEnt{inode: uint64(ino), fileType: fileType}
			}
		}
		pos += int(recLen)
	}
	return nil
}

// ReadFile resolves the absolute, slash-separated path (e.g.
// "/home/ark/.config/duckstation/savestates/SCUS-94424_resume.sav") against
// the filesystem's root directory and returns the named regular file's
// contents.
//
// path is treated as untrusted-shaped input even though callers in this
// codebase only ever pass a compile-time-known path template: every
// component is resolved one directory lookup at a time (no shortcuts, no
// use of the host OS's path functions against the image), so there is no
// way for a crafted path to escape the image the way a host-filesystem
// path-traversal bug would — there is no "outside the image" to escape to.
func (fs *FS) ReadFile(path string) ([]byte, error) {
	cur, err := fs.resolve(path)
	if err != nil {
		return nil, err
	}
	if !cur.isRegular() {
		return nil, ErrNotRegularFile
	}
	return fs.readInodeData(cur)
}

// DirEntry is one entry returned by ReadDir.
type DirEntry struct {
	Name  string
	IsDir bool
}

// ReadDir resolves path (an absolute, slash-separated directory path) and
// returns its immediate children. Used by MAP01.4's DuckStation resume
// scanner to discover which "<serial>_resume.sav" files exist under
// ~/.config/duckstation/savestates/ — the set of serials isn't known ahead
// of time, so the scanner needs to list that one known directory, not just
// read one hardcoded filename.
func (fs *FS) ReadDir(path string) ([]DirEntry, error) {
	cur, err := fs.resolve(path)
	if err != nil {
		return nil, err
	}
	if !cur.isDir() {
		return nil, ErrNotDirectory
	}
	entries, err := fs.readDirEntries(cur)
	if err != nil {
		return nil, err
	}
	out := make([]DirEntry, 0, len(entries))
	for name, ent := range entries {
		out = append(out, DirEntry{Name: name, IsDir: ent.fileType == ftDir})
	}
	return out, nil
}

// resolve walks path from the root directory and returns the inode for its
// final component (which may be a regular file or a directory — callers
// decide which they require). path is treated as untrusted-shaped input;
// see ReadFile's doc comment for why that's defensive-in-depth rather than
// strictly necessary for this codebase's only caller.
func (fs *FS) resolve(path string) (*inode, error) {
	clean := strings.Trim(path, "/")
	var parts []string
	if clean != "" {
		parts = strings.Split(clean, "/")
	}
	if len(parts) > maxPathComponents {
		return nil, fmt.Errorf("%w: path has too many components", ErrCorrupt)
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return nil, fmt.Errorf("%w: invalid path component %q", ErrCorrupt, p)
		}
	}

	cur, err := fs.readInode(rootInode)
	if err != nil {
		return nil, fmt.Errorf("reading root inode: %w", err)
	}
	for i, name := range parts {
		if !cur.isDir() {
			return nil, ErrNotDirectory
		}
		entries, err := fs.readDirEntries(cur)
		if err != nil {
			return nil, err
		}
		ent, ok := entries[name]
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrNotFound, name)
		}
		child, err := fs.readInode(ent.inode)
		if err != nil {
			return nil, err
		}
		isLast := i == len(parts)-1
		if !isLast && !child.isDir() {
			return nil, ErrNotDirectory
		}
		cur = child
	}
	return cur, nil
}
