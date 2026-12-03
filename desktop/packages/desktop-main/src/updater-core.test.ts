import { describe, expect, it } from 'vitest';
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
  parseVersion,
  pickAsset,
  sumsAsset,
} from './updater-core.js';

const base = 'https://github.com/Sidd065/agent-companion/releases/download/v0.6.8';
const githubAnswer = {
  tag_name: 'v0.6.8',
  name: 'v0.6.8 — Connection and updates',
  body: '## What is new\n\nReconnects are visible.\n',
  html_url: 'https://github.com/Sidd065/agent-companion/releases/tag/v0.6.8',
  published_at: '2026-12-04T10:00:00Z',
  draft: false,
  prerelease: false,
  assets: [
    { name: 'agentc-linux-amd64', browser_download_url: `${base}/agentc-linux-amd64`, size: 13_000_000 },
    { name: 'agent-companion_0.6.8_amd64.deb', browser_download_url: `${base}/agent-companion_0.6.8_amd64.deb`, size: 94_000_000 },
    { name: 'Agent-Companion-0.6.8-x86_64.AppImage', browser_download_url: `${base}/Agent-Companion-0.6.8-x86_64.AppImage`, size: 119_000_000 },
    { name: 'SHA256SUMS', browser_download_url: `${base}/SHA256SUMS`, size: 550 },
    // Things that must never be picked up:
    { name: 'evil.deb', browser_download_url: 'https://example.com/evil.deb', size: 1 },
    { name: '../escape.deb', browser_download_url: `${base}/escape.deb`, size: 1 },
    { name: 'agent-companion_0.6.8_amd64.deb', browser_download_url: 'http://github.com/Sidd065/agent-companion/releases/download/v0.6.8/x.deb', size: 1 },
  ],
};

describe('versions', () => {
  it('reads plain and tagged versions and refuses anything else', () => {
    expect(parseVersion('v0.6.8')).toEqual({ nums: [0, 6, 8], pre: '' });
    expect(parseVersion('0.6.8-rc1')).toEqual({ nums: [0, 6, 8], pre: 'rc1' });
    expect(parseVersion('latest')).toBeNull();
    expect(parseVersion('1.2')).toBeNull();
  });

  it('orders them as numbers, not as text', () => {
    expect(compareVersions('0.6.7', '0.6.8')).toBeLessThan(0);
    expect(compareVersions('0.6.10', '0.6.9')).toBeGreaterThan(0);
    expect(compareVersions('0.10.0', '0.9.9')).toBeGreaterThan(0);
    expect(compareVersions('v0.6.8', '0.6.8')).toBe(0);
    expect(compareVersions('1.0.0', '0.99.99')).toBeGreaterThan(0);
  });

  it('puts a release candidate before its release', () => {
    expect(compareVersions('0.6.8-rc1', '0.6.8')).toBeLessThan(0);
    expect(compareVersions('0.6.8', '0.6.8-rc1')).toBeGreaterThan(0);
    expect(compareVersions('0.6.8-rc1', '0.6.8-rc2')).toBeLessThan(0);
  });

  it('never calls something newer when it cannot tell', () => {
    expect(compareVersions('nightly', '0.6.8')).toBe(0);
    expect(compareVersions('0.6.8', '')).toBe(0);
  });
});

describe('reading a release', () => {
  it('takes the version, the notes and the files of this project only', () => {
    const r = parseRelease(githubAnswer)!;
    expect(r.version).toBe('0.6.8');
    expect(r.tag).toBe('v0.6.8');
    expect(r.notes).toContain('Reconnects are visible');
    expect(r.pageUrl).toBe('https://github.com/Sidd065/agent-companion/releases/tag/v0.6.8');
    expect(r.assets.map((a) => a.name)).toEqual([
      'agentc-linux-amd64',
      'agent-companion_0.6.8_amd64.deb',
      'Agent-Companion-0.6.8-x86_64.AppImage',
      'SHA256SUMS',
    ]);
  });

  it('ignores drafts, pre-releases and answers that are not a release', () => {
    expect(parseRelease({ ...githubAnswer, draft: true })).toBeNull();
    expect(parseRelease({ ...githubAnswer, prerelease: true })).toBeNull();
    expect(parseRelease({ ...githubAnswer, tag_name: 'nightly' })).toBeNull();
    expect(parseRelease({ message: 'API rate limit exceeded' })).toBeNull();
    expect(parseRelease(null)).toBeNull();
    expect(parseRelease('<html>')).toBeNull();
  });

  it('falls back to the releases page when the answer names another site', () => {
    expect(parseRelease({ ...githubAnswer, html_url: 'https://example.com/phish' })!.pageUrl).toBe(
      'https://github.com/Sidd065/agent-companion/releases/latest',
    );
  });
});

