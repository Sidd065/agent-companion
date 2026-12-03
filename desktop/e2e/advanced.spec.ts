import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Page } from '@playwright/test';
import { appToLaunch } from './app';
import { createHermeticDaemon, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

/**
 * The developer workbench is off unless switched on.
 *
 * Source control, pull requests and issues, threads in a new worktree, the browser preview and "open in
 * editor" make the app a second IDE. Someone who uses it to work with their agents does not need them in the
 * way: they are behind one switch in Settings → General, off by default. What stays without it is what the
 * conversation is about: the thread, what the agent changed (the Diff panel), files, terminals.
 */


let daemon: HermeticDaemon;
let configDir: string;
let projectDir: string;
let app: ElectronApplication;
let page: Page;

const composer = () => page.getByTestId('composer-textarea');

/** The names offered by the "+" of the right panel. */
async function panelChoices(): Promise<string[]> {
  await page.getByTestId('right-panel-add-tab').click();
  const names = await page.getByTestId('right-panel-tab-choice').allInnerTexts();
  await page.keyboard.press('Escape');
  await page.mouse.click(5, 400);
  return names.map((n) => n.trim());
}

async function setWorkbench(on: boolean): Promise<void> {
  await page.getByTestId('open-settings-btn').click();
  await page.getByTestId('settings-tab-general').click();
  const toggle = page.getByTestId('advanced-workbench-toggle');
  await toggle.setChecked(on);
  await page.getByTestId('settings-close-btn').click();
}

test.describe.serial('The developer workbench is a choice', () => {
  test.beforeAll(async () => {
    configDir = makeE2ETempDir('advanced-cfg');
    projectDir = makeE2ETempDir('advanced-proj');
    // A folder under git with one change waiting, as most working folders are.
    const git = (...args: string[]) =>
      execFileSync('git', ['-c', 'user.name=Test', '-c', 'user.email=test@example.invalid', ...args], { cwd: projectDir, stdio: 'ignore' });
    git('init', '-b', 'main');
    fs.writeFileSync(path.join(projectDir, 'README.md'), '# Demo\n');
    git('add', '.');
    git('commit', '-m', 'first');
    fs.writeFileSync(path.join(projectDir, 'README.md'), '# Demo\nA line that is not committed yet.\n');

    daemon = await createHermeticDaemon('advanced');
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

  test('a new install starts without it: a thread, its changes, files and terminals', async () => {
    // Starting a thread: no choice between the folder and a new worktree.
    await expect(page.getByTestId('draft-view')).toBeVisible();
    await expect(page.getByTestId('draft-checkout-worktree')).toHaveCount(0);
    await composer().fill('Hello from a folder under git');
    await page.getByTestId('composer-send-btn').click();
    await expect(page.getByTestId('thread-view')).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });

    // The header says which branch the folder is on and what is changed, without offering git actions.
    const branch = page.getByTestId('info-branch-btn');
    await expect(branch).toContainText('main', { timeout: 15_000 });
    await expect(branch).toBeDisabled();
    await expect(page.getByTestId('info-uncommitted-pill')).toContainText('1 changed');
    await expect(page.getByRole('button', { name: 'Commit', exact: true })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Push', exact: true })).toHaveCount(0);

    // What the agent changed is still one click away.
    await page.getByTestId('info-uncommitted-pill').click();
    await expect(page.getByTestId('right-panel')).toBeVisible();

    await expect(page.getByTestId('sidebar-git-btn')).toHaveCount(0);
    expect(await panelChoices()).toEqual(['Diff', 'Files', 'Notes', 'Side Chat', 'Artifacts', 'Activity', 'Terminal']);

    // The commands for its panels are not offered either.
    await composer().fill('/');
    await expect(page.getByTestId('slash-item-diff')).toBeVisible();
    await expect(page.getByTestId('slash-item-git')).toHaveCount(0);
    await expect(page.getByTestId('slash-item-pr')).toHaveCount(0);
    await composer().fill('');
  });

  test('switching it on brings source control, pull requests, worktrees and the preview', async () => {
    await setWorkbench(true);
    await expect(page.getByTestId('sidebar-git-btn')).toBeVisible();
    expect(await panelChoices()).toEqual(['Diff', 'Files', 'Source Control', 'Pull Requests', 'Notes', 'Side Chat', 'Artifacts', 'Activity', 'Terminal', 'Preview']);
    await expect(page.getByTestId('info-branch-btn')).toBeEnabled();
    await expect(page.getByRole('button', { name: 'Commit', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Push', exact: true })).toBeVisible();
    await composer().fill('/');
    await expect(page.getByTestId('slash-item-git')).toBeVisible();
    await composer().fill('');

    await page.getByTestId('new-thread-btn').click();
    await expect(page.getByTestId('draft-checkout-worktree')).toBeVisible();
  });

  test('the choice is remembered, and switching it off takes them away again', async () => {
    expect(JSON.parse(fs.readFileSync(path.join(configDir, 'settings.json'), 'utf8')).advancedWorkbench).toBe(true);
    await setWorkbench(false);
    await expect(page.getByTestId('sidebar-git-btn')).toHaveCount(0);
    await expect(page.getByTestId('draft-checkout-worktree')).toHaveCount(0);
    await expect.poll(() => JSON.parse(fs.readFileSync(path.join(configDir, 'settings.json'), 'utf8')).advancedWorkbench).toBe(false);
  });
});
