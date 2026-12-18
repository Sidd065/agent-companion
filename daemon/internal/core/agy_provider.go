package core

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agentc/internal/acp"
	"agentc/internal/agyproc"
	"agentc/internal/providers"
)

var agyANSIRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*(\x07|\x1b\\)`)

func readTrimmedEnvKeyFile(path string, envNames ...string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		for _, name := range envNames {
			line = strings.TrimPrefix(line, name+"=")
		}
		line = strings.Trim(line, `"'`)
		if line != "" {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

func (m *Manager) agyBin() string {
	bin := firstNonEmpty(m.cfg.AgyPath, "agy")
	if m.Providers != nil {
		if ov, ok := m.Providers.Get("agy"); ok && strings.TrimSpace(ov.Command) != "" {
			bin = expandHome(ov.Command, m.cfg.HomeDir)
		}
	}
	return bin
}

// AgyModelProvider returns the configured `modelProvider` from agy's settings.json
// (e.g. "gemini" or "" for default Antigravity OAuth).
func (m *Manager) AgyModelProvider() string {
	if v, _ := m.AgySettings()["modelProvider"].(string); strings.TrimSpace(v) != "" {
		return strings.ToLower(strings.TrimSpace(v))
	}
	return ""
}

// GeminiAPIKey resolves the active Gemini API key for agy (`modelProvider: "gemini"`)
// in memory without logging it.
func (m *Manager) GeminiAPIKey() string {
	if m.Providers != nil {
		if pc, ok := m.Providers.Get("agy"); ok && pc.Env != nil {
			if v := strings.TrimSpace(pc.Env["GEMINI_API_KEY"]); v != "" && v != providers.RedactedSecret {
				return v
			}
		}
	}
	if v := strings.TrimSpace(m.cfg.GeminiAPIKey); v != "" && v != providers.RedactedSecret {
		return v
	}
	if m.cfg.Env != nil {
		if v := strings.TrimSpace(m.cfg.Env["GEMINI_API_KEY"]); v != "" && v != providers.RedactedSecret {
			return v
		}
	}
	if v := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); v != "" && v != providers.RedactedSecret {
		return v
	}
	if f := strings.TrimSpace(m.cfg.GeminiAPIKeyFile); f != "" {
		if v := readTrimmedEnvKeyFile(expandHome(f, m.cfg.HomeDir), "GEMINI_API_KEY"); v != "" {
			return v
		}
	}
	if f := strings.TrimSpace(os.Getenv("GEMINI_API_KEY_FILE")); f != "" {
		if v := readTrimmedEnvKeyFile(expandHome(f, m.cfg.HomeDir), "GEMINI_API_KEY"); v != "" {
			return v
		}
	}
	return ""
}

// GeminiAPIKeyConfigured reports whether a Gemini API key is available to the daemon for agy.
func (m *Manager) GeminiAPIKeyConfigured() bool {
	return m.GeminiAPIKey() != ""
}

// GeminiBaseURL resolves an optional custom GOOGLE_GEMINI_BASE_URL for agy.
func (m *Manager) GeminiBaseURL() string {
	if m.Providers != nil {
		if pc, ok := m.Providers.Get("agy"); ok && pc.Env != nil {
			if v := strings.TrimSpace(pc.Env["GOOGLE_GEMINI_BASE_URL"]); v != "" {
				return v
			}
		}
	}
	if v := strings.TrimSpace(m.cfg.GeminiBaseURL); v != "" {
		return v
	}
	if m.cfg.Env != nil {
		if v := strings.TrimSpace(m.cfg.Env["GOOGLE_GEMINI_BASE_URL"]); v != "" {
			return v
		}
	}
	return strings.TrimSpace(os.Getenv("GOOGLE_GEMINI_BASE_URL"))
}