describe('which file to install', () => {
  const r = parseRelease(githubAnswer)!;

  it('matches how this copy was installed', () => {
    expect(pickAsset(r, 'deb', 'x64')?.name).toBe('agent-companion_0.6.8_amd64.deb');
    expect(pickAsset(r, 'appimage', 'x64')?.name).toBe('Agent-Companion-0.6.8-x86_64.AppImage');
    expect(pickAsset(r, 'deb', 'x64')?.url).toBe(`${base}/agent-companion_0.6.8_amd64.deb`);
  });

  it('offers nothing when there is no build for this machine or the install is not a known kind', () => {
    expect(pickAsset(r, 'deb', 'arm64')).toBeNull();
    expect(pickAsset(r, 'unknown', 'x64')).toBeNull();
    expect(pickAsset({ ...r, assets: r.assets.filter((a) => !a.name.endsWith('.deb')) }, 'deb', 'x64')).toBeNull();
  });

  it('finds the checksum list', () => {
    expect(sumsAsset(r)?.name).toBe('SHA256SUMS');
    expect(sumsAsset({ ...r, assets: [] })).toBeNull();
  });

  it('tells a package install from an AppImage and from a development run', () => {
    expect(detectInstallKind({}, '/opt/Agent Companion/agent-companion')).toBe('deb');
    expect(detectInstallKind({ APPIMAGE: '/home/u/Apps/Agent-Companion.AppImage' }, '/tmp/.mount_x/agent-companion')).toBe('appimage');
    expect(detectInstallKind({}, '/home/u/src/desktop/node_modules/electron/dist/electron')).toBe('unknown');
  });
});

describe('on a Mac', () => {
  const inApplications = '/Applications/Agent Companion.app/Contents/MacOS/Agent Companion';
  const mac = {
    ...parseRelease(githubAnswer)!,
    assets: ['Agent-Companion-0.6.8-mac-arm64.zip', 'Agent-Companion-0.6.8-mac-x64.zip', 'Agent-Companion-0.6.8-mac-arm64.dmg', 'SHA256SUMS'].map(
      (name) => ({ name, url: `${base}/${name}`, size: 1 }),
    ),
  };

  it('the packaged app, where it can be replaced, updates itself', () => {
    expect(detectInstallKind({}, inApplications, 'darwin')).toBe('mac');
    expect(detectInstallKind({}, '/Users/ana/Applications/Agent Companion.app/Contents/MacOS/Agent Companion', 'darwin')).toBe('mac');
    expect(macBundlePath(inApplications)).toBe('/Applications/Agent Companion.app');
    expect(macUpdateObstacle(inApplications)).toBe('');
  });

  it('a development run is not the packaged app', () => {
    const dev = '/Users/ana/src/desktop/node_modules/electron/dist/Electron.app/Contents/MacOS/Electron';
    expect(detectInstallKind({}, dev, 'darwin')).toBe('unknown');
    expect(macBundlePath(dev)).toBe('');
    expect(macUpdateObstacle(dev)).toBe('');
    // And nothing about Linux applies there.
    expect(detectInstallKind({ APPIMAGE: '/x.AppImage' }, '/opt/Agent Companion/agent-companion', 'darwin')).toBe('unknown');
  });

  it('a copy run from the disk image, or from the hidden place macOS runs a just-downloaded app in, cannot replace itself and says what to do', () => {
    const fromImage = '/Volumes/Agent Companion 0.6.8/Agent Companion.app/Contents/MacOS/Agent Companion';
    const translocated =
      '/private/var/folders/q2/p1t6rgxj5fj32g1dc7dmd49r0000gn/T/AppTranslocation/6E2A1B9C-1F2D-4A60-9C3A-0D5B6E7F8A90/d/Agent Companion.app/Contents/MacOS/Agent Companion';
    for (const where of [fromImage, translocated]) {
      expect(detectInstallKind({}, where, 'darwin')).toBe('unknown');
      expect(macUpdateObstacle(where)).toMatch(/Applications folder/);
    }
  });

  it('takes the archive for this kind of Mac, never a Linux package', () => {
    expect(pickAsset(mac, 'mac', 'arm64')?.name).toBe('Agent-Companion-0.6.8-mac-arm64.zip');
    expect(pickAsset(mac, 'mac', 'x64')?.name).toBe('Agent-Companion-0.6.8-mac-x64.zip');
    expect(pickAsset(mac, 'mac', 'ia32')).toBeNull();
    expect(pickAsset(mac, 'deb', 'x64')).toBeNull();
    // A release made before there were Mac builds has nothing for a Mac.
    expect(pickAsset(parseRelease(githubAnswer)!, 'mac', 'arm64')).toBeNull();
    // And a Linux install is still offered nothing on a processor there is no build for.
    expect(pickAsset(parseRelease(githubAnswer)!, 'deb', 'arm64')).toBeNull();
  });

  it('by hand, the archive is opened: that unpacks the app, ready to be dragged into Applications', () => {
    expect(manualInstallCommand('mac', "/Users/ana/Library/Application Support/Agent Companion/updates/it's.zip")).toBe(
      "open '/Users/ana/Library/Application Support/Agent Companion/updates/it'\\''s.zip'",
    );
  });
});

