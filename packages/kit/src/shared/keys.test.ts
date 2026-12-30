import { describe, expect, it, vi } from 'vitest';
import {
  capsName,
  capsText,
  chordFromKeyPress,
  chordGlyphs,
  chordHasModifier,
  chordKeys,
  chordName,
  keyCaps,
  keyJoiner,
  keyboardPlatform,
} from './keys';

describe('the chord of a key hint (S70)', () => {
  it('writes the keys the way the mock does on a Mac: one glyph for each key, Command before Shift', () => {
    expect(chordGlyphs('Enter', 'mac')).toBe('↵');
    expect(chordGlyphs('Alt+Enter', 'mac')).toBe('⌥↵');
    expect(chordGlyphs('Mod+Shift+Enter', 'mac')).toBe('⌘⇧↵');
    expect(chordGlyphs('Mod+Enter', 'mac')).toBe('⌘↵');
    expect(chordGlyphs('Shift+Enter', 'mac')).toBe('⇧↵');
    expect(chordGlyphs('ArrowRight', 'mac')).toBe('→');
    expect(chordGlyphs('Escape', 'mac')).toBe('Esc');
  });

  it('writes them as words joined by plus elsewhere, with Control for Mod', () => {
    expect(chordGlyphs('Enter', 'other')).toBe('Enter');
    expect(chordGlyphs('Alt+Enter', 'other')).toBe('Alt+Enter');
    expect(chordGlyphs('Mod+Shift+Enter', 'other')).toBe('Ctrl+Shift+Enter');
    expect(chordGlyphs('Mod+Enter', 'other')).toBe('Ctrl+Enter');
    expect(chordGlyphs('ArrowRight', 'other')).toBe('→');
    expect(chordGlyphs('Escape', 'other')).toBe('Esc');
  });

  it('writes every modifier of the grammar, in its order, and the keys a tip names', () => {
    expect(chordGlyphs('Control+Alt+Shift+T', 'mac')).toBe('⌃⌥⇧T');
    expect(chordGlyphs('Control+Alt+Shift+T', 'other')).toBe('Ctrl+Alt+Shift+T');
    expect(chordGlyphs('Control+Shift+Tab', 'mac')).toBe('⌃⇧Tab');
    expect(chordGlyphs('Mod+Alt+R', 'mac')).toBe('⌘⌥R');
    expect(chordGlyphs('Mod+,', 'other')).toBe('Ctrl+,');
    expect(chordGlyphs('Mod+Plus', 'mac')).toBe('⌘+');
    expect(chordGlyphs('Control+Alt+ArrowLeft', 'other')).toBe('Ctrl+Alt+←');
  });

  it("says the same chord to a screen reader in words, and to aria-keyshortcuts with the platform's key", () => {
    expect(chordName('Mod+Shift+Enter', 'mac')).toBe('Command Shift Enter');
    expect(chordName('Alt+Enter', 'mac')).toBe('Option Enter');
    expect(chordName('Mod+Enter', 'other')).toBe('Control Enter');
    expect(chordName('ArrowRight', 'other')).toBe('Right Arrow');
    expect(chordName('Escape', 'mac')).toBe('Escape');
    expect(chordKeys('Mod+K', 'mac')).toBe('Meta+K');
    expect(chordKeys('Mod+K', 'other')).toBe('Control+K');
    expect(chordKeys('Mod+,', 'mac')).toBe('Meta+,');
  });
});

