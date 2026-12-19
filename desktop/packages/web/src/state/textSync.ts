/**
 * Text the user writes for themselves in a thread, the same on all their devices: the message they have not
 * sent yet (begun on the laptop, finished on the phone), and their notes on the thread.
 *
 * The computer the thread runs on keeps the text (daemon/internal/core/synced.go) and tells every app when it
 * changes. This is the app's side of that, for one kind of text. It decides two things:
 *
 *  - when what was typed here goes to the computer: a moment after the last keystroke, and at once when asked
 *    (leaving the thread, closing the window);
 *  - whether what the computer says replaces what is here. It does, unless something typed here is still on
 *    its way (then that will be the last word). After being out of touch, whichever was written last stays.
 *
 * Where the text itself lives is not this module's business: it is handed a few functions for that (the drafts
 * are in draftStore, the notes in the app's state). A computer with an older daemon keeps no such text; for
 * its threads nothing is sent and nothing is taken, and the text stays on this device as it always did.
 */

export interface LocalText {
  text: string;
  /** When it was last changed on this device (this device's clock, ms). */
  editedAt: number;
  /** The text as this device and the computer last had it in common; undefined when they never compared. */
  synced?: string;
}

export interface TextSyncPort {
  /** Whether that computer keeps this kind of text for the user's devices. */
  canSync(hostId: string): boolean;
  /** Hands the text to the computer. Rejects when it could not be handed over. */
  push(hostId: string, sessionId: string, text: string): Promise<unknown>;
  read(hostId: string, sessionId: string): LocalText;
  /** Puts another device's text in the place of what is here. */
  replace(hostId: string, sessionId: string, text: string): void;
  /** Remembers the text this device and the computer have in common. */
  agreed(hostId: string, sessionId: string, text: string): void;
}

interface Pending {
  timer: ReturnType<typeof setTimeout> | null;
  sending: boolean;
}

export class TextSync {
  private pending = new Map<string, Pending>();

  constructor(
    private port: TextSyncPort,
    /** How long after the last keystroke the text is sent. */
    private delayMs = 600,
  ) {}

  private key(hostId: string, sessionId: string): string {
    return `${hostId}:${sessionId}`;
  }

  private state(hostId: string, sessionId: string): Pending {
    const k = this.key(hostId, sessionId);
    let p = this.pending.get(k);
    if (!p) {
      p = { timer: null, sending: false };
      this.pending.set(k, p);
    }
    return p;
  }

  /** The text of a thread changed on this device. */
  edited(hostId: string, sessionId: string): void {
    if (!hostId || !sessionId || !this.port.canSync(hostId)) return;
    const p = this.state(hostId, sessionId);
    const local = this.port.read(hostId, sessionId);
    if (local.synced !== undefined && local.text === local.synced) {
      // Nothing the computer does not have (the text was put here by this module, or typed and taken back).
      if (p.timer) clearTimeout(p.timer);
      p.timer = null;
      return;
    }
    if (p.timer) clearTimeout(p.timer);
    p.timer = setTimeout(() => {
      p.timer = null;
      void this.send(hostId, sessionId);
    }, this.delayMs);
  }

  /** Sends what waits, now: for one thread, or for all of them. */
  flush(hostId?: string, sessionId?: string): void {
    for (const [k, p] of this.pending) {
      if (!p.timer) continue;
      const i = k.indexOf(':');
      const h = k.slice(0, i);
      const s = k.slice(i + 1);
      if (hostId !== undefined && (h !== hostId || (sessionId !== undefined && s !== sessionId))) continue;
      clearTimeout(p.timer);
      p.timer = null;
      void this.send(h, s);
    }
  }

  /**
   * Sends what waits for a thread now, and resolves when the computer has it (or could not take it): before
   * something that needs the computer to have it, like deleting the thread, which keeps it in the trash.
   */
  async settle(hostId: string, sessionId: string): Promise<void> {
    const p = this.pending.get(this.key(hostId, sessionId));
    if (!p) return;
    for (let i = 0; p.sending && i < 200; i++) await new Promise((r) => setTimeout(r, 25));
    if (!p.timer) return;
    clearTimeout(p.timer);
    p.timer = null;
    await this.send(hostId, sessionId);
  }

  private async send(hostId: string, sessionId: string): Promise<void> {
    const p = this.state(hostId, sessionId);
    if (p.sending) {
      // One at a time, in order: what changed meanwhile goes when this one is through.
      if (!p.timer) p.timer = setTimeout(() => { p.timer = null; void this.send(hostId, sessionId); }, 50);
      return;
    }
    const text = this.port.read(hostId, sessionId).text;
    p.sending = true;
    try {
      await this.port.push(hostId, sessionId, text);
      this.port.agreed(hostId, sessionId, text);
    } catch {
      // Not handed over (the computer is out of reach, or the text too long for it): it stays here, marked as
      // not agreed on, and is looked at again when the computer next says what it has.
    } finally {
      p.sending = false;
    }
    // Typed on while it was being sent: that goes next.
    if (!p.timer && this.port.read(hostId, sessionId).text !== text) this.edited(hostId, sessionId);
  }

  /**
   * What the computer has for a thread: said with its list of threads, and whenever any app changes it.
   * `at` is the computer's time of the last change (0 when it never had any).
   */
  remote(hostId: string, sessionId: string, text: string, at: number): void {
    if (!hostId || !sessionId || !this.port.canSync(hostId)) return;
    const p = this.state(hostId, sessionId);
    // Something typed here is on its way: it reaches the computer after what this is about, and will be what
    // every device ends up with.
    if (p.timer || p.sending) return;
    const local = this.port.read(hostId, sessionId);
    if (local.text === text) {
      if (local.synced !== text) this.port.agreed(hostId, sessionId, text);
      return;
    }
    if (local.synced !== undefined && text === local.synced) {
      // The computer still has what this device and it last agreed on, so the difference was made here and has not
      // reached it (a message emptied by sending it, while the computer was out of reach). It stays, and goes there:
      // taking the computer's text would bring back what was already sent.
      void this.send(hostId, sessionId);
      return;
    }
    const untouchedHere = local.synced !== undefined && local.text === local.synced;
    if (untouchedHere || local.text === '' || at > local.editedAt) {
      // Another device's text. (Agreed first: the change this makes here is then seen as nothing to send.)
      this.port.agreed(hostId, sessionId, text);
      this.port.replace(hostId, sessionId, text);
      this.port.agreed(hostId, sessionId, text);
      return;
    }
    // Written here while out of touch, and later than what the computer has: this one stays, and goes there.
    void this.send(hostId, sessionId);
  }

  /** Forgets a thread, or all the threads of a computer. */
  drop(hostId: string, sessionId?: string): void {
    for (const [k, p] of this.pending) {
      if (sessionId !== undefined ? k !== this.key(hostId, sessionId) : !k.startsWith(`${hostId}:`)) continue;
      if (p.timer) clearTimeout(p.timer);
      this.pending.delete(k);
    }
  }
}

/** A name this app makes up for itself once, so that it can tell its own changes from another device's. */
export function makeOrigin(platform: string): string {
  const rand = Array.from(crypto.getRandomValues(new Uint8Array(6)), (b) => b.toString(16).padStart(2, '0')).join('');
  return `${platform}-${rand}`;
}