describe('download addresses', () => {
  it('accepts only this project\'s release files over https', () => {
    expect(isTrustedDownloadUrl(`${base}/SHA256SUMS`)).toBe(true);
    expect(isTrustedDownloadUrl('http://github.com/Sidd065/agent-companion/releases/download/v0.6.8/a.deb')).toBe(false);
    expect(isTrustedDownloadUrl('https://github.com/Someone/else/releases/download/v1/a.deb')).toBe(false);
    expect(isTrustedDownloadUrl('https://github.com.evil.example/Sidd065/agent-companion/releases/download/v1/a.deb')).toBe(false);
    expect(isTrustedDownloadUrl('https://example.com/Sidd065/agent-companion/releases/download/v1/a.deb')).toBe(false);
    expect(isTrustedDownloadUrl('file:///etc/passwd')).toBe(false);
    expect(isTrustedDownloadUrl('not a url')).toBe(false);
  });

  it('a test may serve a release from its own address, and only from that one', () => {
    expect(isTrustedDownloadUrl('http://127.0.0.1:4010/a.deb', 'http://127.0.0.1:4010')).toBe(true);
    expect(isTrustedDownloadUrl('http://127.0.0.1:4011/a.deb', 'http://127.0.0.1:4010')).toBe(false);
  });
});

describe('checksums', () => {
  it('reads the list in both the plain and the binary-marked form', () => {
    const a = 'a'.repeat(64);
    const b = 'B'.repeat(64);
    const sums = parseSha256Sums(`${a}  agent-companion_0.6.8_amd64.deb\n${b} *Agent-Companion-0.6.8-x86_64.AppImage\nnot a line\n\n`);
    expect(sums.get('agent-companion_0.6.8_amd64.deb')).toBe(a);
    expect(sums.get('Agent-Companion-0.6.8-x86_64.AppImage')).toBe('b'.repeat(64));
    expect(sums.size).toBe(2);
  });
});

describe('texts for the user', () => {
  it('shortens long notes at a paragraph', () => {
    const notes = `${'First paragraph. '.repeat(40)}\n\n${'Second paragraph. '.repeat(60)}\n\nThird.`;
    const cut = notesExcerpt(notes, 900);
    expect(cut.endsWith('…')).toBe(true);
    expect(cut).toContain('First paragraph.');
    expect(cut).not.toContain('Third.');
    expect(notesExcerpt('short')).toBe('short');
  });

  it('shows release notes as reading text, not as Markdown source', () => {
    const notes = [
      "## What's New in v0.6.9",
      '',
      "This release brings **the phone's terminal** up to what a phone needs.",
      '',
      "### The phone's terminal (Phone, daemon)",
      '- **Links.** The chain icon lists every link.',
      '- Run `agentc status` first; see [the list](https://example.com/list) and `agent-companion_0.6.9_amd64.deb`.',
      '',
      '```sh',
      'scripts/release-check.sh --quick',
      '```',
      '',
      '',
      'A file such as __init__.py and 2 * 3 * 4 are left alone.',
    ].join('\n');
    expect(notesExcerpt(notes)).toBe(
      [
        "This release brings the phone's terminal up to what a phone needs.",
        '',
        "The phone's terminal (Phone, daemon)",
        '• Links. The chain icon lists every link.',
        '• Run agentc status first; see the list and agent-companion_0.6.9_amd64.deb.',
        '',
        'scripts/release-check.sh --quick',
        '',
        'A file such as __init__.py and 2 * 3 * 4 are left alone.',
      ].join('\n'),
    );
    // Notes that do not start with a heading keep their first line.
    expect(notesExcerpt('Fixes a crash.\n\n## Details\nMore.')).toBe('Fixes a crash.\n\nDetails\nMore.');
  });

  it('gives a command that survives spaces and quotes in the path', () => {
    expect(manualInstallCommand('deb', '/home/u/.config/Agent Companion/updates/agent-companion_0.6.8_amd64.deb')).toBe(
      "sudo dpkg -i '/home/u/.config/Agent Companion/updates/agent-companion_0.6.8_amd64.deb'",
    );
    expect(manualInstallCommand('deb', "/tmp/it's.deb")).toBe("sudo dpkg -i '/tmp/it'\\''s.deb'");
  });
});
