package conflict

import (
	"strings"
	"testing"

	"arksync/internal/model"
)

func TestDescribeBackup(t *testing.T) {
	action := &model.SyncAction{Game: "Super Metroid"}
	if got := DescribeBackup(action, ""); got != "" {
		t.Errorf("expected empty string when backupPath is empty, got %q", got)
	}
	got := DescribeBackup(action, "/data/backups/snes/Super Metroid.srm.bak")
	if got == "" {
		t.Fatal("expected a non-empty message")
	}
	if !strings.Contains(got, "Super Metroid") || !strings.Contains(got, "/data/backups/snes/Super Metroid.srm.bak") {
		t.Errorf("message missing game or path: %q", got)
	}
}

func TestDescribeBackup_NilAction(t *testing.T) {
	got := DescribeBackup(nil, "/data/backups/snes/Super Metroid.srm.bak")
	if got == "" {
		t.Fatal("expected a non-empty message even with a nil action")
	}
}
