// The log view's vocabulary: what it reads from a feed, and what it keeps.
//
// The feed is a STRUCTURAL type. The kit knows nothing of the runtime or the host (design D2.3): `LogFeed` is the smallest shape the view needs, written
// to match the store that `openSignalLogs` returns in `@omniviewdev/runtime/ui/v2`: that session satisfies it as it is,
// and the host proves it with `satisfies LogFeed` where it hands one over. A change to either side that breaks the match is a type error there.
//
// The lines come as they are to be read: in their order, with the level of each and the places to color. What a feed of several sources is beyond that is in a few words (components/LogView/README.md has the rest): the host may hide sources
// (`LogView`'s `hiddenSources`), whose lines stay held, and a source's hue goes by the first of the feed's `dimensions` that varies across its sources, one hue to each value. The column says the values of the dimensions that vary; the full label is for
// the tip and the copy.

import type { VisualRef } from '../shared/visualRef';

/**
 * How serious a line is, as a feed says it: the six steps of the severity scale (`SEVERITIES`), in logs' own words, so a feed's `warn` is the scale's `warning`. The view reads no level from a text.
 */
export type LogFeedLevel = 'trace' | 'debug' | 'info' | 'warn' | 'error' | 'fatal';

/**
 * Where a line says it comes from: the source's current output, the output of an instance that has gone (`previous`), or the log engine's own words about a source (`system`: it restarted, it failed). A `system` line is an
 * ordinary row of the source it names, and is hidden with it.
 */
export type LogFeedOrigin = 'current' | 'previous' | 'system';

/** One line of a feed. Immutable: the view keeps the object and compares it by identity. */
export type LogFeedLine = {
  /** The line's number in its stream, from 1, in the order that they are shown. A jump is a gap: the lines between are lost. */
  readonly seq: number;
  /**
   * The id of the source the line came from (`orders-api/app`: the thing and the part of it that wrote the line); '' when it names none. The same string for every line of a source. The view tells sources
   * apart, with a column and a hue, only when it has heard of more than one; a line that names none is no source.
   */
  readonly source: string;
  /** When the line was written, as the RFC 3339 text the backend sent; '' when it has no time for it. */
  readonly timestamp: string;
  /**
   * When the line was written, in microseconds since the Unix epoch, from a feed that has the number. It is then what the view orders the line by and what its clock says, and `timestamp` may be ''. Absent: the view reads `timestamp`.
   */
  readonly atUs?: number | undefined;
  /** The line as a person reads it, with no escape in it: the colors of its writer are in `spans`. A producer that has only the line as it was written pushes it into a feed that reads it (`createPushLogFeed`). */
  readonly text: string;
  /** The level of the line; undefined when it says none. */
  readonly level: LogFeedLevel | undefined;
  /** The places of the text that stand out, and what each is, as the host writes them (`log/spans.ts` reads them). Absent: the text is drawn plain. */
  readonly spans?: string | undefined;
  /** Where the line comes from. Absent: `current`. */
  readonly origin?: LogFeedOrigin | undefined;
  /** The line is a word of the log between its lines, and none of them: the lines of a source that joined later follow. It is drawn as a marker, and goes with its source when that is hidden. */
  readonly marker?: boolean | undefined;
};

/** What one `read` returns. */
export type LogFeedBatch = {
  /** At most the `max` asked for, oldest first, in the order that they are shown. Empty while the feed is paused or closed, or when nothing is held. */
  readonly lines: readonly LogFeedLine[];
  /** How many lines are lost between the previous batch and `lines[0]`. */
  readonly dropped: number;
  /** How many lines are still held after this batch. A reader that stopped at `max` reads again while this is above 0. */
  readonly held: number;
  /** These are the first lines of another log: the view lets go of those that it has. */
  readonly fresh?: boolean | undefined;
};

/** Where a feed is. `paused` while its reads are held (the source goes on sending); `ended` and `failed` are final. */
export type LogFeedState = 'starting' | 'streaming' | 'paused' | 'ended' | 'failed';

