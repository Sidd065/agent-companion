import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import type { AddressInfo } from 'node:net';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Page } from '@playwright/test';
import { makeE2ETempDir } from './daemon-harness';

/**
 * The Mac app replacing itself, for real.
 *
 * update.spec.ts checks, on any machine, that a Mac app asks for the right file and checks it. What it cannot
 * check there is the last step: unpacking the archive and putting the new app where the old one is. This does,
 * on a Mac, with the packaged app (AGENTC_E2E_APP names the program inside it, as for the other tests of a
 * packaged app).
 *
 * The app under test is a copy in a folder of its own, standing in for /Applications. The "new release" is the
 * same app with a higher version number written into it, packed the way a release packs it and served from this
 * machine.
 */

const PROGRAM = process.env.AGENTC_E2E_APP || '';
const SOURCE = /^(.*\.app)\/Contents\/MacOS\/[^/]+$/.exec(PROGRAM)?.[1] ?? '';

test.skip(process.platform !== 'darwin' || !SOURCE, 'needs macOS and the packaged app (AGENTC_E2E_APP)');

const plist = (bundle: string, key: string) =>
  execFileSync('/usr/libexec/PlistBuddy', ['-c', `Print :${key}`, path.join(bundle, 'Contents', 'Info.plist')], { encoding: 'utf8' }).trim();

let work = '';
let apps = '';
let installed = '';
let configDir = '';
let app: ElectronApplication | null = null;
let page: Page;
let server: http.Server | null = null;

/** The app with another version number written into it, as an archive like the ones a release carries. */
function makeRelease(version: string, mark: string): string {
  const stage = path.join(work, `stage-${mark}`);
  fs.mkdirSync(stage, { recursive: true });
  const next = path.join(stage, 'Agent Companion.app');
  execFileSync('/usr/bin/ditto', [SOURCE, next]);
  const info = path.join(next, 'Contents', 'Info.plist');
  execFileSync('/usr/libexec/PlistBuddy', ['-c', `Set :CFBundleShortVersionString ${version}`, info]);
  fs.writeFileSync(path.join(next, 'Contents', 'Resources', 'update-marker.txt'), mark);
  const zip = path.join(work, `${mark}.zip`);
  execFileSync('/usr/bin/ditto', ['-c', '-k', '--sequesterRsrc', '--keepParent', next, zip]);
  return zip;
}

/** Serves a release that announces `version` and carries `zip` as the archive for this kind of Mac. */
async function serve(version: string, zip: string): Promise<string> {
  const name = `Agent-Companion-${version}-mac-${process.arch}.zip`;
  const bytes = fs.readFileSync(zip);
  const sha = createHash('sha256').update(bytes).digest('hex');
  let base = '';
  server = http.createServer((req, res) => {
    if (req.url === '/latest') {
      res.setHeader('content-type', 'application/json');
      res.end(
        JSON.stringify({
          tag_name: `v${version}`,
          name: `v${version}`,
          body: 'A test release.',
          html_url: `https://github.com/Sidd065/agent-companion/releases/tag/v${version}`,
          draft: false,
          prerelease: false,
          assets: [
            { name, browser_download_url: `${base}/dl/${name}`, size: bytes.length },
            { name: 'SHA256SUMS', browser_download_url: `${base}/dl/SHA256SUMS`, size: 100 },
          ],
        }),
      );
    } else if (req.url === '/dl/SHA256SUMS') {
      res.end(`${sha}  ${name}\n`);
    } else if (req.url === `/dl/${name}`) {
      res.setHeader('content-length', String(bytes.length));
      res.end(bytes);
    } else {
      res.statusCode = 404;
      res.end('not found');
    }
  });
  await new Promise<void>((r) => server!.listen(0, '127.0.0.1', () => r()));
  base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  return `${base}/latest`;
}

async function launch(feed: string): Promise<void> {
  app = await electron.launch({
    executablePath: path.join(installed, 'Contents', 'MacOS', path.basename(PROGRAM)),
    args: ['--no-sandbox', '--disable-gpu'],
    env: {
      ...process.env,
      AGENTC_DESKTOP_TEST: '1',
      AGENTC_DESKTOP_CONFIG_DIR: configDir,
      AGENTC_LOCAL_SOCK: path.join(configDir, 'no-daemon.sock'),
      AGENTC_UPDATE_FEED_URL: feed,
      // The one thing a test run normally only notes: this one really replaces the app (the copy above).
      AGENTC_UPDATE_REAL_INSTALL: '1',
    },
  });
  page = await app.firstWindow();
  await page.waitForLoadState('domcontentloaded');
  await page.setViewportSize({ width: 1366, height: 768 });
}

