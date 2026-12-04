import fs from 'node:fs';
import { _electron as electron, chromium, expect, test, type Browser, type BrowserContext, type ElectronApplication, type Page } from '@playwright/test';
import { appToLaunch } from './app';
import { createHermeticDaemon, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

/**
 * A share link, opened the way its receiver opens it: in a browser, with nothing installed and nothing paired.
 *
 * The owner works in the laptop app against a real daemon. The links are made over the daemon's own socket (as
 * `agentc share` does) and opened in Chrome. The test agent thinks before every answer ("Analyzing prompt ...")
 * and, for "[bash:ls]" in a message, runs a pretend command whose output starts with "simulated output for":
 * neither is something that was said, and a link that shows what was said must show neither.
 */

const THOUGHT = 'Analyzing prompt';
const TOOL_OUTPUT = 'simulated output for';

interface Link {
  id: string;
  url: string;
  local?: boolean;
}

let daemon: HermeticDaemon;
let configDir: string;
let projectDir: string;
let app: ElectronApplication;
let owner: Page;
let browser: Browser;
let threadId = '';
const contexts: BrowserContext[] = [];

const composer = () => owner.getByTestId('composer-textarea');

async function ownerSends(text: string): Promise<void> {
  const before = await owner.getByTestId('user-message').count();
  await composer().fill(text);
  await owner.getByTestId('composer-send-btn').click();
  await expect(owner.getByTestId('user-message')).toHaveCount(before + 1, { timeout: 30_000 });
  await expect(owner.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
}

const makeLink = (more: Record<string, unknown> = {}) =>
  daemon.local<Link>('POST', '/local/shares/create', { session: threadId, ...more });

/** Opens a link as its receiver would. What the page complains about, and what it asks other servers for, is kept. */
async function openLink(url: string, phone = false): Promise<{ page: Page; problems: string[]; elsewhere: string[] }> {
  const context = await browser.newContext(
    phone
      ? { viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true }
      : { viewport: { width: 1280, height: 800 } },
  );
  contexts.push(context);
  const page = await context.newPage();
  const problems: string[] = [];
  const elsewhere: string[] = [];
  const origin = new URL(url).origin;
  page.on('console', (m) => {
    if (m.type() === 'error') problems.push(m.text());
  });
  page.on('pageerror', (e) => problems.push(String(e)));
  page.on('request', (r) => {
    const u = r.url();
    if (!u.startsWith(origin) && !u.startsWith(origin.replace(/^http/, 'ws')) && !u.startsWith('data:') && !u.startsWith('blob:')) elsewhere.push(u);
  });
  await page.goto(url);
  return { page, problems, elsewhere };
}

test.describe.serial('a share link in a browser', () => {
  test.beforeAll(async () => {
    configDir = makeE2ETempDir('sharepage-cfg');
    projectDir = makeE2ETempDir('sharepage-proj');
    daemon = await createHermeticDaemon('sharepage');
    await daemon.start();
    app = await electron.launch({
      ...appToLaunch(),
      env: { ...process.env, AGENTC_DESKTOP_TEST: '1', AGENTC_DESKTOP_CONFIG_DIR: configDir, AGENTC_LOCAL_SOCK: daemon.socketPath },
    });
    owner = await app.firstWindow();
    await owner.waitForLoadState('domcontentloaded');
    await owner.setViewportSize({ width: 1366, height: 768 });
    await owner.getByTestId('empty-pair-btn').click();
    await owner.getByTestId('one-click-local-pair-btn').click();
    await expect(owner.getByTestId('pair-modal')).toBeHidden();
    await owner.locator('[data-testid^="host-chip-"]').first().waitFor();
    await owner.getByTestId('draft-cwd-input').fill(projectDir);
    // The owner's thread: one question, answered after a pretend command.
    await owner.getByTestId('model-picker-btn').click();
    await owner.getByRole('button', { name: 'Fake ACP', exact: true }).click();
    await owner.keyboard.press('Escape');
    await composer().fill('Please look. [bash:ls]');
    await owner.getByTestId('composer-send-btn').click();
    await expect(owner.getByTestId('agent-message').first()).toBeVisible({ timeout: 30_000 });
    await expect(owner.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
    const row = await owner.locator('[data-testid^="thread-row-"]').first().getAttribute('data-testid');
    threadId = (row || '').replace('thread-row-', '');
    expect(threadId).not.toBe('');
    // The system's Chrome where there is one; else the browser that comes with the test tool.
    browser = await chromium.launch({ channel: 'chrome' }).catch(() => chromium.launch());
  });

  test.afterEach(async () => {
    for (const c of contexts.splice(0)) await c.close().catch(() => {});
  });

  test.afterAll(async () => {
    await browser?.close().catch(() => {});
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
    for (const d of [configDir, projectDir]) fs.rmSync(d, { recursive: true, force: true });
  });

  test('a link to read shows what was said, as it happens, and nothing else', async () => {
    const link = await makeLink({ label: 'Riya' });
    const { page, problems, elsewhere } = await openLink(link.url);

    await expect(page.getByTestId('share-access')).toHaveText('Read only');
    await expect(page.getByTestId('share-status')).toContainText('Live');
    await expect(page.getByTestId('user-message')).toHaveText(/Please look\. \[bash:ls\]/);
    await expect(page.getByTestId('agent-message')).toContainText('Ran ls.');
    // That the assistant did something in between is shown; what it did is not, and cannot be opened.
    await expect(page.getByTestId('work-log-summary')).toContainText('2 steps');
    await expect(page.getByTestId('work-log-toggle')).toHaveCount(0);
    const text = await page.locator('body').innerText();
    expect(text).not.toContain(THOUGHT);
    expect(text).not.toContain(TOOL_OUTPUT);
    expect(text).not.toContain(projectDir);
    // Nothing to write in, and none of what the owner can do with a message.
    await expect(page.getByTestId('share-composer')).toHaveCount(0);
    await expect(page.getByTestId('share-readonly')).toBeVisible();
    await page.getByTestId('user-message').hover();
    await expect(page.getByRole('button', { name: 'Copy' }).first()).toBeVisible();
    for (const name of ['Fork', 'Rewind', 'Cite', 'Revert']) {
      await expect(page.getByRole('button', { name, exact: true })).toHaveCount(0);
    }

    // What the owner says next appears by itself.
    await ownerSends('And again. [bash:whoami]');
    await expect(page.getByTestId('user-message')).toHaveCount(2);
    await expect(page.getByTestId('agent-message').last()).toContainText('Ran whoami.');
    expect(await page.locator('body').innerText()).not.toContain(TOOL_OUTPUT);
    await expect(page).toHaveTitle(/shared session/);
    await page.screenshot({ path: test.info().outputPath('share-read.png') });

    // The page is content with itself, and asked nobody but the daemon for anything.
    expect(problems, 'errors on the page').toEqual([]);
    expect(elsewhere, 'requests to other servers').toEqual([]);
  });

  test('it fits a phone', async () => {
    const link = await makeLink();
    const { page, problems } = await openLink(link.url, true);
    await expect(page.getByTestId('agent-message').first()).toBeVisible();
    const fit = await page.evaluate(() => ({ wide: document.documentElement.scrollWidth, screen: window.innerWidth }));
    expect(fit.wide, 'nothing sticks out sideways').toBeLessThanOrEqual(fit.screen);
    await expect(page.getByTestId('share-access')).toBeVisible();
    await page.screenshot({ path: test.info().outputPath('share-read-phone.png') });
    expect(problems).toEqual([]);
  });

  test('a link that shows everything shows the thread as its owner sees it, still without the owner\'s buttons', async () => {
    const link = await makeLink({ show: 'all' });
    const { page, problems } = await openLink(link.url);
    await page.getByTestId('work-log-toggle').first().click();
    await expect(page.getByText('Thinking').first()).toBeVisible();
    await page.getByText('Thinking').first().click();
    await expect(page.locator('body')).toContainText(THOUGHT);
    await expect(page.locator('body')).toContainText('ls');
    for (const name of ['Fork', 'Rewind', 'Cite', 'Revert']) {
      await expect(page.getByRole('button', { name, exact: true })).toHaveCount(0);
    }
    await expect(page.getByTestId('share-composer')).toHaveCount(0);
    await page.screenshot({ path: test.info().outputPath('share-read-all.png') });
    expect(problems).toEqual([]);
  });

  test('a link to write to the assistant: what is sent goes out under the name on the link', async () => {
    const link = await makeLink({ label: 'Riya', prompt: 'direct' });
    const { page, problems } = await openLink(link.url);
    await expect(page.getByTestId('share-access')).toHaveText('You can send messages');
    await expect(page.getByTestId('share-composer-note')).toContainText('as Riya');
    const before = await page.getByTestId('user-message').count();

    await page.getByTestId('share-composer').fill('Hello from the browser');
    await page.getByTestId('share-send').click();
    await expect(page.getByTestId('user-message')).toHaveCount(before + 1);
    await expect(page.getByTestId('user-message').last()).toContainText('Hello from the browser');
    await expect(page.getByTestId('message-from').last()).toHaveText('You');
    // The assistant was told whose words these are (the test agent repeats what it was given).
    await expect(page.getByTestId('agent-message').last()).toContainText('This message is from Riya');
    await expect(page.getByTestId('share-composer')).toHaveValue('');
    // The owner sees who it was.
    await expect(owner.getByTestId('message-from').last()).toHaveText('Riya · through a shared link');
    await expect(owner.getByTestId('user-message').last()).toContainText('Hello from the browser');

    // The assistant's question, answered from the page.
    await page.waitForTimeout(1600); // one message at a time
    await page.getByTestId('share-composer').fill('[question]');
    await page.keyboard.press('Enter');
    const question = page.getByTestId('share-question');
    await expect(question).toContainText('Which test mode should we use?');
    await question.getByRole('button', { name: /Full/ }).click();
    await page.getByTestId('share-answer').click();
    await expect(question).toHaveCount(0);
    await expect(page.getByTestId('agent-message').last()).toContainText('Received your answer');
    await expect(page.getByTestId('agent-message').last()).toContainText('Full');

    // A long turn can be stopped from the page.
    await page.waitForTimeout(1600);
    await page.getByTestId('share-composer').fill('[slow:20000] take your time');
    await page.getByTestId('share-send').click();
    await expect(page.getByTestId('share-status')).toContainText('The assistant is working');
    await page.getByTestId('share-stop').click();
    await expect(page.getByTestId('share-stop')).toHaveCount(0);
    await expect(page.getByTestId('share-status')).toContainText('Live');
    await page.screenshot({ path: test.info().outputPath('share-write.png') });
    expect(problems).toEqual([]);
  });

  test('a link that was revoked, has a wrong key or never was says so and shows nothing', async () => {
    const link = await makeLink();
    const { page } = await openLink(link.url);
    await expect(page.getByTestId('agent-message').first()).toBeVisible();

    // Revoked while it is open: the reader is told, and nothing more arrives.
    await daemon.local('POST', '/local/shares/revoke', { id: link.id });
    await expect(page.getByTestId('share-ended')).toContainText('This link was revoked.');
    await expect(page.getByTestId('share-status')).toContainText('This link has ended');
    await ownerSends('Said after the link ended');
    await page.waitForTimeout(500);
    await expect(page.locator('body')).not.toContainText('Said after the link ended');

    // Opened again, it is like a link that never was.
    await page.reload();
    await expect(page.getByTestId('share-message')).toContainText('This link does not work');
    await expect(page.getByTestId('user-message')).toHaveCount(0);

    const good = await makeLink();
    const flipped = good.url.slice(0, -1) + (good.url.endsWith('A') ? 'B' : 'A');
    for (const bad of [flipped, good.url.replace(/#.*/, ''), good.url.replace(/\/s\/[^#]+/, '/s/AAAAAAAAAAAA')]) {
      const { page: p } = await openLink(bad);
      await expect(p.getByTestId('share-message')).toContainText('This link does not work');
      await expect(p.getByTestId('user-message')).toHaveCount(0);
    }
  });

  test('the page finds its way back when the connection drops', async () => {
    const link = await makeLink();
    const { page } = await openLink(link.url);
    const before = await page.getByTestId('user-message').count();
    await daemon.stop({ keepTerminals: true });
    await expect(page.getByTestId('share-status')).toContainText('Connection lost', { timeout: 20_000 });
    // What was there stays on the page.
    await expect(page.getByTestId('user-message')).toHaveCount(before);
    await daemon.start();
    await expect(page.getByTestId('share-status')).toContainText('Live', { timeout: 40_000 });
    await expect(owner.getByTestId('composer-textarea')).toBeEnabled({ timeout: 40_000 });
    await ownerSends('Said after the daemon came back');
    await expect(page.getByTestId('user-message').last()).toContainText('Said after the daemon came back', { timeout: 30_000 });
  });
});
