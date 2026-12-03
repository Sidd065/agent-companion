import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Page } from '@playwright/test';
import { createHermeticDaemon, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

/**
 * A restart of the daemon while a thread is at work (an upgrade does this).
 *
 * Agents run inside the daemon, so the restart ends the turn they are in. Nothing starts it again. The user has
 * to hear about it, also when they are looking at another thread: as a notification once the app is connected
 * again, as a note in the thread, and the agent itself is told with the next message.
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
const threadRow = (text: string) => page.locator('[data-testid^="thread-row-"]', { hasText: text });
const shownNotifications = () =>
  app.evaluate(() => (globalThis as unknown as { __agentcNotifications?: Array<{ title: string; body: string }> }).__agentcNotifications ?? []);

async function pickTestAgent(): Promise<void> {
  await page.getByTestId('model-picker-btn').click();
  await page.getByRole('button', { name: 'Fake ACP', exact: true }).click();
  await page.keyboard.press('Escape');
}

test.describe.serial('When the daemon restarts under a thread at work', () => {
  test.beforeAll(async () => {
    configDir = makeE2ETempDir('restart-cfg');
    projectDir = makeE2ETempDir('restart-proj');
    daemon = await createHermeticDaemon('restart');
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

  test('the user is told which thread was interrupted, the thread says what it lost, and the agent is told', async () => {
    // One thread whose agent is in the middle of a long turn…
    await page.getByTestId('draft-cwd-input').fill(projectDir);
    await pickTestAgent();
    await composer().fill('Watching the deploy [slow:120000]');
    await page.getByTestId('composer-send-btn').click();
    await expect(page.getByTestId('thread-view')).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId('composer-stop-btn')).toBeVisible({ timeout: 30_000 });
    await expect(threadRow('Watching the deploy')).toHaveCount(1);

    // …and the user reading another one.
    await page.getByTestId('new-thread-btn').click();
    await page.getByTestId('draft-cwd-input').fill(projectDir);
    await pickTestAgent();
    await composer().fill('Another thread with nothing going on');
    await page.getByTestId('composer-send-btn').click();
    await expect(page.getByTestId('user-message').first()).toContainText('Another thread with nothing going on', { timeout: 30_000 });
    await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
    expect(await shownNotifications()).toEqual([]);

    // The daemon restarts.
    await daemon.stop({ keepTerminals: true });
    await expect(banner()).toBeVisible({ timeout: 15_000 });
    await daemon.start();
    const retry = page.getByTestId('connection-retry-btn');
    if (await retry.isVisible().catch(() => false)) await retry.click().catch(() => {});

    // Once connected again the app asks what it missed, and says which thread was cut off.
    await expect
      .poll(async () => (await shownNotifications()).map((n) => n.title), { timeout: 40_000 })
      .toContainEqual(expect.stringMatching(/^Interrupted by a restart · .*Watching the deploy/));
    const shown = (await shownNotifications()).filter((n) => n.title.startsWith('Interrupted by a restart'));
    expect(shown).toHaveLength(1);
    expect(shown[0]!.body).toContain('the turn in progress');
    expect(shown[0]!.body).toContain('Nothing was started again');

    // The list of threads marks it too, for someone who missed the notification.
    await expect(threadRow('Watching the deploy').getByTestId('thread-status-badge')).toHaveText('Interrupted', { timeout: 15_000 });
    await expect(threadRow('Another thread with nothing going on').getByTestId('thread-status-badge')).toHaveCount(0);

    // The thread says what happened, in the colour of a warning.
    await threadRow('Watching the deploy').click();
    const notice = page.locator('[data-testid="notice"][data-level="warn"]').last();
    await expect(notice).toContainText('agentc restarted at', { timeout: 30_000 });
    await expect(notice).toContainText('work here: the turn in progress. None of it has been started again.');
    // Said once: the stop itself does not also show up as an error from the agent.
    await expect(page.locator('[data-testid="notice"][data-level="error"]')).toHaveCount(0);
    await expect(notice).toContainText('will be told with your next message');
    if (process.env.AGENTC_SHOT_DIR) await page.screenshot({ path: path.join(process.env.AGENTC_SHOT_DIR, 'restart-notice.png') });

    // The next message carries the note to the agent (the test agent repeats what it was sent)…
    await composer().fill('carry on');
    await page.getByTestId('composer-send-btn').click();
    // (The reply is shown as Markdown, which swallows the tag around the note; its words are what to look for.)
    const reply = page.getByTestId('agent-message').last();
    await expect(reply).toContainText('FakeACP reply to: A note from agentc, the app this session runs in. The user did not write it.', { timeout: 30_000 });
    await expect(reply).toContainText('because agentc, the app it runs in, restarted');
    await expect(reply).toContainText('the turn that was in progress (it was cut off before it finished)');
    await expect(reply).toContainText('carry on');
    // …while the thread shows the user's message as they wrote it.
    const mine = page.getByTestId('user-message').last();
    await expect(mine).toContainText('carry on');
    await expect(mine).not.toContainText('A note from agentc');
    // Told: the mark in the list is gone.
    await expect(threadRow('Watching the deploy').getByTestId('thread-status-badge')).toHaveCount(0, { timeout: 15_000 });

    // Reconnecting again later does not repeat old news.
    await daemon.stop({ keepTerminals: true });
    await expect(banner()).toBeVisible({ timeout: 15_000 });
    await daemon.start();
    if (await retry.isVisible().catch(() => false)) await retry.click().catch(() => {});
    await expect
      .poll(async () => (await banner().count()) === 0 || (await banner().getAttribute('data-state').catch(() => 'back')) === 'back', { timeout: 40_000 })
      .toBe(true);
    await page.waitForTimeout(2500);
    expect((await shownNotifications()).filter((n) => n.title.startsWith('Interrupted by a restart'))).toHaveLength(1);
  });
});
