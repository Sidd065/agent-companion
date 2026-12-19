import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowUp,
  Brain,
  Check,
  ChevronDown,
  CornerDownLeft,
  Cpu,
  FileCode2,
  FileText,
  Image as ImageIcon,
  Layers,
  ListChecks,
  Loader2,
  Paperclip,
  Play,
  Plus,
  RefreshCw,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Square,
  Star,
  Terminal,
  Trash2,
  X,
  Zap,
} from 'lucide-react';
import type {
  AgentProfile,
  PermCard,
  SessionDetail,
  SessionSummary,
  SkillEntry,
  SlashCommand,
  TerminalInfo,
  ToolCall,
  TranscriptItem,
} from '@agentc/protocol';
import { CAP_DRAFTS_SYNC, customModelsScopeKey, providerCatalogKey, useApp, type DraftConfig } from '../../state/appStore.js';
import { ctrlFlipsFollowUp, displayChord } from '../../state/keybindings.js';
import { draftKeyFor, draftStore, useThreadDraft, type DraftAttachment } from '../../state/draftStore.js';
import { heldSends, HOLD_SEND_MS, useHeldSend } from '../../state/heldSends.js';
import { chipMenu } from '../../menus/miscMenus.js';
import { openContextMenu } from '../../utils/contextMenu.js';
import {
  agentSupportsCustomModels,
  coerceSupportedMode,
  filterAndRankModels,
  formatContextWindow,
  isFullAccessMode,
  mergeAvailableModels,
  resolveAvailableModes,
  resolveEffortOptions,
  type ResolvedModeOption,
} from '../../utils/codexModels.js';
import { extractToolInlineDiffs } from '../../utils/diffParser.js';
import { parseAutoResumeSlashArgs } from './ClaudeLimitBanner.js';
import { MarkdownRenderer } from '../markdown/MarkdownRenderer.js';
import { agentDriver, isClaudeAgent } from '../../utils/agents.js';
import { isPendingPerm } from '../../utils/perms.js';
import { completionAcceptsOnEnter, rankCompletions } from '../../utils/completionRank.js';
import { followUpFor, toggledFollowUp } from '../../utils/followUp.js';

/** A brief drop should not turn an answer to the agent, or Stop, into an error: wait this long for the connection. */
const RIDE_OUT_DROP = { waitForConnectionMs: 15_000 } as const;

/** A file or image attached to a message that has not been sent yet. */
export type PendingAttachment = DraftAttachment;

interface BuiltinSlash {
  name: string;
  description: string;
  builtin: true;
}

const BUILTIN_SLASH: BuiltinSlash[] = [
  { name: 'rename', description: 'Rename this thread: /rename New title', builtin: true },
  { name: 'export', description: 'Save this conversation as a Markdown file', builtin: true },
  { name: 'notes', description: 'Open private client-side Session Notes', builtin: true },
  { name: 'artifacts', description: 'Open session Artifacts & Plans panel', builtin: true },
  { name: 'btw', description: 'Ask a side question without polluting main context', builtin: true },
  { name: 'side', description: 'Open the Side Chat panel', builtin: true },
  { name: 'diff', description: 'Open the Diff Review panel', builtin: true },
  { name: 'files', description: 'Open the Files explorer panel', builtin: true },
  { name: 'git', description: 'Open Source Control panel', builtin: true },
  { name: 'pr', description: 'Open Pull Requests & Issues panel', builtin: true },
  { name: 'terminal', description: 'Toggle the integrated terminal drawer', builtin: true },
  { name: 'fork', description: 'Fork this thread into a new session', builtin: true },
  { name: 'settle', description: 'Mark this thread as settled', builtin: true },
];

const LARGE_PASTE_BYTES = 32 * 1024;

/** Threads whose host-side draft (from older versions) was already brought over in this run. */
const importedLegacyDrafts = new Set<string>();

/**
 * Threads (by draft key) with a send under way. Enter pressed twice, or Enter and then a click on Send, before the
 * first send is through must not send the message twice, or start two threads from one new-thread draft.
 */
const sendsInFlight = new Set<string>();

function readFileAsBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const res = String(reader.result || '');
      const comma = res.indexOf(',');
      resolve(comma >= 0 ? res.slice(comma + 1) : res);
    };
    reader.onerror = () => reject(reader.error || new Error('Failed to read file'));
    reader.readAsDataURL(file);
  });
}

function utf8ToBase64(str: string): string {
  const bytes = new TextEncoder().encode(str);
  let bin = '';
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
  return btoa(bin);
}

interface QuestionSpec {
  id?: string;
  question: string;
  header?: string;
  multiSelect?: boolean;
  options?: Array<{ label: string; description?: string }>;
}

function extractQuestions(perm: PermCard): QuestionSpec[] {
  const inp = perm.input as { questions?: Array<Record<string, unknown>> } | undefined;
  if (!inp || !Array.isArray(inp.questions) || inp.questions.length === 0) {
    return [];
  }
  return inp.questions.map((raw, qIdx) => {
    const rawOpts = Array.isArray(raw.options) ? raw.options : [];
    const options = rawOpts
      .map((opt) => {
        if (typeof opt === 'string') {
          return { label: opt };
        }
        if (opt && typeof opt === 'object') {
          const o = opt as Record<string, unknown>;
          const label = String(o.label ?? o.name ?? o.value ?? o.text ?? '').trim();
          const description = typeof o.description === 'string' ? o.description : undefined;
          return label ? { label, description } : null;
        }
        return null;
      })
      .filter((x): x is { label: string; description?: string } => Boolean(x));
    return {
      id: typeof raw.id === 'string' ? raw.id : `q_${qIdx}`,
      question: String(raw.question ?? raw.prompt ?? ''),
      header: typeof raw.header === 'string' ? raw.header : undefined,
      multiSelect: Boolean(raw.multiSelect ?? raw.is_multi_select),
      options,
    };
  });
}

function isQuestionPerm(perm: PermCard): boolean {
  return perm.kind === 'question' || perm.tool === 'AskUserQuestion' || extractQuestions(perm).length > 0;
}

function isPlanPerm(perm: PermCard): boolean {
  return perm.kind === 'plan' || perm.tool === 'ExitPlanMode';
}

function extractLinkedToolCommand(tool?: ToolCall | null): string | null {
  if (!tool) return null;
  const inp = tool.input as Record<string, unknown> | undefined;
  if (inp && typeof inp === 'object' && typeof inp.command === 'string') return inp.command;
  if (typeof tool.title === 'string' && tool.title.startsWith('$ ')) return tool.title.slice(2);
  return null;
}

export interface ComposerProps {
  mode: 'thread' | 'draft';
  hostId: string;
  cwd: string;
  session?: SessionSummary | null;
  detail?: SessionDetail | null;
  transcriptItems?: TranscriptItem[];
  draftConfig?: DraftConfig;
  onDraftChange?: (patch: Partial<DraftConfig>) => void;
  onCreateDraft?: (text: string, attachments: PendingAttachment[]) => Promise<void>;
  openModelPickerSignal?: number;
}

