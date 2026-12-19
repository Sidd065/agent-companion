/**
 * Settings that live on each computer (its `daemon.info` → `config`), shown in Settings → General for the
 * computers this app is connected to.
 */
export type HostConfig = Record<string, unknown> | undefined;

export interface HostSwitchState {
  /** What the box shows: on only when every connected computer that has said has it on. */
  checked: boolean;
  /** Connected computers disagree. */
  mixed: boolean;
  /** No connected computer has said yet: the box shows what this app last set. */
  unknown: boolean;
}

/** A yes/no setting of the connected computers (`configs`: one per connected computer, undefined until read). */
export function hostSwitchState(configs: HostConfig[], key: string, fallback: boolean): HostSwitchState {
  const values = configs.map((c) => c?.[key]).filter((v): v is boolean => typeof v === 'boolean');
  if (values.length === 0) return { checked: fallback, mixed: false, unknown: true };
  const on = values.filter(Boolean).length;
  return { checked: on === values.length, mixed: on > 0 && on < values.length, unknown: false };
}

/**
 * Whether a kind of notification ("input", "done", "halted", "progress") reaches this app: its own switch is on,
 * and no connected computer leaves it out. A computer without a list (null) sends every kind; "none" sends none.
 */
export function notifyEventShown(configs: HostConfig[], event: string, localOn: boolean): boolean {
  if (!localOn) return false;
  return configs.every((c) => {
    const list = c?.notifyEvents;
    return !Array.isArray(list) || list.includes(event);
  });
}

/**
 * The kinds to send to the connected computers when one box changes: every kind as its box shows it, with the
 * changed one as just set. (Built from this app's own switches alone, one change would also turn back on kinds a
 * computer has off — set from the phone, say — that the boxes show as off.)
 */
export function notifyEventsAfterChange(
  configs: HostConfig[],
  kinds: ReadonlyArray<{ event: string; localOn: boolean }>,
  changed: string,
  on: boolean,
): string[] {
  return kinds.filter((k) => (k.event === changed ? on : notifyEventShown(configs, k.event, k.localOn))).map((k) => k.event);
}
