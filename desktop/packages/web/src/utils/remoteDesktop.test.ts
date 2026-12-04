import { describe, expect, it } from 'vitest';
import { KEY_COMBOS, encoderLabel, reconnectDelayMs, statsLabel, toRemotePoint, vncQualityLevel, wheelKind } from './remoteDesktop.js';

describe('the remote desktop', () => {
  it('scrolls smoothly for a touchpad and by clicks for a wheel that clicks', () => {
    // A touchpad: small movements in pixels, often in both directions.
    expect(wheelKind({ deltaX: 0, deltaY: 3.5, deltaMode: 0 })).toBe('smooth');
    expect(wheelKind({ deltaX: -12, deltaY: 40, deltaMode: 0 })).toBe('smooth');
    expect(wheelKind({ deltaX: 0, deltaY: 180, deltaMode: 0 })).toBe('smooth');
    // A wheel: one large step per click, or several.
    expect(wheelKind({ deltaX: 0, deltaY: 100, deltaMode: 0 })).toBe('steps');
    expect(wheelKind({ deltaX: 0, deltaY: -120, deltaMode: 0 })).toBe('steps');
    expect(wheelKind({ deltaX: 0, deltaY: 300, deltaMode: 0 })).toBe('steps');
    expect(wheelKind({ deltaX: 240, deltaY: 0, deltaMode: 0 })).toBe('steps');
    // Lines and pages are clicks whatever their size.
    expect(wheelKind({ deltaX: 0, deltaY: 3, deltaMode: 1 })).toBe('steps');
    expect(wheelKind({ deltaX: 0, deltaY: 1, deltaMode: 2 })).toBe('steps');
  });

  it('says how the picture is doing in a few words', () => {
    expect(statsLabel(null)).toBe('');
    expect(statsLabel({ fps: 29.6, kbps: 1432, rttMs: 42 })).toBe('30 fps · 1.4 Mbit/s · 42 ms');
    expect(statsLabel({ fps: 0, kbps: 0, rttMs: 38 })).toBe('38 ms');
    expect(statsLabel({ fps: 4, kbps: 310, rttMs: 0 })).toBe('4 fps · 310 kbit/s');
  });

  it('asks a VNC server for the picture in its own figures', () => {
    expect(['high', 'balanced', 'low', 'anything else'].map(vncQualityLevel)).toEqual([9, 7, 4, 7]);
    expect(encoderLabel('vnc')).toContain('VNC server');
  });

  it('waits longer between tries, up to eight seconds', () => {
    expect([0, 1, 2, 3, 4, 9].map(reconnectDelayMs)).toEqual([1000, 2000, 4000, 8000, 8000, 8000]);
  });

  it('finds the place on the remote screen under a point of a scaled view', () => {
    const canvas = { left: 100, top: 50, width: 640, height: 360 };
    const screen = { width: 1280, height: 720 };
    expect(toRemotePoint(100, 50, canvas, screen)).toEqual({ x: 0, y: 0 });
    expect(toRemotePoint(420, 230, canvas, screen)).toEqual({ x: 640, y: 360 });
    expect(toRemotePoint(2000, 2000, canvas, screen)).toEqual({ x: 1279, y: 719 });
  });

  it('has the key combinations this computer keeps for itself', () => {
    expect(KEY_COMBOS.map((k) => k.label)).toEqual(['Ctrl+Alt+Del', 'Super', 'Alt+Tab', 'Alt+F4', 'Esc', 'Print Screen', 'F11']);
    for (const k of KEY_COMBOS) expect(k.keys.length).toBeGreaterThan(0);
  });
});
