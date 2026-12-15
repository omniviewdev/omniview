import type { Platform } from '../chords';
import type { Keymap } from './keymap';

// The one place a chord is written for a person: as glyphs in a hint, a tip or a row (`⌘⇧T`, `Ctrl+Shift+T`), as words for a screen reader, and as `aria-keyshortcuts` writes it.
// The chords are the SDK's (`Mod+Shift+T`; `Mod` is Command on a Mac and Control elsewhere). The kit's `KeyHint` formats nothing: whoever draws one passes it the text of `chordGlyphs`.

const ORDER = ['Mod', 'Control', 'Alt', 'Shift', 'Meta'] as const;
const GLYPHS: Readonly<Record<Platform, Readonly<Record<string, string>>>> = {
  mac: { Mod: '⌘', Control: '⌃', Alt: '⌥', Shift: '⇧', Meta: '⌘', Enter: '↵', ArrowRight: '→', ArrowLeft: '←', ArrowUp: '↑', ArrowDown: '↓', Escape: 'Esc', Plus: '+', PageUp: 'Page Up', PageDown: 'Page Down' },
  other: { Mod: 'Ctrl', Control: 'Ctrl', Alt: 'Alt', Shift: 'Shift', Meta: 'Meta', Enter: 'Enter', ArrowRight: '→', ArrowLeft: '←', ArrowUp: '↑', ArrowDown: '↓', Escape: 'Esc', Plus: '+', PageUp: 'Page Up', PageDown: 'Page Down' },
};
const NAMES: Readonly<Record<Platform, Readonly<Record<string, string>>>> = {
  mac: { Mod: 'Command', Control: 'Control', Alt: 'Option', Shift: 'Shift', Meta: 'Command', ArrowRight: 'Right Arrow', ArrowLeft: 'Left Arrow', ArrowUp: 'Up Arrow', ArrowDown: 'Down Arrow', Plus: 'Plus', PageUp: 'Page Up', PageDown: 'Page Down' },
  other: { Mod: 'Control', Control: 'Control', Alt: 'Alt', Shift: 'Shift', Meta: 'Meta', ArrowRight: 'Right Arrow', ArrowLeft: 'Left Arrow', ArrowUp: 'Up Arrow', ArrowDown: 'Down Arrow', Plus: 'Plus', PageUp: 'Page Up', PageDown: 'Page Down' },
};

/** The parts of a chord: its modifiers in the order of the SDK's grammar, then its keys. A hint that is no chord (`Esc`) is its keys alone. */
function partsOf(chord: string): string[] {
  const parts = chord.split('+');
  return [...ORDER.filter((modifier) => parts.includes(modifier)), ...parts.filter((part) => !(ORDER as readonly string[]).includes(part))];
}

/** A chord as it is drawn in a hint: glyphs joined with nothing on a Mac (`⌘⇧↵`), words joined with a plus elsewhere (`Ctrl+Shift+Enter`). A letter is itself. */
export function chordGlyphs(chord: string, platform: Platform): string {
  const table = GLYPHS[platform];
  return partsOf(chord).map((part) => table[part] ?? part).join(platform === 'mac' ? '' : '+');
}

/** The same chord as a screen reader says it: in words, never in glyphs (`Command Shift Enter`). */
export function chordName(chord: string, platform: Platform): string {
  const table = NAMES[platform];
  return partsOf(chord).map((part) => table[part] ?? part).join(' ');
}

const SHORTCUTS = new WeakMap<Keymap, Array<Map<string, string | undefined> | undefined>>();

/**
 * What a row or a tip says of a command's chord in a keymap, or `undefined` while it has none. A keymap does not change, so it is asked, and the glyphs written, once for each command: the palette lists
 * about forty commands on every key a person types in its search.
 */
export function shortcutText(keymap: Keymap, command: string, platform: Platform, native: boolean, menu = false): string | undefined {
  let variants = SHORTCUTS.get(keymap);
  if (variants === undefined) {
    variants = [];
    SHORTCUTS.set(keymap, variants);
  }

  const variant = (platform === 'mac' ? 1 : 0) | (native ? 2 : 0) | (menu ? 4 : 0);
  let held = variants[variant];
  if (held === undefined) {
    held = new Map();
    variants[variant] = held;
  }

  if (!held.has(command)) {
    const chord = keymap.chordOf(command, { platform, native, menu });
    held.set(command, chord === undefined ? undefined : chordGlyphs(chord, platform));
  }

  return held.get(command);
}

/** The chord as `aria-keyshortcuts` writes it: `Meta+K`, `Control+K`. */
export function chordKeys(chord: string, platform: Platform): string {
  return partsOf(chord).map((part) => (part === 'Mod' ? (platform === 'mac' ? 'Meta' : 'Control') : part)).join('+');
}
