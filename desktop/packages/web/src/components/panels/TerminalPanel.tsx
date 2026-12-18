import React, { useCallback, useEffect, useRef, useState } from 'react';
import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';
import { Terminal as XTerm } from '@xterm/xterm';
import { TerminalStream } from '@agentc/client-core';
import type { AgentProfile, TerminalInfo } from '@agentc/protocol';
import {
  ChevronDown,
  MessageSquarePlus,
  Plus,
  Server,
  TerminalSquare,
  Trash2,
} from 'lucide-react';
import { terminalMenu, terminalTabMenu } from '../../menus/terminalMenus.js';
import { useApp, type RightTab } from '../../state/appStore.js';
import { shortcutLabel } from '../../state/keybindings.js';
import { TERMINAL_PASTE_EVENT, takeTerminalPaste } from '../../state/terminalBridge.js';
import { openContextMenu } from '../../utils/contextMenu.js';
import { clientPlatform, isMacPlatform } from '../../utils/platform.js';
import { confirmAction, promptText } from '../shell/ConfirmDialog.js';
import {
  parseOsc52,
  readClipboardText,
  terminalClipboardAction,
  writeClipboardText,
} from '../../utils/clipboard.js';
import { resolveHostScopedCwd } from '../../utils/multiHost.js';

interface Props {
  tab?: RightTab;
  initialTermId?: string;
  onCloseDrawer?: () => void;
  isDrawer?: boolean;
}

type TerminalKind = 'shell' | 'claude' | 'agy' | 'codex';

function kindBadgeLabel(kind?: string): string {
  switch (kind) {
    case 'codex':
      return 'CX';
    case 'claude':
    case 'claude-login':
      return 'CL';
    case 'agy':
      return 'AG';
    default:
      return '';
  }
}

