import React, { useCallback, useEffect, useRef, useState } from 'react';
import RFB from '@novnc/novnc';
import { ArrowLeft, ClipboardCheck, ClipboardX, Gauge, Keyboard, Lock, Maximize, Minimize, Monitor, MonitorSmartphone, RefreshCw, Scaling } from 'lucide-react';
import { DesktopStream, type DesktopControl } from '@agentc/client-core';
import type { DesktopInfo } from '@agentc/protocol';
import { useApp } from '../../state/appStore.js';
import { readClipboardText, writeClipboardText } from '../../utils/clipboard.js';
import { addVp8, canDecodeVp8 } from '../../utils/desktopVideo.js';
import { formatHostDisplayName } from '../../utils/multiHost.js';
import { clientPlatform } from '../../utils/platform.js';
import { DESKTOP_QUALITIES, KEY_COMBOS, type DesktopStats, encoderLabel, reconnectDelayMs, statsLabel, vncQualityLevel, wheelKind } from '../../utils/remoteDesktop.js';

/**
 * The graphical desktop of a computer, to look at and to use.
 *
 * The pictures and the input travel as RFB (the protocol of VNC) inside a connection of the app's own to the
 * daemon; noVNC is the RFB client and draws into this view. Around it: what state the desktop is in (none
 * there, locked, connecting, live, lost), and what a remote desktop needs next to the picture: the keys this
 * computer keeps for itself, the clipboard, the size and the quality of the picture.
 */

type Phase = 'asking' | 'unavailable' | 'locked' | 'connecting' | 'live' | 'lost' | 'ended';

const QUALITY_KEY = 'agentc.desktop.quality';
const CLIPBOARD_KEY = 'agentc.desktop.clipboard';

function saved(key: string, fallback: string): string {
  try {
    return window.localStorage.getItem(key) ?? fallback;
  } catch {
    return fallback;
  }
}

function save(key: string, value: string): void {
  try {
    window.localStorage.setItem(key, value);
  } catch {
    // a preference that is not kept
  }
}

const btn =
  'inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer disabled:opacity-40 disabled:cursor-default';
const btnOn = 'bg-[var(--accent-soft)] text-[var(--accent)]';

