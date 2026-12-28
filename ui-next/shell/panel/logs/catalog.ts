import type { LogFeedSourceState } from '@omniviewdev/kit';

// The catalog of the sources of a Logs session, as the host reads it from a feed (LOGS-MS section 3.5): the sources a feed may stream are more than it can hold, so it is asked for a page of them at a time, and told which of them to
// stream. These are the host's own words for what a plugin's `LogFeedSourcesV1` says (plugins/contract/v1.ts): the same shapes, written again because the shell never imports the contract, and kept from drifting by a type test
// (plugins/contract/logFeedSources.test.ts). Nothing here names a kind of resource or a dimension: a source is an id, a label, the values of the dimensions the feed declares, and a state.

/** A narrowing by one dimension (a key of the sources' `labels`): the sources whose value for `key` is one of `values`, or, with `not`, is none of them. A source with no value for the key fails a positive filter and passes a negated one. */
export type LogSourceFilter = {
  readonly key: string;
  readonly values: readonly string[];
  readonly not?: boolean | undefined;
};

/** What a search says, kept as a rule: a source matches it when it satisfies every part that is set. */
export type LogSourceRule = {
  /** Only the sources inside the feed's default rule. */
  readonly defaultsOnly?: boolean | undefined;
  /** A case-insensitive substring of the source's label, id or one of its values of a dimension. */
  readonly text?: string | undefined;
  readonly where?: readonly LogSourceFilter[] | undefined;
};

/**
 * Which sources of a session stream: the sources any rule matches, and the ones named in `include` (pinned), and never the ones in `exclude`. A selection with no rule is fixed: sources that join the catalog later are not
 * selected. A source is named by the id its lines and its listing carry.
 */
export type LogSourceSelection = {
  readonly rules: readonly LogSourceRule[];
  readonly include: readonly string[];
  readonly exclude: readonly string[];
};

/** What a session streams when nothing was chosen: the sources inside the feed's default rule (D5). A session that is opened for the first time has it, and a feed that is not told another selection starts with it. */
export const DEFAULT_SELECTION: LogSourceSelection = {
  rules: [{ defaultsOnly: true }],
  include: [],
  exclude: [],
};

/** What a page of the catalog is asked for: the sources that match the text, every filter and one of the states. */
export type LogSourceQuery = {
  readonly text?: string | undefined;
  readonly where?: readonly LogSourceFilter[] | undefined;
  /** The states a source may be in; none: every state but `removed`. */
  readonly states?: readonly LogFeedSourceState[] | undefined;
  /** How many sources a page holds, from 1 to 200. */
  readonly limit?: number | undefined;
};

/** A source of the catalog, as a page lists it. */
export type LogSourceRow = {
  readonly id: string;
  readonly label: string;
  readonly labels: Readonly<Record<string, string>>;
  readonly state: LogFeedSourceState;
  readonly message?: string | undefined;
  readonly code?: string | undefined;
  readonly waitingReason?: string | undefined;
  /** The selection takes the source: it streams or waits for a slot. */
  readonly selected: boolean;
  /** The selection names the source. */
  readonly pinned: boolean;
  /** What kind of source it is, as its feed names it. The host does not read it. */
  readonly kind?: string | undefined;
  /** The source is inside the feed's default rule. */
  readonly default: boolean;
  /** What the feed gave the source to be drawn by: the keys of the window's visual store (the source's own and its type's). The picker draws it before the label; a line of the log never does. Absent: the source has none. */
  readonly visual?:
    | { readonly visual?: string | undefined; readonly type?: string | undefined }
    | undefined;
};

/** A value of a dimension, with how many sources have it when the feed knows. */
export type LogFacetValue = { readonly value: string; readonly count?: number | undefined };

/** The values of one dimension among the sources that match every filter but its own: at most twenty, the most frequent first. */
export type LogFacet = {
  readonly key: string;
  readonly values: readonly LogFacetValue[];
  /** The dimension has more values than listed: `facetValues` pages through all of them. */
  readonly more: boolean;
};

/** A page of the catalog, in label order and then id. */
export type LogSourcePage = {
  readonly sources: readonly LogSourceRow[];
  /** The cursor of the next page, to give back with the same query; absent on the last. */
  readonly next: string | undefined;
  /** The revision of the catalog the page was read at. The host does not read it: it reads the summary's revision. */
  readonly revision?: number | undefined;
  /** How many sources the catalog holds, and how many match the query; absent when the feed does not know. They come with the first page. */
  readonly total?: number | undefined;
  readonly matching?: number | undefined;
  /** The values of each dimension, with counts. They come with the first page. */
  readonly facets?: readonly LogFacet[] | undefined;
};

/** A page of the values of one dimension, in value order. */
export type LogFacetValuePage = {
  readonly values: readonly LogFacetValue[];
  readonly next: string | undefined;
};

/** What a new selection did: the revision it produced (a summary with this revision or a later one reflects it) and the limit after the feed clamped it. */
export type LogSelectionResult = { readonly revision: number; readonly limit: number };

/** The calls that page the catalog of a session and change its selection. A call that takes a signal is cancelled when the signal aborts, and rejects with its reason. */
export type LogSourceCatalog = {
  /** One page of the catalog: the sources that match the query, from the cursor the previous page gave (undefined for the first). */
  readonly list: (
    query: LogSourceQuery,
    cursor: string | undefined,
    signal?: AbortSignal,
  ) => Promise<LogSourcePage>;
  /** One page of the values of a dimension that hold `text`, from a cursor (undefined for the first). */
  readonly facetValues: (
    key: string,
    text: string,
    cursor: string | undefined,
    signal?: AbortSignal,
  ) => Promise<LogFacetValuePage>;
  /** Replaces the selection, and the limit unless it is left out. It answers the revision it produced and never waits for output. */
  readonly select: (selection: LogSourceSelection, limit?: number) => Promise<LogSelectionResult>;
};
