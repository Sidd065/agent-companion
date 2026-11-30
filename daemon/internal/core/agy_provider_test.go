package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentc/internal/acp"
	"agentc/internal/providers"
)

func writeFakeAgyBinary(t *testing.T, dir string) string {
	t.Helper()
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "agy 0.99.0-test"
  exit 0
fi
if [ "$1" = "models" ]; then
  if [ "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE" = "1" ]; then
    echo "unexpected AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1" >&2
    exit 2
  fi
  if [ -z "$GEMINI_API_KEY" ]; then
    echo 'modelProvider is set to "gemini" in settings.json, but the GEMINI_API_KEY environment variable is not set.' >&2
    exit 1
  fi
  echo "Fetching available models..."
  printf "gemini-4-neon-xhigh\tGemini 4 Neon (XHigh)\n"
  printf "gemini-4-neon-high\tGemini 4 Neon (High)\n"
  printf "gemini-3.8-flash-high\tGemini 3.8 Flash (High)\n"
  exit 0
fi
exit 0
`
	p := filepath.Join(dir, "fake-agy")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAgyGeminiProviderModelsAndHealth(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GEMINI_API_KEY_FILE", "")
	t.Setenv("GOOGLE_GEMINI_BASE_URL", "")

	root := nonTmpTestDir(t, "agy-gemini-provider")
	agyData := filepath.Join(root, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(agyData, 0o700); err != nil {
		t.Fatal(err)
	}
	// Put an OAuth token file too to verify BuildEnv does NOT force file token storage in gemini mode.
	if err := os.WriteFile(filepath.Join(agyData, "antigravity-oauth-token"), []byte(`{"token":"old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyData, "settings.json"), []byte(`{"modelProvider":"gemini","model":"Gemini 4 Neon (XHigh)"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeAgy := writeFakeAgyBinary(t, root)

	mgr := NewManager(Config{
		AgyPath:    fakeAgy,
		StateDir:   filepath.Join(root, "state"),
		ConfigDir:  filepath.Join(root, "config"),
		HomeDir:    root,
		AgyDataDir: agyData,
	}, NewHub())
	defer mgr.Shutdown()

	ctx := context.Background()

	// 1. Before configuring GEMINI_API_KEY: ProviderModels and CheckHealth report missing key clearly.
	resMissing, err := mgr.ProviderModels(ctx, "agy", true)
	if err != nil {
		t.Fatalf("ProviderModels(agy) error: %v", err)
	}
	if resMissing.ModelProvider != "gemini" {
		t.Fatalf("expected modelProvider=gemini, got %q", resMissing.ModelProvider)
	}
	if resMissing.GeminiAPIKeyConfigured || resMissing.NativeAuthConfigured {
		t.Fatalf("expected unconfigured auth before key is set, got %+v", resMissing)
	}
	if !strings.Contains(resMissing.AuthError, "GEMINI_API_KEY") {
		t.Fatalf("expected actionable GEMINI_API_KEY authError, got %q", resMissing.AuthError)
	}
	hMissing := providers.CheckHealth(ctx, "agy", "agy", fakeAgy, mgr.ProviderHealthEnv("agy"))
	if hMissing.AuthStatus != "unauthenticated" || !strings.Contains(hMissing.Message, "GEMINI_API_KEY") {
		t.Fatalf("expected unauthenticated health with GEMINI_API_KEY hint, got %+v", hMissing)
	}

	// 2. Store GEMINI_API_KEY and GOOGLE_GEMINI_BASE_URL via providers.json ("agy").
	_, err = mgr.Providers.Upsert(providers.ProviderConfig{
		ID:      "agy",
		Name:    "Antigravity (agy)",
		Driver:  "agy",
		Enabled: true,
		Builtin: true,
		Env: map[string]string{
			"GEMINI_API_KEY":         "AIzaTestKey12345",
			"GOOGLE_GEMINI_BASE_URL": "https://gemini-proxy.example.com",
		},
	})
	if err != nil {
		t.Fatalf("upsert agy provider: %v", err)
	}
	mgr.OnProviderUpdated("agy")

	if !mgr.GeminiAPIKeyConfigured() || mgr.GeminiAPIKey() != "AIzaTestKey12345" {
		t.Fatalf("expected GeminiAPIKey resolved from providers.json")
	}
	if mgr.GeminiBaseURL() != "https://gemini-proxy.example.com" {
		t.Fatalf("expected GeminiBaseURL resolved, got %q", mgr.GeminiBaseURL())
	}

	// Verify AgyProcessEnv contains both vars.
	env := mgr.AgyProcessEnv()
	hasKey, hasBase := false, false
	for _, kv := range env {
		if kv == "GEMINI_API_KEY=AIzaTestKey12345" {
			hasKey = true
		}
		if kv == "GOOGLE_GEMINI_BASE_URL=https://gemini-proxy.example.com" {
			hasBase = true
		}
	}
	if !hasKey || !hasBase {
		t.Fatalf("AgyProcessEnv missing expected Gemini vars: hasKey=%v hasBase=%v", hasKey, hasBase)
	}

	// 3. ProviderModels(agy) now returns live models & maps default display name to modelId.
	resOK, err := mgr.ProviderModels(ctx, "agy", true)
	if err != nil {
		t.Fatalf("ProviderModels(agy) after key: %v", err)
	}
	if !resOK.GeminiAPIKeyConfigured || !resOK.NativeAuthConfigured || resOK.AuthError != "" {
		t.Fatalf("expected healthy agy gemini catalog, got %+v", resOK)
	}
	if len(resOK.Models) != 3 {
		t.Fatalf("expected 3 models from fake agy, got %d (%+v)", len(resOK.Models), resOK.Models)
	}
	if resOK.DefaultModelID != "gemini-4-neon-xhigh" {
		t.Fatalf("expected display default mapped to gemini-4-neon-xhigh, got %q", resOK.DefaultModelID)
	}
	if resOK.Models[0].Provider != "gemini" {
		t.Fatalf("expected provider tag gemini, got %q", resOK.Models[0].Provider)
	}

	// 4. Health check now succeeds with Gemini API key status.
	hOK := providers.CheckHealth(ctx, "agy", "agy", fakeAgy, mgr.ProviderHealthEnv("agy"))
	if !hOK.Available || hOK.AuthStatus != "ok" || !strings.Contains(hOK.Message, "Gemini API key") {
		t.Fatalf("expected healthy Gemini status, got %+v", hOK)
	}
}

func TestProviderModelsClaudePrePromptAndObservedMerge(t *testing.T) {
	root := nonTmpTestDir(t, "claude-provider-models")
	mgr := NewManager(Config{
		StateDir:  filepath.Join(root, "state"),
		ConfigDir: filepath.Join(root, "config"),
		HomeDir:   root,
	}, NewHub())
	defer mgr.Shutdown()

	ctx := context.Background()
	res, err := mgr.ProviderModels(ctx, "claude", false)
	if err != nil {
		t.Fatalf("ProviderModels(claude): %v", err)
	}
	if len(res.Models) < 3 {
		t.Fatalf("expected curated claude models before first prompt, got %+v", res.Models)
	}
	if len(res.AvailableModes) < 3 {
		t.Fatalf("expected claude modes before first prompt, got %+v", res.AvailableModes)
	}

	mgr.RecordObservedModels("claude", &acp.Models{
		AvailableModels: []acp.Model{
			{ModelID: "claude-opus-4-6", Name: "Claude Opus 4.6", Description: "Live observed"},
		},
	})
	res2, err := mgr.ProviderModels(ctx, "claude", false)
	if err != nil {
		t.Fatalf("ProviderModels(claude) after observe: %v", err)
	}
	found := false
	for _, m := range res2.Models {
		if m.ModelID == "claude-opus-4-6" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected observed model claude-opus-4-6 in pre-prompt catalog, got %+v", res2.Models)
	}
}
