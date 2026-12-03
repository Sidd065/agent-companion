import { app, shell } from 'electron';
import { execFile, spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { openExternalSafe } from './shell.js';
import { installMacBundle } from './updater-mac.js';
import {
  compareVersions,
  detectInstallKind,
  isTrustedDownloadUrl,
  macBundlePath,
  macUpdateObstacle,
  manualInstallCommand,
  notesExcerpt,
  parseRelease,
  parseSha256Sums,
  pickAsset,
  RELEASES_FEED_URL,
  RELEASES_PAGE_URL,
  sumsAsset,
  type InstallKind,
  type ReleaseAsset,
  type ReleaseInfo,
} from './updater-core.js';

/**
 * Updating the app from inside the app.
 *
 * Until now every release meant finding the download, saving a .deb and installing it by hand. Here the app
 * looks for a newer release, and on one click downloads the file that matches how it was installed, checks it
 * against the release's published checksums, installs it (a package needs the system's password prompt once;
 * an AppImage and the Mac app are replaced where they are) and offers to restart.
 */

export type UpdateStatus =
  | 'idle'
  | 'checking'
  | 'up-to-date'
  | 'available'
  | 'downloading'
  | 'installing'
  | 'installed'
  | 'manual'
  | 'error';

export interface UpdateState {
  status: UpdateStatus;
  current: string;
  /** How this copy was installed; `unknown` means the app can only point to the download page. */
  kind: InstallKind;
  latest?: string;
  title?: string;
  notes?: string;
  pageUrl?: string;
  /** 0..1 while downloading. */
  progress?: number;
  /** What went wrong, or why the last step has to be done by hand. */
  message?: string;
  /** When the app could not install the file itself: where it is and what to run. */
  file?: string;
  command?: string;
  checkedAt?: number;
}

const TEST = Boolean(process.env.AGENTC_DESKTOP_TEST);
/** Tests serve a release from a local address; a normal run always asks GitHub. */
const FEED_URL = (TEST && process.env.AGENTC_UPDATE_FEED_URL) || RELEASES_FEED_URL;
const EXTRA_ORIGIN = FEED_URL === RELEASES_FEED_URL ? undefined : new URL(FEED_URL).origin;
const CHECK_EVERY_MS = 6 * 60 * 60 * 1000;
const FIRST_CHECK_AFTER_MS = 30_000;

/** The processor the release files are picked for. Tests name one, so that they run the same on any machine. */
const ARCH = (TEST && process.env.AGENTC_UPDATE_ARCH) || process.arch;

function currentVersion(): string {
  return (TEST && process.env.AGENTC_UPDATE_CURRENT_VERSION) || app.getVersion();
}

function installKind(): InstallKind {
  const forced = TEST ? process.env.AGENTC_UPDATE_INSTALL_KIND : undefined;
  if (forced === 'deb' || forced === 'appimage' || forced === 'mac' || forced === 'unknown') return forced;
  return detectInstallKind(process.env, process.execPath, process.platform);
}

export class Updater {
  private state: UpdateState = { status: 'idle', current: currentVersion(), kind: installKind() };
  private release: ReleaseInfo | null = null;
  private busy = false;
  private timer: ReturnType<typeof setInterval> | null = null;

  constructor(
    private readonly updatesDir: string,
    private readonly onChange: (state: UpdateState) => void,
  ) {}

  get snapshot(): UpdateState {
    return { ...this.state };
  }

  private set(next: Partial<UpdateState>): void {
    this.state = { ...this.state, ...next };
    this.onChange(this.snapshot);
  }

  /** Looks for updates now and then, unless the user switched that off. */
  schedule(enabled: () => boolean): void {
    setTimeout(() => {
      if (enabled()) void this.check();
    }, TEST ? 500 : FIRST_CHECK_AFTER_MS);
    this.timer = setInterval(() => {
      if (enabled()) void this.check();
    }, CHECK_EVERY_MS);
  }

  dispose(): void {
    if (this.timer) clearInterval(this.timer);
  }

  /** Asks whether a newer release exists. Leaves a download or install in progress alone. */
  async check(): Promise<UpdateState> {
    if (this.busy || this.state.status === 'installed') return this.snapshot;
    this.busy = true;
    const before = this.state.status;
    this.set({ status: 'checking', message: undefined });
    try {
      const res = await fetch(FEED_URL, {
        headers: { accept: 'application/vnd.github+json', 'user-agent': 'agent-companion-desktop' },
        signal: AbortSignal.timeout(20_000),
      });
      if (!res.ok) throw new Error(`The release server answered ${res.status}`);
      const release = parseRelease(await res.json(), EXTRA_ORIGIN);
      if (!release) throw new Error('The release information could not be read');
      this.release = release;
      const newer = compareVersions(release.version, this.state.current) > 0;
      this.set({
        status: newer ? 'available' : 'up-to-date',
        latest: release.version,
        title: release.title,
        notes: notesExcerpt(release.notes),
        pageUrl: release.pageUrl,
        checkedAt: Date.now(),
        progress: undefined,
        file: undefined,
        command: undefined,
      });
    } catch (err) {
      // A failed look for updates is not worth an alarm: keep what was known and note why.
      this.set({ status: before === 'available' ? 'available' : 'error', message: `Could not check for updates: ${(err as Error).message}`, checkedAt: Date.now() });
    } finally {
      this.busy = false;
    }
    return this.snapshot;
  }

  /** Downloads the new version, checks it, and installs it. */
  async update(): Promise<UpdateState> {
    if (this.busy) return this.snapshot;
    const release = this.release;
    if (!release || this.state.status === 'installed') return this.snapshot;
    const kind = this.state.kind;
    const asset = pickAsset(release, kind, ARCH);
    const sums = sumsAsset(release);
    if (!asset || !sums) {
      // No file this copy can install by itself (a development run, another processor, a Mac app that runs
      // from where it cannot be replaced, or a release whose files are not where this app accepts them from):
      // the page has them all.
      openExternalSafe(release.pageUrl || RELEASES_PAGE_URL);
      const obstacle = process.platform === 'darwin' ? macUpdateObstacle(process.execPath) : '';
      this.set({
        status: 'manual',
        message: obstacle || 'This release has no file the app can install by itself. The download page is open in your browser.',
      });
      return this.snapshot;
    }
    this.busy = true;
    let file = '';
    try {
      this.set({ status: 'downloading', progress: 0, message: undefined });
      file = await this.download(asset, sums);
      this.set({ status: 'installing', progress: 1, file });
      await this.install(kind, file, release.version);
      this.set({ status: 'installed', message: undefined });
    } catch (err) {
      const e = err as Error & { manual?: boolean };
      if (e.manual && file) {
        this.set({ status: 'manual', file, command: manualInstallCommand(kind, file), message: e.message });
      } else {
        this.set({ status: 'error', message: e.message });
      }
    } finally {
      this.busy = false;
    }
    return this.snapshot;
  }

  private async download(asset: ReleaseAsset, sums: ReleaseAsset): Promise<string> {
    if (!isTrustedDownloadUrl(asset.url, EXTRA_ORIGIN) || !isTrustedDownloadUrl(sums.url, EXTRA_ORIGIN)) {
      throw new Error('The release points to a download address this app does not trust');
    }
    const sumsRes = await fetch(sums.url, { headers: { 'user-agent': 'agent-companion-desktop' }, signal: AbortSignal.timeout(30_000) });
    if (!sumsRes.ok) throw new Error(`The checksum list could not be downloaded (${sumsRes.status})`);
    const expected = parseSha256Sums(await sumsRes.text()).get(asset.name);
    if (!expected) throw new Error(`The release publishes no checksum for ${asset.name}`);

    fs.mkdirSync(this.updatesDir, { recursive: true, mode: 0o700 });
    for (const old of fs.readdirSync(this.updatesDir)) fs.rmSync(path.join(this.updatesDir, old), { recursive: true, force: true });
    const target = path.join(this.updatesDir, asset.name);
    const part = `${target}.part`;

    const res = await fetch(asset.url, { headers: { 'user-agent': 'agent-companion-desktop' } });
    if (!res.ok || !res.body) throw new Error(`The download failed (${res.status})`);
    const total = Number(res.headers.get('content-length')) || asset.size || 0;
    const hash = createHash('sha256');
    const out = fs.createWriteStream(part, { mode: 0o600 });
    let done = 0;
    let lastShown = 0;
    try {
      const reader = res.body.getReader();
      for (;;) {
        const { value, done: finished } = await reader.read();
        if (finished) break;
        hash.update(value);
        if (!out.write(value)) await new Promise<void>((r) => out.once('drain', () => r()));
        done += value.byteLength;
        if (total > 0 && done / total - lastShown >= 0.01) {
          lastShown = done / total;
          this.set({ progress: Math.min(0.99, lastShown) });
        }
      }
    } finally {
      await new Promise<void>((r) => out.end(() => r()));
    }
    const actual = hash.digest('hex');
    if (actual !== expected) {
      fs.rmSync(part, { force: true });
      throw new Error('The downloaded file does not match its published checksum. Nothing was installed.');
    }
    fs.renameSync(part, target);
    return target;
  }

  private async install(kind: InstallKind, file: string, version: string): Promise<void> {
    // Tests must not install anything: note what would have run. The one exception is the test of the Mac app
    // replacing itself, which runs a packaged copy from a folder of its own (AGENTC_UPDATE_REAL_INSTALL).
    if (TEST) {
      (globalThis as Record<string, unknown>).__agentcUpdateInstall = { kind, file, version, command: manualInstallCommand(kind, file) };
      if (process.env.AGENTC_UPDATE_INSTALL_FAILS) {
        throw Object.assign(new Error('The system did not let the app install the package.'), { manual: true });
      }
      if (!(kind === 'mac' && process.env.AGENTC_UPDATE_REAL_INSTALL)) return;
    }
    if (kind === 'mac') {
      const bundle = macBundlePath(process.execPath);
      if (!bundle) throw new Error('This copy does not run from the packaged app');
      await installMacBundle({ zip: file, bundle, version, workDir: this.updatesDir });
      return;
    }
    if (kind === 'appimage') {
      const target = process.env.APPIMAGE;
      if (!target) throw new Error('This copy does not run from an AppImage');
      try {
        const next = `${target}.update`;
        fs.copyFileSync(file, next);
        fs.chmodSync(next, 0o755);
        fs.renameSync(next, target);
      } catch (err) {
        throw Object.assign(new Error(`The app could not replace ${target}: ${(err as Error).message}`), { manual: true });
      }
      return;
    }
    // A package. Make sure it is this app in the announced version before asking for the right to install it.
    const fields = await run('dpkg-deb', ['-f', file, 'Package', 'Version']).catch(() => null);
    if (fields && (!/^Package:\s*agent-companion\s*$/m.test(fields.stdout) || !new RegExp(`^Version:\\s*${version.replace(/\./g, '\\.')}\\s*$`, 'm').test(fields.stdout))) {
      throw new Error('The downloaded package is not the expected version of this app. Nothing was installed.');
    }
    // pkexec shows the desktop's own password dialog and runs just this one command with the granted rights.
    const code = await new Promise<number>((resolve) => {
      const child = spawn('pkexec', ['dpkg', '-i', file], { stdio: 'ignore' });
      child.on('error', () => resolve(127));
      child.on('exit', (c) => resolve(c ?? 1));
    });
    if (code === 0) return;
    const why =
      code === 126
        ? 'The password prompt was dismissed.'
        : code === 127
          ? 'The system could not show a password prompt.'
          : `The package installer reported a problem (code ${code}).`;
    throw Object.assign(new Error(`${why} The new version is downloaded and checked; you can install it yourself.`), { manual: true });
  }

  /** Starts the new version. */
  restart(): void {
    if (TEST) {
      (globalThis as Record<string, unknown>).__agentcUpdateRestarted = true;
      return;
    }
    if (this.state.kind === 'appimage' && process.env.APPIMAGE) {
      app.relaunch({ execPath: process.env.APPIMAGE, args: process.argv.slice(1) });
    } else {
      app.relaunch();
    }
    app.exit(0);
  }

  openPage(): void {
    openExternalSafe(this.state.pageUrl || RELEASES_PAGE_URL);
  }

  showFile(): void {
    if (this.state.file && !TEST) shell.showItemInFolder(this.state.file);
  }
}

function run(cmd: string, args: string[]): Promise<{ stdout: string }> {
  return new Promise((resolve, reject) => {
    execFile(cmd, args, { timeout: 20_000 }, (err, stdout) => (err ? reject(err) : resolve({ stdout: String(stdout) })));
  });
}