export const Composer: React.FC<ComposerProps> = ({
  mode,
  hostId,
  cwd,
  session,
  detail,
  transcriptItems = [],
  draftConfig,
  onDraftChange,
  onCreateDraft,
  openModelPickerSignal = 0,
}) => {
  const {
    hosts,
    settings,
    updateSettings,
    providerCatalogs,
    loadProviderModels,
    saveCustomModelSlug,
    removeCustomModelSlug,
    composerPrefill,
    setComposerPrefill,
    callHost,
    hostCan,
    waitForHost,
    pushToast,
    openRightTab,
    setTerminalDrawerOpen,
    upsertHostTerminal,
    refreshHostTerminals,
    selectSession,
    openSettingsTab,
    renameSession,
    exportSession,
  } = useApp();

  const host = hosts[hostId] ?? null;
  const agents: AgentProfile[] = host?.agents ?? [];

  // The unsent message lives in the draft store, keyed by thread. It survives
  // switching threads, opening other views and restarting the app, and what a
  // slow send clears is always the thread the message was sent from.
  const draftKey = draftKeyFor(mode, hostId, session?.id);
  const draft = useThreadDraft(draftKey);
  // A message of this thread that was sent while the connection was down and is waiting for it.
  const held = useHeldSend(draftKey);
  const text = draft.text;
  const attachments = draft.attachments;
  const composerChips = draft.chips;
  const setText = useCallback(
    (next: string | ((prev: string) => string)) => {
      draftStore.setText(draftKey, typeof next === 'function' ? next(draftStore.get(draftKey).text) : next);
    },
    [draftKey],
  );
  const setAttachments = useCallback(
    (next: PendingAttachment[] | ((prev: PendingAttachment[]) => PendingAttachment[])) => {
      draftStore.setAttachments(
        draftKey,
        typeof next === 'function' ? next(draftStore.get(draftKey).attachments) : next,
      );
    },
    [draftKey],
  );
  const removeComposerChip = useCallback((id: string) => draftStore.removeChip(draftKey, id), [draftKey]);

  const [sending, setSending] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const [ctrlHeld, setCtrlHeld] = useState(false);
  const [stopCooldownUntil, setStopCooldownUntil] = useState(0);

  // Model picker popover state
  const [modelPickerOpen, setModelPickerOpen] = useState(false);
  const [modelSearch, setModelSearch] = useState('');
  const [pickerAgent, setPickerAgent] = useState('');
  const [catalogRefreshing, setCatalogRefreshing] = useState(false);
  const [catalogLoading, setCatalogLoading] = useState(false);

  // Autocomplete popover state
  const [acKind, setAcKind] = useState<'file' | 'slash' | 'skill' | null>(null);
  const [acQuery, setAcQuery] = useState('');
  const [acIndex, setAcIndex] = useState(0);
  // The highlighted entry was picked with the arrow keys (not just the best match for what was typed).
  const acNavigatedRef = useRef(false);
  const [fileMatches, setFileMatches] = useState<Array<{ path: string; dir?: boolean }>>([]);
  const [skills, setSkills] = useState<SkillEntry[]>([]);

  // Question card interactive state keyed by reqId
  const [questionSelections, setQuestionSelections] = useState<Record<string, Record<string, string[]>>>({});
  const [questionCustom, setQuestionCustom] = useState<Record<string, Record<string, string>>>({});
  const [permBusy, setPermBusy] = useState<string | null>(null);

  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const modelPickerRef = useRef<HTMLDivElement | null>(null);

  const currentAgentId =
    mode === 'thread'
      ? session?.agent || ''
      : draftConfig?.agent || agents.find((a) => a.available)?.id || '';

  // Moving to another thread closes transient popovers and puts the cursor in the box,
  // at the end of whatever was left unsent there. The message itself is not touched.
  const contextKey = `${mode}:${hostId}:${session?.id ?? ''}`;
  const prevContextKeyRef = useRef<string | null>(null);
  useEffect(() => {
    const first = prevContextKeyRef.current === null;
    if (prevContextKeyRef.current === contextKey) return;
    prevContextKeyRef.current = contextKey;
    if (!first) {
      setAcKind(null);
      setModelSearch('');
      setModelPickerOpen(false);
      setPickerAgent(currentAgentId || '');
    }
    // Take the keyboard only when nothing else has it: after clicking a thread in the
    // sidebar, or at startup. Never from a dialog, a search box or another panel.
    const active = document.activeElement as HTMLElement | null;
    const free = !active || active === document.body || Boolean(active.closest('[data-testid="sidebar"]'));
    const typing = active && (active.tagName === 'INPUT' || active.tagName === 'TEXTAREA');
    const el = textareaRef.current;
    if (el && free && !typing) {
      el.focus();
      el.setSelectionRange(el.value.length, el.value.length);
    }
  }, [contextKey]); // eslint-disable-line react-hooks/exhaustive-deps

  // Older versions kept the unsent text on the host. Bring it over once, then clear it there. (Not from a
  // computer that keeps unsent messages for all the user's devices: there the text on it is the text, and
  // state/textSync.ts looks after it.)
  useEffect(() => {
    if (mode !== 'thread' || !session?.draft || !hostId || importedLegacyDrafts.has(draftKey)) return;
    if (hostCan(hostId, CAP_DRAFTS_SYNC)) return;
    importedLegacyDrafts.add(draftKey);
    if (!draftStore.hasContent(draftKey)) draftStore.setText(draftKey, session.draft);
    void callHost(hostId, 'session.draft.set', { id: session.id, draft: '' }).catch(() => {});
  }, [draftKey]); // eslint-disable-line react-hooks/exhaustive-deps

  // Keep pickerAgent synced whenever the active thread/draft agent changes
  useEffect(() => {
    setPickerAgent(currentAgentId || '');
  }, [currentAgentId]);

  // Consume external composer prefill (e.g. from fork/rewind/starter chips)
  useEffect(() => {
    if (composerPrefill) {
      setText((prev) => (prev ? `${prev}\n${composerPrefill}` : composerPrefill));
      setComposerPrefill('');
      setTimeout(() => textareaRef.current?.focus(), 20);
    }
  }, [composerPrefill, setComposerPrefill, setText]);

  // Open model picker via keyboard shortcut (Ctrl+Shift+M), syncing pickerAgent first
  const lastPickerSignalRef = useRef(openModelPickerSignal);
  useEffect(() => {
    if (openModelPickerSignal !== lastPickerSignalRef.current) {
      lastPickerSignalRef.current = openModelPickerSignal;
      if (openModelPickerSignal > 0) {
        setPickerAgent(currentAgentId || '');
        setModelPickerOpen((v) => !v);
      }
    }
  }, [openModelPickerSignal, currentAgentId]);

  // Close model picker on outside click or Escape
  useEffect(() => {
    if (!modelPickerOpen) return;
    const onDown = (e: MouseEvent) => {
      if (modelPickerRef.current && !modelPickerRef.current.contains(e.target as Node)) {
        setModelPickerOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setModelPickerOpen(false);
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [modelPickerOpen]);

  // Track Ctrl key for live Steer/Queue flip when busy
  useEffect(() => {
    const down = (e: KeyboardEvent) => {
      if (e.key === 'Control') setCtrlHeld(true);
    };
    const up = (e: KeyboardEvent) => {
      if (e.key === 'Control') setCtrlHeld(false);
    };
    const blur = () => setCtrlHeld(false);
    window.addEventListener('keydown', down);
    window.addEventListener('keyup', up);
    window.addEventListener('blur', blur);
    return () => {
      window.removeEventListener('keydown', down);
      window.removeEventListener('keyup', up);
      window.removeEventListener('blur', blur);
    };
  }, []);

  // Grow with the text, up to about 40% of the window, so a long prompt can be read while writing it.
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    const maxHeight = Math.max(220, Math.round(window.innerHeight * 0.4));
    el.style.height = 'auto';
    el.style.height = `${Math.min(maxHeight, Math.max(44, el.scrollHeight))}px`;
  }, [text]);

  // Pending approvals/questions/plans from transcript
  const pendingPerms = useMemo(() => {
    if (mode !== 'thread') return [];
    return transcriptItems.filter(isPendingPerm).map((it) => it.perm as PermCard);
  }, [mode, transcriptItems]);

  // Queued follow-up messages from transcript
  const queuedItems = useMemo(() => {
    if (mode !== 'thread') return [];
    return transcriptItems.filter((it) => it.kind === 'user' && it.state === 'queued');
  }, [mode, transcriptItems]);

  // A thread whose agent is still starting is busy too: the host queues or steers what is sent then, and Stop
  // works (Android shows it the same way).
  const isBusy =
    mode === 'thread' && (session?.state === 'running' || session?.state === 'starting' || session?.state === 'waiting');
  const isInlineShell = mode === 'thread' && text.startsWith('!') && text.trim().length > 1;

  // Effective delivery mode while busy: the setting, or this agent's own default (steer for Claude and Codex, queue
  // for agy, as on the phone). Ctrl flips queue <-> steer live, unless Ctrl is part of the send shortcut.
  const ctrlFlips = ctrlFlipsFollowUp(settings.sendShortcut);
  const effectiveDelivery = useMemo(() => {
    const base = followUpFor(settings.followUp, host?.agents, session?.agent);
    if (!isBusy) return '';
    if (!ctrlHeld || !ctrlFlips) return base;
    return base === 'steer' ? 'queue' : 'steer';
  }, [settings.followUp, host?.agents, session?.agent, isBusy, ctrlHeld, ctrlFlips]);

  // Trigger @, /, $ autocomplete based on cursor word
  const updateAutocomplete = useCallback((value: string, caret: number) => {
    const before = value.slice(0, caret);
    acNavigatedRef.current = false;
    // Slash command only at start of input
    if (/^\/[a-zA-Z0-9_-]*$/.test(before)) {
      setAcKind('slash');
      setAcQuery(before.slice(1).toLowerCase());
      setAcIndex(0);
      return;
    }
    const atMatch = before.match(/(?:^|\s)@([^\s@]*)$/);
    if (atMatch) {
      setAcKind('file');
      setAcQuery(atMatch[1]);
      setAcIndex(0);
      return;
    }
    const skillMatch = before.match(/(?:^|\s)\$([a-zA-Z0-9_-]*)$/);
    if (skillMatch) {
      setAcKind('skill');
      setAcQuery(skillMatch[1].toLowerCase());
      setAcIndex(0);
      return;
    }
    setAcKind(null);
  }, []);

  // Fetch file completions when '@' active
  useEffect(() => {
    if (acKind !== 'file' || !hostId || !cwd) return;
    let alive = true;
    const t = setTimeout(() => {
      void callHost<Array<{ path: string; dir?: boolean }>>(hostId, 'fs.complete', {
        cwd,
        query: acQuery,
        max: 20,
      })
        .then((res) => {
          if (alive) setFileMatches(Array.isArray(res) ? res : []);
        })
        .catch(() => {
          if (alive) setFileMatches([]);
        });
    }, 120);
    return () => {
      alive = false;
      clearTimeout(t);
    };
  }, [acKind, acQuery, hostId, cwd, callHost]);

  // Fetch skills when '$' active
  useEffect(() => {
    if (acKind !== 'skill' || !hostId) return;
    let alive = true;
    void callHost<SkillEntry[]>(hostId, 'skills.list', { cwd })
      .then((res) => {
        if (alive) setSkills(Array.isArray(res) ? res : []);
      })
      .catch(() => {
        if (alive) setSkills([]);
      });
    return () => {
      alive = false;
    };
  }, [acKind, hostId, cwd, callHost]);

  const slashMatches = useMemo(() => {
    if (acKind !== 'slash') return [];
    const claudeBuiltins: Array<{ name: string; description: string; builtin?: boolean }> =
      session && isClaudeAgent(host?.agents, session.agent)
        ? [
            { name: 'auto-resume', description: 'Toggle or schedule 5h limit auto-resume (on|off|cancel|now|<prompt>)', builtin: true },
            { name: 'low-priority', description: 'Hand off to Claude terminal & send /low-priority (uses weekly limit)', builtin: true },
          ]
        : [];
    const agentCmds: Array<{ name: string; description: string; builtin?: boolean }> = (detail?.commands ?? []).map(
      (c: SlashCommand) => ({ name: c.name.replace(/^\//, ''), description: c.description }),
    );
    // /git and /pr open panels of the developer workbench (Settings → General → Advanced).
    const builtins = settings.advancedWorkbench ? BUILTIN_SLASH : BUILTIN_SLASH.filter((c) => c.name !== 'git' && c.name !== 'pr');
    const base = [...claudeBuiltins, ...builtins];
    const merged = [...base, ...agentCmds.filter((c) => !base.some((b) => b.name === c.name))];
    return rankCompletions(merged, acQuery);
  }, [acKind, acQuery, detail?.commands, session, host?.agents, settings.advancedWorkbench]);

  const skillMatches = useMemo(() => {
    if (acKind !== 'skill') return [];
    return rankCompletions(skills, acQuery);
  }, [acKind, acQuery, skills]);

  const acCount = acKind === 'file' ? fileMatches.length : acKind === 'slash' ? slashMatches.length : acKind === 'skill' ? skillMatches.length : 0;

  const acceptAutocomplete = useCallback(
    (idx: number) => {
      const el = textareaRef.current;
      const caret = el?.selectionStart ?? text.length;
      const before = text.slice(0, caret);
      const after = text.slice(caret);
      if (acKind === 'file' && fileMatches[idx]) {
        const replaced = before.replace(/@([^\s@]*)$/, `@${fileMatches[idx].path} `);
        setText(replaced + after);
        setAcKind(null);
        setTimeout(() => textareaRef.current?.focus(), 0);
      } else if (acKind === 'slash' && slashMatches[idx]) {
        setText(`/${slashMatches[idx].name} ${after.trimStart()}`);
        setAcKind(null);
        setTimeout(() => textareaRef.current?.focus(), 0);
      } else if (acKind === 'skill' && skillMatches[idx]) {
        const replaced = before.replace(/\$([a-zA-Z0-9_-]*)$/, `$${skillMatches[idx].name} `);
        setText(replaced + after);
        setAcKind(null);
        setTimeout(() => textareaRef.current?.focus(), 0);
      }
    },
    [acKind, fileMatches, slashMatches, skillMatches, text, setText],
  );

  // Add files from input, paste, or drop (preserves PNG transparency by reading raw DataURL)
  const addFiles = useCallback(async (files: FileList | File[]) => {
    const arr = Array.from(files);
    const added: PendingAttachment[] = [];
    for (const f of arr) {
      try {
        const b64 = await readFileAsBase64(f);
        const isImg = f.type.startsWith('image/');
        added.push({
          id: `att-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
          type: isImg ? 'image' : 'file',
          name: f.name || (isImg ? 'pasted-image.png' : 'attachment.txt'),
          mime: f.type || (isImg ? 'image/png' : 'text/plain'),
          data: b64,
          previewUrl: isImg ? `data:${f.type || 'image/png'};base64,${b64}` : undefined,
          sizeBytes: f.size,
        });
      } catch {
        // ignore unreadable file
      }
    }
    if (added.length > 0) setAttachments((prev) => [...prev, ...added]);
  }, [setAttachments]);

  // Files dropped anywhere in the window are attached to the message being written.
  useEffect(() => {
    const onAttach = (ev: Event) => {
      const files = (ev as CustomEvent<File[]>).detail;
      if (Array.isArray(files) && files.length > 0) void addFiles(files);
    };
    window.addEventListener('agentc:attach-files', onAttach);
    return () => window.removeEventListener('agentc:attach-files', onAttach);
  }, [addFiles]);

  const onPaste = useCallback(
    (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
      const files = e.clipboardData?.files;
      if (files && files.length > 0) {
        e.preventDefault();
        void addFiles(files);
        return;
      }
      const pasted = e.clipboardData?.getData('text/plain') ?? '';
      if (new TextEncoder().encode(pasted).length >= LARGE_PASTE_BYTES) {
        e.preventDefault();
        const bytes = new TextEncoder().encode(pasted).length;
        setAttachments((prev) => [
          ...prev,
          {
            id: `paste-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
            type: 'file',
            name: `pasted-${Math.round(bytes / 1024)}kb.txt`,
            mime: 'text/plain',
            data: utf8ToBase64(pasted),
            sizeBytes: bytes,
          },
        ]);
        pushToast({ text: `Large paste (${Math.round(bytes / 1024)} KiB) attached as file`, level: 'info' });
      }
    },
    [addFiles, pushToast, setAttachments],
  );

  // Permission / Question / Plan actions
  const respondPermission = useCallback(
    async (
      perm: PermCard,
      optionId: string,
      answers?: Record<string, unknown>,
      message?: string,
      extra?: { autoAllowReads?: boolean },
    ) => {
      if (!session || !hostId) return;
      setPermBusy(perm.reqId);
      try {
        await callHost(
          hostId,
          'session.permission',
          {
            id: session.id,
            reqId: perm.reqId,
            optionId,
            ...(answers ? { answers } : {}),
            ...(message ? { message } : {}),
            ...(extra?.autoAllowReads ? { autoAllowReads: true } : {}),
          },
          undefined,
          RIDE_OUT_DROP,
        );
        if (message) {
          setText('');
        }
      } catch (e) {
        pushToast({ text: `Permission response failed: ${(e as Error).message}`, level: 'error' });
      } finally {
        setPermBusy(null);
      }
    },
    [session, hostId, callHost, pushToast, setText],
  );

  // Approving from the keyboard is a deliberate three-key chord. It used to be a bare
  // Enter in an empty box, which is also what a stray keypress looks like.
  const approveFirstPending = useCallback(() => {
    const first = pendingPerms[0];
    if (!first || isQuestionPerm(first) || isPlanPerm(first)) return false;
    const allowOpt = first.options.find((o) => o.kind === 'allow_once' || o.kind === 'allow');
    if (!allowOpt) return false;
    void respondPermission(first, allowOpt.optionId);
    return true;
  }, [pendingPerms, respondPermission]);

  // Queue actions (daemon expects 'remove' | 'edit' | 'send')
  const handleQueueAction = useCallback(
    async (itemId: string, action: 'remove' | 'send', pullText?: string) => {
      if (!session || !hostId) return;
      try {
        await callHost(hostId, 'session.queue', { id: session.id, itemId, action }, undefined, RIDE_OUT_DROP);
        if (pullText) {
          setText(pullText);
          setTimeout(() => textareaRef.current?.focus(), 0);
        }
      } catch (e) {
        pushToast({ text: `Queue action failed: ${(e as Error).message}`, level: 'error' });
      }
    },
    [session, hostId, callHost, pushToast, setText],
  );

  // Stop / cancel running turn with 500ms post-stop click guard
  const handleCancel = useCallback(async () => {
    if (!session || !hostId) return;
    setStopCooldownUntil(Date.now() + 500);
    try {
      await callHost(hostId, 'session.cancel', { id: session.id }, undefined, RIDE_OUT_DROP);
    } catch (e) {
      pushToast({ text: `Cancel failed: ${(e as Error).message}`, level: 'error' });
    }
  }, [session, hostId, callHost, pushToast]);

  // Main send handler
  const sendMessage = useCallback(async () => {
    if (Date.now() < stopCooldownUntil) return;
    const rawText = text.trim();

    // An empty box sends nothing. In particular it never approves a pending request.
    if (!rawText && attachments.length === 0 && composerChips.length === 0) return;

    // Handle built-in slash commands in thread mode
    if (mode === 'thread' && session && rawText.startsWith('/')) {
      const [cmdRaw, ...restParts] = rawText.slice(1).split(/\s+/);
      const cmd = cmdRaw.toLowerCase();
      const arg = restParts.join(' ').trim();
      if (cmd === 'rename') {
        if (!arg) {
          pushToast({ text: 'Type the new title after /rename', level: 'info' });
          return;
        }
        if (await renameSession(hostId, session.id, arg)) setText('');
        return;
      }
      if (cmd === 'export') {
        setText('');
        await exportSession(hostId, session.id, session.title || '');
        return;
      }
      if (cmd === 'btw') {
        setText('');
        openRightTab({ id: 'side', kind: 'side', title: 'Side Chat' });
        if (arg) {
          try {
            await callHost(hostId, 'session.aside', { id: session.id, question: arg });
          } catch (e) {
            pushToast({ text: `Side chat failed: ${(e as Error).message}`, level: 'error' });
          }
        }
        return;
      }
      if (cmd === 'artifacts') {
          openRightTab({ id: 'artifacts', kind: 'artifacts', title: 'Artifacts' });
          setText('');
          return;
        }
        if (cmd === 'notes') {
        setText('');
        openRightTab({ id: 'notes', kind: 'notes', title: 'Notes' });
        return;
      }
      if (cmd === 'side') {
        setText('');
        openRightTab({ id: 'side', kind: 'side', title: 'Side Chat' });
        return;
      }
      if (cmd === 'diff') {
        setText('');
        openRightTab({ id: 'diff', kind: 'diff', title: 'Diff', diffScope: 'uncommitted' });
        return;
      }
      if (cmd === 'files') {
        setText('');
        openRightTab({ id: 'files', kind: 'files', title: 'Files' });
        return;
      }
      if (cmd === 'git' && settings.advancedWorkbench) {
        setText('');
        openRightTab({ id: 'git', kind: 'git', title: 'Source Control' });
        return;
      }
      if (cmd === 'pr' && settings.advancedWorkbench) {
        setText('');
        openRightTab({ id: 'pr', kind: 'pr', title: 'Pull Requests' });
        return;
      }
      if (cmd === 'terminal') {
        setText('');
        setTerminalDrawerOpen(true);
        return;
      }
      if (cmd === 'settle') {
        setText('');
        void callHost(hostId, 'session.settle', { id: session.id, settled: !session.settled });
        return;
      }
      if (cmd === 'auto-resume' && isClaudeAgent(host?.agents, session.agent)) {
        setText('');
        const { payload, toast } = parseAutoResumeSlashArgs(arg, Boolean(session.autoResumeEnabled));
        try {
          await callHost(hostId, 'session.autoResume', { id: session.id, ...payload });
          pushToast({ text: toast, level: 'info' });
        } catch (e) {
          pushToast({ text: `Auto-resume failed: ${(e as Error).message}`, level: 'error' });
        }
        return;
      }
      if (cmd === 'low-priority' && isClaudeAgent(host?.agents, session.agent)) {
        setText('');
        try {
          const res = await callHost<{ term?: TerminalInfo; message?: string }>(hostId, 'session.claudeLowPriority', {
            id: session.id,
            cols: 100,
            rows: 28,
            sendContinue: true,
            continuePrompt: arg || undefined,
          });
          if (res?.term?.id) {
            upsertHostTerminal(hostId, res.term);
            void refreshHostTerminals(hostId);
            openRightTab({
              id: `term-${res.term.id}`,
              kind: 'terminal',
              title: res.term.name || 'claude (low-priority)',
              termId: res.term.id,
              hostId,
            });
          } else {
            void refreshHostTerminals(hostId);
            setTerminalDrawerOpen(true);
          }
          pushToast({ text: res?.message || 'Opened Claude terminal for /low-priority', level: 'info' });
        } catch (e) {
          pushToast({ text: `/low-priority failed: ${(e as Error).message}`, level: 'error' });
        }
        return;
      }
      if (cmd === 'fork') {
        setText('');
        try {
          const res = await callHost<{ session?: SessionSummary }>(hostId, 'session.fork', { id: session.id });
          if (res?.session) selectSession(hostId, res.session.id);
        } catch (e) {
          pushToast({ text: `Fork failed: ${(e as Error).message}`, level: 'error' });
        }
        return;
      }
    }

    // Handle inline `!command` execution in thread mode
    if (mode === 'thread' && session && rawText.startsWith('!') && rawText.length > 1) {
      const command = rawText.slice(1).trim();
      setSending(true);
      setText('');
      try {
        await callHost(hostId, 'session.exec', { id: session.id, command });
      } catch (e) {
        pushToast({ text: `Inline command failed: ${(e as Error).message}`, level: 'error' });
      } finally {
        setSending(false);
      }
      return;
    }

    // Combine composer context chips into prompt text
    const chipBlock =
      composerChips.length > 0
        ? composerChips.map((c) => `[${c.kind}: ${c.label}]\n${c.content}`).join('\n\n') + '\n\n'
        : '';
    const finalPrompt = `${chipBlock}${rawText}`.trim();

    // What goes out now. Only this is removed from the draft afterwards, so text
    // typed while the send is in flight stays, and a failed send loses nothing.
    const sent = {
      text,
      attachmentIds: attachments.map((a) => a.id),
      chipIds: composerChips.map((c) => c.id),
    };

    // The connection to this host is down. Refusing the message would make the user watch for the reconnect
    // and press Send again; instead it is held, visibly, and goes out when the host is back.
    if (host && host.state !== 'connected') {
      if (host.state === 'unpaired') {
        pushToast({ text: `This laptop is no longer paired with ${host.creds.name}. Pair it again to send.`, level: 'error' });
        return;
      }
      if (heldSends.get(draftKey)) return; // already waiting with this thread's message
      const hold = new AbortController();
      heldSends.set(draftKey, { hostName: host.creds.name, since: Date.now(), cancel: () => hold.abort() });
      try {
        await waitForHost(hostId, HOLD_SEND_MS, hold.signal);
      } catch (e) {
        if ((e as Error).message !== 'cancelled') {
          pushToast({
            text: `Still no connection to ${host.creds.name}. Your message was not sent; it is still in the box.`,
            level: 'error',
          });
        }
        return;
      } finally {
        heldSends.clear(draftKey);
      }
    }

    setSending(true);
    try {
      if (mode === 'draft') {
        if (!onCreateDraft) return;
        await onCreateDraft(finalPrompt, attachments);
        draftStore.consume(draftKey, sent);
      } else if (session) {
        await callHost(hostId, 'session.prompt', {
          id: session.id,
          text: finalPrompt,
          attachments: attachments.map((a) => ({
            type: a.type,
            name: a.name,
            mime: a.mime,
            data: a.data,
            path: a.path,
          })),
          ...(effectiveDelivery ? { delivery: effectiveDelivery } : {}),
        });
        draftStore.consume(draftKey, sent);
      }
    } catch (e) {
      pushToast({ text: `Send failed: ${(e as Error).message}`, level: 'error' });
    } finally {
      setSending(false);
    }
  }, [
    stopCooldownUntil,
    text,
    attachments,
    composerChips,
    draftKey,
    setText,
    mode,
    session,
    hostId,
    host,
    callHost,
    waitForHost,
    openRightTab,
    setTerminalDrawerOpen,
    upsertHostTerminal,
    refreshHostTerminals,
    selectSession,
    pushToast,
    onCreateDraft,
    effectiveDelivery,
    renameSession,
    exportSession,
  ]);

  // One send at a time per thread (see sendsInFlight). `sending` state is not enough: a second key press can come
  // before the re-render that would show it.
  const handleSend = useCallback(async () => {
    const key = draftKey;
    if (sendsInFlight.has(key)) return;
    sendsInFlight.add(key);
    try {
      await sendMessage();
    } finally {
      sendsInFlight.delete(key);
    }
  }, [draftKey, sendMessage]);

  const onKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
      // While an input method is composing (Hindi, Japanese, ...), Enter confirms the
      // composition. It must not send the message or pick an autocomplete entry.
      if (e.nativeEvent.isComposing || e.keyCode === 229) return;

      // Autocomplete navigation
      if (acKind && acCount > 0) {
        if (e.key === 'ArrowDown') {
          e.preventDefault();
          acNavigatedRef.current = true;
          setAcIndex((i) => (i + 1) % acCount);
          return;
        }
        if (e.key === 'ArrowUp') {
          e.preventDefault();
          acNavigatedRef.current = true;
          setAcIndex((i) => (i - 1 + acCount) % acCount);
          return;
        }
        // Enter leaves a full command or skill name as it was typed (and sends it), and does not swap the text
        // for an entry found only through its description. Tab, or an entry picked with the arrows, completes.
        const ranked = acKind === 'slash' ? slashMatches : acKind === 'skill' ? skillMatches : null;
        if (e.key === 'Enter' && ranked && !acNavigatedRef.current && !completionAcceptsOnEnter(ranked, acIndex, acQuery)) {
          setAcKind(null);
        } else if (e.key === 'Tab' || e.key === 'Enter') {
          e.preventDefault();
          acceptAutocomplete(acIndex);
          return;
        }
        if (e.key === 'Escape') {
          e.preventDefault();
          setAcKind(null);
          return;
        }
      }

      // Alt+Up pulls last queued follow-up back into composer
      if (e.altKey && e.key === 'ArrowUp' && queuedItems.length > 0 && !text.trim()) {
        e.preventDefault();
        const last = queuedItems[queuedItems.length - 1];
        void handleQueueAction(last.id, 'remove', last.text || '');
        return;
      }

      // Ctrl+Shift+Enter allows the pending request, whatever is in the box.
      if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.key === 'Enter' && approveFirstPending()) {
        e.preventDefault();
        return;
      }

      // Send shortcut
      const isModEnter = (e.ctrlKey || e.metaKey) && e.key === 'Enter';
      const isPlainEnter = e.key === 'Enter' && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey;
      if (settings.sendShortcut === 'enter') {
        if (isPlainEnter || isModEnter) {
          e.preventDefault();
          void handleSend();
        }
      } else if (isModEnter) {
        e.preventDefault();
        void handleSend();
      }
    },
    [
      acKind,
      acCount,
      acIndex,
      acQuery,
      slashMatches,
      skillMatches,
      acceptAutocomplete,
      queuedItems,
      text,
      handleQueueAction,
      settings.sendShortcut,
      handleSend,
      approveFirstPending,
    ],
  );

  // Model & agent info for picker button (locked to currentAgentId in active thread mode)
  const currentModelId =
    mode === 'thread'
      ? session?.model || detail?.models?.currentModelId || ''
      : draftConfig?.model || '';
  const activePickerAgent =
    mode === 'thread'
      ? currentAgentId || agents[0]?.id || ''
      : pickerAgent || currentAgentId || agents[0]?.id || '';

  const currentCatalog =
    hostId && currentAgentId
      ? providerCatalogs[providerCatalogKey(hostId, currentAgentId)]
      : undefined;
  const activeCatalog =
    hostId && activePickerAgent
      ? providerCatalogs[providerCatalogKey(hostId, activePickerAgent)]
      : undefined;

  // Preload dynamic provider catalog for BOTH currentAgentId and activePickerAgent once connected
  useEffect(() => {
    if (!hostId || !currentAgentId || host?.state !== 'connected') return;
    void loadProviderModels(hostId, currentAgentId, false);
  }, [hostId, host?.state, currentAgentId, loadProviderModels]);

  useEffect(() => {
    if (!hostId || !activePickerAgent || activePickerAgent === currentAgentId || host?.state !== 'connected') return;
    void loadProviderModels(hostId, activePickerAgent, false);
  }, [hostId, host?.state, activePickerAgent, currentAgentId, loadProviderModels]);

  useEffect(() => {
    if (!modelPickerOpen || !hostId || !activePickerAgent || host?.state !== 'connected') return;
    let alive = true;
    const hasExisting = Boolean(providerCatalogs[providerCatalogKey(hostId, activePickerAgent)]?.models?.length);
    if (!hasExisting) setCatalogLoading(true);
    void loadProviderModels(hostId, activePickerAgent, false).finally(() => {
      if (alive) setCatalogLoading(false);
    });
    return () => {
      alive = false;
    };
  }, [modelPickerOpen, hostId, host?.state, activePickerAgent, loadProviderModels]); // eslint-disable-line react-hooks/exhaustive-deps

  const currentAgentObj = agents.find((a) => a.id === currentAgentId);

  const scopedPickerCustomModels = useMemo(
    () =>
      hostId && activePickerAgent
        ? settings.customModelsByScope?.[customModelsScopeKey(hostId, activePickerAgent)] ?? []
        : [],
    [hostId, activePickerAgent, settings.customModelsByScope],
  );

  const scopedCurrentCustomModels = useMemo(
    () =>
      hostId && currentAgentId
        ? settings.customModelsByScope?.[customModelsScopeKey(hostId, currentAgentId)] ?? []
        : [],
    [hostId, currentAgentId, settings.customModelsByScope],
  );

  const availableModels = useMemo(
    () =>
      mergeAvailableModels({
        mode,
        agentId: activePickerAgent,
        driver: agentDriver(host?.agents, activePickerAgent),
        sessionAgentId: currentAgentId,
        detailModels: detail?.models?.availableModels,
        catalog: activeCatalog,
        localCustomModels: scopedPickerCustomModels,
        currentModelId: activePickerAgent === currentAgentId ? currentModelId : '',
      }),
    [
      mode,
      activePickerAgent,
      currentAgentId,
      detail?.models?.availableModels,
      activeCatalog,
      scopedPickerCustomModels,
      currentModelId,
    ],
  );

  const filteredResult = useMemo(
    () => filterAndRankModels(availableModels, modelSearch, settings.favoriteModels, 80),
    [availableModels, modelSearch, settings.favoriteModels],
  );

  const currentModelLabel = useMemo(() => {
    if (mode === 'thread') {
      const matched =
        detail?.models?.availableModels?.find((m) => m.modelId === currentModelId)?.name ||
        currentCatalog?.models.find((m) => m.modelId === currentModelId)?.name ||
        currentCatalog?.customModels.find((c) => c.slug === currentModelId)?.name ||
        scopedCurrentCustomModels.find((c) => c.slug === currentModelId)?.name ||
        session?.modelName ||
        currentModelId;
      return matched || currentCatalog?.defaultModelId || 'Default model';
    }
    if (draftConfig?.model) {
      const matched =
        currentCatalog?.models.find((m) => m.modelId === draftConfig.model)?.name ||
        currentCatalog?.customModels.find((c) => c.slug === draftConfig.model)?.name ||
        scopedCurrentCustomModels.find((c) => c.slug === draftConfig.model)?.name;
      return matched && matched !== draftConfig.model ? `${matched}` : draftConfig.model;
    }
    if (currentCatalog?.defaultModelId) {
      const defName =
        currentCatalog.models.find((m) => m.modelId === currentCatalog.defaultModelId)?.name ||
        currentCatalog.defaultModelId;
      return `Default (${defName})`;
    }
    return 'Default model';
  }, [
    mode,
    currentModelId,
    detail?.models?.availableModels,
    currentCatalog,
    scopedCurrentCustomModels,
    session?.modelName,
    draftConfig?.model,
  ]);

  const effortOptions = useMemo(
    () =>
      resolveEffortOptions(
        activePickerAgent,
        mode === 'thread' && activePickerAgent === currentAgentId ? detail?.configOptions : undefined,
        activeCatalog?.reasoningEfforts,
      ),
    [activePickerAgent, mode, currentAgentId, detail?.configOptions, activeCatalog?.reasoningEfforts],
  );

  const currentEffort = useMemo(() => {
    if (mode === 'thread') {
      const optVal = detail?.configOptions?.find(
        (o) => o.id === 'thought_level' || o.id === 'thought',
      )?.currentValue;
      if (optVal !== undefined) return optVal;
      return session?.thought ?? '';
    }
    return draftConfig?.thought ?? 'medium';
  }, [mode, detail?.configOptions, session?.thought, draftConfig?.thought]);

  const availableModes = useMemo(
    () =>
      resolveAvailableModes({
        agentId: activePickerAgent,
        driver: agentDriver(host?.agents, activePickerAgent),
        detailModes:
          mode === 'thread' && activePickerAgent === currentAgentId
            ? detail?.modes?.availableModes
            : undefined,
        catalogModes: activeCatalog?.availableModes,
      }),
    [activePickerAgent, mode, currentAgentId, detail?.modes?.availableModes, activeCatalog?.availableModes, host?.agents],
  );

  const currentToolbarModes = useMemo(
    () =>
      resolveAvailableModes({
        agentId: currentAgentId,
        driver: agentDriver(host?.agents, currentAgentId),
        detailModes: mode === 'thread' ? detail?.modes?.availableModes : undefined,
        catalogModes: currentCatalog?.availableModes,
      }),
    [currentAgentId, mode, detail?.modes?.availableModes, currentCatalog?.availableModes, host?.agents],
  );

  const currentSkipPerms = mode === 'thread' ? Boolean(session?.skipPermissions) : Boolean(draftConfig?.skipPermissions);
  const rawModeId =
    mode === 'thread'
      ? detail?.modes?.currentModeId || session?.mode || ''
      : draftConfig?.mode || '';
  const activePermMode = coerceSupportedMode(rawModeId, currentSkipPerms, availableModes);
  const toolbarPermMode = coerceSupportedMode(rawModeId, currentSkipPerms, currentToolbarModes);

  const toggleFavoriteModel = (modelId: string) => {
    if (!modelId) return;
    const set = new Set(settings.favoriteModels);
    if (set.has(modelId)) set.delete(modelId);
    else set.add(modelId);
    updateSettings({ favoriteModels: Array.from(set) });
  };

  const selectModel = async (agentId: string, modelId: string, persistAsCustom = false) => {
    const exactSlug = modelId.trim();
    if (persistAsCustom && exactSlug && agentSupportsCustomModels(agentId, agentDriver(host?.agents, agentId))) {
      void saveCustomModelSlug(hostId, agentId, { slug: exactSlug, name: exactSlug });
    }
    if (mode === 'draft') {
      const nextModes = resolveAvailableModes({
        agentId,
        driver: agentDriver(host?.agents, agentId),
        catalogModes: providerCatalogs[providerCatalogKey(hostId, agentId)]?.availableModes,
      });
      const coerced = coerceSupportedMode(draftConfig?.mode, draftConfig?.skipPermissions, nextModes);
      onDraftChange?.({
        agent: agentId,
        model: exactSlug,
        mode: coerced.id,
        skipPermissions: coerced.skip,
      });
      setModelSearch('');
      setModelPickerOpen(false);
      return;
    }
    if (session && hostId && exactSlug) {
      try {
        await callHost(hostId, 'session.setModel', { id: session.id, model: exactSlug });
        setModelSearch('');
        setModelPickerOpen(false);
      } catch (e) {
        pushToast({ text: `Set model failed: ${(e as Error).message}`, level: 'error' });
      }
    }
  };

  const handleRefreshCatalog = async () => {
    if (!hostId || !activePickerAgent || catalogRefreshing) return;
    setCatalogRefreshing(true);
    try {
      await loadProviderModels(hostId, activePickerAgent, true);
    } finally {
      setCatalogRefreshing(false);
    }
  };

  const selectEffort = async (level: string) => {
    if (mode === 'draft') {
      onDraftChange?.({ thought: level });
      return;
    }
    if (session && hostId) {
      try {
        await callHost(hostId, 'session.setConfig', {
          id: session.id,
          configId: 'thought_level',
          value: level,
        });
      } catch (e) {
        pushToast({ text: `Set effort failed: ${(e as Error).message}`, level: 'error' });
      }
    }
  };

  const selectPermMode = async (m: ResolvedModeOption) => {
    setModelPickerOpen(false);
    if (mode === 'draft') {
      onDraftChange?.({ mode: m.id, skipPermissions: m.skip });
      return;
    }
    if (session && hostId) {
      try {
        await callHost(hostId, 'session.setMode', { id: session.id, mode: m.id });
      } catch (e) {
        pushToast({ text: `Set mode failed: ${(e as Error).message}`, level: 'error' });
      }
    }
  };

  return (
    <div
      className="w-full mx-auto px-4 pb-3 pt-1"
      style={{ maxWidth: settings.chatMaxWidth + 48 }}
      onDragOver={(e) => {
        e.preventDefault();
        setDragOver(true);
      }}
      onDragLeave={() => setDragOver(false)}
      onDrop={(e) => {
        e.preventDefault();
        setDragOver(false);
        if (e.dataTransfer.files?.length) void addFiles(e.dataTransfer.files);
      }}
    >
      {/* Composer-Docked Action Deck: Pending Permissions / Questions / Plans */}
      {pendingPerms.map((perm) => {
        const isQ = isQuestionPerm(perm);
        const isP = isPlanPerm(perm);
        const busy = permBusy === perm.reqId;

        if (isQ) {
          const questions = extractQuestions(perm);
          const selForReq = questionSelections[perm.reqId] ?? {};
          const customForReq = questionCustom[perm.reqId] ?? {};
          return (
            <div
              key={perm.reqId}
              data-testid="perm-question-card"
              className="mb-2 rounded-xl border border-[var(--accent)]/50 bg-[var(--bg-surface)] p-3 shadow-md"
            >
              <div className="flex items-center gap-2 text-xs font-semibold text-[var(--accent)] mb-2">
                <Sparkles className="w-3.5 h-3.5" />
                <span>Agent Question</span>
                {perm.title && <span className="text-[var(--text-secondary)] font-normal">· {perm.title}</span>}
              </div>
              <div className="space-y-3">
                {questions.map((q, qi) => {
                  const key = q.id || q.question || q.header || `q${qi}`;
                  const chosen = selForReq[key] ?? [];
                  return (
                    <div key={key} className="space-y-1.5">
                      <div className="text-xs font-medium text-[var(--text-primary)]">
                        {q.header && (
                          <span className="mr-1.5 rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[10px] font-mono text-[var(--accent)]">
                            {q.header}
                          </span>
                        )}
                        {q.question}
                      </div>
                      {q.options && q.options.length > 0 && (
                        <div className="flex flex-wrap gap-1.5">
                          {q.options.map((opt, oi) => {
                            const active = chosen.includes(opt.label);
                            return (
                              <button
                                key={opt.label}
                                type="button"
                                onClick={() => {
                                  setQuestionSelections((prev) => {
                                    const cur = prev[perm.reqId]?.[key] ?? [];
                                    const next = q.multiSelect
                                      ? cur.includes(opt.label)
                                        ? cur.filter((x) => x !== opt.label)
                                        : [...cur, opt.label]
                                      : [opt.label];
                                    return { ...prev, [perm.reqId]: { ...(prev[perm.reqId] ?? {}), [key]: next } };
                                  });
                                }}
                                className={`rounded-lg border px-2.5 py-1.5 text-left text-xs transition cursor-pointer ${
                                  active
                                    ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--text-primary)]'
                                    : 'border-[var(--border)] bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                                }`}
                              >
                                <span className="font-mono text-[10px] opacity-60 mr-1.5">{oi + 1}</span>
                                <span className="font-medium">{opt.label}</span>
                                {opt.description && (
                                  <span className="block text-[11px] text-[var(--text-muted)] mt-0.5">{opt.description}</span>
                                )}
                              </button>
                            );
                          })}
                        </div>
                      )}
                      <input
                        type="text"
                        value={customForReq[key] ?? ''}
                        onChange={(e) =>
                          setQuestionCustom((prev) => ({
                            ...prev,
                            [perm.reqId]: { ...(prev[perm.reqId] ?? {}), [key]: e.target.value },
                          }))
                        }
                        placeholder="Or type a custom answer..."
                        className="w-full rounded-lg border border-[var(--border)] bg-[var(--bg-base)] px-2.5 py-1.5 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
                      />
                    </div>
                  );
                })}
              </div>
              <div className="flex items-center justify-end gap-2 mt-3">
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => {
                    const rejectOpt = perm.options.find((o) => o.kind.startsWith('reject')) ?? perm.options[perm.options.length - 1];
                    if (rejectOpt) void respondPermission(perm, rejectOpt.optionId);
                  }}
                  className="rounded-lg border border-[var(--border)] px-3 py-1 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] cursor-pointer"
                >
                  Dismiss
                </button>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => {
                    const answers: Record<string, string> = {};
                    questions.forEach((q, qi) => {
                      const key = q.id || q.question || q.header || `q${qi}`;
                      const parts = [...(selForReq[key] ?? [])];
                      if (customForReq[key]?.trim()) parts.push(customForReq[key].trim());
                      if (parts.length > 0) {
                        const joined = parts.join(', ');
                        if (q.id) answers[q.id] = joined;
                        if (q.question) answers[q.question] = joined;
                        if (!q.id && !q.question) answers[key] = joined;
                      }
                    });
                    const allowOpt = perm.options.find((o) => o.kind.startsWith('allow')) ?? perm.options[0];
                    if (allowOpt) void respondPermission(perm, allowOpt.optionId, answers);
                  }}
                  className="rounded-lg bg-[var(--accent)] px-3 py-1 text-xs font-semibold text-[var(--accent-fg)] hover:opacity-90 cursor-pointer"
                >
                  Submit Answer
                </button>
              </div>
            </div>
          );
        }

        if (isP) {
          const planText =
            typeof (perm.input as { plan?: string } | undefined)?.plan === 'string'
              ? (perm.input as { plan: string }).plan
              : perm.reason || '';
          return (
            <div
              key={perm.reqId}
              data-testid="perm-plan-card"
              className="mb-2 rounded-xl border border-[var(--warning)]/50 bg-[var(--bg-surface)] p-3 shadow-md"
            >
              <div className="flex items-center gap-2 text-xs font-semibold text-[var(--warning)] mb-2">
                <ListChecks className="w-4 h-4" />
                <span>Plan Review Ready</span>
              </div>
              {planText && (
                <div className="max-h-52 overflow-y-auto rounded-lg border border-[var(--border)] bg-[var(--bg-base)] p-2.5 text-xs mb-2.5">
                  <MarkdownRenderer text={planText} citable={false} hostId={hostId} baseDir={cwd || undefined} />
                </div>
              )}
              <div className="flex items-center justify-end gap-2">
                {perm.options.map((opt) => {
                  const isReject = opt.kind.startsWith('reject');
                  return (
                    <button
                      key={opt.optionId}
                      type="button"
                      disabled={busy}
                      onClick={() => void respondPermission(perm, opt.optionId, undefined, isReject ? text.trim() : undefined)}
                      className={`rounded-lg px-3 py-1.5 text-xs font-semibold transition cursor-pointer ${
                        isReject
                          ? 'border border-[var(--border)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                          : 'bg-[var(--accent)] text-[var(--accent-fg)] hover:opacity-90'
                      }`}
                    >
                      {isReject && text.trim() ? 'Request changes with feedback' : opt.name}
                    </button>
                  );
                })}
              </div>
            </div>
          );
        }

        // Standard Tool Approval Card (with perm.reason + linked ToolCall command/diff preview)
        const linkedTool = perm.callId
          ? transcriptItems.find((it) => it.kind === 'tool' && it.tool?.callId === perm.callId)?.tool
          : undefined;
        const linkedCmd = extractLinkedToolCommand(linkedTool);
        const linkedDiffs = extractToolInlineDiffs(linkedTool);
        // Show the whole request, scrollable: a command must be readable to the end before it is allowed.
        const inputCommand =
          perm.input && typeof perm.input === 'object' && typeof (perm.input as { command?: unknown }).command === 'string'
            ? (perm.input as { command: string }).command
            : null;
        const inpPreview =
          typeof perm.input === 'string'
            ? perm.input
            : inputCommand
              ? `$ ${inputCommand}`
              : perm.input
                ? JSON.stringify(perm.input, null, 2)
                : linkedCmd
                  ? `$ ${linkedCmd}`
                  : '';

        return (
          <div
            key={perm.reqId}
            data-testid="perm-approval-card"
            className="mb-2 rounded-xl border border-[var(--warning)]/50 bg-[var(--bg-surface)] p-3 shadow-md"
          >
            <div className="flex items-center justify-between gap-2 mb-1.5">
              <div className="flex items-center gap-2 text-xs font-semibold text-[var(--warning)]">
                <ShieldAlert className="w-4 h-4 shrink-0" />
                <span>Approval Required · {perm.tool || perm.toolKind || 'Tool'}</span>
                {perm.subagent && (
                  <span className="rounded bg-[var(--bg-elevated)] px-1.5 py-0.5 text-[10px] text-[var(--text-muted)]">
                    subagent
                  </span>
                )}
              </div>
              <span className="text-[10px] text-[var(--text-muted)]">
                {displayChord('mod+shift+enter')} allows · to deny with a reason, type it below and press Decline
              </span>
            </div>
            {perm.title && <div className="text-xs text-[var(--text-primary)] mb-1">{perm.title}</div>}
            {perm.reason && perm.reason !== perm.title && (
              <div className="text-[11.5px] text-[var(--text-secondary)] mb-1">{perm.reason}</div>
            )}
            {perm.blockedPath && (
              <div className="text-[11px] font-mono text-[var(--text-muted)] mb-1">Path: {perm.blockedPath}</div>
            )}
            {inpPreview && (
              <pre
                data-testid="perm-input-preview"
                className="max-h-56 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-[var(--bg-base)] border border-[var(--border)] p-2 text-[11px] font-mono text-[var(--text-secondary)] mb-2"
              >
                {inpPreview}
              </pre>
            )}
            {!inpPreview && linkedDiffs.length > 0 && (
              <div className="max-h-32 overflow-auto rounded-lg bg-[var(--bg-base)] border border-[var(--border)] p-1.5 font-mono text-[11px] mb-2 space-y-1">
                {linkedDiffs.map((df, di) => (
                  <div key={di}>
                    {df.path && <div className="text-[10px] text-[var(--text-muted)] px-1">{df.path}</div>}
                    {df.oldStr &&
                      df.oldStr.split('\n').slice(0, 8).map((ln, li) => (
                        <div key={`d-${li}`} className="px-1.5 bg-[var(--diff-del-bg)] text-[var(--diff-del-fg)] whitespace-pre">
                          - {ln}
                        </div>
                      ))}
                    {df.newStr &&
                      df.newStr.split('\n').slice(0, 8).map((ln, li) => (
                        <div key={`a-${li}`} className="px-1.5 bg-[var(--diff-add-bg)] text-[var(--diff-add-fg)] whitespace-pre">
                          + {ln}
                        </div>
                      ))}
                  </div>
                ))}
              </div>
            )}
            <div className="flex flex-wrap items-center justify-end gap-1.5">
              {perm.options.map((opt) => {
                const isReject = opt.kind.startsWith('reject');
                const isAlways = opt.kind === 'allow_always';
                return (
                  <button
                    key={opt.optionId}
                    type="button"
                    disabled={busy}
                    onClick={() => void respondPermission(perm, opt.optionId, undefined, isReject ? text.trim() : undefined)}
                    className={`rounded-lg px-3 py-1 text-xs font-medium transition cursor-pointer ${
                      isReject
                        ? 'border border-[var(--danger)]/40 text-[var(--danger)] hover:bg-[var(--danger)]/10'
                        : isAlways
                          ? 'border border-[var(--accent)]/50 bg-[var(--accent-soft)] text-[var(--accent)] hover:opacity-90'
                          : 'bg-[var(--success)] text-[#07150d] font-semibold hover:opacity-90'
                    }`}
                  >
                    {isReject && text.trim() ? 'Deny with feedback' : opt.name}
                  </button>
                );
              })}
              {(session?.agent === 'agy' || !session?.agent) &&
                (perm.toolKind === 'read' ||
                  perm.toolKind === 'search' ||
                  /^(read|view|list|glob|grep|search)/i.test(perm.tool || '')) &&
                !perm.options.some((o) => o.kind === 'allow_always') && (
                  <button
                    type="button"
                    data-testid="perm-always-allow-reads-btn"
                    disabled={busy}
                    onClick={() => {
                      const allowOpt =
                        perm.options.find((o) => o.kind.startsWith('allow')) ?? perm.options[0];
                      if (!allowOpt) return;
                      updateSettings({ agyAutoAllowReads: true });
                      void respondPermission(perm, allowOpt.optionId, undefined, undefined, {
                        autoAllowReads: true,
                      });
                      pushToast({
                        text: 'Enabled auto-allow for Antigravity read requests',
                        level: 'success',
                      });
                    }}
                    className="rounded-lg border border-[var(--accent)]/50 bg-[var(--accent-soft)] px-3 py-1 text-xs font-medium text-[var(--accent)] hover:opacity-90 cursor-pointer"
                  >
                    Always allow reads
                  </button>
                )}
            </div>
          </div>
        );
      })}

      {/* Queued Follow-ups Bar */}
      {queuedItems.length > 0 && (
        <div
          data-testid="queued-followups"
          className="mb-2 rounded-xl border border-[var(--border)] bg-[var(--bg-surface)] px-3 py-2 space-y-1.5"
        >
          <div className="flex items-center justify-between text-[11px] text-[var(--text-muted)]">
            <span className="font-medium text-[var(--text-secondary)]">
              Queued follow-ups ({queuedItems.length})
            </span>
            <span>Alt+↑ to edit latest</span>
          </div>
          {queuedItems.map((q) => (
            <div
              key={q.id}
              className="flex items-center justify-between gap-2 rounded-lg bg-[var(--bg-elevated)] px-2.5 py-1.5 text-xs"
            >
              <span className="truncate text-[var(--text-primary)]">{q.text}</span>
              <div className="flex items-center gap-1 shrink-0">
                <button
                  type="button"
                  onClick={() => void handleQueueAction(q.id, 'send')}
                  title="Send now"
                  className="rounded px-1.5 py-0.5 text-[11px] text-[var(--accent)] hover:bg-[var(--accent-soft)] cursor-pointer"
                >
                  Steer
                </button>
                <button
                  type="button"
                  onClick={() => void handleQueueAction(q.id, 'remove', q.text || '')}
                  title="Pull back to edit"
                  className="rounded px-1.5 py-0.5 text-[11px] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] cursor-pointer"
                >
                  Edit
                </button>
                <button
                  type="button"
                  onClick={() => void handleQueueAction(q.id, 'remove')}
                  title="Cancel queued message"
                  className="rounded p-0.5 text-[var(--text-muted)] hover:text-[var(--danger)] cursor-pointer"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      {/* Main Composer Box */}
      <div
        className={`relative rounded-2xl border transition-colors bg-[var(--bg-surface)] shadow-sm ${
          dragOver
            ? 'border-[var(--accent)] ring-2 ring-[var(--accent)]/30'
            : isInlineShell
              ? 'border-[var(--warning)]/60'
              : 'border-[var(--border-strong)] focus-within:border-[var(--accent)]'
        }`}
      >
        {/* Autocomplete Popover */}
        {acKind && acCount > 0 && (
          <div className="absolute bottom-full left-2 right-2 mb-1.5 z-30 max-h-60 overflow-y-auto rounded-xl border border-[var(--border-strong)] bg-[var(--bg-elevated)] p-1 shadow-xl">
            <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--text-muted)]">
              {acKind === 'file' ? 'Mention file (@)' : acKind === 'slash' ? 'Commands (/)' : 'Skills ($)'}
            </div>
            {acKind === 'file' &&
              fileMatches.map((m, i) => (
                <button
                  key={m.path}
                  type="button"
                  onMouseDown={(e) => {
                    e.preventDefault();
                    acceptAutocomplete(i);
                  }}
                  className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs cursor-pointer ${
                    i === acIndex ? 'bg-[var(--accent-soft)] text-[var(--text-primary)]' : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                  }`}
                >
                  <FileCode2 className="w-3.5 h-3.5 shrink-0 text-[var(--accent)]" />
                  <span className="font-mono truncate">{m.path}</span>
                </button>
              ))}
            {acKind === 'slash' &&
              slashMatches.map((c, i) => (
                <button
                  key={c.name}
                  type="button"
                  data-testid={`slash-item-${c.name}`}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    acceptAutocomplete(i);
                  }}
                  className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs cursor-pointer ${
                    i === acIndex ? 'bg-[var(--accent-soft)] text-[var(--text-primary)]' : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                  }`}
                >
                  <span className="font-mono font-medium text-[var(--accent)]">/{c.name}</span>
                  <span className="truncate text-[11px] text-[var(--text-muted)]">{c.description}</span>
                </button>
              ))}
            {acKind === 'skill' &&
              skillMatches.map((s, i) => (
                <button
                  key={s.path}
                  type="button"
                  onMouseDown={(e) => {
                    e.preventDefault();
                    acceptAutocomplete(i);
                  }}
                  className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-left text-xs cursor-pointer ${
                    i === acIndex ? 'bg-[var(--accent-soft)] text-[var(--text-primary)]' : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                  }`}
                >
                  <span className="font-medium text-[var(--accent)]">${s.name}</span>
                  <span className="truncate text-[11px] text-[var(--text-muted)]">{s.description || s.scope}</span>
                </button>
              ))}
          </div>
        )}

        {/* Inline !command indicator */}
        {isInlineShell && (
          <div className="flex items-center gap-1.5 px-3 pt-2 text-[11px] text-[var(--warning)]">
            <Terminal className="w-3.5 h-3.5" />
            <span>Inline shell mode: runs directly in <code className="font-mono">{cwd}</code></span>
          </div>
        )}

        {/* Context Chips + Attachments Strip */}
        {(composerChips.length > 0 || attachments.length > 0) && (
          <div className="flex flex-wrap items-center gap-1.5 px-3 pt-2.5">
            {composerChips.map((chip) => (
              <span
                key={chip.id}
                data-testid="composer-context-chip"
                onContextMenu={(e) =>
                  openContextMenu(
                    e,
                    chipMenu({
                      label: chip.label,
                      content: chip.content,
                      copied: (what) => pushToast({ text: `${what} copied`, level: 'info' }),
                      remove: () => removeComposerChip(chip.id),
                      // The quote becomes part of what is typed, where it can be cut down or reworded.
                      insertAsText: () => {
                        setText(`${text}${text && !text.endsWith('\n') ? '\n\n' : ''}${chip.content}\n\n`);
                        removeComposerChip(chip.id);
                        textareaRef.current?.focus();
                      },
                    }),
                  )
                }
                className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--accent)]/40 bg-[var(--accent-soft)] px-2 py-0.5 text-[11px] text-[var(--text-primary)] max-w-xs"
              >
                <FileText className="w-3 h-3 shrink-0 text-[var(--accent)]" />
                <span className="truncate">{chip.label}</span>
                <button
                  type="button"
                  onClick={() => removeComposerChip(chip.id)}
                  className="text-[var(--text-muted)] hover:text-[var(--text-primary)] cursor-pointer"
                >
                  <X className="w-3 h-3" />
                </button>
              </span>
            ))}
            {attachments.map((att) => (
              <span
                key={att.id}
                data-testid="composer-attachment-chip"
                onContextMenu={(e) =>
                  openContextMenu(
                    e,
                    chipMenu({
                      label: att.name,
                      copied: (what) => pushToast({ text: `${what} copied`, level: 'info' }),
                      remove: () => setAttachments((prev) => prev.filter((x) => x.id !== att.id)),
                    }),
                  )
                }
                className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--border)] bg-[var(--bg-elevated)] px-2 py-0.5 text-[11px] text-[var(--text-primary)] max-w-xs"
              >
                {att.previewUrl ? (
                  <img src={att.previewUrl} alt={att.name} className="w-4 h-4 rounded object-cover" />
                ) : att.type === 'image' ? (
                  <ImageIcon className="w-3 h-3 text-[var(--accent)]" />
                ) : (
                  <Paperclip className="w-3 h-3 text-[var(--text-muted)]" />
                )}
                <span className="truncate">{att.name}</span>
                <button
                  type="button"
                  onClick={() => setAttachments((prev) => prev.filter((x) => x.id !== att.id))}
                  className="text-[var(--text-muted)] hover:text-[var(--danger)] cursor-pointer"
                >
                  <X className="w-3 h-3" />
                </button>
              </span>
            ))}
          </div>
        )}

        {held && (
          <div
            data-testid="held-send"
            role="status"
            className="mb-1.5 flex items-center gap-2 rounded-lg border border-[var(--warning)]/40 bg-[var(--warning)]/10 px-2.5 py-1.5 text-xs text-[var(--text-primary)]"
          >
            <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-[var(--warning)]" />
            <span className="min-w-0 flex-1">
              No connection to {held.hostName} right now. Your message is held and will be sent as soon as it is back.
            </span>
            <button
              type="button"
              data-testid="held-send-cancel"
              onClick={held.cancel}
              className="shrink-0 cursor-pointer rounded-md border border-[var(--border)] px-2 py-0.5 text-[11px] hover:bg-[var(--bg-hover)]"
            >
              Don't send
            </button>
          </div>
        )}

        {/* Textarea */}
        <textarea
          ref={textareaRef}
          data-testid="composer-textarea"
          value={text}
          onChange={(e) => {
            const v = e.target.value;
            setText(v);
            updateAutocomplete(v, e.target.selectionStart ?? v.length);
          }}
          onKeyDown={onKeyDown}
          onPaste={onPaste}
          spellCheck
          rows={1}
          placeholder={
            mode === 'draft'
              ? 'Describe a task... (@ files, / commands, $ skills)'
              : isBusy
                ? `Type a follow-up (${effectiveDelivery === 'steer' ? 'Steer immediately' : 'Queue for next turn'}${ctrlFlips ? ' · hold Ctrl to flip' : ''})...`
                : 'Message agent... (@ files, / commands, $ skills, !shell)'
          }
          className="w-full resize-none bg-transparent px-3.5 pt-3 pb-2 text-[13.5px] leading-relaxed text-[var(--text-primary)] placeholder:text-[var(--text-muted)] outline-none"
        />

        {/* Bottom Toolbar */}
        <div className="flex flex-wrap items-center justify-between gap-2 px-2.5 pb-2 pt-0.5">
          <div className="flex items-center gap-1.5 flex-wrap min-w-0">
            {/* Model & Provider Picker */}
            <div className="relative" ref={modelPickerRef}>
              <button
                type="button"
                data-testid="model-picker-btn"
                onClick={() => {
                  setPickerAgent(currentAgentId);
                  setModelPickerOpen((v) => !v);
                }}
                className="flex items-center gap-1.5 rounded-lg border border-[var(--border)] bg-[var(--bg-elevated)] px-2 py-1 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
              >
                <Cpu className="w-3.5 h-3.5 text-[var(--accent)]" />
                <span className="font-medium text-[var(--text-primary)]">{currentAgentObj?.name || currentAgentId || 'Agent'}</span>
                <span className="text-[var(--text-muted)]">·</span>
                <span className="max-w-[180px] truncate">{currentModelLabel}</span>
                <ChevronDown className="w-3 h-3 opacity-60" />
              </button>

              {modelPickerOpen && (
                <div className="absolute bottom-full left-0 mb-2 z-40 w-[min(490px,calc(100vw-32px))] max-h-[min(480px,74vh)] overflow-y-auto rounded-xl border border-[var(--border-strong)] bg-[var(--bg-surface)] shadow-2xl">
                  <div className="grid grid-cols-[136px_1fr] min-h-[290px]">
                    {/* Provider Rail */}
                    <div className="border-r border-[var(--border)] bg-[var(--bg-sidebar)] p-2 space-y-1">
                      <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--text-muted)]">
                        Providers
                      </div>
                      {agents.map((ag) => (
                        <button
                          key={ag.id}
                          type="button"
                          data-testid={`model-picker-agent-${ag.id}`}
                          disabled={mode === 'thread' && ag.id !== currentAgentId}
                          onClick={() => {
                            setPickerAgent(ag.id);
                            void loadProviderModels(hostId, ag.id, false);
                            if (mode === 'draft') {
                              const nextModes = resolveAvailableModes({
                                agentId: ag.id,
                                driver: agentDriver(host?.agents, ag.id),
                                catalogModes: providerCatalogs[providerCatalogKey(hostId, ag.id)]?.availableModes,
                              });
                              const coerced = coerceSupportedMode(
                                draftConfig?.mode,
                                draftConfig?.skipPermissions,
                                nextModes,
                              );
                              onDraftChange?.({
                                agent: ag.id,
                                model: '',
                                mode: coerced.id,
                                skipPermissions: coerced.skip,
                              });
                            }
                          }}
                          className={`flex w-full items-center justify-between gap-1.5 rounded-lg px-2 py-1.5 text-left text-xs transition cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed ${
                            activePickerAgent === ag.id
                              ? 'bg-[var(--accent-soft)] text-[var(--text-primary)] font-medium'
                              : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                          }`}
                        >
                          <span className="truncate" title={ag.name}>
                            {ag.driver === 'claude' && ag.account ? `Claude · ${ag.account}` : ag.name}
                          </span>
                          <span
                            className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                              ag.available ? 'bg-[var(--success)]' : 'bg-[var(--text-muted)]'
                            }`}
                          />
                        </button>
                      ))}
                      <button
                        type="button"
                        onClick={() => {
                          setModelPickerOpen(false);
                          openSettingsTab('providers');
                        }}
                        className="w-full mt-2 rounded-lg border border-dashed border-[var(--border)] px-2 py-1 text-[11px] text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:border-[var(--border-strong)] cursor-pointer"
                      >
                        + Manage ACP
                      </button>
                    </div>

                    {/* Models + Effort + Permissions */}
                    <div className="flex flex-col p-2.5 gap-2 min-w-0">
                      <div className="flex items-center gap-1.5">
                        <input
                          type="text"
                          data-testid="model-search-input"
                          value={modelSearch}
                          onChange={(e) => setModelSearch(e.target.value)}
                          onKeyDown={(e) => {
                            if (e.key === 'Enter') {
                              e.preventDefault();
                              if (filteredResult.exactMatch) {
                                void selectModel(activePickerAgent, modelSearch.trim());
                              } else if (filteredResult.customCandidateSlug) {
                                void selectModel(activePickerAgent, filteredResult.customCandidateSlug, true);
                              } else if (filteredResult.visible[0]) {
                                void selectModel(activePickerAgent, filteredResult.visible[0].modelId);
                              }
                            }
                          }}
                          placeholder={
                            agentSupportsCustomModels(activePickerAgent, agentDriver(host?.agents, activePickerAgent))
                              ? 'Search or enter OpenRouter slug (e.g. google/gemini-3-flash-preview)...'
                              : `Search ${activePickerAgent || 'provider'} models...`
                          }
                          className="flex-1 min-w-0 rounded-lg border border-[var(--border)] bg-[var(--bg-base)] px-2.5 py-1 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
                        />
                        <button
                          type="button"
                          data-testid="model-picker-refresh-btn"
                          onClick={() => void handleRefreshCatalog()}
                          title="Refresh live model catalog"
                          className="rounded-lg border border-[var(--border)] bg-[var(--bg-base)] p-1.5 text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-hover)] cursor-pointer shrink-0"
                        >
                          <RefreshCw className={`w-3 h-3 ${catalogRefreshing ? 'animate-spin' : ''}`} />
                        </button>
                      </div>

                      {/* Arbitrary Custom OpenRouter / Provider Slug Quick Entry */}
                      {filteredResult.customCandidateSlug && (
                        <div className="flex items-center justify-between gap-1.5 rounded-lg border border-[var(--accent)]/50 bg-[var(--accent-soft)]/70 px-2 py-1.5 text-xs">
                          <button
                            type="button"
                            data-testid="use-custom-model-btn"
                            onClick={() =>
                              void selectModel(activePickerAgent, filteredResult.customCandidateSlug!, true)
                            }
                            className="flex items-center gap-1.5 min-w-0 flex-1 text-left font-medium text-[var(--accent)] hover:underline cursor-pointer"
                          >
                            <Plus className="w-3.5 h-3.5 shrink-0" />
                            <span className="truncate">
                              Use custom model &ldquo;{filteredResult.customCandidateSlug}&rdquo;
                            </span>
                          </button>
                          {agentSupportsCustomModels(activePickerAgent, agentDriver(host?.agents, activePickerAgent)) && (
                            <button
                              type="button"
                              data-testid="save-custom-model-btn"
                              onClick={() =>
                                void saveCustomModelSlug(hostId, activePickerAgent, {
                                  slug: filteredResult.customCandidateSlug!,
                                  name: filteredResult.customCandidateSlug!,
                                })
                              }
                              className="rounded-md border border-[var(--accent)]/40 bg-[var(--bg-surface)] px-2 py-0.5 text-[10.5px] font-semibold text-[var(--accent)] hover:bg-[var(--bg-hover)] shrink-0 cursor-pointer"
                            >
                              Save
                            </button>
                          )}
                        </div>
                      )}

                      {activeCatalog?.authError && (
                        <div
                          data-testid="model-picker-auth-error"
                          className="rounded-lg border border-[var(--warning)]/40 bg-[var(--warning)]/10 px-2.5 py-1.5 text-[11px] text-[var(--text-secondary)] space-y-1"
                        >
                          <div className="text-[var(--warning)] font-medium">Authentication needed for {activePickerAgent}</div>
                          <div className="text-[10.5px] leading-snug">{activeCatalog.authError}</div>
                          <button
                            type="button"
                            onClick={() => {
                              setModelPickerOpen(false);
                              openSettingsTab('providers');
                            }}
                            className="text-[10.5px] font-medium text-[var(--accent)] hover:underline cursor-pointer"
                          >
                            Configure in Providers settings →
                          </button>
                        </div>
                      )}

                      <div className="max-h-44 overflow-y-auto space-y-0.5">
                        {catalogLoading && filteredResult.visible.filter((m) => m.modelId).length === 0 && (
                          <div className="px-2 py-2 text-[11px] text-[var(--text-muted)] text-center">
                            Loading {activePickerAgent} models…
                          </div>
                        )}
                        {filteredResult.visible.map((m) => {
                          const isFav = settings.favoriteModels.includes(m.modelId);
                          const isSel = m.modelId === currentModelId && activePickerAgent === currentAgentId;
                          const ctxLabel = formatContextWindow(m.contextWindow);
                          const provBadge = m.isCustom
                            ? 'Custom'
                            : m.provider === 'openrouter'
                              ? 'OpenRouter'
                              : m.provider === 'openai'
                                ? 'OpenAI'
                                : m.provider === 'gemini'
                                  ? 'Gemini API'
                                  : '';
                          return (
                            <div
                              key={m.modelId || 'default'}
                              className={`flex items-center justify-between gap-1 rounded-lg px-2 py-1.5 text-xs ${
                                isSel ? 'bg-[var(--accent-soft)] text-[var(--text-primary)]' : 'hover:bg-[var(--bg-hover)]'
                              }`}
                            >
                              <button
                                type="button"
                                onClick={() => void selectModel(activePickerAgent, m.modelId)}
                                className="flex-1 text-left min-w-0 cursor-pointer"
                              >
                                <div className="font-medium truncate flex items-center gap-1.5">
                                  {isSel && <Check className="w-3 h-3 text-[var(--accent)] shrink-0" />}
                                  <span className="truncate">{m.name}</span>
                                  {provBadge && (
                                    <span className="rounded bg-[var(--bg-elevated)] px-1 py-0.2 text-[9.5px] font-mono text-[var(--text-muted)] shrink-0">
                                      {provBadge}
                                    </span>
                                  )}
                                  {m.supportsReasoning && (
                                    <span title="Supports reasoning" className="shrink-0">
                                      <Brain className="w-2.5 h-2.5 text-[var(--accent)]" />
                                    </span>
                                  )}
                                  {ctxLabel && (
                                    <span className="font-mono text-[9.5px] text-[var(--text-muted)] shrink-0">
                                      {ctxLabel}
                                    </span>
                                  )}
                                </div>
                                {m.description && (
                                  <div className="text-[10px] text-[var(--text-muted)] truncate">{m.description}</div>
                                )}
                              </button>
                              {m.modelId && (
                                <div className="flex items-center gap-0.5 shrink-0">
                                  {m.isCustom && (
                                    <button
                                      type="button"
                                      onClick={() => void removeCustomModelSlug(hostId, activePickerAgent, m.modelId)}
                                      className="p-1 text-[var(--text-muted)] hover:text-[var(--danger)] cursor-pointer"
                                      title="Remove saved custom model"
                                    >
                                      <Trash2 className="w-3 h-3" />
                                    </button>
                                  )}
                                  <button
                                    type="button"
                                    onClick={() => toggleFavoriteModel(m.modelId)}
                                    className="p-1 text-[var(--text-muted)] hover:text-[var(--warning)] cursor-pointer"
                                    title="Favorite model"
                                  >
                                    <Star className={`w-3 h-3 ${isFav ? 'fill-[var(--warning)] text-[var(--warning)]' : ''}`} />
                                  </button>
                                </div>
                              )}
                            </div>
                          );
                        })}
                        {filteredResult.totalMatched > filteredResult.visible.length && (
                          <div className="px-2 py-1 text-[10px] text-[var(--text-muted)] text-center">
                            Showing {filteredResult.visible.length} of {filteredResult.totalMatched} models — refine search to filter
                          </div>
                        )}
                      </div>

                      {/* Effort Level */}
                      <div className="border-t border-[var(--border)] pt-2">
                        <div className="text-[10px] font-semibold uppercase tracking-wider text-[var(--text-muted)] mb-1">
                          Reasoning Effort
                        </div>
                        <div className="flex flex-wrap gap-1">
                          {effortOptions.map((lv) => (
                            <button
                              key={lv.id || 'default'}
                              type="button"
                              data-testid={`effort-btn-${lv.id || 'default'}`}
                              onClick={() => void selectEffort(lv.id)}
                              className={`flex-1 min-w-[54px] rounded-md px-1.5 py-1 text-[11px] font-medium cursor-pointer ${
                                currentEffort === lv.id
                                  ? 'bg-[var(--accent)] text-[var(--accent-fg)]'
                                  : 'bg-[var(--bg-elevated)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                              }`}
                            >
                              {lv.label}
                            </button>
                          ))}
                        </div>
                      </div>

                      {/* Permission / Collaboration Mode */}
                      <div className="border-t border-[var(--border)] pt-2">
                        <div className="text-[10px] font-semibold uppercase tracking-wider text-[var(--text-muted)] mb-1">
                          Mode &amp; Permissions
                        </div>
                        <div className="space-y-1 max-h-36 overflow-y-auto">
                          {availableModes.map((pm) => {
                            const active = activePermMode.id === pm.id;
                            return (
                              <button
                                key={pm.id}
                                type="button"
                                data-testid={`mode-btn-${pm.id}`}
                                onClick={() => void selectPermMode(pm)}
                                className={`flex w-full items-center justify-between gap-2 rounded-md px-2 py-1 text-left text-[11px] cursor-pointer ${
                                  active
                                    ? 'bg-[var(--accent-soft)] text-[var(--text-primary)]'
                                    : 'text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                                }`}
                              >
                                <span className="font-medium shrink-0">{pm.name}</span>
                                <span className="text-[10px] text-[var(--text-muted)] truncate">{pm.desc}</span>
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    </div>
                  </div>
                </div>
              )}
            </div>

            {/* Approval Mode Badge */}
            <button
              type="button"
              data-testid="perm-mode-badge"
              aria-label="Change mode and permissions"
              onClick={() => {
                setPickerAgent(currentAgentId);
                setModelPickerOpen(true);
              }}
              title="Change mode & permissions"
              className="flex items-center gap-1 rounded-lg px-2 py-1 text-[11px] text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
            >
              {isFullAccessMode(toolbarPermMode.id) ? (
                <ShieldCheck className="w-3.5 h-3.5 text-[var(--warning)]" />
              ) : (
                <Shield className="w-3.5 h-3.5 text-[var(--success)]" />
              )}
              <span>{toolbarPermMode.name}</span>
            </button>

            {/* Attach File Button */}
            <button
              type="button"
              onClick={() => fileInputRef.current?.click()}
              title="Attach files or images"
              className="flex items-center gap-1 rounded-lg p-1.5 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)] cursor-pointer"
            >
              <Paperclip className="w-3.5 h-3.5" />
            </button>
            <input
              ref={fileInputRef}
              data-testid="composer-attach-input"
              type="file"
              multiple
              className="hidden"
              onChange={(e) => {
                if (e.target.files?.length) void addFiles(e.target.files);
                e.target.value = '';
              }}
            />

            {/* Live Steer/Queue toggle while busy */}
            {isBusy && (
              <button
                type="button"
                onClick={() => updateSettings({ followUp: toggledFollowUp(settings.followUp, host?.agents, session?.agent) })}
                title={ctrlFlips ? 'Toggle follow-up delivery (hold Ctrl to invert temporarily)' : 'Toggle follow-up delivery'}
                className={`flex items-center gap-1 rounded-lg border px-2 py-0.5 text-[11px] cursor-pointer ${
                  effectiveDelivery === 'steer'
                    ? 'border-[var(--warning)]/50 bg-[var(--warning)]/10 text-[var(--warning)]'
                    : 'border-[var(--border)] bg-[var(--bg-elevated)] text-[var(--text-secondary)]'
                }`}
              >
                {effectiveDelivery === 'steer' ? <Zap className="w-3 h-3" /> : <Layers className="w-3 h-3" />}
                <span>{effectiveDelivery === 'steer' ? 'Steer' : 'Queue'}</span>
              </button>
            )}
          </div>

          <div className="flex items-center gap-1.5 shrink-0 ml-auto">
            {isBusy && (
              <button
                type="button"
                data-testid="composer-stop-btn"
                onClick={() => void handleCancel()}
                title="Stop current turn"
                className="flex items-center gap-1 rounded-lg border border-[var(--danger)]/50 bg-[var(--danger)]/15 px-2.5 py-1 text-xs font-medium text-[var(--danger)] hover:bg-[var(--danger)]/25 cursor-pointer"
              >
                <Square className="w-3 h-3 fill-current" />
                <span>Stop</span>
              </button>
            )}
            <button
              type="button"
              data-testid="composer-send-btn"
              disabled={sending || Boolean(held) || (!text.trim() && attachments.length === 0 && composerChips.length === 0)}
              onClick={() => void handleSend()}
              title={settings.sendShortcut === 'enter' ? 'Send (Enter)' : `Send (${displayChord('mod+enter')})`}
              className="flex items-center gap-1 rounded-lg bg-[var(--accent)] px-2.5 py-1 text-xs font-semibold text-[var(--accent-fg)] hover:opacity-90 disabled:opacity-35 disabled:cursor-not-allowed cursor-pointer"
            >
              {isInlineShell ? <Play className="w-3.5 h-3.5" /> : <ArrowUp className="w-3.5 h-3.5" />}
              <span>{isInlineShell ? 'Run' : mode === 'draft' ? 'Start' : isBusy ? (effectiveDelivery === 'steer' ? 'Steer' : 'Queue') : 'Send'}</span>
            </button>
          </div>
        </div>
      </div>

      {/* Subtle shortcut footer */}
      <div className="mt-1 flex items-center justify-between px-1 text-[10.5px] text-[var(--text-muted)]">
        <span>
          <kbd className="font-mono">@</kbd> files · <kbd className="font-mono">/</kbd> commands · <kbd className="font-mono">$</kbd> skills · <kbd className="font-mono">!cmd</kbd> shell
        </span>
        <span className="flex items-center gap-1">
          <CornerDownLeft className="w-2.5 h-2.5" />
          {settings.sendShortcut === 'enter' ? 'Enter to send · Shift+Enter newline' : `${displayChord('mod+enter')} to send`}
        </span>
      </div>
    </div>
  );
};
