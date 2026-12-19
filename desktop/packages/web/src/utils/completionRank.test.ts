import { describe, expect, it } from 'vitest';
import { completionAcceptsOnEnter, rankCompletions } from './completionRank.js';

const commands = [
  { name: 'auto-resume', description: 'Toggle or schedule 5h limit auto-resume' },
  { name: 'low-priority', description: 'Hand off to Claude terminal & send /low-priority' },
  { name: 'export', description: 'Save this conversation as a Markdown file' },
  { name: 'diff', description: 'Open the Diff Review panel' },
  { name: 'files', description: 'Open the Files explorer panel' },
  { name: 'pr', description: 'Open Pull Requests & Issues panel' },
  { name: 'review', description: 'Review the changes on this branch' },
  { name: 'preview', description: 'Open the browser preview' },
];
const names = (q: string) => rankCompletions(commands, q).map((c) => c.name);

describe('rankCompletions', () => {
  it('puts the exact name first, then names starting with it, then names containing it, then description matches', () => {
    // "low-priority" contains "pr" and comes earlier in the list: it must not win over /pr itself.
    expect(names('pr')).toEqual(['pr', 'preview', 'low-priority']);
    expect(names('review')).toEqual(['review', 'preview', 'diff']);
    expect(names('PR')[0]).toBe('pr');
  });

  it('keeps the given order within a group and drops what does not match', () => {
    expect(names('')).toEqual(commands.map((c) => c.name));
    expect(names('open')).toEqual(['diff', 'files', 'pr', 'preview']);
    expect(names('zzz')).toEqual([]);
  });

  it('ranks skills the same way, with or without a description', () => {
    const skills = [{ name: 'deploy-docs' }, { name: 'docs', description: 'Write docs' }, { name: 'lint', description: 'Check the docs' }];
    expect(rankCompletions(skills, 'docs').map((s) => s.name)).toEqual(['docs', 'deploy-docs', 'lint']);
  });
});

describe('completionAcceptsOnEnter', () => {
  it('completes a name that was only partly typed', () => {
    expect(completionAcceptsOnEnter(rankCompletions(commands, 'ex'), 0, 'ex')).toBe(true);
    expect(completionAcceptsOnEnter(rankCompletions(commands, 'iorit'), 0, 'iorit')).toBe(true);
    // "/" alone: Enter takes the first command, as before.
    expect(completionAcceptsOnEnter(rankCompletions(commands, ''), 0, '')).toBe(true);
  });

  it('leaves a full command name as typed, so Enter sends it', () => {
    expect(completionAcceptsOnEnter(rankCompletions(commands, 'pr'), 0, 'pr')).toBe(false);
    expect(completionAcceptsOnEnter(rankCompletions(commands, 'diff'), 0, 'diff')).toBe(false);
  });

  it('does not swap the text for an entry found only through its description', () => {
    const ranked = rankCompletions(commands, 'panel');
    expect(ranked.map((c) => c.name)).toEqual(['diff', 'files', 'pr']);
    expect(completionAcceptsOnEnter(ranked, 0, 'panel')).toBe(false);
  });

  it('is false with nothing to complete', () => {
    expect(completionAcceptsOnEnter([], 0, 'x')).toBe(false);
  });
});
