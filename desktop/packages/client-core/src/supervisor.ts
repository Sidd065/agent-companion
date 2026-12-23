import type { DaemonInfo, HostConnectionState, PairedHostCredentials } from '@agentc/protocol';
import { base64ToBytes } from './pairing.js';
import { RpcClient, RpcError } from './rpc.js';

/** What a screen needs to tell the user about a connection that is down. */
export interface HostConnectionDetail {
  /** Attempts made since the connection was last healthy; 0 while connected. */
  attempt: number;
  /** When the next attempt starts (epoch ms), or 0 when one is running now or none is planned. */
  retryAt: number;
  /** When the connection went down (epoch ms), or 0 while connected. */
  downSince: number;
}

export interface CallOptions {
  /**
   * How long to wait for the connection to come back before giving up, when it is down at the moment of the
   * call. Without it a call made while disconnected fails at once.
   */
  waitForConnectionMs?: number;
  /** Gives up the wait (not a call already sent). */
  signal?: AbortSignal;
}

export interface HostSupervisorEvents {
  onStateChange(hostId: string, state: HostConnectionState, error?: string, detail?: HostConnectionDetail): void;
  onDaemonInfo(hostId: string, info: DaemonInfo): void;
  onEvent(hostId: string, event: string, data: unknown): void;
  onCredentialsUpdated?(creds: PairedHostCredentials): void;
}

export interface HostSupervisorOptions {
  deviceName: string;
  appVersion?: string;
  platform?: string;
  WebSocketImpl?: typeof WebSocket;
  minBackoffMs?: number;
  maxBackoffMs?: number;
}

/**
 * Single retry owner for one paired agentc host.
 *
 * Implements resilient reconnection:
 * - Jittered exponential backoff capped at 5 minutes, reset only once a
 *   connection stays healthy for 10+ seconds.
 * - Stops retrying immediately when the daemon reports `unpaired`.
 * - Foreground / online wakeups probe the live socket via `ping` (3s timeout
 *   on loopback, 10s remote) and replace dead sockets immediately.
 * - Automatically falls back from localUrl to public url when switching networks.
 */
export class HostSupervisor {
  private client: RpcClient | null = null;
  private state: HostConnectionState = 'disconnected';
  private lastError = '';
  private attempt = 0;
  private retryTimer: ReturnType<typeof setTimeout> | null = null;
  private healthyTimer: ReturnType<typeof setTimeout> | null = null;
  private disposed = false;
  private probing = false;
  private useFallbackUrl = false;
  private retryAt = 0;
  private downSince = 0;
  private emittedRetryAt = 0;
  private waiters = new Set<{ settle(err?: Error): void }>();
  public info: DaemonInfo | null = null;

  constructor(
    public creds: PairedHostCredentials,
    private readonly events: HostSupervisorEvents,
    private readonly opts: HostSupervisorOptions,
  ) {}

  get connectionState(): HostConnectionState {
    return this.state;
  }

  get error(): string {
    return this.lastError;
  }

  get detail(): HostConnectionDetail {
    return { attempt: this.state === 'connected' ? 0 : this.attempt, retryAt: this.retryAt, downSince: this.downSince };
  }

  /**
   * Resolves when the host is connected, at once if it already is. Rejects after `timeoutMs`, when `signal`
   * aborts, or when waiting is pointless (the device was unpaired, the host was removed).
   */
  whenConnected(timeoutMs: number, signal?: AbortSignal): Promise<void> {
    if (this.state === 'connected' && this.client?.isOpen) return Promise.resolve();
    if (this.disposed) return Promise.reject(new RpcError(`Host ${this.creds.name} was removed`));
    if (this.state === 'unpaired') return Promise.reject(new RpcError(`This device is no longer paired with ${this.creds.name}`));
    if (signal?.aborted) return Promise.reject(new RpcError('cancelled'));
    return new Promise<void>((resolve, reject) => {
      const waiter = {
        settle: (err?: Error) => {
          clearTimeout(timer);
          signal?.removeEventListener('abort', onAbort);
          this.waiters.delete(waiter);
          if (err) reject(err);
          else resolve();
        },
      };
      const onAbort = () => waiter.settle(new RpcError('cancelled'));
      const timer = setTimeout(
        () => waiter.settle(new RpcError(`Host ${this.creds.name} is not connected`)),
        Math.max(0, timeoutMs),
      );
      signal?.addEventListener('abort', onAbort);
      this.waiters.add(waiter);
    });
  }

