package scheduler

import (
	"os"
	"path/filepath"
	"testing"
)

// A run the daemon was starting when it stopped is "running" in the saved
// file for good: on the next start it reads as interrupted, and the task is
// started again when it is next due.
func TestOpen_ARunCutOffByARestart_IsNotRunningForGood(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schedules.json")
	saved := `{"tasks":[{"id":"sched-1","name":"Nightly","enabled":true,"kind":"interval","intervalSec":60,"cwd":"/tmp","agent":"claude","prompt":"go","nextRunAt":1,"lastStatus":"running"}],
"runs":[{"id":"run-1","taskId":"sched-1","taskName":"Nightly","status":"running","startedAt":1}]}`
	if err := os.WriteFile(path, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := Open(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	tasks, runs := e.List()
	if len(tasks) != 1 || tasks[0].LastStatus == "running" || tasks[0].LastError == "" {
		t.Fatalf("task after restart: %+v", tasks)
	}
	if len(runs) != 1 || runs[0].Status == "running" || runs[0].FinishedAt == 0 {
		t.Fatalf("run after restart: %+v", runs)
	}
}
