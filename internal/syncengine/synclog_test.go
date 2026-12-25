package syncengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"arksync/internal/model"
)

func TestWriteSessionLog_PlannedKindNoSummary(t *testing.T) {
	root := t.TempDir()
	fixedNow := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	eng := newTestEngineNoServer(t, root)
	eng.now = func() time.Time { return fixedNow }

	plan := &model.SyncPlan{
		Device: model.Device{ID: "d1"},
		Actions: []model.SyncAction{
			{Decision: model.DecisionUpload, Game: "A", Platform: "gba", RomID: 1, Status: model.ActionPending},
		},
	}
	path, err := eng.writeSessionLog(plan, "planned", nil)
	if err != nil {
		t.Fatalf("writeSessionLog: %v", err)
	}
	data, rerr := os.ReadFile(path)
	if rerr != nil {
		t.Fatalf("reading log file: %v", rerr)
	}
	var log SessionLog
	if err := json.Unmarshal(data, &log); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if log.Kind != "planned" || log.Summary != nil {
		t.Errorf("log = %+v, want Kind=planned, Summary=nil", log)
	}
	if len(log.Actions) != 1 || log.Actions[0].Game != "A" {
		t.Errorf("log.Actions = %+v", log.Actions)
	}
}

func TestWriteSessionLog_ExecutedKindWithSummary(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)

	plan := &model.SyncPlan{Device: model.Device{ID: "d1"}, Actions: []model.SyncAction{{Decision: model.DecisionNoOp}}}
	summary := &ExecuteResult{Succeeded: 1}
	path, err := eng.writeSessionLog(plan, "executed", summary)
	if err != nil {
		t.Fatalf("writeSessionLog: %v", err)
	}
	data, rerr := os.ReadFile(path)
	if rerr != nil {
		t.Fatalf("reading log file: %v", rerr)
	}
	var log SessionLog
	if err := json.Unmarshal(data, &log); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if log.Kind != "executed" || log.Summary == nil || log.Summary.Succeeded != 1 {
		t.Errorf("log = %+v, want Kind=executed with the summary preserved", log)
	}
}

func TestWriteSessionLog_MkdirAllFailsWhenLogDirParentIsAFile(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)

	blocker := filepath.Join(t.TempDir(), "blocker")
	writeFile(t, blocker, []byte("not a directory"))
	eng.logDir = filepath.Join(blocker, "sync-log")

	_, err := eng.writeSessionLog(&model.SyncPlan{}, "planned", nil)
	if err == nil {
		t.Fatal("expected an error creating the log dir")
	}
}

func TestWriteSessionLog_WriteFileFailsWhenLogDirUnwritable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits don't block writes")
	}
	root := t.TempDir()
	eng := newTestEngineNoServer(t, root)

	logDir := t.TempDir()
	eng.logDir = logDir
	if err := os.Chmod(logDir, 0o500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	defer os.Chmod(logDir, 0o755)

	_, err := eng.writeSessionLog(&model.SyncPlan{}, "planned", nil)
	if err == nil {
		t.Fatal("expected an error writing the log file to a read-only directory")
	}
}
