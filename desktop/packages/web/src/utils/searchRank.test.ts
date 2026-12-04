import { describe, expect, it } from 'vitest';
import {
  excerpt,
  hitTier,
  localMatch,
  matchCaption,
  matchLabel,
  rankThreads,
  saidLabel,
  tierSections,
  type LocalMatch,
  type TaggedHit,
} from './searchRank.js';
import { parseSearchTerms } from './sessionHelpers.js';

interface Row {
  id: string;
  hostId: string;
  title: string;
  updatedAt: number;
  cwd?: string;
  branch?: string;
  lastText?: string;
  note?: string;
  archived?: boolean;
  fromSearch?: boolean;
}

const row = (id: string, title: string, updatedAt: number, more: Partial<Row> = {}): Row => ({ id, hostId: 'h1', title, updatedAt, ...more });

/** A hit as a daemon that ranks sends it. */
const hit = (sessionId: string, tier: number, more: Partial<TaggedHit> = {}): TaggedHit => ({
  kind: tier === 1 ? 'session' : 'message',
  sessionId,
  title: sessionId,
  matchKind: tier === 1 ? 'title' : tier === 2 ? 'user' : 'tool',
  tier,
  hostId: 'h1',
  hostName: 'laptop',
  ...more,
});

const local = (hostName = 'laptop') => (s: Row, terms: string[]): LocalMatch | null =>
  s.archived ? null : localMatch(terms, { title: s.title, note: s.note, lastText: s.lastText, cwd: s.cwd, branch: s.branch, hostName });

const fromHit = (h: TaggedHit): Row => ({ id: h.sessionId!, hostId: h.hostId, title: h.title, updatedAt: h.updatedAt ?? 0, fromSearch: true });

const rank = (query: string, sessions: Row[], hits: TaggedHit[], hostName?: string) =>
  rankThreads({ query, sessions, local: local(hostName), hits, fromHit });

