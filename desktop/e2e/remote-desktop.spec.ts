import fs from 'node:fs';
import { _electron as electron, expect, test, type ElectronApplication, type Page } from '@playwright/test';
import { appToLaunch } from './app';
import { createHermeticDaemon, makeE2ETempDir, type CreateDaemonOptions, type DesktopEvent, type HermeticDaemon } from './daemon-harness';

/**
 * The remote desktop, in the real app against a real daemon.
 *
 * The daemon's desktop is its test screen (daemon/internal/desktop/fake.go): four quarters in plain colours, a
 * white square at the pointer (black while a button is down), and a record of everything it is told. So both
 * directions can be checked: what the app shows against what the screen is, and what the screen was told
 * against what was done in the app.
 */

const RED = [200, 30, 30];
const GREEN = [30, 170, 30];
const BLUE = [30, 60, 220];
const YELLOW = [230, 220, 40];
const WHITE = [255, 255, 255];
const BLACK = [0, 0, 0];

const XK = { Return: 0xff0d, ControlL: 0xffe3, ShiftL: 0xffe1, AltL: 0xffe9, Delete: 0xffff, F12: 0xffc9 };

interface Setup {
  daemon: HermeticDaemon;
  app: ElectronApplication;
  page: Page;
  configDir: string;
}

async function launch(name: string, opts: CreateDaemonOptions): Promise<Setup> {
  const configDir = makeE2ETempDir(`${name}-cfg`);
  const daemon = await createHermeticDaemon(name, opts);
  await daemon.start();
  const app = await electron.launch({
    ...appToLaunch(),
    env: { ...process.env, AGENTC_DESKTOP_TEST: '1', AGENTC_DESKTOP_CONFIG_DIR: configDir, AGENTC_LOCAL_SOCK: daemon.socketPath },
  });
  const page = await app.firstWindow();
  await page.waitForLoadState('domcontentloaded');
  await page.setViewportSize({ width: 1366, height: 768 });
  await page.getByTestId('empty-pair-btn').click();
  await page.getByTestId('one-click-local-pair-btn').click();
  await expect(page.getByTestId('pair-modal')).toBeHidden();
  await page.locator('[data-testid^="host-chip-"]').first().waitFor();
  return { daemon, app, page, configDir };
}

async function shutdown(s: Setup | undefined): Promise<void> {
  if (!s) return;
  const proc = s.app.process();
  await Promise.race([s.app.close().catch(() => {}), new Promise((r) => setTimeout(r, 4000))]);
  try {
    proc.kill('SIGKILL');
  } catch {
    // already gone
  }
  await s.daemon.cleanup();
  fs.rmSync(s.configDir, { recursive: true, force: true });
}

/** The colour of the remote screen at a place, as the app shows it. */
async function pixel(page: Page, x: number, y: number): Promise<number[]> {
  return page.evaluate(
    ([px, py]) => {
      const c = document.querySelector('[data-testid="desktop-screen"] canvas') as HTMLCanvasElement | null;
      if (!c) return [-1, -1, -1];
      const d = c.getContext('2d')!.getImageData(px, py, 1, 1).data;
      return [d[0], d[1], d[2]];
    },
    [x, y],
  );
}

function near(got: number[], want: number[], tolerance: number): boolean {
  return got.length === 3 && got.every((v, i) => Math.abs(v - want[i]) <= tolerance);
}

async function expectPixel(page: Page, x: number, y: number, want: number[], what: string, tolerance = 26): Promise<void> {
  await expect.poll(async () => near(await pixel(page, x, y), want, tolerance), { message: `${what} at ${x},${y}`, timeout: 15_000 }).toBe(true);
}

/** Where a place on the remote screen is in the window. */
async function onPage(page: Page, x: number, y: number): Promise<{ x: number; y: number }> {
  return page.evaluate(
    ([rx, ry]) => {
      const c = document.querySelector('[data-testid="desktop-screen"] canvas') as HTMLCanvasElement;
      const r = c.getBoundingClientRect();
      return { x: r.left + ((rx + 0.5) * r.width) / c.width, y: r.top + ((ry + 0.5) * r.height) / c.height };
    },
    [x, y],
  );
}