export const TerminalPanel: React.FC<Props> = ({ tab, initialTermId, onCloseDrawer, isDrawer = false }) => {
  const {
    hosts,
    hostList,
    activeHost,
    activeSession,
    draft,
    callHost,
    terminalCycleSignal,
    upsertHostTerminal,
    refreshHostTerminals,
    addComposerChip,
    pushToast,
    selectSession,
    settings,
  } = useApp();

  const effectiveInitialTermId = initialTermId ?? tab?.termId;
  const targetHost = (tab?.hostId ? hosts[tab.hostId] : null) ?? activeHost;
  const hostId = targetHost?.creds.id ?? '';
  const activeSessionHostId = activeHost?.creds.id ?? '';
  const terminals = targetHost?.terminals ?? [];
  const cwd = resolveHostScopedCwd({
    hostId,
    tabHostId: tab?.hostId,
    tabFilePath: tab?.filePath,
    activeSession,
    activeSessionHostId,
    draft,
    hostHome: targetHost?.info?.home,
    fallback: '~',
  });

  const [selectedId, setSelectedId] = useState<string>(effectiveInitialTermId || '');
  const [creating, setCreating] = useState(false);
  const [statusMsg, setStatusMsg] = useState('');
  const [probingInitialTerm, setProbingInitialTerm] = useState(false);

  const userPickedRef = useRef(false);
  const probedMissingRef = useRef<Set<string>>(new Set());

  const containerRef = useRef<HTMLDivElement | null>(null);
  const xtermRef = useRef<XTerm | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const streamRef = useRef<TerminalStream | null>(null);
  const reattachNowRef = useRef<(() => void) | null>(null);
  const lastCopyRef = useRef<{ text: string; at: number } | null>(null);
  const copiedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [copiedFlash, setCopiedFlash] = useState(false);

  // Reset selected terminal when switching target host or explicit initialTermId
  const prevTargetRef = useRef(`${hostId}:${effectiveInitialTermId || ''}`);
  useEffect(() => {
    const nextKey = `${hostId}:${effectiveInitialTermId || ''}`;
    if (prevTargetRef.current !== nextKey) {
      prevTargetRef.current = nextKey;
      userPickedRef.current = false;
      setSelectedId(effectiveInitialTermId || '');
      setStatusMsg('');
    }
  }, [hostId, effectiveInitialTermId]);

  // Pick a valid terminal automatically when terminals list changes, refreshing once if initialTermId isn't listed yet
  useEffect(() => {
    if (effectiveInitialTermId && !userPickedRef.current) {
      if (terminals.some((t) => t.id === effectiveInitialTermId)) {
        if (selectedId !== effectiveInitialTermId) {
          setSelectedId(effectiveInitialTermId);
        }
        return;
      }
      const probeKey = `${hostId}:${effectiveInitialTermId}`;
      if (hostId && !probedMissingRef.current.has(probeKey)) {
        probedMissingRef.current.add(probeKey);
        if (selectedId !== effectiveInitialTermId) {
          setSelectedId(effectiveInitialTermId);
        }
        setProbingInitialTerm(true);
        void refreshHostTerminals(hostId).finally(() => {
          setProbingInitialTerm(false);
        });
        return;
      }
      if (probingInitialTerm) {
        return;
      }
    }
    if (selectedId && terminals.some((t) => t.id === selectedId)) return;
    const forSession =
      activeSession && activeSessionHostId === hostId
        ? terminals.find((t) => t.sessionId === activeSession.id || t.conversationId === activeSession.id)
        : undefined;
    setSelectedId(forSession?.id || terminals[0]?.id || '');
  }, [
    hostId,
    effectiveInitialTermId,
    terminals,
    selectedId,
    activeSession,
    activeSessionHostId,
    refreshHostTerminals,
    probingInitialTerm,
  ]);

  const prevCycleSeqRef = useRef(terminalCycleSignal.seq);
  useEffect(() => {
    if (terminalCycleSignal.seq === prevCycleSeqRef.current) return;
    prevCycleSeqRef.current = terminalCycleSignal.seq;
    if (terminals.length < 2) return;
    const curIdx = Math.max(
      0,
      terminals.findIndex((t) => t.id === selectedId),
    );
    const nextIdx = (curIdx + terminalCycleSignal.delta + terminals.length) % terminals.length;
    const nextTerm = terminals[nextIdx];
    if (nextTerm) {
      userPickedRef.current = true;
      setSelectedId(nextTerm.id);
    }
  }, [terminalCycleSignal, terminals, selectedId]);

  const activeTerm: TerminalInfo | null = terminals.find((t) => t.id === selectedId) ?? null;
  const activeTermRef = useRef<TerminalInfo | null>(activeTerm);
  activeTermRef.current = activeTerm;

  const createTerminal = useCallback(
    async (kind: TerminalKind = 'shell', agent?: AgentProfile) => {
      if (!hostId || creating) return;
      setCreating(true);
      try {
        const dirBase = cwd.split('/').filter(Boolean).pop() || 'home';
        const sessionForTerm = activeSessionHostId === hostId ? activeSession?.id || '' : '';
        // Another Claude account than the default one: Claude Code runs as it (its folder, its login).
        const account = kind === 'claude' && agent && agent.id !== 'claude' ? agent.id : undefined;
        const created = await callHost<TerminalInfo>(hostId, 'term.create', {
          kind,
          ...(account ? { account } : {}),
          cwd,
          name: `${account && agent?.account ? `claude (${agent.account})` : kind} · ${dirBase}`,
          cols: 100,
          rows: 26,
          sessionId: sessionForTerm,
          remainOnExit: true,
        });
        if (created?.id) {
          upsertHostTerminal(hostId, created);
          userPickedRef.current = true;
          setSelectedId(created.id);
        }
      } catch (e) {
        pushToast({ text: `Create terminal failed: ${(e as Error).message}`, level: 'error' });
      } finally {
        setCreating(false);
      }
    },
    [hostId, creating, cwd, activeSessionHostId, activeSession?.id, callHost, upsertHostTerminal, pushToast],
  );

  const killTerminal = async (termId: string) => {
    if (!hostId) return;
    try {
      await callHost(hostId, 'term.kill', { id: termId });
      if (selectedId === termId) {
        userPickedRef.current = false;
        setSelectedId('');
      }
    } catch (e) {
      pushToast({ text: `Kill terminal failed: ${(e as Error).message}`, level: 'error' });
    }
  };

  const renameTerminal = async (t: TerminalInfo) => {
    if (!hostId) return;
    const name = await promptText({ title: 'Rename terminal', initial: t.name || '', confirmLabel: 'Rename', maxLength: 80 });
    if (!name || name === t.name) return;
    try {
      await callHost(hostId, 'term.rename', { id: t.id, name });
      void refreshHostTerminals(hostId);
    } catch (e) {
      pushToast({ text: `Rename failed: ${(e as Error).message}`, level: 'error' });
    }
  };

  /** Ending a terminal ends what runs in it: asked first, unless its program is already gone. */
  const endTerminal = async (t: TerminalInfo) => {
    if (!t.dead) {
      const ok = await confirmAction({
        title: 'Kill Terminal Session',
        message: `Terminate tmux session "${t.name || t.id}" on the host?`,
        confirmLabel: 'Kill Session',
      });
      if (!ok) return;
    }
    await killTerminal(t.id);
  };

  const sayCopied = (what: string) => pushToast({ text: `${what} copied`, level: 'info' });

  // Text sent here from elsewhere on screen ("Paste into the terminal" on a code block or a command).
  const takePaste = useCallback(() => {
    const term = xtermRef.current;
    if (!term || !activeTermRef.current || activeTermRef.current.dead) return;
    const text = takeTerminalPaste();
    if (!text) return;
    term.paste(text);
    term.focus();
    pushToast({ text: 'Pasted into the terminal. Press Enter there to run it.', level: 'info' });
  }, [pushToast]);
  useEffect(() => {
    window.addEventListener(TERMINAL_PASTE_EVENT, takePaste);
    return () => window.removeEventListener(TERMINAL_PASTE_EVENT, takePaste);
  }, [takePaste]);
  const takePasteRef = useRef(takePaste);
  takePasteRef.current = takePaste;

  // Mount xterm + attach encrypted TerminalStream (or capture dead output)
  useEffect(() => {
    const el = containerRef.current;
    if (!el || !targetHost || !activeTerm) return;

    setStatusMsg('');
    const term = new XTerm({
      cursorBlink: true,
      fontSize: 12.5,
      fontFamily: "'JetBrains Mono', 'Fira Code', ui-monospace, monospace",
      theme: {
        background: '#0c0d10',
        foreground: '#eceef4',
        cursor: '#6ea8ff',
        selectionBackground: 'rgba(110,168,255,0.32)',
      },
      scrollback: 5000,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.loadAddon(
      new WebLinksAddon((_event, uri) => {
        // The user's browser, not a second window of this app.
        if (window.agentcDesktop) void window.agentcDesktop.openExternal(uri);
        else window.open(uri, '_blank', 'noopener,noreferrer');
      }),
    );
    term.open(el);
    try {
      fit.fit();
    } catch {
      // ignore initial layout before visible
    }
    xtermRef.current = term;
    fitRef.current = fit;
    // Text may be waiting for a terminal (see takePaste): give the shell a moment to show its prompt.
    const pasteTimer = setTimeout(() => takePasteRef.current(), 900);

    const noteCopied = (text: string) => {
      lastCopyRef.current = { text, at: Date.now() };
      setCopiedFlash(true);
      if (copiedTimerRef.current) clearTimeout(copiedTimerRef.current);
      copiedTimerRef.current = setTimeout(() => setCopiedFlash(false), 1400);
    };

    // Copy and paste from the keyboard, the way terminals do it on this system (see terminalClipboardAction).
    const mac = isMacPlatform();
    term.attachCustomKeyEventHandler((ev) => {
      const action = terminalClipboardAction(ev, mac);
      if (!action) return true;
      ev.preventDefault();
      if (action === 'copy') {
        const sel = term.getSelection();
        if (sel) {
          void writeClipboardText(sel);
          noteCopied(sel);
        }
      } else {
        void readClipboardText().then((text) => {
          if (text) term.paste(text);
        });
      }
      return false;
    });

    // The host terminal runs inside tmux, which owns mouse selection (it can scroll
    // while selecting and joins wrapped lines). When the selection is released tmux
    // hands the text over with an OSC 52 message; put it on this computer's clipboard.
    const oscDisp = term.parser.registerOscHandler(52, (data) => {
      const parsed = parseOsc52(data);
      if (parsed && parsed.text) {
        void writeClipboardText(parsed.text);
        void writeClipboardText(parsed.text, true);
        noteCopied(parsed.text);
      }
      return true;
    });

    // Shift+drag selects in the terminal itself; mirror that to the primary selection.
    let selTimer: ReturnType<typeof setTimeout> | null = null;
    const selDisp = term.onSelectionChange(() => {
      if (selTimer) clearTimeout(selTimer);
      selTimer = setTimeout(() => {
        const sel = term.getSelection();
        if (sel) void writeClipboardText(sel, true);
      }, 200);
    });

    // Middle click pastes the primary selection (or the clipboard when there is none).
    const onMiddleDown = (ev: MouseEvent) => {
      if (ev.button !== 1) return;
      ev.preventDefault();
      ev.stopPropagation();
      void readClipboardText(true)
        .then((text) => text || readClipboardText())
        .then((text) => {
          if (text) term.paste(text);
        });
    };
    const swallowMiddle = (ev: MouseEvent) => {
      if (ev.button !== 1) return;
      ev.preventDefault();
      ev.stopPropagation();
    };
    // A Linux habit, with Linux's second clipboard behind it. A Mac has neither: the middle button is left to
    // the program in the terminal there.
    if (!mac) {
      el.addEventListener('mousedown', onMiddleDown, true);
      el.addEventListener('mouseup', swallowMiddle, true);
      el.addEventListener('auxclick', swallowMiddle, true);
    }
    const disposeClipboard = () => {
      clearTimeout(pasteTimer);
      oscDisp.dispose();
      selDisp.dispose();
      if (selTimer) clearTimeout(selTimer);
      el.removeEventListener('mousedown', onMiddleDown, true);
      el.removeEventListener('mouseup', swallowMiddle, true);
      el.removeEventListener('auxclick', swallowMiddle, true);
    };

    const decoder = new TextDecoder();

    if (activeTerm.dead) {
      setStatusMsg(`Process exited (${activeTerm.deadStatus ?? 0}) — preserved output`);
      void callHost<{ text?: string } | string>(targetHost.creds.id, 'term.capture', {
        id: activeTerm.id,
        lines: 400,
      })
        .then((res) => {
          const text = typeof res === 'string' ? res : res?.text ?? '';
          if (text) term.write(text.replace(/\r?\n/g, '\r\n'));
        })
        .catch(() => {});
    } else {
      // The program runs in tmux on the host and outlives this connection. When the connection drops (a
      // network change, the laptop waking up, the daemon restarting) the view attaches again by itself,
      // instead of staying dead until the terminal is picked again.
      let disposed = false;
      let ended = false; // the program exited, or the terminal is gone: nothing to attach to
      let live = false;
      let everOpened = false;
      let attempt = 0;
      let retryTimer: ReturnType<typeof setTimeout> | null = null;

      const attach = () => {
        retryTimer = null;
        if (disposed || ended) return;
        // tmux repaints the screen on attach; start clean so the repaint does not pile up below old output.
        if (everOpened) term.reset();
        const cols = Math.max(20, term.cols || 100);
        const rows = Math.max(6, term.rows || 24);
        const stream = new TerminalStream(targetHost.creds, activeTerm.id, cols, rows, {
          onOpen: () => {
            if (streamRef.current !== stream) return;
            live = true;
            everOpened = true;
            attempt = 0;
            setStatusMsg('');
            try {
              fit.fit();
              stream.resize(term.cols, term.rows);
            } catch {
              // ignore
            }
          },
          onData: (data) => {
            if (streamRef.current !== stream) return;
            term.write(decoder.decode(data, { stream: true }));
          },
          onExit: (msg) => {
            if (streamRef.current !== stream) return;
            live = false;
            if (!msg) {
              ended = true;
              setStatusMsg('Session exited');
              return;
            }
            attempt++;
            const delay = Math.min(15_000, 500 * Math.pow(2, Math.min(attempt - 1, 5)));
            setStatusMsg(`Connection lost (${msg}). Reconnecting…`);
            if (retryTimer) clearTimeout(retryTimer);
            retryTimer = setTimeout(attach, delay);
          },
          onError: (msg) => {
            if (streamRef.current !== stream) return;
            live = false;
            ended = true;
            setStatusMsg(`Error: ${msg}`);
          },
        }, undefined, clientPlatform());
        streamRef.current = stream;
        stream.connect();
      };
      attach();
      // The host is back: attach now rather than after the remaining wait.
      reattachNowRef.current = () => {
        if (disposed || ended || live) return;
        if (retryTimer) clearTimeout(retryTimer);
        attempt = 0;
        attach();
      };

      const dataDisp = term.onData((data) => {
        streamRef.current?.write(data);
      });

      const ro = new ResizeObserver(() => {
        try {
          fit.fit();
          streamRef.current?.resize(term.cols, term.rows);
        } catch {
          // ignore
        }
      });
      ro.observe(el);

      return () => {
        disposed = true;
        reattachNowRef.current = null;
        if (retryTimer) clearTimeout(retryTimer);
        ro.disconnect();
        dataDisp.dispose();
        disposeClipboard();
        streamRef.current?.close();
        streamRef.current = null;
        term.dispose();
        xtermRef.current = null;
        fitRef.current = null;
      };
    }

    const ro = new ResizeObserver(() => {
      try {
        fit.fit();
      } catch {
        // ignore
      }
    });
    ro.observe(el);

    return () => {
      ro.disconnect();
      disposeClipboard();
      term.dispose();
      xtermRef.current = null;
      fitRef.current = null;
    };
  }, [targetHost?.creds.id, activeTerm?.id, activeTerm?.dead]); // eslint-disable-line react-hooks/exhaustive-deps

  // When the connection to the host comes back, a terminal that lost its stream attaches again at once.
  const targetHostState = targetHost?.state;
  useEffect(() => {
    if (targetHostState === 'connected') reattachNowRef.current?.();
  }, [targetHostState]);

  const citeSelection = () => {
    // A selection made with the mouse belongs to tmux and arrives as "copied text",
    // so fall back to what was copied from this terminal in the last two minutes.
    const recent = lastCopyRef.current && Date.now() - lastCopyRef.current.at < 120_000 ? lastCopyRef.current.text : '';
    const sel = (xtermRef.current?.getSelection() || recent).trim();
    if (!sel) {
      pushToast({ text: 'Select text in the terminal first to cite it', level: 'info' });
      return;
    }
    addComposerChip({
      kind: 'terminal',
      label: `Terminal (${activeTerm?.name || 'shell'})`,
      content: `\`\`\`\n${sel.slice(0, 2000)}\n\`\`\``,
    });
    pushToast({ text: 'Terminal selection added to composer', level: 'info' });
  };

  // The agents with a TUI of their own: Codex, agy and Claude Code with each of its accounts.
  const tuiAgents = (targetHost?.agents ?? [])
    .filter((a) => a.available && (a.id === 'codex' || a.id === 'agy' || a.id === 'claude' || a.driver === 'claude'))
    .map((a) => ({ ...a, kind: (a.id === 'codex' || a.id === 'agy' ? a.id : 'claude') as TerminalKind }));
  const tuiLabel = (a: AgentProfile & { kind: TerminalKind }) =>
    a.kind === 'codex' ? 'Codex' : a.kind === 'agy' ? 'Agy' : a.account ? `Claude · ${a.account}` : 'Claude';

  return (
    <div data-testid="terminal-panel" className="flex-1 flex flex-col min-h-0 bg-[#0c0d10] text-xs">
      {/* Terminal Tab Strip */}
      <div className="flex items-center justify-between gap-2 border-b border-[var(--border)] bg-[var(--bg-sidebar)] px-2.5 py-1">
        <div className="flex items-center gap-1 overflow-x-auto min-w-0">
          {hostList.length > 1 && targetHost && (
            <span
              data-testid="terminal-host-badge"
              className="inline-flex items-center gap-1 rounded border border-[var(--border)] bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[10px] text-[var(--text-secondary)] shrink-0"
            >
              <Server className="w-2.5 h-2.5 text-[var(--accent)]" />
              {targetHost.creds.name}
            </span>
          )}
          {terminals.map((t) => {
            const badge = kindBadgeLabel(t.kind);
            return (
              <div
                key={t.id}
                onContextMenu={(e) =>
                  openContextMenu(
                    e,
                    terminalTabMenu({
                      name: t.name || t.id,
                      cwd: t.cwd,
                      dead: Boolean(t.dead),
                      selected: selectedId === t.id,
                      openConversation:
                        t.conversationId && hostId ? () => selectSession(hostId, t.conversationId!) : undefined,
                      copied: sayCopied,
                      select: () => {
                        userPickedRef.current = true;
                        setSelectedId(t.id);
                      },
                      rename: () => void renameTerminal(t),
                      kill: () => void endTerminal(t),
                      newShell: () => void createTerminal('shell'),
                    }),
                  )
                }
                className={`group inline-flex items-center gap-1.5 rounded-md px-2 py-0.5 text-[11px] shrink-0 ${
                  selectedId === t.id
                    ? 'bg-[var(--accent-soft)] text-[var(--text-primary)] font-medium'
                    : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                }`}
              >
                <button
                  type="button"
                  data-testid="terminal-tab"
                  onClick={() => {
                    userPickedRef.current = true;
                    setSelectedId(t.id);
                  }}
                  className="inline-flex items-center gap-1.5 cursor-pointer"
                >
                  <span
                    className={`w-1.5 h-1.5 rounded-full ${
                      t.dead ? 'bg-[var(--danger)]' : 'bg-[var(--success)]'
                    }`}
                  />
                  {badge && (
                    <span className="rounded bg-[var(--bg-elevated)] px-1 text-[9.5px] font-mono text-[var(--accent)]">
                      {badge}
                    </span>
                  )}
                  <span className="max-w-[140px] truncate">{t.name || t.id}</span>
                </button>
                <button
                  type="button"
                  onClick={() => void endTerminal(t)}
                  title="Kill terminal"
                  className="opacity-50 group-hover:opacity-100 hover:text-[var(--danger)] cursor-pointer"
                >
                  <Trash2 className="w-3 h-3" />
                </button>
              </div>
            );
          })}
          <button
            type="button"
            data-testid="terminal-new-btn"
            disabled={creating || !hostId}
            onClick={() => void createTerminal('shell')}
            title="New shell terminal"
            className="inline-flex items-center gap-1 rounded-md border border-[var(--border)] px-2 py-0.5 text-[11px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer shrink-0"
          >
            <Plus className="w-3 h-3" />
            Shell
          </button>
          {tuiAgents.map((ag) => (
            <button
              key={ag.id}
              type="button"
              data-testid={`terminal-new-${ag.id}-btn`}
              disabled={creating || !hostId}
              onClick={() => void createTerminal(ag.kind, ag)}
              title={`Launch ${ag.name} TUI in ${cwd}`}
              className="inline-flex items-center gap-1 rounded-md border border-[var(--border)] px-2 py-0.5 text-[11px] text-[var(--accent)] hover:bg-[var(--accent-soft)] cursor-pointer shrink-0"
            >
              <Plus className="w-3 h-3" />
              {tuiLabel(ag)}
            </button>
          ))}
        </div>

        <div className="flex items-center gap-1.5 shrink-0">
          {copiedFlash && (
            <span data-testid="terminal-copied" className="text-[10.5px] text-[var(--success)]">
              Copied
            </span>
          )}
          {statusMsg && <span data-testid="terminal-status" className="text-[10.5px] text-[var(--warning)]">{statusMsg}</span>}
          <button
            type="button"
            onClick={citeSelection}
            title="Add selected terminal text to composer"
            className="inline-flex items-center gap-1 rounded-md border border-[var(--border)] px-2 py-0.5 text-[11px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] cursor-pointer"
          >
            <MessageSquarePlus className="w-3 h-3" />
            Cite
          </button>
          {isDrawer && onCloseDrawer && (
            <button
              type="button"
              onClick={onCloseDrawer}
              title={`Hide terminal drawer (${shortcutLabel(settings.keybindings, 'toggleTerminal')})`}
              className="rounded p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
            >
              <ChevronDown className="w-3.5 h-3.5" />
            </button>
          )}
        </div>
      </div>

      {/* Terminal Body */}
      {!activeTerm ? (
        <div className="flex-1 flex flex-col items-center justify-center gap-3 p-6 text-[var(--text-muted)]">
          <TerminalSquare className="w-7 h-7 opacity-40" />
          <div>No terminals running on {targetHost?.creds.name || 'this host'}.</div>
          <div className="flex flex-wrap items-center justify-center gap-2">
            <button
              type="button"
              data-testid="terminal-empty-create-btn"
              disabled={creating || !hostId}
              onClick={() => void createTerminal('shell')}
              className="inline-flex items-center gap-1.5 rounded-lg bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-[var(--accent-fg)] cursor-pointer"
            >
              <Plus className="w-3.5 h-3.5" />
              Start Interactive Shell
            </button>
            {tuiAgents.map((ag) => (
              <button
                key={ag.id}
                type="button"
                data-testid={`terminal-empty-${ag.id}-btn`}
                disabled={creating || !hostId}
                onClick={() => void createTerminal(ag.kind, ag)}
                className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--border)] bg-[var(--bg-surface)] px-3 py-1.5 text-xs font-medium text-[var(--text-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
              >
                <Plus className="w-3.5 h-3.5 text-[var(--accent)]" />
                {`Start ${tuiLabel(ag)} TUI`}
              </button>
            ))}
          </div>
        </div>
      ) : (
        <div
          ref={containerRef}
          data-testid="xterm-container"
          className="flex-1 min-h-0 w-full p-1.5"
          // Before the terminal view sees the click: its own answer to a right-click is the text-editing menu
          // (undo, cut, spelling), which means nothing in a terminal.
          onContextMenuCapture={(e) => {
            const term = xtermRef.current;
            if (!term || !activeTerm) return;
            const recent = lastCopyRef.current && Date.now() - lastCopyRef.current.at < 600_000 ? lastCopyRef.current.text : '';
            openContextMenu(
              e,
              terminalMenu({
                selection: term.getSelection(),
                lastCopied: recent,
                name: activeTerm.name || activeTerm.id,
                cwd: activeTerm.cwd,
                dead: Boolean(activeTerm.dead),
                mac: isMacPlatform(),
                copied: sayCopied,
                paste: () =>
                  void readClipboardText().then((text) => {
                    if (text) term.paste(text);
                    term.focus();
                  }),
                selectAll: () => term.selectAll(),
                quote: (text) => {
                  addComposerChip({
                    kind: 'terminal',
                    label: `Terminal (${activeTerm.name || 'shell'})`,
                    content: `\`\`\`\n${text.slice(0, 2000)}\n\`\`\``,
                  });
                  pushToast({ text: 'Terminal selection added to composer', level: 'info' });
                },
                newShell: () => void createTerminal('shell'),
                rename: () => void renameTerminal(activeTerm),
                kill: () => void endTerminal(activeTerm),
              }),
            );
          }}
        />
      )}
    </div>
  );
};
