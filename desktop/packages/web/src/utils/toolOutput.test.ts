import { describe, expect, it } from 'vitest';
import type { ToolCall } from '@agentc/protocol';
import { extractToolOutputText } from './diffParser.js';
import { commandResult, formatCount, OUTPUT_PREVIEW_CHARS, OUTPUT_RENDER_LIMIT, previewOf } from './toolOutput.js';

const tool = (output: unknown, extra: Partial<ToolCall> = {}): ToolCall => ({ callId: 'c1', name: 'Bash', kind: 'execute', output, ...extra }) as ToolCall;

describe('what a command printed', () => {
  it('is its text, with real line breaks, and its exit code', () => {
    const r = commandResult(tool({ output: 'total 2\r\nfile-a\nfile-b\n', exit_code: 0 }));
    expect(r).toEqual({ text: 'total 2\nfile-a\nfile-b\n', exitCode: 0 });
    expect(extractToolOutputText(tool({ output: 'line 1\nline 2', exit_code: 3 }))).toBe('line 1\nline 2');
  });

  it('joins standard output and standard error', () => {
    expect(commandResult(tool({ stdout: 'built', stderr: 'warning: unused' }))).toEqual({ text: 'built\nwarning: unused', exitCode: null });
    expect(commandResult(tool({ stdout: '', stderr: 'boom', exitCode: 2 }))).toEqual({ text: 'boom', exitCode: 2 });
  });

  it('is not guessed at for results that are not a command result', () => {
    expect(commandResult(tool({ filePath: '/a', numLines: 3 }))).toBeNull();
    expect(commandResult(tool('plain text'))).toBeNull();
    expect(commandResult(tool(null))).toBeNull();
    expect(commandResult(tool(['a']))).toBeNull();
    // Those are still shown as they were: structured results as JSON, text as text.
    expect(extractToolOutputText(tool({ filePath: '/a', numLines: 3 }))).toBe('{\n  "filePath": "/a",\n  "numLines": 3\n}');
    expect(extractToolOutputText(tool('plain text'))).toBe('plain text');
  });
});

describe('how much of a long text is on screen', () => {
  const long = 'x'.repeat(OUTPUT_PREVIEW_CHARS + 500);

  it('all of a short one', () => {
    expect(previewOf('short', OUTPUT_PREVIEW_CHARS, false)).toEqual({ shown: 'short', hidden: 0 });
  });

  it('the beginning of a long one, and how much is left', () => {
    const p = previewOf(long, OUTPUT_PREVIEW_CHARS, false);
    expect(p.shown.length).toBe(OUTPUT_PREVIEW_CHARS);
    expect(p.hidden).toBe(500);
  });

  it('all of it on request, up to what a page can take', () => {
    expect(previewOf(long, OUTPUT_PREVIEW_CHARS, true)).toEqual({ shown: long, hidden: 0 });
    const huge = 'y'.repeat(OUTPUT_RENDER_LIMIT + 10);
    const p = previewOf(huge, OUTPUT_PREVIEW_CHARS, true);
    expect(p.shown.length).toBe(OUTPUT_RENDER_LIMIT);
    expect(p.hidden).toBe(10);
  });

  it('counts are written with separators', () => {
    expect(formatCount(108894)).toBe('108,894');
  });
});
