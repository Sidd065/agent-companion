import { describe, expect, it } from 'vitest';
import type { ProviderConfig, ProviderModelsResult } from '@agentc/protocol';
import { buildAgyProviderUpsertPayload, mergeAvailableModels } from '../utils/codexModels.js';

describe('Desktop pre-prompt model picker & agy Gemini auth helpers', () => {
  it('merges live agy catalog models in draft mode before first prompt with friendly default label', () => {
    const agyCatalog: ProviderModelsResult = {
      provider: 'agy',
      defaultModelId: 'gemini-4-neon-xhigh',
      openRouterConfigured: false,
      nativeAuthConfigured: true,
      modelProvider: 'gemini',
      geminiApiKeyConfigured: true,
      models: [
        {
          modelId: 'gemini-4-neon-xhigh',
          name: 'Gemini 4 Neon (XHigh)',
          description: 'gemini-4-neon-xhigh',
          provider: 'gemini',
          contextWindow: 0,
          supportsReasoning: true,
          supportsTools: true,
          supportsImages: true,
          isCustom: false,
        },
        {
          modelId: 'gemini-3.8-flash-high',
          name: 'Gemini 3.8 Flash (High)',
          description: 'gemini-3.8-flash-high',
          provider: 'gemini',
          contextWindow: 0,
          supportsReasoning: true,
          supportsTools: true,
          supportsImages: true,
          isCustom: false,
        },
      ],
      customModels: [],
      availableModes: [
        { id: 'default', name: 'Ask first' },
        { id: 'accept-edits', name: 'Accept edits' },
      ],
      reasoningEfforts: ['low', 'medium', 'high', 'xhigh', 'max'],
    };

    const merged = mergeAvailableModels({
      mode: 'draft',
      agentId: 'agy',
      catalog: agyCatalog,
    });

    expect(merged[0].modelId).toBe('');
    expect(merged[0].name).toBe('Provider Default (Gemini 4 Neon (XHigh))');
    expect(merged.map((m) => m.modelId)).toContain('gemini-4-neon-xhigh');
    expect(merged.map((m) => m.modelId)).toContain('gemini-3.8-flash-high');
  });

  it('preserves redacted GEMINI_API_KEY unless updated or explicitly cleared', () => {
    const existing: ProviderConfig = {
      id: 'agy',
      name: 'Antigravity (agy)',
      driver: 'agy',
      enabled: true,
      builtin: true,
      env: {
        GEMINI_API_KEY: '***',
        GOOGLE_GEMINI_BASE_URL: 'https://proxy.example.com',
      },
    };

    // Blank input preserves "***"
    const preserved = buildAgyProviderUpsertPayload(existing, {
      enabled: true,
      geminiApiKeyInput: '',
      geminiBaseUrl: 'https://proxy.example.com',
    });
    expect(preserved.env?.GEMINI_API_KEY).toBe('***');
    expect(preserved.env?.GOOGLE_GEMINI_BASE_URL).toBe('https://proxy.example.com');

    // New key replaces "***"
    const updated = buildAgyProviderUpsertPayload(existing, {
      geminiApiKeyInput: 'AIzaNewKey123',
      geminiBaseUrl: '',
    });
    expect(updated.env?.GEMINI_API_KEY).toBe('AIzaNewKey123');
    expect(updated.env?.GOOGLE_GEMINI_BASE_URL).toBe('');

    // Explicit clear sends empty string
    const cleared = buildAgyProviderUpsertPayload(existing, {
      clearGeminiApiKey: true,
    });
    expect(cleared.env?.GEMINI_API_KEY).toBe('');
  });
});