/** Why a feed failed: where, and one sentence to show. */
export type LogFeedCause = {
  readonly stage: 'create' | 'session' | 'source';
  /** The failing source, for stage `source`. */
  readonly source?: string | undefined;
  /** One sentence: the source's own words. */
  readonly message: string;
};

/**
 * What a source is doing, as a feed says it. `waiting` is selected and held back by a limit, `pending` is not openable yet, `available` is known and not selected. A source that is `available` is in the feed's
 * catalog and not one of the log's sources: the view does not count it (no Source column, no hue) until its state moves on or a line names it.
 */
export type LogFeedSourceState =
  | 'available'
  | 'waiting'
  | 'pending'
  | 'connecting'
  | 'streaming'
  | 'reconnecting'
  | 'ended'
  | 'failed'
  | 'removed';

/**
 * Where a source stands in the replay of the lines it already held when its stream opened, as its producer says it: `replaying` until it says the replay is over, `live` from then on, `unknown` when it
 * will say nothing about it.
 */
export type LogFeedSourceReplay = 'replaying' | 'live' | 'unknown';

/** A key the sources of a feed vary by, as a feed declares it: `{ key: 'group', label: 'Group' }`. */
export type LogFeedDimension = {
  /** The key of the values in `LogFeedSource.labels`. */
  readonly key: string;
  /** What a person calls the dimension (a picker's facet): text. */
  readonly label: string;
};

/** A source a feed follows, as the feed lists it. */
export type LogFeedSource = {
  /** What a line's `source` says. */
  readonly id: string;
  /**
   * The full name of the source: what its tooltip, a copy and the marker of a source that joined late say. The id when the feed gives none. The Source column says the values of the dimensions that vary (see
   * `labels`), and this name for a source that has no such value.
   */
  readonly label?: string | undefined;
  /** What the source is doing now. Absent: the feed does not say, and the view takes the source to be followed. */
  readonly state?: LogFeedSourceState | undefined;
  /** The producer's last word about the source: why it waits, the attempt to reconnect, the failure. */
  readonly message?: string | undefined;
  /**
   * The values the source has for the dimensions its feed's sources vary by (a group and a part of it, a host), keyed by dimension (`LogFeedDimension.key`). The first dimension that varies across the sources the
   * view has heard of gives each value a hue (when its first source delivers a line), and the values of the dimensions that vary are what the Source column says, in the order of the dimensions. Absent or empty: the
   * source has none, and the view says its name and gives it a hue of its own.
   */
  readonly labels?: Readonly<Record<string, string>> | undefined;
  /** Where the source stands in its replay. Absent: the feed does not say. */
  readonly replay?: LogFeedSourceReplay | undefined;
  /**
   * What a source is drawn as where it is a control of its own: the glyph beside its name in a chip of the strip (`SourceChips`) and in a row of the picker (`PagedPicker`), read from the host's visual store (`ResourceGlyph`). The VIEW never
   * reads it: a row of the log says the source's words and its hue and nothing else (a glyph in each of thousands of lines would cost every one of them), so it is no part of the source's tag. Absent: the source has none.
   */
  readonly visual?: VisualRef | undefined;
};

