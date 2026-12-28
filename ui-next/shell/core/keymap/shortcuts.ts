import { chordGlyphs } from '@omniviewdev/kit';
import type { Platform } from '../chords';
import type { Keymap } from './keymap';

const SHORTCUTS = new WeakMap<Keymap, Array<Map<string, string | undefined> | undefined>>();

/**
 * What a row or a tip says of a command's chord in a keymap, or `undefined` while it has none. A keymap does not change, so it is asked, and the glyphs written, once for each command: the palette lists
 * about forty commands on every key a person types in its search.
 */
export function shortcutText(
  keymap: Keymap,
  command: string,
  platform: Platform,
  native: boolean,
  menu = false,
): string | undefined {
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
