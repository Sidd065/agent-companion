package core

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agentc/internal/codex"
	"agentc/internal/providers"
)

func TestManagerOpenRouterMaxOutputTokensPrecedenceAndLiveReload(t *testing.T) {
	t.Setenv("CODEX_OPENROUTER_MAX_OUTPUT_TOKENS", "12000")

	var mu sync.Mutex
	var seen []int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		mu.Lock()
		seen = append(seen, int(m["max_output_tokens"].(float64)))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"resp_ok","output":[]}`))
	}))
	defer upstream.Close()

	dir := t.TempDir()
	mgr := NewManager(Config{
		OpenRouterAPIKey:  "sk-or-test-core",
		OpenRouterBaseURL: upstream.URL,
		StateDir:          filepath.Join(dir, "state"),
		ConfigDir:         filepath.Join(dir, "config"),
		HomeDir:           dir,
	}, NewHub())
	defer mgr.Shutdown()

	post := func(br *codex.Bridge) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, br.BaseURL()+"/responses", strings.NewReader(`{"model":"google/gemini-4-neon","input":[]}`))
		req.Header.Set("Authorization", "Bearer "+br.BridgeToken())
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
	}

	br, err := mgr.CodexBridge()
	if err != nil {
		t.Fatal(err)
	}
	// 1. No config/provider override -> falls back to process env (12000).
	if got := mgr.OpenRouterMaxOutputTokens(); got != 0 {
		t.Fatalf("expected 0 override, got %d", got)
	}
	post(br)

	// 2. Setting CODEX_OPENROUTER_MAX_OUTPUT_TOKENS in providers.json["codex"].Env overrides process env live.
	if _, err := mgr.Providers.Upsert(providers.ProviderConfig{
		ID:      "codex",
		Driver:  "codex",
		Enabled: true,
		Builtin: true,
		Env: map[string]string{
			"CODEX_OPENROUTER_MAX_OUTPUT_TOKENS": "131072",
		},
	}); err != nil {
		t.Fatal(err)
	}
	mgr.OnProviderUpdated("codex")
	if got := mgr.OpenRouterMaxOutputTokens(); got != 131072 {
		t.Fatalf("expected 131072 from providers.json, got %d", got)
	}
	post(br)

	// 3. Clearing providers.json override falls back to config OpenRouterMaxOutputTokens.
	mgr.cfg.OpenRouterMaxOutputTokens = 32768
	if _, err := mgr.Providers.Upsert(providers.ProviderConfig{
		ID:      "codex",
		Driver:  "codex",
		Enabled: true,
		Builtin: true,
		Env:     map[string]string{},
	}); err != nil {
		t.Fatal(err)
	}
	mgr.OnProviderUpdated("codex")
	if got := mgr.OpenRouterMaxOutputTokens(); got != 32768 {
		t.Fatalf("expected 32768 from cfg.OpenRouterMaxOutputTokens, got %d", got)
	}
	post(br)

	// 4. Clearing config override falls back to process env (12000), then default (65536).
	mgr.cfg.OpenRouterMaxOutputTokens = 0
	mgr.OnProviderUpdated("codex")
	post(br)
	t.Setenv("CODEX_OPENROUTER_MAX_OUTPUT_TOKENS", "")
	post(br)

	mu.Lock()
	got := append([]int(nil), seen...)
	mu.Unlock()
	want := []int{12000, 131072, 32768, 12000, codex.DefaultMaxOutputTokens}
	if len(got) != len(want) {
		t.Fatalf("seen=%v, want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("seen=%v, want=%v", got, want)
		}
	}
}
