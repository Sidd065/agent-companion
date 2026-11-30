package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestGlobalSearchUTF8CaseExpansionNoPanic(t *testing.T) {
	root := nonTmpTestDir(t, "global-search-utf8")
	mgr := NewManager(Config{
		StateDir:  root,
		ConfigDir: root,
		HomeDir:   root,
	}, NewHub())
	defer mgr.Shutdown()

	cases := []struct {
		sid    string
		text   string
		query  string
		needle string
	}{
		{
			sid:    "sess-expand-2b-to-3b",
			text:   strings.Repeat("\u023a", 100) + " PANICNEEDLE " + strings.Repeat("\u023a", 40),
			query:  "panicneedle",
			needle: "panicneedle",
		},
		{
			sid:    "sess-turkish-dotted-i",
			text:   strings.Repeat("\u0130", 100) + " TURKISHNEEDLE " + strings.Repeat("\u0130", 40),
			query:  "turkishneedle",
			needle: "turkishneedle",
		},
		{
			sid:    "sess-emoji-cjk",
			text:   strings.Repeat("\U0001F680\u65E5\u672C\u8A9E", 25) + " UTF8TARGET " + strings.Repeat("\U0001F525\u4E2D\u6587", 25),
			query:  "utf8target",
			needle: "utf8target",
		},
	}

	for i, tc := range cases {
		s := newSession(mgr, SessionMeta{
			ID:        tc.sid,
			Agent:     "codex",
			Cwd:       root,
			Title:     "UTF8 Search Session",
			UpdatedAt: int64(1700000000 + i),
		})
		s.tr.LoadItems([]*Item{
			{ID: "m1", Kind: "user", Text: tc.text, Ts: int64(1700000000 + i)},
		}, 1)
		mgr.mu.Lock()
		mgr.sessions[tc.sid] = s
		mgr.mu.Unlock()
	}

	for _, tc := range cases {
		hits := mgr.GlobalSearch(context.Background(), tc.query, "", 20)
		if len(hits) != 1 {
			t.Fatalf("query %q: expected 1 hit, got %d (%+v)", tc.query, len(hits), hits)
		}
		hit := hits[0]
		if hit.SessionID != tc.sid {
			t.Fatalf("query %q: expected session %s, got %s", tc.query, tc.sid, hit.SessionID)
		}
		if !utf8.ValidString(hit.Snippet) {
			t.Fatalf("query %q: snippet is invalid UTF-8: %q", tc.query, hit.Snippet)
		}
		if strings.ContainsRune(hit.Snippet, utf8.RuneError) {
			t.Fatalf("query %q: snippet contains U+FFFD corruption: %q", tc.query, hit.Snippet)
		}
		if !strings.Contains(strings.ToLower(hit.Snippet), tc.needle) {
			t.Fatalf("query %q: snippet %q missing matched needle %q", tc.query, hit.Snippet, tc.needle)
		}
	}
}

func TestGlobalSearchQuotedPhraseAndDottedIFolding(t *testing.T) {
	root := nonTmpTestDir(t, "global-search-phrases")
	mgr := NewManager(Config{StateDir: root, ConfigDir: root, HomeDir: root}, NewHub())
	defer mgr.Shutdown()

	s1 := newSession(mgr, SessionMeta{ID: "s-phrase-match", Agent: "agy", Cwd: root, Title: "Cloudflare static tunnel setup", UpdatedAt: 100})
	s1.tr.LoadItems([]*Item{{ID: "1", Kind: "user", Text: "Configure static tunnel on jdlf.cc for İSTANBUL gateway", Ts: 100}}, 1)

	s2 := newSession(mgr, SessionMeta{ID: "s-phrase-split", Agent: "agy", Cwd: root, Title: "Other session", UpdatedAt: 90})
	s2.tr.LoadItems([]*Item{{ID: "1", Kind: "user", Text: "Configure a dynamic tunnel and later a static IP", Ts: 90}}, 1)

	mgr.mu.Lock()
	mgr.sessions[s1.meta.ID] = s1
	mgr.sessions[s2.meta.ID] = s2
	mgr.mu.Unlock()

	// Exact quoted phrase `"static tunnel"` matches s1, NOT s2.
	hits := mgr.GlobalSearch(context.Background(), `"static tunnel"`, "", 20)
	for _, h := range hits {
		if h.SessionID == "s-phrase-split" {
			t.Fatalf("quoted phrase matched split tokens in s2: %+v", hits)
		}
	}
	if len(hits) == 0 || hits[0].SessionID != "s-phrase-match" {
		t.Fatalf("quoted phrase missed s1: %+v", hits)
	}

	// ASCII "istanbul" matches "İSTANBUL" cleanly via dotted-İ folding.
	hitsI := mgr.GlobalSearch(context.Background(), "istanbul", "", 20)
	if len(hitsI) != 1 || hitsI[0].SessionID != "s-phrase-match" || !utf8.ValidString(hitsI[0].Snippet) {
		t.Fatalf("dotted-İ query 'istanbul' failed: %+v", hitsI)
	}
}

