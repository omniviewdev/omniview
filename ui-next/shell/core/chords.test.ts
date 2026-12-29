import { describe, expect, it } from 'vitest';
import {
  chordFromEvent,
  ignoresChord,
  isHostChord,
  isOwnersChord,
  isReservedChord,
  parseChord,
  physicalChord,
  platformOf,
  resolveChord,
  type KeyLike,
} from './chords';

const key = (code: string, over: Partial<KeyLike> = {}): KeyLike => ({
  code,
  metaKey: false,
  ctrlKey: false,
  altKey: false,
  shiftKey: false,
  ...over,
});

describe('user action chords', () => {
  it('accepts SDK spelling and modifier order without treating typed characters as physical keys', () => {
    expect(parseChord('Mod+Alt+R')).toBeDefined();
    expect(parseChord('Control+Shift+Meta+F24')).toBeDefined();
    expect(parseChord('Alt+Plus')).toBeDefined();
    for (const chord of [
      'Alt+Mod+R',
      'Mod+Control+R',
      'Shift+Shift+R',
      'ctrl+r',
      'Control+F25',
      'Control++',
    ]) {
      expect(parseChord(chord), chord).toBeUndefined();
    }

    expect(
      chordFromEvent({ ...key('KeyR', { metaKey: true, altKey: true }), key: '®' }, 'mac'),
    ).toBe('Mod+Alt+R');
    expect(
      chordFromEvent({ ...key('KeyR', { ctrlKey: true, altKey: true }), key: '®' }, 'other'),
    ).toBe('Mod+Alt+R');
    expect(
      chordFromEvent(
        key('KeyR', {
          ctrlKey: true,
          altKey: true,
          getModifierState: (name) => name === 'AltGraph',
        }),
        'other',
      ),
    ).toBeUndefined();
    expect(chordFromEvent(key('KeyR', { metaKey: true, keyCode: 229 }), 'mac')).toBeUndefined();
    const keypad = chordFromEvent(key('NumpadAdd', { altKey: true }), 'other');
    expect(keypad).toBe('Alt+Plus');
    expect(resolveChord(keypad!, 'other')).not.toBe(resolveChord('Alt+Shift+=', 'other'));
    const shiftedKeypad = chordFromEvent(
      key('NumpadAdd', { altKey: true, shiftKey: true }),
      'other',
    );
    expect(shiftedKeypad).toBe('Alt+Shift+Plus');
    expect(resolveChord(shiftedKeypad!, 'other')).not.toBe(resolveChord(keypad!, 'other'));
  });

  it('keeps shell, platform and ordinary keyboard navigation keys off limits', () => {
    for (const chord of [
      'Mod+K',
      'Mod+Shift+E',
      'Mod+Shift+T',
      'Mod+Shift+=',
      'Control+Shift+`',
      'Control+Alt+ArrowLeft',
      'Control+Alt+Shift+J',
      'Alt+Meta+ArrowDown',
      'Control+L',
      'Control+X',
      'Alt+F4',
      'Shift+F6',
      'Tab',
      'Enter',
      'Space',
      'ArrowDown',
    ]) {
      expect(isReservedChord(chord), chord).toBe(true);
    }

    expect(isReservedChord('Mod+Alt+R')).toBe(false);
  });
});

describe('the two lists of chords the host keeps', () => {
  it("reserves the host's own shell and menu keys against a plugin, and leaves them to a person: they are not the owners'", () => {
    for (const chord of [
      'Mod+W',
      'Mod+K',
      'Mod+J',
      'Mod+B',
      'Mod+Shift+J',
      'Mod+,',
      'Mod+Shift+E',
      'Control+Alt+W',
      'Mod+Alt+ArrowLeft',
      'Mod+9',
      'Mod+Plus',
    ]) {
      expect(isHostChord(chord), chord).toBe(true);
      expect(isOwnersChord(chord, 'mac'), chord).toBe(false);
      // The one exception is Control Shift J, a browser's console, which the other platforms' people may not take.
      expect(isOwnersChord(chord, 'other'), chord).toBe(chord === 'Mod+Shift+J');
      expect(isReservedChord(chord), chord).toBe(true);
    }
  });

  it('reserves T, which opens a tab, against a plugin and a person alike', () => {
    expect(isHostChord('Mod+T')).toBe(true);
    expect(isReservedChord('Mod+T')).toBe(true);
  });

  it('reserves B with Control or Command alone', () => {
    expect(isHostChord('Control+B')).toBe(true);
    expect(isHostChord('Meta+B')).toBe(true);
    expect(isHostChord('Mod+Shift+B')).toBe(false);
    expect(isHostChord('Alt+B')).toBe(false);
  });

  it('keeps Tab, Escape and F6 for their owners too, though the host binds them', () => {
    for (const chord of ['Control+Tab', 'F6', 'Escape']) {
      expect(isHostChord(chord), chord).toBe(true);
      expect(isOwnersChord(chord, 'mac') && isOwnersChord(chord, 'other'), chord).toBe(true);
    }
  });

  it('keeps editing, browser, platform and navigation keys for their owners, whoever asks', () => {
    for (const chord of [
      'Mod+C',
      'Mod+V',
      'Mod+Z',
      'Mod+F',
      'Mod+L',
      'Control+Y',
      'Mod+Shift+Z',
      'Alt+F4',
      'Alt+ArrowLeft',
      'Tab',
      'Escape',
      'Control+Escape',
      'Enter',
      'Space',
      'ArrowDown',
      'F5',
      'Meta+H',
      'Mod+Shift+=',
    ]) {
      expect(isOwnersChord(chord, 'mac') || isOwnersChord(chord, 'other'), chord).toBe(true);
      expect(isReservedChord(chord), chord).toBe(true);
    }

    for (const chord of ['Mod+Alt+R', 'Mod+Shift+G', 'Mod+Shift+Y', 'Control+Alt+Shift+K']) {
      expect(
        isHostChord(chord) || isOwnersChord(chord, 'mac') || isOwnersChord(chord, 'other'),
        chord,
      ).toBe(false);
    }
  });

  it('keeps what a system takes before the page is asked for the system that takes it', () => {
    for (const chord of [
      'Mod+Space',
      'Mod+`',
      'Mod+Shift+3',
      'Mod+Shift+4',
      'Mod+Shift+5',
      'Control+Meta+Q',
      'Control+Meta+F',
    ]) {
      expect(isOwnersChord(chord, 'mac'), chord).toBe(true);
      expect(isReservedChord(chord), chord).toBe(true);
    }

    expect(isOwnersChord('Alt+Space', 'other')).toBe(true);
    expect(isReservedChord('Alt+Space')).toBe(true);
    // Control Space and Control Shift 3 are a person's on Windows and Linux, and Option Space on a Mac.
    for (const chord of ['Mod+Space', 'Mod+`', 'Mod+Shift+3', 'Control+Meta+Q', 'Control+Meta+F']) {
      expect(isOwnersChord(chord, 'other'), chord).toBe(false);
    }

    expect(isOwnersChord('Alt+Space', 'mac')).toBe(false);
  });

  it('holds a Mod chord to the platform it is pressed on for a person, and to both for an action', () => {
    // Command Shift J is Maximize on a Mac; Control Shift J is a browser's console.
    expect(isOwnersChord('Mod+Shift+J', 'mac')).toBe(false);
    expect(isOwnersChord('Mod+Shift+J', 'other')).toBe(true);
    expect(isHostChord('Mod+Shift+J')).toBe(true);
    expect(isHostChord('Control+Shift+J')).toBe(false);
    expect(isReservedChord('Control+Shift+J')).toBe(true);
    expect(isOwnersChord('Mod+Y', 'mac')).toBe(false);
    expect(isOwnersChord('Mod+Y', 'other')).toBe(true);
  });
});

