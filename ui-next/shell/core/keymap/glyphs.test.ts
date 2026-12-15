import { describe, expect, it } from 'vitest';
import { chordGlyphs, chordKeys, chordName } from './glyphs';

describe('the chord of a key hint (S70)', () => {
  it('writes the keys of the open row the way the mock does on a Mac: one glyph for each key, Command before Shift', () => {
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

  it('says the same chord to a screen reader in words, and to aria-keyshortcuts with the platform\'s key', () => {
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