func TestGlobalSearchAllTextAndDiskHistories(t *testing.T) {
	root := nonTmpTestDir(t, "global-search-fulltext")
	agyData := filepath.Join(root, ".gemini", "antigravity-cli")
	claudeProj := filepath.Join(root, ".claude", "projects", "-workspace-demo")
	codexSessDir := filepath.Join(root, ".codex", "sessions", "2026", "11", "30")
	for _, d := range []string{
		filepath.Join(agyData, "conversations"),
		filepath.Join(agyData, "cache"),
		filepath.Join(agyData, "brain", "agy-hist-001", ".system_generated", "logs"),
		claudeProj,
		codexSessDir,
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Unopened agy history session on disk (with metadata cache + conversations/*.db + brain transcript.jsonl).
	if err := os.WriteFile(filepath.Join(agyData, "conversations", "agy-hist-001.db"), []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	metaCache := `{"conversations":{"agy-hist-001":{"summary":{"Title":"Unopened Agy Investigation","NumSteps":4,"UpdatedAt":"2026-11-30T04:00:00Z","WorkspaceURIs":["file:///home/demo/repo"]}}}}`
	if err := os.WriteFile(filepath.Join(agyData, "cache", "conversation_metadata.json"), []byte(metaCache), 0o600); err != nil {
		t.Fatal(err)
	}
	agyTr := strings.Join([]string{
		`{"type":"SYSTEM_MESSAGE","created_at":"2026-11-30T04:00:00Z","content":"<SYSTEM_MESSAGE>SYSTEMNOISETOKEN reminder</SYSTEM_MESSAGE>"}`,
		`{"type":"USER_INPUT","created_at":"2026-11-30T04:01:00Z","content":"<USER_REQUEST>\nCheck the hyperdrive calibrator token AGY_DISK_SECRET_77\n</USER_REQUEST>\n<ADDITIONAL_METADATA>ignored</ADDITIONAL_METADATA>"}`,
		`{"type":"PLANNER_RESPONSE","created_at":"2026-11-30T04:02:00Z","content":"Found flux capacitor in agy disk reply."}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(agyData, "brain", "agy-hist-001", ".system_generated", "logs", "transcript.jsonl"), []byte(agyTr), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Unopened Claude Code history session on disk.
	claudeID := "11111111-2222-3333-4444-555555555555"
	claudeTr := strings.Join([]string{
		`{"type":"user","timestamp":"2026-11-30T03:00:00Z","cwd":"/home/demo/claude-proj","sessionId":"` + claudeID + `","message":{"role":"user","content":"Debug postgres deadlock"}}`,
		`{"type":"assistant","timestamp":"2026-11-30T03:01:00Z","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Inspecting CLAUDE_THINKING_MARKER_88"},{"type":"tool_use","name":"Bash","input":{"command":"grep CLAUDE_TOOL_NEEDLE_99 main.go"}},{"type":"text","text":"Resolved lock inversion."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(claudeProj, claudeID+".jsonl"), []byte(claudeTr), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Unopened Codex rollout session on disk.
	codexID := "019a0000-1111-7222-8333-444444444444"
	codexTr := strings.Join([]string{
		`{"type":"session_meta","timestamp":"2026-11-30T02:00:00Z","payload":{"id":"` + codexID + `","cwd":"/home/demo/codex-proj","timestamp":"2026-11-30T02:00:00Z"}}`,
		`{"type":"event_msg","timestamp":"2026-11-30T02:01:00Z","payload":{"type":"user_message","message":"Optimize shader pipeline"}}`,
		`{"type":"response_item","timestamp":"2026-11-30T02:02:00Z","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Updated CODEX_SHADER_KEY_55 in renderer."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(codexSessDir, "rollout-2026-11-30T02-00-00-"+codexID+".jsonl"), []byte(codexTr), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(Config{
		StateDir:   filepath.Join(root, "state"),
		ConfigDir:  filepath.Join(root, "config"),
		HomeDir:    root,
		AgyDataDir: agyData,
	}, NewHub())
	defer mgr.Shutdown()

	// 4. In-memory session with tool output, thinking, and aside text (title does NOT contain needles).
	sMem := newSession(mgr, SessionMeta{
		ID:        "mem-rich-001",
		Agent:     "agy",
		Cwd:       "/home/demo/mem",
		Title:     "Generic Refactor",
		UpdatedAt: 1796000000000,
		Asides: []Aside{
			{ID: "q1", Question: "Where is ASIDE_QUESTION_44?", Answer: "In ASIDE_ANSWER_45.", State: "done", Ts: 1796000000001},
		},
	})
	toolOut, _ := json.Marshal(map[string]any{"output": "panic: MEM_TOOL_OUTPUT_33 at line 42"})
	sMem.tr.LoadItems([]*Item{
		{ID: "1", Kind: "user", Text: "Start alpha phase", Ts: 1796000000010},
		{ID: "2", Kind: "thought", Text: "Analyzing MEM_THOUGHT_22 carefully", Ts: 1796000000020},
		{ID: "3", Kind: "tool", Ts: 1796000000030, Tool: &Tool{CallID: "c1", Name: "Bash", Title: "go test", Output: toolOut}},
		{ID: "4", Kind: "agent", Text: "Finished omega deployment", Ts: 1796000000040},
	}, 4)
	mgr.mu.Lock()
	mgr.sessions[sMem.meta.ID] = sMem
	mgr.mu.Unlock()

	ctx := context.Background()

	assertHit := func(q, wantSID, wantSubstr string) {
		t.Helper()
		hits := mgr.GlobalSearch(ctx, q, "", 20)
		for _, h := range hits {
			if h.SessionID == wantSID {
				if wantSubstr != "" && !strings.Contains(strings.ToLower(h.Snippet), strings.ToLower(wantSubstr)) {
					t.Fatalf("query %q matched %s but snippet %q missing %q", q, wantSID, h.Snippet, wantSubstr)
				}
				return
			}
		}
		t.Fatalf("query %q: expected hit for session %s, got %+v", q, wantSID, hits)
	}

	// Verify all text kinds in memory:
	assertHit("MEM_THOUGHT_22", "mem-rich-001", "MEM_THOUGHT_22")
	assertHit("MEM_TOOL_OUTPUT_33", "mem-rich-001", "MEM_TOOL_OUTPUT_33")
	assertHit("ASIDE_ANSWER_45", "mem-rich-001", "ASIDE_ANSWER_45")
	// Cross-message multi-token match ("alpha" in turn 1, "omega" in turn 4):
	assertHit("alpha omega", "mem-rich-001", "")

	// Verify unopened on-disk histories across all 3 agents:
	assertHit("AGY_DISK_SECRET_77", "agy-hist-001", "AGY_DISK_SECRET_77")
	// Verify <USER_REQUEST> wrapper was stripped from snippet:
	agyHits := mgr.GlobalSearch(ctx, "AGY_DISK_SECRET_77", "", 20)
	if strings.Contains(agyHits[0].Snippet, "<USER_REQUEST>") {
		t.Fatalf("expected <USER_REQUEST> stripped from snippet, got %q", agyHits[0].Snippet)
	}
	// Verify SYSTEM_MESSAGE noise is NOT matched:
	if noise := mgr.GlobalSearch(ctx, "SYSTEMNOISETOKEN", "", 20); len(noise) != 0 {
		t.Fatalf("expected SYSTEM_MESSAGE noise ignored, got %+v", noise)
	}

	assertHit("CLAUDE_THINKING_MARKER_88", claudeID, "CLAUDE_THINKING_MARKER_88")
	assertHit("CLAUDE_TOOL_NEEDLE_99", claudeID, "CLAUDE_TOOL_NEEDLE_99")
	assertHit("CODEX_SHADER_KEY_55", codexID, "CODEX_SHADER_KEY_55")
}
