import type { TimeInstant, TimeSpan } from '../TimeAxis';

/**
 * A recorded value: what JSON can hold. A string, a number, a boolean, `null`, a list of values or an object of values. `undefined` is not a value:
 * a key that is absent is absent. A value must not contain itself.
 */
export type DiffValue =
  | string
  | number
  | boolean
  | null
  | readonly DiffValue[]
  | { readonly [key: string]: DiffValue };

/** The values of one record: a section of a version, such as its details or its labels. */
export type DiffRecord = Readonly<Record<string, DiffValue>>;

/**
 * One side of a row: a recorded value, or the mark that says it is not recorded. A value that is not recorded is never drawn as equal, as empty or as
 * removed: it is a glyph, named by the reason in the caller's words (`Not recorded for this kind`, `Recorded by name only`), which is its tip and what a screen reader says.
 */
export type DiffCell =
  | { readonly kind: 'value'; readonly value: DiffValue }
  | {
      readonly kind: 'unknown';
      /** Why it is not recorded: the name of the glyph that stands in place of the value, its tip, and what a screen reader says in its place. */
      readonly reason: string;
      /** The glyph: `eye-off` (the default: not recorded), `lock` (kept by name only), `shield` (a sensitive kind) or `circle-dashed` (named by a relationship and not recorded). */
      readonly glyph?: 'eye-off' | 'lock' | 'shield' | 'circle-dashed' | undefined;
    };

/** What happened to a fact between the two versions. A fact that did not change is not a row: it is counted. */
export type DiffRowStatus = 'added' | 'removed' | 'changed';

type RowBase = {
  /** Names the row among the others of its group, stably. Unique in the group. */
  readonly id: string;
  /** The name of the fact. */
  readonly key: string;
  /** The key and the values are in the code face: identifiers, labels, names. */
  readonly code?: boolean | undefined;
  /**
   * Where the change is known to lie, when it is not known when it happened: the tip of a `~` after the key, which is what the row draws of it. For a change that happened while nothing was observed it gives the span and says that when
   * is unknown; the change is never given a time. It is also said after the sentence that names the row, for a screen reader.
   */
  readonly note?: string | undefined;
};

/**
 * A fact in one version and not the other, or in both with another value. An added row has only its new value and a removed row only its old one: the side
 * that does not exist is not drawn. A changed row has both, or, when both sides are lists or both are objects, `nested`: what differs inside, drawn in place
 * of the two values.
 */
export type DiffRow =
  | (RowBase & {
      readonly status: 'added';
      readonly after: DiffCell;
      readonly before?: undefined;
      readonly nested?: undefined;
    })
  | (RowBase & {
      readonly status: 'removed';
      readonly before: DiffCell;
      readonly after?: undefined;
      readonly nested?: undefined;
    })
  | (RowBase & {
      readonly status: 'changed';
      readonly before: DiffCell;
      readonly after: DiffCell;
      readonly nested?: undefined;
    })
  | (RowBase & {
      readonly status: 'changed';
      readonly nested: DiffRows;
      readonly before?: undefined;
      readonly after?: undefined;
    });

/** A fact that is the same in both versions. */
export type DiffUnchangedItem = {
  readonly key: string;
  /** Its value, drawn when the person asks for the unchanged facts. Absent: only its name is known. */
  readonly value?: DiffCell | undefined;
  /** The key and the value are in the code face. */
  readonly code?: boolean | undefined;
};

/** The facts that did not change: how many, and which. Collapsed to a count and a few names until the person asks for them. */
export type DiffUnchanged = {
  /** How many did not change. The truth: it may be more than `items` holds. */
  readonly count: number;
  readonly items?: readonly DiffUnchangedItem[] | undefined;
};

/** The rows of a group or of a nested value, with what is the same and what is left out. */
export type DiffRows = {
  readonly rows: readonly DiffRow[];
  readonly unchanged: DiffUnchanged;
  /** How many changed rows are left out of `rows` (the caller limited them). A group offers the rest; a nested value says how many it left out. */
  readonly omitted?: number | undefined;
};

/** How many facts of a group were added, removed or changed, including the rows left out. */
export type DiffCounts = {
  readonly added: number;
  readonly removed: number;
  readonly changed: number;
};

/** One kind of fact of a resource: its details, its labels, its relationships. */
export type DiffGroup = DiffRows & {
  /** Names the group among the others, stably. It is what `onShowOmitted` answers with. */
  readonly id: string;
  readonly title: string;
  /** The counts in the heading. Absent, they are counted from the rows. Give them when rows are left out, so that the heading tells the whole of it. */
  readonly counts?: DiffCounts | undefined;
};

/** One end of the comparison: which version it is, when, and whether it is a version at all. */
export type DiffEnd = {
  /** Which end it is, in words: `Version A`, `Last version`, `Removed`. */
  readonly label: string;
  /** When, as an instant: decimal microseconds since the Unix epoch, as text (`instantFromDate` converts a `Date`). Absent: no time is drawn, only a dash. */
  readonly at?: TimeInstant | undefined;
  /** Absent a time, the stretch it lies in, when that is known (a version found after a gap): drawn as a `~` and the end of the stretch, with both ends as its tip. Ignored when `at` is given. */
  readonly between?: TimeSpan | undefined;
  /**
   * `present`: a version. `removed`: the thing was removed at this end, so every row against it is removed. `not-observed`: this end is a time that was not
   * observed, so the comparison reaches into time nobody saw; an empty comparison is then never "no differences".
   */
  readonly state: 'present' | 'removed' | 'not-observed';
};
