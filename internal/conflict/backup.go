package conflict

import (
	"fmt"

	"arksync/internal/i18n"
	"arksync/internal/model"
)

// RES01.4 ("surface the backup to the user, don't implement it").
//
// Originally (2026-10-29) internal/syncengine.Execute only recorded a
// backup path in its on-disk session-log JSON, with no way to read it back
// through its Go API — this package had to reverse-parse that log file by
// (RomID, Slot) to recover it. That gap was closed the same day by adding
// model.SyncAction.BackupPath, populated directly by Execute, so a resolved
// and executed action's backup path (if any) is just a field read now. See
// docs-work/DOC-MOT01.md and docs-work/DOC-RES01.md section 5 for the full
// history; this file only contains the user-facing formatting helper now.

// DescribeBackup renders the RES01.4 user-facing confirmation that a
// previous local file was saved off before a conflict resolution overwrote
// it. Pass action.BackupPath (populated by internal/syncengine.Execute)
// after Execute returns, for an action resolved via ResolutionKeepRemote
// (the only resolution whose execution can overwrite — and therefore back
// up — a local file). Returns "" (nothing to print) if backupPath is
// empty, which is the normal case for a ResolutionKeepLocal/ResolutionSkip
// action, or a ResolutionKeepRemote action where no local file existed yet
// to back up.
func DescribeBackup(action *model.SyncAction, backupPath string) string {
	if backupPath == "" {
		return ""
	}
	game := ""
	if action != nil {
		game = action.Game
	}
	return fmt.Sprintf(i18n.T().ConflictBackupSavedFmt, game, backupPath)
}
