import { selectionMatchesRow, type PagedPickerRow } from '@omniviewdev/kit';
import type { LogSourceSelection } from './catalog';
import type { LogSourceListing } from './feed';
import { nameOf, selectedOf } from './sources';

// Which sources of a session the view shows, and whose lines it does not draw, as plain functions (LOGS-MS S4b): what the view remembers of the sources the feed listed, the sources the strip shows as on, and the ones the view
// hides. A feed that has calls to choose its sources with, while its session is open, has the selection decide (`live`); the view's own filter, for a feed that has none and for a session that is over, is a selection of its
// own (`view`), kept and judged for every source, listed now or later. Nothing here names a kind of source or a dimension.

/** What the view remembers of a source the feed listed: the name the feed gave it and its values of the dimensions (what a text or a filter of a selection reads of a source), and whether the catalog had dropped it when it was last listed. */
export type KnownSource = {
  readonly label: string;
  readonly labels: Readonly<Record<string, string>> | undefined;
  readonly removed: boolean;
};

/** The sources the feed has listed, in the order it first listed them: a source may be gone from the listing and its lines are still in the log. */
export type KnownSources = ReadonlyMap<string, KnownSource>;

/** The most sources the view remembers. Past it the oldest that the feed does not list any more are forgotten, and a source the feed lists is never forgotten. */
export const KNOWN_MAX = 1000;

const knownOf = (listed: LogSourceListing): KnownSource => ({
  label: nameOf(listed),
  labels: listed.labels,
  removed: listed.state === 'removed',
});

function sameLabels(
  a: Readonly<Record<string, string>> | undefined,
  b: Readonly<Record<string, string>> | undefined,
): boolean {
  if (a === b) {
    return true;
  }

  const left = Object.entries(a ?? {});
  const right = b ?? {};
  return (
    left.length === Object.keys(right).length && left.every(([key, value]) => right[key] === value)
  );
}

const sameKnown = (a: KnownSource, b: KnownSource): boolean =>
  a.label === b.label && a.removed === b.removed && sameLabels(a.labels, b.labels);

/**
 * What the view remembers of the sources the feed lists: each new source, and what changed of one it knew (its name, its values, whether it is gone from the catalog; it keeps its place). The same map when the listing adds
 * and changes nothing. Past `KNOWN_MAX` it forgets the oldest source that the listing does not hold, and never one that it does.
 */
export function grownKnown(
  known: KnownSources,
  listing: readonly LogSourceListing[],
): KnownSources {
  let grown: Map<string, KnownSource> | undefined;
  for (const listed of listing) {
    const now = knownOf(listed);
    const was = (grown ?? known).get(listed.id);
    if (was === undefined || !sameKnown(was, now)) {
      grown ??= new Map(known);
      grown.set(listed.id, now);
    }
  }

  if (grown === undefined) {
    return known;
  }

  if (grown.size > KNOWN_MAX) {
    const listedIds = new Set(listing.map((listed) => listed.id));
    for (const id of grown.keys()) {
      if (grown.size <= KNOWN_MAX) {
        break;
      }

      if (!listedIds.has(id)) {
        grown.delete(id);
      }
    }
  }

  return grown;
}

/** The selection that names these sources and nothing else: no rule, no exclusion. A source that joins the catalog later is not in it. */
export function fixedSelection(ids: Iterable<string>): LogSourceSelection {
  return { rules: [], include: [...ids], exclude: [] };
}

/** What decides which sources the view shows. */
export type ViewInput = {
  /** The sources the feed lists now. */
  readonly listing: readonly LogSourceListing[];
  readonly known: KnownSources;
  /** The feed has calls to choose its sources with and its session is open: the selection and what the feed says decide. Else the view's own filter (`view`) does. */
  readonly live: boolean;
  /** The selection the person asked for last (live). */
  readonly selection: LogSourceSelection;
  /** The sources the person turned on and off that the feed's listing does not say yet (live). */
  readonly overlay: ReadonlyMap<string, boolean>;
  /** The sources gone from the catalog that the reader hid (live). */
  readonly reader: ReadonlySet<string>;
  /** What the reader chose to show, for the view's own filter (not live). */
  readonly view: LogSourceSelection;
};

/** A source as a selection judges it: the view knows it by its id, its name and its values of the dimensions, and takes it to be in the default set (a source that streams was selected, and a pin names it whatever its set). */
const rowOf = (
  id: string,
  label: string,
  labels: Readonly<Record<string, string>> | undefined,
): PagedPickerRow => ({ id, label, values: labels, default: true });

/**
 * The ids of the listed sources the strip shows as on. Live: the sources the feed says the selection takes, with what the person turned on and off since (`overlay`) shown first; a source that is gone from the catalog is on
 * until the reader hides it, since what it wrote is still in the log. Else the view's own filter: the listed sources the reader's selection takes, whatever the feed says of its own.
 */
export function shownIds(input: ViewInput): ReadonlySet<string> {
  const { listing, live, overlay, reader, view } = input;
  const ids = new Set<string>();
  for (const listed of listing) {
    const on = !live
      ? selectionMatchesRow(view, rowOf(listed.id, nameOf(listed), listed.labels))
      : listed.state === 'removed'
        ? !reader.has(listed.id)
        : (overlay.get(listed.id) ?? selectedOf(listed));
    if (on) {
      ids.add(listed.id);
    }
  }

  return ids;
}

/**
 * The ids whose lines the view does not draw (`LogView`'s `hiddenSources`): the listed sources that are not on (`shown`), and the sources the view remembers that the feed does not list now and the selection leaves out. A catalog of
 * more than fifty sources lists only the sources that are selected, so a source that is gone from the listing is not turned off by that: its lines are hidden when the selection (live) or the reader's own (not live) does not take it.
 * Live, the sources gone from the catalog that the reader hid are hidden too, and a source that was gone and came back is not: it is shown or not as the selection says. A source last seen gone from the catalog stays shown, since
 * what it wrote is still in the log.
 */
export function hiddenIds(input: ViewInput, shown: ReadonlySet<string>): ReadonlySet<string> {
  const { listing, known, live, selection, reader, view } = input;
  const hidden = new Set<string>();
  const states = new Map<string, LogSourceListing['state']>();
  for (const listed of listing) {
    states.set(listed.id, listed.state);
    if (!shown.has(listed.id)) {
      hidden.add(listed.id);
    }
  }

  if (live) {
    for (const id of reader) {
      if (!states.has(id) || states.get(id) === 'removed') {
        hidden.add(id);
      }
    }
  }

  const judge = live ? selection : view;
  for (const [id, source] of known) {
    if (
      !states.has(id) &&
      !(live && source.removed) &&
      !selectionMatchesRow(judge, rowOf(id, source.label, source.labels))
    ) {
      hidden.add(id);
    }
  }

  return hidden;
}
