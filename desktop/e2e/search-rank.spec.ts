import fs from 'node:fs';
import path from 'node:path';
import { _electron as electron, expect, test, type ElectronApplication, type Page } from '@playwright/test';
import { createHermeticDaemon, ensureGoBinaries, makeE2ETempDir, type HermeticDaemon } from './daemon-harness';

/**
 * What a search puts first, in the app, against a real daemon.
 *
 * The daemon has five sessions of the agent's own that were never opened here: one named after the word, two
 * where the word was said, one where a longer word starts with it, and one where it only turns up in what a
 * tool gave back. The last of these is the newest and the first the oldest, so going by time alone (as search
 * used to) would list them the other way round.
 */

const DESKTOP_ROOT = path.resolve(__dirname, '..');
const MAIN_ENTRY = path.join(DESKTOP_ROOT, 'packages/desktop-main/dist/main.cjs');

interface Seed {
  id: string;
  title: string;
  updatedAt: string;
  lines: Array<{ type: string; at: string; content: string }>;
}

const SEEDS: Seed[] = [
  {
    id: 'rank-name',
    title: 'Quokka migration',
    updatedAt: '2026-10-01T04:00:00Z',
    lines: [{ type: 'USER_INPUT', at: '2026-10-01T04:00:00Z', content: 'Move the tables over.' }],
  },
  {
    id: 'rank-said-old',
    title: 'Alpha',
    updatedAt: '2026-11-10T04:00:00Z',
    lines: [{ type: 'USER_INPUT', at: '2026-11-10T04:00:00Z', content: '<USER_REQUEST>\nWhat does the quokka count give today?\n</USER_REQUEST>' }],
  },
  {
    id: 'rank-said-new',
    title: 'Beta',
    updatedAt: '2026-11-20T04:00:00Z',
    lines: [
      { type: 'USER_INPUT', at: '2026-11-20T03:59:00Z', content: 'And now?' },
      { type: 'PLANNER_RESPONSE', at: '2026-11-20T04:00:00Z', content: 'The quokka is fine.' },
    ],
  },
  {
    id: 'rank-longer-word',
    title: 'Gamma',
    updatedAt: '2026-11-25T04:00:00Z',
    lines: [{ type: 'PLANNER_RESPONSE', at: '2026-11-25T04:00:00Z', content: 'Welcome to quokkaland.' }],
  },
  {
    id: 'rank-tool',
    title: 'Delta',
    updatedAt: '2026-12-01T04:00:00Z',
    lines: [
      { type: 'USER_INPUT', at: '2026-12-01T03:59:00Z', content: 'List the files.' },
      { type: 'RUN_COMMAND', at: '2026-12-01T04:00:00Z', content: 'quokka.csv notes.txt' },
    ],
  },
];

/** The agent's own records of the sessions, where the daemon looks for the ones it has never opened. */
function seedSessions(homeDir: string): void {
  const agyData = path.join(homeDir, '.gemini', 'antigravity-cli');
  fs.mkdirSync(path.join(agyData, 'conversations'), { recursive: true });
  fs.mkdirSync(path.join(agyData, 'cache'), { recursive: true });
  const conversations: Record<string, unknown> = {};
  for (const s of SEEDS) {
    fs.writeFileSync(path.join(agyData, 'conversations', `${s.id}.db`), 'db');
    conversations[s.id] = { summary: { Title: s.title, NumSteps: s.lines.length, UpdatedAt: s.updatedAt, WorkspaceURIs: [`file://${homeDir}`] } };
    const logs = path.join(agyData, 'brain', s.id, '.system_generated', 'logs');
    fs.mkdirSync(logs, { recursive: true });
    fs.writeFileSync(
      path.join(logs, 'transcript.jsonl'),
      s.lines.map((l) => JSON.stringify({ type: l.type, created_at: l.at, content: l.content })).join('\n') + '\n',
    );
  }
  fs.writeFileSync(path.join(agyData, 'cache', 'conversation_metadata.json'), JSON.stringify({ conversations }));
}

