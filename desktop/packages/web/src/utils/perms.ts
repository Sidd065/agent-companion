import type { TranscriptItem } from '@agentc/protocol';

/**
 * Whether a request from the agent (a permission, a question, a plan to review) is still waiting for an answer.
 *
 * The host keeps this on the transcript item: "pending" until answered, then "resolved", or "cancelled" when the
 * turn was stopped or the agent restarted before anyone answered. A cancelled request has no chosen option, so
 * "nothing chosen yet" is not the same as "waiting"; it is only the fallback for an item without a state.
 */
export function isPendingPerm(it: TranscriptItem): boolean {
  if (it.kind !== 'perm' || !it.perm) return false;
  if (it.state) return it.state === 'pending';
  return !it.perm.chosen;
}

/**
 * How it reads when the host refused a request because no one answered it in time ("no answer in 2 min"), or null
 * when someone answered. With permissions bypassed, Claude Code still asks about a few things (a removal it can't
 * check, a tool it doesn't know); the host refuses those after a while so a turn no one watches goes on.
 */
export function unansweredRefusal(it: TranscriptItem): string | null {
  if (it.kind !== 'perm' || !it.perm || it.state !== 'resolved') return null;
  const a = it.perm.answer as { unanswered?: unknown; afterMs?: unknown } | null | undefined;
  if (!a || typeof a !== 'object' || a.unanswered !== true) return null;
  const ms = typeof a.afterMs === 'number' && a.afterMs > 0 ? a.afterMs : 0;
  if (ms === 0) return 'no answer';
  if (ms % 60000 === 0) return `no answer in ${ms / 60000} min`;
  if (ms % 1000 === 0) return `no answer in ${ms / 1000} s`;
  return `no answer in ${ms} ms`;
}
