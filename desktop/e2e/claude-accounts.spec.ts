import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Page } from '@playwright/test';
import { appToLaunch } from './app';
import { createHermeticDaemon, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

// Two Claude accounts on one computer: the second one is added and signed in from Settings (Claude's own
// login runs on the computer; the page to open and the code it gives go through the app), and a thread
// started with it runs as it, in its own folder. The stand-in Claude (fake-claude.mjs) keeps who signed in
// in the account's folder and says which folder a thread runs with.

let daemon: HermeticDaemon;
let app: ElectronApplication;
let page: Page;
let configDir = '';
let projectDir = '';

const card = () => page.getByTestId('claude-accounts-card');
const shot = async (name: string) => {
  if (process.env.AGENTC_SHOT_DIR) await page.screenshot({ path: path.join(process.env.AGENTC_SHOT_DIR, name) });
};

async function openProviders() {
  await page.getByTestId('open-settings-btn').click();
  await expect(page.getByTestId('settings-modal')).toBeVisible({ timeout: 5_000 });
  await page.getByTestId('settings-tab-providers').click();
  await expect(card()).toBeVisible({ timeout: 10_000 });
  await card().scrollIntoViewIfNeeded();
}

test.describe.serial('Claude accounts', () => {
  test.beforeAll(async () => {
    configDir = makeE2ETempDir('claudeacc-cfg');
    projectDir = makeE2ETempDir('claudeacc-proj');
    daemon = await createHermeticDaemon('claudeacc', { fakeClaude: true });
    await daemon.start();
    app = await electron.launch({
      ...appToLaunch(),
      env: { ...process.env, AGENTC_DESKTOP_TEST: '1', AGENTC_DESKTOP_CONFIG_DIR: configDir, AGENTC_LOCAL_SOCK: daemon.socketPath },
    });
    page = await app.firstWindow();
    await page.waitForLoadState('domcontentloaded');
    await page.setViewportSize({ width: 1366, height: 860 });
    await page.getByTestId('empty-pair-btn').click();
    await page.getByTestId('one-click-local-pair-btn').click();
    await expect(page.getByTestId('pair-modal')).toBeHidden({ timeout: 15_000 });
    await page.locator('[data-testid^="host-chip-"]').first().waitFor();
  });

  test.afterAll(async () => {
    if (app) {
      const proc = app.process();
      await Promise.race([app.close().catch(() => {}), new Promise((r) => setTimeout(r, 4000))]);
      try {
        proc.kill('SIGKILL');
      } catch {
        // already gone
      }
    }
    await daemon?.cleanup();
    for (const d of [configDir, projectDir]) if (d) fs.rmSync(d, { recursive: true, force: true });
  });

  test('a second account is added and signed in from Settings, apart from the first', async () => {
    await openProviders();
    await expect(page.getByTestId('claude-account-status-claude')).toHaveText('Not signed in', { timeout: 15_000 });

    await page.getByTestId('claude-account-new-name').fill('Work');
    await expect(page.getByTestId('claude-account-new-dir')).toHaveAttribute('placeholder', 'Folder (default ~/.claude-work)');
    await page.getByTestId('claude-account-add').click();

    // Signing in comes next by itself: the page to open, and a box for the code it gives.
    const panel = page.getByTestId('claude-signin-panel');
    await expect(panel).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('claude-signin-url')).toContainText('https://claude.ai/oauth/authorize?fake-', { timeout: 15_000 });
    await expect(page.getByTestId('claude-account-claude-work')).toContainText(path.join(daemon.homeDir, '.claude-work'));
    await shot('claude-accounts-signin.png');

    // A wrong code: said so, and a new sign-in can be started.
    await page.getByTestId('claude-signin-code').fill('bad-code');
    await page.getByTestId('claude-signin-send').click();
    await expect(page.getByTestId('claude-signin-message')).toContainText('Invalid code', { timeout: 30_000 });
    await panel.getByRole('button', { name: 'Start again' }).click();
    await expect(page.getByTestId('claude-signin-url')).toBeVisible({ timeout: 15_000 });

    await page.getByTestId('claude-signin-code').fill('me@work.example');
    await page.getByTestId('claude-signin-code').press('Enter');
    await expect(panel).toBeHidden({ timeout: 30_000 });
    await expect(page.getByTestId('claude-account-status-claude-work')).toHaveText('me@work.example · max', { timeout: 15_000 });
    // The default account did not take that login.
    await expect(page.getByTestId('claude-account-status-claude')).toHaveText('Not signed in');
    expect(fs.readFileSync(path.join(daemon.homeDir, '.claude-work', 'who'), 'utf8')).toBe('me@work.example');
    expect(fs.existsSync(path.join(daemon.homeDir, '.claude', 'who'))).toBe(false);
    await shot('claude-accounts-signed-in.png');
    await page.getByTestId('settings-close-btn').click();
  });

  test('a thread started with the second account runs as it', async () => {
    await page.getByTestId('draft-cwd-input').fill(projectDir);
    await page.getByTestId('model-picker-btn').click();
    const pick = page.getByTestId('model-picker-agent-claude-work');
    await expect(pick).toHaveText(/Claude · Work/);
    await pick.click();
    await page.keyboard.press('Escape');
    await page.getByTestId('composer-textarea').fill('Which login is this? [folder]');
    await page.getByTestId('composer-send-btn').click();
    await expect(page.getByTestId('thread-view')).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId('agent-message').first()).toContainText(`Signed in from ${path.join(daemon.homeDir, '.claude-work')}`, {
      timeout: 30_000,
    });
    // The thread list says which account.
    await expect(page.getByText('CL·W', { exact: true }).first()).toBeVisible();
    await shot('claude-accounts-thread.png');
  });

  test('an account a thread runs as stays; renaming it shows where it is picked', async () => {
    await openProviders();
    await expect(page.getByTestId('claude-account-claude-work')).toContainText('1 thread', { timeout: 15_000 });
    await expect(page.getByTestId('claude-account-remove-claude-work')).toBeDisabled();
    await page.getByTestId('claude-account-rename-claude-work').click();
    await page.getByTestId('prompt-dialog-input').fill('Client');
    await page.getByTestId('confirm-dialog-accept').click();
    await expect(page.getByTestId('claude-account-claude-work')).toContainText('Client', { timeout: 15_000 });
    await page.getByTestId('settings-close-btn').click();
    await expect(page.getByText('CL·C', { exact: true }).first()).toBeVisible({ timeout: 15_000 });
  });
});
