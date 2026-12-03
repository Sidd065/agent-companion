import { createHash, randomBytes } from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import type { AddressInfo } from 'node:net';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Page } from '@playwright/test';
import { makeE2ETempDir } from './daemon-harness';

/**
 * The app updating itself, against a release served from this machine.
 *
 * Everything up to the last step is real: the app asks for the latest release, downloads the package,
 * checks it against the published checksums and decides what to run. The last step, installing a package
 * with root rights, is noted instead of run (the app does that whenever it is started for a test).
 */

const DESKTOP_ROOT = path.resolve(__dirname, '..');
const MAIN_ENTRY = path.join(DESKTOP_ROOT, 'packages/desktop-main/dist/main.cjs');

interface FakeRelease {
  url: string;
  port: number;
  packageBytes: Buffer;
  downloads: string[];
  /** What the checksum list claims for the package; change it to simulate a damaged download. */
  claimedSha: string;
  /** Where the release says its files are; change it to simulate a release pointing somewhere else. */
  assetBase: string;
  close(): Promise<void>;
}

async function serveRelease(version: string): Promise<FakeRelease> {
  const packageBytes = randomBytes(400_000);
  const state = {
    claimedSha: createHash('sha256').update(packageBytes).digest('hex'),
    assetBase: '',
    downloads: [] as string[],
  };
  const deb = `agent-companion_${version}_amd64.deb`;
  // What a release carries: the Linux package, and the Mac app as an archive for either kind of Mac. The same
  // bytes stand in for all of them.
  const files = [deb, `Agent-Companion-${version}-mac-arm64.zip`, `Agent-Companion-${version}-mac-x64.zip`];
  const server = http.createServer((req, res) => {
    state.downloads.push(req.url || '');
    if (req.url === '/latest') {
      res.setHeader('content-type', 'application/json');
      res.end(
        JSON.stringify({
          tag_name: `v${version}`,
          name: `v${version} — a test release`,
          body: '## What is new\n\n- The laptop app updates itself.\n- Reconnecting is visible.\n',
          html_url: `https://github.com/Sidd065/agent-companion/releases/tag/v${version}`,
          draft: false,
          prerelease: false,
          assets: [
            ...files.map((name) => ({ name, browser_download_url: `${state.assetBase}/dl/${name}`, size: packageBytes.length })),
            { name: 'SHA256SUMS', browser_download_url: `${state.assetBase}/dl/SHA256SUMS`, size: 100 },
          ],
        }),
      );
    } else if (req.url === '/dl/SHA256SUMS') {
      res.end(files.map((name) => `${state.claimedSha}  ${name}\n`).join(''));
    } else if (files.some((name) => req.url === `/dl/${name}`)) {
      res.setHeader('content-length', String(packageBytes.length));
      // In pieces, so that the progress is something to see.
      let off = 0;
      const step = () => {
        if (off >= packageBytes.length) return res.end();
        res.write(packageBytes.subarray(off, off + 50_000));
        off += 50_000;
        setTimeout(step, 40);
      };
      step();
    } else {
      res.statusCode = 404;
      res.end('not found');
    }
  });
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
  const port = (server.address() as AddressInfo).port;
  state.assetBase = `http://127.0.0.1:${port}`;
  return {
    url: `http://127.0.0.1:${port}/latest`,
    port,
    packageBytes,
    get downloads() {
      return state.downloads;
    },
    get claimedSha() {
      return state.claimedSha;
    },
    set claimedSha(v: string) {
      state.claimedSha = v;
    },
    get assetBase() {
      return state.assetBase;
    },
    set assetBase(v: string) {
      state.assetBase = v;
    },
    close: () => new Promise<void>((r) => server.close(() => r())),
  };
}

let app: ElectronApplication | null = null;
let page: Page;
let configDir = '';
let release: FakeRelease;

async function launch(env: Record<string, string>): Promise<void> {
  configDir = makeE2ETempDir('update-cfg');
  app = await electron.launch({
    args: [MAIN_ENTRY, '--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage'],
    env: {
      ...process.env,
      AGENTC_DESKTOP_TEST: '1',
      AGENTC_DESKTOP_CONFIG_DIR: configDir,
      AGENTC_LOCAL_SOCK: path.join(configDir, 'no-daemon.sock'),
      AGENTC_UPDATE_FEED_URL: release.url,
      // A Linux package install on an x86-64 computer, whatever machine the test itself runs on.
      AGENTC_UPDATE_INSTALL_KIND: 'deb',
      AGENTC_UPDATE_ARCH: 'x64',
      AGENTC_UPDATE_CURRENT_VERSION: '0.6.7',
      ...env,
    },
  });
  page = await app.firstWindow();
  await page.waitForLoadState('domcontentloaded');
  await page.setViewportSize({ width: 1366, height: 768 });
}

