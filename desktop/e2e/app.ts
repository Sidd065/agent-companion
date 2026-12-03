import path from 'node:path';

const DESKTOP_ROOT = path.resolve(__dirname, '..');
const MAIN_ENTRY = path.join(DESKTOP_ROOT, 'packages/desktop-main/dist/main.cjs');

/**
 * What a test starts as "the laptop app": the build in this checkout or, when AGENTC_E2E_APP names an
 * executable, a packaged app (the `agent-companion` binary inside an unpacked .deb or AppImage).
 *
 * A release ships the packages, not the checkout, and the two have differed before (a file missing from the
 * package, a version the app did not know). The same tests run against both; `scripts/release-check.sh
 * --packaged <folder>` does that for a release folder. With it go AGENTC_E2E_DAEMON (the agentc binary to run
 * against, see daemon-harness.ts) and AGENTC_E2E_VERSION (the version both have to report).
 */
export function appToLaunch(): { executablePath?: string; args: string[] } {
  const flags = ['--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage'];
  const packaged = process.env.AGENTC_E2E_APP;
  return packaged ? { executablePath: packaged, args: flags } : { args: [MAIN_ENTRY, ...flags] };
}