// AgyProcessEnv builds the complete environment for any `agy` invocation (sessions,
// utility ACP process, aside forks, `agycli`, and health checks), merging provider
// overrides and resolved GEMINI_API_KEY / GOOGLE_GEMINI_BASE_URL.
func (m *Manager) AgyProcessEnv() []string {
	env := m.agyEnv()
	if m.Providers != nil {
		if pc, ok := m.Providers.Get("agy"); ok && len(pc.Env) > 0 {
			env = providers.MergeEnv(env, pc.Env)
		}
	}
	extra := map[string]string{}
	if strings.TrimSpace(m.cfg.HomeDir) != "" {
		extra["HOME"] = m.cfg.HomeDir
	}
	if key := m.GeminiAPIKey(); key != "" {
		extra["GEMINI_API_KEY"] = key
	}
	if base := m.GeminiBaseURL(); base != "" {
		extra["GOOGLE_GEMINI_BASE_URL"] = base
	}
	if len(extra) > 0 {
		env = providers.MergeEnv(env, extra)
	}
	return env
}

// ResetUtilityProc closes the shared agy utility process so the next call
// respawns with fresh auth/provider settings.
func (m *Manager) ResetUtilityProc() {
	m.utilMu.Lock()
	u := m.util
	m.util = nil
	m.utilMu.Unlock()
	if u != nil {
		go u.Close(3 * time.Second)
	}
}

// InvalidateAgyModels drops the cached `agy models` catalog.
func (m *Manager) InvalidateAgyModels() {
	m.agyModelsMu.Lock()
	m.agyModels = nil
	m.agyModelsAt = time.Time{}
	m.agyModelsMu.Unlock()
}

// RecordObservedModels remembers models reported by a live session so pre-prompt
// model pickers have accurate live model catalogs across providers.
func (m *Manager) RecordObservedModels(agentID string, ms *acp.Models) {
	if agentID == "" || ms == nil || len(ms.AvailableModels) == 0 {
		return
	}
	cp := make([]acp.Model, len(ms.AvailableModels))
	copy(cp, ms.AvailableModels)
	m.observedModelsMu.Lock()
	if m.observedModels == nil {
		m.observedModels = map[string][]acp.Model{}
	}
	m.observedModels[strings.ToLower(strings.TrimSpace(agentID))] = cp
	m.observedModelsMu.Unlock()
}

func (m *Manager) getObservedModels(agentID string) []acp.Model {
	m.observedModelsMu.Lock()
	defer m.observedModelsMu.Unlock()
	src := m.observedModels[strings.ToLower(strings.TrimSpace(agentID))]
	if len(src) == 0 {
		return nil
	}
	out := make([]acp.Model, len(src))
	copy(out, src)
	return out
}

func (m *Manager) fetchAgyCLIModels(ctx context.Context, refresh bool) ([]providers.ProviderModelInfo, error) {
	m.agyModelsMu.Lock()
	if !refresh && len(m.agyModels) > 0 && time.Since(m.agyModelsAt) < 10*time.Minute {
		out := append([]providers.ProviderModelInfo(nil), m.agyModels...)
		m.agyModelsMu.Unlock()
		return out, nil
	}
	m.agyModelsMu.Unlock()

	bin := m.agyBin()
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, "models")
	cmd.Env = append(agyproc.BuildEnv(m.AgyProcessEnv()), "NO_COLOR=1", "AGY_CLI_HIDE_LOGO=1", "TERM=dumb")
	if m.cfg.HomeDir != "" {
		cmd.Dir = m.cfg.HomeDir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()

	provLabel := "agy"
	if m.AgyModelProvider() == "gemini" {
		provLabel = "gemini"
	}
	cleanOut := agyANSIRe.ReplaceAllString(stdout.String(), "")
	cleanErr := agyANSIRe.ReplaceAllString(stderr.String(), "")

	var parsed []providers.ProviderModelInfo
	seen := map[string]bool{}
	for _, line := range strings.Split(cleanOut, "\n") {
		f := strings.SplitN(strings.TrimSpace(line), "\t", 2)
		if len(f) != 2 {
			continue
		}
		id := strings.TrimSpace(f[0])
		name := strings.TrimSpace(f[1])
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if name == "" {
			name = id
		}
		parsed = append(parsed, providers.ProviderModelInfo{
			ModelID:           id,
			Name:              name,
			Description:       id,
			Provider:          provLabel,
			SupportsReasoning: true,
			SupportsTools:     true,
			SupportsImages:    true,
		})
	}
	if len(parsed) == 0 {
		msg := strings.TrimSpace(cleanErr)
		if msg == "" {
			msg = strings.TrimSpace(cleanOut)
		}
		if msg == "" && err != nil {
			msg = err.Error()
		}
		if msg == "" {
			msg = "agy models returned no models"
		}
		return nil, fmt.Errorf("%s", msg)
	}

	m.agyModelsMu.Lock()
	m.agyModels = append([]providers.ProviderModelInfo(nil), parsed...)
	m.agyModelsAt = time.Now()
	m.agyModelsMu.Unlock()
	return parsed, nil
}

