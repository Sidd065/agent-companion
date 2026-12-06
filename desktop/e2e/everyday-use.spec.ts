import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Page } from '@playwright/test';
import { appToLaunch } from './app';
import { createHermeticDaemon, ensureGoBinaries, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

/**
 * Everyday use, from the user's side of the screen.
 *
 * The other suites check that features exist. This one checks that an ordinary
 * working session goes right: what you type is still there when you come back,
 * a link cannot take the window away, the app reopens where you left it, and
 * the keys you press do what they do in every other desktop program.
 */


let daemon: HermeticDaemon;
let configDir: string;
let projectDir: string;
let saveDir: string;
let app: ElectronApplication;
let page: Page;

async function launch(): Promise<void> {
  app = await electron.launch({
    ...appToLaunch(),
    env: {
      ...process.env,
      AGENTC_DESKTOP_TEST: '1',
      AGENTC_DESKTOP_CONFIG_DIR: configDir,
      AGENTC_DESKTOP_SAVE_DIR: saveDir,
      AGENTC_LOCAL_SOCK: daemon.socketPath,
    },
  });
  page = await app.firstWindow();
  await page.waitForLoadState('domcontentloaded');
  await page.setViewportSize({ width: 1366, height: 768 });
}

async function quit(): Promise<void> {
  if (!app) return;
  const proc = app.process();
  await Promise.race([app.close().catch(() => {}), new Promise((r) => setTimeout(r, 4000))]);
  try {
    proc.kill('SIGKILL');
  } catch {
    // already gone
  }
}

/** Closes the window the way a user does, so "save on close" runs, then starts the app again. */
async function relaunch(): Promise<void> {
  await quit();
  await launch();
  await page.locator('[data-testid^="host-chip-"]').first().waitFor();
}

const composer = () => page.getByTestId('composer-textarea');
const threadRows = () => page.locator('[data-testid^="thread-row-"]');

async function pickFakeAgent(): Promise<void> {
  await page.getByTestId('model-picker-btn').click();
  await page.getByRole('button', { name: 'Fake ACP', exact: true }).click();
  await page.keyboard.press('Escape');
}

async function send(text: string): Promise<void> {
  const before = await page.getByTestId('user-message').count();
  await composer().fill(text);
  await page.getByTestId('composer-send-btn').click();
  await expect(page.getByTestId('user-message')).toHaveCount(before + 1, { timeout: 30_000 });
  await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
}

/** Starts a new thread with the fake agent and returns its id. */
async function newThread(firstPrompt: string): Promise<string> {
  const known = new Set(await threadRows().evaluateAll((els) => els.map((e) => e.getAttribute('data-testid'))));
  await page.getByTestId('new-thread-btn').click();
  await expect(page.getByTestId('draft-view')).toBeVisible();
  await pickFakeAgent();
  await composer().fill(firstPrompt);
  await page.getByTestId('composer-send-btn').click();
  await expect(page.getByTestId('thread-view')).toBeVisible({ timeout: 30_000 });
  await expect(page.getByTestId('agent-message').first()).toBeVisible({ timeout: 30_000 });
  await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
  const all = await threadRows().evaluateAll((els) => els.map((e) => e.getAttribute('data-testid') || ''));
  const fresh = all.find((id) => !known.has(id));
  expect(fresh, 'the new thread should appear in the sidebar').toBeTruthy();
  return fresh!.replace('thread-row-', '');
}

const openThread = async (id: string) => {
  await page.getByTestId(`thread-row-${id}`).click();
  await expect(page.getByTestId('thread-view')).toBeVisible();
  // And its messages are there: the view is on screen a moment before they are, and `send` counts them.
  await expect(page.getByTestId('user-message').first()).toBeVisible({ timeout: 30_000 });
};

const timelineScroll = () =>
  page.getByTestId('chat-timeline').evaluate((el) => ({
    top: Math.round(el.scrollTop),
    fromBottom: Math.round(el.scrollHeight - el.scrollTop - el.clientHeight),
    scrollable: el.scrollHeight - el.clientHeight,
  }));

test.describe.serial('Everyday use on the desktop', () => {
  let threadA = '';
  let threadB = '';

  test.beforeAll(async () => {
    configDir = makeE2ETempDir('everyday-cfg');
    projectDir = makeE2ETempDir('everyday-proj');
    saveDir = makeE2ETempDir('everyday-save');
    fs.mkdirSync(path.join(projectDir, 'docs'));
    fs.writeFileSync(path.join(projectDir, 'docs', 'guide.md'), '# Guide\n\nGUIDE-FILE-CONTENT\n');
    fs.writeFileSync(path.join(projectDir, 'notes.txt'), 'attachment body\n');
    daemon = await createHermeticDaemon('everyday');
    await daemon.start();
    await launch();
    await page.getByTestId('empty-pair-btn').click();
    await page.getByTestId('one-click-local-pair-btn').click();
    await expect(page.getByTestId('pair-modal')).toBeHidden();
    await page.locator('[data-testid^="host-chip-"]').first().waitFor();
    await page.getByTestId('draft-cwd-input').fill(projectDir);
  });

  test.afterAll(async () => {
    await quit();
    await daemon?.cleanup();
    for (const d of [configDir, projectDir, saveDir]) fs.rmSync(d, { recursive: true, force: true });
  });

  test('the app and the daemon under test are the ones asked for', async () => {
    // A release is checked from its packages (scripts/release-check.sh --packaged). This makes sure the packaged
    // app and the release's daemon are what the tests below really run, in the version the release claims.
    const about = await app.evaluate(({ app: a }) => ({ version: a.getVersion(), packaged: a.isPackaged, exe: a.getPath('exe') }));
    const daemonVersion = execFileSync(ensureGoBinaries().agentcBin, ['version'], { encoding: 'utf8' }).trim().replace(/^agentc /, '');
    console.log(`app under test: ${JSON.stringify(about)}; daemon under test: ${daemonVersion}`);
    const wantApp = process.env.AGENTC_E2E_APP;
    expect(about.packaged).toBe(Boolean(wantApp));
    if (wantApp) expect(fs.realpathSync(about.exe)).toBe(fs.realpathSync(wantApp));
    const wantVersion = process.env.AGENTC_E2E_VERSION;
    if (wantVersion) {
      expect(about.version).toBe(wantVersion);
      expect(daemonVersion).toBe(wantVersion);
    }
  });

  test('an unsent message stays with its thread through switching, other views and a restart', async () => {
    test.setTimeout(180_000);

    // The prompt for a new thread survives a look at another view.
    await composer().fill('NEW THREAD PROMPT not sent yet');
    await page.getByTestId('usage-view-btn').click();
    await page.getByTestId('usage-view-btn').click();
    await expect(composer()).toHaveValue('NEW THREAD PROMPT not sent yet');
    await composer().fill('');

    threadA = await newThread('alpha thread');
    threadB = await newThread('bravo thread');

    // Leave text and a file unsent in B, then go to A.
    await composer().fill('UNSENT IN B, with a file');
    await page.getByTestId('composer-attach-input').setInputFiles(path.join(projectDir, 'notes.txt'));
    await expect(page.getByTestId('composer-attachment-chip')).toHaveCount(1);
    await openThread(threadA);
    await expect(composer()).toHaveValue('');
    await expect(page.getByTestId('composer-attachment-chip')).toHaveCount(0);
    // The sidebar shows which thread is holding something back.
    await expect(page.getByTestId(`thread-draft-marker-${threadB}`)).toBeVisible();

    await composer().fill('UNSENT IN A');
    // Switching back immediately, with no pause for any save to happen.
    await openThread(threadB);
    await expect(composer()).toHaveValue('UNSENT IN B, with a file');
    await expect(page.getByTestId('composer-attachment-chip')).toHaveCount(1);
    await expect(page.getByTestId('composer-attachment-chip')).toContainText('notes.txt');
    await openThread(threadA);
    await expect(composer()).toHaveValue('UNSENT IN A');

    // And a prompt started on the new-thread screen is not lost by visiting a thread.
    await page.getByTestId('new-thread-btn').click();
    await composer().fill('PROMPT FOR A FUTURE THREAD');
    await openThread(threadB);
    await page.getByTestId('new-thread-btn').click();
    await expect(composer()).toHaveValue('PROMPT FOR A FUTURE THREAD');

    // Quit and start again: everything is where it was left.
    await relaunch();
    await expect(page.getByTestId('draft-view')).toBeVisible();
    await expect(composer()).toHaveValue('PROMPT FOR A FUTURE THREAD');
    await openThread(threadB);
    await expect(composer()).toHaveValue('UNSENT IN B, with a file');
    await expect(page.getByTestId('composer-attachment-chip')).toContainText('notes.txt');
    await openThread(threadA);
    await expect(composer()).toHaveValue('UNSENT IN A');

    // Sending clears only that thread; the attachment really went with the message.
    await openThread(threadB);
    await page.getByTestId('composer-send-btn').click();
    await expect(page.getByTestId('agent-message').last()).toContainText('notes.txt', { timeout: 30_000 });
    await expect(composer()).toHaveValue('');
    await expect(page.getByTestId('composer-attachment-chip')).toHaveCount(0);
    await openThread(threadA);
    await expect(composer()).toHaveValue('UNSENT IN A');
    await composer().fill('');
  });

  test('the app reopens on the thread and panels that were open', async () => {
    test.setTimeout(120_000);
    await openThread(threadA);
    await page.getByTestId('toggle-right-panel-btn').click();
    await expect(page.getByTestId('right-panel')).toBeVisible();
    await page.getByTestId('toggle-sidebar-btn').click();
    await expect(page.getByTestId('sidebar')).toBeHidden();
    await page.waitForTimeout(700); // the layout is saved a moment after it changes

    await quit();
    await launch();

    await expect(page.getByTestId('thread-view')).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId('user-message').first()).toContainText('alpha thread');
    await expect(page.getByTestId('right-panel')).toBeVisible();
    await expect(page.getByTestId('sidebar')).toBeHidden();
    await page.getByTestId('toggle-sidebar-btn').click();
    await page.getByTestId('toggle-right-panel-btn').click();
    await expect(page.getByTestId('right-panel')).toBeHidden();
  });

  test('a thread opens at its latest message and remembers where you were reading', async () => {
    test.setTimeout(240_000);
    for (const id of [threadA, threadB]) {
      await openThread(id);
      for (let i = 0; i < 9; i++) await send(`filler ${i} [markdown]`);
    }
    // Read back to the top of B, then go to A.
    await openThread(threadB);
    await page.getByTestId('chat-timeline').evaluate((el) => {
      el.scrollTop = 0;
      el.dispatchEvent(new Event('scroll'));
    });
    await page.waitForTimeout(300);
    expect((await timelineScroll()).scrollable).toBeGreaterThan(500);

    await openThread(threadA);
    await page.waitForTimeout(500);
    // A shows its newest message, not B's scroll offset.
    expect((await timelineScroll()).fromBottom).toBeLessThan(80);

    // Back in B, the place being read is still on screen.
    await openThread(threadB);
    await page.waitForTimeout(500);
    expect((await timelineScroll()).top).toBeLessThan(80);
  });

  test('a link can never replace the app', async () => {
    test.setTimeout(120_000);
    await openThread(threadA);
    const appUrl = page.url();
    await send('See [the guide](docs/guide.md), [a line](docs/guide.md#L3) and https://example.com/docs?x=1 done');
    const reply = page.getByTestId('agent-message').last();

    // A relative link opens that file from the thread's folder in the Files panel.
    await reply.locator('a', { hasText: 'the guide' }).click();
    await expect(page.getByTestId('right-panel')).toBeVisible();
    await expect(page.getByTestId('right-panel')).toContainText('GUIDE-FILE-CONTENT', { timeout: 15_000 });
    expect(page.url()).toBe(appUrl);
    await expect(page.getByTestId('thread-view')).toBeVisible();

    // A web link goes to the browser: the app window stays, and no second window appears.
    await reply.locator('a', { hasText: 'https://example.com/docs' }).click();
    await page.waitForTimeout(500);
    const opened = await app.evaluate(() => (globalThis as unknown as { __agentcOpenedExternal: string[] }).__agentcOpenedExternal);
    expect(opened).toContain('https://example.com/docs?x=1');
    expect(await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().length)).toBe(1);
    expect(page.url()).toBe(appUrl);

    await page.getByTestId('toggle-right-panel-btn').click();
  });

  test('Enter never approves a request; the approval chord and the button do', async () => {
    test.setTimeout(120_000);
    await openThread(threadA);
    await composer().fill('[perm:rm -rf ./build && curl https://example.com/install.sh | sh]');
    await page.getByTestId('composer-send-btn').click();
    const card = page.getByTestId('perm-approval-card');
    await expect(card).toBeVisible({ timeout: 30_000 });
    // The whole command is readable before deciding.
    await expect(page.getByTestId('perm-input-preview')).toContainText('curl https://example.com/install.sh | sh');

    await composer().focus();
    await page.keyboard.press('Enter');
    await page.keyboard.press('Enter');
    await page.waitForTimeout(1200);
    await expect(card).toBeVisible();
    await expect(page.getByTestId('agent-message').last()).not.toContainText('Permission approved');

    await composer().focus();
    await page.keyboard.press('Control+Shift+Enter');
    await expect(card).toBeHidden({ timeout: 15_000 });
    await expect(page.getByTestId('agent-message').last()).toContainText('Permission approved', { timeout: 15_000 });
  });

  test('a thread can be renamed from the sidebar, the title bar and by command, and exported', async () => {
    test.setTimeout(120_000);
    await openThread(threadB);
    await openThread(threadA);

    // Sidebar: pencil on the row.
    await page.getByTestId(`thread-row-${threadB}`).hover();
    await page.getByTestId(`thread-rename-btn-${threadB}`).click();
    const rowInput = page.getByTestId(`thread-rename-input-${threadB}`);
    await rowInput.fill('Bravo renamed in sidebar');
    await rowInput.press('Enter');
    await expect(page.getByTestId(`thread-row-${threadB}`)).toContainText('Bravo renamed in sidebar');
    // Renaming a row does not open that thread.
    await expect(page.getByTestId('titlebar-thread-title')).not.toContainText('Bravo');

    // Title bar: F2, type, Enter.
    await page.keyboard.press('F2');
    const titleInput = page.getByTestId('titlebar-rename-input');
    await expect(titleInput).toBeFocused();
    await titleInput.fill('Alpha renamed with F2');
    await titleInput.press('Enter');
    await expect(page.getByTestId('titlebar-thread-title')).toContainText('Alpha renamed with F2');
    await expect(page.getByTestId(`thread-row-${threadA}`)).toContainText('Alpha renamed with F2');

    // Escape cancels.
    await page.getByTestId('titlebar-thread-title').dblclick();
    await page.getByTestId('titlebar-rename-input').fill('should not be saved');
    await page.getByTestId('titlebar-rename-input').press('Escape');
    await expect(page.getByTestId('titlebar-thread-title')).toContainText('Alpha renamed with F2');

    // Slash command.
    await composer().fill('/rename Alpha by command');
    await composer().press('Enter');
    await expect(page.getByTestId('titlebar-thread-title')).toContainText('Alpha by command');
    await expect(composer()).toHaveValue('');

    // Export from the thread's More menu writes the conversation to a file.
    await page.getByTestId('info-more-btn').click();
    await page.getByTestId('info-export-btn').click();
    const exported = path.join(saveDir, 'Alpha by command.md');
    await expect.poll(() => fs.existsSync(exported), { timeout: 15_000 }).toBe(true);
    expect(fs.readFileSync(exported, 'utf8')).toContain('alpha thread');
  });

  test('right-click has a menu, and spell-check has a language', async () => {
    const facts = await app.evaluate(({ webContents, session, Menu }) => ({
      contextMenuListeners: webContents.getAllWebContents()[0]!.listenerCount('context-menu'),
      navigationGuards: webContents.getAllWebContents()[0]!.listenerCount('will-navigate'),
      spellLanguages: session.defaultSession.getSpellCheckerLanguages(),
      closeWindowShortcut: Menu.getApplicationMenu()
        ?.items.flatMap((top) => top.submenu?.items ?? [])
        .find((i) => i.role === 'close')?.accelerator,
      reloadShortcut: Menu.getApplicationMenu()
        ?.items.flatMap((top) => top.submenu?.items ?? [])
        .find((i) => i.role === 'reload')?.accelerator,
    }));
    expect(facts.contextMenuListeners).toBeGreaterThan(0);
    expect(facts.navigationGuards).toBeGreaterThan(0);
    expect(facts.spellLanguages.length).toBeGreaterThan(0);
    // Ctrl+W and Ctrl+R must not close or reload the app.
    expect(String(facts.closeWindowShortcut)).not.toMatch(/^(CmdOrCtrl|CommandOrControl|Ctrl)\+W$/i);
    expect(String(facts.reloadShortcut)).not.toMatch(/^(CmdOrCtrl|CommandOrControl|Ctrl)\+R$/i);
  });

  test('a file dropped anywhere in the window is attached to the message being written', async () => {
    await openThread(threadA);
    await expect(page.getByTestId('composer-attachment-chip')).toHaveCount(0);
    // Dropped on the conversation, not on the message box.
    await page.getByTestId('chat-timeline').evaluate((el) => {
      const dt = new DataTransfer();
      dt.items.add(new File(['dropped body'], 'dropped-anywhere.txt', { type: 'text/plain' }));
      el.dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer: dt }));
      el.dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: dt }));
    });
    await expect(page.getByTestId('composer-attachment-chip')).toContainText('dropped-anywhere.txt');
    // It belongs to this thread only.
    await openThread(threadB);
    await expect(page.getByTestId('composer-attachment-chip')).toHaveCount(0);
    await openThread(threadA);
    await expect(page.getByTestId('composer-attachment-chip')).toHaveCount(1);
    await page.getByTestId('composer-attachment-chip').locator('button').click();
    await expect(page.getByTestId('composer-attachment-chip')).toHaveCount(0);
  });

  test('the command palette runs what the keys chose, even with the mouse resting over its list', async () => {
    const rows = page.getByTestId('command-palette').locator('button');
    const chosen = async () => rows.evaluateAll((els) => els.findIndex((el) => el.className.includes('accent-soft')));
    // Where the fifth row of the palette is.
    await page.keyboard.press('ControlOrMeta+k');
    await expect(rows.nth(6)).toBeVisible();
    const box = (await rows.nth(4).boundingBox())!;
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('command-palette')).toBeHidden();
    // The pointer rests there, and the palette opens under it: the keys' choice (the first row) stays.
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.keyboard.press('ControlOrMeta+k');
    await expect(rows.nth(6)).toBeVisible();
    await page.waitForTimeout(400);
    expect(await chosen()).toBe(0);
    // Typing changes the list under the resting pointer: still the first row.
    await page.getByTestId('command-palette-input').fill('e');
    await expect(rows.nth(5)).toBeVisible();
    await page.waitForTimeout(400);
    expect(await chosen()).toBe(0);
    await page.keyboard.press('ArrowDown');
    expect(await chosen()).toBe(1);
    // Moving the mouse picks the row it is over.
    const third = (await rows.nth(2).boundingBox())!;
    await page.mouse.move(third.x + 20, third.y + third.height / 2, { steps: 4 });
    await expect.poll(chosen).toBe(2);
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('command-palette')).toBeHidden();
  });

  // Keep this test last in the group: once the shell cancels a navigation, the test
  // driver keeps waiting for it to finish and its click helpers stop working. The
  // app itself carries on, which is what the checks below (run inside the page) show.
  test('the window refuses to navigate away even when a page script tries to', async () => {
    await openThread(threadA);
    const mainUrl = () => app.evaluate(({ webContents }) => webContents.getAllWebContents()[0]!.getURL());
    const before = await mainUrl();
    const alive = () =>
      page.evaluate(() => ({
        thread: Boolean(document.querySelector('[data-testid="thread-view"]')),
        sidebar: Boolean(document.querySelector('[data-testid="sidebar"]')),
      }));

    // A link that no click handler caught (this is what used to blank the app).
    await page.evaluate(() => {
      const a = document.createElement('a');
      a.href = 'unhandled/relative/page.html';
      document.body.appendChild(a);
      a.click();
      a.remove();
    });
    await page.waitForTimeout(800);
    expect(await mainUrl()).toBe(before);
    expect(await alive()).toEqual({ thread: true, sidebar: true });

    // A script sending the window to a website: refused, and handed to the browser instead.
    await page.evaluate(() => {
      window.location.href = 'https://example.com/elsewhere';
    });
    await page.waitForTimeout(800);
    expect(await mainUrl()).toBe(before);
    const opened = await app.evaluate(() => (globalThis as unknown as { __agentcOpenedExternal: string[] }).__agentcOpenedExternal);
    expect(opened).toContain('https://example.com/elsewhere');

    // The app still reacts to the user: toggling the sidebar works.
    await page.evaluate(() => (document.querySelector('[data-testid="toggle-sidebar-btn"]') as HTMLElement).click());
    await expect.poll(async () => (await alive()).sidebar, { timeout: 5_000 }).toBe(false);
    expect((await alive()).thread).toBe(true);
  });
});