/** The status of a feed. The SAME object until something in it changes: it is what `useSyncExternalStore` compares. */
export type LogFeedSnapshot = {
  readonly state: LogFeedState;
  /** True from `pause()` to `resume()`, whatever `state` says. */
  readonly paused: boolean;
  /** Why the feed failed; undefined unless `state` is `failed`. */
  readonly cause: LogFeedCause | undefined;
  /**
   * True once, and for good, what the feed gave may no longer be shown: access to it ended. A view lets go of every line, the names of its sources and every copy it handed out, at once and without a frame. A feed that says it holds nothing of its own any more.
   */
  readonly revoked?: boolean | undefined;
  /**
   * The sources the feed has heard of, in the order it heard of them. A feed that follows several lists them here, so the view has the column before a second source speaks; a feed that lists none is
   * read from its lines. The runtime's session lists them (`LogSessionSnapshot.sources`), and what it lists satisfies this as it is.
   *
   * The listing may be only part of the producer's catalog: a catalog of more than 50 sources lists only the ones that are selected (LOGS-MS 3.5). A strip of sources (`SourceChips`) needs the size of the whole catalog
   * then (its `total`, which the feed's summary carries): without it the strip reads the listing as all the sources there are, and draws the chips of a few of them where it should lead to the picker of the rest.
   */
  readonly sources?: readonly LogFeedSource[] | undefined;
  /**
   * The keys the feed's sources vary by, in the order that matters: the first that varies across the sources decides the hue (one hue to a value) and comes first in what the Source column says. Absent: the order is
   * the key order of the `labels` of the first source that has some, and then of the sources after it.
   */
  readonly dimensions?: readonly LogFeedDimension[] | undefined;
  /** The first lines wait for the sources that were there at the start to catch up with what they held: how many have, of how many. The view says so in the place of the lines. Absent: nothing waits. */
  readonly opening?: { readonly ready: number; readonly of: number } | undefined;
};

/** The feed's counters. They change with every batch and are not part of the snapshot. */
export type LogFeedStats = {
  /** Lines accepted since the feed opened, dropped ones included. */
  readonly received: number;
  /** Lines dropped because the feed was full. */
  readonly dropped: number;
  /** Lines held now, waiting for `read`. */
  readonly held: number;
  /**
   * The lines a rate may be made of: those the source says are live, counted when the feed ACCEPTED them (dropped ones included, and whether or not the view has read them), so a view that is away or slow does not
   * change it. A line the source flags as part of a replay (what it already held when the stream opened) is not live, and nor is a line of a source that has not yet said its replay is over. It only goes up. The view
   * tells the strip's rate from it and the clock, and reads no line's time and no gap to work one out: what is live is the source's to say, and a feed that is told nothing says nothing. `undefined` (or absent: a feed
   * written before this member) while it has no count (the sources are replaying, or the source never says): the strip then shows no rate, which is not 0.0 (a source that writes nothing).
   */
  readonly live?: number | undefined;
};

/** A name in a line and its value. */
export type LogFeedField = {
  /** The name as the line has it; for a member of an object in the line, the path to it (`http.status`). */
  readonly name: string;
  readonly value: string;
  /** The color of the value, numbered as in `LogFeedLine.spans`. 0 is none. */
  readonly color: number;
};

/** What one line says, as its feed reads it. */
export type LogFeedLineDetail = {
  /** What the line is written as: `json`, `logfmt`, `klog`, `access`; anything else is plain text. */
  readonly format: string;
  /** What the line tells a person; '' for a line that has no message. */
  readonly message: string;
  /** In the order of the line. */
  readonly fields: readonly LogFeedField[];
  /** Not all of the line is in the fields: it is over a bound of the feed. */
  readonly cut: boolean;
};

/** How many lines of a log were written when. */
export type LogFeedCounts = {
  /** When the first step begins, in microseconds since the Unix epoch. */
  readonly fromUs: number;
  /** How long a step is, in microseconds. */
  readonly stepUs: number;
  /** A step after another with no gap, up to the newest line: how many lines there are of each level, by its rank (1 `trace` to 6 `fatal`), and first of those that have none. Empty when no line has a time. */
  readonly steps: ReadonlyArray<readonly number[]>;
};

/**
 * The lines of one session, at the view's pace. `subscribe` and `getSnapshot` are the two functions `useSyncExternalStore` takes; `read` is how lines
 * come out. The listener runs when `getSnapshot()` changed and, once, when held lines became readable after a `read`: it must schedule a read, not do one.
 */
