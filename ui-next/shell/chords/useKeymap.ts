import { useCallback, useSyncExternalStore } from 'react';
import { platformOf, type Platform } from '../core/chords';
import { chordGlyphs, chordKeys } from '@omniviewdev/kit';
import { PAGE_SEARCH_KEY, type ChordOptions, type Keymap } from '../core/keymap/keymap';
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
  return chord === undefined
    ? undefined
    : { text: chordGlyphs(chord, platform), keys: chordKeys(chord, platform) };
}

/**
 * The keys a page's search field is hinted with, as a chord of the SDK's grammar. The contract: what this returns is what `isPageSearchKey` recognises, and `undefined` draws no hint.
 * Today the key is fixed (`PAGE_SEARCH_KEY`). When it becomes a keymap command, these change together: this hook (to `useCommandChord(<command>)?.keys`, so a command with no chord returns `undefined`);
 * `isPageSearchKey` and its two uses, the router's pass-through of a key nothing binds (`router.ts`) and the `regions` route (`useRegionKeys.ts`); and the palette's "Search this page" row (`plugins/host/palette/palette.ts`).
 */
export function usePageSearchKeys(): string | undefined {
  return PAGE_SEARCH_KEY;
}
