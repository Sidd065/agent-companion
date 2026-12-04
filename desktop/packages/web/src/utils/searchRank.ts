import type { SearchHit, SessionSummary } from '@agentc/protocol';
import { foldSearchText, parseSearchTerms } from './sessionHelpers.js';

/**
 * The order search results are shown in.
 *
 * A search looks in a thread's name, in what was said in it, in everything else that happened in it (thinking,
 * tool calls and their output) and in what stands on its row (folder, branch, computer). These are worth less
 * and less: a thread named after what was typed is nearly always the one that was meant; one where the words
 * only turn up in the output of a command hardly ever is. So the results come in that order, and within each
 * group the best match first and then the newest: what was said last week before what was said in spring.
 *
 * The daemon looks through the threads themselves and says for each hit what it counts for (`tier`) and how
 * weak a match it is there (`weak`). Here the hits of all computers are put into one list in the same order,
 * together with what only the app knows (a thread's note, the name of its computer). A daemon from before it
 * ranked its hits says neither: then the tier follows from where the words were found.
 */

/** The thread's name. */
export const TIER_NAME = 1;
/** Something the user or the assistant said. */
export const TIER_MESSAGE = 2;
/** What happened along the way: thinking, tool calls, notices. */
export const TIER_OTHER = 3;
/** What stands on the thread's row: its folder, branch, computer, agent. Only the app looks at these. */
export const TIER_DETAIL = 4;
export type MatchTier = 1 | 2 | 3 | 4;

export const TIER_LABELS: Record<MatchTier, string> = {
  1: 'In the name',
  2: 'In messages',
  3: 'In thinking and tool calls',
  4: 'In the folder, branch or computer',
};

export type TaggedHit = SearchHit & { hostId: string; hostName: string };

/** The tier a hit counts in: what the daemon says, or what follows from where the words were found. */
export function hitTier(hit: Pick<SearchHit, 'kind' | 'matchKind' | 'tier'>): MatchTier {
  if (hit.tier === TIER_NAME || hit.tier === TIER_MESSAGE || hit.tier === TIER_OTHER) return hit.tier;
  if (hit.kind === 'session' || hit.matchKind === 'title') return TIER_NAME;
  if (hit.matchKind === 'user' || hit.matchKind === 'agent' || hit.matchKind === 'aside') return TIER_MESSAGE;
  return TIER_OTHER;
}

/** What the words were found in, for the line under a result. Empty for a message of the assistant's. */
export function matchLabel(kind: string | undefined): string {
  switch (kind) {
    case undefined:
    case '':
    case 'title':
    case 'agent':
      return '';
    case 'user':
      return 'You';
    case 'aside':
      return 'Side question';
    case 'question':
      return 'Question';
    case 'draft':
      return 'Not sent yet';
    case 'plan':
      return 'Plan';
    case 'thought':
      return 'Thinking';
    case 'tool':
      return 'Tool call';
    case 'attachment':
      return 'Attachment';
    case 'perm':
      return 'Permission request';
    case 'notice':
      return 'Notice';
    case 'history':
      return 'Summary';
    case 'note':
      return 'Note';
    case 'folder':
      return 'Folder';
    case 'branch':
      return 'Branch';
    case 'computer':
      return 'Computer';
    case 'agentName':
      return 'Agent';
    default:
      return kind;
  }
}

/** When something was said, short: the time for today, the day for this year, the day and year before that. */
export function saidLabel(ms: number | undefined, now = new Date()): string {
  if (!ms) return '';
  const d = new Date(ms);
  if (d.toDateString() === now.toDateString()) {
    return d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
  }
  if (d.getFullYear() === now.getFullYear()) {
    return d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
  }
  return d.toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' });
}

/** What the app knows about a thread without asking its computer. */
export interface LocalFields {
  title?: string | null;
  note?: string | null;
  /** The assistant's last message, as the list has it. */
  lastText?: string | null;
  cwd?: string | null;
  branch?: string | null;
  hostName?: string | null;
  agent?: string | null;
}

export interface LocalMatch {
  tier: MatchTier;
  /** What the words were found in (see matchLabel). */
  kind: string;
  snippet?: string;
}

