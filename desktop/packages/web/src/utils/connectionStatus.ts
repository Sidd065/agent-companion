import type { HostConnectionState } from '@agentc/protocol';

export interface ConnectionView {
  name: string;
  state: HostConnectionState;
  error?: string;
  attempt?: number;
  retryAt?: number;
  downSince?: number;
}

export interface ConnectionNotice {
  tone: 'info' | 'warn' | 'error';
  title: string;
  detail: string;
  canRetry: boolean;
}

/** A first connection usually takes well under this; saying "Connecting…" sooner would only flicker. */
const QUIET_CONNECT_MS = 1_500;

function span(ms: number): string {
  const s = Math.max(1, Math.round(ms / 1000));
  if (s < 60) return `${s} s`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${h} h ${m % 60} min` : `${h} h`;
}

/** Reasons that say nothing a person can use. */
function usefulReason(error?: string): string {
  const e = (error || '').trim();
  if (!e || /^(closed|close|error|reconnect requested|superseded|abnormal closure)$/i.test(e)) return '';
  return e.length > 120 ? `${e.slice(0, 117)}…` : e;
}

/**
 * What to tell the user about the connection to a host, or null when there is nothing to say (it is up, or it
 * is the ordinary first moment of connecting).
 */
export function describeConnection(h: ConnectionView, now: number): ConnectionNotice | null {
  if (h.state === 'connected') return null;
  const down = h.downSince ? now - h.downSince : 0;

  if (h.state === 'unpaired') {
    return {
      tone: 'error',
      title: `This laptop is no longer paired with ${h.name}.`,
      detail: `Run "agentc pair" on ${h.name} and add the link under Settings → Hosts.`,
      canRetry: false,
    };
  }

  if (h.state === 'connecting' && !(h.attempt && h.attempt > 0)) {
    if (down < QUIET_CONNECT_MS) return null;
    return { tone: 'info', title: `Connecting to ${h.name}…`, detail: '', canRetry: false };
  }

  if (h.state === 'reconnecting' || h.state === 'connecting') {
    const parts: string[] = [];
    if (h.retryAt && h.retryAt > now) parts.push(`Next try in ${span(h.retryAt - now)}.`);
    else parts.push('Trying now…');
    if (down >= 60_000) parts.push(`Down for ${span(down)}.`);
    const reason = usefulReason(h.error);
    if (reason) parts.push(`Last attempt: ${reason}.`);
    if (down >= 30_000 || (h.attempt ?? 0) >= 4) {
      parts.push('The computer may be asleep or offline, or its address may have changed.');
    }
    return { tone: 'warn', title: `Lost the connection to ${h.name}. Reconnecting…`, detail: parts.join(' '), canRetry: true };
  }

  const reason = usefulReason(h.error);
  return {
    tone: 'error',
    title: `Not connected to ${h.name}.`,
    detail: reason ? `Last attempt: ${reason}.` : '',
    canRetry: true,
  };
}
