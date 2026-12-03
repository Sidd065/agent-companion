import { afterEach, describe, expect, it, vi } from 'vitest';
import { copyEntry, menuLabels, openContextMenu, SEPARATOR, serializeMenu, tidyMenu, type MenuEntry } from './contextMenu.js';

const noop = () => {};

describe('a menu written with conditions', () => {
  it('leaves out what is not there, and the separators that would be left dangling', () => {
    const menu: MenuEntry[] = [
      false,
      SEPARATOR,
      { label: 'Open', run: noop },
      SEPARATOR,
      null,
      undefined,
      '',
      0,
      SEPARATOR,
      { label: 'Delete…', run: noop },
      SEPARATOR,
    ];
    expect(menuLabels(menu)).toEqual(['Open', '---', 'Delete…']);
  });

  it('drops a submenu with nothing in it, and tidies the ones that have something', () => {
    const menu: MenuEntry[] = [
      { label: 'Copy', submenu: [null, false] },
      { label: 'More', submenu: [SEPARATOR, { label: 'One', run: noop }, SEPARATOR] },
    ];
    expect(menuLabels(menu)).toEqual(['More > One']);
    expect(tidyMenu(menu)).toHaveLength(1);
  });

  it('is empty when nothing applies', () => {
    expect(tidyMenu([null, SEPARATOR, false, SEPARATOR])).toEqual([]);
    expect(serializeMenu([null, SEPARATOR]).items).toEqual([]);
  });

  it('shows what is switched on and what cannot be done right now', () => {
    expect(
      menuLabels([
        { label: 'Group by project', checked: true, run: noop },
        { label: 'Show hidden files', checked: false, run: noop },
        { label: 'Compact context', enabled: false, run: noop },
      ]),
    ).toEqual(['Group by project ✓', 'Show hidden files', 'Compact context (off)']);
  });
});

describe('what is sent to the main process', () => {
  it('is plain data, with an id for every entry that does something', () => {
    const a = vi.fn();
    const b = vi.fn();
    const { items, actions } = serializeMenu([
      { label: 'Rename', accelerator: 'F2', run: a },
      SEPARATOR,
      { label: 'Copy', submenu: [{ label: 'Title', run: b }, { label: 'Path', run: noop }] },
      { label: 'Wrap lines', checked: true, run: noop },
    ]);
    expect(items).toEqual([
      { id: '0', label: 'Rename', accelerator: 'F2' },
      { type: 'separator' },
      {
        id: '2',
        label: 'Copy',
        submenu: [
          { id: '2.0', label: 'Title' },
          { id: '2.1', label: 'Path' },
        ],
      },
      { id: '3', label: 'Wrap lines', type: 'checkbox', checked: true },
    ]);
    // Nothing that could not cross to another process.
    expect(JSON.parse(JSON.stringify(items))).toEqual(items);
    expect([...actions.keys()].sort()).toEqual(['0', '2.0', '2.1', '3']);
    void actions.get('0')!();
    void actions.get('2.0')!();
    expect(a).toHaveBeenCalledTimes(1);
    expect(b).toHaveBeenCalledTimes(1);
  });

  it('has nothing to run for an entry that is greyed out', () => {
    const run = vi.fn();
    const { items, actions } = serializeMenu([{ label: 'Rewind to here…', enabled: false, run }]);
    expect(items).toEqual([{ id: '0', label: 'Rewind to here…', enabled: false }]);
    expect(actions.size).toBe(0);
  });
});

describe('copy entries', () => {
  it('are left out when there is nothing to copy', () => {
    expect(copyEntry('Copy branch name', '')).toBeNull();
    expect(copyEntry('Copy branch name', undefined)).toBeNull();
    expect(copyEntry('Copy branch name', null)).toBeNull();
    expect(menuLabels([copyEntry('Copy path', '/srv/app'), copyEntry('Copy branch name', '')])).toEqual(['Copy path']);
  });
});

describe('opening a menu', () => {
  const click = () => ({ preventDefault: vi.fn(), stopPropagation: vi.fn(), clientX: 120.6, clientY: 48.2 });
  const g = globalThis as unknown as { window?: unknown };

  afterEach(() => {
    delete g.window;
  });

  it('leaves the click alone when the page is not inside the desktop app', () => {
    g.window = {};
    const e = click();
    expect(openContextMenu(e, [{ label: 'Open', run: noop }])).toBe(false);
    expect(e.preventDefault).not.toHaveBeenCalled();
  });

  it('leaves the click alone when there is nothing to offer', () => {
    const showContextMenu = vi.fn();
    g.window = { agentcDesktop: { showContextMenu } };
    const e = click();
    expect(openContextMenu(e, [null, SEPARATOR, copyEntry('Copy selection', '')])).toBe(false);
    expect(e.preventDefault).not.toHaveBeenCalled();
    expect(showContextMenu).not.toHaveBeenCalled();
  });

  it('shows the menu where the click was and runs what was chosen', async () => {
    const open = vi.fn();
    const remove = vi.fn();
    const showContextMenu = vi.fn(async () => '2');
    g.window = { agentcDesktop: { showContextMenu } };
    const e = click();
    expect(openContextMenu(e, [{ label: 'Open', run: open }, SEPARATOR, { label: 'Delete…', run: remove }])).toBe(true);
    expect(e.preventDefault).toHaveBeenCalled();
    expect(e.stopPropagation).toHaveBeenCalled();
    expect(showContextMenu).toHaveBeenCalledWith(
      [{ id: '0', label: 'Open' }, { type: 'separator' }, { id: '2', label: 'Delete…' }],
      { x: 121, y: 48 },
    );
    await vi.waitFor(() => expect(remove).toHaveBeenCalledTimes(1));
    expect(open).not.toHaveBeenCalled();
  });

  it('runs nothing when the menu is closed without a choice, or the answer names no entry', async () => {
    const open = vi.fn();
    // '1' is the entry that is greyed out.
    for (const answer of [null, '1', '7', '0.0', 'constructor']) {
      const showContextMenu = vi.fn(async () => answer);
      g.window = { agentcDesktop: { showContextMenu } };
      expect(openContextMenu(click(), [{ label: 'Open', run: open }, { label: 'Off', enabled: false, run: open }])).toBe(true);
      await Promise.resolve();
      await Promise.resolve();
    }
    expect(open).not.toHaveBeenCalled();
  });

  it('does not let a window that went away become an unhandled error', async () => {
    const showContextMenu = vi.fn(async () => {
      throw new Error('window closed');
    });
    g.window = { agentcDesktop: { showContextMenu } };
    expect(openContextMenu(click(), [{ label: 'Open', run: noop }])).toBe(true);
    await Promise.resolve();
    await Promise.resolve();
  });
});