describe('the order of search results', () => {
  it('puts the name first, then what was said, then the rest, then what stands on the row: whatever is newest', () => {
    const sessions = [
      row('named', 'Geocoding results', 100),
      row('said', 'Monday', 2000),
      row('tool', 'Tuesday', 9000),
      row('folder', 'Wednesday', 9500, { cwd: '/home/me/geocoding' }),
    ];
    const hits = [
      hit('tool', 3, { updatedAt: 9000, snippet: 'geocoding.csv' }),
      hit('said', 2, { updatedAt: 2000, snippet: 'is the geocoding run finished?' }),
      hit('named', 1, { updatedAt: 100 }),
    ];
    const rows = rank('geocoding', sessions, hits);
    expect(rows.map((r) => r.session.id)).toEqual(['named', 'said', 'tool', 'folder']);
    expect(rows.map((r) => r.tier)).toEqual([1, 2, 3, 4]);
    expect(rows[3]).toMatchObject({ kind: 'folder', snippet: '/home/me/geocoding' });
  });

  it('goes by when the words were said, not by when the thread was last worked in', () => {
    const sessions = [row('long-running', 'A', 9000), row('about-it', 'B', 5000)];
    const hits = [
      hit('long-running', 2, { updatedAt: 100, snippet: 'a word about geocoding in passing' }),
      hit('about-it', 2, { updatedAt: 5000, snippet: 'geocoding: the answer' }),
    ];
    const rows = rank('geocoding', sessions, hits);
    expect(rows.map((r) => r.session.id)).toEqual(['about-it', 'long-running']);
    expect(rows[1]).toMatchObject({ time: 100, saidAt: 100 });
  });

  it('puts a weaker match after a better one of the same group, however new', () => {
    const sessions = [row('report', 'A', 9000), row('portable', 'B', 8000), row('port', 'C', 100)];
    const hits = [
      hit('report', 2, { weak: 4, updatedAt: 9000 }),
      hit('portable', 2, { weak: 1, updatedAt: 8000 }),
      hit('port', 2, { updatedAt: 100 }),
    ];
    expect(rank('port', sessions, hits).map((r) => r.session.id)).toEqual(['port', 'portable', 'report']);
  });

  it('orders the results of two computers together, also when one of them does not rank its results yet', () => {
    const sessions = [
      row('new-name', 'Geocoding', 10),
      { ...row('old-name', 'Geocoding too', 20), hostId: 'h2' },
      { ...row('old-said', 'X', 30), hostId: 'h2' },
      row('new-tool', 'Y', 9000),
      { ...row('old-thought', 'Z', 9500), hostId: 'h2' },
    ];
    const older = (sessionId: string, kind: string, matchKind: string, updatedAt: number): TaggedHit => ({
      kind,
      sessionId,
      title: sessionId,
      matchKind,
      updatedAt,
      snippet: 'geocoding',
      hostId: 'h2',
      hostName: 'pi',
    });
    const hits = [
      // The computer that does not rank sends the newest first.
      older('old-thought', 'message', 'thought', 9500),
      older('old-said', 'message', 'agent', 30),
      older('old-name', 'session', 'title', 20),
      hit('new-name', 1, { updatedAt: 10 }),
      hit('new-tool', 3, { updatedAt: 9000, snippet: 'geocoding.csv' }),
    ];
    const rows = rank('geocoding', sessions, hits);
    expect(rows.map((r) => r.session.id)).toEqual(['old-name', 'new-name', 'old-said', 'old-thought', 'new-tool']);
    expect(rows.map((r) => r.tier)).toEqual([1, 1, 2, 3, 3]);
  });

  it('shows a thread once: for its name, with the place the words are also said in', () => {
    const rows = rank(
      'geocoding',
      [row('both', 'Geocoding fix', 100)],
      [hit('both', 1, { updatedAt: 100, snippet: 'All done.' }), hit('both', 2, { updatedAt: 90, matchKind: 'agent', snippet: 'The geocoding fix is in.' })],
    );
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatchObject({ tier: 1, time: 100, kind: 'agent', snippet: 'The geocoding fix is in.', saidAt: 90 });
  });

  it('shows a thread the app knows nothing about (one never opened here) from what the search says', () => {
    const rows = rank('geocoding', [], [hit('history-1', 2, { updatedAt: 50, title: 'An older one', snippet: 'geocoding' })]);
    expect(rows).toHaveLength(1);
    expect(rows[0].session).toMatchObject({ id: 'history-1', title: 'An older one', fromSearch: true });
  });

  it('shows an archived thread only when the search on its computer found it', () => {
    const archived = row('gone', 'Geocoding archive', 100, { archived: true });
    expect(rank('geocoding', [archived], [])).toHaveLength(0);
    expect(rank('geocoding', [archived], [hit('gone', 1, { updatedAt: 100 })]).map((r) => r.session.id)).toEqual(['gone']);
  });

  it('finds by itself what only the app knows, and what it can see before a computer has answered', () => {
    const sessions = [
      row('by-name', 'Geocoding', 10),
      row('by-note', 'A', 20, { note: 'next: ask about the geocoding quota' }),
      row('by-last-message', 'B', 30, { lastText: 'The geocoding is done.' }),
      row('by-branch', 'C', 40, { branch: 'feat/geocoding' }),
      row('not-at-all', 'D', 50),
    ];
    const rows = rank('geocoding', sessions, []);
    expect(rows.map((r) => [r.session.id, r.tier, r.kind])).toEqual([
      ['by-name', 1, 'title'],
      ['by-last-message', 2, 'agent'],
      ['by-note', 2, 'note'],
      ['by-branch', 4, 'branch'],
    ]);
    expect(rows[2].snippet).toBe('next: ask about the geocoding quota');
  });

  it('takes what the computer found over what the app saw of the same message: it knows when it was said', () => {
    const rows = rank(
      'geocoding',
      [row('s', 'A', 9000, { lastText: 'The geocoding is done.' })],
      [hit('s', 2, { matchKind: 'agent', updatedAt: 4000, snippet: 'The geocoding is done.' })],
    );
    expect(rows[0]).toMatchObject({ tier: 2, time: 4000, saidAt: 4000 });
  });

  it('counts a thread found by words in different places for the weakest of them', () => {
    const sessions = [row('s', 'Release notes', 10, { cwd: '/work/app' })];
    expect(rank('notes pi', sessions, [], 'pi')[0]).toMatchObject({ tier: 4, kind: 'computer' });
    expect(rank('release notes', sessions, [], 'pi')[0]).toMatchObject({ tier: 1 });
    expect(rank('notes nowhere', sessions, [], 'pi')).toHaveLength(0);
  });

  it('is always the same for results that are equally good', () => {
    const sessions = [row('c', 'T', 5), row('a', 'T', 5), row('b', 'T', 5)];
    const hits = ['b', 'c', 'a'].map((id) => hit(id, 2, { updatedAt: 5 }));
    expect(rank('x', sessions, hits).map((r) => r.session.id)).toEqual(['a', 'b', 'c']);
  });

  it('has nothing for an empty search', () => {
    expect(rank('  ', [row('s', 'A', 1)], [])).toEqual([]);
  });
});

