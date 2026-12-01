import type { StatusRole } from '../Status';

/** A way rows differ that a search can be narrowed by (a group, a zone): `key` is the key of the rows' `values`, `label` is what a person calls it. */
export type PagedPickerDimension = {
  readonly key: string;
  readonly label: string;
};

/** A narrowing by one dimension: the rows whose value for `key` is one of `values`, or, with `not`, is none of them. A row with no value for the key fails a positive filter and passes a negated one. */
export type PagedPickerFilter = {
  readonly key: string;
  readonly values: readonly string[];
  readonly not?: boolean | undefined;
};

/** A state a row can be in, as the picker draws it: the word, and the role that fixes its glyph (the kit's `Status` roles), so a state is never colour alone. */
export type PagedPickerState = {
  /** What a row's `state` and the state filter name. */
  readonly id: string;
  readonly label: string;
  readonly role: StatusRole;
  /** The state is waiting to start: the clock instead of the loader, for the role `progress`. */
  readonly queued?: boolean | undefined;
};

/** One row of the catalog. Immutable: the picker keeps the object and compares it by `id`. */
export type PagedPickerRow = {
  /** Unique in the catalog and the same for the life of the row: what the selection names, and the row's key. */
  readonly id: string;
  /** What the row is called. A search of text reads it. */
  readonly label: string;
  /** The row's value for each dimension, by the dimension's key. The row says them in the order of the picker's `dimensions`; a search of text reads them too. */
  readonly values?: Readonly<Record<string, string>> | undefined;
  /** The row is in the default set: a rule that selects the defaults covers it. Absent: it is not. */
  readonly default?: boolean | undefined;
  /** The `id` of the row's state, one of the picker's `states`. Absent: the row has none to say. */
  readonly state?: string | undefined;
  /** Why the row is in its state ("limit 20 reached", a cause): the row's tooltip says it after the state. */
  readonly note?: string | undefined;
  /** A figure at the trailing end of the row, in the caller's words ("1,204 lines"). */
  readonly figure?: string | undefined;
};

/** What the catalog is asked for: the rows that match the text, every filter and one of the states. */
export type PagedPickerQuery = {
  readonly text: string;
  readonly where: readonly PagedPickerFilter[];
  /** The ids of the states a row may be in; none: any state. */
  readonly states: readonly string[];
};

/** A page of rows is asked for by the query and the cursor the previous page gave (absent for the first). */
export type PagedPickerRequest = PagedPickerQuery & { readonly cursor: string | undefined };

/** A value of a dimension, with how many rows have it when the catalog knows. */
export type PagedPickerFacetValue = {
  readonly value: string;
  readonly count?: number | undefined;
};

/** The values of one dimension among the rows that match every filter but its own. At most twenty come with the first page, the most frequent first. */
export type PagedPickerFacet = {
  readonly key: string;
  readonly values: readonly PagedPickerFacetValue[];
  /** The dimension has more values than listed: `loadFacetValues` pages through all of them. */
  readonly more: boolean;
};

export type PagedPickerPage = {
  readonly rows: readonly PagedPickerRow[];
  /** The cursor of the next page; absent on the last. */
  readonly next?: string | undefined;
  /** How many rows the catalog has, and how many match the query: optional, a catalog that is paged by its provider may not know them. They come with the first page. */
  readonly total?: number | undefined;
  readonly matching?: number | undefined;
  /** The values of each dimension, with counts. They come with the first page. */
  readonly facets?: readonly PagedPickerFacet[] | undefined;
};

/** The values of a dimension are asked for by the dimension, a text they must contain (case-insensitive) and the cursor the previous page gave. */
export type PagedPickerFacetRequest = {
  readonly key: string;
  readonly text: string;
  readonly cursor: string | undefined;
};

export type PagedPickerFacetPage = {
  readonly values: readonly PagedPickerFacetValue[];
  readonly next?: string | undefined;
};

/** What a search says, kept as a rule: every part that is set must match. */
export type PagedPickerRule = {
  /** Only the rows that are in the default set. */
  readonly defaultsOnly?: boolean | undefined;
  /** A case-insensitive substring of the row's label, id or one of its values. */
  readonly text?: string | undefined;
  readonly where?: readonly PagedPickerFilter[] | undefined;
};

/**
 * What is chosen: the rows any rule covers, and the rows named in `include`, and never the rows in `exclude`. A choice with no rule is fixed: only the rows it names are in it.
 * A choice with nothing in it chooses nothing.
 */
export type PagedPickerSelection = {
  readonly rules: readonly PagedPickerRule[];
  readonly include: readonly string[];
  readonly exclude: readonly string[];
};

/** What an Apply reports. */
export type PagedPickerResult = {
  readonly selection: PagedPickerSelection;
  /** The limit the field holds; absent when the picker has no limit field. */
  readonly limit: number | undefined;
};

/** A number the choice is held to, and the bounds the field accepts. */
export type PagedPickerLimit = {
  /** What the field is for, as its accessible name ("Streams at once"). */
  readonly label: string;
  readonly value: number;
  readonly min: number;
  readonly max: number;
};

/** An action in the footer that sets the limit to a higher number: pressing it fills the field, and Apply reports it. */
export type PagedPickerRaise = {
  /** What the action says ("Raise limit to 100"). */
  readonly label: string;
  readonly value: number;
};