export type LogFeed = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => LogFeedSnapshot;
  /** Takes up to `maxLines` held lines out of the feed, oldest first. Only one reader may read a feed. */
  readonly read: (maxLines: number) => LogFeedBatch;
  readonly stats: () => LogFeedStats;
  /** Holds reads: `read` returns nothing and lines go on being held (and dropped past the feed's bound) until `resume()`. */
  readonly pause: () => void;
  /** Lets reads through again. */
  readonly resume: () => void;
  /** Whether a view looks: one says so when it begins and when it leaves. A feed whose producer keeps the lines need not send them while none does. Absent: the feed has no use for it. */
  readonly show?: ((looked: boolean) => void) | undefined;
  /** What the line of a number (`LogFeedLine.seq`) says: the details of a line show it. Undefined for a line that the feed's producer does not hold any more. Absent: the details of a line are what the view has of it. */
  readonly readLine?: ((seq: number) => Promise<LogFeedLineDetail | undefined>) | undefined;
  /**
   * Counts the lines that the feed's producer holds by their time and level, from the line of the number `from` on and without those of the sources `hidden` (their ids): the strip over the lines draws it, and the view asks again as lines come, at most
   * once a second. Absent: the view has no such strip.
   */
  readonly countLines?:
    | ((from: number, hidden: readonly string[]) => Promise<LogFeedCounts>)
    | undefined;
};

/** The levels the view tells apart: the six a feed says, each with a glyph, a word and a tone of its own (`log/level.ts`). A line that says none counts as `info` for the level filter. */
export type LogLevel = LogFeedLevel;

/**
 * Which clock a log shows its lines' times in: `local`, the viewer's own, or `utc`. The mock shows local time and offers UTC as a display option (shell-panel.js 1572 `ts: 'local'`, 2666 the Timestamps option);
 * its third choice, Hidden, comes with the toolbar that offers the choice.
 */
export type LogTimestamps = 'local' | 'utc';

/** The categorical palette for log sources. */
export type LogHue = 'red' | 'green' | 'amber' | 'blue' | 'purple' | 'cyan' | 'gray';

/** ANSI text uses a separate palette, with distinct colors for the bright codes. */
export type AnsiHue = LogHue | `bright-${Exclude<LogHue, 'gray'>}`;

/** What a place in a line is, for the color that it has: the roles of the syntax colors of the theme, and the level of the line. */
export type LogSyntax =
  | 'key'
  | 'string'
  | 'number'
  | 'keyword'
  | 'variable'
  | 'comment'
  | 'operator'
  | 'level';

/** A run of a line's text with one paint: what the host found it to be, or the color and weight that its writer chose. */
export type PaintedRun = {
  readonly text: string;
  readonly syntax?: LogSyntax | undefined;
  readonly hue?: AnsiHue | undefined;
  readonly bold?: boolean | undefined;
};

/** A line of the log as the view keeps it. Immutable, made once at ingest; rows compare it by identity (HLT-2). */
export type LineEntry = {
  readonly kind: 'line';
  /** The entry's ordinal in this view, from 1 and never reused: stable while older entries are evicted, so a row, a selection and a match are named by it. */
  readonly n: number;
  readonly seq: number;
  readonly source: string;
  readonly timestamp: string;
  readonly atUs?: number | undefined;
  /** The text: what the view searches, copies and measures. */
  readonly text: string;
  readonly level: LogLevel | undefined;
  /** The places to color, as the feed gave them; undefined for none. */
  readonly spans?: string | undefined;
  /** The interned index of the line's source in this view (the order the view heard of its sources in, from 0): what a filter by source and the per-source counters are keyed by. Undefined for a line that names none. */
  readonly sourceIndex?: number | undefined;
  /** The line is the log engine's own words about a source (the feed gave it the origin `system`: it restarted, it failed, it was removed), and not a line the source wrote. True or undefined: an export says which it is. */
  readonly system?: boolean | undefined;
};

/** Lines the feed dropped between two batches: a marker where they would have been. */
export type GapEntry = { readonly kind: 'gap'; readonly n: number; readonly dropped: number };

/** A row that says something of the log and is no line of it: a source joined after the log began, and its replay follows as one block. It goes with its source when the source is hidden. */
export type MarkerEntry = {
  readonly kind: 'marker';
  readonly n: number;
  readonly text: string;
  /** The interned index of the source the marker is about, as on a line. */
  readonly sourceIndex?: number | undefined;
};

export type LogEntry = LineEntry | GapEntry | MarkerEntry;
