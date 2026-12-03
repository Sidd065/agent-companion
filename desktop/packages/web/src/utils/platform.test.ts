import { afterEach, describe, expect, it } from 'vitest';
import { clientPlatform, isMacPlatform, windowButtonsRoom } from './platform.js';

const g = globalThis as unknown as { window?: unknown };
afterEach(() => {
  delete g.window;
});

describe('which system the app runs on', () => {
  it('is what the desktop app says', () => {
    g.window = { agentcDesktop: { platform: 'darwin' } };
    expect(isMacPlatform()).toBe(true);
    expect(clientPlatform()).toBe('macos-desktop');
    g.window = { agentcDesktop: { platform: 'linux' } };
    expect(isMacPlatform()).toBe(false);
    expect(clientPlatform()).toBe('linux-desktop');
  });

  it('is "web" for the page opened in a browser', () => {
    g.window = {};
    expect(clientPlatform()).toBe('web');
  });
});

describe('room for the window buttons in the title bar', () => {
  it('on Linux: three buttons on the right', () => {
    expect(windowButtonsRoom(true, false, false)).toEqual({ paddingRight: '138px' });
  });

  it('on a Mac: the three coloured buttons on the left, and none of the Linux gap on the right', () => {
    expect(windowButtonsRoom(true, true, false)).toEqual({ paddingLeft: '82px', paddingRight: '12px' });
  });

  it('on a Mac in full screen the buttons are gone, and so is the room for them', () => {
    expect(windowButtonsRoom(true, true, true)).toEqual({ paddingRight: '12px' });
  });

  it('in a browser there are no window buttons', () => {
    expect(windowButtonsRoom(false, false, false)).toEqual({ paddingRight: '12px' });
    expect(windowButtonsRoom(false, true, false)).toEqual({ paddingRight: '12px' });
  });
});