async function screenSize(page: Page): Promise<{ width: number; height: number }> {
  return page.evaluate(() => {
    const c = document.querySelector('[data-testid="desktop-screen"] canvas') as HTMLCanvasElement;
    return { width: c.width, height: c.height };
  });
}

async function openDesktop(page: Page): Promise<void> {
  await page.getByTestId('desktop-view-btn').click();
  await expect(page.getByTestId('desktop-view')).toHaveAttribute('data-phase', 'live', { timeout: 30_000 });
}

/** What the test screen was told since a mark, of some kinds. */
function since(daemon: HermeticDaemon, mark: number, ...kinds: DesktopEvent['kind'][]): DesktopEvent[] {
  return daemon
    .desktopEvents()
    .slice(mark)
    .filter((e) => kinds.length === 0 || kinds.includes(e.kind));
}

test.describe.serial('the desktop of a computer', () => {
  let s: Setup;
  const told = () => s.daemon.desktopEvents().length;

  test.beforeAll(async () => {
    s = await launch('rdesk', { desktop: '1280x720' });
  });
  test.afterAll(async () => {
    await shutdown(s);
  });

  test('is one click away, and shows the screen as it is', async () => {
    const { page } = s;
    await openDesktop(page);
    await expect(page.getByTestId('desktop-toolbar')).toContainText('Desktop of');
    expect(await screenSize(page)).toEqual({ width: 1280, height: 720 });
    await expectPixel(page, 200, 200, RED, 'the top left quarter');
    await expectPixel(page, 1000, 200, GREEN, 'the top right quarter');
    await expectPixel(page, 200, 600, BLUE, 'the bottom left quarter');
    await expectPixel(page, 1000, 600, YELLOW, 'the bottom right quarter');
    // The whole screen is in view, scaled to the window, and in its own proportions.
    const box = await page.locator('[data-testid="desktop-screen"] canvas').boundingBox();
    const stage = await page.getByTestId('desktop-screen').boundingBox();
    expect(box!.width).toBeLessThanOrEqual(stage!.width + 1);
    expect(box!.height).toBeLessThanOrEqual(stage!.height + 1);
    expect(Math.abs(box!.width / box!.height - 1280 / 720)).toBeLessThan(0.02);
    // Video where the machine can make it; the app says which it is.
    const how = (await page.getByTestId('desktop-status').getAttribute('title')) || '';
    expect(how).toMatch(/^(Video \(H\.264\)|Video \(VP8\)|Pictures \(JPEG\))/);
    expect(how).toContain('1280×720');
    await page.screenshot({ path: test.info().outputPath('desktop-live.png') });
  });

  test('the pointer goes where it is aimed, with its buttons and its wheel', async () => {
    const { page, daemon } = s;
    let mark = told();
    const p = await onPage(page, 300, 200);
    await page.mouse.move(p.x, p.y);
    await expect.poll(() => since(daemon, mark, 'move').some((e) => Math.abs(e.x! - 300) <= 2 && Math.abs(e.y! - 200) <= 2)).toBe(true);
    // The screen shows the pointer there, and the app shows the screen.
    await expectPixel(page, 300, 200, WHITE, 'the pointer');
    await expectPixel(page, 500, 200, RED, 'the screen next to the pointer');

    mark = told();
    await page.mouse.down();
    await expectPixel(page, 300, 200, BLACK, 'the pointer with its button down');
    await page.mouse.up();
    await page.mouse.click(p.x, p.y, { button: 'right' });
    await page.mouse.click(p.x, p.y, { button: 'middle' });
    await expect.poll(() => since(daemon, mark, 'button').map((e) => `${e.button}${e.down ? 'v' : '^'}`).join(' ')).toBe('1v 1^ 3v 3^ 2v 2^');
    // A right click belongs to the desktop: this app's own menu stays away.
    await expectPixel(page, 300, 200, WHITE, 'the pointer after the clicks');

    // A wheel that clicks: clicks of a wheel there. A touchpad: the same movement, as smooth as it was made.
    mark = told();
    await page.mouse.wheel(0, 100);
    await page.mouse.wheel(0, -100);
    // (The record leaves out what is zero.)
    await expect.poll(() => since(daemon, mark, 'steps').map((e) => `${e.x ?? 0},${e.y ?? 0}`).join(' ')).toBe('0,1 0,-1');
    mark = told();
    for (const dy of [3.5, 7, 12.5]) await page.mouse.wheel(0, dy);
    await page.mouse.wheel(-4, 0);
    await expect.poll(() => since(daemon, mark, 'scroll').map((e) => `${e.x ?? 0},${e.y ?? 0}`).join(' ')).toBe('0,3.5 0,7 0,12.5 -4,0');
    expect(since(daemon, mark, 'steps')).toEqual([]);
  });

  test('what is typed arrives as it was typed, and the keys are the desktop\'s while it has them', async () => {
    const { page, daemon } = s;
    const p = await onPage(page, 640, 360);
    await page.mouse.click(p.x, p.y);
    let mark = told();
    // "ö" and "€" as a keyboard that has them sends them: a key that went down and came up, with what it
    // produced. (The test tool has only the keys of an American keyboard, and would paste the rest.)
    const cdp = await page.context().newCDPSession(page);
    const key = async (produced: string, code: string) => {
      await cdp.send('Input.dispatchKeyEvent', { type: 'keyDown', key: produced, code, text: produced, unmodifiedText: produced });
      await cdp.send('Input.dispatchKeyEvent', { type: 'keyUp', key: produced, code });
    };
    await page.keyboard.type('Hi, w');
    await key('ö', 'Semicolon');
    await page.keyboard.type('rld ');
    await key('€', 'KeyE');
    await page.keyboard.type('5!');
    const typed = () =>
      since(daemon, mark, 'key')
        .filter((e) => e.down && e.keysym! < 0xff00)
        .map((e) => (e.keysym! >= 0x01000000 ? String.fromCodePoint(e.keysym! - 0x01000000) : e.keysym === 0x20ac ? '€' : String.fromCodePoint(e.keysym!)))
        .join('');
    await expect.poll(typed).toBe('Hi, wörld €5!');
    // Every key that went down came up again.
    const keys = since(daemon, mark, 'key');
    expect(keys.filter((e) => e.down).length).toBe(keys.filter((e) => !e.down).length);

    // A shortcut of this app, pressed while the desktop has the keyboard, is the desktop's.
    mark = told();
    await page.keyboard.press('Control+k');
    await expect.poll(() => since(daemon, mark, 'key').filter((e) => e.down).map((e) => e.keysym)).toEqual([XK.ControlL, 0x6b]);
    await expect(page.getByTestId('command-palette-input')).toBeHidden();
    await page.keyboard.press('Enter');
    await expect.poll(() => since(daemon, mark, 'key').some((e) => e.keysym === XK.Return && e.down)).toBe(true);

    // Outside the desktop the keys are the app's again.
    await page.getByTestId('desktop-toolbar').click({ position: { x: 200, y: 8 } });
    mark = told();
    await page.keyboard.press('ControlOrMeta+k'); // (the app's own shortcut: Cmd+K on a Mac)
    await expect(page.getByTestId('command-palette-input')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('command-palette-input')).toBeHidden();
    expect(since(daemon, mark, 'key')).toEqual([]);
  });

  test('the key combinations this computer keeps for itself are pressed from the toolbar', async () => {
    const { page, daemon } = s;
    const mark = told();
    await page.getByTestId('desktop-keys-btn').click();
    await expect(page.getByTestId('desktop-keys-menu')).toContainText('Ctrl+Alt+Del');
    await page.getByTestId('desktop-key-ctrl-alt-del').click();
    await expect
      .poll(() => since(daemon, mark, 'key').map((e) => `${e.keysym!.toString(16)}${e.down ? 'v' : '^'}`).join(' '))
      .toBe('ffe3v ffe9v ffffv ffff^ ffe9^ ffe3^');
    await expect(page.getByTestId('desktop-keys-menu')).toBeHidden();
  });

  test('what is copied here can be pasted there, and the other way', async () => {
    const { page, app, daemon } = s;
    let mark = told();
    await app.evaluate(({ clipboard }, text) => clipboard.writeText(text), 'copied on the laptop — ünï ✓');
    const p = await onPage(page, 640, 360);
    await page.mouse.click(p.x, p.y);
    await expect.poll(() => since(daemon, mark, 'clipboard').map((e) => e.text), { timeout: 15_000 }).toEqual(['copied on the laptop — ünï ✓']);

    // The test screen copies something when F12 is pressed.
    await page.keyboard.press('F12');
    await expect.poll(() => app.evaluate(({ clipboard }) => clipboard.readText()), { timeout: 15_000 }).toBe('copied on the test screen (1) — ünïcödé ✓');
    // That text came from there: it is not sent back.
    await page.waitForTimeout(2500);
    expect(since(daemon, mark, 'clipboard').length).toBe(1);

    // Kept apart when the user says so.
    await page.getByTestId('desktop-clipboard-btn').click();
    mark = told();
    await app.evaluate(({ clipboard }, text) => clipboard.writeText(text), 'this stays here');
    await page.mouse.click(p.x, p.y);
    await page.keyboard.press('F12');
    await page.waitForTimeout(2500);
    expect(since(daemon, mark, 'clipboard')).toEqual([]);
    expect(await app.evaluate(({ clipboard }) => clipboard.readText())).toBe('this stays here');
    await page.getByTestId('desktop-clipboard-btn').click();
  });

  test('the screen takes the size of the window when asked, and the picture can be made lighter', async () => {
    const { page, daemon } = s;
    const mark = told();
    await page.getByTestId('desktop-own-size-btn').click();
    const stage = await page.getByTestId('desktop-screen').boundingBox();
    await expect.poll(() => since(daemon, mark, 'resize').length, { timeout: 15_000 }).toBeGreaterThan(0);
    const asked = since(daemon, mark, 'resize').pop()!;
    expect(Math.abs(asked.w! - stage!.width)).toBeLessThanOrEqual(2);
    expect(Math.abs(asked.h! - stage!.height)).toBeLessThanOrEqual(2);
    await expect.poll(() => screenSize(page), { timeout: 15_000 }).toEqual({ width: asked.w, height: asked.h });
    await expectPixel(page, 60, 60, RED, 'the picture at the new size');
    await expectPixel(page, asked.w! - 60, asked.h! - 60, YELLOW, 'its far corner');
    // Back to a size of its own choosing is not offered by a click here: the button says what it does.
    await page.getByTestId('desktop-own-size-btn').click();

    await page.getByTestId('desktop-quality-btn').click();
    await page.getByTestId('desktop-quality-low').click();
    await expect(page.getByTestId('desktop-quality-btn')).toContainText('Data saver');
    // Still live, still the screen as it is: the pointer moves and is seen to.
    const p = await onPage(page, 400, 300);
    await page.mouse.move(p.x, p.y);
    await expectPixel(page, 400, 300, WHITE, 'the pointer after the change of quality');
    await expect(page.getByTestId('desktop-view')).toHaveAttribute('data-phase', 'live');
    await page.getByTestId('desktop-quality-btn').click();
    await page.getByTestId('desktop-quality-balanced').click();
  });

  test('when the daemon restarts, the desktop comes back by itself', async () => {
    const { page, daemon } = s;
    await daemon.stop({ keepTerminals: true });
    await expect(page.getByTestId('desktop-view')).toHaveAttribute('data-phase', 'lost', { timeout: 20_000 });
    await expect(page.getByTestId('desktop-notice')).toBeVisible();
    await daemon.start();
    await expect(page.getByTestId('desktop-view')).toHaveAttribute('data-phase', 'live', { timeout: 60_000 });
    await expectPixel(page, 60, 60, RED, 'the picture after the restart');
  });

  test('leaving it brings the thread back; it is also in the command palette and in the computer\'s menu', async () => {
    const { page } = s;
    await page.getByTestId('desktop-close-btn').click();
    await expect(page.getByTestId('desktop-view')).toHaveCount(0);
    await page.keyboard.press('ControlOrMeta+k');
    await page.getByTestId('command-palette-input').fill('Desktop of');
    await page.keyboard.press('Enter');
    await expect(page.getByTestId('desktop-view')).toHaveAttribute('data-phase', 'live', { timeout: 30_000 });
    // The title bar's button is a switch.
    await page.getByTestId('desktop-view-btn').click();
    await expect(page.getByTestId('desktop-view')).toHaveCount(0);
  });
});

