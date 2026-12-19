package claude

import (
	"fmt"
	"testing"
)

// In a long session the oldest finished tasks make room, not the newest.
func TestTasksLocked_DropsTheOldestFinishedFirst(t *testing.T) {
	a := &Agent{tasks: map[string]*Task{}}
	for i := 0; i < 70; i++ {
		id := fmt.Sprintf("t%02d", i)
		st := "completed"
		if i == 3 {
			st = "running" // an old task still running stays
		}
		a.tasks[id] = &Task{ID: id, Status: st}
		a.order = append(a.order, id)
	}
	got := a.tasksLocked()
	if len(got) != 60 {
		t.Fatalf("%d tasks, want 60", len(got))
	}
	ids := map[string]bool{}
	for _, tk := range got {
		ids[tk.ID] = true
	}
	if !ids["t69"] || !ids["t03"] || ids["t00"] {
		t.Fatalf("kept %v: want the newest and the running one, not the oldest finished", got)
	}
	if got[len(got)-1].ID != "t69" {
		t.Fatalf("order changed: last is %s", got[len(got)-1].ID)
	}
}
