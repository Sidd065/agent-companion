import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication } from '@playwright/test';
import {
  createHermeticDaemon,
  ensureGoBinaries,
  makeE2ETempDir,
  type HermeticDaemon,
} from './daemon-harness';

const DESKTOP_ROOT = path.resolve(__dirname, '..');
const MAIN_ENTRY = path.join(DESKTOP_ROOT, 'packages/desktop-main/dist/main.cjs');
const OUT_DIR = process.env.VISUAL_NEW_DESKTOP_OUT || '/tmp/visual-new-desktop';

test.describe('v0.6.2 new features E2E + visual verification', () => {
  let host: HermeticDaemon;
  let app: ElectronApplication | null = null;
  let configDir = '';

  test.beforeAll(async () => {
    ensureGoBinaries();
    host = await createHermeticDaemon('newfeat');
  });

  test.afterAll(async () => {
    if (app) await app.close().catch(() => {});
    await host?.cleanup();
    if (configDir) fs.rmSync(configDir, { recursive: true, force: true });
  });

  test('verifies agy Gemini auth UI, pre-prompt model picker, and full-text sidebar search', async () => {
    fs.mkdirSync(OUT_DIR, { recursive: true });
    configDir = makeE2ETempDir('newfeat-cfg');
    // These tests cover the developer workbench (source control, worktrees, pull requests), which is
    // off unless switched on in Settings → General → Advanced.
    fs.writeFileSync(path.join(configDir, 'settings.json'), JSON.stringify({ advancedWorkbench: true }));

    // 1. Create a hermetic fake `agy` binary that requires GEMINI_API_KEY when modelProvider="gemini".
    const fakeAgy = path.join(host.rootDir, 'fake-agy');
    fs.writeFileSync(
      fakeAgy,
      [
        '#!/bin/sh',
        'if [ "$1" = "--version" ]; then echo "agy 0.99.0-e2e"; exit 0; fi',
        'if [ "$1" = "models" ]; then',
        '  if [ -z "$GEMINI_API_KEY" ]; then',
        '    echo \'modelProvider is set to "gemini" in settings.json, but GEMINI_API_KEY is not set.\' >&2',
        '    exit 1',
        '  fi',
        '  echo "Fetching available models..."',
        '  printf "gemini-4-neon-xhigh\\tGemini 4 Neon (XHigh)\\n"',
        '  printf "gemini-4-neon-high\\tGemini 4 Neon (High)\\n"',
        '  printf "gemini-3.8-flash-high\\tGemini 3.8 Flash (High)\\n"',
        '  exit 0',
        'fi',
        'exit 0',
      ].join('\n') + '\n',
      { mode: 0o755 },
    );

    // Configure daemon config.json to use fake-agy
    const cfgPath = path.join(host.rootDir, 'cfg', 'agentc', 'config.json');
    const cfg = JSON.parse(fs.readFileSync(cfgPath, 'utf8'));
    cfg.agyPath = fakeAgy;
    fs.writeFileSync(cfgPath, JSON.stringify(cfg, null, 2), { mode: 0o600 });

    // Seed agy settings.json with modelProvider="gemini" (initially WITHOUT GEMINI_API_KEY!)
    const agyData = path.join(host.homeDir, '.gemini', 'antigravity-cli');
    fs.mkdirSync(path.join(agyData, 'conversations'), { recursive: true });
    fs.mkdirSync(path.join(agyData, 'cache'), { recursive: true });
    fs.mkdirSync(path.join(agyData, 'brain', 'agy-disk-sess-1', '.system_generated', 'logs'), { recursive: true });
    fs.writeFileSync(
      path.join(agyData, 'settings.json'),
      JSON.stringify({ modelProvider: 'gemini', model: 'Gemini 4 Neon (XHigh)' }, null, 2),
      { mode: 0o600 },
    );

    // Seed an unopened on-disk agy session whose title does NOT contain the search needle
    fs.writeFileSync(path.join(agyData, 'conversations', 'agy-disk-sess-1.db'), 'db');
    fs.writeFileSync(
      path.join(agyData, 'cache', 'conversation_metadata.json'),
      JSON.stringify({
        conversations: {
          'agy-disk-sess-1': {
            summary: {
              Title: 'Opaque Architecture Notes',
              NumSteps: 6,
              UpdatedAt: '2026-11-30T04:00:00Z',
              WorkspaceURIs: [`file://${host.homeDir}`],
            },
          },
        },
      }),
    );
    fs.writeFileSync(
      path.join(agyData, 'brain', 'agy-disk-sess-1', '.system_generated', 'logs', 'transcript.jsonl'),
      [
        JSON.stringify({
          type: 'USER_INPUT',
          created_at: '2026-11-30T04:01:00Z',
          content: '<USER_REQUEST>\nFind the quantum flux calibrator ZIRCONIUM_NEEDLE_9000 in the cluster config.\n</USER_REQUEST>',
        }),
        JSON.stringify({
          type: 'PLANNER_RESPONSE',
          created_at: '2026-11-30T04:02:00Z',
          content: 'Located ZIRCONIUM_NEEDLE_9000 inside tunnel settings.',
        }),
      ].join('\n') + '\n',
    );

    await host.start();

    app = await electron.launch({
      args: [MAIN_ENTRY, '--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage'],
      env: {
        ...process.env,
        AGENTC_DESKTOP_TEST: '1',
        AGENTC_DESKTOP_CONFIG_DIR: configDir,
        AGENTC_LOCAL_SOCK: host.socketPath,
      },
    });
    const win = await app.firstWindow();
    await win.waitForLoadState('domcontentloaded');
    await win.setViewportSize({ width: 1440, height: 900 });

    // Pair local hermetic daemon
    await win.getByTestId('empty-pair-btn').click();
    await expect(win.getByTestId('pair-modal')).toBeVisible();
    await win.getByTestId('one-click-local-pair-btn').click();
    await expect(win.getByTestId('pair-modal')).toBeHidden();

    // 2. Open Settings -> Providers -> Verify Antigravity (agy) & Gemini API card shows Missing key initially, then configure it!
    await win.getByTestId('open-settings-btn').click();
    await expect(win.getByTestId('settings-modal')).toBeVisible();
    await win.getByTestId('settings-tab-providers').click();
    await expect(win.getByTestId('agy-provider-card')).toBeVisible();
    await expect(win.getByTestId('agy-auth-mode-badge')).toContainText('Gemini API Key Missing');

    // Enter GEMINI_API_KEY and save
    await win.getByTestId('agy-provider-gemini-btn').click();
    await win.getByTestId('agy-gemini-key-input').fill('AIzaE2ETestGeminiKey123');
    await win.getByTestId('agy-save-btn').click();
    await expect(win.getByTestId('agy-auth-mode-badge')).toContainText('Gemini API Key Ready', { timeout: 10000 });
    await expect(win.getByTestId('agy-provider-card')).toContainText('3 models');
    await win.screenshot({ path: path.join(OUT_DIR, 'desktop_settings_agy_gemini.png') });
    await win.getByTestId('settings-close-btn').click();

    // 3. Pre-prompt model picker on DraftView (BEFORE sending any prompt!)
    await win.getByTestId('new-thread-btn').click();
    await expect(win.getByTestId('draft-view')).toBeVisible();
    await win.getByTestId('model-picker-btn').click();
    // Click Antigravity (agy) in the provider rail. (By its own id: the button that opens the picker is also
    // named "Antigravity …" once its label has loaded, and a click on that one closes the picker again.)
    await win.getByTestId('model-picker-agent-agy').click();
    await expect(win.getByText('Gemini 4 Neon (XHigh)', { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(win.getByText('Gemini 3.8 Flash (High)')).toBeVisible();
    await win.screenshot({ path: path.join(OUT_DIR, 'desktop_preprompt_model_picker.png') });
    // Select Gemini 3.8 Flash (High) BEFORE sending any prompt!
    await win.getByRole('button', { name: /Gemini 3\.8 Flash \(High\)/ }).click();
    await expect(win.getByTestId('model-picker-btn')).toContainText('Gemini 3.8 Flash (High)');

    // 4. Full-text search in Sidebar finds unopened on-disk agy session by message text (NOT in title!)
    await win.getByTestId('sidebar-search-input').fill('ZIRCONIUM_NEEDLE_9000');
    await expect(win.getByText('Opaque Architecture Notes')).toBeVisible({ timeout: 10000 });
    await expect(win.getByTestId('sidebar-search-snippet-agy-disk-sess-1')).toContainText('ZIRCONIUM_NEEDLE_9000');
    await win.screenshot({ path: path.join(OUT_DIR, 'desktop_sidebar_fulltext_search.png') });
  });
});
