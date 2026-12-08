// What the rail decides, as plain functions over data, as the rest of the core is: how many entries a column holds, which of the entries are on it and which are in the overflow menu, and where an entry
// stands once it is moved. No React and no DOM, so every rule is a unit test. The order itself is the host's (`ShellRail.entries` comes in it) and none of this changes it.
import type { ShellRailEntry } from '../registration';

/** How high an entry of the rail is, in pixels (the kit's `RailItem`): a column holds its height over this. */
export const RAIL_ENTRY = 40;

/**
 * How many entries a column `height` px high holds, the overflow button among them when there is one. A column that has not been laid out (no height: a window that is not drawn, a test) holds every entry, and
 * one too low for any still holds one.
 */
export function slotsOf(height: number): number {
  return height > 0 ? Math.max(1, Math.floor(height / RAIL_ENTRY)) : Number.POSITIVE_INFINITY;
}

/** What is on the rail and what is in the overflow menu, both in the order of the rail. */
export type RailFit = {
  readonly drawn: readonly ShellRailEntry[];
  /** The entries that are not on the rail: the ones the person took off it, and those that do not fit. The overflow button is there when this is not empty. */
  readonly more: readonly ShellRailEntry[];
};

const NONE: readonly ShellRailEntry[] = [];

/**
 * The entries on a column of `slots` entries: all of those the person has not taken off the rail while they fit (with a slot for the overflow button when any was taken off), else as many as leave a slot for the
 * button, from the start. The rest are in the overflow menu, so no entry is ever out of reach.
 */
export function fitRail(entries: readonly ShellRailEntry[], slots: number): RailFit {
  const shown = entries.filter((entry) => entry.hidden !== true);
  const taken = entries.length - shown.length;
  if (shown.length + (taken > 0 ? 1 : 0) <= slots) {
    return { drawn: shown, more: taken === 0 ? NONE : entries.filter((entry) => entry.hidden === true) };
  }

  const drawn = shown.slice(0, Math.max(0, slots - 1));
  const kept = new Set(drawn);
  return { drawn, more: entries.filter((entry) => !kept.has(entry)) };
}

/** Where `id` stands among `ids` once it is dropped before `before` (none: last), counted from 1: what is said of a move that the eye cannot follow. */
export function placeAfter(ids: readonly string[], id: string, before: string | undefined): number {
  const rest = ids.filter((one) => one !== id);
  const at = before === undefined ? -1 : rest.indexOf(before);
  return (at < 0 ? rest.length : at) + 1;
}

/**
 * Where a drop "last" among the cells that are drawn lands in the whole order: before the entry that follows the last drawn cell (none: last of all), for the entries the column has no cell
 * for stand after the cells. The cells know only their neighbours; a drop past the last of them is not a drop past the overflow menu's entries.
 */
export function beyondDrawn(entries: ReadonlyArray<{ readonly id: string }>, drawn: ReadonlyArray<{ readonly id: string }>, id: string): string | undefined {
  const last = drawn[drawn.length - 1];
  if (last === undefined || last.id === id) {
    return undefined;
  }

  const rest = entries.filter((one) => one.id !== id);
  return rest[rest.findIndex((one) => one.id === last.id) + 1]?.id;
}