  get activeUrl(): string {
    if (this.creds.localUrl && !this.useFallbackUrl) {
      return this.creds.localUrl;
    }
    return this.creds.url;
  }

  start(): void {
    if (this.disposed) return;
    if (this.state === 'connected' || this.state === 'connecting') return;
    this.clearRetry();
    this.attemptConnect();
  }

  reconnectNow(): void {
    if (this.disposed) return;
    this.attempt = 0;
    this.clearRetry();
    if (this.client) {
      const old = this.client;
      this.client = null;
      old.close('reconnect requested');
    }
    this.attemptConnect();
  }

  /** Called on window focus / network online wakeup. Probes live connection or wakes pending retry. */
  async wakeup(): Promise<void> {
    if (this.disposed) return;
    if (this.state === 'unpaired') return;
    if (this.state === 'reconnecting' || this.state === 'error' || this.state === 'disconnected') {
      this.reconnectNow();
      return;
    }
    if (this.state === 'connected' && this.client && !this.probing) {
      this.probing = true;
      const isLoopback = /^https?:\/\/(127\.0\.0\.1|localhost)(:|\/|$)/.test(this.activeUrl);
      const timeout = isLoopback ? 3_000 : 10_000;
      try {
        await this.client.call('ping', {}, timeout);
      } catch {
        if (!this.disposed) {
          this.reconnectNow();
        }
      } finally {
        this.probing = false;
      }
    }
  }

  async call<T = unknown>(method: string, params?: unknown, timeoutMs = 45_000, opts?: CallOptions): Promise<T> {
    if (!this.client?.isOpen) {
      const waitMs = opts?.waitForConnectionMs ?? 0;
      if (waitMs <= 0) throw new RpcError(`Host ${this.creds.name} is not connected`);
      await this.whenConnected(waitMs, opts?.signal);
    }
    if (!this.client?.isOpen) {
      throw new RpcError(`Host ${this.creds.name} is not connected`);
    }
    return this.client.call<T>(method, params, timeoutMs);
  }

  updateCredentials(next: PairedHostCredentials): void {
    const urlChanged = next.url !== this.creds.url || next.localUrl !== this.creds.localUrl;
    const authChanged = next.devicePriv !== this.creds.devicePriv || next.hostKey !== this.creds.hostKey;
    const inactiveState =
      this.state === 'unpaired' ||
      this.state === 'disconnected' ||
      (this.state as string) === 'closed';
    this.creds = next;
    if ((urlChanged || authChanged || inactiveState) && !this.disposed) {
      this.useFallbackUrl = false;
      this.reconnectNow();
    }
  }

  dispose(): void {
    this.disposed = true;
    this.clearRetry();
    if (this.healthyTimer) {
      clearTimeout(this.healthyTimer);
      this.healthyTimer = null;
    }
    if (this.client) {
      const c = this.client;
      this.client = null;
      c.close('host removed');
    }
    this.retryAt = 0;
    this.setState('disconnected');
    for (const w of [...this.waiters]) w.settle(new RpcError(`Host ${this.creds.name} was removed`));
  }

  private setState(next: HostConnectionState, err = ''): void {
    if (next === 'connected') {
      this.downSince = 0;
      this.retryAt = 0;
    } else if (!this.downSince && next !== 'disconnected') {
      this.downSince = Date.now();
    }
    if (this.state === next && this.lastError === err && this.emittedRetryAt === this.retryAt) return;
    this.state = next;
    this.lastError = err;
    this.emittedRetryAt = this.retryAt;
    this.events.onStateChange(this.creds.id, next, err || undefined, this.detail);
    if (next === 'connected') {
      for (const w of [...this.waiters]) w.settle();
    } else if (next === 'unpaired') {
      for (const w of [...this.waiters]) w.settle(new RpcError(`This device is no longer paired with ${this.creds.name}`));
    }
  }

  private clearRetry(): void {
    if (this.retryTimer) {
      clearTimeout(this.retryTimer);
      this.retryTimer = null;
    }
  }

