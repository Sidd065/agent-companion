import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Locator, type Page } from '@playwright/test';
import { appToLaunch } from './app';
import { createHermeticDaemon, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

/**
 * Two things asked for in 0.6.11: seeing where an upload has got to (it used to show nothing until the end),
 * and removing a project from the list (it could only be added).
 */

let daemon: HermeticDaemon;
let configDir: string;
let projectDir: string;
let otherProjectDir: string;
let thirdProjectDir: string;
let srcDir: string;
let saveDir: string;
let app: ElectronApplication;
let page: Page;

interface Item {
  id?: string;
  label?: string;
  type?: string;
  enabled?: boolean;
  submenu?: Item[];
}
type Hook = { __agentcContextMenu?: { items: Item[]; choose: (id: string | null) => void } };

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

/** Right-clicks and chooses from the menu that comes up (read through the app's test hook). */
async function choose(target: Locator, label: string): Promise<void> {
  await app.evaluate(() => (globalThis as unknown as Hook).__agentcContextMenu?.choose(null));
  await target.click({ button: 'right' });
  await expect
    .poll(() => app.evaluate(() => Boolean((globalThis as unknown as Hook).__agentcContextMenu)), { timeout: 5_000 })
    .toBe(true);
  const outcome = await app.evaluate((_e, wanted) => {
    const menu = (globalThis as unknown as Hook).__agentcContextMenu;
    const hit = menu?.items.find((it) => it.type !== 'separator' && it.label === wanted);
    if (!menu || !hit) return 'no such entry';
    if (hit.enabled === false) return 'greyed out';
    menu.choose(hit.id ?? null);
    return 'chosen';
  }, label);
  expect(outcome, `"${label}"`).toBe('chosen');
}

/** A file of random bytes; returns its path and its sha256. */
function bigFile(name: string, mib: number): { file: string; sha: string } {
  const file = path.join(srcDir, name);
  const fd = fs.openSync(file, 'w');
  const hash = crypto.createHash('sha256');
  for (let i = 0; i < mib; i++) {
    const block = crypto.randomBytes(1024 * 1024);
    fs.writeSync(fd, block);
    hash.update(block);
  }
  fs.closeSync(fd);
  return { file, sha: hash.digest('hex') };
}

const sha256 = (file: string) => crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex');
const leftovers = (dir: string) => fs.readdirSync(dir).filter((n) => n.includes('.upload-'));

const strip = () => page.getByTestId('files-upload-strip');
const percentOf = async (): Promise<number> => {
  const m = /· (\d+)%$/.exec((await page.getByTestId('files-upload-title').textContent()) ?? '');
  return m ? Number(m[1]) : -1;
};

/** Stops the daemon process where it is (it neither reads nor answers) and lets it go on again. */
const pauseDaemon = () => process.kill(daemon.proc!.pid!, 'SIGSTOP');
const resumeDaemon = () => process.kill(daemon.proc!.pid!, 'SIGCONT');

test.describe.serial('Uploads show their progress; projects can be removed', () => {
  test.beforeAll(async () => {
    configDir = makeE2ETempDir('upl-cfg');
    projectDir = makeE2ETempDir('upl-proj');
    otherProjectDir = makeE2ETempDir('upl-other');
    thirdProjectDir = makeE2ETempDir('upl-third');
    srcDir = makeE2ETempDir('upl-src');
    saveDir = makeE2ETempDir('upl-save');
    fs.writeFileSync(path.join(projectDir, 'README.md'), '# here\n');
    daemon = await createHermeticDaemon('uploads');
    await daemon.start();
    await launch();
    await page.getByTestId('empty-pair-btn').click();
    await page.getByTestId('one-click-local-pair-btn').click();
    await expect(page.getByTestId('pair-modal')).toBeHidden();
    await page.locator('[data-testid^="host-chip-"]').first().waitFor();
    await page.getByTestId('draft-cwd-input').fill(projectDir);
  });

  test.afterAll(async () => {
    try {
      resumeDaemon();
    } catch {
      // not running
    }
    await quit();
    await daemon?.cleanup();
    for (const d of [configDir, projectDir, otherProjectDir, thirdProjectDir, srcDir, saveDir]) fs.rmSync(d, { recursive: true, force: true });
  });

  test('an upload shows the file, how far it is and how fast, goes on after the computer stopped answering, and says it arrived', async () => {
    test.setTimeout(180_000);
    const big = bigFile('big.bin', 96);
    if (!(await page.getByTestId('right-panel-add-tab').isVisible())) await page.getByTestId('toggle-right-panel-btn').click();
    await page.getByTestId('right-panel-add-tab').click();
    await page.getByRole('button', { name: /^Files$/ }).click();
    const panel = page.getByTestId('files-panel');
    await expect(panel).toBeVisible();
    await expect(page.getByTestId('files-current-dir')).toHaveText(projectDir);

    await panel.locator('input[type="file"]').setInputFiles(big.file);
    await expect(strip()).toHaveAttribute('data-state', 'active');
    await expect(page.getByTestId('files-upload-title')).toContainText('Uploading big.bin');
    await expect(page.getByTestId('files-upload-progress')).toBeVisible();
    // Some of it is across: stop the computer there.
    await expect.poll(percentOf, { timeout: 30_000 }).toBeGreaterThan(0);
    pauseDaemon();
    let resumed = false;
    try {
      // Answers already on their way still arrive: wait until the strip stands still.
      let at = -1;
      await expect
        .poll(
          async () => {
            const before = at;
            await page.waitForTimeout(500);
            at = await percentOf();
            return at === before;
          },
          { timeout: 10_000 },
        )
        .toBe(true);
      console.log(`daemon paused at ${at}%`);
      expect(at).toBeGreaterThan(0);
      expect(at).toBeLessThan(100);
      await expect(page.getByTestId('files-upload-detail')).toHaveText(/^[\d.]+ (KB|MB) of 96\.0 MB( · [\d.]+ (KB|MB)\/s)?$/);
      await expect(page.getByTestId('files-upload-progress')).toHaveAttribute('aria-valuenow', String(at));
      // The app checks its connections when it comes back to the foreground or the network changes: the ping
      // gets no answer, the connection is made again. The upload waits for it instead of failing.
      const chip = page.locator('[data-testid^="host-chip-"]').first();
      await page.evaluate(() => window.dispatchEvent(new Event('online')));
      await expect(chip).not.toHaveAttribute('data-state', 'connected', { timeout: 10_000 });
      await page.waitForTimeout(2_000);
      await expect(strip()).toHaveAttribute('data-state', 'active');
      resumeDaemon();
      resumed = true;
      await expect(chip).toHaveAttribute('data-state', 'connected', { timeout: 60_000 });
    } finally {
      if (!resumed) resumeDaemon();
    }

    await expect(strip()).toHaveAttribute('data-state', 'done', { timeout: 120_000 });
    await expect(page.getByTestId('files-upload-title')).toHaveText('Uploaded big.bin');
    await expect(page.getByTestId('files-upload-detail')).toHaveText(`to ${projectDir}`);
    expect(sha256(path.join(projectDir, 'big.bin'))).toBe(big.sha);
    expect(leftovers(projectDir)).toEqual([]);
    // The folder on screen shows it without a refresh, and the strip goes out of the way by itself.
    await expect(panel.getByTestId('file-tree-entry').filter({ hasText: 'big.bin' })).toBeVisible();
    await expect(strip()).toBeHidden({ timeout: 15_000 });
  });

  test('Cancel stops an upload at once and leaves nothing of it on the computer', async () => {
    test.setTimeout(120_000);
    const big = bigFile('cancel-me.bin', 96);
    const panel = page.getByTestId('files-panel');
    await panel.locator('input[type="file"]').setInputFiles(big.file);
    await expect(strip()).toHaveAttribute('data-state', 'active');
    await expect.poll(percentOf, { timeout: 30_000 }).toBeGreaterThan(0);
    // Held at a piece the computer has not answered: Cancel must not wait for it.
    pauseDaemon();
    try {
      await page.getByTestId('files-upload-cancel').click();
      await expect(strip()).toHaveAttribute('data-state', 'stopped', { timeout: 3_000 });
      await expect(page.getByTestId('files-upload-title')).toHaveText('Upload stopped');
    } finally {
      resumeDaemon();
    }
    await expect.poll(() => leftovers(projectDir), { timeout: 15_000 }).toEqual([]);
    expect(fs.existsSync(path.join(projectDir, 'cancel-me.bin'))).toBe(false);
    await page.getByTestId('files-upload-dismiss').click();
    await expect(strip()).toBeHidden();
  });

  test('a project can be removed from the list; its folder and threads stay', async () => {
    const addProject = async (dir: string) => {
      await page.getByTestId('add-project-btn').click();
      await expect(page.getByTestId('add-project-modal')).toBeVisible();
      await page.getByTestId('add-project-tab-local').click();
      await page.getByTestId('project-path-input').fill(dir);
      await page.getByTestId('add-project-submit').click();
      await expect(page.getByTestId('add-project-modal')).toBeHidden();
      await expect(page.getByTestId(`project-item-${path.basename(dir)}`)).toBeVisible();
    };
    const one = path.basename(projectDir);
    const two = path.basename(otherProjectDir);
    const three = path.basename(thirdProjectDir);
    await addProject(projectDir);
    await addProject(otherProjectDir);
    await addProject(thirdProjectDir);

    // From its right-click menu, asked first; saying no keeps it.
    await choose(page.getByTestId(`project-item-${one}`), 'Remove project…');
    await expect(page.getByTestId('confirm-dialog')).toContainText(`Remove ${one} from projects?`);
    await expect(page.getByTestId('confirm-dialog')).toContainText(projectDir);
    await page.getByTestId('confirm-dialog-cancel').click();
    await expect(page.getByTestId(`project-item-${one}`)).toBeVisible();

    // Its threads were the ones shown: removing it shows all again.
    await page.getByTestId(`project-item-${one}`).click();
    await choose(page.getByTestId(`project-item-${one}`), 'Remove project…');
    await page.getByTestId('confirm-dialog-accept').click();
    await expect(page.getByTestId(`project-item-${one}`)).toHaveCount(0);
    await expect(page.getByTestId(`project-item-${two}`)).toBeVisible();
    expect(fs.existsSync(path.join(projectDir, 'README.md'))).toBe(true);
    expect(fs.existsSync(path.join(projectDir, 'big.bin'))).toBe(true);

    // The button on the row does the same.
    await page.getByTestId(`project-item-${two}`).hover();
    await page.getByTestId(`project-remove-${two}`).click();
    await page.getByTestId('confirm-dialog-accept').click();
    await expect(page.getByTestId(`project-item-${two}`)).toHaveCount(0);
    expect(fs.existsSync(otherProjectDir)).toBe(true);

    // And Settings → Projects & Scripts.
    await page.getByTestId('open-settings-btn').click();
    await expect(page.getByTestId('settings-modal')).toBeVisible();
    await page.getByTestId('settings-tab-projects').click();
    await expect(page.getByTestId('settings-project-select')).toContainText(three);
    await page.getByTestId('settings-project-remove').click();
    await page.getByTestId('confirm-dialog-accept').click();
    await expect(page.getByTestId('settings-project-select')).toHaveCount(0);
    await page.getByTestId('settings-close-btn').click();
    await expect(page.locator('[data-testid^="project-item-"]')).toHaveCount(0);
    expect(fs.existsSync(thirdProjectDir)).toBe(true);

    // And the computer has forgotten them, not only this window.
    const saved = JSON.parse(fs.readFileSync(path.join(daemon.rootDir, 'st', 'agentc', 'projects.json'), 'utf8'));
    expect(saved).toEqual([]);
  });
});
