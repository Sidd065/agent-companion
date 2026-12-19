export * from './generated.js';
import type {
  AgentProfile,
  AsideItem,
  DaemonInfo as GeneratedDaemonInfo,
  Device,
  Notification,
  Project,
  ProviderConfig,
  ScheduledTask,
  ScheduleRunRecord,
  SessionDetail,
  SessionSummary,
  TerminalInfo,
  TranscriptItem,
  TranscriptOp,
} from './generated.js';

export type BuiltinAgentId = 'claude' | 'agy' | 'codex';
export type AgentId = BuiltinAgentId | (string & {});
export type ReasoningEffortId = '' | 'low' | 'medium' | 'high' | 'xhigh' | 'max' | (string & {});

export interface ProvidersListResult {
  agents: AgentProfile[];
  configs: ProviderConfig[];
}

export interface HelloReply {
  v: number;
  protocolVersion?: number;
  capabilities?: string[];
  host: string;
  hostId: string;
  version: string;
  deviceId: string;
  deviceName: string;
  publicUrl?: string;
}

export interface DaemonInfo extends GeneratedDaemonInfo {
  defaultSkipPermissions?: boolean;
}

export interface PairedHostCredentials {
  id: string;
  name: string;
  url: string;
  localUrl?: string;
  hostKey: string;
  devicePriv: string;
  devicePub: string;
  deviceId?: string;
  fingerprint: string;
  pairedAt: number;
  isLocal?: boolean;
}

export type HostConnectionState =
  | 'disconnected'
  | 'connecting'
  | 'connected'
  | 'reconnecting'
  | 'unpaired'
  | 'error';

export interface ClaudeAuthInfo {
  loggedIn: boolean;
  authMethod?: string;
  apiProvider?: string;
  email?: string;
  orgName?: string;
  subscriptionType?: string;
  planTier?: string;
  loginExpiresAt?: string;
  oauthTokenConfigured: boolean;
  oauthTokenSource?: string;
  error?: string;
}

/**
 * One Claude Code login on a computer (`claude.accounts`). The default account keeps its login in Claude's
 * own folder; each other one in a folder of its own, and threads run as one of them (the thread's agent is
 * the account's id). Signed in from a terminal: `term.create {kind: "claude-login", account: id}`.
 */
export interface ClaudeAccount {
  id: string;
  name: string;
  dir: string;
  default: boolean;
  enabled: boolean;
  threads: number;
  auth?: ClaudeAuthInfo;
}

export interface ClaudeSetupTokenEvent {
  status: 'saved' | 'error' | 'exited' | 'running';
  termId?: string;
  configured?: boolean;
  auth?: ClaudeAuthInfo;
  message?: string;
}

export interface ClaudeSetupTokenResponse {
  ok?: boolean;
  configured?: boolean;
  auth?: ClaudeAuthInfo;
  term?: TerminalInfo;
  reused?: boolean;
  status?: string;
  activeTermId?: string;
  message?: string;
}

export interface ServerEventMap {
  'session.changed': SessionSummary;
  'session.removed': { id: string };
  'sessions.invalidate': { id?: string };
  /** What is in Recently deleted changed (capability "trash"): ask trash.list again. */
  'trash.changed': { id?: string };
  'session.snapshot': { id: string; session: SessionDetail; seq: number; items: TranscriptItem[] };
  'session.delta': { id: string; session: SessionDetail; seq: number; ops: TranscriptOp[] };
  'session.ops': { id: string; ops: TranscriptOp[] };
  'session.usage': { id: string; used: number; size: number };
  'session.config': { id: string; session: SessionDetail };
  'session.live': { id: string; live: unknown };
  'session.aside': { id: string; aside: AsideItem };
  'session.asides': { id: string; asides: AsideItem[] };
  'projects.changed': Project[];
  'providers.changed': AgentProfile[];
  'schedules.changed': { tasks: ScheduledTask[]; runs: ScheduleRunRecord[] };
  'terms.changed': TerminalInfo[];
  'devices.changed': Device[];
  'host.url': { url: string };
  'notify': Notification;
  /** agent: the account it is for (a daemon before 0.6.14 leaves it out: the default one). */
  'claude.rateLimit': { rateLimit: unknown; at: number; agent?: string };
  'claude.accounts': { accounts: ClaudeAccount[] };
  'claude.setupToken': ClaudeSetupTokenEvent;
}

export interface RpcRequestEnvelope {
  id: number;
  method: string;
  params?: unknown;
}

export interface RpcResponseEnvelope {
  id?: number;
  result?: unknown;
  error?: { message: string };
  event?: string;
  data?: unknown;
}