const recorded = <T,>(key: string) =>
  app!.evaluate((_e, k) => (globalThis as Record<string, unknown>)[k as string] as unknown, key) as Promise<T | undefined>;

test.beforeEach(async () => {
  release = await serveRelease('9.9.9');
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
  await release.close();
  if (configDir) fs.rmSync(configDir, { recursive: true, force: true });
});

test('a newer release shows up by itself, and one click downloads, checks and installs it', async () => {
  await launch({});
  const pill = page.getByTestId('update-pill');
  await expect(pill).toBeVisible({ timeout: 15_000 });
  await expect(pill).toHaveText('Update to 9.9.9');

  await pill.click();
  const dialog = page.getByTestId('update-dialog');
  await expect(dialog).toContainText('Agent Companion 9.9.9 is available');
  await expect(dialog).toContainText('You have 0.6.7.');
  await expect(page.getByTestId('update-notes')).toContainText('The laptop app updates itself.');

  await page.getByTestId('update-now-btn').click();
  await expect(page.getByTestId('update-progress')).toBeVisible();
  await expect(dialog).toContainText('Agent Companion 9.9.9 is installed', { timeout: 30_000 });
  await expect(pill).toHaveText('Restart to update');

  // What the app would have run, and on what: the very file the release published.
  const install = await recorded<{ kind: string; file: string; version: string; command: string }>('__agentcUpdateInstall');
  expect(install?.kind).toBe('deb');
  expect(install?.version).toBe('9.9.9');
  expect(install?.file).toBe(path.join(configDir, 'updates', 'agent-companion_9.9.9_amd64.deb'));
  expect(install?.command).toBe(`sudo dpkg -i '${install!.file}'`);
  expect(createHash('sha256').update(fs.readFileSync(install!.file)).digest('hex')).toBe(release.claimedSha);
  expect(fs.readdirSync(path.join(configDir, 'updates'))).toEqual(['agent-companion_9.9.9_amd64.deb']);

  expect(await recorded('__agentcUpdateRestarted')).toBeUndefined();
  await page.getByTestId('update-restart-btn').click();
  await expect.poll(() => recorded('__agentcUpdateRestarted')).toBe(true);
});

test('a download that does not match its published checksum is never installed', async () => {
  release.claimedSha = 'f'.repeat(64);
  await launch({});
  await page.getByTestId('update-pill').click();
  await page.getByTestId('update-now-btn').click();
  await expect(page.getByTestId('update-error')).toContainText('does not match its published checksum. Nothing was installed.', { timeout: 30_000 });
  expect(await recorded('__agentcUpdateInstall')).toBeUndefined();
  // The bad file is not kept around either.
  expect(fs.readdirSync(path.join(configDir, 'updates'))).toEqual([]);
  // The user can try again.
  await expect(page.getByTestId('update-now-btn')).toHaveText('Try again');
});

test('a release that points to files elsewhere is not followed', async () => {
  release.assetBase = 'http://127.0.0.1:9';
  await launch({});
  await page.getByTestId('update-pill').click();
  await page.getByTestId('update-now-btn').click();
  await expect(page.getByTestId('update-manual')).toContainText('no file the app can install by itself. The download page is open in your browser.', { timeout: 15_000 });
  expect(release.downloads.filter((u) => u.startsWith('/dl/'))).toEqual([]);
  expect(await recorded('__agentcUpdateInstall')).toBeUndefined();
  const opened = await recorded<string[]>('__agentcOpenedExternal');
  expect(opened).toEqual(['https://github.com/Sidd065/agent-companion/releases/tag/v9.9.9']);
});

test('when the system will not install it, the app says what to run and where the file is', async () => {
  await launch({ AGENTC_UPDATE_INSTALL_FAILS: '1' });
  await page.getByTestId('update-pill').click();
  await page.getByTestId('update-now-btn').click();
  const manual = page.getByTestId('update-manual');
  await expect(manual).toBeVisible({ timeout: 30_000 });
  const file = path.join(configDir, 'updates', 'agent-companion_9.9.9_amd64.deb');
  await expect(page.getByTestId('update-command')).toHaveText(`sudo dpkg -i '${file}'`);
  expect(fs.existsSync(file)).toBe(true);
  await expect(page.getByTestId('update-pill')).toHaveText('Finish the update');
});