test.describe('search results, the best first', () => {
  let host: HermeticDaemon;
  let app: ElectronApplication | null = null;
  let page: Page;
  let configDir = '';

  test.beforeAll(async () => {
    ensureGoBinaries();
    host = await createHermeticDaemon('searchrank');
    seedSessions(host.homeDir);
    await host.start();
    configDir = makeE2ETempDir('searchrank-cfg');
    app = await electron.launch({
      args: [MAIN_ENTRY, '--no-sandbox', '--disable-gpu', '--disable-dev-shm-usage'],
      env: { ...process.env, AGENTC_DESKTOP_TEST: '1', AGENTC_DESKTOP_CONFIG_DIR: configDir, AGENTC_LOCAL_SOCK: host.socketPath },
    });
    page = await app.firstWindow();
    await page.waitForLoadState('domcontentloaded');
    await page.setViewportSize({ width: 1366, height: 900 });
    await page.getByTestId('empty-pair-btn').click();
    await page.getByTestId('one-click-local-pair-btn').click();
    await expect(page.getByTestId('pair-modal')).toBeHidden();
  });

  test.afterAll(async () => {
    if (app) await app.close().catch(() => {});
    await host?.cleanup();
    if (configDir) fs.rmSync(configDir, { recursive: true, force: true });
  });

  const rowsShown = () =>
    page
      .getByTestId('search-results')
      .locator('[data-testid^="thread-row-"]')
      .evaluateAll((els) => els.map((e) => (e.getAttribute('data-testid') || '').replace('thread-row-', '')));

  test('the sidebar lists the name first, then what was said, then the rest', async () => {
    await page.getByTestId('sidebar-search-input').fill('quokka');
    await expect
      .poll(rowsShown, { timeout: 15_000 })
      .toEqual(['rank-name', 'rank-said-new', 'rank-said-old', 'rank-longer-word', 'rank-tool']);

    // Under what each was found in.
    await expect(page.getByTestId('search-tier-1')).toContainText('In the name (1)');
    await expect(page.getByTestId('search-tier-1').locator('[data-testid^="thread-row-"]')).toHaveCount(1);
    await expect(page.getByTestId('search-tier-2')).toContainText('In messages (3)');
    await expect(page.getByTestId('search-tier-3')).toContainText('In thinking and tool calls (1)');

    // Each says who said it, and shows the place.
    await expect(page.getByTestId('sidebar-search-snippet-rank-said-old')).toContainText('You');
    await expect(page.getByTestId('sidebar-search-snippet-rank-said-old')).toContainText('What does the quokka count give today?');
    await expect(page.getByTestId('sidebar-search-snippet-rank-said-old')).toContainText('10');
    await expect(page.getByTestId('sidebar-search-snippet-rank-said-new')).toContainText('The quokka is fine.');
    await expect(page.getByTestId('sidebar-search-snippet-rank-tool')).toContainText('Tool call');
    await expect(page.getByTestId('sidebar-search-snippet-rank-tool')).toContainText('quokka.csv');
    // The one found by its name needs no such line.
    await expect(page.getByTestId('sidebar-search-snippet-rank-name')).toHaveCount(0);
    await page.screenshot({ path: test.info().outputPath('search-ranked.png') });
  });

  test('more words narrow it down, and an empty field brings the usual list back', async () => {
    await page.getByTestId('sidebar-search-input').fill('quokka count');
    await expect.poll(rowsShown, { timeout: 15_000 }).toEqual(['rank-said-old']);

    await page.getByTestId('sidebar-search-input').fill('nothing-has-this-word');
    await expect(page.getByTestId('search-results')).toContainText('Nothing found', { timeout: 15_000 });

    // The usual list again: every thread, the one last worked in first.
    await page.getByTestId('sidebar-search-input').fill('');
    await expect(page.getByTestId('search-results')).toHaveCount(0);
    await expect(page.getByTestId('sidebar')).toContainText('Active (5)');
    await expect
      .poll(() => page.locator('[data-testid^="thread-row-"]').evaluateAll((els) => els.map((e) => (e.getAttribute('data-testid') || '').replace('thread-row-', ''))))
      .toEqual(['rank-tool', 'rank-longer-word', 'rank-said-new', 'rank-said-old', 'rank-name']);
  });

  test('the command palette lists them in the same order', async () => {
    await page.keyboard.press('ControlOrMeta+k');
    const palette = page.getByTestId('command-palette');
    await expect(palette).toBeVisible();
    await page.getByTestId('command-palette-input').fill('quokka');
    const rows = palette.locator('button');
    await expect(rows).toHaveCount(5, { timeout: 15_000 });
    const expected: Array<[string, string]> = [
      ['Quokka migration', 'Threads'],
      ['Beta', 'In messages'],
      ['Alpha', 'In messages'],
      ['Gamma', 'In messages'],
      ['Delta', 'In thinking, tools'],
    ];
    for (const [i, [title, group]] of expected.entries()) {
      await expect(rows.nth(i)).toContainText(title);
      await expect(rows.nth(i)).toContainText(group, { ignoreCase: true });
    }
    await expect(rows.nth(2)).toContainText('You');
    await page.keyboard.press('Escape');
    await expect(palette).toBeHidden();
  });
});