// The three ways a picture can travel, each from the daemon's encoder to the app's decoder.
for (const encoder of ['h264', 'vp8', 'jpeg'] as const) {
  test.describe.serial(`the picture as ${encoder}`, () => {
    let s: Setup;
    test.beforeAll(async () => {
      s = await launch(`rdesk-${encoder}`, { desktop: '1280x720', desktopEncoder: encoder });
    });
    test.afterAll(async () => {
      await shutdown(s);
    });

    test('shows the screen in its colours and follows the pointer', async () => {
      const { page, daemon } = s;
      await openDesktop(page);
      const how = (await page.getByTestId('desktop-status').getAttribute('title')) || '';
      const want = { h264: 'Video (H.264)', vp8: 'Video (VP8)', jpeg: 'Pictures (JPEG)' }[encoder];
      test.skip(!how.startsWith(want), `this machine cannot make ${encoder} (it sent: ${how})`);
      await expectPixel(page, 200, 200, RED, 'the top left quarter');
      await expectPixel(page, 1000, 200, GREEN, 'the top right quarter');
      await expectPixel(page, 200, 600, BLUE, 'the bottom left quarter');
      await expectPixel(page, 1000, 600, YELLOW, 'the bottom right quarter');
      const mark = daemon.desktopEvents().length;
      for (const [x, y] of [
        [300, 200],
        [700, 500],
        [1100, 150],
      ]) {
        const p = await onPage(page, x, y);
        await page.mouse.move(p.x, p.y, { steps: 6 });
        await expectPixel(page, x, y, WHITE, `the pointer at ${x},${y}`);
      }
      expect(daemon.desktopEvents().slice(mark).some((e) => e.kind === 'move')).toBe(true);
      // Where the pointer was, the screen is itself again.
      await expectPixel(page, 300, 200, RED, 'the place the pointer left');
      // JPEG is the slow way, and the app says so; video it does not comment on.
      await expect(page.getByTestId('desktop-encoder-note')).toHaveCount(encoder === 'jpeg' ? 1 : 0);
      await page.screenshot({ path: test.info().outputPath(`desktop-${encoder}.png`) });
    });
  });
}

