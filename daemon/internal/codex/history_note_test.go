package codex

import (
	"encoding/json"
	"testing"
)

// After a restart agentc tells the agent what was cut off, in a text ahead of
// the user's next message. Rebuilding the conversation from Codex's records
// must show what the user wrote, not that text.
func TestNoteFromAgentcIsNotReplayedAsTheUsersMessage(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"id": "item-1", "type": "userMessage", "startedAtMs": 1,
		"content": []map[string]any{
			{"type": "text", "text": "<agentc-note>\nA note from agentc, the app this session runs in.\n</agentc-note>"},
			{"type": "text", "text": "carry on"},
		},
	})
	var users []string
	replayOneThreadItem(raw, "/work", func(u map[string]any) {
		if u["sessionUpdate"] == "user_message_chunk" {
			users = append(users, u["content"].(map[string]any)["text"].(string))
		}
	})
	if len(users) != 1 || users[0] != "carry on" {
		t.Fatalf("user messages = %q", users)
	}
}
