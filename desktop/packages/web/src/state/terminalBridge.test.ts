import { describe, expect, it } from 'vitest';
import { hasTerminalPaste, queueTerminalPaste, takeTerminalPaste } from './terminalBridge.js';

describe('text on its way into a terminal', () => {
  it('is handed out once', () => {
    queueTerminalPaste('npm test');
    expect(hasTerminalPaste()).toBe(true);
    expect(takeTerminalPaste()).toBe('npm test');
    expect(hasTerminalPaste()).toBe(false);
    expect(takeTerminalPaste()).toBeNull();
  });

  it('is the last thing asked for, when two requests come before a terminal is there', () => {
    queueTerminalPaste('first');
    queueTerminalPaste('second');
    expect(takeTerminalPaste()).toBe('second');
    expect(takeTerminalPaste()).toBeNull();
  });

  it('is given up when no terminal took it in time: it must not land in one opened minutes later', () => {
    queueTerminalPaste('rm -rf build');
    const later = Date.now() + 11_000;
    expect(hasTerminalPaste(later)).toBe(false);
    expect(takeTerminalPaste(later)).toBeNull();
    // And it is gone for good, not waiting for a clock that reads earlier.
    expect(takeTerminalPaste()).toBeNull();
  });

  it('ignores a request for nothing', () => {
    queueTerminalPaste('');
    expect(hasTerminalPaste()).toBe(false);
    expect(takeTerminalPaste()).toBeNull();
  });
});