test.describe.serial('a computer whose screen is locked', () => {
  let s: Setup;
  test.beforeAll(async () => {
    s = await launch('rdesk-locked', { desktop: '1280x720', desktopLocked: true });
  });
  test.afterAll(async () => {
    await shutdown(s);
  });

  const lockEvents = () =>
    s.daemon
      .desktopEvents()
      .filter((e) => e.kind === 'lock' || e.kind === 'unlock')
      .map((e) => e.kind)
      .join(' ');

  test('says so, is unlocked from here, and is locked again after leaving', async () => {
    const { page } = s;
    await page.getByTestId('desktop-view-btn').click();
    await expect(page.getByTestId('desktop-view')).toHaveAttribute('data-phase', 'locked', { timeout: 20_000 });
    await expect(page.getByTestId('desktop-notice')).toContainText('locked');
    expect(lockEvents()).toBe('');

    await page.getByTestId('desktop-unlock-btn').click();
    await expect(page.getByTestId('desktop-view')).toHaveAttribute('data-phase', 'live', { timeout: 20_000 });
    await expectPixel(page, 100, 100, RED, 'the picture after unlocking');
    expect(lockEvents()).toBe('unlock');

    // Leaving: the daemon puts the lock back by itself.
    await page.getByTestId('desktop-close-btn').click();
    await expect(page.getByTestId('desktop-view')).toHaveCount(0);
    await expect.poll(lockEvents, { timeout: 15_000 }).toBe('unlock lock');

    // And says so to an app that looks again.
    await page.getByTestId('desktop-view-btn').click();
    await expect(page.getByTestId('desktop-view')).toHaveAttribute('data-phase', 'locked', { timeout: 20_000 });
  });
});