describe('the caps of a hint', () => {
  it('gives one cap per key, with the glyph of the platform and its spoken word', () => {
    expect(keyCaps('Mod+Shift+Enter', 'mac')).toEqual([
      { glyph: '⌘', name: 'Command' },
      { glyph: '⇧', name: 'Shift' },
      { glyph: '↵', name: 'Enter' },
    ]);
    expect(keyCaps('Mod+Shift+P', 'other')).toEqual([
      { glyph: 'Ctrl', name: 'Control' },
      { glyph: 'Shift', name: 'Shift' },
      { glyph: 'P', name: 'P' },
    ]);
    expect(keyCaps('Control+Alt+ArrowLeft', 'other')).toEqual([
      { glyph: 'Ctrl', name: 'Control' },
      { glyph: 'Alt', name: 'Alt' },
      { glyph: '←', name: 'Left Arrow' },
    ]);
  });

  it('splits text that is already written for a platform into caps', () => {
    expect(keyCaps('⌘⇧T', 'mac')).toEqual([
      { glyph: '⌘', name: 'Command' },
      { glyph: '⇧', name: 'Shift' },
      { glyph: 'T', name: 'T' },
    ]);
    expect(keyCaps('Ctrl+Alt+,', 'other')).toEqual([
      { glyph: 'Ctrl', name: 'Control' },
      { glyph: 'Alt', name: 'Alt' },
      { glyph: ',', name: ',' },
    ]);
  });

  it('passes text another platform wrote through unremapped, pluses and all, and never keys it as written words', () => {
    // A Mac must not turn the written `Alt` of `Ctrl+Alt+O` into `⌥` while `Ctrl` stays a word: the text was written whole, so it is drawn whole.
    expect(keyCaps('Ctrl+Alt+O', 'mac')).toEqual([
      { glyph: 'Ctrl', name: 'Control' },
      { glyph: 'Alt', name: 'Option' },
      { glyph: 'O', name: 'O' },
    ]);
    expect(chordGlyphs('Ctrl+Alt+O', 'mac')).toBe('Ctrl+Alt+O');
    expect(chordName('Ctrl+Alt+O', 'mac')).toBe('Control Option O');
    expect(chordKeys('Ctrl+Alt+O', 'mac')).toBe('Control+Alt+O');
    // `F5` is a key the grammar lacks, not written text: a Mac keeps its glyphs and its plusless join.
    expect(keyCaps('Mod+F5', 'mac')).toEqual([
      { glyph: '⌘', name: 'Command' },
      { glyph: 'F5', name: 'F5' },
    ]);
    expect(capsText(keyCaps('Mod+F5', 'mac'), 'mac')).toBe(chordGlyphs('Mod+F5', 'mac'));
    expect(capsName(keyCaps('Mod+F5', 'mac'))).toBe(chordName('Mod+F5', 'mac'));
  });

  it('keeps a literal Plus key when text carries its glyph', () => {
    // `Alt+Plus` draws `Alt++` off a Mac and `⌥+` on one; read back, the plus at the edge or against another plus is the key, not a separator.
    expect(keyCaps('Alt++', 'other').map((cap) => cap.glyph)).toEqual(['Alt', '+']);
    expect(capsText(keyCaps('Alt+Plus', 'other'), 'other')).toBe(chordGlyphs('Alt+Plus', 'other'));
    expect(keyCaps('⌥+', 'mac')).toEqual([
      { glyph: '⌥', name: 'Option' },
      { glyph: '+', name: 'Plus' },
    ]);
    expect(keyJoiner('⌥+', 'mac')).toBe('');
    expect(keyJoiner('Alt++', 'other')).toBe('+');
  });

  it('says the word for a glyph carried in written text', () => {
    expect(keyCaps('Ctrl+↑', 'mac')).toEqual([
      { glyph: 'Ctrl', name: 'Control' },
      { glyph: '↑', name: 'Up Arrow' },
    ]);
  });

  it('writes Command for Apple tablets and phones', () => {
    for (const platform of ['iPhone', 'iPad']) {
      vi.stubGlobal('navigator', { platform });
      expect(keyboardPlatform()).toBe('mac');
    }

    vi.stubGlobal('navigator', { platform: 'Linux x86_64' });
    expect(keyboardPlatform()).toBe('other');
    vi.unstubAllGlobals();
  });

  it('keeps a word key as one cap', () => {
    expect(keyCaps('PageUp', 'mac')).toEqual([{ glyph: 'Page Up', name: 'Page Up' }]);
    expect(keyCaps('⌘⇧PageUp', 'mac')).toHaveLength(3);
  });

  it('draws exactly the text chordGlyphs writes, and names it with the words chordName says', () => {
    for (const chord of [
      'Mod+K',
      'Mod+Shift+Enter',
      'Control+Alt+Shift+T',
      'Escape',
      'Mod+Plus',
      'ArrowRight',
      'Ctrl+Alt+O',
      'Mod+F5',
    ]) {
      for (const platform of ['mac', 'other'] as const) {
        const caps = keyCaps(chord, platform);
        expect(capsText(caps, platform)).toBe(chordGlyphs(chord, platform));
        expect(capsName(caps)).toBe(chordName(chord, platform));
      }
    }
  });
});

describe('the chord of a key press', () => {
  const press = (
    init: Partial<Parameters<typeof chordFromKeyPress>[0]> & { readonly code: string },
  ) => ({ metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, ...init });

  it('names the primary modifier Mod on each platform and a held Control on a Mac Control', () => {
    expect(chordFromKeyPress(press({ code: 'KeyK', ctrlKey: true }), 'other')).toBe('Mod+K');
    expect(chordFromKeyPress(press({ code: 'KeyK', metaKey: true }), 'mac')).toBe('Mod+K');
    expect(chordFromKeyPress(press({ code: 'KeyK', ctrlKey: true }), 'mac')).toBe('Control+K');
    expect(chordFromKeyPress(press({ code: 'KeyK', metaKey: true }), 'other')).toBe('Meta+K');
    expect(
      chordFromKeyPress(
        press({ code: 'KeyK', ctrlKey: true, altKey: true, shiftKey: true, metaKey: true }),
        'mac',
      ),
    ).toBe('Control+Alt+Shift+Meta+K');
  });

  it('reads the physical key, not the character Option made', () => {
    expect(chordFromKeyPress(press({ code: 'KeyK', key: '˚', altKey: true }), 'mac')).toBe('Alt+K');
    expect(chordFromKeyPress(press({ code: 'Digit1', key: '!', shiftKey: true }), 'other')).toBe(
      'Shift+1',
    );
    expect(chordFromKeyPress(press({ code: 'Comma', ctrlKey: true }), 'other')).toBe('Mod+,');
  });

  it('refuses a modifier alone, a dead key, a composition and AltGr', () => {
    expect(
      chordFromKeyPress(press({ code: 'ControlLeft', key: 'Control', ctrlKey: true }), 'other'),
    ).toBeUndefined();
    expect(chordFromKeyPress(press({ code: 'KeyE', key: 'Dead' }), 'mac')).toBeUndefined();
    expect(chordFromKeyPress(press({ code: 'KeyK', isComposing: true }), 'other')).toBeUndefined();
    expect(
      chordFromKeyPress(
        press({
          code: 'KeyK',
          ctrlKey: true,
          altKey: true,
          getModifierState: (key) => key === 'AltGraph',
        }),
        'other',
      ),
    ).toBeUndefined();
  });

  it('says a chord may stand alone only with a modifier or as a function key', () => {
    expect(chordHasModifier('Mod+K')).toBe(true);
    expect(chordHasModifier('Alt++')).toBe(true);
    expect(chordHasModifier('F12')).toBe(true);
    expect(chordHasModifier('K')).toBe(false);
    expect(chordHasModifier('Enter')).toBe(false);
  });
});
