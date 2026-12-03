/**
 * The parts of updating the app that need no Electron: reading a release, deciding whether it is newer, picking
 * the file that matches how this copy was installed, and checking that file against the published checksums.
 */

export const RELEASES_REPO = 'Sidd065/agent-companion';
export const RELEASES_FEED_URL = `https://api.github.com/repos/${RELEASES_REPO}/releases/latest`;
export const RELEASES_PAGE_URL = `https://github.com/${RELEASES_REPO}/releases/latest`;

/** How this copy of the app was installed, which decides how it can be replaced. */
export type InstallKind = 'deb' | 'appimage' | 'mac' | 'unknown';

/** The name macOS knows the app by (CFBundleIdentifier); set where the app is packaged. */
export const MAC_BUNDLE_ID = 'dev.agentc.desktop';

export interface ReleaseAsset {
  name: string;
  url: string;
  size: number;
}

export interface ReleaseInfo {
  /** "0.6.8" */
  version: string;
  /** "v0.6.8" */
  tag: string;
  title: string;
  notes: string;
  pageUrl: string;
  publishedAt: string;
  assets: ReleaseAsset[];
}

/** "v0.6.8" or "0.6.8-rc1" as numbers plus a pre-release mark, or null when it is not a version. */
export function parseVersion(v: string): { nums: number[]; pre: string } | null {
  const m = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?$/.exec(v.trim());
  if (!m) return null;
  return { nums: [Number(m[1]), Number(m[2]), Number(m[3])], pre: m[4] ?? '' };
}

/** Negative when `a` is older than `b`, positive when newer, 0 when the same or not comparable. */
export function compareVersions(a: string, b: string): number {
  const pa = parseVersion(a);
  const pb = parseVersion(b);
  if (!pa || !pb) return 0;
  for (let i = 0; i < 3; i++) {
    if (pa.nums[i] !== pb.nums[i]) return pa.nums[i]! - pb.nums[i]!;
  }
  // 0.6.8-rc1 comes before 0.6.8.
  if (pa.pre && !pb.pre) return -1;
  if (!pa.pre && pb.pre) return 1;
  return pa.pre < pb.pre ? -1 : pa.pre > pb.pre ? 1 : 0;
}

/**
 * Only files of this project's own releases are ever downloaded and installed. `extraOrigin` exists for tests
 * that serve a release from a local address.
 */
export function isTrustedDownloadUrl(url: string, extraOrigin?: string): boolean {
  let u: URL;
  try {
    u = new URL(url);
  } catch {
    return false;
  }
  if (extraOrigin && u.origin === extraOrigin) return true;
  return u.protocol === 'https:' && u.hostname === 'github.com' && u.pathname.startsWith(`/${RELEASES_REPO}/releases/download/`);
}

/** Reads what GitHub's "latest release" answer says, keeping only what is well-formed and trusted. */
export function parseRelease(json: unknown, extraOrigin?: string): ReleaseInfo | null {
  if (!json || typeof json !== 'object') return null;
  const r = json as Record<string, unknown>;
  if (r.draft === true || r.prerelease === true) return null;
  const tag = typeof r.tag_name === 'string' ? r.tag_name : '';
  const parsed = parseVersion(tag);
  if (!parsed) return null;
  const assets: ReleaseAsset[] = [];
  for (const a of Array.isArray(r.assets) ? r.assets : []) {
    if (!a || typeof a !== 'object') continue;
    const o = a as Record<string, unknown>;
    const name = typeof o.name === 'string' ? o.name : '';
    const url = typeof o.browser_download_url === 'string' ? o.browser_download_url : '';
    if (!name || name.includes('/') || !isTrustedDownloadUrl(url, extraOrigin)) continue;
    assets.push({ name, url, size: typeof o.size === 'number' ? o.size : 0 });
  }
  return {
    version: tag.replace(/^v/, ''),
    tag,
    title: typeof r.name === 'string' ? r.name : tag,
    notes: typeof r.body === 'string' ? r.body : '',
    pageUrl: typeof r.html_url === 'string' && r.html_url.startsWith('https://github.com/') ? r.html_url : RELEASES_PAGE_URL,
    publishedAt: typeof r.published_at === 'string' ? r.published_at : '',
    assets,
  };
}