test.describe.serial('a computer whose desktop comes from a VNC server of its own', () => {
  let s: Setup;
  test.beforeAll(async () => {
    s = await launch('rdesk-vnc', { desktop: '1280x720', desktopVnc: true });
  });
  test.afterAll(async () => {
    await shutdown(s);
  });

  test('is shown and used like any other, and its picture is set the VNC way', async () => {
    const { page, daemon } = s;
    await openDesktop(page);
    expect(await screenSize(page)).toEqual({ width: 1280, height: 720 });
    await expectPixel(page, 200, 200, RED, 'the top left quarter');
    await expectPixel(page, 1000, 200, GREEN, 'the top right quarter');
    await expectPixel(page, 200, 600, BLUE, 'the bottom left quarter');
    await expectPixel(page, 1000, 600, YELLOW, 'the bottom right quarter');
    const how = (await page.getByTestId('desktop-status').getAttribute('title')) || '';
    expect(how).toContain("the computer's own VNC server");
    expect(how).toContain('1280×720');

    // The pointer and the keys reach that server as they were made.
    const mark = daemon.desktopEvents().length;
    const p = await onPage(page, 300, 200);
    await page.mouse.move(p.x, p.y);
    await page.mouse.click(p.x, p.y);
    await expect.poll(() => since(daemon, mark, 'button').map((e) => `${e.button}${e.down ? 'v' : '^'}`).join(' ')).toBe('1v 1^');
    for (const e of since(daemon, mark, 'button')) {
      expect(Math.abs(e.x! - 300)).toBeLessThanOrEqual(2);
      expect(Math.abs(e.y! - 200)).toBeLessThanOrEqual(2);
    }
    await expectPixel(page, 300, 200, WHITE, 'the pointer');
    await page.keyboard.press('a');
    await expect.poll(() => since(daemon, mark, 'key').map((e) => `${e.keysym}${e.down ? 'v' : '^'}`).join(' ')).toBe('97v 97^');

    // How good a picture: a VNC server is asked in the protocol's own figures (the record keeps one more:
    // 8 for the 7 of Balanced, 5 for the 4 of Data saver).
    await expect.poll(() => since(daemon, 0, 'quality').some((e) => e.level === 8)).toBe(true);
    await page.getByTestId('desktop-quality-btn').click();
    await page.getByTestId('desktop-quality-low').click();
    await expect.poll(() => since(daemon, 0, 'quality').pop()?.level).toBe(5);
    await expect(page.getByTestId('desktop-view')).toHaveAttribute('data-phase', 'live');
    await expectPixel(page, 1000, 600, YELLOW, 'the picture after the change');
    await page.screenshot({ path: test.info().outputPath('desktop-vnc.png') });
    await page.getByTestId('desktop-quality-btn').click();
    await page.getByTestId('desktop-quality-balanced').click();
  });
});

test.describe('a computer whose desktop is switched off', () => {
  let s: Setup;
  test.beforeAll(async () => {
    s = await launch('rdesk-off', {});
  });
  test.afterAll(async () => {
    await shutdown(s);
  });

  test('says so, and why', async () => {
    const { page } = s;
    await page.getByTestId('desktop-view-btn').click();
    await expect(page.getByTestId('desktop-view')).toHaveAttribute('data-phase', 'unavailable', { timeout: 20_000 });
    await expect(page.getByTestId('desktop-notice')).toContainText('switched off');
    await expect(page.getByTestId('desktop-retry-btn')).toBeVisible();
  });
});
