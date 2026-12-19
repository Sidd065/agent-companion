import { describe, expect, it } from 'vitest';
import { deletedAgo, deleteQuestion, goneIn, notePreview, trashSize } from './trash';

describe('deleteQuestion', () => {
  it('says where a deleted thread goes, and for how long, when its computer keeps it', () => {
    const q = deleteQuestion({ title: 'OCTAVE Development' }, { trash: true, host: 'desktop' });
    expect(q.message).toBe(
      '"OCTAVE Development" goes to Recently deleted on desktop. You can restore it from there for 30 days; after that it is deleted for good.',
    );
    expect(q.warnings).toEqual([]);
  });

  it('says it is for good when the computer does not keep deleted threads', () => {
    const q = deleteQuestion({ title: 'Old thread', note: 'x' }, { trash: false });
    expect(q.message).toBe('Permanently delete thread "Old thread"? This can\'t be undone.');
    expect(q.warnings).toEqual([{ text: 'It has notes, and they are deleted with it:', quote: 'x' }]);
  });

  it('points out the share links deleting ends, and who is looking now', () => {
    expect(deleteQuestion({ title: 't', shares: 1 }, { trash: true }).warnings).toEqual([
      { text: 'It is shared: deleting it ends its share link. Restoring it later does not bring the link back.' },
    ]);
    expect(deleteQuestion({ title: 't', shares: 2, viewers: 1 }, { trash: true }).warnings).toEqual([
      {
        text:
          'It is shared: deleting it ends its 2 share links, and the person looking at it now loses it. Restoring it later does not bring the links back.',
      },
    ]);
    expect(deleteQuestion({ title: 't', shares: 3, viewers: 2 }, { trash: false }).warnings[0].text).toBe(
      'It is shared: deleting it ends its 3 share links, and the 2 people looking at it now lose it.',
    );
  });

  it('shows the start of the notes, and that they are kept with it', () => {
    const q = deleteQuestion(
      { title: 't', shares: 1, note: '  check all cases where octave failed\nCode based trigger for tasks  ' },
      { trash: true },
    );
    expect(q.warnings).toHaveLength(2);
    expect(q.warnings[1]).toEqual({
      text: 'It has notes. They stay with it in Recently deleted:',
      quote: 'check all cases where octave failed\nCode based trigger for tasks',
    });
    expect(deleteQuestion({ title: 't', note: '   \n ' }, { trash: true }).warnings).toEqual([]);
  });
});

describe('notePreview', () => {
  it('keeps a short note as it is', () => {
    expect(notePreview('- [ ] one\n- [x] two')).toBe('- [ ] one\n- [x] two');
  });
  it('cuts a long one at a word, and after a few lines', () => {
    const long = 'word '.repeat(100);
    const p = notePreview(long, 40);
    expect(p.endsWith('…')).toBe(true);
    expect(p.length).toBeLessThanOrEqual(41);
    expect(p).not.toMatch(/wor…$/);
    expect(notePreview('1\n2\n3\n4\n5\n6\n7\n8', 240, 3)).toBe('1\n2\n3…');
  });
});

describe('times and sizes', () => {
  const now = Date.UTC(2026, 11, 19, 12);
  it('says when it was deleted', () => {
    expect(deletedAgo(now - 20_000, now)).toBe('just now');
    expect(deletedAgo(now - 5 * 60_000, now)).toBe('5 min ago');
    expect(deletedAgo(now - 3 * 3_600_000, now)).toBe('3 h ago');
    expect(deletedAgo(now - 30 * 3_600_000, now)).toBe('yesterday');
    expect(deletedAgo(now - 4 * 86_400_000, now)).toBe('4 days ago');
  });
  it('says when it goes for good', () => {
    expect(goneIn(now + 30 * 86_400_000 - 2_000, now)).toBe('in 30 days');
    expect(goneIn(now + 29 * 86_400_000 + 5_000, now)).toBe('in 29 days');
    expect(goneIn(now + 23.8 * 3_600_000, now)).toBe('in 1 day');
    expect(goneIn(now + 86_400_000 + 5_000, now)).toBe('in 1 day');
    expect(goneIn(now + 5 * 3_600_000 + 5_000, now)).toBe('in 5 hours');
    expect(goneIn(now + 60_000, now)).toBe('within the hour');
    expect(goneIn(now - 1, now)).toBe('soon');
  });
  it('says how big it is', () => {
    expect(trashSize(512)).toBe('512 B');
    expect(trashSize(12_345)).toBe('12 kB');
    expect(trashSize(3_400_000)).toBe('3.4 MB');
    expect(trashSize(0)).toBe('0 B');
  });
});
