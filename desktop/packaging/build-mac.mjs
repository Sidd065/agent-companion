// Packages the desktop app for macOS: release/mac*/Agent Companion.app plus a .dmg.
// Unsigned (ad-hoc) build for local use. Run `npm run build` first (package:mac does).
import { build } from 'electron-builder';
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
    mac: ['dir', 'dmg'],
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
        target: [{ target: 'dir' }, { target: 'dmg' }],
        identity: null, // no Developer ID: ad-hoc signed, for local installs
        hardenedRuntime: false,
        gatekeeperAssess: false,
      },
      dmg: { artifactName: 'Agent-Companion-${version}-${arch}.dmg' },
    },
  });
  console.log('macOS packaging complete ->', releaseDir);
} finally {
  fs.rmSync(stageDir, { recursive: true, force: true });
}
