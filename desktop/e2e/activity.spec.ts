import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Page } from '@playwright/test';
import { appToLaunch } from './app';
import { createHermeticDaemon, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

/**
 * What a thread is doing in the background.
 *
 * An agent asked to keep an eye on something starts a command, says so and ends its turn; the command keeps
 * running. Until now the laptop app showed nothing of it. These tests run the app against a real daemon and a
 * stand-in for Claude Code that leaves commands running the way the real one does (e2e/fake-claude.mjs).
 */


let daemon: HermeticDaemon;
let configDir: string;
let projectDir: string;
let app: ElectronApplication;
let page: Page;

const composer = () => page.getByTestId('composer-textarea');
const strip = () => page.getByTestId('activity-strip');
const panel = () => page.getByTestId('activity-panel');
const clipboardText = () => app.evaluate(({ clipboard }) => clipboard.readText());

async function send(text: string): Promise<void> {
  const before = await page.getByTestId('user-message').count();
  await composer().fill(text);
  await page.getByTestId('composer-send-btn').click();
  await expect(page.getByTestId('user-message')).toHaveCount(before + 1, { timeout: 30_000 });
  await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
}

test.describe.serial('Commands an agent leaves running in the background', () => {
  test.beforeAll(async () => {
    configDir = makeE2ETempDir('activity-cfg');
    projectDir = makeE2ETempDir('activity-proj');
    daemon = await createHermeticDaemon('activity', { fakeClaude: true });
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
    await page.getByRole('button', { name: 'Claude Code', exact: true }).click();
    await page.keyboard.press('Escape');
    await composer().fill('Hello');
    await page.getByTestId('composer-send-btn').click();
    await expect(page.getByTestId('thread-view')).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId('agent-message').first()).toContainText('Done: Hello', { timeout: 30_000 });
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

  test('a thread with nothing in the background says nothing about it', async () => {
    await expect(strip()).toHaveCount(0);
  });

  test('a command left running is announced above the message box and its output can be watched live', async () => {
    await send('Keep an eye on the deploy [background:tail -f deploy.log]');
    const chip = page.getByTestId('activity-chip-tasks');
    await expect(chip).toHaveText('1 command running in the background', { timeout: 15_000 });

    await chip.click();
    await expect(panel()).toBeVisible();
    const task = panel().getByTestId('activity-task');
    await expect(task).toHaveCount(1);
    await expect(task).toContainText('tail -f deploy.log');
    await expect(task).toContainText('running');

    // With one command there is nothing to choose: its output is on screen, and it grows.
    const out = task.getByTestId('activity-task-output');
    await expect(out).toContainText('watching: tail -f deploy.log', { timeout: 15_000 });
    await expect(out).toContainText('tick 3', { timeout: 15_000 });
    await expect(out).toContainText('tick 8', { timeout: 15_000 });
    await expect(task.getByTestId('activity-task-state')).toHaveText('Live output');
    // Readable text: the colour codes the command printed are not shown.
    expect(await out.innerText()).not.toMatch(/\u001b|\[32m/);

    await task.getByTestId('activity-task-copy').click();
    await expect.poll(clipboardText).toMatch(/^watching: tail -f deploy\.log\ntick 1\ntick 2\n/);
    if (process.env.AGENTC_SHOT_DIR) await page.screenshot({ path: path.join(process.env.AGENTC_SHOT_DIR, 'activity-running.png') });
  });

  test('Stop ends the command; what it printed last stays readable, and its result is listed', async () => {
    const task = panel().getByTestId('activity-task');
    await task.getByTestId('activity-task-stop').click();
    await expect(task).toHaveAttribute('data-ended', '1', { timeout: 15_000 });
    await expect(task).toContainText('ended');
    await expect(task.getByTestId('activity-task-output')).toContainText('stopped on request', { timeout: 15_000 });
    await expect(task.getByTestId('activity-task-state')).toHaveText('Output (finished)', { timeout: 15_000 });
    await expect(task.getByTestId('activity-task-stop')).toHaveCount(0);

    // Nothing runs any more; what it reported is there to read.
    await expect(page.getByTestId('activity-chip-tasks')).toHaveCount(0);
    await expect(page.getByTestId('activity-chip-messages')).toHaveText('1 result');
    const reported = panel().getByTestId('activity-message');
    await expect(reported).toHaveCount(1);
    await expect(reported).toContainText('tail -f deploy.log');
    await expect(reported).toContainText('Stopped from the app');
  });

  test('several commands are listed, each with its own output', async () => {
    await send('Two more [background:npm run dev] [background:tail -f errors.log]');
    await expect(page.getByTestId('activity-chip-tasks')).toHaveText('2 commands running in the background', { timeout: 15_000 });
    const running = panel().locator('[data-testid="activity-task"][data-ended="0"]');
    await expect(running).toHaveCount(2);
    const second = running.filter({ hasText: 'tail -f errors.log' });
    await second.getByTestId('activity-task-toggle').click();
    await expect(second.getByTestId('activity-task-output')).toContainText('watching: tail -f errors.log', { timeout: 15_000 });
    await expect(second.getByTestId('activity-task-output')).toContainText('tick 2', { timeout: 15_000 });
    if (process.env.AGENTC_SHOT_DIR) await page.screenshot({ path: path.join(process.env.AGENTC_SHOT_DIR, 'activity-two.png') });
  });

  test('when the commands end by themselves the announcement goes away and their results are listed', async () => {
    await send('That is enough [finish]');
    await expect(page.getByTestId('activity-chip-tasks')).toHaveCount(0, { timeout: 15_000 });
    await expect(page.getByTestId('activity-chip-messages')).toHaveText('3 results');
    await expect(panel().getByTestId('activity-message')).toHaveCount(3);
    await expect(panel().getByTestId('activity-message').first()).toContainText('The command ended by itself');
  });

  test('another thread does not show this thread\'s activity', async () => {
    await page.getByTestId('new-thread-btn').click();
    await page.getByTestId('draft-cwd-input').fill(projectDir);
    await composer().fill('A second thread');
    await page.getByTestId('composer-send-btn').click();
    await expect(page.getByTestId('agent-message').first()).toContainText('Done: A second thread', { timeout: 30_000 });
    await expect(strip()).toHaveCount(0);
    await expect(panel().getByTestId('activity-empty')).toBeVisible();
  });

  test('a prompt the agent scheduled for itself is shown, with what a restart would do to it', async () => {
    await send('Check on it every ten minutes [schedule:Check the deploy and report]');
    await expect(page.getByTestId('activity-chip-schedules')).toHaveText('1 scheduled prompt', { timeout: 15_000 });
    const schedules = panel().getByTestId('activity-schedules');
    await expect(schedules.getByTestId('activity-schedule')).toHaveText(['*/10 * * * *: Check the deploy and report']);
    await expect(schedules).toContainText('Restarting the daemon or closing the process ends them');
    if (process.env.AGENTC_SHOT_DIR) await page.screenshot({ path: path.join(process.env.AGENTC_SHOT_DIR, 'activity-schedule.png') });

    await send('No need any more [unschedule]');
    await expect(page.getByTestId('activity-chip-schedules')).toHaveCount(0, { timeout: 15_000 });
    await expect(panel().getByTestId('activity-schedules')).toHaveCount(0);
  });

  test('a subagent at work is announced and listed', async () => {
    await send('Have someone look into it [subagent]');
    await expect(page.getByTestId('activity-chip-agents')).toHaveText('1 subagent working', { timeout: 15_000 });
    const agent = panel().getByTestId('activity-subagent');
    await expect(agent).toHaveCount(1);
    await expect(agent).toContainText('Audit the tests');
    await expect(agent).toContainText('general-purpose · working');
    await expect(panel().getByTestId('activity-empty')).toHaveCount(0);

    // A subagent that runs away can be stopped by itself, without stopping the thread.
    await agent.getByTestId('activity-subagent-stop').click();
    await expect(agent).not.toContainText('working', { timeout: 15_000 });
    await expect(agent.getByTestId('activity-subagent-stop')).toHaveCount(0);
    await expect(page.getByTestId('activity-chip-agents')).toHaveText('1 subagent');
  });

  test('after a restart of the daemon nothing is announced as running any more', async () => {
    await send('Watch the queue [background:queue depth] and look again later [schedule:Look at the queue]');
    await expect(page.getByTestId('activity-chip-tasks')).toHaveText('1 command running in the background', { timeout: 15_000 });
    await expect(page.getByTestId('activity-chip-schedules')).toHaveText('1 scheduled prompt');

    // The restart ends both. No turn follows it, so only the new connection can tell the app; the strip used to
    // go on saying "1 command running" under the note that it had been cut off, until the next message.
    await daemon.stop({ keepTerminals: true });
    await expect(page.getByTestId('connection-banner')).toBeVisible({ timeout: 15_000 });
    await daemon.start();
    const retry = page.getByTestId('connection-retry-btn');
    if (await retry.isVisible().catch(() => false)) await retry.click().catch(() => {});

    const notice = page.locator('[data-testid="notice"][data-level="warn"]').last();
    await expect(notice).toContainText('1 background task (queue depth); 1 scheduled prompt', { timeout: 40_000 });
    await expect(page.getByTestId('activity-chip-tasks')).toHaveCount(0, { timeout: 15_000 });
    await expect(page.getByTestId('activity-chip-schedules')).toHaveCount(0);
    // (The panel keeps the command whose output was open, marked as ended, so that it can still be read.)
    await expect(panel().locator('[data-testid="activity-task"][data-ended="0"]')).toHaveCount(0);
    await expect(panel().getByTestId('activity-schedules')).toHaveCount(0);

    // And what is started after the restart is announced again.
    await send('Watch it again [background:queue depth again] [schedule:Look once more]');
    await expect(page.getByTestId('activity-chip-tasks')).toHaveText('1 command running in the background', { timeout: 15_000 });
    await expect(page.getByTestId('activity-chip-schedules')).toHaveText('1 scheduled prompt');
    await expect(panel().locator('[data-testid="activity-task"][data-ended="0"]')).toHaveCount(1);
  });
});
