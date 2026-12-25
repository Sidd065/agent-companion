package core

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"agentc/internal/checkpoints"
)

// Summary.LastCheckpoint must keep totals/refs for the sidebar while omitting
// the potentially huge Files slice (which remains on Detail.Checkpoints).
func TestSummaryOmitsLastCheckpointFiles(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(Config{
		StateDir:  filepath.Join(dir, "state"),
		ConfigDir: filepath.Join(dir, "config"),
		HomeDir:   dir,
	}, NewHub())
	t.Cleanup(mgr.Shutdown)

	s := newSession(mgr, SessionMeta{
		ID:    "cp-summary-test",
		Agent: "claude",
		Cwd:   dir,
		Title: "Checkpoint test",
		Checkpoints: []checkpoints.TurnCheckpoint{
			{
				TurnIndex: 1,
				PreRef:    "refs/agentc/checkpoints/cp-summary-test/t1-pre",
				PostRef:   "refs/agentc/checkpoints/cp-summary-test/t1-post",
				TotalAdd:  120,
				TotalDel:  45,
				Files: []checkpoints.FileStat{
					{Path: "internal/big/one.go", Status: "modified", Additions: 100, Deletions: 40},
					{Path: "internal/big/two.go", Status: "added", Additions: 20, Deletions: 5},
				},
			},
		},
	})

	sum := s.Summary()
	if sum.LastCheckpoint == nil {
		t.Fatal("Summary().LastCheckpoint is nil")
	}
	if sum.LastCheckpoint.TotalAdd != 120 || sum.LastCheckpoint.TotalDel != 45 || sum.LastCheckpoint.TurnIndex != 1 {
		t.Fatalf("unexpected Summary.LastCheckpoint totals: %+v", sum.LastCheckpoint)
	}
	if len(sum.LastCheckpoint.Files) != 0 {
		t.Fatalf("Summary.LastCheckpoint.Files should be omitted, got %d files", len(sum.LastCheckpoint.Files))
	}
	b, err := json.Marshal(sum)
	if err != nil {
		t.Fatalf("marshal summary: %v", err)
	}
	if strings.Contains(string(b), "internal/big/one.go") {
		t.Fatalf("marshaled summary still contains checkpoint file paths: %s", string(b))
	}

	s.mu.Lock()
	det := s.detailLocked()
	s.mu.Unlock()
	if len(det.Checkpoints) != 1 || len(det.Checkpoints[0].Files) != 2 {
		t.Fatalf("Detail().Checkpoints should keep full Files slice, got %+v", det.Checkpoints)
	}
}
