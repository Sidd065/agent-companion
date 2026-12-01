import { describe, expect, it } from 'vitest';
import { formatCountdown, parseAutoResumeSlashArgs } from '../components/chat/ClaudeLimitBanner.js';

describe('ClaudeLimitBanner helpers', () => {
  it('formats countdown cleanly across hours, minutes, and seconds', () => {
    expect(formatCountdown(0)).toBe('0s');
    expect(formatCountdown(45_000)).toBe('45s');
    expect(formatCountdown(125_000)).toBe('2m 5s');
    expect(formatCountdown(5 * 3600 * 1000 - 60_000)).toBe('4h 59m');
  });

  it('parses /auto-resume slash command arguments accurately', () => {
    expect(parseAutoResumeSlashArgs('', false).payload).toEqual({ enabled: true });
    expect(parseAutoResumeSlashArgs('', true).payload).toEqual({ enabled: false });
    expect(parseAutoResumeSlashArgs('on', false).payload).toEqual({ enabled: true });
    expect(parseAutoResumeSlashArgs('off', true).payload).toEqual({ enabled: false });
    expect(parseAutoResumeSlashArgs('cancel', true).payload).toEqual({ cancelPending: true });
    expect(parseAutoResumeSlashArgs('now', true).payload).toEqual({ resumeNow: true });
    expect(parseAutoResumeSlashArgs('schedule', false).payload).toEqual({ schedule: true });
    expect(parseAutoResumeSlashArgs('default', true).payload).toEqual({ prompt: '' });
    expect(parseAutoResumeSlashArgs('Finish running pytest', false).payload).toEqual({
      enabled: true,
      prompt: 'Finish running pytest',
    });
  });
});
