import { describe, expect, it } from 'vitest';
import { markdownToPlain } from './pointerContext.js';

describe('a reply as plain text', () => {
  it('reads as it does on screen, without the marks', () => {
    const md = [
      '## What I changed',
      '',
      'The **parser** now accepts `--strict`, see [the docs](https://example.com/docs "Docs").',
      '',
      '- [x] tests *pass*',
      '- ~~old flag~~ removed',
      '> a quoted line',
      '',
      '![a diagram](./diagram.png)',
    ].join('\n');
    expect(markdownToPlain(md)).toBe(
      [
        'What I changed',
        '',
        'The parser now accepts --strict, see the docs.',
        '',
        '• tests pass',
        '• old flag removed',
        'a quoted line',
        '',
        'a diagram',
      ].join('\n'),
    );
  });

  it('keeps code as it was written, marks and all', () => {
    const md = ['Run this:', '', '```bash', 'echo "**not bold**"  # a `comment`', '  ls -la *', '```', '', 'Then **stop**.'].join('\n');
    expect(markdownToPlain(md)).toBe(['Run this:', '', 'echo "**not bold**"  # a `comment`', '  ls -la *', '', 'Then stop.'].join('\n'));
  });

  it('leaves arithmetic and globs in ordinary text alone', () => {
    expect(markdownToPlain('2 * 3 * 4 = 24, and src/*.ts matches')).toBe('2 * 3 * 4 = 24, and src/*.ts matches');
  });

  it('closes up the gaps the marks leave behind', () => {
    expect(markdownToPlain('one\n\n\n\n\ntwo\r\n')).toBe('one\n\ntwo');
    expect(markdownToPlain('')).toBe('');
  });
});
