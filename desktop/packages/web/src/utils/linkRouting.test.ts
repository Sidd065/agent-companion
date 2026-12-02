import { describe, expect, it } from 'vitest';
import { routeLink } from './linkRouting.js';

const CWD = '/home/dev/project';

describe('routeLink', () => {
  it('sends web and mail addresses to the browser or mail client', () => {
    expect(routeLink('https://example.com/a?b=1#c')).toEqual({ kind: 'external', url: 'https://example.com/a?b=1#c' });
    expect(routeLink('http://localhost:3000')).toEqual({ kind: 'external', url: 'http://localhost:3000' });
    expect(routeLink('mailto:someone@example.com')).toEqual({ kind: 'external', url: 'mailto:someone@example.com' });
  });

  it('opens a relative path in the thread’s folder instead of navigating the window', () => {
    // This is the link that used to blank the whole app.
    expect(routeLink('docs/guide.md', CWD)).toEqual({
      kind: 'file',
      path: '/home/dev/project/docs/guide.md',
      dirPath: '/home/dev/project/docs',
      line: 0,
    });
    expect(routeLink('./src/../README.md', CWD)).toMatchObject({ kind: 'file', path: '/home/dev/project/README.md' });
    expect(routeLink('../other/notes.txt', CWD)).toMatchObject({ kind: 'file', path: '/home/dev/other/notes.txt' });
  });

  it('understands line references in every form agents write them', () => {
    expect(routeLink('src/app.ts#L42', CWD)).toMatchObject({ path: '/home/dev/project/src/app.ts', line: 42 });
    expect(routeLink('src/app.ts#L42-L60', CWD)).toMatchObject({ path: '/home/dev/project/src/app.ts', line: 42 });
    expect(routeLink('src/app.ts:42', CWD)).toMatchObject({ path: '/home/dev/project/src/app.ts', line: 42 });
    expect(routeLink('src/app.ts:42:7', CWD)).toMatchObject({ path: '/home/dev/project/src/app.ts', line: 42 });
    expect(routeLink('app.ts:42', CWD)).toMatchObject({ kind: 'file', path: '/home/dev/project/app.ts', line: 42 });
    expect(routeLink('/etc/hosts:3')).toMatchObject({ kind: 'file', path: '/etc/hosts', line: 3 });
    expect(routeLink('file:///home/dev/project/a%20b.md#L5')).toMatchObject({
      kind: 'file',
      path: '/home/dev/project/a b.md',
      dirPath: '/home/dev/project',
      line: 5,
    });
  });

  it('opens absolute paths without needing a folder', () => {
    expect(routeLink('/var/log/syslog')).toEqual({ kind: 'file', path: '/var/log/syslog', dirPath: '/var/log', line: 0 });
  });

  it('never follows a relative link it cannot place, or a scheme it does not know', () => {
    expect(routeLink('docs/guide.md')).toEqual({ kind: 'unresolved', href: 'docs/guide.md' });
    expect(routeLink('docs/guide.md', 'relative/base')).toMatchObject({ kind: 'unresolved' });
    expect(routeLink('~/notes.md', CWD)).toMatchObject({ kind: 'unresolved' });
    expect(routeLink('javascript:alert(1)', CWD)).toMatchObject({ kind: 'unresolved' });
    expect(routeLink('data:text/html,<h1>x</h1>', CWD)).toMatchObject({ kind: 'unresolved' });
    expect(routeLink('tel:5551234', CWD)).toMatchObject({ kind: 'unresolved' });
    expect(routeLink('vscode://file/x', CWD)).toMatchObject({ kind: 'unresolved' });
    expect(routeLink('', CWD)).toMatchObject({ kind: 'unresolved' });
    expect(routeLink(null, CWD)).toMatchObject({ kind: 'unresolved' });
  });

  it('treats #fragment links as jumps within the text', () => {
    expect(routeLink('#top', CWD)).toEqual({ kind: 'anchor', id: 'top' });
  });

  it('does not throw on a literal percent sign in a file name', () => {
    expect(routeLink('reports/100%.md', CWD)).toMatchObject({ kind: 'file', path: '/home/dev/project/reports/100%.md' });
  });
});
