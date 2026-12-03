import type { ToolCall } from '@agentc/protocol';

/**
 * What a tool call printed, for reading.
 *
 * A thread keeps tool calls short in two places. The daemon cuts the middle out of anything large before it
 * sends it (the item is then marked `trunc`, and the whole item can be asked for). The thread itself shows only
 * the beginning of a long text. Both are fine for skimming and wrong when the user wants the output: so the row
 * says how much is hidden and offers the rest.
 */

/** How much of an output a tool row shows until the user asks for all of it. */
export const OUTPUT_PREVIEW_CHARS = 6000;
/** The same for the input of a tool call. */
export const INPUT_PREVIEW_CHARS = 4000;
/** Above this even "show all" stops: a page-freezing amount of text is better copied or opened as a file. */
export const OUTPUT_RENDER_LIMIT = 2_000_000;

export interface CommandResult {
  /** What the command printed, as text. */
  text: string;
  /** Its exit code, when the agent reported one. */
  exitCode: number | null;
}

/**
 * The result of a command as the text it printed. Agents report it as an object ({output, exit_code} or
 * {stdout, stderr}); shown as JSON its line breaks turn into "\n" and nobody can read it.
 */
export function commandResult(tool?: ToolCall | null): CommandResult | null {
  const out = tool?.output;
  if (!out || typeof out !== 'object' || Array.isArray(out)) return null;
  const o = out as Record<string, unknown>;
  let text: string | null = null;
  if (typeof o.output === 'string') {
    text = o.output;
  } else if (typeof o.stdout === 'string' || typeof o.stderr === 'string') {
    text = [o.stdout, o.stderr].filter((s): s is string => typeof s === 'string' && s !== '').join('\n');
  }
  if (text === null) return null;
  const code = typeof o.exit_code === 'number' ? o.exit_code : typeof o.exitCode === 'number' ? o.exitCode : null;
  return { text: text.replace(/\r\n/g, '\n'), exitCode: code };
}

export interface Preview {
  /** The text to put on screen. */
  shown: string;
  /** How many characters of the text are not on screen. */
  hidden: number;
}

/** The beginning of `text` (all of it when `all` is set or it is short enough). */
export function previewOf(text: string, limit: number, all: boolean): Preview {
  const cap = all ? OUTPUT_RENDER_LIMIT : limit;
  if (text.length <= cap) return { shown: text, hidden: 0 };
  return { shown: text.slice(0, cap), hidden: text.length - cap };
}

/** "6,000" */
export function formatCount(n: number): string {
  return n.toLocaleString('en-US');
}
