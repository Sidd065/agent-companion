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