describe('what a hit counts for', () => {
  it('is what the daemon says', () => {
    expect(hitTier({ kind: 'message', matchKind: 'plan', tier: 2 })).toBe(2);
    expect(hitTier({ kind: 'message', matchKind: 'history', tier: 3 })).toBe(3);
  });
  it('follows from where the words were found for a daemon that does not say', () => {
    expect(hitTier({ kind: 'session', matchKind: 'title' })).toBe(1);
    expect(hitTier({ kind: 'message', matchKind: 'user' })).toBe(2);
    expect(hitTier({ kind: 'message', matchKind: 'agent' })).toBe(2);
    expect(hitTier({ kind: 'message', matchKind: 'aside' })).toBe(2);
    for (const k of ['thought', 'tool', 'plan', 'perm', 'notice', 'history', undefined]) {
      expect(hitTier({ kind: 'message', matchKind: k })).toBe(3);
    }
  });
});

describe('what is shown of a result', () => {
  it('groups the results under what they were found in', () => {
    const rows = rank(
      'x',
      [row('a', 'x', 3), row('b', 'B', 2), row('c', 'C', 1)],
      [hit('b', 2, { updatedAt: 2 }), hit('c', 2, { updatedAt: 1 })],
    );
    expect(tierSections(rows).map((s) => [s.label, s.rows.map((r) => r.session.id)])).toEqual([
      ['In the name', ['a']],
      ['In messages', ['b', 'c']],
    ]);
  });

  it('says who said it and when', () => {
    const now = new Date(2026, 11, 4, 18, 0);
    expect(matchLabel('user')).toBe('You');
    expect(matchLabel('agent')).toBe('');
    expect(matchLabel('tool')).toBe('Tool call');
    expect(matchLabel('something-new')).toBe('something-new');
    expect(saidLabel(undefined, now)).toBe('');
    expect(saidLabel(new Date(2026, 10, 3, 9, 5).getTime(), now)).toMatch(/3/);
    expect(saidLabel(new Date(2026, 10, 3, 9, 5).getTime(), now)).not.toMatch(/2026/);
    expect(saidLabel(new Date(2025, 10, 3, 9, 5).getTime(), now)).toMatch(/2025/);
    expect(saidLabel(new Date(2026, 11, 4, 9, 5).getTime(), now)).toMatch(/9.05|09.05/);
    expect(matchCaption({ kind: 'tool' }, now)).toBe('Tool call');
    expect(matchCaption({ kind: 'agent' }, now)).toBe('');
    expect(matchCaption({ kind: 'user', saidAt: new Date(2025, 10, 3).getTime() }, now)).toMatch(/^You · .*2025/);
  });

  it('cuts a piece around the first word found', () => {
    const text = 'Start. ' + 'Nothing here. '.repeat(20) + 'The geocoding quota is used up. ' + 'More text. '.repeat(20);
    const cut = excerpt(text, parseSearchTerms('geocoding'));
    expect(cut).toContain('The geocoding quota is used up.');
    expect(cut.startsWith('…')).toBe(true);
    expect(cut.endsWith('…')).toBe(true);
    expect(cut.length).toBeLessThan(160);
    expect(excerpt('short text', parseSearchTerms('short'))).toBe('short text');
  });
});