describe('the physical chord of a key event', () => {
  it('is spelled as a resolved chord is, so that one read finds the binding', () => {
    expect(physicalChord(key('KeyW', { metaKey: true }))).toBe(resolveChord('Mod+W', 'mac'));
    expect(physicalChord(key('KeyW', { ctrlKey: true, altKey: true }))).toBe('Control+Alt+W');
    expect(
      physicalChord(key('KeyT', { ctrlKey: true, shiftKey: true, metaKey: true, altKey: true })),
    ).toBe('Control+Alt+Shift+Meta+T');
    expect(physicalChord(key('Comma', { metaKey: true }))).toBe('Meta+,');
    expect(physicalChord(key('ShiftLeft', { shiftKey: true }))).toBeUndefined();
  });

  it('reads the key a press made when its code names no key, for the named and the function keys and the characters', () => {
    for (const code of ['', 'Unidentified', 'Unknown']) {
      expect(physicalChord({ ...key(code), key: 'F6' }), code).toBe('F6');
      expect(physicalChord({ ...key(code, { ctrlKey: true }), key: 'Escape' }), code).toBe(
        'Control+Escape',
      );
      expect(physicalChord({ ...key(code, { altKey: true }), key: ']' }), code).toBe('Alt+]');
      expect(physicalChord({ ...key(code, { metaKey: true }), key: 'k' }), code).toBe('Meta+K');
      expect(physicalChord({ ...key(code), key: 'Shift' }), code).toBeUndefined();
      expect(physicalChord({ ...key(code), key: 'Dead' }), code).toBeUndefined();
    }

    // A code that does name a key the grammar has no word for is not read from the character.
    expect(physicalChord({ ...key('NumpadEnter'), key: 'Enter' })).toBeUndefined();
  });

  it('is the physical key, or with `character` the Latin letter the key made', () => {
    const dvorak = { ...key('KeyV', { metaKey: true }), key: 'k' };
    expect(physicalChord(dvorak)).toBe('Meta+V');
    expect(physicalChord(dvorak, true)).toBe('Meta+K');
    expect(physicalChord({ ...key('KeyK', { metaKey: true }), key: 'л' }, true)).toBe('Meta+K');
    expect(physicalChord({ ...key('KeyR', { metaKey: true, altKey: true }), key: '®' }, true)).toBe(
      'Alt+Meta+R',
    );
  });
});

describe('what the router never reads', () => {
  it('is a composition, an input method, a key a handler took, and AltGr', () => {
    expect(ignoresChord(key('KeyW', { isComposing: true }))).toBe(true);
    expect(ignoresChord(key('KeyW', { keyCode: 229 }))).toBe(true);
    expect(ignoresChord(key('KeyW', { defaultPrevented: true }))).toBe(true);
    expect(ignoresChord(key('KeyW', { getModifierState: (name) => name === 'AltGraph' }))).toBe(
      true,
    );
    expect(
      ignoresChord(key('KeyW', { ctrlKey: true, altKey: true, getModifierState: () => false })),
    ).toBe(false);
  });
});

describe('platformOf', () => {
  it('reads a Mac from the platform, or from the user agent when there is no platform', () => {
    expect(platformOf({ platform: 'MacIntel' })).toBe('mac');
    expect(platformOf({ userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)' })).toBe(
      'mac',
    );
  });

  it('is the other platform for Windows, Linux and for no answer', () => {
    expect(platformOf({ platform: 'Win32' })).toBe('other');
    expect(platformOf({ platform: 'Linux x86_64' })).toBe('other');
    expect(platformOf({})).toBe('other');
    expect(platformOf(undefined)).toBe('other');
  });
});