/** A short piece of a text around the first of the words found in it. */
export function excerpt(text: string, terms: string[], before = 40, after = 100): string {
  const flat = text.replace(/\s+/g, ' ').trim();
  const folded = foldSearchText(flat);
  let at = -1;
  for (const t of terms) {
    const i = folded.indexOf(t);
    if (i >= 0 && (at < 0 || i < at)) at = i;
  }
  // Folding changes the length of a few letters; then the place is only roughly right, which is enough here.
  at = Math.max(0, Math.min(at, flat.length));
  const start = Math.max(0, at - before);
  const end = Math.min(flat.length, at + after);
  return (start > 0 ? '…' : '') + flat.slice(start, end).trim() + (end < flat.length ? '…' : '');
}

/**
 * What the app itself finds for a thread: every word must be in one of the things it knows about it. The
 * thread then counts for the weakest of the places that were needed, as it does on the daemon: "rpi notes"
 * with "notes" in the name and "rpi" the computer is a match on the computer.
 */
export function localMatch(terms: string[], f: LocalFields): LocalMatch | null {
  if (terms.length === 0) return null;
  const fields = [
    { tier: TIER_NAME, kind: 'title', text: f.title },
    { tier: TIER_MESSAGE, kind: 'note', text: f.note },
    { tier: TIER_MESSAGE, kind: 'agent', text: f.lastText },
    { tier: TIER_DETAIL, kind: 'branch', text: f.branch },
    { tier: TIER_DETAIL, kind: 'folder', text: f.cwd },
    { tier: TIER_DETAIL, kind: 'computer', text: f.hostName },
    { tier: TIER_DETAIL, kind: 'agentName', text: f.agent },
  ]
    .filter((x): x is { tier: MatchTier; kind: string; text: string } => Boolean(x.text))
    .map((x) => ({ ...x, folded: foldSearchText(x.text) }));
  let weakest: (typeof fields)[number] | undefined;
  for (const term of terms) {
    // The strongest place that has the word.
    const place = fields.find((x) => x.folded.includes(term));
    if (!place) return null;
    if (!weakest || place.tier > weakest.tier) weakest = place;
  }
  if (!weakest) return null;
  return {
    tier: weakest.tier,
    kind: weakest.kind,
    snippet: weakest.kind === 'title' ? undefined : excerpt(weakest.text, terms),
  };
}

/** A thread that was found, with what its place in the list goes by and what to show under it. */
export interface RankedThread<S> {
  key: string;
  session: S;
  tier: MatchTier;
  /** Orders the threads of one tier, lower first (see SearchHit.weak). */
  weak: number;
  /** What "newest first" goes by: when the words were said, or when the thread was last worked in. */
  time: number;
  /** Where the piece shown under the row is from (see matchLabel). */
  kind?: string;
  snippet?: string;
  /** When that piece was said, where it is something that was said. */
  saidAt?: number;
}

const keyOf = (hostId: string, sessionId: string) => `${hostId}:${sessionId}`;

function betterHit(a: TaggedHit, b: TaggedHit): boolean {
  const ta = hitTier(a);
  const tb = hitTier(b);
  if (ta !== tb) return ta < tb;
  if ((a.weak ?? 0) !== (b.weak ?? 0)) return (a.weak ?? 0) < (b.weak ?? 0);
  return (a.updatedAt ?? 0) > (b.updatedAt ?? 0);
}