func (m *Manager) agyProviderModels(ctx context.Context, refresh bool) providers.ProviderModelsResult {
	modelProv := m.AgyModelProvider()
	hasGemKey := m.GeminiAPIKeyConfigured()
	customModels := []providers.CustomModel{}
	cfgDefault := ""
	if m.Providers != nil {
		if pc, ok := m.Providers.Get("agy"); ok {
			cfgDefault = strings.TrimSpace(pc.DefaultModel)
			if len(pc.CustomModels) > 0 {
				customModels = append([]providers.CustomModel(nil), pc.CustomModels...)
			}
		}
	}

	authErr := ""
	var models []providers.ProviderModelInfo
	if modelProv == "gemini" && !hasGemKey {
		authErr = `agy settings.json uses modelProvider "gemini", but GEMINI_API_KEY is not configured in agentc`
	} else {
		var err error
		models, err = m.fetchAgyCLIModels(ctx, refresh)
		if err != nil {
			authErr = err.Error()
		}
	}

	// Fallback to models observed in live agy sessions if CLI listing was unavailable.
	if len(models) == 0 {
		provLabel := "agy"
		if modelProv == "gemini" {
			provLabel = "gemini"
		}
		for _, om := range m.getObservedModels("agy") {
			models = append(models, providers.ProviderModelInfo{
				ModelID:           om.ModelID,
				Name:              firstNonEmpty(om.Name, om.ModelID),
				Description:       om.Description,
				Provider:          provLabel,
				SupportsReasoning: true,
				SupportsTools:     true,
				SupportsImages:    true,
			})
		}
	}
	if models == nil {
		models = []providers.ProviderModelInfo{}
	}

	defRaw := firstNonEmpty(cfgDefault, func() string {
		v, _ := m.AgySettings()["model"].(string)
		return strings.TrimSpace(v)
	}())
	defID := defRaw
	if defRaw != "" {
		low := strings.ToLower(defRaw)
		for _, mi := range models {
			if strings.ToLower(mi.ModelID) == low || strings.ToLower(mi.Name) == low {
				defID = mi.ModelID
				break
			}
		}
	}

	nativeAuth := len(models) > 0 && authErr == ""
	if modelProv == "gemini" {
		nativeAuth = hasGemKey && authErr == ""
	} else if !nativeAuth && m.cfg.AgyDataDir != "" {
		if info, err := os.Stat(filepath.Join(m.cfg.AgyDataDir, "antigravity-oauth-token")); err == nil && !info.IsDir() && info.Size() > 0 {
			nativeAuth = true
		}
	}

	return providers.ProviderModelsResult{
		Provider:               "agy",
		DefaultModelID:         defID,
		OpenRouterConfigured:   m.OpenRouterConfigured(),
		NativeAuthConfigured:   nativeAuth,
		ModelProvider:          modelProv,
		GeminiAPIKeyConfigured: hasGemKey,
		AuthError:              authErr,
		Models:                 models,
		CustomModels:           customModels,
		AvailableModes: []providers.ProviderModeInfo{
			{ID: "default", Name: "Ask first"},
			{ID: "accept-edits", Name: "Accept edits"},
			{ID: "auto", Name: "Auto"},
			{ID: "plan", Name: "Plan"},
		},
		ReasoningEfforts: []string{"low", "medium", "high", "xhigh", "max"},
	}
}

