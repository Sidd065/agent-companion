import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Locator, type Page } from '@playwright/test';
import { appToLaunch } from './app';
import { createHermeticDaemon, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

/**
 * Right-click menus, from the user's side of the screen.
 *
 * The menus are the system's own, which a test cannot look into. In a test run the app hands the menu it was
 * about to show to the test instead (the same data, after the main process has checked it) and waits to be
 * told which entry was chosen. Everything else is real: the element that was clicked, the entries offered for
 * the state it is in, and what choosing one does. The last group opens the real menu, with real mouse and key
 * presses.
 */

let daemon: HermeticDaemon;
let configDir: string;
let projectDir: string;
let saveDir: string;
let app: ElectronApplication;
let page: Page;

interface Item {
  id?: string;
  label?: string;
  type?: string;
  enabled?: boolean;
  checked?: boolean;
  submenu?: Item[];
}
type Hook = { __agentcContextMenu?: { items: Item[]; choose: (id: string | null) => void } };

async function launch(extraEnv: Record<string, string> = {}): Promise<void> {
  app = await electron.launch({
    ...appToLaunch(),
    env: {
      ...process.env,
      AGENTC_DESKTOP_TEST: '1',
      AGENTC_DESKTOP_CONFIG_DIR: configDir,
      AGENTC_DESKTOP_SAVE_DIR: saveDir,
      AGENTC_LOCAL_SOCK: daemon.socketPath,
      ...extraEnv,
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

/** The menu as menuLabels() writes it: "---" between groups, "A > B" in a submenu, "(off)" when greyed out. */
function lines(items: Item[], prefix = ''): string[] {
  return items.flatMap((it) => {
    if (it.type === 'separator') return ['---'];
    const name = `${prefix}${it.label ?? ''}`;
    if (it.submenu) return lines(it.submenu, `${name} > `);
    return [`${name}${it.enabled === false ? ' (off)' : it.checked ? ' ✓' : ''}`];
  });
}

const closeMenu = () => app.evaluate(() => (globalThis as unknown as Hook).__agentcContextMenu?.choose(null));

/** Right-clicks and returns the menu that came up. */
async function menuOf(target: Locator, position?: { x: number; y: number }): Promise<string[]> {
  await closeMenu();
  await target.click({ button: 'right', position });
  let items: Item[] | null = null;
  await expect
    .poll(
      async () => {
        items = await app.evaluate(() => (globalThis as unknown as Hook).__agentcContextMenu?.items ?? null);
        return items !== null;
      },
      { timeout: 5_000, message: 'a right-click menu should come up' },
    )
    .toBe(true);
  return lines(items!);
}

/** Chooses an entry of the menu that is up, by what it says. */
async function pick(label: string): Promise<void> {
  const outcome = await app.evaluate((_electron, wanted) => {
    const menu = (globalThis as unknown as Hook).__agentcContextMenu;
    if (!menu) return 'no menu is up';
    const find = (list: Item[], prefix: string): Item | null => {
      for (const it of list) {
        if (it.type === 'separator') continue;
        const name = `${prefix}${it.label ?? ''}`;
        if (it.submenu) {
          const hit = find(it.submenu, `${name} > `);
          if (hit) return hit;
        } else if (name === wanted) return it;
      }
      return null;
    };
    const hit = find(menu.items, '');
    if (!hit) return 'no such entry';
    if (hit.enabled === false) return 'greyed out';
    menu.choose(hit.id ?? null);
    return 'chosen';
  }, label);
  expect(outcome, `"${label}"`).toBe('chosen');
}

/** Right-click, then choose. */
async function choose(target: Locator, label: string, position?: { x: number; y: number }): Promise<void> {
  await menuOf(target, position);
  await pick(label);
}

/** Whether the app asked for a menu of its own after a right-click (a text field must not get one). */
async function appMenuCameUp(target: Locator): Promise<boolean> {
  await closeMenu();
  await target.click({ button: 'right' });
  await page.waitForTimeout(400);
  const up = await app.evaluate(() => Boolean((globalThis as unknown as Hook).__agentcContextMenu));
  await closeMenu();
  await page.keyboard.press('Escape');
  return up;
}

const clipboard = () => app.evaluate(({ clipboard: c }) => c.readText());
const setClipboard = (t: string) => app.evaluate(({ clipboard: c }, text) => c.writeText(text), t);
const composer = () => page.getByTestId('composer-textarea');
const threadRows = () => page.locator('[data-testid^="thread-row-"]');
const row = (id: string) => page.getByTestId(`thread-row-${id}`);
/**
 * What the terminal shows, without any white space: a long prompt wraps the command over two rows, at a place
 * that depends on the folder's name.
 */
const terminalText = async () => (await page.locator('.xterm-rows').last().innerText()).replace(/\s+/g, '');

/**
 * A command that prints something its own text does not contain ("MENU-RAN"), so that "it is at the prompt"
 * and "it was run" can be told apart on screen.
 */
const CODE = "printf 'MENU-%s\\n' RAN";
const CLIP = "printf 'CLIP-%s\\n' RAN";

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

async function pairLocal(): Promise<void> {
  await page.getByTestId('empty-pair-btn').click();
  await page.getByTestId('one-click-local-pair-btn').click();
  await expect(page.getByTestId('pair-modal')).toBeHidden();
  await page.locator('[data-testid^="host-chip-"]').first().waitFor();
  await page.getByTestId('draft-cwd-input').fill(projectDir);
}

function makeProject(name: string): void {
  configDir = makeE2ETempDir(`${name}-cfg`);
  projectDir = makeE2ETempDir(`${name}-proj`);
  saveDir = makeE2ETempDir(`${name}-save`);
  fs.mkdirSync(path.join(projectDir, 'src'));
  fs.writeFileSync(path.join(projectDir, 'src', 'app.ts'), 'export const answer = 42;\nexport const name = "menu";\n');
  fs.writeFileSync(path.join(projectDir, 'notes.txt'), 'first line\nsecond line\n');
  fs.writeFileSync(path.join(projectDir, '.hidden-file'), 'not shown by default\n');
}

test.describe.serial('Right-click menus', () => {
  let threadA = '';
  let threadB = '';

  test.beforeAll(async () => {
    makeProject('menus');
    daemon = await createHermeticDaemon('menus');
    await daemon.start();
    await launch();
    await pairLocal();
    threadA = await newThread('the first thread');
    threadB = await newThread('the second thread');
  });

  test.afterAll(async () => {
    await quit();
    await daemon?.cleanup();
    for (const d of [configDir, projectDir, saveDir]) fs.rmSync(d, { recursive: true, force: true });
  });

  test('a thread in the list: everything that can be done with it, in one place', async () => {
    // Thread B is on screen, so A can be opened; a thread's own menu never offers to open what is open.
    expect(await menuOf(row(threadA))).toEqual([
      'Open',
      '---',
      'Rename',
      'Pin to top',
      'Settle (done for now)',
      '---',
      'New thread in this folder',
      'Fork into a new thread',
      'Hand off to another agent…',
      'Share…',
      'Continue in a terminal',
      'Compact context',
      '---',
      'Show folder in Files',
      'Export as Markdown…',
      'Copy > Title',
      'Copy > Folder path',
      'Copy > Thread ID',
      '---',
      'Archive',
      'Delete…',
    ]);
    expect((await menuOf(row(threadB)))[0]).toBe('Rename');
    await closeMenu();
  });

  test('sharing opens the dialog that makes a link to that thread', async () => {
    await choose(row(threadA), 'Share…');
    const dialog = page.getByTestId('share-dialog');
    await expect(dialog).toBeVisible();
    await expect(dialog.getByTestId('share-create-btn')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  });

  test('pinning, and taking it back from the same menu', async () => {
    await choose(row(threadA), 'Pin to top');
    await expect(page.getByTestId('sidebar').getByText('Pinned (1)')).toBeVisible();
    await expect(page.getByText('Pinned thread')).toBeVisible();
    expect(await menuOf(row(threadA))).toContain('Unpin');
    await pick('Unpin');
    await expect(page.getByTestId('sidebar').getByText('Pinned (1)')).toBeHidden();
  });

  test('renaming starts in the row, with the old title ready to be typed over', async () => {
    await choose(row(threadA), 'Rename');
    const input = page.getByTestId(`thread-rename-input-${threadA}`);
    await expect(input).toBeFocused();
    await input.fill('Renamed from the menu');
    await input.press('Enter');
    await expect(row(threadA)).toContainText('Renamed from the menu');
  });

  test('copying what identifies a thread', async () => {
    await setClipboard('nothing yet');
    await choose(row(threadA), 'Copy > Thread ID');
    await expect.poll(clipboard).toBe(threadA);
    await choose(row(threadA), 'Copy > Folder path');
    await expect.poll(clipboard).toBe(projectDir);
    await choose(row(threadA), 'Copy > Title');
    await expect.poll(clipboard).toBe('Renamed from the menu');
  });

  test('settling a thread and bringing it back', async () => {
    await choose(row(threadA), 'Settle (done for now)');
    await expect(page.getByText('Settled "Renamed from the menu"')).toBeVisible();
    // Settled threads are folded away; the menu of the folded-away row says the opposite.
    if (!(await row(threadA).isVisible())) await page.getByTestId('settled-toggle-btn').click();
    expect(await menuOf(row(threadA))).toContain('Move back to Active');
    await pick('Move back to Active');
    await expect(page.getByText('Moved "Renamed from the menu" to Active')).toBeVisible();
    expect(await menuOf(row(threadA))).toContain('Settle (done for now)');
    await closeMenu();
  });

  test('opening from the menu, and the title of the open thread has the same menu', async () => {
    await choose(row(threadA), 'Open');
    await expect(page.getByTestId('titlebar-thread-title')).toContainText('Renamed from the menu');
    const title = await menuOf(page.getByTestId('titlebar-thread-title'));
    expect(title[0]).toBe('Rename');
    expect(title[title.length - 1]).toBe('Delete…');
    await pick('Rename');
    await expect(page.getByTestId('titlebar-rename-input')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('titlebar-rename-input')).toBeHidden();
  });

  test('"Show folder in Files" and "New thread in this folder" start from where the thread works', async () => {
    await choose(row(threadA), 'Show folder in Files');
    await expect(page.getByTestId('files-panel')).toBeVisible();
    await expect(page.getByTestId('files-current-dir')).toContainText(path.basename(projectDir));
    await expect(page.getByTestId('file-tree-entry').filter({ hasText: 'notes.txt' })).toBeVisible();

    await choose(row(threadA), 'New thread in this folder');
    await expect(page.getByTestId('draft-view')).toBeVisible();
    await expect(page.getByTestId('draft-cwd-input')).toHaveValue(projectDir);
    await row(threadB).click();
    await expect(page.getByTestId('thread-view')).toBeVisible();
  });

  test('deleting asks first, and "Cancel" leaves the thread alone', async () => {
    const victim = await newThread('a thread to delete');
    await choose(row(victim), 'Delete…');
    await expect(page.getByTestId('confirm-dialog')).toBeVisible();
    await page.getByTestId('confirm-dialog-cancel').click();
    await expect(row(victim)).toBeVisible();

    await choose(row(victim), 'Delete…');
    await page.getByTestId('confirm-dialog-accept').click();
    await expect(row(victim)).toHaveCount(0);
    await row(threadB).click();
    await expect(page.getByTestId('thread-view')).toBeVisible();
  });

  test('a reply: copying it as written and as it reads, quoting it, saving it', async () => {
    await send(`Read https://example.com/docs?x=1 and **then** run:\n\n\`\`\`\n${CODE}\n\`\`\`\n\nthat is all`);
    const reply = page.getByTestId('agent-message').last();
    await expect(reply).toContainText('that is all');
    const words = reply.getByText('that is all');

    expect(await menuOf(words)).toEqual([
      'Copy reply',
      'Copy reply as plain text',
      'Quote reply in my message',
      'Save reply as a file…',
      '---',
      'Fork the thread from here',
    ]);
    await pick('Copy reply');
    await expect.poll(clipboard).toContain('**then** run:');
    expect(await clipboard()).toContain(`\`\`\`\n${CODE}\n\`\`\``);

    await choose(words, 'Copy reply as plain text');
    await expect.poll(clipboard).toContain('then run:');
    const plain = await clipboard();
    expect(plain).not.toContain('**');
    expect(plain).not.toContain('```');
    expect(plain).toContain(CODE);

    await choose(words, 'Save reply as a file…');
    // The file appears first and is filled a moment later.
    const savedReply = () => {
      const name = fs.readdirSync(saveDir).find((f) => f.endsWith('.md'));
      return name ? fs.readFileSync(path.join(saveDir, name), 'utf8') : '';
    };
    await expect.poll(savedReply).toContain(CODE);
    expect(savedReply()).toContain('**then** run:');

    await choose(words, 'Quote reply in my message');
    await expect(page.getByTestId('composer-context-chip')).toHaveCount(1);
  });

  test('what is attached to my message: a quote can become text to edit, or be removed', async () => {
    const chip = page.getByTestId('composer-context-chip').first();
    expect(await menuOf(chip)).toEqual(['Turn into text of the message', 'Copy quoted text', '---', 'Remove']);
    await pick('Turn into text of the message');
    await expect(page.getByTestId('composer-context-chip')).toHaveCount(0);
    await expect(composer()).toHaveValue(/> FakeACP reply to: Read https:\/\/example\.com\/docs/);
    await composer().fill('');

    const reply = page.getByTestId('agent-message').last();
    await choose(reply.getByText('that is all'), 'Quote reply in my message');
    await choose(page.getByTestId('composer-context-chip').first(), 'Remove');
    await expect(page.getByTestId('composer-context-chip')).toHaveCount(0);
  });

  test('a link in a reply: opened in the browser, or its address copied', async () => {
    const link = page.getByTestId('agent-message').last().locator('a', { hasText: 'https://example.com/docs' });
    const menu = await menuOf(link);
    expect(menu.slice(0, 3)).toEqual(['Open link in browser', 'Copy link address', '---']);
    await pick('Copy link address');
    await expect.poll(clipboard).toBe('https://example.com/docs?x=1');

    await choose(link, 'Open link in browser');
    await expect
      .poll(() => app.evaluate(() => (globalThis as unknown as { __agentcOpenedExternal?: string[] }).__agentcOpenedExternal ?? []))
      .toContain('https://example.com/docs?x=1');
    expect(await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().length)).toBe(1);
  });

  test('a code block in a reply: copied, quoted as code, or pasted at the terminal prompt without being run', async () => {
    const code = page.getByTestId('agent-message').last().locator('pre').first();
    const menu = await menuOf(code);
    expect(menu.slice(0, 4)).toEqual(['Copy code', 'Paste code into the terminal', 'Quote code in my message', '---']);
    await pick('Copy code');
    await expect.poll(async () => (await clipboard()).trim()).toBe(CODE);

    await choose(code, 'Quote code in my message');
    await expect(page.getByTestId('composer-context-chip')).toHaveCount(1);
    await choose(page.getByTestId('composer-context-chip').first(), 'Turn into text of the message');
    await expect.poll(() => composer().inputValue()).toContain(`\`\`\`\n${CODE}\n\`\`\``);
    await composer().fill('');

    // No terminal is open yet: the text waits for the one the user opens next.
    await choose(code, 'Paste code into the terminal');
    await expect(page.getByTestId('terminal-panel')).toBeVisible();
    await page.getByTestId('terminal-empty-create-btn').click();
    await page.getByTestId('xterm-container').waitFor({ timeout: 15_000 });
    await expect.poll(terminalText, { timeout: 15_000 }).toContain("printf'MENU-%s");
    // It is at the prompt, not run: what it prints is not there until Enter is pressed.
    await page.waitForTimeout(600);
    expect(await terminalText()).not.toContain('MENU-RAN');
    await page.keyboard.press('Enter');
    await expect.poll(terminalText, { timeout: 10_000 }).toContain('MENU-RAN');
  });

  test('inside a terminal, and on its tab', async () => {
    const term = page.getByTestId('xterm-container');
    const menu = await menuOf(term, { x: 200, y: 60 });
    expect(menu).toContain('Paste');
    expect(menu).toContain('Select everything on screen');
    expect(menu.slice(-3)).toEqual(['New terminal', 'Rename terminal…', 'End terminal…']);

    await setClipboard(CLIP);
    await pick('Paste');
    await expect.poll(terminalText, { timeout: 10_000 }).toContain("printf'CLIP-%s");
    await page.waitForTimeout(600);
    expect(await terminalText()).not.toContain('CLIP-RAN');
    await page.keyboard.press('Enter');
    await expect.poll(terminalText, { timeout: 10_000 }).toContain('CLIP-RAN');

    // Renaming, which the laptop could not do at all before.
    const tab = page.getByTestId('terminal-tab').first();
    const tabMenu = await menuOf(tab);
    expect(tabMenu[0]).toBe('Rename…');
    expect(tabMenu.slice(-2)).toEqual(['New terminal', 'End terminal…']);
    await pick('Rename…');
    const name = page.getByTestId('prompt-dialog-input');
    await expect(name).toBeFocused();
    await name.fill('build watcher');
    await name.press('Enter');
    await expect(page.getByTestId('terminal-tab').first()).toContainText('build watcher');

    // A second terminal from the menu, then ending the first: that asks before it does.
    const renamed = page.getByTestId('terminal-tab').filter({ hasText: 'build watcher' });
    await choose(renamed, 'New terminal');
    await expect(page.getByTestId('terminal-tab')).toHaveCount(2);
    await choose(renamed, 'End terminal…');
    await expect(page.getByTestId('confirm-dialog')).toBeVisible();
    await page.getByTestId('confirm-dialog-cancel').click();
    await expect(page.getByTestId('terminal-tab')).toHaveCount(2);
    await choose(renamed, 'End terminal…');
    await page.getByTestId('confirm-dialog-accept').click();
    await expect(page.getByTestId('terminal-tab')).toHaveCount(1);
    await expect(renamed).toHaveCount(0);
    await page.getByTestId('toggle-terminal-btn').click();
    await expect(page.getByTestId('terminal-panel')).toBeHidden();
  });

  test('a message of mine: copy it, fork from it, rewind to it', async () => {
    const mine = page.getByTestId('user-message').last();
    expect(await menuOf(mine)).toEqual(['Copy message', '---', 'Fork the thread from here', 'Rewind to here…']);
    await pick('Copy message');
    await expect.poll(clipboard).toContain('Read https://example.com/docs?x=1 and **then** run:');
  });

  test('a selection comes first, and only when it is in the message that was clicked', async () => {
    const reply = page.getByTestId('agent-message').last();
    const words = reply.getByText('that is all');
    // The whole line, as a triple click selects it.
    const select = () => words.evaluate((el) => window.getSelection()?.selectAllChildren(el));
    await select();
    expect(await page.evaluate(() => window.getSelection()?.toString().trim())).toBe('that is all');

    const onTheText = { x: 12, y: 8 };
    const menu = await menuOf(words, onTheText);
    expect(menu.slice(0, 3)).toEqual(['Copy selection', 'Quote selection in my message', '---']);
    // The whole reply stays within reach beside it.
    expect(menu).toContain('Quote reply in my message');
    await pick('Copy selection');
    await expect.poll(clipboard).toBe('that is all');

    await select();
    await choose(words, 'Quote selection in my message', onTheText);
    await expect(page.getByTestId('composer-context-chip')).toHaveCount(1);
    await choose(page.getByTestId('composer-context-chip').first(), 'Turn into text of the message');
    // The quote, and an empty line below it to write the answer on.
    await expect(composer()).toHaveValue(/^> that is all\n+$/);
    await composer().fill('');

    // A selection in one message is not offered in the menu of another.
    await select();
    const other = await menuOf(page.getByTestId('user-message').last(), onTheText);
    expect(other).not.toContain('Copy selection');
    await closeMenu();
    await page.evaluate(() => window.getSelection()?.removeAllRanges());
  });

  test('the steps of the work: a command, a changed file, and showing or hiding all of them', async () => {
    await send('[bash:echo STEP-COMMAND] [edit:from-menu.txt:written by the agent]');
    const timeline = page.getByTestId('chat-timeline');
    const background = await menuOf(timeline, { x: 5, y: 5 });
    expect(background).toContain('Find in this thread…');
    expect(background).toContain('Show all steps');
    expect(background[background.length - 1]).toBe('Export as Markdown…');
    await pick('Show all steps');

    const command = page.getByTestId('tool-row').filter({ hasText: 'echo STEP-COMMAND' }).last();
    await expect(command).toBeVisible();
    const commandMenu = await menuOf(command, { x: 40, y: 10 });
    expect(commandMenu).toContain('Copy command');
    expect(commandMenu).toContain('Paste command into the terminal');
    await pick('Copy command');
    await expect.poll(clipboard).toBe('echo STEP-COMMAND');

    const edit = page.getByTestId('tool-row').filter({ hasText: 'from-menu.txt' }).last();
    const editMenu = await menuOf(edit, { x: 40, y: 10 });
    expect(editMenu).toContain('Open file in Files');
    expect(editMenu).toContain('Copy file path');
    await pick('Open file in Files');
    await expect(page.getByTestId('files-panel')).toBeVisible();
    await expect(page.getByTestId('files-panel')).toContainText('written by the agent');

    await choose(timeline, 'Hide all steps', { x: 5, y: 5 });
    await expect(command).toBeHidden();

    await choose(timeline, 'Find in this thread…', { x: 5, y: 5 });
    await expect(page.getByPlaceholder('Find in thread...')).toBeFocused();
    await page.keyboard.press('Escape');
  });

  test('a file: its path in two forms, a mention, a new name, and deleting', async () => {
    const file = page.getByTestId('file-tree-entry').filter({ hasText: 'notes.txt' });
    await expect(file).toBeVisible();
    expect(await menuOf(file)).toEqual([
      'Open',
      'Mention in my message',
      '---',
      'Copy path',
      "Copy path from the thread's folder",
      'Copy name',
      '---',
      'Rename…',
      'Delete…',
    ]);
    await pick('Copy path');
    await expect.poll(clipboard).toBe(path.join(projectDir, 'notes.txt'));
    await choose(file, "Copy path from the thread's folder");
    await expect.poll(clipboard).toBe('notes.txt');

    await choose(file, 'Mention in my message');
    await expect(page.getByTestId('composer-context-chip')).toHaveCount(1);
    await choose(page.getByTestId('composer-context-chip').first(), 'Remove');

    await choose(file, 'Rename…');
    const input = page.getByTestId('files-inline-input');
    await expect(input).toHaveValue('notes.txt');
    await input.fill('renamed-by-menu.txt');
    await page.getByTestId('files-inline-submit').click();
    await expect(page.getByTestId('file-tree-entry').filter({ hasText: 'renamed-by-menu.txt' })).toBeVisible();
    expect(fs.existsSync(path.join(projectDir, 'renamed-by-menu.txt'))).toBe(true);
    expect(fs.existsSync(path.join(projectDir, 'notes.txt'))).toBe(false);

    await choose(page.getByTestId('file-tree-entry').filter({ hasText: 'renamed-by-menu.txt' }), 'Delete…');
    await expect(page.getByTestId('files-delete-prompt')).toBeVisible();
    await page.locator('[data-testid="files-confirm-delete-btn"], [data-testid="files-confirm-permanent-delete-btn"]').first().click();
    // Where the computer has no trash, the panel asks once more before deleting for good.
    const forGood = page.getByTestId('files-confirm-permanent-delete-btn');
    if (await forGood.isVisible().catch(() => false)) await forGood.click();
    await expect(page.getByTestId('file-tree-entry').filter({ hasText: 'renamed-by-menu.txt' })).toHaveCount(0);
    expect(fs.existsSync(path.join(projectDir, 'renamed-by-menu.txt'))).toBe(false);
  });

  test('beside the files: a new file, hidden files, and a folder that can start a terminal or a thread', async () => {
    const tree = page.getByTestId('file-tree');
    const box = (await tree.boundingBox())!;
    const empty = { x: Math.round(box.width / 2), y: Math.round(box.height - 12) };
    const menu = await menuOf(tree, empty);
    expect(menu).toEqual([
      'New file…',
      'New folder…',
      'Upload a file…',
      '---',
      'New thread in this folder',
      'Open a terminal here',
      'Copy folder path',
      '---',
      'Show hidden files',
      'Refresh',
    ]);
    await pick('New file…');
    await page.getByTestId('files-inline-input').fill('made-by-menu.txt');
    await page.getByTestId('files-inline-submit').click();
    await expect.poll(() => fs.existsSync(path.join(projectDir, 'made-by-menu.txt'))).toBe(true);

    await expect(page.getByTestId('file-tree-entry').filter({ hasText: '.hidden-file' })).toHaveCount(0);
    await choose(tree, 'Show hidden files', empty);
    await expect(page.getByTestId('file-tree-entry').filter({ hasText: '.hidden-file' })).toBeVisible();
    const box2 = (await tree.boundingBox())!;
    expect(await menuOf(tree, { x: Math.round(box2.width / 2), y: Math.round(box2.height - 12) })).toContain('Show hidden files ✓');
    await closeMenu();

    const folder = page.getByTestId('file-tree-entry').filter({ hasText: /^src$/ });
    const folderMenu = await menuOf(folder);
    expect(folderMenu[0]).toBe('Open folder');
    expect(folderMenu).toContain('New thread in this folder');
    expect(folderMenu).toContain('Open a terminal here');
    await pick('Open a terminal here');
    await expect(page.getByTestId('right-panel-tab').filter({ hasText: 'shell · src' })).toBeVisible({ timeout: 15_000 });
    await expect.poll(async () => (await terminalText()).includes('src'), { timeout: 15_000 }).toBe(true);
  });

  test('the tabs of the side panel', async () => {
    const tabs = page.getByTestId('right-panel-tab');
    await expect(tabs).toHaveCount(2);
    const menu = await menuOf(tabs.filter({ hasText: 'Files' }));
    expect(menu).toEqual(['Close tab', 'Close other tabs', 'Close all tabs', '---', 'Reopen closed tab (off)', 'Use the whole window']);
    await pick('Close other tabs');
    await expect(tabs).toHaveCount(1);
    await expect(tabs.first()).toContainText('Files');

    const again = await menuOf(tabs.first());
    expect(again).toContain('Close other tabs (off)');
    expect(again).toContain('Reopen closed tab');
    await pick('Reopen closed tab');
    await expect(tabs).toHaveCount(2);

    await choose(tabs.filter({ hasText: 'Files' }), 'Use the whole window');
    expect(await menuOf(tabs.filter({ hasText: 'Files' }))).toContain('Back to side by side');
    await pick('Back to side by side');

    await choose(tabs.first(), 'Close all tabs');
    await expect(page.getByTestId('right-panel-tab')).toHaveCount(0);
  });

  test('a deleted thread comes back: from the toast, and from Recently deleted with its notes', async () => {
    const victim = await newThread('a thread with notes');
    await page.getByTestId('open-notes-btn').click();
    await page.getByTestId('notes-textarea').fill('check all cases where it failed');

    // Asking first says where it goes, and what goes with it.
    await choose(row(victim), 'Delete…');
    const dialog = page.getByTestId('confirm-dialog');
    await expect(dialog).toContainText('goes to Recently deleted');
    await expect(dialog.getByTestId('confirm-dialog-quote')).toHaveText('check all cases where it failed');
    await page.getByTestId('confirm-dialog-accept').click();
    await expect(row(victim)).toHaveCount(0);
    await page.getByTestId('toast-notice').filter({ hasText: 'Deleted "a thread with notes"' }).getByRole('button', { name: 'Undo' }).click();
    await expect(row(victim)).toBeVisible();

    await choose(row(victim), 'Delete…');
    await page.getByTestId('confirm-dialog-accept').click();
    await expect(row(victim)).toHaveCount(0);
    await choose(page.getByTestId('new-thread-btn'), 'Recently deleted…');
    const entry = page.locator(`[data-testid="trash-row"][data-id="${victim}"]`);
    await expect(entry.getByTestId('trash-note')).toContainText('check all cases where it failed');
    await entry.getByTestId('trash-restore-btn').click();
    await expect(entry).toHaveCount(0);
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('settings-modal')).toBeHidden();
    await row(victim).click();
    await expect(page.getByTestId('thread-view')).toBeVisible();
    await page.getByTestId('open-notes-btn').click();
    await expect(page.getByTestId('notes-textarea')).toHaveValue('check all cases where it failed');
    await choose(page.getByTestId('right-panel-tab').filter({ hasText: 'Notes' }), 'Close tab');
    await row(threadB).click();
  });

  test('the sidebar itself, a computer and a project', async () => {
    const blank = page.getByTestId('new-thread-btn');
    const menu = await menuOf(blank);
    expect(menu.slice(0, 4)).toEqual(['New thread', 'Add a project…', 'Pair a computer…', '---']);
    expect(menu.slice(-2)).toEqual(['Archived threads…', 'Recently deleted…']);
    const grouped = menu.includes('Group threads by project ✓');
    await pick('Group threads by project');
    await expect
      .poll(async () => {
        const now = await menuOf(blank);
        await closeMenu();
        return now.includes('Group threads by project ✓');
      })
      .toBe(!grouped);

    const chip = page.locator('[data-testid^="host-chip-"]').first();
    const hostMenu = await menuOf(chip);
    expect(hostMenu[0]).toMatch(/^New thread on /);
    expect(hostMenu).toContain('Reconnect');
    expect(hostMenu[hostMenu.length - 1]).toBe('Rename, unpair…');
    await pick('Health and processes…');
    await expect(page.getByTestId('settings-tab-health')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('settings-tab-health')).toBeHidden();

    await setClipboard('nothing yet');
    await choose(chip, 'Copy address');
    await expect.poll(clipboard).toMatch(/^(https?|wss?):\/\//);

    await choose(chip, 'Rename, unpair…');
    await expect(page.getByTestId('pair-modal')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('pair-modal')).toBeHidden();

    await choose(blank, 'New thread');
    await expect(page.getByTestId('draft-view')).toBeVisible();
    await row(threadB).click();
    await expect(page.getByTestId('thread-view')).toBeVisible();
  });

  test('text fields keep the editing menu: the app does not put its own in front of it', async () => {
    await row(threadB).click();
    await composer().fill('some words to edit');
    expect(await appMenuCameUp(composer())).toBe(false);
    expect(await appMenuCameUp(page.getByTestId('sidebar-search-input'))).toBe(false);
    await composer().fill('');
  });

  test('forking from a message starts a new thread with the conversation up to there', async () => {
    // Not from the message the thread starts with: there is nothing before it, and the menu does not offer it.
    expect(await menuOf(page.getByTestId('user-message').first())).toEqual(['Copy message', '---', 'Rewind to here…']);
    await closeMenu();

    const before = await threadRows().count();
    const last = page.getByTestId('user-message').last();
    const said = (await last.innerText()).trim();
    await choose(last, 'Fork the thread from here');
    await expect(threadRows()).toHaveCount(before + 1, { timeout: 20_000 });
    await expect(page.getByText('Forked thread from message')).toBeVisible();
    // The new thread ends before that message, and has it ready to be sent again or changed.
    await expect.poll(() => composer().inputValue(), { timeout: 10_000 }).toContain(said.slice(0, 20));
  });
});

/**
 * The real menu, opened with a real right-click and used with real keys. One check is enough: that the menu
 * the system draws appears where the click was, and that what is chosen in it reaches the app.
 */
function hasXdotool(): boolean {
  try {
    execFileSync('which', ['xdotool'], { stdio: 'ignore' });
    return Boolean(process.env.DISPLAY);
  } catch {
    return false;
  }
}

test.describe.serial('The real right-click menu', () => {
  test.skip(!hasXdotool(), 'needs xdotool and an X display (run under xvfb-run)');

  const xdo = (...args: string[]) => execFileSync('xdotool', args, { encoding: 'utf8' }).trim();
  let origin = { x: 0, y: 0 };
  let first = '';
  let second = '';

  const rightClick = async (target: Locator) => {
    const box = (await target.boundingBox())!;
    xdo('mousemove', String(Math.round(origin.x + box.x + box.width / 2)), String(Math.round(origin.y + box.y + box.height / 2)));
    xdo('click', '3');
    await page.waitForTimeout(700);
  };

  test.beforeAll(async () => {
    makeProject('realmenu');
    daemon = await createHermeticDaemon('realmenu');
    await daemon.start();
    await launch({ AGENTC_DESKTOP_NATIVE_MENUS: '1' });
    await pairLocal();
    first = await newThread('the first thread');
    second = await newThread('the second thread');
    const wid = xdo('search', '--onlyvisible', '--name', 'Agent Companion').split('\n').filter(Boolean).pop() || '';
    const geo = xdo('getwindowgeometry', '--shell', wid);
    origin = { x: Number(/X=(\d+)/.exec(geo)?.[1] || 0), y: Number(/Y=(\d+)/.exec(geo)?.[1] || 0) };
    xdo('windowfocus', wid);
  });

  test.afterAll(async () => {
    xdo('key', 'Escape');
    await quit();
    await daemon?.cleanup();
    for (const d of [configDir, projectDir, saveDir]) fs.rmSync(d, { recursive: true, force: true });
  });

  test('Escape closes it and nothing happens', async () => {
    await expect(page.getByTestId('titlebar-thread-title')).toContainText('the second thread');
    await rightClick(row(first));
    xdo('key', 'Escape');
    await page.waitForTimeout(500);
    await expect(page.getByTestId('titlebar-thread-title')).toContainText('the second thread');
    await expect(row(first)).toBeVisible();
  });

  test('the first entry of a thread that is not open is "Open": arrow down, Enter', async () => {
    await rightClick(row(first));
    xdo('key', 'Down');
    xdo('key', 'Return');
    await expect(page.getByTestId('titlebar-thread-title')).toContainText('the first thread', { timeout: 10_000 });
  });

  test('further down is "Rename": the row turns into a text field', async () => {
    await rightClick(row(second));
    // Open, Rename (the line between them is skipped by the arrow keys).
    xdo('key', 'Down');
    xdo('key', 'Down');
    xdo('key', 'Return');
    const input = page.getByTestId(`thread-rename-input-${second}`);
    await expect(input).toBeVisible({ timeout: 10_000 });
    await input.fill('Renamed with the real menu');
    await input.press('Enter');
    await expect(row(second)).toContainText('Renamed with the real menu');
  });
});