export const DesktopView: React.FC = () => {
  const { hostList, desktopHostId, desktopNews, callHost, closeDesktop, pushToast } = useApp();
  const host = hostList.find((h) => h.creds.id === desktopHostId);
  const hostId = host?.creds.id ?? '';
  const hostName = host ? formatHostDisplayName(host, hostList) : 'the computer';
  const connected = host?.state === 'connected';

  const [phase, setPhase] = useState<Phase>('asking');
  const [info, setInfo] = useState<DesktopInfo | null>(null);
  const [message, setMessage] = useState('');
  const [hint, setHint] = useState('');
  const [stats, setStats] = useState<DesktopStats | null>(null);
  const [encoder, setEncoder] = useState('');
  const [size, setSize] = useState<{ width: number; height: number } | null>(null);
  const [fit, setFit] = useState(true);
  const [ownSize, setOwnSize] = useState(false);
  const [quality, setQuality] = useState(() => saved(QUALITY_KEY, 'balanced'));
  const [shareClipboard, setShareClipboard] = useState(() => saved(CLIPBOARD_KEY, 'on') !== 'off');
  const [fullScreen, setFullScreen] = useState(false);
  const [menu, setMenu] = useState<'' | 'keys' | 'quality'>('');
  const [attempt, setAttempt] = useState(0);
  const [unlocking, setUnlocking] = useState(false);

  const rootRef = useRef<HTMLDivElement>(null);
  const screenRef = useRef<HTMLDivElement>(null);
  const rfbRef = useRef<RFB | null>(null);
  const streamRef = useRef<DesktopStream | null>(null);
  const smoothRef = useRef(false);
  const clipRef = useRef({ sent: '', got: '' });
  const shareClipboardRef = useRef(shareClipboard);
  shareClipboardRef.current = shareClipboard;
  const qualityRef = useRef(quality);
  qualityRef.current = quality;
  const retryRef = useRef(0);

  // ---- the connection ----

  useEffect(() => {
    if (!hostId) return;
    if (!connected) {
      setPhase('lost');
      setMessage(`No connection to ${hostName}.`);
      return;
    }
    let gone = false;
    let rfb: RFB | null = null;
    let stream: DesktopStream | null = null;
    let retry: ReturnType<typeof setTimeout> | null = null;
    let wasLive = false;

    const again = () => {
      if (gone) return;
      const wait = reconnectDelayMs(retryRef.current++);
      retry = setTimeout(() => !gone && setAttempt((n) => n + 1), wait);
    };

    const start = async () => {
      setPhase((p) => (p === 'lost' ? 'lost' : 'asking'));
      let about: DesktopInfo;
      try {
        about = await callHost<DesktopInfo>(hostId, 'desktop.info', {});
      } catch (err) {
        if (gone) return;
        setPhase('lost');
        setMessage(`Could not ask ${hostName} about its desktop: ${(err as Error).message}`);
        again();
        return;
      }
      if (gone) return;
      setInfo(about);
      if (!about.available) {
        setPhase(about.locked ? 'locked' : 'unavailable');
        setMessage(about.problem || (about.locked ? `The screen of ${hostName} is locked.` : `${hostName} has no desktop to show.`));
        setHint(about.hint || '');
        return;
      }
      const el = screenRef.current;
      if (!el) return;
      setPhase((p) => (p === 'lost' ? 'lost' : 'connecting'));
      const vp8 = await canDecodeVp8();
      if (gone) return;

      let ended = false;
      stream = new DesktopStream(
        host!.creds,
        {
          width: Math.max(320, Math.round(el.clientWidth)),
          height: Math.max(240, Math.round(el.clientHeight)),
          quality: qualityRef.current,
          deviceName: window.agentcDesktop?.hostname ? `Desktop (${window.agentcDesktop.hostname})` : undefined,
          platform: clientPlatform(),
        },
        {
          onControl: (m: DesktopControl) => {
            if (gone) return;
            switch (m.type) {
              case 'ready':
                smoothRef.current = Boolean(m.smoothScroll);
                setSize({ width: m.width, height: m.height });
                break;
              case 'encoder':
                setEncoder(m.name);
                if (m.width && m.height) setSize({ width: m.width, height: m.height });
                break;
              case 'stats':
                setStats({ fps: m.fps, kbps: m.kbps, rttMs: m.rttMs });
                break;
              case 'error':
              case 'ended':
                setPhase(m.locked ? 'locked' : 'ended');
                setMessage(m.message);
                setHint(m.type === 'error' ? m.hint || '' : '');
                ended = true;
                break;
            }
          },
          onClose: (reason) => {
            if (gone || ended) return;
            setPhase('lost');
            setMessage(wasLive ? `The connection to the desktop of ${hostName} was lost.` : `Could not reach the desktop of ${hostName}: ${reason}`);
            again();
          },
        },
      );
      streamRef.current = stream;

      rfb = new RFB(el, stream.channel, { shared: true });
      rfbRef.current = rfb;
      rfb.scaleViewport = true;
      rfb.resizeSession = false;
      rfb.showDotCursor = true;
      rfb.focusOnClick = true;
      // How good a picture, in the figure a VNC server understands (the daemon's own server is told by name).
      rfb.qualityLevel = vncQualityLevel(qualityRef.current);
      rfb.background = 'transparent';
      addVp8(rfb, vp8);
      rfb.addEventListener('connect', () => {
        if (gone) return;
        wasLive = true;
        retryRef.current = 0;
        setPhase('live');
        setMessage('');
        rfb?.focus({ preventScroll: true });
      });
      rfb.addEventListener('clipboard', (ev) => {
        const text = (ev as CustomEvent<{ text: string }>).detail?.text ?? '';
        if (!shareClipboardRef.current || !text) return;
        clipRef.current.got = text;
        void writeClipboardText(text);
      });
      stream.connect();
    };
    void start();

    return () => {
      gone = true;
      if (retry) clearTimeout(retry);
      try {
        rfb?.disconnect();
      } catch {
        // not connected
      }
      stream?.close();
      if (rfbRef.current === rfb) rfbRef.current = null;
      if (streamRef.current === stream) streamRef.current = null;
      setStats(null);
      void window.agentcDesktop?.setKeyboardCapture?.(false);
    };
    // The host's credentials and name do not change while its id stays.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hostId, connected, attempt, callHost]);

  // ---- how the picture is shown ----

  useEffect(() => {
    const rfb = rfbRef.current;
    if (!rfb) return;
    rfb.scaleViewport = fit;
    rfb.clipViewport = false;
    rfb.resizeSession = ownSize && Boolean(info?.resizable);
  }, [fit, ownSize, info?.resizable, phase]);

  const pickQuality = (q: string) => {
    setQuality(q);
    save(QUALITY_KEY, q);
    streamRef.current?.sendControl({ type: 'quality', quality: q });
    if (rfbRef.current) rfbRef.current.qualityLevel = vncQualityLevel(q);
    setMenu('');
  };

  // ---- the wheel: a touchpad scrolls the desktop as smoothly as it would scroll here ----

  useEffect(() => {
    const el = screenRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      if (phase !== 'live' || !smoothRef.current || wheelKind(e) !== 'smooth') return; // noVNC makes clicks of it
      e.preventDefault();
      e.stopImmediatePropagation();
      streamRef.current?.sendControl({ type: 'scroll', dx: e.deltaX, dy: e.deltaY });
    };
    el.addEventListener('wheel', onWheel, { capture: true, passive: false });
    return () => el.removeEventListener('wheel', onWheel, { capture: true });
  }, [phase]);

  // ---- the keyboard: while the desktop has it, every key is the desktop's ----

  useEffect(() => {
    const el = screenRef.current;
    if (!el) return;
    const on = () => void window.agentcDesktop?.setKeyboardCapture?.(true);
    const off = () => void window.agentcDesktop?.setKeyboardCapture?.(false);
    el.addEventListener('focusin', on);
    el.addEventListener('focusout', off);
    return () => {
      el.removeEventListener('focusin', on);
      el.removeEventListener('focusout', off);
      off();
    };
  }, []);

  const press = (id: string) => {
    const rfb = rfbRef.current;
    const combo = KEY_COMBOS.find((k) => k.id === id);
    setMenu('');
    if (!rfb || !combo) return;
    for (const [sym, code] of combo.keys) rfb.sendKey(sym, code, true);
    for (const [sym, code] of [...combo.keys].reverse()) rfb.sendKey(sym, code, false);
    rfb.focus({ preventScroll: true });
  };

  // ---- the clipboard: what is copied here can be pasted there, and the other way ----

  const offerClipboard = useCallback(async () => {
    const rfb = rfbRef.current;
    if (!rfb || !shareClipboardRef.current) return;
    const text = await readClipboardText();
    if (!text || text === clipRef.current.sent || text === clipRef.current.got) return;
    clipRef.current.sent = text;
    rfb.clipboardPasteFrom(text);
  }, []);

  useEffect(() => {
    if (phase !== 'live' || !shareClipboard) return;
    const el = screenRef.current;
    void offerClipboard();
    // When the view gets the keyboard or the window comes to the front, and now and then while it has it:
    // nothing tells a page that the clipboard changed.
    const timer = setInterval(() => {
      if (document.hasFocus() && el?.contains(document.activeElement)) void offerClipboard();
    }, 1500);
    const onFocus = () => void offerClipboard();
    window.addEventListener('focus', onFocus);
    el?.addEventListener('focusin', onFocus);
    return () => {
      clearInterval(timer);
      window.removeEventListener('focus', onFocus);
      el?.removeEventListener('focusin', onFocus);
    };
  }, [phase, shareClipboard, offerClipboard]);

  // ---- full screen ----

  useEffect(() => {
    const onChange = () => {
      const on = document.fullscreenElement === rootRef.current;
      setFullScreen(on);
      // In full screen the browser can hand over the keys the system would take (the Super key, Alt+Tab).
      const kb = (navigator as Navigator & { keyboard?: { lock?: () => Promise<void>; unlock?: () => void } }).keyboard;
      if (on) void kb?.lock?.().catch(() => {});
      else kb?.unlock?.();
      rfbRef.current?.focus({ preventScroll: true });
    };
    document.addEventListener('fullscreenchange', onChange);
    return () => document.removeEventListener('fullscreenchange', onChange);
  }, []);

  // A screen that could not be shown and can be now (somebody unlocked it, a session started) is shown without
  // being asked again; one that got locked while nobody was shown anything says so.
  const news = desktopNews[hostId];
  const phaseRef = useRef(phase);
  phaseRef.current = phase;
  useEffect(() => {
    if (!news) return;
    const now = phaseRef.current;
    if (news.available && (now === 'locked' || now === 'unavailable')) {
      retryRef.current = 0;
      setAttempt((n) => n + 1);
    } else if (!news.available && news.locked && (now === 'ended' || now === 'unavailable')) {
      setInfo(news);
      setPhase('locked');
      setMessage(news.problem || `The screen of ${hostName} is locked.`);
      setHint('');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [news]);

  const toggleFullScreen = () => {
    if (document.fullscreenElement) void document.exitFullscreen();
    else void rootRef.current?.requestFullscreen().catch(() => pushToast({ text: 'Full screen is not available here.', level: 'error' }));
  };

  const unlock = async () => {
    if (!hostId) return;
    setUnlocking(true);
    try {
      await callHost(hostId, 'desktop.unlock', {});
      setAttempt((n) => n + 1);
    } catch (err) {
      pushToast({ text: `Could not unlock the screen: ${(err as Error).message}`, level: 'error' });
    } finally {
      setUnlocking(false);
    }
  };

  const retryNow = () => {
    retryRef.current = 0;
    setAttempt((n) => n + 1);
  };

  const live = phase === 'live';
  const status =
    phase === 'live'
      ? statsLabel(stats) || 'Live'
      : phase === 'connecting' || phase === 'asking'
        ? 'Connecting…'
        : phase === 'lost'
          ? 'Reconnecting…'
          : phase === 'locked'
            ? 'Locked'
            : phase === 'ended'
              ? 'Ended'
              : 'Not available';

  if (!host) {
    return (
      <div data-testid="desktop-view" className="flex-1 flex items-center justify-center text-sm text-[var(--text-muted)]">
        This computer is no longer paired.
      </div>
    );
  }

  return (
    <div ref={rootRef} data-testid="desktop-view" data-phase={phase} className="flex-1 flex flex-col min-h-0 min-w-0 bg-[var(--bg-base)]">
      <div data-testid="desktop-toolbar" className="flex items-center gap-1 px-2 py-1 border-b border-[var(--border)] bg-[var(--bg-surface)] shrink-0 relative">
        {!fullScreen && (
          <button type="button" data-testid="desktop-close-btn" className={btn} onClick={closeDesktop} title="Back to the threads">
            <ArrowLeft className="w-3.5 h-3.5" />
          </button>
        )}
        <Monitor className="w-3.5 h-3.5 text-[var(--accent)] ml-1" />
        <span className="text-xs font-medium truncate max-w-[30ch]" title={info?.name || ''}>
          Desktop of {hostName}
        </span>
        <span
          data-testid="desktop-status"
          title={encoder ? `${encoderLabel(encoder)}${size ? ` · ${size.width}×${size.height}` : ''}` : ''}
          className={`ml-2 text-[11px] ${live ? 'text-[var(--success)]' : phase === 'lost' || phase === 'ended' ? 'text-[var(--warning)]' : 'text-[var(--text-muted)]'}`}
        >
          {live && <span className="inline-block w-1.5 h-1.5 rounded-full bg-[var(--success)] mr-1.5 align-middle" />}
          {status}
        </span>
        {live && encoder === 'jpeg' && (
          <span data-testid="desktop-encoder-note" className="ml-2 text-[11px] text-[var(--warning)]" title={encoderLabel('jpeg')}>
            Pictures, not video
          </span>
        )}

        <div className="flex-1" />

        <button
          type="button"
          data-testid="desktop-fit-btn"
          className={`${btn} ${fit ? btnOn : ''}`}
          disabled={!live}
          onClick={() => setFit((v) => !v)}
          title={fit ? 'The whole screen is shown, scaled to the window. Click for its real size.' : 'Shown in its real size. Click to fit the window.'}
        >
          <Scaling className="w-3.5 h-3.5" />
          {fit ? 'Fit' : '1:1'}
        </button>
        {info?.resizable && (
          <button
            type="button"
            data-testid="desktop-own-size-btn"
            className={`${btn} ${ownSize ? btnOn : ''}`}
            disabled={!live}
            onClick={() => setOwnSize((v) => !v)}
            title="Give the screen the size of this window, and keep it so"
          >
            <MonitorSmartphone className="w-3.5 h-3.5" />
            Size of this window
          </button>
        )}
        <button type="button" data-testid="desktop-keys-btn" className={`${btn} ${menu === 'keys' ? btnOn : ''}`} disabled={!live} onClick={() => setMenu(menu === 'keys' ? '' : 'keys')} title="Press a key combination that this computer keeps for itself">
          <Keyboard className="w-3.5 h-3.5" />
          Keys
        </button>
        <button
          type="button"
          data-testid="desktop-clipboard-btn"
          className={`${btn} ${shareClipboard ? btnOn : ''}`}
          onClick={() => {
            const next = !shareClipboard;
            setShareClipboard(next);
            save(CLIPBOARD_KEY, next ? 'on' : 'off');
          }}
          title={
            shareClipboard
              ? 'The clipboard is shared: what you copy here can be pasted there, and the other way. Click to keep the two apart.'
              : 'The clipboards are kept apart. Click to share them.'
          }
        >
          {shareClipboard ? <ClipboardCheck className="w-3.5 h-3.5" /> : <ClipboardX className="w-3.5 h-3.5" />}
        </button>
        <button type="button" data-testid="desktop-quality-btn" className={`${btn} ${menu === 'quality' ? btnOn : ''}`} onClick={() => setMenu(menu === 'quality' ? '' : 'quality')} title="How good, and how heavy on the line, the picture is">
          <Gauge className="w-3.5 h-3.5" />
          {DESKTOP_QUALITIES.find((q) => q.id === quality)?.label ?? 'Balanced'}
        </button>
        <button type="button" data-testid="desktop-fullscreen-btn" className={btn} onClick={toggleFullScreen} title={fullScreen ? 'Leave full screen' : 'Full screen. The Super key and Alt+Tab then go to the desktop too, where the system allows it.'}>
          {fullScreen ? <Minimize className="w-3.5 h-3.5" /> : <Maximize className="w-3.5 h-3.5" />}
        </button>

        {menu === 'keys' && (
          <div data-testid="desktop-keys-menu" className="absolute right-2 top-full z-20 mt-1 w-60 rounded-lg border border-[var(--border-strong)] bg-[var(--bg-elevated)] p-1 shadow-xl">
            {KEY_COMBOS.map((k) => (
              <button key={k.id} type="button" data-testid={`desktop-key-${k.id}`} onClick={() => press(k.id)} className="w-full text-left rounded-md px-2 py-1.5 text-xs hover:bg-[var(--bg-hover)] cursor-pointer">
                <div className="font-medium">{k.label}</div>
                {k.hint && <div className="text-[11px] text-[var(--text-muted)]">{k.hint}</div>}
              </button>
            ))}
          </div>
        )}
        {menu === 'quality' && (
          <div data-testid="desktop-quality-menu" className="absolute right-2 top-full z-20 mt-1 w-64 rounded-lg border border-[var(--border-strong)] bg-[var(--bg-elevated)] p-1 shadow-xl">
            {DESKTOP_QUALITIES.map((q) => (
              <button key={q.id} type="button" data-testid={`desktop-quality-${q.id}`} onClick={() => pickQuality(q.id)} className={`w-full text-left rounded-md px-2 py-1.5 text-xs hover:bg-[var(--bg-hover)] cursor-pointer ${q.id === quality ? 'text-[var(--accent)]' : ''}`}>
                <div className="font-medium">{q.label}</div>
                <div className="text-[11px] text-[var(--text-muted)]">{q.hint}</div>
              </button>
            ))}
          </div>
        )}
      </div>

      <div className="flex-1 relative min-h-0 min-w-0 bg-black">
        {/* noVNC puts its canvas in here. It stays in the page while the state changes, so that a reconnect has it. */}
        <div ref={screenRef} data-testid="desktop-screen" className={`absolute inset-0 ${fit ? 'overflow-hidden' : 'overflow-auto'}`} onMouseDown={() => setMenu('')} />

        {!live && (
          <div data-testid="desktop-notice" className="absolute inset-0 flex items-center justify-center bg-[var(--bg-base)]/95 p-6">
            <div className="max-w-md text-center space-y-3">
              {phase === 'locked' ? <Lock className="w-8 h-8 mx-auto text-[var(--warning)]" /> : <Monitor className="w-8 h-8 mx-auto text-[var(--text-muted)]" />}
              <div className="text-sm font-medium">
                {phase === 'asking' || phase === 'connecting' ? `Connecting to the desktop of ${hostName}…` : message || 'The desktop is not available.'}
              </div>
              {hint && <div className="text-xs text-[var(--text-muted)]">{hint}</div>}
              {phase === 'locked' && info?.canUnlock && (
                <>
                  <div className="text-xs text-[var(--text-muted)]">
                    A locked screen shows nothing to anyone. Unlocking it from here needs no password, because this device is already trusted by {hostName}. It is locked again when you leave.
                  </div>
                  <button type="button" data-testid="desktop-unlock-btn" disabled={unlocking} onClick={() => void unlock()} className="rounded-lg bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-white hover:opacity-90 cursor-pointer disabled:opacity-50">
                    {unlocking ? 'Unlocking…' : 'Unlock and connect'}
                  </button>
                </>
              )}
              {(phase === 'lost' || phase === 'ended' || phase === 'unavailable' || (phase === 'locked' && !info?.canUnlock)) && (
                <button type="button" data-testid="desktop-retry-btn" onClick={retryNow} className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--border)] px-3 py-1.5 text-xs hover:bg-[var(--bg-hover)] cursor-pointer">
                  <RefreshCw className="w-3.5 h-3.5" />
                  {phase === 'lost' ? 'Try again now' : phase === 'ended' ? 'Connect again' : 'Look again'}
                </button>
              )}
            </div>
          </div>
        )}
      </div>
    </div>
  );
};
