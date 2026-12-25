package syncengine

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"arksync/internal/pathsafe"
)

// backupTimestampLayout is the timestamp format embedded in every backup
// filename: like RFC3339 but with ":" replaced so the result is a valid
// filename on every target OS (colons are illegal in Windows filenames).
const backupTimestampLayout = "20060102T150405Z0700"

// BackupPathFor returns where backupExisting would copy srcPath to, under
// backupDir, for a run at "when". Exported so callers (tests, and
// eventually internal/conflict/the CLI) can predict or display a backup's
// location without re-deriving the scheme themselves.
//
// The scheme (SECURITY.md section 9's "backup-before-overwrite", concretely
// chosen here): the backup directory tree mirrors srcPath's structure
// relative to root, and the original filename gets a ".<timestamp>.bak"
// suffix. For example, "<EASYROMS>/snes/Game.srm" backed up during a run at
// 2026-10-29T15:30:00Z becomes
// "<backupDir>/snes/Game.srm.20261029T153000Z.bak". Mirroring the relative
// directory structure keeps backups from different platforms/folders from
// colliding on basename alone (two different platforms can both have a
// "Game.srm"); the timestamp means repeated overwrites of the same file,
// within one run or across many runs over time, never clobber an earlier
// backup — every overwrite leaves its own recovery point.
func BackupPathFor(root, backupDir, srcPath string, when time.Time) string {
	rel, err := filepath.Rel(root, srcPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		// srcPath isn't under root for some reason (shouldn't happen for
		// anything this package itself produces) — fall back to a flat
		// backup under backupDir rather than failing outright.
		rel = filepath.Base(srcPath)
	}
	name := filepath.Base(rel) + "." + when.UTC().Format(backupTimestampLayout) + ".bak"
	return filepath.Join(backupDir, filepath.Dir(rel), name)
}

// backupExisting copies whatever currently exists at destPath into e's
// backup directory (SECURITY.md section 9) before destPath is overwritten.
// A destPath that doesn't exist yet (e.g. this is the very first sync of a
// newly-matched save) is not an error — there is nothing to back up, and
// backupPath is returned empty.
func (e *Engine) backupExisting(destPath string) (backupPath string, err error) {
	src, err := os.Open(destPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer src.Close()

	dst := BackupPathFor(e.scan.EASYROMSRoot, e.backupDir, destPath, e.now())
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", fmt.Errorf("creating backup dir: %w", err)
	}

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("creating backup file %s: %w", dst, err)
	}
	defer out.Close()

	if _, err := io.Copy(out, src); err != nil {
		_ = out.Close()
		os.Remove(dst)
		return "", fmt.Errorf("copying backup to %s: %w", dst, err)
	}
	return dst, nil
}

// backupThenRename is the shared tail end of every safe overwrite in this
// package: back up whatever's at destPath (if anything), then atomically
// replace it with tmpPath (which the caller has already written and, for
// anything coming from the network, hash-verified — see performDownload and
// OverwriteLocalFile). destPath and tmpPath must be in the same directory
// for the rename to be atomic (os.CreateTemp(dir, ...) in both callers
// guarantees this).
//
// If backupExisting succeeds but the rename fails, destPath is left exactly
// as it was (os.Rename never partially applies), so the backup it made is
// merely redundant, not a sign of data loss.
func (e *Engine) backupThenRename(destPath, tmpPath string) (backupPath string, err error) {
	backupPath, err = e.backupExisting(destPath)
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return backupPath, err
	}
	return backupPath, nil
}

// OverwriteLocalFile safely replaces destPath's content with content,
// applying this package's full backup-before-overwrite + safe-overwrite
// pattern (SECURITY.md sections 4 and 9). It is exported so internal/
// conflict (RES01) can apply a user's conflict resolution (e.g.
// "keep remote") through the exact same path Execute uses for an ordinary
// download — per the RES01.4 ruling recorded in docs-work/TODO-CONTEXT.md,
// the backup mechanism lives in this package (not internal/conflict)
// specifically so every overwrite goes through one implementation,
// regardless of which decision caused it.
//
// content is written to a temp file in destPath's own directory first and
// only renamed into place after the write succeeds, so a crash or
// cancellation between those two steps leaves either the untouched original
// file or nothing — never a half-written destPath (the same pattern
// Execute's own performDownload uses for MOT01.5's cancellation safety).
// Callers that need content-integrity verification (e.g. a hash check
// against an expected content_hash) must do it themselves before calling
// this — OverwriteLocalFile applies content as given, it does not
// re-verify it.
//
// root bounds where destPath is allowed to be (SECURITY.md section 4): a
// destPath outside root is rejected, not sanitized.
func (e *Engine) OverwriteLocalFile(root, destPath string, content []byte) (backupPath string, err error) {
	if err := pathsafe.WithinRoot(root, destPath); err != nil {
		return "", err
	}

	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, ".arksync-tmp-*")
	if err != nil {
		return "", fmt.Errorf("creating temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(content); err != nil {
		return "", fmt.Errorf("writing temp file %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("closing temp file %s: %w", tmpPath, err)
	}

	backupPath, err = e.backupThenRename(destPath, tmpPath)
	if err != nil {
		return backupPath, fmt.Errorf("replacing %s: %w", destPath, err)
	}
	cleanup = false // ownership transferred to destPath via rename
	return backupPath, nil
}
