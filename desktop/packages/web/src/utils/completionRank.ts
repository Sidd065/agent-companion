/** An entry of the "/" (commands) or "$" (skills) list in the message box. */
export interface Completion {
  name: string;
  description?: string;
}

/** How an entry matches what was typed after "/" or "$". Lower is better; -1 is no match. */
const EXACT = 0;
const NAME_PREFIX = 1;
const NAME_CONTAINS = 2;
const DESCRIPTION_ONLY = 3;

function matchTier(entry: Completion, query: string): number {
  const name = entry.name.toLowerCase();
  if (!query) return NAME_PREFIX;
  if (name === query) return EXACT;
  if (name.startsWith(query)) return NAME_PREFIX;
  if (name.includes(query)) return NAME_CONTAINS;
  if ((entry.description ?? '').toLowerCase().includes(query)) return DESCRIPTION_ONLY;
  return -1;
}

/**
 * The entries that match what was typed, best first: the exact name, then names that start with it, then names
 * that contain it, then entries found only through their description. Within each group the given order stays
 * (the app's own commands before the agent's).
 */
export function rankCompletions<T extends Completion>(entries: T[], query: string): T[] {
  const q = query.trim().toLowerCase();
  return entries
    .map((entry, index) => ({ entry, index, tier: matchTier(entry, q) }))
    .filter((m) => m.tier >= 0)
    .sort((a, b) => a.tier - b.tier || a.index - b.index)
    .map((m) => m.entry);
}

/**
 * Whether Enter should complete the highlighted entry (Tab and a click always do). Not when what was typed already
 * is the full name of one: Enter then sends it as it is. Not when the entry was found only through its description
 * either: "/review" must not become "/diff" because the description of /diff mentions a review.
 */
export function completionAcceptsOnEnter(ranked: Completion[], index: number, query: string): boolean {
  const q = query.trim().toLowerCase();
  const entry = ranked[index];
  if (!entry) return false;
  if (q && ranked.some((c) => c.name.toLowerCase() === q)) return false;
  const tier = matchTier(entry, q);
  return tier === NAME_PREFIX || tier === NAME_CONTAINS;
}