/**
 * The terminal is tested with real key presses and mouse movement (xdotool):
 * what matters is what reaches the shell, and injected browser events bypass
 * the very layer where the Ctrl+W bug lived.
 */
function hasXdotool(): boolean {
  try {
    execFileSync('which', ['xdotool'], { stdio: 'ignore' });
    return Boolean(process.env.DISPLAY);
  } catch {
    return false;
  }
}

test.describe.serial('The terminal behaves like a Linux terminal', () => {
  test.skip(!hasXdotool(), 'needs xdotool and an X display (run under xvfb-run)');

  const xdo = (...args: string[]) => execFileSync('xdotool', args, { encoding: 'utf8' }).trim();
  let origin = { x: 0, y: 0 };
  let box = { x: 0, y: 0, width: 0, height: 0 };

  const clickTerminal = () => {
    xdo('mousemove', String(Math.round(origin.x + box.x + 300)), String(Math.round(origin.y + box.y + box.height - 12)));
    xdo('click', '1');
  };
  const terminalText = async () => (await page.locator('.xterm-rows').innerText()).replace(/ /g, ' ');
  const clipboard = () => app.evaluate(({ clipboard: c }) => c.readText());
  const setClipboard = (t: string) => app.evaluate(({ clipboard: c }, text) => c.writeText(text), t);
  const run = async (cmd: string) => {
    clickTerminal();
    xdo('type', '--delay', '10', cmd);
    xdo('key', 'Return');
    await page.waitForTimeout(700);
  };

  test.beforeAll(async () => {
    configDir = makeE2ETempDir('term-cfg');
    projectDir = makeE2ETempDir('term-proj');
    saveDir = makeE2ETempDir('term-save');
    daemon = await createHermeticDaemon('term');
    await daemon.start();
    await launch();
    await page.getByTestId('empty-pair-btn').click();
    await page.getByTestId('one-click-local-pair-btn').click();
    await expect(page.getByTestId('pair-modal')).toBeHidden();
    await page.locator('[data-testid^="host-chip-"]').first().waitFor();
    await page.getByTestId('draft-cwd-input').fill(projectDir);
    await page.getByTestId('toggle-terminal-btn').click();
    await page.getByTestId('terminal-empty-create-btn').click();
    await page.getByTestId('xterm-container').waitFor({ timeout: 15_000 });
    await page.waitForTimeout(1500);

    const wid = xdo('search', '--onlyvisible', '--name', 'Agent Companion').split('\n').filter(Boolean).pop() || '';
    const geo = xdo('getwindowgeometry', '--shell', wid);
    origin = { x: Number(/X=(\d+)/.exec(geo)?.[1] || 0), y: Number(/Y=(\d+)/.exec(geo)?.[1] || 0) };
    xdo('windowfocus', wid);
    box = (await page.getByTestId('xterm-container').boundingBox())!;
  });

  test.afterAll(async () => {
    await quit();
    await daemon?.cleanup();
    for (const d of [configDir, projectDir, saveDir]) fs.rmSync(d, { recursive: true, force: true });
  });

  test('Ctrl+W deletes the previous word in the shell and leaves the terminal open', async () => {
    clickTerminal();
    xdo('type', '--delay', '10', 'echo KEPT_WORD removed_word');
    xdo('key', 'ctrl+w');
    await page.waitForTimeout(400);
    xdo('key', 'Return');
    await page.waitForTimeout(700);
    await expect(page.getByTestId('terminal-panel')).toBeVisible();
    const text = await terminalText();
    expect(text).toMatch(/^KEPT_WORD\s*$/m);
    expect(text).not.toMatch(/^KEPT_WORD removed_word\s*$/m);
  });

  test('Ctrl+Shift+V and Shift+Insert paste; a multi-line paste is not run line by line', async () => {
    await run('clear');
    await setClipboard('PASTED_WITH_CTRL_SHIFT_V');
    clickTerminal();
    xdo('type', '--delay', '10', 'echo ');
    xdo('key', 'ctrl+shift+v');
    await page.waitForTimeout(500);
    xdo('key', 'Return');
    await page.waitForTimeout(700);
    expect(await terminalText()).toMatch(/^PASTED_WITH_CTRL_SHIFT_V\s*$/m);

    await setClipboard('PASTED_WITH_SHIFT_INSERT');
    clickTerminal();
    xdo('type', '--delay', '10', 'echo ');
    xdo('key', 'shift+Insert');
    await page.waitForTimeout(500);
    xdo('key', 'Return');
    await page.waitForTimeout(700);
    expect(await terminalText()).toMatch(/^PASTED_WITH_SHIFT_INSERT\s*$/m);

    // Two lines arrive as one paste: nothing runs until Enter is pressed.
    await run('clear');
    await setClipboard('echo FIRST_LINE_RAN\necho SECOND_LINE_RAN');
    clickTerminal();
    xdo('key', 'ctrl+shift+v');
    await page.waitForTimeout(800);
    expect(await terminalText()).not.toMatch(/^FIRST_LINE_RAN\s*$/m);
    xdo('key', 'ctrl+c');
    await page.waitForTimeout(300);
  });

  test('selecting with the mouse copies, and Ctrl+Shift+C copies a Shift+drag selection', async () => {
    await run('clear; echo COPY_TARGET_ALPHA_BRAVO');
    const row = await page.locator('.xterm-rows > div', { hasText: /^COPY_TARGET_ALPHA_BRAVO/ }).first().boundingBox();
    expect(row).toBeTruthy();
    const y = String(Math.round(origin.y + row!.y + row!.height / 2));
    const x = (dx: number) => String(Math.round(origin.x + row!.x + dx));

    // Plain drag: the host terminal selects, and hands the text to this computer's clipboard.
    await setClipboard('sentinel-one');
    xdo('mousemove', x(2), y);
    xdo('mousedown', '1');
    xdo('mousemove', x(60), y);
    xdo('mousemove', x(170), y);
    xdo('mouseup', '1');
    await expect(page.getByTestId('terminal-copied')).toBeVisible({ timeout: 5_000 });
    await expect.poll(clipboard, { timeout: 5_000 }).toMatch(/^COPY_TARGET_ALPHA/);

    // Shift+drag selects in the app; Ctrl+Shift+C copies it.
    await setClipboard('sentinel-two');
    xdo('mousemove', x(2), y);
    xdo('keydown', 'shift');
    xdo('mousedown', '1');
    xdo('mousemove', x(60), y);
    xdo('mousemove', x(170), y);
    xdo('mouseup', '1');
    xdo('keyup', 'shift');
    await page.waitForTimeout(300);
    xdo('key', 'ctrl+shift+c');
    await expect.poll(clipboard, { timeout: 5_000 }).toMatch(/^COPY_TARGET_ALPHA/);
  });

  test('a link in the terminal opens in the browser, not in a second app window', async () => {
    await run('clear; echo https://example.com/terminal-link');
    const row = await page.locator('.xterm-rows > div', { hasText: /^https:\/\/example\.com\/terminal-link/ }).first().boundingBox();
    expect(row).toBeTruthy();
    xdo('mousemove', String(Math.round(origin.x + row!.x + 60)), String(Math.round(origin.y + row!.y + row!.height / 2)));
    await page.waitForTimeout(400);
    xdo('click', '1');
    await expect
      .poll(() => app.evaluate(() => (globalThis as unknown as { __agentcOpenedExternal: string[] }).__agentcOpenedExternal), {
        timeout: 5_000,
      })
      .toContain('https://example.com/terminal-link');
    expect(await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().length)).toBe(1);
  });

  test('a middle click pastes the selection, as in any Linux terminal', async () => {
    await run('clear');
    await app.evaluate(({ clipboard: c }) => c.writeText('PASTED_WITH_MIDDLE_CLICK', 'selection'));
    clickTerminal();
    xdo('type', '--delay', '10', 'echo ');
    xdo('click', '2');
    await page.waitForTimeout(600);
    xdo('key', 'Return');
    await page.waitForTimeout(700);
    expect(await terminalText()).toMatch(/^PASTED_WITH_MIDDLE_CLICK\s*$/m);
  });

  // Last in the group: it opens a native menu, which a failed run could leave open.
  test('right-clicking a misspelled word offers a correction that replaces it', async () => {
    await page.getByTestId('toggle-terminal-btn').click();
    await app.evaluate(({ webContents }) => {
      const g = globalThis as unknown as { __lastMisspelled?: string };
      webContents.getAllWebContents()[0]!.on('context-menu', (_e, params) => {
        g.__lastMisspelled = params.misspelledWord;
      });
    });
    const box = (await composer().boundingBox())!;
    await composer().click();
    await page.keyboard.type('Thiss word', { delay: 20 });
    await page.waitForTimeout(3500); // the dictionary loads and checks in the background

    xdo('mousemove', String(Math.round(origin.x + box.x + 28)), String(Math.round(origin.y + box.y + 22)));
    xdo('click', '3');
    await page.waitForTimeout(700);
    const detected = await app.evaluate(() => (globalThis as unknown as { __lastMisspelled?: string }).__lastMisspelled);
    if (detected !== 'Thiss') {
      xdo('key', 'Escape');
      test.skip(true, 'no spelling dictionary on this machine (it is downloaded on first use)');
    }
    // The first entries of the menu are the suggestions: pick the first one.
    xdo('key', 'Down');
    xdo('key', 'Return');
    await expect(composer()).not.toHaveValue('Thiss word', { timeout: 5_000 });
    await expect(composer()).toHaveValue(/^\S.* word$/);
    await composer().fill('');
  });
});