// claudeProviderModels lists Claude's models for an account (its own default and custom models).
func (m *Manager) claudeProviderModels(account string) providers.ProviderModelsResult {
	customModels := []providers.CustomModel{}
	cfgDefault := ""
	if m.Providers != nil {
		if pc, ok := m.Providers.Get(account); ok {
			cfgDefault = strings.TrimSpace(pc.DefaultModel)
			if len(pc.CustomModels) > 0 {
				customModels = append([]providers.CustomModel(nil), pc.CustomModels...)
			}
		}
	}

	seen := map[string]bool{}
	models := []providers.ProviderModelInfo{}
	for _, om := range m.getObservedModels("claude") {
		if om.ModelID == "" || om.ModelID == "default" || seen[om.ModelID] {
			continue
		}
		seen[om.ModelID] = true
		models = append(models, providers.ProviderModelInfo{
			ModelID:           om.ModelID,
			Name:              firstNonEmpty(om.Name, om.ModelID),
			Description:       om.Description,
			Provider:          "claude",
			SupportsReasoning: true,
			SupportsTools:     true,
			SupportsImages:    true,
		})
	}
	curated := []providers.ProviderModelInfo{
		{ModelID: "opus", Name: "Claude Opus", Description: "Most capable Claude model", Provider: "claude", SupportsReasoning: true, SupportsTools: true, SupportsImages: true},
		{ModelID: "sonnet", Name: "Claude Sonnet", Description: "Balanced speed & intelligence", Provider: "claude", SupportsReasoning: true, SupportsTools: true, SupportsImages: true},
		{ModelID: "haiku", Name: "Claude Haiku", Description: "Fastest Claude model", Provider: "claude", SupportsReasoning: false, SupportsTools: true, SupportsImages: true},
	}
	for _, cm := range curated {
		if !seen[cm.ModelID] {
			seen[cm.ModelID] = true
			models = append(models, cm)
		}
	}

	return providers.ProviderModelsResult{
		Provider:             "claude",
		DefaultModelID:       cfgDefault,
		OpenRouterConfigured: m.OpenRouterConfigured(),
		NativeAuthConfigured: true,
		Models:               models,
		CustomModels:         customModels,
		AvailableModes: []providers.ProviderModeInfo{
			{ID: "default", Name: "Ask permissions"},
			{ID: "acceptEdits", Name: "Accept edits"},
			{ID: "plan", Name: "Plan"},
			{ID: "auto", Name: "Auto"},
			{ID: "bypassPermissions", Name: "Full access"},
		},
		ReasoningEfforts: []string{"low", "medium", "high", "max"},
	}
}

func (m *Manager) genericACPProviderModels(prov string) providers.ProviderModelsResult {
	res := providers.ProviderModelsResult{
		Provider:             prov,
		OpenRouterConfigured: m.OpenRouterConfigured(),
		NativeAuthConfigured: false,
		Models:               []providers.ProviderModelInfo{},
		CustomModels:         []providers.CustomModel{},
		AvailableModes:       []providers.ProviderModeInfo{},
		ReasoningEfforts:     []string{"low", "medium", "high"},
	}
	seen := map[string]bool{}
	for _, om := range m.getObservedModels(prov) {
		if om.ModelID == "" || seen[om.ModelID] {
			continue
		}
		seen[om.ModelID] = true
		res.Models = append(res.Models, providers.ProviderModelInfo{
			ModelID:           om.ModelID,
			Name:              firstNonEmpty(om.Name, om.ModelID),
			Description:       om.Description,
			Provider:          prov,
			SupportsReasoning: true,
			SupportsTools:     true,
		})
	}
	if m.Providers != nil {
		if pc, ok := m.Providers.Get(prov); ok {
			res.DefaultModelID = pc.DefaultModel
			if len(pc.CustomModels) > 0 {
				res.CustomModels = append([]providers.CustomModel(nil), pc.CustomModels...)
			}
		}
	}
	return res
}
