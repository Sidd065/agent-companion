/**
 * Deleted threads: the computer keeps one for a while ("Recently deleted"), where its daemon can (capability
 * "trash"), and the app says before deleting what goes with the thread.
 */

export const CAP_TRASH = 'trash';

/** How long the daemon keeps a deleted thread (core.TrashRetention); trash.list says it too. */
export const TRASH_DAYS = 30;

export interface DeleteWarning {
  text: string;
  /** Shown under the text as it was written: the start of the thread's notes. */
  quote?: string;
}

export interface DeleteQuestion {
  message: string;
  warnings: DeleteWarning[];
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

/** The start of a note, line breaks kept: at most a few lines and so many characters. */
export function notePreview(note: string, maxChars = 240, maxLines = 6): string {
  const text = note.replace(/\r\n?/g, '\n').trim();
  let lines = text.split('\n');
  let cut = false;
  if (lines.length > maxLines) {
    lines = lines.slice(0, maxLines);
    cut = true;
  }
  let out = lines.join('\n');
  if (out.length > maxChars) {
    out = out.slice(0, maxChars).replace(/\s+\S*$/, '');
    cut = true;
  }
  return cut ? `${out.trimEnd()}…` : out;
}

/**
 * What to ask before deleting a thread, and what to point out: the links to it that deleting ends, and its
 * notes. `trash`: the thread's computer keeps deleted threads; without it, deleting is for good.
 */
export function deleteQuestion(
  thread: { title: string; note?: string; shares?: number; viewers?: number },
  opts: { trash: boolean; host?: string; days?: number },
): DeleteQuestion {
  const days = opts.days ?? TRASH_DAYS;
  const where = opts.host ? ` on ${opts.host}` : '';
  const message = opts.trash
    ? `"${thread.title}" goes to Recently deleted${where}. You can restore it from there for ${days} days; after that it is deleted for good.`
    : `Permanently delete thread "${thread.title}"? This can't be undone.`;
  const warnings: DeleteWarning[] = [];
  const shares = thread.shares ?? 0;
  if (shares > 0) {
    const viewers = thread.viewers ?? 0;
    let text = `It is shared: deleting it ends ${shares === 1 ? 'its share link' : `its ${shares} share links`}`;
    if (viewers > 0) {
      text += viewers === 1 ? ', and the person looking at it now loses it' : `, and the ${viewers} people looking at it now lose it`;
    }
    text += '.';
    if (opts.trash) text += ` Restoring it later does not bring ${shares === 1 ? 'the link' : 'the links'} back.`;
    warnings.push({ text });
  }
  const note = (thread.note ?? '').trim();
  if (note) {
    warnings.push({
      text: opts.trash ? 'It has notes. They stay with it in Recently deleted:' : 'It has notes, and they are deleted with it:',
      quote: notePreview(note),
    });
  }
  return { message, warnings };
}

/** When a thread was deleted, as "5 min ago". */
export function deletedAgo(deletedAt: number, now = Date.now()): string {
  const mins = Math.floor(Math.max(0, now - deletedAt) / 60_000);
  if (mins < 1) return 'just now';
  if (mins < 60) return `${mins} min ago`;
  const hours = Math.floor(mins / 60);
  if (hours < 24) return `${hours} h ago`;
  const days = Math.floor(hours / 24);
  return days === 1 ? 'yesterday' : `${days} days ago`;
}

/** When a deleted thread goes for good, as "in 29 days". */
export function goneIn(expiresAt: number, now = Date.now()): string {
  const ms = expiresAt - now;
  if (ms <= 0) return 'soon';
  // Rounded: a thread deleted a moment ago has 30 days, not 29 and some.
  const hours = ms / 3_600_000;
  if (hours < 1) return 'within the hour';
  if (hours < 23.5) return `in ${plural(Math.round(hours), 'hour', 'hours')}`;
  return `in ${plural(Math.max(1, Math.round(hours / 24)), 'day', 'days')}`;
}

/** A size in bytes, as "12 kB" or "3.4 MB". */
export function trashSize(bytes: number): string {
  if (!bytes || bytes < 1000) return `${Math.max(0, bytes || 0)} B`;
  if (bytes < 1_000_000) return `${Math.round(bytes / 1000)} kB`;
  if (bytes < 1_000_000_000) return `${(bytes / 1_000_000).toFixed(1)} MB`;
  return `${(bytes / 1_000_000_000).toFixed(1)} GB`;
}