/** The file that replaces this copy of the app, or null when the release has none for it. */
export function pickAsset(release: ReleaseInfo, kind: InstallKind, arch: string): ReleaseAsset | null {
  let want = '';
  if (kind === 'mac') {
    // The app as an archive, for either kind of Mac. (The .dmg beside it is for a first install by hand.)
    if (arch === 'arm64' || arch === 'x64') want = `Agent-Companion-${release.version}-mac-${arch}.zip`;
  } else if (arch === 'x64') {
    // Linux releases carry x86-64 builds only.
    if (kind === 'deb') want = `agent-companion_${release.version}_amd64.deb`;
    else if (kind === 'appimage') want = `Agent-Companion-${release.version}-x86_64.AppImage`;
  }
  if (!want) return null;
  return release.assets.find((a) => a.name === want) ?? null;
}

export function sumsAsset(release: ReleaseInfo): ReleaseAsset | null {
  return release.assets.find((a) => a.name === 'SHA256SUMS') ?? null;
}

/** The lines of a SHA256SUMS file: file name -> digest in lower-case hex. */
export function parseSha256Sums(text: string): Map<string, string> {
  const out = new Map<string, string>();
  for (const line of text.split('\n')) {
    const m = /^([0-9a-fA-F]{64})\s+\*?(.+?)\s*$/.exec(line);
    if (m) out.set(m[2]!, m[1]!.toLowerCase());
  }
  return out;
}

/** How this copy was installed, from where it runs. */
export function detectInstallKind(env: { APPIMAGE?: string }, execPath: string, platform = 'linux'): InstallKind {
  if (platform === 'darwin') {
    // The packaged app, in a place it can be replaced in. Not a development run (that runs from Electron's own
    // bundle), and not a copy macOS runs from a hidden read-only place (see macUpdateObstacle).
    return macBundlePath(execPath) && !macUpdateObstacle(execPath) ? 'mac' : 'unknown';
  }
  if (env.APPIMAGE) return 'appimage';
  if (execPath.startsWith('/opt/Agent Companion/')) return 'deb';
  return 'unknown';
}

/** The app's bundle ("…/Agent Companion.app") from the program inside it; '' when this is not the packaged app. */
export function macBundlePath(execPath: string): string {
  const m = /^(.*\/Agent Companion\.app)\/Contents\/MacOS\/[^/]+$/.exec(execPath);
  return m ? m[1]! : '';
}

/**
 * Why a packaged Mac app cannot replace itself where it is, in words for the user; '' when it can.
 *
 * An app opened straight from the disk image runs from a read-only disk. And an app that was downloaded and
 * opened without being moved anywhere is run by macOS from a hidden, read-only copy ("translocation"): what
 * the user sees in Downloads is not what runs. Either way the cure is the same.
 */
export function macUpdateObstacle(execPath: string): string {
  if (!macBundlePath(execPath)) return '';
  if (execPath.includes('/AppTranslocation/') || execPath.startsWith('/Volumes/')) {
    return 'Move Agent Companion into the Applications folder and open it from there: where it runs from now, it cannot be replaced by a newer version.';
  }
  return '';
}

/**
 * Release notes are written in Markdown for the release page. The update dialog shows them as plain text, where
 * the marks would only be in the way ("## What's New", "**Links.**", "`agentc status`"): this leaves the words.
 * A heading at the very top is dropped; the dialog has its own ("Agent Companion 0.6.9 is available").
 */
export function plainNotes(markdown: string): string {
  const lines = markdown.replace(/\r/g, '').trim().split('\n');
  if (/^#{1,6}\s/.test(lines[0] ?? '')) lines.shift();
  return lines
    .filter((line) => !/^\s*```/.test(line))
    .map((line) =>
      line
        .replace(/^#{1,6}\s+/, '')
        .replace(/^(\s*)[-*]\s+/, '$1• ')
        .replace(/\[([^\]]+)\]\((?:[^()\s]+)\)/g, '$1')
        .replace(/\*\*([^*]+)\*\*/g, '$1')
        .replace(/`([^`]+)`/g, '$1'),
    )
    .join('\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim();
}

/** The start of the release notes, for a dialog: readable text, whole paragraphs up to about `max` characters. */
export function notesExcerpt(notes: string, max = 1400): string {
  const text = plainNotes(notes);
  if (text.length <= max) return text;
  const cut = text.lastIndexOf('\n\n', max);
  return `${text.slice(0, cut > max / 2 ? cut : max).trimEnd()}\n\n…`;
}

/** What to type when the app cannot install the package by itself. */
export function manualInstallCommand(kind: InstallKind, file: string): string {
  const quoted = `'${file.replace(/'/g, `'\\''`)}'`;
  // On a Mac: opening the archive unpacks the app next to it, ready to be dragged into Applications.
  if (kind === 'mac') return `open ${quoted}`;
  return kind === 'deb' ? `sudo dpkg -i ${quoted}` : `chmod +x ${quoted}`;
}
