package codex

import (
	"encoding/json"
	"testing"
)

// A command of a turn that has ended is not shown running for good after a
// reload when Codex never wrote that it finished.
func TestReplay_StepsOfAnEndedTurn_DoNotStayRunning(t *testing.T) {
	item, _ := json.Marshal(map[string]any{"id": "c1", "type": "commandExecution", "command": "sleep 100", "status": "inProgress"})
	thr := &Thread{Turns: []Turn{
		{ID: "t1", Status: "interrupted", Items: []json.RawMessage{item}},
		{ID: "t2", Status: "inProgress", Items: []json.RawMessage{item}},
	}}
	var statuses []any
	ReplayThreadUpdates(thr, "/tmp", func(u map[string]any) {
		if u["sessionUpdate"] == "tool_call" {
			statuses = append(statuses, u["status"])
		}
	})
	if len(statuses) != 2 {
		t.Fatalf("%d tool rows, want 2", len(statuses))
	}
	if statuses[0] != "failed" {
		t.Fatalf("ended turn's step: %v, want failed", statuses[0])
	}
	if statuses[1] != "in_progress" {
		t.Fatalf("running turn's step: %v, want in_progress", statuses[1])
	}
}
