// Packages the desktop app for macOS, for the kind of Mac it is run on (Apple silicon or Intel):
//
//   release/mac*/Agent Companion.app          the app itself
//   release/Agent-Companion-<v>-mac-<arch>.dmg   for a first install: open it, drag the app to Applications
//   release/Agent-Companion-<v>-mac-<arch>.zip   what the app downloads to update itself
//
// The app is signed "ad hoc": there is no Apple Developer ID behind it, so macOS does not know who made it and
// asks before the first start of a downloaded copy (System Settings, Privacy & Security, "Open Anyway"). But it
// is signed as a whole. Left unsigned, as it was, the app's own signature no longer matched its contents after
// packaging, and a Mac with Apple silicon calls a downloaded app in that state "damaged" and offers only to
// move it to the Trash.
//
// Run `npm run build` first (package:mac does).
import { build } from 'electron-builder';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const desktopRoot = path.resolve(__dirname, '..');
const stageDir = path.join(desktopRoot, '.stage-app');
const releaseDir = path.join(desktopRoot, 'release');

fs.rmSync(stageDir, { recursive: true, force: true });
fs.mkdirSync(stageDir, { recursive: true });
fs.mkdirSync(releaseDir, { recursive: true });

const mainDist = path.join(desktopRoot, 'packages/desktop-main/dist');
const webDist = path.join(desktopRoot, 'packages/web/dist');
if (!fs.existsSync(path.join(mainDist, 'main.cjs')) || !fs.existsSync(path.join(webDist, 'index.html'))) {
  throw new Error('Build web and desktop-main first (`npm run build`).');
}

fs.copyFileSync(path.join(mainDist, 'main.cjs'), path.join(stageDir, 'main.cjs'));
fs.copyFileSync(path.join(mainDist, 'preload.cjs'), path.join(stageDir, 'preload.cjs'));

const rootPkg = JSON.parse(fs.readFileSync(path.join(desktopRoot, 'package.json'), 'utf8'));
fs.writeFileSync(
  path.join(stageDir, 'package.json'),
  JSON.stringify(
    {
      name: 'agent-companion',
      productName: 'Agent Companion',
      version: rootPkg.version || '0.6.1',
      description: 'End-to-end encrypted desktop workbench for agentc coding agents',
      author: { name: 'Sidd065', email: '78248734+Sidd065@users.noreply.github.com' },
      homepage: 'https://github.com/Sidd065/agent-companion',
      main: 'main.cjs',
    },
    null,
    2,
  ),
);

const electronPkg = JSON.parse(
  fs.readFileSync(path.join(desktopRoot, 'node_modules/electron/package.json'), 'utf8'),
);

try {
  await build({
    projectDir: desktopRoot,
    mac: ['dir', 'dmg', 'zip'],
    config: {
      appId: 'dev.agentc.desktop',
      productName: 'Agent Companion',
      electronVersion: electronPkg.version,
      asar: true,
      directories: { app: stageDir, output: releaseDir },
      extraResources: [{ from: webDist, to: 'web' }],
      protocols: [{ name: 'Agent Companion Pairing', schemes: ['agentc'] }],
      mac: {
        icon: path.join(__dirname, 'icon.png'),
        category: 'public.app-category.developer-tools',
        target: [{ target: 'dir' }, { target: 'dmg' }, { target: 'zip' }],
        artifactName: 'Agent-Companion-${version}-mac-${arch}.${ext}',
        identity: null, // no Developer ID: electron-builder signs nothing, afterPack below signs ad hoc
        hardenedRuntime: false,
        gatekeeperAssess: false,
      },
      // After the app is put together and before it goes into the disk image and the archive.
      afterPack: async (ctx) => {
        const app = path.join(ctx.appOutDir, `${ctx.packager.appInfo.productFilename}.app`);
        execFileSync('codesign', ['--force', '--deep', '--sign', '-', app], { stdio: 'inherit' });
        // Fails the packaging when the result would not hold together.
        execFileSync('codesign', ['--verify', '--deep', '--strict', app], { stdio: 'inherit' });
        console.log('signed ad hoc and verified:', app);
      },
    },
  });
  console.log('macOS packaging complete ->', releaseDir);
} finally {
  fs.rmSync(stageDir, { recursive: true, force: true });
}
