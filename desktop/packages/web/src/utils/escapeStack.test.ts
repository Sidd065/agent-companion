import { afterEach, describe, expect, it, vi } from 'vitest';
import { handleEscape, openEscapeCount, pushEscape } from './escapeStack.js';

const key = (k: string, target: unknown = null) => ({ key: k, target, preventDefault: vi.fn(), stopPropagation: vi.fn() });
const pops: Array<() => void> = [];
const open = (entry: Parameters<typeof pushEscape>[0]) => {
  const pop = pushEscape(entry);
  pops.push(pop);
  return pop;
};

afterEach(() => {
  while (pops.length) pops.pop()!();
  expect(openEscapeCount()).toBe(0);
});

describe('Escape', () => {
  it('does nothing when no window is open, and leaves the key to whoever else wants it', () => {
    const e = key('Escape');
    expect(handleEscape(e)).toBe(false);
    expect(e.preventDefault).not.toHaveBeenCalled();
    expect(e.stopPropagation).not.toHaveBeenCalled();
  });

  it('closes the window that was opened last, one press at a time', () => {
    const settings = vi.fn();
    const confirm = vi.fn();
    open({ close: settings });
    const pop = open({ close: confirm });
    const first = key('Escape');
    expect(handleEscape(first)).toBe(true);
    expect(confirm).toHaveBeenCalledTimes(1);
    expect(settings).not.toHaveBeenCalled();
    // Nothing behind it hears the same press.
    expect(first.stopPropagation).toHaveBeenCalled();
    expect(first.preventDefault).toHaveBeenCalled();
    pop();
    expect(handleEscape(key('Escape'))).toBe(true);
    expect(settings).toHaveBeenCalledTimes(1);
  });

  it('leaves a press inside the window to the window, when it says it handles those itself', () => {
    const close = vi.fn();
    const field = { id: 'a field in the window' };
    const el = { contains: (n: unknown) => n === field } as unknown as HTMLElement;
    open({ close, within: () => el });
    const inside = key('Escape', field);
    expect(handleEscape(inside)).toBe(false);
    expect(close).not.toHaveBeenCalled();
    expect(inside.stopPropagation).not.toHaveBeenCalled();
    // The focus is somewhere else (the button that opened it, the page): that is where Escape used to be lost.
    expect(handleEscape(key('Escape', { id: 'the sidebar' }))).toBe(true);
    expect(close).toHaveBeenCalledTimes(1);
  });

  it('is the only key it takes', () => {
    const close = vi.fn();
    open({ close });
    for (const k of ['Enter', 'Esc', 'e', ' ']) expect(handleEscape(key(k))).toBe(false);
    expect(close).not.toHaveBeenCalled();
  });

  it('a window that closed some other way is forgotten, wherever it was in the order', () => {
    const a = vi.fn();
    const b = vi.fn();
    const popA = open({ close: a });
    open({ close: b });
    popA();
    popA(); // twice does no harm
    expect(openEscapeCount()).toBe(1);
    handleEscape(key('Escape'));
    expect(b).toHaveBeenCalledTimes(1);
    expect(a).not.toHaveBeenCalled();
  });
});