  private attemptConnect(): void {
    if (this.disposed) return;
    this.retryAt = 0;
    this.setState(this.attempt === 0 ? 'connecting' : 'reconnecting', this.lastError);

    const url = this.activeUrl;
    // This attempt got as far as a working connection (the hello was answered).
    let opened = false;
    let client: RpcClient;
    try {
      client = new RpcClient({
        baseUrl: url,
        daemonKey: base64ToBytes(this.creds.hostKey),
        devicePriv: base64ToBytes(this.creds.devicePriv),
        deviceName: this.opts.deviceName,
        platform: this.opts.platform ?? 'linux-desktop',
        appVersion: this.opts.appVersion ?? '0.6.17',
        WebSocketImpl: this.opts.WebSocketImpl,
        onEvent: (ev, data) => {
          if (this.client !== client) return;
          if (ev === 'host.url' && data && typeof (data as { url?: string }).url === 'string') {
            const newUrl = (data as { url: string }).url;
            if (newUrl && newUrl !== this.creds.url) {
              this.creds = { ...this.creds, url: newUrl };
              this.events.onCredentialsUpdated?.(this.creds);
            }
          }
          this.events.onEvent(this.creds.id, ev, data);
        },
        onClose: (reason) => {
          if (this.client !== client) return;
          this.client = null;
          if (this.healthyTimer) {
            clearTimeout(this.healthyTimer);
            this.healthyTimer = null;
          }
          if (this.disposed) return;
          if (reason === 'unpaired') {
            this.setState('unpaired', 'This device was unpaired from the host. Re-pair with `agentc pair`.');
            return;
          }
          // This address gave no connection at all (the usual way a local address fails on another network):
          // the next attempt goes to the other one. A connection that worked and then dropped retries its own.
          if (!opened) this.alternateUrl();
          this.scheduleRetry(reason);
        },
      });
    } catch (err) {
      this.scheduleRetry((err as Error).message);
      return;
    }

    this.client = client;
    client
      .connect()
      .then(async (reply) => {
        if (this.client !== client || this.disposed) {
          client.close('superseded');
          return;
        }
        if (reply.publicUrl && reply.publicUrl !== this.creds.url) {
          this.creds = { ...this.creds, url: reply.publicUrl, name: this.creds.name || reply.host };
          this.events.onCredentialsUpdated?.(this.creds);
        }
        const info = await client.call<DaemonInfo>(
          'hello',
          { device: this.opts.deviceName, app: this.opts.appVersion ?? '0.6.17' },
          20_000,
        );
        if (this.client !== client || this.disposed) return;
        opened = true;
        this.info = info;
        this.setState('connected');
        this.events.onDaemonInfo(this.creds.id, info);

        // Only reset backoff after staying stably connected for 10s.
        this.healthyTimer = setTimeout(() => {
          this.attempt = 0;
        }, 10_000);
      })
      .catch((err: Error) => {
        // A closed connection has already been dealt with (onClose above).
        if (this.client !== client || this.disposed) return;
        this.client = null;
        // The connection itself is still open (the hello failed, not the socket): close it, or it stays open on
        // both ends with nothing using it.
        client.close('hello failed');
        if (err.message === 'unpaired') {
          this.setState('unpaired', 'This device was unpaired from the host.');
          return;
        }
        if (!opened) this.alternateUrl();
        this.scheduleRetry(err.message);
      });
  }

  /** With a local address and a different public one, the next attempt goes to the other one. */
  private alternateUrl(): void {
    if (this.creds.localUrl && this.creds.url && this.creds.localUrl !== this.creds.url) {
      this.useFallbackUrl = !this.useFallbackUrl;
    }
  }

  private scheduleRetry(reason: string): void {
    if (this.disposed) return;
    this.attempt++;
    const minMs = this.opts.minBackoffMs ?? 800;
    const maxMs = this.opts.maxBackoffMs ?? 300_000; // 5 min cap
    const base = Math.min(maxMs, minMs * Math.pow(1.8, Math.min(this.attempt - 1, 14)));
    // Full-ish jitter (±25%) so clients of a restarted daemon don't stampede.
    const jitter = base * (0.75 + Math.random() * 0.5);
    const delay = Math.round(Math.min(maxMs, jitter));
    this.retryAt = Date.now() + delay;
    this.setState('reconnecting', reason);
    this.retryTimer = setTimeout(() => {
      this.retryTimer = null;
      this.attemptConnect();
    }, delay);
  }
}
