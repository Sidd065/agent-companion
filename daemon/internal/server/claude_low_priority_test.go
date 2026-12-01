package server

import "testing"

func TestClaudeTUIPromptStateAndLowPriorityClassifier(t *testing.T) {
	if ready, trust := claudeTUIPromptState("Quick safety check: Is this a project you created?\n❯ No, exit\nYes, I trust this folder"); ready || !trust {
		t.Fatalf("expected trustPrompt=true, ready=false; got ready=%v trust=%v", ready, trust)
	}
	if ready, trust := claudeTUIPromptState("❯ Try \"fix lint errors\"\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"); !ready || trust {
		t.Fatalf("expected ready=true, trust=false; got ready=%v trust=%v", ready, trust)
	}
	if ready, trust := claudeTUIPromptState("Loading Claude Code..."); ready || trust {
		t.Fatalf("expected ready=false, trust=false during boot; got ready=%v trust=%v", ready, trust)
	}

	cases := []struct {
		pane string
		want string
	}{
		{"Continuing now at lower priority until your limit resets at 3:00 PM.", "activated"},
		{"Lower-priority mode is back on until your limit resets.", "activated"},
		{"Lower-priority mode is off. New messages wait for your usage limit as usual.", "off"},
		{"Lower-priority mode isn't available right now.", "unavailable"},
		{"You've used this week's lower-priority allowance. Lower-priority mode is offered again after your weekly limit resets.", "exhausted"},
		{"Lower-priority mode is taking a break until 4:10 PM, after waiting too long for spare capacity.", "exhausted"},
		{"● Unknown command: /low-priority", "unknown"},
		{"Normal chat output", ""},
	}
	for _, tc := range cases {
		if got := classifyLowPriorityPane(tc.pane); got != tc.want {
			t.Errorf("classifyLowPriorityPane(%q) = %q, want %q", tc.pane, got, tc.want)
		}
	}
	if !paneHasUnsubmittedLowPriority("───\n❯ /low-priority\n───") {
		t.Fatal("expected paneHasUnsubmittedLowPriority=true")
	}
	if paneHasUnsubmittedLowPriority("● Unknown command: /low-priority\n❯ ") {
		t.Fatal("expected paneHasUnsubmittedLowPriority=false when prompt line is empty")
	}
}
