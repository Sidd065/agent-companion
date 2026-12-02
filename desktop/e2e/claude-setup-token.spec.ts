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
const OUT_DIR = process.env.VISUAL_CLAUDE_SETUP_TOKEN_OUT || '/tmp/visual-claude-setup-token-desktop';

test.describe('Claude setup-token Desktop E2E + visual verification', () => {
  let host: HermeticDaemon;
  let app: ElectronApplication | null = null;
  let configDir = '';

  test.beforeAll(async () => {
    ensureGoBinaries();
    host = await createHermeticDaemon('claudesetuptoken');
  });

  test.afterAll(async () => {
    if (app) await app.close().catch(() => {});
    await host?.cleanup();
    if (configDir) fs.rmSync(configDir, { recursive: true, force: true });
  });

  test('supports pasting a setup token, clearing it, and interactive `claude setup-token` auto-capture in tmux', async () => {
    fs.mkdirSync(OUT_DIR, { recursive: true });
    configDir = makeE2ETempDir('claudesetuptoken-cfg');

    const emittedToken =
      'sk-ant-oat01-CapturedLiveInTmux_ABCDEF1234567890_9876543210_longLivedToken';
    const pastedToken =
      'sk-ant-oat01-PastedManuallyFromUI_ABCDEF1234567890_1122334455_validToken';

    const fakeClaude = path.join(host.rootDir, 'fake-claude');
    fs.writeFileSync(
      fakeClaude,
      `#!/usr/bin/env python3
import json, os, sys, time

if "--version" in sys.argv:
    print("2.1.332 (Claude Code)")
    sys.exit(0)

if len(sys.argv) >= 3 and sys.argv[1] == "auth" and sys.argv[2] == "status":
    tok = os.environ.get("CLAUDE_CODE_OAUTH_TOKEN", "")
    if tok.startswith("sk-ant-oat01-"):
        print(json.dumps({
            "loggedIn": True,
            "authMethod": "oauth_token",
            "apiProvider": "firstParty",
            "loginExpiresAt": None,
        }))
    else:
        print(json.dumps({
            "loggedIn": False,
            "authMethod": "none",
            "apiProvider": "firstParty",
            "consoleProfileSignInOffered": True,
        }))
    sys.exit(0)

if len(sys.argv) >= 2 and sys.argv[1] == "setup-token":
    sys.stdout.write("Welcome to Claude Code v2.1.332\\n")
    sys.stdout.write(" This will guide you through long-lived (1-year) auth token setup.\\n\\n")
    sys.stdout.flush()
    time.sleep(0.4)
    sys.stdout.write(" ✔ Long-lived authentication token created\\n\\n")
    sys.stdout.write(" Your OAuth token (valid for 1 year):\\n\\n")
    sys.stdout.write(" ${emittedToken}\\n\\n")
    sys.stdout.write(" Store this token securely. You won't be able to see it again.\\n")
    sys.stdout.write(" Use this token by setting: export CLAUDE_CODE_OAUTH_TOKEN=<token>\\n")
    sys.stdout.write(" You can revoke it later at https://claude.ai/settings/claude-code\\n")
    sys.stdout.flush()
    time.sleep(1.5)
    sys.exit(0)

print("ok")
`,
      { mode: 0o755 },
    );

    const cfgPath = path.join(host.rootDir, 'cfg', 'agentc', 'config.json');
    const cfg = JSON.parse(fs.readFileSync(cfgPath, 'utf8'));
    cfg.claudePath = fakeClaude;
    fs.writeFileSync(cfgPath, JSON.stringify(cfg, null, 2), { mode: 0o600 });

    await host.start();

    app = await electron.launch({
      args: [MAIN_ENTRY, '--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage'],
      env: {
        ...process.env,
        AGENTC_DESKTOP_TEST: '1',
        AGENTC_DESKTOP_CONFIG_DIR: configDir,
        AGENTC_LOCAL_SOCK: host.socketPath,
        ELECTRON_DISABLE_SECURITY_WARNINGS: '1',
      },
    });

    const page = await app.firstWindow();
    await page.waitForLoadState('domcontentloaded');
    await page.setViewportSize({ width: 1440, height: 900 });

    // Pair with local hermetic daemon
    await page.getByTestId('empty-pair-btn').click();
    await expect(page.getByTestId('pair-modal')).toBeVisible();
    await page.getByTestId('one-click-local-pair-btn').click();
    await expect(page.getByTestId('pair-modal')).toBeHidden({ timeout: 15_000 });

    // Open Settings -> Providers & ACP
    await page.getByTestId('open-settings-btn').click();
    await expect(page.getByTestId('settings-modal')).toBeVisible({ timeout: 5_000 });
    await page.getByTestId('settings-tab-providers').click();

    const claudeCard = page.getByTestId('claude-provider-card');
    await expect(claudeCard).toBeVisible({ timeout: 10_000 });
    await claudeCard.scrollIntoViewIfNeeded();
    await expect(page.getByTestId('claude-auth-mode-badge')).toContainText('Not Signed In', {
      timeout: 10_000,
    });
    await page.screenshot({ path: path.join(OUT_DIR, '01-claude-setup-token-unsigned.png') });

    // 1) Paste token manually and Save
    const tokenInput = page.getByTestId('claude-oauth-token-input');
    await tokenInput.fill(`export CLAUDE_CODE_OAUTH_TOKEN=${pastedToken}`);
    await page.getByTestId('claude-save-token-btn').click();

    await expect(page.getByTestId('claude-auth-mode-badge')).toContainText(
      'OAuth Setup Token Ready',
      { timeout: 10_000 },
    );
    await expect(page.getByTestId('claude-stored-token-pill')).toContainText('Stored: ***');
    await page.screenshot({ path: path.join(OUT_DIR, '02-claude-setup-token-saved.png') });

    // Ensure raw secret never leaks in DOM text
    const bodyTextAfterSave = await page.locator('body').innerText();
    expect(bodyTextAfterSave).not.toContain(pastedToken);

    // 2) Clear token and verify revert to Not Signed In
    await page.getByTestId('claude-clear-token-btn').click();
    await expect(page.getByTestId('claude-auth-mode-badge')).toContainText('Not Signed In', {
      timeout: 10_000,
    });
    await expect(page.getByTestId('claude-stored-token-pill')).toBeHidden();

    // 3) Click "Run claude setup-token": opens right terminal tab + auto-captures token!
    await page.getByTestId('claude-run-setup-token-btn').click();
    await expect(page.getByTestId('settings-modal')).toBeHidden({ timeout: 5_000 });

    // Wait for auto-capture toast
    await expect(page.getByTestId('toast-notice').filter({ hasText: /captured and saved/i })).toBeVisible({
      timeout: 15_000,
    });
    await page.screenshot({ path: path.join(OUT_DIR, '03-claude-setup-token-terminal-autocapture.png') });

    // Re-open Settings -> Providers & ACP and verify OAuth Setup Token Ready persisted
    await page.getByTestId('open-settings-btn').click();
    await page.getByTestId('settings-tab-providers').click();
    await claudeCard.scrollIntoViewIfNeeded();
    await expect(page.getByTestId('claude-auth-mode-badge')).toContainText(
      'OAuth Setup Token Ready',
      { timeout: 10_000 },
    );
    await expect(page.getByTestId('claude-stored-token-pill')).toContainText('Stored: ***');
    await page.screenshot({ path: path.join(OUT_DIR, '04-claude-setup-token-ready-after-capture.png') });

    // Verify raw emitted token is persisted on disk (0600) and never leaked in DOM
    const providersFile = path.join(host.rootDir, 'cfg', 'agentc', 'providers.json');
    const persistedRaw = fs.readFileSync(providersFile, 'utf8');
    expect(persistedRaw).toContain(emittedToken);
    const bodyTextFinal = await page.locator('body').innerText();
    expect(bodyTextFinal).not.toContain(emittedToken);
  });
});
