import fs from 'node:fs';
import { _electron as electron, expect, test, type ElectronApplication, type Page } from '@playwright/test';
import { appToLaunch } from './app';
import { createHermeticDaemon, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

/**
 * What a user writes for themselves in a thread is on all their devices.
 *
 * Two copies of the app, each with its own settings folder, paired with the same computer: "the laptop" and
 * "the other device" (a second laptop here; the phone does the same). A message begun on one is finished and
 * sent on the other; a thread that holds an unsent message is at the top of the list on both; notes written
 * on one are read and ticked off on the other; and a device that was switched off catches up when it starts.
 */

let daemon: HermeticDaemon;
let projectDir: string;

interface Device {
  name: string;
  configDir: string;
  saveDir: string;
  app: ElectronApplication;
  page: Page;
}

async function start(d: Device): Promise<void> {
  d.app = await electron.launch({
    ...appToLaunch(),
    env: {
      ...process.env,
      AGENTC_DESKTOP_TEST: '1',
      AGENTC_DESKTOP_CONFIG_DIR: d.configDir,
      AGENTC_DESKTOP_SAVE_DIR: d.saveDir,
      AGENTC_LOCAL_SOCK: daemon.socketPath,
    },
  });
  d.page = await d.app.firstWindow();
  await d.page.waitForLoadState('domcontentloaded');
  await d.page.setViewportSize({ width: 1280, height: 760 });
}

async function quit(d: Device | undefined): Promise<void> {
  if (!d?.app) return;
  const proc = d.app.process();
  await Promise.race([d.app.close().catch(() => {}), new Promise((r) => setTimeout(r, 4000))]);
  try {
    proc.kill('SIGKILL');
  } catch {
    // already gone
  }
}

async function device(name: string): Promise<Device> {
  const d = { name, configDir: makeE2ETempDir(`across-${name}-cfg`), saveDir: makeE2ETempDir(`across-${name}-save`) } as Device;
  await start(d);
  await d.page.getByTestId('empty-pair-btn').click();
  await d.page.getByTestId('one-click-local-pair-btn').click();
  await expect(d.page.getByTestId('pair-modal')).toBeHidden();
  await d.page.locator('[data-testid^="host-chip-"]').first().waitFor();
  return d;
}

const composer = (d: Device) => d.page.getByTestId('composer-textarea');
const row = (d: Device, id: string) => d.page.getByTestId(`thread-row-${id}`);
const unsent = (d: Device) => d.page.getByTestId('unsent-shelf');

/** Starts a thread with the test agent on a device and returns its id. */
async function newThread(d: Device, firstPrompt: string): Promise<string> {
  const { page } = d;
  const rows = page.locator('[data-testid^="thread-row-"]');
  const known = new Set(await rows.evaluateAll((els) => els.map((e) => e.getAttribute('data-testid'))));
  await page.getByTestId('new-thread-btn').click();
  await expect(page.getByTestId('draft-view')).toBeVisible();
  await page.getByTestId('draft-cwd-input').fill(projectDir);
  await page.getByTestId('model-picker-btn').click();
  await page.getByRole('button', { name: 'Fake ACP', exact: true }).click();
  await page.keyboard.press('Escape');
  await composer(d).fill(firstPrompt);
  await page.getByTestId('composer-send-btn').click();
  await expect(page.getByTestId('thread-view')).toBeVisible({ timeout: 30_000 });
  await expect(page.getByTestId('agent-message').first()).toBeVisible({ timeout: 30_000 });
  await expect(page.getByTestId('composer-stop-btn')).toBeHidden({ timeout: 30_000 });
  const all = await rows.evaluateAll((els) => els.map((e) => e.getAttribute('data-testid') || ''));
  const fresh = all.find((id) => !known.has(id));
  expect(fresh, 'the new thread should be in the list').toBeTruthy();
  return fresh!.replace('thread-row-', '');
}

async function open(d: Device, id: string): Promise<void> {
  await row(d, id).click();
  await expect(d.page.getByTestId('thread-view')).toBeVisible();
  await expect(d.page.getByTestId('user-message').first()).toBeVisible({ timeout: 30_000 });
}

test.describe.serial('What you write for yourself is on all your devices', () => {
  let laptop: Device;
  let other: Device;
  let alpha = '';
  let bravo = '';

  test.beforeAll(async () => {
    test.setTimeout(180_000);
    projectDir = makeE2ETempDir('across-proj');
    daemon = await createHermeticDaemon('across');
    await daemon.start();
    laptop = await device('laptop');
    other = await device('other');
    alpha = await newThread(laptop, 'alpha thread');
    bravo = await newThread(laptop, 'bravo thread');
    // The other device has the threads too; it is looking at neither.
    await expect(row(other, alpha)).toBeVisible({ timeout: 20_000 });
    await expect(row(other, bravo)).toBeVisible();
  });

  test.afterAll(async () => {
    await quit(laptop);
    await quit(other);
    await daemon?.cleanup();
    for (const d of [laptop, other]) {
      if (!d) continue;
      fs.rmSync(d.configDir, { recursive: true, force: true });
      fs.rmSync(d.saveDir, { recursive: true, force: true });
    }
    if (projectDir) fs.rmSync(projectDir, { recursive: true, force: true });
  });

  test('a message begun on one device is at the top of the list on the other, and is finished and sent there', async () => {
    test.setTimeout(120_000);
    await open(laptop, alpha);
    await composer(laptop).pressSequentially('Begun on the laptop');

    // On the other device, without anything being done there: the thread is first, under "Unsent", with the
    // beginning of what was written.
    await expect(unsent(other)).toBeVisible({ timeout: 15_000 });
    await expect(unsent(other).getByTestId(`thread-row-${alpha}`)).toBeVisible();
    await expect(other.page.getByTestId(`thread-draft-marker-${alpha}`)).toContainText('Unsent: Begun on the laptop');
    const first = await other.page.locator('[data-testid^="thread-row-"]').first().getAttribute('data-testid');
    expect(first).toBe(`thread-row-${alpha}`);
    // On the laptop the thread that is being written in stays where it is.
    await expect(unsent(laptop)).toHaveCount(0);
    await other.page.screenshot({ path: test.info().outputPath('unsent-on-the-other-device.png') });

    // Opened there, the message is in the box, to go on with.
    await open(other, alpha);
    await expect(composer(other)).toHaveValue('Begun on the laptop');
    await composer(other).click();
    await other.page.keyboard.press('End');
    await composer(other).pressSequentially(', finished on the other device');
    // The laptop, which still has the thread open, follows.
    await expect(composer(laptop)).toHaveValue('Begun on the laptop, finished on the other device', { timeout: 15_000 });

    // Sent from the other device: it is a message of the thread on both, and an unsent one on neither.
    await other.page.getByTestId('composer-send-btn').click();
    await expect(other.page.getByTestId('user-message').last()).toContainText('finished on the other device', { timeout: 30_000 });
    await expect(composer(other)).toHaveValue('');
    await expect(laptop.page.getByTestId('user-message').last()).toContainText('finished on the other device', { timeout: 30_000 });
    await expect(composer(laptop)).toHaveValue('', { timeout: 15_000 });
    await open(laptop, bravo);
    await expect(unsent(laptop)).toHaveCount(0);
    await open(other, bravo);
    await expect(unsent(other)).toHaveCount(0);
  });

  test('typing on two devices in turn never loses what is being typed', async () => {
    test.setTimeout(120_000);
    // Both have "bravo" open. One writes, stops; the other goes on; the first goes on again.
    await composer(laptop).pressSequentially('One');
    await expect(composer(other)).toHaveValue('One', { timeout: 15_000 });
    await composer(other).click();
    await other.page.keyboard.press('End');
    await composer(other).pressSequentially(' two');
    await expect(composer(laptop)).toHaveValue('One two', { timeout: 15_000 });
    await composer(laptop).click();
    await laptop.page.keyboard.press('End');
    await composer(laptop).pressSequentially(' three', { delay: 40 });
    await expect(composer(other)).toHaveValue('One two three', { timeout: 15_000 });
    await expect(composer(laptop)).toHaveValue('One two three');
    // Emptied on one: empty on the other.
    await composer(other).fill('');
    await expect(composer(laptop)).toHaveValue('', { timeout: 15_000 });
  });

  test('notes written on one device are read and ticked off on the other', async () => {
    test.setTimeout(120_000);
    await open(laptop, alpha);
    await laptop.page.getByTestId('open-notes-btn').click();
    await expect(laptop.page.getByTestId('notes-panel')).toBeVisible();
    await expect(laptop.page.getByTestId('notes-where')).toContainText('On all your devices');
    await laptop.page.getByTestId('notes-textarea').fill('- [ ] ask about the tests\n- [ ] ship it');

    await open(other, alpha);
    await other.page.getByTestId('open-notes-btn').click();
    await expect(other.page.getByTestId('notes-textarea')).toHaveValue('- [ ] ask about the tests\n- [ ] ship it', { timeout: 15_000 });
    // Ticked off there: ticked off here.
    await other.page.getByTestId('notes-panel').getByRole('button', { name: /ask about the tests/ }).click();
    await expect(laptop.page.getByTestId('notes-textarea')).toHaveValue('- [x] ask about the tests\n- [ ] ship it', { timeout: 15_000 });
    await laptop.page.screenshot({ path: test.info().outputPath('notes-on-both.png') });
  });

  test('a device that was switched off catches up when it starts, and keeps what was written on it meanwhile', async () => {
    test.setTimeout(180_000);
    await quit(other);
    // While it is off: a message is begun in one thread, and the notes of another are added to.
    await open(laptop, bravo);
    await composer(laptop).pressSequentially('Written while the other device was off');
    await open(laptop, alpha);
    await laptop.page.getByTestId('notes-textarea').fill('- [x] ask about the tests\n- [x] ship it\n- [ ] celebrate');
    await laptop.page.waitForTimeout(1500);

    await start(other);
    await other.page.locator('[data-testid^="host-chip-"]').first().waitFor();
    await expect(unsent(other).getByTestId(`thread-row-${bravo}`)).toBeVisible({ timeout: 20_000 });
    await expect(other.page.getByTestId(`thread-draft-marker-${bravo}`)).toContainText('Written while the other device was off');
    await open(other, bravo);
    await expect(composer(other)).toHaveValue('Written while the other device was off');
    await open(other, alpha);
    await other.page.getByTestId('open-notes-btn').click();
    await expect(other.page.getByTestId('notes-textarea')).toHaveValue('- [x] ask about the tests\n- [x] ship it\n- [ ] celebrate', { timeout: 15_000 });

    // The computer out of reach: what is written on a device stays on it, and goes over when it is back.
    await daemon.stop({ keepTerminals: true });
    await open(other, bravo).catch(() => {});
    await composer(other).fill('Written while the computer was out of reach');
    await other.page.waitForTimeout(1200);
    await daemon.start();
    await expect(composer(laptop)).toHaveValue('', { timeout: 1000 }).catch(() => {});
    await open(laptop, bravo);
    await expect(composer(laptop)).toHaveValue('Written while the computer was out of reach', { timeout: 40_000 });
    await expect(composer(other)).toHaveValue('Written while the computer was out of reach');
  });
});
