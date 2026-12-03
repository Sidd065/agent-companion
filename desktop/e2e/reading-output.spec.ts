import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Locator, type Page } from '@playwright/test';
import { appToLaunch } from './app';
import { createHermeticDaemon, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

/**
 * Reading what a command printed, and seeing what was sent.
 *
 * A thread keeps tool calls short: the daemon cuts the middle out of a large result before sending it, and the
 * thread shows only the beginning of a long text. That is right for skimming. When the user wants the output
 * they must be told that it is shortened and be able to get all of it, on screen and on the clipboard.
 */


let daemon: HermeticDaemon;
let configDir: string;
let projectDir: string;
let app: ElectronApplication;
let page: Page;

const composer = () => page.getByTestId('composer-textarea');
const clipboardText = () => app.evaluate(({ clipboard }) => clipboard.readText());
const numbers = (to: number) => Array.from({ length: to }, (_, i) => String(i + 1)).join('\n') + '\n';

/** Runs a command through the test agent and returns its opened row in the thread. */
async function run(command: string): Promise<Locator> {
  const before = await page.getByTestId('user-message').count();
  await composer().fill(`Please run it [realbash:${command}]`);
  await page.getByTestId('composer-send-btn').click();
  await expect(page.getByTestId('user-message')).toHaveCount(before + 1, { timeout: 30_000 });
  await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
  // The finished turn folds its steps away; open them and then the command.
  await page.getByTestId('work-log-toggle').last().click();
  const row = page.getByTestId('tool-row').filter({ hasText: `$ ${command}` }).last();
  await expect(row).toBeVisible();
  await row.getByRole('button').first().click();
  await expect(row.getByTestId('tool-output')).toBeVisible();
  return row;
}

test.describe.serial('Reading the output of a command', () => {
  test.beforeAll(async () => {
    configDir = makeE2ETempDir('output-cfg');
    projectDir = makeE2ETempDir('output-proj');
    daemon = await createHermeticDaemon('output');
    await daemon.start();
    app = await electron.launch({
      ...appToLaunch(),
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
    await page.getByTestId('model-picker-btn').click();
    await page.getByRole('button', { name: 'Fake ACP', exact: true }).click();
    await page.keyboard.press('Escape');
    await composer().fill('A thread for reading output');
    await page.getByTestId('composer-send-btn').click();
    await expect(page.getByTestId('thread-view')).toBeVisible({ timeout: 30_000 });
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

  test('a short result is shown as the text the command printed, with its exit code', async () => {
    const row = await run('printf "first line\\nsecond line\\n"; exit 1');
    const out = row.getByTestId('tool-output');
    await expect(out).toHaveText('first line\nsecond line\n', { useInnerText: true });
    // Not the JSON it travelled in.
    await expect(out).not.toContainText('"output"');
    await expect(out).not.toContainText('\\n');
    await expect(row.getByTestId('tool-exit-code')).toHaveText('exit 1');
    await expect(row.getByTestId('tool-command')).toContainText('$ printf "first line\\nsecond line\\n"; exit 1');
    // Nothing is hidden, so nothing is said about it.
    await expect(row.getByTestId('tool-output-note')).toHaveCount(0);

    await row.getByTestId('tool-copy-output').click();
    await expect.poll(clipboardText).toBe('first line\nsecond line\n');
  });

  test('a long result says how much is shown, and "Show all" shows the rest', async () => {
    const row = await run('seq 1 2000'); // 8,893 characters: the thread shows the first 6,000
    const out = row.getByTestId('tool-output');
    const note = row.getByTestId('tool-output-note');
    await expect(note).toContainText('Showing the first 6,000 of 8,893 characters.');
    await expect(out).not.toContainText('\n2000\n');

    await row.getByTestId('tool-show-all').click();
    await expect(out).toHaveText(numbers(2000), { useInnerText: true });
    await expect(note).toContainText('All 8,893 characters.');

    await row.getByTestId('tool-show-less').click();
    await expect(note).toContainText('Showing the first 6,000 of 8,893 characters.');

    // Copy gives everything whatever is on screen.
    await row.getByTestId('tool-copy-output').click();
    await expect.poll(clipboardText).toBe(numbers(2000));
  });

  test('a result the daemon shortened says so, and the full output can be fetched', async () => {
    const row = await run('seq 1 20000'); // 108,894 characters: the daemon sends the start and the end only
    const out = row.getByTestId('tool-output');
    const note = row.getByTestId('tool-output-note');
    await expect(note).toContainText('Shortened to keep the thread light: part of this output is left out.');
    await expect(out).not.toContainText('\n10000\n');
    if (process.env.AGENTC_SHOT_DIR) {
      await row.scrollIntoViewIfNeeded();
      await page.screenshot({ path: path.join(process.env.AGENTC_SHOT_DIR, 'tool-output-shortened.png') });
    }

    await row.getByTestId('tool-show-full').click();
    await expect(note).toContainText('All 108,894 characters.', { timeout: 20_000 });
    await expect(out).toHaveText(numbers(20000), { useInnerText: true });
  });

  test('a picture attached to a message is shown in the thread, and a click shows it large', async () => {
    // A 1×1 PNG and a text file, attached the way the paperclip button attaches them.
    const png = path.join(projectDir, 'screenshot of the bug.png');
    fs.writeFileSync(png, Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==', 'base64'));
    const notes = path.join(projectDir, 'notes.txt');
    fs.writeFileSync(notes, 'what I saw\n');
    await page.getByTestId('composer-attach-input').setInputFiles([png, notes]);
    await expect(page.getByTestId('composer-attachment-chip')).toHaveCount(2);
    const before = await page.getByTestId('user-message').count();
    await composer().fill('This is what it looks like');
    await page.getByTestId('composer-send-btn').click();
    await expect(page.getByTestId('user-message')).toHaveCount(before + 1, { timeout: 30_000 });
    await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });

    const mine = page.getByTestId('user-message').last();
    await expect(mine).toContainText('This is what it looks like');
    // The picture is fetched from the host and drawn, not just named.
    const thumb = mine.getByTestId('attachment-image');
    await expect(thumb).toHaveCount(1);
    await expect(thumb).toHaveAttribute('data-loaded', '1', { timeout: 20_000 });
    await expect.poll(() => thumb.locator('img').evaluate((el) => (el as HTMLImageElement).naturalWidth)).toBe(1);
    await expect(thumb).toHaveAttribute('title', 'screenshot of the bug.png');
    // The text file is still named; the picture is not named a second time.
    await expect(mine.getByTestId('user-attachment-chip')).toHaveText(['notes.txt']);

    await thumb.click();
    const large = page.getByTestId('attachment-image-large');
    await expect(large).toBeVisible();
    await expect(large).toContainText('screenshot of the bug.png');
    if (process.env.AGENTC_SHOT_DIR) await page.screenshot({ path: path.join(process.env.AGENTC_SHOT_DIR, 'attachment-large.png') });
    await page.keyboard.press('Escape');
    await expect(large).toHaveCount(0);
    // Escape closed the picture only: the thread is still there.
    await expect(page.getByTestId('thread-view')).toBeVisible();
    if (process.env.AGENTC_SHOT_DIR) await page.screenshot({ path: path.join(process.env.AGENTC_SHOT_DIR, 'attachment-thumb.png') });
  });

  test('Copy on a shortened result copies the whole output without showing it first', async () => {
    const row = await run('seq 1 15000');
    await expect(row.getByTestId('tool-output-note')).toContainText('Shortened to keep the thread light');
    await row.getByTestId('tool-copy-output').click();
    await expect.poll(clipboardText, { timeout: 20_000 }).toBe(numbers(15000));
  });
});
