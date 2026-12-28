import type { DefaultRow } from './keymap';
import { builtinRows, builtinTitles, ROOT_SCHEME } from './schemes';

// The host's default bindings are the root built-in scheme, `internal/keymap/schemes/omniview.json`: Go embeds it for the native menu's accelerators and the window imports it (`./schemes.ts`), so there are not two lists
// (the header of `internal/keymap/keymap.go` says what a row holds). Nothing is asked of the host at run time for them. A scheme a person chose has its own rows (`builtinRows(id)`); these are the root's.

export const DEFAULT_ROWS: readonly DefaultRow[] = builtinRows(ROOT_SCHEME);

/** What each command of the defaults is called, for a page that must name a command that nothing else in the window lists (Go checks that every command of a row has one). */
export const DEFAULT_TITLES: Readonly<Record<string, string | undefined>> =
  builtinTitles(ROOT_SCHEME);
