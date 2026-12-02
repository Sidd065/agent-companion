import { describe, expect, it } from 'vitest';
import {
  buildContextMenuModel,
  isAppDocument,
  isExternalUrl,
  isSafeBlobId,
  pickDefaultSpellLanguage,
  sanitizeFileName,
  spellLanguageChoices,
} from './shell-policy.js';

const AVAILABLE = ['en', 'en-AU', 'en-CA', 'en-GB', 'en-GB-oxendict', 'en-US', 'fr', 'fr-FR', 'de', 'hi'];

describe('external links', () => {
  it('only web and mail addresses leave the app', () => {
    expect(isExternalUrl('https://example.com')).toBe(true);
    expect(isExternalUrl('http://127.0.0.1:3000/x')).toBe(true);
    expect(isExternalUrl('mailto:a@b.c')).toBe(true);
    expect(isExternalUrl('file:///etc/passwd')).toBe(false);
    expect(isExternalUrl('javascript:alert(1)')).toBe(false);
    expect(isExternalUrl('agentc://pair?x=1')).toBe(false);
    expect(isExternalUrl('docs/guide.md')).toBe(false);
    expect(isExternalUrl('')).toBe(false);
    expect(isExternalUrl(undefined)).toBe(false);
  });
});

describe('main-window navigation', () => {
  const app = 'file:///opt/Agent%20Companion/resources/web/index.html';
  it('allows the app to reload itself', () => {
    expect(isAppDocument(app, app)).toBe(true);
    expect(isAppDocument(app, `${app}#section`)).toBe(true);
    expect(isAppDocument(app, `${app}?x=1`)).toBe(true);
  });
  it('refuses to turn the app window into anything else', () => {
    // A relative link in an agent reply resolves next to index.html.
    expect(isAppDocument(app, 'file:///opt/Agent%20Companion/resources/web/docs/guide.md')).toBe(false);
    expect(isAppDocument(app, 'https://example.com/')).toBe(false);
    expect(isAppDocument(app, 'file:///home/user/dropped-image.png')).toBe(false);
    expect(isAppDocument(app, 'not a url')).toBe(false);
  });
  it('keeps working against the dev server', () => {
    expect(isAppDocument('http://localhost:5173/', 'http://localhost:5173/#x')).toBe(true);
    expect(isAppDocument('http://localhost:5173/', 'http://localhost:5174/')).toBe(false);
  });
});

describe('right-click menu', () => {
  const kinds = (m: ReturnType<typeof buildContextMenuModel>) =>
    m.map((e) => (e.kind === 'role' ? `role:${e.role}` : e.kind === 'suggestion' ? `fix:${e.word}` : e.kind));

  it('offers spelling fixes first on a misspelled word in a text box', () => {
    const m = buildContextMenuModel({
      isEditable: true,
      spellcheckEnabled: true,
      misspelledWord: 'Thiss',
      dictionarySuggestions: ['Hiss', 'This', 'Thins', 'a', 'b', 'c', 'd', 'e'],
      selectionText: 'Thiss',
      editFlags: { canUndo: true, canCut: true, canCopy: true, canPaste: true, canSelectAll: true },
    });
    expect(kinds(m)).toEqual([
      'fix:Hiss',
      'fix:This',
      'fix:Thins',
      'fix:a',
      'fix:b',
      'fix:c', // capped at six
      'addToDictionary',
      'separator',
      'role:undo',
      'role:redo',
      'separator',
      'role:cut',
      'role:copy',
      'role:paste',
      'role:selectAll',
      'separator',
      'spellingOptions',
    ]);
  });

  it('says so when the dictionary has no suggestion, and still lets the word be added', () => {
    const m = buildContextMenuModel({ isEditable: true, misspelledWord: 'agentc', dictionarySuggestions: [] });
    expect(kinds(m).slice(0, 2)).toEqual(['noSuggestions', 'addToDictionary']);
  });

  it('gives a text box the usual editing commands, greyed out when they do not apply', () => {
    const m = buildContextMenuModel({ isEditable: true, editFlags: { canPaste: true } });
    const copy = m.find((e) => e.kind === 'role' && e.role === 'copy');
    const paste = m.find((e) => e.kind === 'role' && e.role === 'paste');
    expect(copy).toMatchObject({ enabled: false });
    expect(paste).toMatchObject({ enabled: true });
    expect(kinds(m)).not.toContain('spellingOptions'); // a terminal's input has spell-check off
  });

  it('offers Copy for selected text on the page, and nothing on empty space', () => {
    expect(kinds(buildContextMenuModel({ selectionText: 'some output' }))).toEqual(['role:copy']);
    expect(buildContextMenuModel({ selectionText: '   ' })).toEqual([]);
    expect(buildContextMenuModel({})).toEqual([]);
  });

  it('offers to open and copy web links, but not app-internal ones', () => {
    expect(kinds(buildContextMenuModel({ linkURL: 'https://example.com/x' }))).toEqual(['openLink', 'copyLink']);
    expect(buildContextMenuModel({ linkURL: 'file:///opt/app/web/docs/guide.md' })).toEqual([]);
  });

  it('offers to copy an image', () => {
    expect(kinds(buildContextMenuModel({ mediaType: 'image', hasImageContents: true }))).toEqual(['copyImage']);
  });
});

describe('spelling language', () => {
  it('uses the locale’s own dictionary when there is one', () => {
    expect(pickDefaultSpellLanguage(AVAILABLE, 'en-US')).toBe('en-US');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'en-GB')).toBe('en-GB');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'fr-FR')).toBe('fr-FR');
  });
  it('falls back sensibly for locales without a dictionary, such as Indian English', () => {
    expect(pickDefaultSpellLanguage(AVAILABLE, 'en-IN')).toBe('en-GB');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'en_IN')).toBe('en-GB');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'en-PH')).toBe('en-US');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'fr-CA')).toBe('fr');
    expect(pickDefaultSpellLanguage(AVAILABLE, 'mr-IN')).toBe('en-US');
    expect(pickDefaultSpellLanguage([], 'en-US')).toBeNull();
  });
  it('lists the active language first and only languages that exist', () => {
    const choices = spellLanguageChoices(AVAILABLE, ['hi'], 'en-IN');
    expect(choices[0]).toBe('hi');
    expect(choices).toContain('en-GB');
    expect(choices).toContain('en-US');
    expect(choices.every((c) => AVAILABLE.includes(c))).toBe(true);
    expect(new Set(choices).size).toBe(choices.length);
  });
});

describe('files written on the user’s behalf', () => {
  it('accepts only plain ids for stored attachments', () => {
    expect(isSafeBlobId('att-1733140000000-ab12')).toBe(true);
    expect(isSafeBlobId('../../etc/passwd')).toBe(false);
    expect(isSafeBlobId('a/b')).toBe(false);
    expect(isSafeBlobId('')).toBe(false);
    expect(isSafeBlobId(undefined)).toBe(false);
    expect(isSafeBlobId('x'.repeat(200))).toBe(false);
  });
  it('turns a thread title into a safe file name', () => {
    expect(sanitizeFileName('Fix: login/logout "flow"?.md')).toBe('Fix login logout flow .md');
    expect(sanitizeFileName('../../.ssh/authorized_keys')).toBe('ssh authorized_keys');
    expect(sanitizeFileName('', 'conversation.md')).toBe('conversation.md');
    expect(sanitizeFileName('a'.repeat(300)).length).toBeLessThanOrEqual(120);
  });
});