test('a Mac app takes the archive for its own processor, and replaces itself without a password', async () => {
  for (const arch of ['arm64', 'x64']) {
    await launch({ AGENTC_UPDATE_INSTALL_KIND: 'mac', AGENTC_UPDATE_ARCH: arch });
    await page.getByTestId('update-pill').click();
    const dialog = page.getByTestId('update-dialog');
    await page.getByTestId('update-now-btn').click();
    await expect(dialog).toContainText('Agent Companion 9.9.9 is installed', { timeout: 30_000 });
    // No word about a password: that is for a Linux package.
    await expect(dialog).not.toContainText('password');

    const name = `Agent-Companion-9.9.9-mac-${arch}.zip`;
    const install = await recorded<{ kind: string; file: string; version: string }>('__agentcUpdateInstall');
    expect(install?.kind).toBe('mac');
    expect(install?.version).toBe('9.9.9');
    expect(install?.file).toBe(path.join(configDir, 'updates', name));
    expect(createHash('sha256').update(fs.readFileSync(install!.file)).digest('hex')).toBe(release.claimedSha);
    // Only its own file was fetched: not the other Mac's, not the Linux package.
    expect(release.downloads.filter((u) => u.startsWith('/dl/') && u !== '/dl/SHA256SUMS')).toEqual([`/dl/${name}`]);

    release.downloads.length = 0;
    const proc = app!.process();
    await Promise.race([app!.close().catch(() => {}), new Promise((r) => setTimeout(r, 4000))]);
    try {
      proc.kill('SIGKILL');
    } catch {
      // already gone
    }
    app = null;
    fs.rmSync(configDir, { recursive: true, force: true });
  }
});

test('a Mac app that may not replace itself says how to finish by hand', async () => {
  await launch({ AGENTC_UPDATE_INSTALL_KIND: 'mac', AGENTC_UPDATE_ARCH: 'arm64', AGENTC_UPDATE_INSTALL_FAILS: '1' });
  await page.getByTestId('update-pill').click();
  await page.getByTestId('update-now-btn').click();
  await expect(page.getByTestId('update-manual')).toBeVisible({ timeout: 30_000 });
  const file = path.join(configDir, 'updates', 'Agent-Companion-9.9.9-mac-arm64.zip');
  await expect(page.getByTestId('update-command')).toHaveText(`open '${file}'`);
  expect(fs.existsSync(file)).toBe(true);
});

test('with the latest version installed nothing is offered, and Settings says so on request', async () => {
  await launch({ AGENTC_UPDATE_CURRENT_VERSION: '9.9.9' });
  await page.waitForTimeout(2500); // the look for updates has happened by now
  expect(release.downloads).toContain('/latest');
  await expect(page.getByTestId('update-pill')).toHaveCount(0);

  await page.getByTestId('open-settings-btn').click();
  await page.getByTestId('settings-tab-about').click();
  await page.getByTestId('check-updates-btn').click();
  await expect(page.getByTestId('update-status-line')).toHaveText('You have the latest version (9.9.9).', { timeout: 15_000 });
});

test('looking for updates can be switched off', async () => {
  // Saved settings from an earlier run of the app. The release is served, but must not be asked for.
  configDir = makeE2ETempDir('update-cfg');
  fs.writeFileSync(path.join(configDir, 'settings.json'), JSON.stringify({ autoUpdateCheck: false }));
  app = await electron.launch({
    args: [MAIN_ENTRY, '--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage'],
    env: {
      ...process.env,
      AGENTC_DESKTOP_TEST: '1',
      AGENTC_DESKTOP_CONFIG_DIR: configDir,
      AGENTC_LOCAL_SOCK: path.join(configDir, 'no-daemon.sock'),
      AGENTC_UPDATE_FEED_URL: release.url,
      AGENTC_UPDATE_INSTALL_KIND: 'deb',
      AGENTC_UPDATE_ARCH: 'x64',
      AGENTC_UPDATE_CURRENT_VERSION: '0.6.7',
    },
  });
  page = await app.firstWindow();
  await page.waitForLoadState('domcontentloaded');
  await page.waitForTimeout(2500);
  expect(release.downloads).toEqual([]);
  await expect(page.getByTestId('update-pill')).toHaveCount(0);
});
