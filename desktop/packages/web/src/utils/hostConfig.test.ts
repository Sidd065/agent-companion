import { describe, expect, it } from 'vitest';
import { hostSwitchState, notifyEventShown, notifyEventsAfterChange } from './hostConfig.js';

describe('hostSwitchState', () => {
  it('shows what the connected computers have, not what this app last set', () => {
    expect(hostSwitchState([{ claudeAutoResume: false }], 'claudeAutoResume', true)).toEqual({
      checked: false,
      mixed: false,
      unknown: false,
    });
    expect(hostSwitchState([{ claudeAutoResume: true }, { claudeAutoResume: true }], 'claudeAutoResume', false).checked).toBe(true);
  });

  it('says when the computers disagree', () => {
    expect(hostSwitchState([{ agyAutoAllowReads: true }, { agyAutoAllowReads: false }], 'agyAutoAllowReads', true)).toEqual({
      checked: false,
      mixed: true,
      unknown: false,
    });
  });

  it('falls back to what this app last set until a computer has said', () => {
    expect(hostSwitchState([], 'claudeAutoResume', true)).toEqual({ checked: true, mixed: false, unknown: true });
    expect(hostSwitchState([undefined, {}], 'claudeAutoResume', false)).toEqual({ checked: false, mixed: false, unknown: true });
    // One computer has said: that is what is shown.
    expect(hostSwitchState([undefined, { claudeAutoResume: true }], 'claudeAutoResume', false).checked).toBe(true);
  });
});

describe('notifyEventShown', () => {
  it("follows this app's own switch when no computer filters", () => {
    expect(notifyEventShown([], 'done', true)).toBe(true);
    expect(notifyEventShown([{ notifyEvents: null }], 'done', true)).toBe(true);
    expect(notifyEventShown([{ notifyEvents: null }], 'done', false)).toBe(false);
  });

  it('is off when a connected computer leaves the kind out', () => {
    expect(notifyEventShown([{ notifyEvents: ['input', 'done'] }], 'done', true)).toBe(true);
    expect(notifyEventShown([{ notifyEvents: ['input', 'done'] }], 'progress', true)).toBe(false);
    expect(notifyEventShown([{ notifyEvents: ['none'] }], 'input', true)).toBe(false);
    expect(notifyEventShown([{ notifyEvents: ['input'] }, { notifyEvents: null }], 'halted', true)).toBe(false);
  });
});

describe('notifyEventsAfterChange', () => {
  const kinds = [
    { event: 'input', localOn: true },
    { event: 'done', localOn: true },
    { event: 'halted', localOn: true },
    { event: 'progress', localOn: false },
  ];

  it('changes only the kind that was changed, as the boxes show the others', () => {
    // "done" was turned off on the computer (from the phone): turning on "progress" here leaves it off.
    expect(notifyEventsAfterChange([{ notifyEvents: ['input', 'halted'] }], kinds, 'progress', true)).toEqual([
      'input',
      'halted',
      'progress',
    ]);
    expect(notifyEventsAfterChange([{ notifyEvents: ['input', 'halted'] }], kinds, 'done', true)).toEqual([
      'input',
      'done',
      'halted',
    ]);
  });

  it("follows this app's own switches when no computer filters", () => {
    expect(notifyEventsAfterChange([{ notifyEvents: null }], kinds, 'halted', false)).toEqual(['input', 'done']);
    expect(notifyEventsAfterChange([], kinds, 'progress', true)).toEqual(['input', 'done', 'halted', 'progress']);
  });
});
