import { useCallback, useSyncExternalStore } from 'react';
import { platformOf, type Platform } from '../core/chords';
import { chordGlyphs, chordKeys } from '../core/keymap/glyphs';
import type { ChordOptions, Keymap } from '../core/keymap/keymap';
import { keymapOf, watchKeymap } from './bindings';

/** The window's keymap, read again when a person changes a binding. */
export function useKeymap(): Keymap {
  const subscribe = useCallback((listener: () => void) => watchKeymap(window, listener), []);
  return useSyncExternalStore(subscribe, () => keymapOf(window));
}

/** What a control says of the chord of a host command: the glyphs of a tip, and `aria-keyshortcuts`. Both are `undefined` while the command has no chord. */
export type CommandChord = { readonly text: string; readonly keys: string } | undefined;

/** The chord of a host command as the window's keymap has it now, written for the platform it is pressed on. */
export function useCommandChord(command: string, options?: ChordOptions): CommandChord {
  const keymap = useKeymap();
  const platform: Platform = options?.platform ?? platformOf(navigator);
  const chord = keymap.chordOf(command, { ...options, platform });
  return chord === undefined ? undefined : { text: chordGlyphs(chord, platform), keys: chordKeys(chord, platform) };
}
