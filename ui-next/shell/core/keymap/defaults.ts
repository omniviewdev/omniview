import defaults from '../../../../internal/keymap/defaults.json';
import type { DefaultRow } from './keymap';

// The host's default bindings are one file, `internal/keymap/defaults.json`: Go embeds it for the native menu's accelerators and the window imports it here, so there are not two lists
// (the header of `internal/keymap/keymap.go` says what a row holds). Nothing is asked of the host at run time for them.

export const DEFAULT_ROWS: readonly DefaultRow[] = defaults.bindings as readonly DefaultRow[];

/** What each command of the defaults is called, for a page that must name a command that nothing else in the window lists (Go checks that every command of a row has one). */
export const DEFAULT_TITLES: Readonly<Record<string, string | undefined>> = defaults.commands;