export function rankThreads<S extends { id: string; hostId: string; updatedAt?: number }>(opts: {
  query: string;
  /** The threads the app knows, already narrowed to the computer picked. */
  sessions: S[];
  /**
   * What the app itself finds for a thread. null when it finds nothing, and for a thread that is only to be
   * shown when the search on its computer found it (an archived one, one of another project than the one picked).
   */
  local: (s: S, terms: string[]) => LocalMatch | null;
  /** What the computers found. */
  hits: TaggedHit[];
  /** A row for a thread that only the search knows: one that was never opened here. */
  fromHit: (hit: TaggedHit) => S;
}): RankedThread<S>[] {
  const terms = parseSearchTerms(opts.query);
  if (terms.length === 0) return [];

  // For each thread: the hit in its name, and the best of the hits in its text.
  const found = new Map<string, { name?: TaggedHit; text?: TaggedHit }>();
  for (const hit of opts.hits) {
    if (!hit.sessionId) continue;
    const key = keyOf(hit.hostId, hit.sessionId);
    const cur = found.get(key) ?? {};
    if (hit.kind === 'session') cur.name ??= hit;
    else if (!cur.text || betterHit(hit, cur.text)) cur.text = hit;
    found.set(key, cur);
  }

  const rows: RankedThread<S>[] = [];
  const add = (key: string, session: S, lastWorkedIn: number, local: LocalMatch | null, hit: { name?: TaggedHit; text?: TaggedHit }) => {
    type Candidate = Omit<RankedThread<S>, 'key' | 'session'>;
    const candidates: Candidate[] = [];
    if (hit.name) candidates.push({ tier: TIER_NAME, weak: 0, time: lastWorkedIn });
    if (hit.text) {
      candidates.push({
        tier: hitTier(hit.text),
        weak: hit.text.weak ?? 0,
        time: hit.text.updatedAt || lastWorkedIn,
        kind: hit.text.matchKind,
        snippet: hit.text.snippet,
        saidAt: hit.text.updatedAt,
      });
    }
    if (local) candidates.push({ tier: local.tier, weak: 0, time: lastWorkedIn, kind: local.kind, snippet: local.snippet });
    // The strongest; of two equally strong, what the computer found (it knows when the words were said).
    let best: Candidate | undefined;
    for (const c of candidates) {
      if (!best || c.tier < best.tier || (c.tier === best.tier && c.weak < best.weak)) best = c;
    }
    if (!best) return;
    // A thread found by its name also shows where else the words are.
    const also = candidates.find((c) => c !== best && c.snippet);
    if (!best.snippet && also) best = { ...best, kind: also.kind, snippet: also.snippet, saidAt: also.saidAt };
    rows.push({ key, session, ...best });
  };

  for (const s of opts.sessions) {
    const key = keyOf(s.hostId, s.id);
    const hit = found.get(key);
    found.delete(key);
    const local = opts.local(s, terms);
    if (!local && !hit) continue;
    add(key, s, s.updatedAt ?? 0, local, hit ?? {});
  }
  // Threads only the search knows.
  for (const [key, hit] of found) {
    const first = hit.name ?? hit.text;
    if (!first) continue;
    add(key, opts.fromHit(first), (hit.name ?? hit.text)?.updatedAt ?? 0, null, hit);
  }

  rows.sort((a, b) => a.tier - b.tier || a.weak - b.weak || b.time - a.time || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0));
  return rows;
}

/** A row for a thread that only the search knows: one of an agent's own records that was never opened here. */
export function threadFromHit(hit: TaggedHit): SessionSummary & { hostId: string; hostName: string } {
  return {
    id: hit.sessionId ?? '',
    agent: hit.agent || 'agy',
    title: hit.title || 'Untitled session',
    cwd: hit.path || '',
    projectId: hit.projectId,
    state: 'history',
    updatedAt: hit.updatedAt || 0,
    createdAt: hit.updatedAt || 0,
    archived: false,
    pinned: false,
    settled: false,
    turns: 0,
    pendingPermissions: 0,
    queued: 0,
    known: true,
    live: false,
    skipPermissions: false,
    contextUsed: 0,
    contextSize: 0,
    usage: { inputTokens: 0, outputTokens: 0, cachedReadTokens: 0, cachedWriteTokens: 0, thoughtTokens: 0, totalTokens: 0 },
    hostId: hit.hostId,
    hostName: hit.hostName,
  };
}

/**
 * Whether what the computers found for `answered` may still be shown while `typed` stands in the field: yes
 * while more is typed after it or some of it is taken back, no once the words are others.
 */
export function stillAnswers(answered: string, typed: string): boolean {
  return answered !== '' && (typed.startsWith(answered) || answered.startsWith(typed));
}

/** The found threads group by group, in the order they are shown. */
export function tierSections<S>(rows: RankedThread<S>[]): Array<{ tier: MatchTier; label: string; rows: RankedThread<S>[] }> {
  const out: Array<{ tier: MatchTier; label: string; rows: RankedThread<S>[] }> = [];
  for (const r of rows) {
    const last = out[out.length - 1];
    if (last && last.tier === r.tier) last.rows.push(r);
    else out.push({ tier: r.tier, label: TIER_LABELS[r.tier], rows: [r] });
  }
  return out;
}

/** The line under a found thread: where the words were found and when, before the piece itself. */
export function matchCaption(row: Pick<RankedThread<unknown>, 'kind' | 'saidAt'>, now = new Date()): string {
  return [matchLabel(row.kind), saidLabel(row.saidAt, now)].filter(Boolean).join(' · ');
}