test.beforeEach(() => {
  work = makeE2ETempDir('mac-update');
  apps = path.join(work, 'Applications');
  fs.mkdirSync(apps);
  installed = path.join(apps, 'Agent Companion.app');
  execFileSync('/usr/bin/ditto', [SOURCE, installed]);
  configDir = path.join(work, 'config');
  fs.mkdirSync(configDir);
});

test.afterEach(async () => {
  if (app) {
    const proc = app.process();
    await Promise.race([app.close().catch(() => {}), new Promise((r) => setTimeout(r, 4000))]);
    try {
      proc.kill('SIGKILL');
    } catch {
      // already gone
    }
    app = null;
  }
  if (server) await new Promise<void>((r) => server!.close(() => r()));
  server = null;
  try {
    fs.chmodSync(apps, 0o755);
  } catch {
    // not made read-only by this test
  }
  fs.rmSync(work, { recursive: true, force: true });
});

test('the packaged Mac app downloads a release, checks it and puts it in its own place', async () => {
  const was = plist(installed, 'CFBundleShortVersionString');
  expect(was).not.toBe('9.9.9');
  await launch(await serve('9.9.9', makeRelease('9.9.9', 'new-app')));

  // Nothing told the app what kind of install it is: it has to see that it is the packaged app, in a place it
  // can be replaced in.
  const pill = page.getByTestId('update-pill');
  await expect(pill).toHaveText('Update to 9.9.9', { timeout: 30_000 });
  await pill.click();
  const dialog = page.getByTestId('update-dialog');
  await expect(dialog).toContainText(`You have ${was}.`);
  await page.getByTestId('update-now-btn').click();
  await expect(dialog).toContainText('Agent Companion 9.9.9 is installed', { timeout: 120_000 });

  // On disk, where the app was: the new one, whole, and nothing left lying beside it.
  expect(plist(installed, 'CFBundleShortVersionString')).toBe('9.9.9');
  expect(plist(installed, 'CFBundleIdentifier')).toBe('dev.agentc.desktop');
  expect(fs.readFileSync(path.join(installed, 'Contents', 'Resources', 'update-marker.txt'), 'utf8')).toBe('new-app');
  expect(fs.existsSync(path.join(installed, 'Contents', 'MacOS', path.basename(PROGRAM)))).toBe(true);
  expect(fs.readdirSync(apps)).toEqual(['Agent Companion.app']);
  expect(fs.readdirSync(path.join(configDir, 'updates')).filter((f) => f !== `Agent-Companion-9.9.9-mac-${process.arch}.zip`)).toEqual([]);

  // The app that is running was not disturbed by having its files replaced under it.
  await expect(pill).toHaveText('Restart to update');
  await page.getByTestId('update-restart-btn').click();
  await expect.poll(() => app!.evaluate(() => (globalThis as Record<string, unknown>).__agentcUpdateRestarted)).toBe(true);
});

test('an archive that is not the announced version of this app is refused, and the installed app stays', async () => {
  const was = plist(installed, 'CFBundleShortVersionString');
  // The release says 9.9.9; the app inside says 9.9.8.
  await launch(await serve('9.9.9', makeRelease('9.9.8', 'wrong-app')));
  await page.getByTestId('update-pill').click();
  await page.getByTestId('update-now-btn').click();
  await expect(page.getByTestId('update-error')).toContainText('not the expected version of this app. Nothing was installed.', { timeout: 120_000 });
  expect(plist(installed, 'CFBundleShortVersionString')).toBe(was);
  expect(fs.existsSync(path.join(installed, 'Contents', 'Resources', 'update-marker.txt'))).toBe(false);
  expect(fs.readdirSync(apps)).toEqual(['Agent Companion.app']);
});

test('where the app may not be replaced, it keeps running and says how to finish by hand', async () => {
  const was = plist(installed, 'CFBundleShortVersionString');
  await launch(await serve('9.9.9', makeRelease('9.9.9', 'new-app')));
  // The folder the app is in does not let this user change it: /Applications for an account without that right.
  fs.chmodSync(apps, 0o555);
  await page.getByTestId('update-pill').click();
  await page.getByTestId('update-now-btn').click();
  const manual = page.getByTestId('update-manual');
  await expect(manual).toBeVisible({ timeout: 120_000 });
  await expect(manual).toContainText('could not replace');
  const zip = path.join(configDir, 'updates', `Agent-Companion-9.9.9-mac-${process.arch}.zip`);
  await expect(page.getByTestId('update-command')).toHaveText(`open '${zip}'`);
  expect(fs.existsSync(zip)).toBe(true);
  fs.chmodSync(apps, 0o755);
  expect(plist(installed, 'CFBundleShortVersionString')).toBe(was);
  expect(fs.readdirSync(apps)).toEqual(['Agent Companion.app']);
});
