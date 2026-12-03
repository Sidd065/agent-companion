import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Page } from '@playwright/test';
import { createHermeticDaemon, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

/**
 * A dropped connection, as it happens when the laptop wakes up, the network changes or the daemon restarts.
 *
 * The app runs against a real daemon that these tests stop and start again. What matters is what the user sees
 * and what happens to the things they do in the meantime:
 *  - the app says the connection is down, and offers to try again;
 *  - a message sent meanwhile is held and goes out by itself, or is given up on request, never lost;
 *  - a terminal attaches again by itself.
 */

const DESKTOP_ROOT = path.resolve(__dirname, '..');
const MAIN_ENTRY = path.join(DESKTOP_ROOT, 'packages/desktop-main/dist/main.cjs');

let daemon: HermeticDaemon;
let configDir: string;
let projectDir: string;
let app: ElectronApplication;
let page: Page;

const composer = () => page.getByTestId('composer-textarea');
const banner = () => page.getByTestId('connection-banner');
const held = () => page.getByTestId('held-send');
const userMessages = () => page.getByTestId('user-message');
const terminalText = async () => (await page.locator('.xterm-rows').innerText()).replace(/ /g, ' ');

async function send(text: string): Promise<void> {
  const before = await userMessages().count();
  await composer().fill(text);
  await page.getByTestId('composer-send-btn').click();
  await expect(userMessages()).toHaveCount(before + 1, { timeout: 30_000 });
  await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
}

/** Brings the daemon back, without waiting for the app to notice. */
async function daemonReturns(): Promise<void> {
  await daemon.start();
  // The app retries on its own; "Retry now" only spares the test the rest of the wait.
  const retry = page.getByTestId('connection-retry-btn');
  if (await retry.isVisible().catch(() => false)) await retry.click().catch(() => {});
}

/** Brings the daemon back and waits until the app is connected to it again. */
async function comeBack(): Promise<void> {
  await daemonReturns();
  await expect
    .poll(async () => (await banner().count()) === 0 || (await banner().getAttribute('data-state').catch(() => 'back')) === 'back', {
      timeout: 30_000,
    })
    .toBe(true);
}

test.describe.serial('When the connection drops', () => {
  test.beforeAll(async () => {
    configDir = makeE2ETempDir('conn-cfg');
    projectDir = makeE2ETempDir('conn-proj');
    daemon = await createHermeticDaemon('conn');
    await daemon.start();
    app = await electron.launch({
      args: [MAIN_ENTRY, '--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage'],
      env: { ...process.env, AGENTC_DESKTOP_TEST: '1', AGENTC_DESKTOP_CONFIG_DIR: configDir, AGENTC_LOCAL_SOCK: daemon.socketPath },
    });
    page = await app.firstWindow();
    await page.waitForLoadState('domcontentloaded');
    await page.setViewportSize({ width: 1366, height: 768 });
    await page.getByTestId('empty-pair-btn').click();
    await page.getByTestId('one-click-local-pair-btn').click();
    await expect(page.getByTestId('pair-modal')).toBeHidden();
    await page.locator('[data-testid^="host-chip-"]').first().waitFor();
    await page.getByTestId('draft-cwd-input').fill(projectDir);
    // A thread with the test agent.
    await page.getByTestId('model-picker-btn').click();
    await page.getByRole('button', { name: 'Fake ACP', exact: true }).click();
    await page.keyboard.press('Escape');
    await composer().fill('First message, while everything is fine');
    await page.getByTestId('composer-send-btn').click();
    await expect(page.getByTestId('thread-view')).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId('agent-message').first()).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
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

  test('nothing is said while the connection is fine', async () => {
    await expect(banner()).toHaveCount(0);
    await expect(held()).toHaveCount(0);
  });

  test('the app says the connection is lost, when it will try again, and that it is back', async () => {
    await daemon.stop();
    await expect(banner()).toBeVisible({ timeout: 15_000 });
    await expect(banner()).toContainText('Lost the connection to');
    await expect(banner()).toContainText('Reconnecting');
    await expect(banner()).toContainText(/Next try in \d+ s\.|Trying now…/);
    await expect(page.getByTestId('connection-retry-btn')).toBeVisible();
    // The conversation stays on screen: a drop is not a reason to blank the thread.
    await expect(page.getByTestId('thread-view')).toBeVisible();
    await expect(userMessages().first()).toContainText('First message, while everything is fine');

    await daemonReturns();
    // It says that it is back, and then gets out of the way.
    await expect(banner()).toHaveAttribute('data-state', 'back', { timeout: 30_000 });
    await expect(banner()).toContainText('again');
    await expect(banner()).toHaveCount(0, { timeout: 10_000 });
  });

  test('a message sent while the connection is down is held and goes out by itself', async () => {
    await daemon.stop();
    await expect(banner()).toContainText('Reconnecting', { timeout: 15_000 });
    const before = await userMessages().count();

    await composer().fill('Written while the connection was down');
    await page.getByTestId('composer-send-btn').click();
    await expect(held()).toBeVisible();
    await expect(held()).toContainText('held and will be sent as soon as it is back');
    // Nothing was refused and nothing was lost: no error, and the text is still there to see.
    await expect(composer()).toHaveValue('Written while the connection was down');
    await expect(page.getByText('Send failed')).toHaveCount(0);
    await expect(page.getByTestId('composer-send-btn')).toBeDisabled();
    await expect(userMessages()).toHaveCount(before);

    await comeBack();
    await expect(userMessages()).toHaveCount(before + 1, { timeout: 30_000 });
    await expect(userMessages().last()).toContainText('Written while the connection was down');
    await expect(held()).toHaveCount(0);
    await expect(composer()).toHaveValue('');
    await expect(page.getByTestId('agent-message').last()).toContainText('Written while the connection was down', { timeout: 30_000 });
    await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
  });

  test('"Don\'t send" gives the held message up and leaves the text in the box', async () => {
    await daemon.stop();
    await expect(banner()).toContainText('Reconnecting', { timeout: 15_000 });
    const before = await userMessages().count();

    await composer().fill('I changed my mind about this one');
    await page.getByTestId('composer-send-btn').click();
    await expect(held()).toBeVisible();
    await page.getByTestId('held-send-cancel').click();
    await expect(held()).toHaveCount(0);
    await expect(composer()).toHaveValue('I changed my mind about this one');

    await comeBack();
    await page.waitForTimeout(1500);
    await expect(userMessages()).toHaveCount(before);
    await expect(composer()).toHaveValue('I changed my mind about this one');
    await composer().fill('');
  });

  test('a held message belongs to its thread: another thread can still be used', async () => {
    await daemon.stop();
    await expect(banner()).toContainText('Reconnecting', { timeout: 15_000 });
    await composer().fill('Held in the first thread');
    await page.getByTestId('composer-send-btn').click();
    await expect(held()).toBeVisible();

    // The new-thread screen shows no held message and its own Send is not blocked by the other thread's.
    await page.getByTestId('new-thread-btn').click();
    await expect(page.getByTestId('draft-view')).toBeVisible();
    await expect(held()).toHaveCount(0);
    await composer().fill('typed in the new thread');
    await expect(page.getByTestId('composer-send-btn')).toBeEnabled();
    await composer().fill('');

    await comeBack();
    // The first thread received its message although it was not on screen.
    await page.locator('[data-testid^="thread-row-"]').first().click();
    await expect(page.getByTestId('thread-view')).toBeVisible();
    await expect(userMessages().last()).toContainText('Held in the first thread', { timeout: 30_000 });
    await expect(composer()).toHaveValue('');
    await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
  });

  test('a terminal attaches again by itself, with the program still running', async () => {
    await page.getByTestId('toggle-terminal-btn').click();
    await page.getByTestId('terminal-empty-create-btn').click();
    await page.getByTestId('xterm-container').waitFor({ timeout: 15_000 });
    await page.waitForTimeout(1500);
    await page.getByTestId('xterm-container').click();
    await page.keyboard.type('SURVIVES=yes; echo before-the-drop', { delay: 10 });
    await page.keyboard.press('Enter');
    await expect.poll(terminalText, { timeout: 10_000 }).toMatch(/^before-the-drop\s*$/m);

    // The daemon restarts; tmux and the shell in it keep running, as with the real service.
    await daemon.stop({ keepTerminals: true });
    await expect(page.getByTestId('terminal-status')).toContainText('Reconnecting', { timeout: 15_000 });

    await comeBack();
    await expect(page.getByTestId('terminal-status')).toHaveCount(0, { timeout: 20_000 });
    await page.getByTestId('xterm-container').click();
    await page.keyboard.type('echo "after-the-drop $SURVIVES"', { delay: 10 });
    await page.keyboard.press('Enter');
    // Same shell as before (its variable is still set), on a view that was not touched in between.
    await expect.poll(terminalText, { timeout: 15_000 }).toMatch(/^after-the-drop yes\s*$/m);
  });
});
