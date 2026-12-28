// The model of the log view: one object that reads a feed at the view's pace, keeps the buffer, its filtered view, the search, follow and selection, and
// says what the list must draw in ONE immutable snapshot that is published at most once per animation frame.
//
// Why it is not React state. A stream is 1,000 to 50,000 lines a second; React's commit is bounded by the frame rate, not the line rate, only when the
// lines never pass through it one at a time. So the lines go: feed -> `read(max)` in a frame -> entries made once -> the buffer; and only the SNAPSHOT
// (a count, a window of rows, a few flags) reaches React, through `useSyncExternalStore`. That is what the old viewer's `useLogBuffer` did with a ref and
// a version (HLT-4), kept: no copy per append, one pending frame, O(batch) per append, memory bounded.
//
// The frame. Lines held by the feed wake the model, which asks for one frame (never one per wake-up); the frame reads slices of 2,000 lines until the feed
// holds none or the frame's budget is spent (a backlog of 100,000 lines is read over frames, never in one: HLT-6), runs one slice of the search, and
// publishes if anything changed. A paused feed reads nothing and publishes nothing; the strip's clock still runs (it tells how many lines the feed holds), and a frame it asks
// for reads nothing. A feed that ends or fails while paused is let through (see `frame`): its last lines are the ones a reader needs.
//
// Follow (HLT-9). While following, the window of rows is derived from the COUNT (the last rows of the log), never from the scroll offset, so a flush
// does not depend on a scroll event that has not arrived yet; the list is asked to pin to the end with a scroll command after each commit, and the scroll
// event that pin causes is recognised as the list's own (`applied`) and is not mistaken for the reader.
//
// Scroll commands. The model never touches the DOM. When the list must move (pin to the end, show a match, keep a reader on the same line when the head
// goes) the snapshot carries a command with a new id; the list applies each id once, in a layout effect, and says where it landed.
//
// Wrap (LOGS-MS D11). With `wrap` the rows are not one height: a long line takes the rows its characters make at the columns of the message cell, computed, and the places that asked a multiplication (how far down a row is, which
// row is at an offset, how many rows a page is, how high the content is) ask the layout (`wrapLayout.ts`, a prefix-sum index over the heights, O(log n)). A reader scrolled back keeps the line they were looking at, and how far into it,
// across a change of width, density or filter, a head that goes, a line the DOM measured or the reader expanded. Without it none of that is made, and every number is the one it was.
import { makeLineEntry } from './entry';
import { LineBuffer } from './lineBuffer';
import { LineSearch, type SearchOptions, type SearchStatus } from './lineSearch';
import { LineView } from './lineView';
import { OpeningHold, type OpeningProgress } from './openingHold';
import { OrderStage, type StageSink } from './orderStage';
import { matchRanges } from './runs';
import { SourceCounters, type LogSourceCounts } from './sourceCounts';
import { LogSources, NO_VALUES, type SourceMemory, type SourceTag } from './sources';
import { drawnText } from './structured';
import { formatStamp, lineInstant, timeText } from './time';
import type {
  LogEntry,
  LogFeed,
  LogFeedBatch,
  LogFeedState,
  LogLevel,
  LogTimestamps,
} from './types';
import { BOTTOM_EDGE, windowOf, windowOfPx, type RowWindow } from './window';
import { WrapLayout, type RowShape, type WrapMetrics } from './wrapLayout';

/** The most entries a view keeps unless it is told otherwise: the cap of the old viewer (HLT-4, MNR-L2). */
export const DEFAULT_MAX_LINES = 100_000;
/** Lines of a feed read at a time: the slice that bounds one `read`, and so one allocation. */
export const READ_SLICE_LINES = 2000;
/** What a frame may spend reading the feed before it leaves the rest to the next frame, in ms. */
export const FEED_BUDGET_MS = 4;
/** What a frame may spend scanning for a search before it leaves the rest to the next frame, in ms. 2, not 3: the frames of a search measured 4 to 6 ms in WebKit and once 8.24 (budget B5: 8). */
export const SEARCH_SLICE_MS = 2;
/** Rows mounted beyond the viewport on each side (HLT-1 measured 30 against the table's 10: 30 was not faster by more than the noise). A list that wraps counts it in px, as many as this many rows of the density's height. */
export const OVERSCAN_ROWS = 10;
/** The window moves in steps of this many rows (T-02). */
export const RANGE_STEP = 4;
/** How often the strip's numbers may change on screen, in ms. */
export const STATS_INTERVAL_MS = 250;
/** The window over which the rate of a feed is told, in ms (the mock's three seconds). */
const RATE_WINDOW_MS = 3000;
/** A scroll event this close to the place the list was asked to go is the list's own (sub-pixel layout and rounding), in px. */
const OWN_SCROLL_TOLERANCE = 3;
/** Lines the model lets the stage release between two readings of the clock, so that the work of a merge is counted against the budget of a frame (FEED_BUDGET_MS). */
const RELEASE_CHUNK_LINES = 500;

/** Where a reader who is scrolled back is, for a change of the rows to put them back: the ordinal of the line first in view, and how far into it, in px. */
type Anchor = { readonly ordinal: number; readonly within: number };

export type ViewModelOptions = {
  /** The most entries the view keeps; older ones are dropped and counted (HLT-4: 100,000). */
  readonly maxLines: number;
  readonly now?: (() => number) | undefined;
  /** Runs `callback` at the next animation frame; returns what cancels it. */
  readonly schedule?: ((callback: () => void) => () => void) | undefined;
  /** Runs `callback` after `ms`; returns what cancels it. */
  readonly timer?: ((callback: () => void, ms: number) => () => void) | undefined;
  /**
   * The list wraps its long lines (LOGS-MS D11): the rows are then not one height, and the model keeps a layout of their heights, computed from the characters of each line and the columns of the message cell, which the list tells it (`setWrapMetrics`).
   * Default false: every row is the density's height, and nothing is made for wrap.
   */
  readonly wrap?: boolean | undefined;
  /** The most px the rows of a wrapped list are together (default `WRAP_MAX_HEIGHT`, which the engines can scroll); a seam for tests. */
  readonly wrapMaxHeight?: number | undefined;
  /** What the view of the feed before this one knew of the sources (`LogViewModel.sourceMemory`): the feed of a log that is read again is another feed of the same log, and its sources keep the words they had. Default: none. */
  readonly earlier?: ReadonlyMap<string, SourceMemory> | undefined;
};

/** A range of lines by ordinal. The focus is the line that moves with the arrow keys; the anchor stays. */
export type Selection = { readonly anchor: number; readonly focus: number };

/** A move the list must make. Each command has an id that was not used before; the list applies each once. */
export type ScrollCommand = { readonly id: number; readonly top: number | 'end' };

/** What a list reports with its scroll offset: the height of its box and of its content, in px, as the browser has them now. */
export type ScrollGeometry = { readonly clientHeight: number; readonly scrollHeight: number };

export type SearchSnapshot = {
  readonly options: SearchOptions;
  readonly status: SearchStatus;
  /** Lines with a match found so far. */
  readonly count: number;
  /** The pattern to mark matches with; null while there is no usable query. */
  readonly pattern: RegExp | null;
  /** The ordinal of the line of the current match; 0 when there is none. */
  readonly current: number;
  /** The place of the current match among the matches, from 1; 0 when there is none. */
  readonly position: number;
  /**
   * A bound stopped the scan: the count is not all of them, and with a count of none the log was not all searched. The cap on matches lifts when eviction takes
   * held matches away and the scan goes on; the carried engine's time guard (a slow pattern) does not lift until the query or the filter changes.
   */
  readonly capped: boolean;
  /** The written lines are searched and the drawn ones still are: the count may grow. */
  readonly deepening: boolean;
};

/** What a list that wraps its lines draws with (D11): how high the rows are together, where the mounted rows begin, and the columns the text is drawn in. */
export type WrapSnapshot = {
  /** How high all the rows are together, in px: the height of the block the mounted rows sit in. */
  readonly height: number;
  /** How far down the first mounted row is, in px. */
  readonly top: number;
  /** The columns of the message cell: whole character cells, which the text is drawn at; 0 while the list has not been told them, and no row is mounted then. */
  readonly columns: number;
  /** The most rows a line that is cut shows: 50, or fewer when the rows would be taller than an engine scrolls. Says so to a reader (the strip's note), as `wrapCap()` does. */
  readonly cap: number;
  /** A number that moves when what the DOM said of the lines is no longer true (the columns, the character cell or the line height changed): a row that was measured measures again. */
  readonly epoch: number;
  /** A mounted row holds a line that nobody has measured at these columns: the list measures it (`measureRows`) in the layout phase of the commit that mounted it. */
  readonly measure: boolean;
};

/** One row of the window: the entry, and whether the search found a match in it. Made when the snapshot is, so a render reads no mutable state. */
export type ViewRow = {
  readonly entry: LogEntry;
  readonly hit: boolean;
  /** The tag of the line's source while the view has a source column; undefined without one, and for a line that names none and a marker. The same object for a source until its label changes (HLT-2). */
  readonly source: SourceTag | undefined;
  /** The height, the rows and the control of the row in a list that wraps (D11); undefined for a marker, and for every row of a list that does not. */
  readonly wrap: RowShape | undefined;
};

export type ViewSnapshot = {
  /** A number that rises with every snapshot. */
  readonly version: number;
  /** Rows in the list: the entries the filter shows. */
  readonly count: number;
  /** Lines the view holds, whatever the filter shows: an empty list with lines behind it is a filter, not a quiet log. */
  readonly buffered: number;
  /** The rows to mount, in order, from `window.start` (a wrapped list finds the window in its height index). They are in the snapshot and
   *  not read from the model during render: a render that read them by index would be cached on the window by the compiler, and at the cap (a count that has stopped
   *  growing) it would never draw a new line (T-10). */
  readonly rows: readonly ViewRow[];
  /** The window the rows are those of. */
  readonly window: RowWindow;
  readonly following: boolean;
  readonly selection: Selection | undefined;
  /** The same object until the search changed. */
  readonly search: SearchSnapshot;
  /** The latest command; the list applies it once, by its id. */
  readonly scroll: ScrollCommand | undefined;
  readonly minRank: number;
  /** The view has heard of more than one source (a line named it, or the feed lists it): every row draws its source. Once true it stays true, so the shape of the log never changes under a reader. */
  readonly sourceColumn: boolean;
  /** A line of the log had a level. Once true it stays true, as `sourceColumn` does. An excerpt has no level column until then. */
  readonly leveled: boolean;
  /** A line of the log had a time. Once true it stays true. An excerpt has no time column until then. */
  readonly timed: boolean;
  /**
   * The first screen is held until the sources that were started at open have caught up (LOGS-MS 4.2): how many have, of how many. Undefined once it is shown, and for a log that holds nothing for it. While
   * it is set the list has no row, and says "Loading the latest lines of N of M sources".
   */
  readonly opening: OpeningProgress | undefined;
  /** The sources the reader hides hold every line the view has (and it holds some): the list is empty because of them, and the way back is to choose which sources show. */
  readonly sourcesHidden: boolean;
  /** The tag of every source that has one (its hue and what the Source column says of it), by id. The same map until a tag changes: what the strip of sources reads, so that a chip and a row of one source agree. */
  readonly sourceTags: ReadonlyMap<string, SourceTag>;
  /** What the Source column says of each source that has words to say, by id (a source that has a tag, and one that an earlier view of the log heard of): what the chips of the strip say. The same map until a text changes. */
  readonly sourceWords: ReadonlyMap<string, string>;
  /** The list wraps its lines (D11): how high its rows are together and where its window begins, in px. Undefined for a list of one row height, which is windowed by its count. */
  readonly wrap: WrapSnapshot | undefined;
};

/** What the strip says. A new object only when a number changed. */
export type StatsSnapshot = {
  /** Lines the view shows after the level filter. */
  readonly shown: number;
  /** Lines the view holds. */
  readonly total: number;
  /**
   * Lines a second that the FEED made over the last three seconds, to a tenth: the lines its producer says are live (`LogFeedStats.live`: not flagged replay, from a source whose replay is over) over the wall
   * clock, counted when the feed accepted them and not when the view read them or appended them in a frame, so a catch-up of lines the feed held while the view was away is not read as live (L1). `undefined`
   * while the feed has no such count (its sources are replaying, or it never says): the rate is not known, which is not a source that writes nothing (0).
   */
  readonly rate: number | undefined;
  /** Lines the feed holds back (a paused feed). */
  readonly held: number;
  /** Lines that came while the reader was scrolled back. */
  readonly unseen: number;
  /** Lines that were dropped and are not in the view: the ones the view evicted to stay within its bound and the ones the feed dropped before the view read them. */
  readonly dropped: number;
  /** Of `dropped`, the lines the feed dropped for want of room before the view read them (the view was not reading, or was too slow): they were never shown. */
  readonly unread: number;
  /** The most lines the view keeps, for the note that says what `dropped` is made of. */
  readonly capacity: number;
  /** The most characters of line text the view holds, where that bound and not `capacity` is what last pushed lines out; for the same note. */
  readonly charBound: number | undefined;
};

/** A move of the active line: by rows, by a page, or to an end. */
export type ActiveMove = number | 'home' | 'end' | 'pageUp' | 'pageDown';

/**
 * What a control beside the view reads of it (P1b-4a: the toolbar's Follow, Pause, Clear and Copy). A handful of facts and no count that a line changes, so a control that reads them is drawn again
 * when one changes and not once a frame: a stream of 10,000 lines a second moves none of them after its first lines.
 */
export type LogViewState = {
  /** The view follows the end of the log. */
  readonly following: boolean;
  /** The list draws at least one line (after the level filter). */
  readonly drawn: boolean;
  /** The view holds at least one line, whatever the level filter shows: with `drawn` false, the filter hides every one. */
  readonly held: boolean;
  /** The feed's own pause flag, whatever its state says. */
  readonly paused: boolean;
  /** Where the feed is. */
  readonly feed: LogFeedState;
};

/** What the Copy control copies: the lines as plain text, and how many lines that is (a marker is no line). */
export type LogViewCopy = { readonly text: string; readonly lines: number };

/** One row of the list as a file says it (what `LogViewRows.read` gives): the line, the source it is of, and whether it is the log engine's own words. */
export type LogViewRow = {
  /** When the line was written, as the RFC 3339 text the feed gave it; '' for a line that has no time and for a row that is no line. */
  readonly time: string;
  /** The level of the line: the feed's own, or read from its text when the feed gave none; undefined for a line that says none and for a row that is no line. */
  readonly level: LogLevel | undefined;
  /** The id of the source the row is about; '' when it names none. */
  readonly source: string;
  /** The full name of that source, as the listing gives it, else its id; '' when the row names no source. */
  readonly label: string;
  /** The values the listing gave that source of the feed's dimensions, by dimension; empty when it gave none and when the row names no source. */
  readonly labels: Readonly<Record<string, string>>;
  /** What the row says: the line without its escapes; for a row that is no line, its sentence without the dashes Copy sets around it. */
  readonly text: string;
  /** The row is the log engine's and no source's: a line the feed gave the origin `system`, or a sentence the view itself makes (a source that joined after the log began, lines that were dropped). */
  readonly system: boolean;
};

/**
 * The rows of the list, as they were when they were asked for (`LogViewModel.rows`): what a control that writes the log to a file reads a slice at a time, over as many turns of the event loop as it likes. They are the rows Copy writes,
 * with the same filters (the level and the sources the reader hides; a search narrows nothing). A new line, a Clear, a change of filter and the head of the log going to make room change nothing here: the entries are kept, and are immutable.
 * They are kept until the writer lets go of them (`release`), and they hold the entries and what the sources were called, never the view: a writer that is slow pins neither the lines the view evicted since nor the view itself.
 */
export type LogViewRows = {
  /** How many rows there are, a marker row and the row of dropped lines included. It is what it was when the rows were asked for, whatever has been let go of. */
  readonly length: number;
  /** How many of them are lines. It is what it was when the rows were asked for, whatever has been let go of. */
  readonly lines: number;
  /** Rows `from` up to `to` as Copy writes them (`entryText`), a row each, joined by line feeds, in the clock `timestamps` names (the viewer's own by default). Nothing for no row, and for a row that was let go of. */
  readonly text: (from: number, to: number, timestamps?: LogTimestamps) => string;
  /** What rows `from` up to `to` say, an object each. Nothing for no row, and for a row that was let go of. */
  readonly read: (from: number, to: number) => readonly LogViewRow[];
  /**
   * Lets go of the rows before row `to`: what a writer calls when it has written them, so that the entries they were made of can be collected (the ones the view evicted since have no other holder). The rows from `to` on, and the place
   * of every row, stay as they were: the rows let go of read as no row. A number that is 0, past the end, or not more than one given before changes nothing it has not done already; a row is never given back.
   */
  readonly release: (to: number) => void;
  /** The feed has said that these may no longer be shown (`LogFeedSnapshot.revoked`): every read is of no row, and a writer gives up what it has made of them. */
  readonly revoked: () => boolean;
};

const defaultSchedule = (callback: () => void): (() => void) => {
  if (typeof requestAnimationFrame === 'function') {
    const id = requestAnimationFrame(callback);
    return () => {
      cancelAnimationFrame(id);
    };
  }

  const id = setTimeout(callback, 16);
  return () => {
    clearTimeout(id);
  };
};

const defaultTimer = (callback: () => void, ms: number): (() => void) => {
  const id = setTimeout(callback, ms);
  return () => {
    clearTimeout(id);
  };
};

function sameStats(a: StatsSnapshot, b: StatsSnapshot): boolean {
  return (
    a.shown === b.shown &&
    a.total === b.total &&
    a.rate === b.rate &&
    a.held === b.held &&
    a.unseen === b.unseen &&
    a.dropped === b.dropped &&
    a.unread === b.unread &&
    a.capacity === b.capacity &&
    a.charBound === b.charBound
  );
}

/**
 * The text of an entry as it is copied: the clock, the level, the text; a marker as its own sentence. The clock is the one the rows show (`timestamps`: local, or UTC with its Z). With a source `label` (a line that
 * has a source) the label comes after the level and two spaces set it off from the text, as the mock copies a line (shell-panel.js 2062 `lineText`: the clock, the level padded to five, the label, two spaces,
 * the message). The mock names the source of every line it copies, whether or not its Source column shows; a line that names none is copied without a label.
 */
export function entryText(
  entry: LogEntry,
  label?: string,
  timestamps: LogTimestamps = 'local',
): string {
  if (entry.kind === 'gap') {
    return `-- ${gapText(entry.dropped)} --`;
  }

  if (entry.kind === 'marker') {
    return `-- ${entry.text} --`;
  }

  const clock = formatStamp(lineInstant(entry), timestamps);
  if (label !== undefined && label !== '') {
    return `${clock === '' ? '' : `${clock} `}${(entry.level?.toUpperCase() ?? '').padEnd(5)} ${label}  ${entry.text}`;
  }

  return [clock, entry.level?.toUpperCase() ?? '', entry.text]
    .filter((part, index) => part !== '' || index === 2)
    .join(' ');
}

/** What the row of lines the feed dropped says: how many. Copy sets dashes around it. */
function gapText(dropped: number): string {
  return `${dropped.toLocaleString('en-US')} ${dropped === 1 ? 'line' : 'lines'} dropped`;
}

/** What a marker row says when the replay of a source that joined after the log began goes: the source, and how many lines follow it as one block. */
function joinedText(label: string, lines: number): string {
  return `${label} joined: its latest ${lines.toLocaleString('en-US')} ${lines === 1 ? 'line follows' : 'lines follow'}`;
}

/**
 * Whether the feed has said that what it gave may no longer be shown; once said it stays said. It is asked of the feed each time, whether or not a view is reading it, and it holds the feed and never a view, so rows that were handed out can
 * keep it.
 */
function revocationOf(feed: LogFeed): () => boolean {
  let said = false;
  return () => (said ||= feed.getSnapshot().revoked === true);
}

export class LogViewModel {
  private readonly stream: LogFeed;
  private readonly buffer: LineBuffer;
  private readonly view: LineView;
  private readonly search: LineSearch;
  private sources = new LogSources();
  /** Shared with every copy of rows handed out, so that a revocation reaches them without the view holding them. */
  private readonly isRevoked: () => boolean;
  /** What the view held of a feed that may no longer be shown has been let go of. */
  private cleared = false;
  private readonly stage = new OrderStage();
  private readonly opening = new OpeningHold();
  private readonly counters = new SourceCounters();
  /** Where the stage hands the lines it lets go: the entry is made now, so the ordinals follow the order the lines go in (LOGS-MS 4.2). */
  private readonly sink: StageSink = {
    line: (line, slot) => {
      this.shifted += this.append(
        makeLineEntry(line, this.buffer.next, slot === 0 ? undefined : slot - 1),
      );
    },
    joined: (slot, lines) => {
      this.shifted += this.append({
        kind: 'marker',
        n: this.buffer.next,
        text: joinedText(this.sources.tag(this.sources.idOfSlot(slot))?.label ?? '', lines),
        sourceIndex: slot - 1,
      });
    },
  };

  private readonly now: () => number;
  private readonly schedule: (callback: () => void) => () => void;
  private readonly timer: (callback: () => void, ms: number) => () => void;

  private readonly listeners = new Set<() => void>();
  private readonly statsListeners = new Set<() => void>();
  private readonly controlsListeners = new Set<() => void>();
  private snapshot: ViewSnapshot;
  private controls: LogViewState;
  private searchSnapshot: SearchSnapshot;
  private stats: StatsSnapshot;
  private revision = 0;

  private unsubscribe: (() => void) | undefined;
  private cancelFrame: (() => void) | undefined;
  private cancelStats: (() => void) | undefined;
  /** The strip's clock ran out: the next frame tells it. */
  private statsDue = false;
  /** When the strip was last told. */
  private statsAt = Number.NEGATIVE_INFINITY;
  /** What cancels the timer that wakes the view for a line the stage holds, a first screen that has waited long enough or a replay that has: one at most. */
  private cancelHold: (() => void) | undefined;
  /** When that timer fires, on the clock of `now`. */
  private holdAt = Number.POSITIVE_INFINITY;
  /** A second source is known: what the view reads passes through the ordering stage. It stays so for the life of the view, as the source column does. */
  private ordering = false;
  /** What the stage's sink did in this frame: the rows that left the head of the list, and the lines added. */
  private shifted = 0;
  private added = 0;
  /** The reader changed which sources show: the next frame builds the view again. */
  private filterDirty = false;
  /** The version of the snapshot that the last `measureRows` published: a measurement made in the commit of that snapshot is the second of its frame. */
  private measuredVersion = -1;
  /** A measurement is in the layout and not published, for its frame had its one commit more than its own already: the next frame publishes it. */
  private measureDue = false;
  /** A batch the feed gave with a drop in it, while the stage gives up what it held before the gap: the work counts against the budget of a frame, so what is left of it goes in the next frames, and the gap and the lines of the batch wait for it. */
  private parked: LogFeedBatch | undefined;
  /** What the counts of each source said when they were last read, by slot, and the tell they were read at: a reader is given the same object until the strip's next tell. */
  private readonly countsKept: Array<LogSourceCounts | undefined> = [];
  private readonly countsKeptAt: number[] = [];
  /** How many times the strip has been told: what moves the counts on for a reader. */
  private countsTick = 0;
  /** The version of the counters that the listeners of the counts were last told of. */
  private countsToldAt = 0;
  private readonly countsListeners = new Set<() => void>();

  private rowHeight = 24;
  /** The layout of a list that wraps its lines (D11): the height of each row, in an index that mirrors the buffer, and what the DOM said of the lines that are not computed. Undefined for a list of one row height. */
  private layout: WrapLayout | undefined;
  private readonly wrapMaxHeight: number | undefined;
  /** What left the head of the list in this frame, in px: what `shifted` is for a list that wraps. */
  private shiftedPx = 0;
  private viewport = 0;
  private scrollTop = 0;
  private expectedTop: number | undefined;
  private following = true;
  private unseen = 0;
  /** The ordinal of the first line that came since the reader left the end of the log: the lines that show from it on are the ones they have not seen. */
  private unseenFrom = 0;
  private selection: Selection | undefined;
  private command: ScrollCommand | undefined;
  private commandId = 0;
  private currentMatch = 0;
  private autoCurrent = true;
  /** What the search was last asked for, and the version of its result that the last snapshot carries. */
  private options: SearchOptions = { query: '', regex: false, caseSensitive: false };
  private searchRevision = -1;
  /** The feed's count of live lines, sampled with the clock: what the rate is told from. Empty while the feed has no count. The first is the baseline. */
  private readonly arrivals: Array<{ readonly at: number; readonly live: number }> = [];
  /** The feed has a count of live lines (its producer has said a source's replay is over): there is a rate to tell, though it may be 0. */
  private rateKnown = false;
  /** The rate the strip last told: kept while there is no span long enough to tell a new one. */
  private lastRate = 0;
  /** Lines the feed dropped before the view read them: the sum of what its batches said. */
  private unread = 0;
  private leveled = false;
  private timed = false;
  /** The strip has been told of lines: the first lines are told at once, the rest by the clock. */
  private toldLines = false;
  constructor(feed: LogFeed, options: ViewModelOptions) {
    this.stream = feed;
    this.buffer = new LineBuffer(options.maxLines);
    this.view = new LineView(this.buffer);
    this.isRevoked = revocationOf(this.stream);
    this.now = options.now ?? (() => performance.now());
    this.search = new LineSearch(this.view, this.now);
    this.schedule = options.schedule ?? defaultSchedule;
    this.timer = options.timer ?? defaultTimer;
    this.wrapMaxHeight = options.wrapMaxHeight;
    if (options.wrap === true) {
      this.layout = new WrapLayout(options.maxLines, { maxHeight: options.wrapMaxHeight });
    }

    this.searchSnapshot = this.makeSearchSnapshot();
    this.sample(true);
    const first = this.stream.getSnapshot();
    if (options.earlier !== undefined) {
      this.sources.remember(options.earlier);
    }

    this.sources.learn(first.sources, first.dimensions);
    this.ordering = this.sources.count > 1;
    if (this.ordering) {
      this.watch(this.now(), false);
    }

    this.stats = this.computeStats();
    this.snapshot = this.makeSnapshot();
    this.controls = this.readControls();
  }

  // ---- what React reads ----

  readonly subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  readonly getSnapshot = (): ViewSnapshot => this.snapshot;

  /** What this view knows of the sources, for the view of the next feed of the same log (`ViewModelOptions.earlier`): the sources it heard of and the ones it was told of. */
  sourceMemory(): ReadonlyMap<string, SourceMemory> {
    return this.sources.memory();
  }

  /** The strip's own subscription: told at most every STATS_INTERVAL_MS, and only when a number changed. */
  readonly subscribeStats = (listener: () => void): (() => void) => {
    this.statsListeners.add(listener);
    return () => {
      this.statsListeners.delete(listener);
    };
  };

  /**
   * The strip's numbers as they were last told: the same object until a tell changed them. A pure read, because React calls it twice around a commit and a store
   * whose answer moves between the two calls (the rate is a window over the clock) is torn, and React commits a second time to repair it: the bench saw two
   * commits, 0.1 ms apart, in about one frame in a hundred.
   */
  readonly getStats = (): StatsSnapshot => this.stats;

  /**
   * The facts a control beside the view reads, told when one changes and not otherwise: the same object until then. It is told in the frame that published the change, and the moment the feed says it paused,
   * resumed, ended or failed, so a control and the strip that read the feed's status are drawn in one commit.
   */
  readonly subscribeControls = (listener: () => void): (() => void) => {
    this.controlsListeners.add(listener);
    return () => {
      this.controlsListeners.delete(listener);
    };
  };

  readonly getControls = (): LogViewState => this.controls;

  /**
   * Told when the counts of the sources (`sourceCounts`) moved, at the pace of the strip: at most every STATS_INTERVAL_MS, in the frame that tells the strip, and only when a count moved. The picker and the strip of
   * sources read the counts when it says.
   */
  readonly subscribeCounts = (listener: () => void): (() => void) => {
    this.countsListeners.add(listener);
    return () => {
      this.countsListeners.delete(listener);
    };
  };

  /**
   * The entry at `index` of the list; the index must be inside it. For tests and tools: NEVER read it during a render. A render that reads the model by index is
   * cached by the compiler on its other inputs, and the entries behind an index change with no input changing (T-10): the snapshot carries what the list draws.
   */
  entryAt(index: number): LogEntry {
    return this.view.at(index);
  }

  // ---- the lifecycle ----

  /** Starts reading the feed. Safe to call again. */
  attach(): void {
    if (this.unsubscribe !== undefined) {
      return;
    }

    this.unsubscribe = this.stream.subscribe(this.wake);
    // The feed's word that nothing of it may be shown may have come while nobody was reading.
    this.checkRevoked();
    // A view that comes back found the feed going on without it: the lines it held are the feed's past, and the rate is what the feed makes from here on.
    this.sample(true);
    this.requestFrame();
    this.requestStats();
    // ...and perhaps paused, ended or failed meanwhile: a control reads the feed as it is now.
    this.refreshControls();
  }

  /** Stops reading, drops the feed's listener and cancels what was scheduled. The entries stay. */
  detach(): void {
    this.unsubscribe?.();
    this.unsubscribe = undefined;
    this.cancelFrame?.();
    this.cancelFrame = undefined;
    this.cancelStats?.();
    this.cancelStats = undefined;
    this.disarmHold();
    this.statsDue = false;
  }

  /**
   * Changes the most entries the view keeps, while it holds some. The feed gives each line once, so a model that was replaced to change the cap would lose every line the feed
   * had already given it. A larger cap keeps them all; a smaller one drops the oldest, counted as dropped as any the cap pushes out, and everything that names a line the buffer
   * no longer holds goes with it (the matches, a selection, the place of a reader scrolled back).
   */
  setMaxLines(maxLines: number): void {
    const before = this.buffer.capacity;
    const lost = this.buffer.resize(maxLines);
    const layout = this.layout;
    let grown = false;
    if (layout !== undefined && maxLines > before) {
      // The ring is larger. When its slots are another set (the capacity passed a power of two) the rows are laid out again from the buffer, in one pass that scans the lines for wide characters again, and the reader keeps the line they were looking at;
      // when they are the same set no row is another, and the buffer is not read.
      const anchor = this.anchor();
      if (layout.grow(maxLines)) {
        layout.rebuild(this.buffer, this.shows, true);
        this.restore(anchor);
        grown = true;
      }
    }

    if (lost.length === 0) {
      if (grown) {
        this.publish(this.following ? 'end' : undefined);
      }

      return;
    }

    for (const entry of lost) {
      if (entry.kind === 'line') {
        this.counters.evict((entry.sourceIndex ?? -1) + 1);
      }
    }

    const lead = this.view.hasLead;
    const rows = this.view.shrunk(lost);
    // A list that wraps counts what left its head in px, and a marker that became the lead is one row that did not leave (as in `append`).
    const px =
      layout === undefined
        ? 0
        : layout.evict(lost) - (!lead && this.view.hasLead ? layout.markerHeight : 0);
    this.afterEviction(rows, px);
    // The search lost the matches of the lines that went. The current one may have been among them, and a snapshot that named it would say matches were kept and none was current.
    if (this.search.version !== this.searchRevision) {
      this.pickCurrent();
    }

    this.tellSoon();
    this.publish(this.following ? 'end' : undefined);
  }

  // ---- the geometry the list reports ----

  setRowHeight(height: number): void {
    if (height === this.rowHeight || height <= 0) {
      return;
    }

    const layout = this.layout;
    if (layout !== undefined) {
      // Every row is another height: the rows are built again, and the reader keeps the line they were looking at.
      const anchor = this.anchor();
      this.rowHeight = height;
      if (layout.setRowHeight(height)) {
        this.relayout(anchor);
      }

      return;
    }

    this.scrollTop = (this.scrollTop / this.rowHeight) * height;
    this.rowHeight = height;
    this.publish(this.following ? 'end' : this.scrollTop);
  }

  /** The height of the area the rows scroll in, in px (the list's height less its header). */
  setViewport(height: number): void {
    if (height === this.viewport) {
      return;
    }

    this.viewport = height;
    this.publish(this.following ? 'end' : undefined);
  }

  // ---- wrap (D11) ----

  /**
   * The list wraps its long lines, or does not (the prop `wrap`). A list that wraps has a layout of its rows, built from the buffer in one pass; one that does not has none, and every number is the one a list of one row height has. The reader keeps the line they
   * were looking at, and a reader who follows the end goes on following it. The columns come with `setWrapMetrics`: until they do, no row is mounted, so that a line is not drawn whole in the commit that turns wrap on, before the list is measured.
   */
  setWrap(on: boolean): void {
    if (on === (this.layout !== undefined)) {
      return;
    }

    const anchor = this.anchor();
    if (on) {
      const layout = new WrapLayout(this.buffer.capacity, { maxHeight: this.wrapMaxHeight });
      layout.setRowHeight(this.rowHeight);
      layout.rebuild(this.buffer, this.shows, true);
      this.layout = layout;
    } else {
      this.layout = undefined;
    }

    this.restore(anchor, true);
    this.publish(this.following ? 'end' : undefined);
  }

  /**
   * The list measured the message cell: a line of its text and a character cell, in px, and its width. The columns are the whole cells in the width, and the rows are laid out again when they move, and not for a width that changes none (a
   * change that is less than a cell). The reader keeps the line they were looking at, and a reader who follows the end stays at it. Nothing for a list that does not wrap.
   */
  setWrapMetrics(metrics: WrapMetrics): void {
    const layout = this.layout;
    if (layout === undefined) {
      return;
    }

    const anchor = this.anchor();
    if (layout.setMetrics(metrics)) {
      this.relayout(anchor);
    }
  }

  /**
   * The rows that were drawn say how tall the text of their lines is, in px, all of them at once (the scroll height of the block of each: it is clipped to the rows that were estimated, and what its text takes is what is said): their lines hold a character that is not one cell wide, and the DOM is the one that knows their rows (`ViewRow.wrap.measure` says which are asked, once, when
   * they mount). Each is the line's rows until the columns change. Nothing is published when every one is the rows that were computed; else one snapshot, and a reader who is scrolled back stays on the line they were looking at: the rows that are
   * wholly above their view move it by what they grew. `from` is the version of the snapshot the rows were drawn in. A frame spends one commit more than its own on measuring (the exception to one render a frame, LOGS-MS 4.5): when the rows that say
   * their text come from the commit of the snapshot that the last measurement published (new rows came into the window, as the lines were shorter than counted), they are taken into the layout, and the frame after this one publishes them.
   */
  measureRows(
    measures: ReadonlyArray<readonly [n: number, textHeight: number]>,
    from?: number,
  ): void {
    const layout = this.layout;
    if (layout === undefined) {
      return;
    }

    let changed = false;
    let moved = 0;
    for (const [n, textHeight] of measures) {
      const entry = this.buffer.byOrdinal(n);
      if (entry?.kind !== 'line') {
        continue;
      }

      const position = n - this.buffer.first;
      const top = this.topOf(this.view.lowerBound(n));
      const before = layout.heightAt(position);
      if (layout.measure(position, entry, textHeight)) {
        changed = true;
        if (!this.following && top + before <= this.scrollTop + moved) {
          moved += layout.heightAt(position) - before;
        }
      }
    }

    if (!changed) {
      return;
    }

    if (moved !== 0) {
      this.scrollTop += moved;
      this.issue(this.scrollTop);
    }

    if (from !== undefined && from === this.measuredVersion) {
      this.measureDue = true;
      this.requestFrame();
      return;
    }

    // The version `publish` is about to give: a listener may commit, and measure, before it returns.
    this.measuredVersion = this.revision + 1;
    this.publish(this.following ? 'end' : undefined);
  }

  /**
   * The reader expands the line `n` (its "Show more"), or cuts it again ("Show less"). The line's height is then the one its rows make, uncapped, and the reader keeps the line they were looking at and how far into it. A reader who follows the end is
   * at the line that is first in view there, and stops following when the line changes: the rows an expansion adds are below them, and not the new end of the log they would be pinned to. An expansion that would take the rows past what an engine scrolls
   * is refused: the line stays cut and its row says why (published, with nothing else moved). Nothing for a line that is not cut, and for a list that does not wrap. True when the line has a control: the key that answers it is then taken.
   */
  toggleLine(n: number): boolean {
    const layout = this.layout;
    const entry = this.buffer.byOrdinal(n);
    if (layout === undefined || entry?.kind !== 'line') {
      return false;
    }

    const following = this.following;
    const anchor = this.anchorAt(following ? this.maxTop() : this.scrollTop);
    const result = layout.toggle(n - this.buffer.first, entry);
    if (result === 'toggled') {
      if (following) {
        this.leaveEnd();
      }

      this.restore(anchor);
    }

    if (result !== 'none') {
      this.publish(undefined);
    }

    return result !== 'none';
  }

  /** The most rows a line that is cut shows: 50, or fewer when the rows would be taller than an engine scrolls (the strip may say so). Undefined for a list that does not wrap. */
  wrapCap(): number | undefined {
    return this.layout?.cap;
  }

  /**
   * The list reports its scroll offset, and the geometry the browser has for it. With the geometry the end is where the browser says it is: when a list changes
   * size the browser clamps the offset and fires a scroll event BEFORE the resize that tells the model the new height, so a model that judged the end by
   * the height it last knew would read the clamp as the reader leaving the end (found in WebKit: a log that gained 34 px of height stopped following).
   */
  onScroll(top: number, geometry?: ScrollGeometry): void {
    const own =
      this.expectedTop !== undefined && Math.abs(top - this.expectedTop) < OWN_SCROLL_TOLERANCE;
    this.expectedTop = undefined;
    this.scrollTop = top;
    let moved = false;
    const atEnd =
      geometry === undefined
        ? top >= this.maxTop() - 1
        : geometry.scrollHeight - top - geometry.clientHeight <= 1;
    if (!own) {
      if (this.following && !atEnd) {
        this.leaveEnd();
        moved = true;
      } else if (!this.following && atEnd && !this.stream.getSnapshot().paused) {
        this.following = true;
        this.unseen = 0;
        this.tellSoon();
        moved = true;
      }
    }

    if (moved || !this.sameWindow()) {
      this.publish(undefined);
    }
  }

  /**
   * The list moved itself to `top` because it was asked to: the scroll event that follows is not the reader. It is where the list is now, too: a wheel that goes up before that event is
   * delivered leaves the end from here (`followOff` publishes the window of the offset it has), not from the place the last event reported.
   */
  applied(top: number): void {
    this.expectedTop = top;
    this.scrollTop = top;
  }

  // ---- follow ----

  /** The reader scrolled away (the wheel went up, a key moved the list): stop following at once. */
  followOff(): void {
    if (this.following) {
      this.leaveEnd();
      this.publish(undefined);
    }
  }

  /** Back to the live end of the log: follow again, and let the feed's lines through if it was paused. */
  jumpToLatest(): void {
    this.following = true;
    this.unseen = 0;
    this.tellSoon();
    if (this.stream.getSnapshot().paused) {
      this.stream.resume();
    }

    this.publish('end');
  }

  // ---- what the toolbar does ----

  /**
   * Clear (the toolbar's): the view forgets everything made so far, as the mock's `logClear` does (shell-panel.js 2083-2090: its buffer, its view and its queue are emptied and its dropped count is 0). What the view holds,
   * what it had evicted and the marker of lines the feed dropped before it are all lines of the past: none is counted as dropped, because a reader cleared them, and what the feed drops or the view evicts from now is
   * told as it comes. What the feed holds and the view has not read was made before the clear too (a feed that is paused holds the lines that came while it was, a feed that is going holds the lines of the last frame,
   * and a drop it made that the view had not yet been told of is among them): it is read and thrown away, so that the lines which come after the clear are the only ones shown, as the mock's queue is emptied. A feed that
   * is paused stays paused. The search keeps its query and looks at the lines that come, the level filter stays, the selection goes with its lines, and the list is asked to go to the end (while it follows) or to its
   * top (a reader who had scrolled back has nothing to be scrolled back in). Ordinals go on, so nothing that named a cleared line can name a new one. A view with nothing to forget, and a feed that holds nothing, is
   * left as it is: no snapshot, no frame.
   */
  clear(): void {
    const held = this.stream.stats().held;
    if (
      this.buffer.length === 0 &&
      this.view.length === 0 &&
      this.unread === 0 &&
      this.buffer.evictedLines === 0 &&
      held === 0 &&
      this.stage.held === 0 &&
      this.parked === undefined
    ) {
      return;
    }

    if (held > 0) {
      this.discardHeld();
    }

    // What the stage holds was made before the clear too, and the first screen it waited for is the one the reader just cleared.
    this.stage.discard();
    this.parked = undefined;
    this.openUp();
    this.disarmHold();
    this.buffer.clear();
    this.counters.clear();
    this.view.reset();
    this.layout?.reset();
    this.search.restart();
    this.pickCurrent();
    this.autoCurrent = true;
    this.selection = undefined;
    this.unseen = 0;
    this.unseenFrom = this.buffer.next;
    this.unread = 0;
    this.scrollTop = 0;
    this.expectedTop = undefined;
    this.tellSoon();
    this.publish(this.following ? 'end' : 0);
  }

  /** Holds the feed's reads, or lets them through again (the toolbar's Pause): the pause is the feed's, which goes on holding the lines it is sent. Asks the feed nothing when it already is as asked. */
  setPaused(paused: boolean): void {
    if (this.stream.getSnapshot().paused === paused) {
      return;
    }

    if (paused) {
      this.stream.pause();
    } else {
      this.stream.resume();
    }
  }

  // ---- the source filter ----

  /**
   * Tells the view which sources the reader hides (the host's word, by id). The change is made in the next frame, in one pass over the buffer, however many changes come before it; the same sources again make no work.
   * A source the view has not heard of yet is hidden when it is.
   */
  setHiddenSources(hidden: ReadonlySet<string>): void {
    if (!this.sources.setHidden(hidden)) {
      return;
    }

    this.filterDirty = true;
    this.requestFrame();
  }

  /**
   * What the view says of the lines of one source: held, evicted and dropped before they were read, and whether the dropped count is the feed's word or an estimate (`LogSourceCounts.exact`). The counts move at the
   * pace of the strip: between two tells of it (at most every STATS_INTERVAL_MS) a reader is given the same object, which changes only when a count moved, so a store can read it. Undefined for a source the view has not
   * heard of; '' is the lines that name no source.
   */
  sourceCounts(id: string): LogSourceCounts | undefined {
    const slot = this.sources.slotIfKnown(id);
    if (slot === undefined) {
      return undefined;
    }

    const kept = this.countsKept[slot];
    if (kept !== undefined && this.countsKeptAt[slot] === this.countsTick) {
      return kept;
    }

    const now = this.counters.at(slot);
    const same =
      kept?.retained === now.retained &&
      kept.evicted === now.evicted &&
      kept.dropped === now.dropped &&
      kept.exact === now.exact;
    this.countsKept[slot] = same ? kept : now;
    this.countsKeptAt[slot] = this.countsTick;
    return this.countsKept[slot];
  }

  // ---- the level filter ----

  setMinRank(rank: number): void {
    const layout = this.layout;
    // A list that wraps keeps the line the reader is looking at when the rows that show change: its rows are not one height, so an offset is not where a row is any more.
    const rebuilds = layout !== undefined && rank !== this.view.rank;
    const anchor = rebuilds ? this.anchor() : undefined;
    if (rebuilds) {
      // One pass over the buffer builds the index of the view and the rows of the layout together (LOGS-MS 4.3).
      layout.begin(this.buffer.length, false);
      this.view.setMinRank(rank, layout.place);
      layout.finish(this.buffer, this.shows);
      this.restore(anchor);
    } else {
      this.view.setMinRank(rank);
    }

    this.recountUnseen();
    this.search.restart();
    this.currentMatch = 0;
    this.autoCurrent = true;
    this.tellSoon();
    this.publish(this.following ? 'end' : undefined);
  }

  // ---- search ----

  /** The list draws a line that is JSON as its message and fields (`formatted`), so a search looks into that too. */
  setFormatted(formatted: boolean): void {
    if (!this.search.readAlso(formatted ? drawnText : undefined)) {
      return;
    }

    this.currentMatch = 0;
    this.autoCurrent = true;
    this.requestFrame();
    this.publish(undefined);
  }

  setSearch(options: SearchOptions): void {
    this.options = options;
    this.search.configure(options);
    this.currentMatch = 0;
    this.autoCurrent = true;
    this.requestFrame();
    this.publish(undefined);
  }

  /**
   * Moves to the next (1) or previous (-1) match, wrapping, and asks the list to show it in the middle. Returns false when there is none. A list that wraps puts the visual row that holds the match in the middle, and not the line, which may be taller than
   * the view; a line that is cut is expanded first when the match is past what it draws.
   */
  stepMatch(direction: 1 | -1): boolean {
    const count = this.search.count;
    if (count === 0) {
      return false;
    }

    const current = this.currentMatch;
    let next: number;
    if (current === 0 || !this.search.hit(current)) {
      next = direction > 0 ? this.search.at(0) : this.search.at(count - 1);
    } else if (direction > 0) {
      next = this.search.after(current) ?? this.search.at(0);
    } else {
      next = this.search.before(current) ?? this.search.at(count - 1);
    }

    this.currentMatch = next;
    this.autoCurrent = false;
    this.leaveEnd();
    const index = this.view.lowerBound(next);
    const layout = this.layout;
    this.scrollTop = this.clampTop(
      layout === undefined
        ? index * this.rowHeight - this.viewport / 2 + this.rowHeight / 2
        : this.matchTop(layout, index),
    );
    this.publish(this.scrollTop);
    return true;
  }

  // ---- selection ----

  /** Selects the line `n`; with `extend`, from the line already selected. */
  select(n: number, extend: boolean): void {
    this.selection =
      extend && this.selection !== undefined
        ? { anchor: this.selection.anchor, focus: n }
        : { anchor: n, focus: n };
    this.publish(undefined);
  }

  selectAll(): void {
    if (this.view.length === 0) {
      return;
    }

    this.selection = {
      anchor: this.view.ordinalAt(0),
      focus: this.view.ordinalAt(this.view.length - 1),
    };
    this.publish(undefined);
  }

  /** Moves the active line (the selection's focus); with `extend` the range grows, else it is the one line. Keeps it in view. */
  moveActive(move: ActiveMove, extend: boolean): void {
    const count = this.view.length;
    if (count === 0) {
      return;
    }

    if (move === 'end') {
      const last = this.view.ordinalAt(count - 1);
      this.selection =
        extend && this.selection !== undefined
          ? { anchor: this.selection.anchor, focus: last }
          : { anchor: last, focus: last };
      this.jumpToLatest();
      return;
    }

    if (this.scrollWithin(move)) {
      return;
    }

    const top = this.effectiveTop();
    // The rows in view are the rows the viewport touches, one cut by its top or its bottom included (the mock's `visibleRows`: a page is that many less one), not the rows that fit whole.
    const rows = this.rowsInView(top, this.firstRow(top));
    const firstVisible = this.firstRow(top);
    let index: number;
    if (this.selection === undefined) {
      // Nothing is active: a move down starts at the first line in view, a move up at the last. The last is the row at the viewport's bottom edge, a row that edge cuts included:
      // it comes from the top plus the height, not from how many whole rows fit, because a list scrolled by part of a row shows part of one more.
      const lastVisible = this.lastRow(top, firstVisible);
      index =
        move === 'home'
          ? 0
          : typeof move === 'number' && move < 0
            ? lastVisible
            : move === 'pageUp'
              ? lastVisible
              : firstVisible;
    } else {
      // `place` is where the active line is, or would be: the first row at or after it. A line the level filter hides is between two rows, and `place` is the one after it, so
      // a step down from it is already there, and every other move counts from that place.
      const place = this.view.lowerBound(this.selection.focus);
      const hidden = place >= count || this.view.ordinalAt(place) !== this.selection.focus;
      const page = Math.max(1, rows - 1);
      const by =
        move === 'pageUp'
          ? -page
          : move === 'pageDown'
            ? page
            : typeof move === 'number'
              ? move
              : 0;
      index = move === 'home' ? 0 : place + by - (hidden && by > 0 ? 1 : 0);
    }

    index = Math.min(count - 1, Math.max(0, index));
    const ordinal = this.view.ordinalAt(index);
    this.selection =
      extend && this.selection !== undefined
        ? { anchor: this.selection.anchor, focus: ordinal }
        : { anchor: ordinal, focus: ordinal };
    this.reveal(index);
  }

  /**
   * Lets go of everything, at once and only once, if the feed says that it may no longer be shown (`LogFeedSnapshot.revoked`). Says whether it has said so. Every read of the rows asks first, and a view that comes back asks before it
   * is painted.
   */
  checkRevoked(): boolean {
    if (this.cleared || !this.isRevoked()) {
      return this.cleared;
    }

    this.cleared = true;
    this.stage.discard();
    this.parked = undefined;
    this.openUp();
    this.disarmHold();
    this.buffer.clear();
    this.counters.clear();
    this.view.reset();
    this.layout?.reset();
    // The names of the sources go too.
    this.sources = new LogSources();
    this.view.setHidden(this.sources.hidden);
    this.ordering = false;
    this.search.restart();
    this.pickCurrent();
    this.autoCurrent = true;
    this.selection = undefined;
    this.unseen = 0;
    this.unseenFrom = this.buffer.next;
    this.unread = 0;
    this.scrollTop = 0;
    this.expectedTop = undefined;
    this.tellSoon();
    this.publish(this.following ? 'end' : 0);
    return true;
  }

  /**
   * The selected lines as plain text, a line each, or undefined with no selection. A line that has a source is copied with its name, a log of one source included: what a copy says does not depend on
   * whether the view has a column for it (the mock's `lineText` names the source of every line). The clock is the one the rows show: the viewer's own by default, or UTC with its Z.
   */
  copyText(timestamps: LogTimestamps = 'local'): string | undefined {
    return this.checkRevoked() ? undefined : this.textOfSelection(timestamps)?.text;
  }

  /**
   * What the Copy control copies: every line the list draws, as the mock's toolbar Copy writes the lines of its view (`copyLogs`, shell-panel.js 2063-2070: the level filter applies, a line it hides is neither drawn nor
   * copied; a marker is written as its own sentence and is no line). A selection does not narrow it: the keyboard's copy is the selection's (the list's `copy` event, `copyText`; the mock's keyboard copy writes the
   * active line, 3091-3096). The text is the one the keyboard's copy writes, a line each, the source of every line that has one included, in the clock the rows show. Undefined when the list draws no line.
   */
  copyLines(timestamps: LogTimestamps = 'local'): LogViewCopy | undefined {
    return this.checkRevoked() ? undefined : this.textOfRows(0, this.view.length, timestamps);
  }

  /**
   * The rows of the list as they are now, fixed, for a control that writes them to a file (LOGS-MS 4.5, Export): the rows Copy writes (`copyLines`: the level filter applies and so do the sources the reader hides, a search narrows
   * nothing, a marker row and the row of dropped lines are rows) kept as the entries themselves, one pointer each and no text, so that they can be read over many turns of the event loop and stay what they were when asked for, whatever the
   * log does meanwhile. What the ordering stage still holds goes in first (`settle`), so that the file has every line the view has read. The rows keep the registry of the sources and not the view (a marker names its source by a slot, which the
   * registry answers whenever it is asked), and the writer lets go of the entries it has written (`LogViewRows.release`), so a slow writer does not pin the view or the lines it evicted. Undefined when the list draws no line.
   */
  rows(): LogViewRows | undefined {
    if (this.checkRevoked()) {
      return undefined;
    }

    this.settle();
    const revoked = this.isRevoked;
    const length = this.view.length;
    const lines = this.view.lineCount;
    if (lines === 0) {
      return undefined;
    }

    // A loop and not a callback: a closure that read `this` would make the context that every closure below shares hold the view.
    const entries: Array<LogEntry | undefined> = [];
    for (let index = 0; index < length; index += 1) {
      entries.push(this.view.at(index));
    }

    const registry = this.sources;
    const sources = registry.describe();
    // How many rows from the first the writer has let go of: they are `undefined` in `entries`, and no read starts before them.
    let released = 0;
    const rowOf = (entry: LogEntry): LogViewRow => {
      if (entry.kind === 'gap') {
        return {
          time: '',
          level: undefined,
          source: '',
          label: '',
          labels: NO_VALUES,
          text: gapText(entry.dropped),
          system: true,
        };
      }

      // A marker is about the source whose interned index it carries (a slot is one more).
      const id =
        entry.kind === 'line'
          ? entry.source
          : entry.sourceIndex === undefined
            ? ''
            : registry.idOfSlot(entry.sourceIndex + 1);
      const source = sources.get(id);
      const named = { source: id, label: source?.label ?? id, labels: source?.labels ?? NO_VALUES };
      return entry.kind === 'line'
        ? {
            time: timeText(entry),
            level: entry.level,
            ...named,
            text: entry.text,
            system: entry.system === true,
          }
        : { time: '', level: undefined, ...named, text: entry.text, system: true };
    };

    return {
      length,
      lines,
      text: (from, to, timestamps = 'local') => {
        const out: string[] = [];
        for (
          let index = Math.max(0, from, released), end = revoked() ? 0 : Math.min(to, length);
          index < end;
          index += 1
        ) {
          const entry = entries[index];
          if (entry !== undefined) {
            out.push(
              entryText(
                entry,
                entry.kind === 'line' ? sources.get(entry.source)?.label : undefined,
                timestamps,
              ),
            );
          }
        }

        return out.join('\n');
      },
      read: (from, to) => {
        const out: LogViewRow[] = [];
        for (
          let index = Math.max(0, from, released), end = revoked() ? 0 : Math.min(to, length);
          index < end;
          index += 1
        ) {
          const entry = entries[index];
          if (entry !== undefined) {
            out.push(rowOf(entry));
          }
        }

        return out;
      },
      release: (to) => {
        const end = Math.min(to, length);
        while (released < end) {
          entries[released] = undefined;
          released += 1;
        }
      },
      revoked,
    };
  }

  /**
   * Gives the view what the ordering stage holds, now and in the order of the clocks, and ends the wait of a first screen: what a Pause does in the next frame, done at once for a reader that wants every line the view has read in
   * its hand. The lines the stage lets go are appended as any other, so the list, the counts and the selection are told as a frame tells them; what a frame does besides (the search, the strip's numbers) is asked for. Nothing
   * is done for a log that holds nothing back.
   */
  settle(): void {
    if (!this.ordering || (this.stage.held === 0 && !this.opening.holding)) {
      return;
    }

    const evictedBefore = this.buffer.evicted;
    this.shifted = 0;
    this.added = 0;
    this.shiftedPx = 0;
    this.openUp();
    this.stage.flush();
    while (this.stage.release(this.now(), this.sink, RELEASE_CHUNK_LINES)) {
      // Every line the stage holds goes: the work is bounded by what it holds (8,000 lines, 10,000 for a first screen).
    }

    if (this.buffer.evicted > evictedBefore) {
      this.afterEviction(this.shifted, this.shiftedPx);
    }

    this.disarmHold();
    this.publish(this.following ? 'end' : undefined);
    this.requestFrame();
  }

  /** The text of the selected range, or undefined with no selection, or when none of its lines is in the list. */
  private textOfSelection(
    timestamps: LogTimestamps,
  ): { readonly text: string; readonly lines: number } | undefined {
    const selection = this.selection;
    if (selection === undefined) {
      return undefined;
    }

    const low = Math.min(selection.anchor, selection.focus);
    const high = Math.max(selection.anchor, selection.focus);
    const from = this.view.lowerBound(low);
    let to = from;
    while (to < this.view.length && this.view.ordinalAt(to) <= high) {
      to += 1;
    }

    return this.textOfRows(from, to, timestamps);
  }

  /** The rows `from` up to `to` of the list as text, a row each, and how many of them are lines; undefined when none is a line. */
  private textOfRows(
    from: number,
    to: number,
    timestamps: LogTimestamps,
  ): { readonly text: string; readonly lines: number } | undefined {
    const rows: string[] = [];
    let lines = 0;
    for (let index = from; index < to; index += 1) {
      const entry = this.view.at(index);
      if (entry.kind === 'line') {
        lines += 1;
      }

      rows.push(
        entryText(
          entry,
          entry.kind === 'line' ? this.sources.tag(entry.source)?.label : undefined,
          timestamps,
        ),
      );
    }

    return lines === 0 ? undefined : { text: rows.join('\n'), lines };
  }

  // ---- the frame ----

  /** The feed woke us: a frame will read it. */
  private readonly wake = (): void => {
    this.checkRevoked();
    this.sample(false);
    this.requestFrame();
    this.requestStats();
    this.refreshControls();
  };

  /** Whether the list shows an entry: the filter's own question, asked of each entry when the rows of a list that wraps are built again. */
  private readonly shows = (entry: LogEntry): boolean => this.view.shows(entry);

  private requestFrame(): void {
    if (this.cancelFrame === undefined && this.unsubscribe !== undefined) {
      this.cancelFrame = this.schedule(() => {
        this.cancelFrame = undefined;
        this.frame();
      });
    }
  }

  /** Reads what the feed holds, to the last line, and throws it away. A paused feed returns nothing to a read, so it is let through for the reads and held again after them: the lines that come after are held as before. */
  private discardHeld(): void {
    const paused = this.stream.getSnapshot().paused;
    if (paused) {
      this.stream.resume();
    }

    while (this.stream.read(READ_SLICE_LINES).lines.length > 0) {
      // Each slice is dropped as it is read: nothing of it is kept.
    }

    if (paused) {
      this.stream.pause();
    }
  }

  private frame(): void {
    const started = this.now();
    // What the feed lists of its sources is read first: a listing and the lines that came with it are one snapshot, and the series follows the listing's order. It is read here and not in a listener, because
    // the frame is the one place the view changes.
    const status = this.stream.getSnapshot();
    let changed = this.sources.learn(status.sources, status.dimensions);
    // The tags as the frame found them: a line that names a source the listing did not carry can change the words of the others (a value that shortens what the Source column leaves out), and the rows say it in this frame, not when that line is shown.
    const tags = this.sources.tags();
    const words = this.sources.words();
    // The reader's change of which sources show is made here, once, however many changes came since the last frame.
    if (this.filterDirty) {
      this.applyFilter();
      changed = true;
    }

    // A measurement that was taken into the layout and held (the second of its frame) is published by this frame.
    if (this.measureDue) {
      changed = true;
    }

    let again = false;
    this.shifted = 0;
    this.added = 0;
    this.shiftedPx = 0;
    const nextBefore = this.buffer.next;
    const evictedBefore = this.buffer.evicted;

    // A feed that is over while it is paused still holds lines (`paused` stays true "whatever `state` says"), and they are the last the reader will get: the error before a
    // failure, the shutdown before an end. Nothing can resume a finished log, so the view leaves the pause for the reader: the held lines are read below, to the same cap as any
    // others (the oldest past it are counted as dropped, a drop the feed made is a marker), and the state reads `ended` or `failed` with its cause.
    const feed = this.stream.getSnapshot();
    if (feed.paused && (feed.state === 'ended' || feed.state === 'failed')) {
      this.stream.resume();
    }

    if (this.watch(started, false)) {
      changed = true;
    }

    if (this.stream.getSnapshot().paused) {
      // A pause: what the stage holds goes first, in the order of the clocks, and nothing after it. The lines the feed holds are read when the pause is lifted.
      if (this.ordering) {
        if (this.openUp()) {
          changed = true;
        }

        this.stage.flush();
        again = this.release(started);
      }
    } else {
      let held = 1;
      for (;;) {
        // A batch that was parked is taken up where it stopped: what it said of the drop was counted when it was read.
        const fresh = this.parked === undefined;
        const batch = this.parked ?? this.stream.read(READ_SLICE_LINES);
        this.parked = undefined;
        held = batch.held;
        if (batch.dropped > 0) {
          if (fresh) {
            this.unread += batch.dropped;
            this.countDropped(batch);
          }

          // What the stage holds was read before the gap: it goes first, so the marker stands where the lines were lost. It goes within the budget of the frame, and what is left waits with the batch.
          if (this.ordering) {
            if (this.openUp()) {
              changed = true;
            }

            this.stage.flush();
            if (this.release(started)) {
              this.parked = batch;
              again = true;
              break;
            }
          }

          this.shifted += this.append({ kind: 'gap', n: this.buffer.next, dropped: batch.dropped });
          changed = true;
        }

        for (const line of batch.lines) {
          this.sources.note(line.source);
        }

        // The second source is known: from here what is read is ordered. The first screen is decided below, once this slice is in the stage.
        if (!this.ordering && this.sources.count > 1) {
          this.ordering = true;
        }

        if (this.ordering) {
          // The feed holds more than this slice: the view is catching up, and a hold is for a stream that is going.
          const catchUp = batch.held > 0;
          // A source whose first line comes after the log began, and has no line in the log yet, has its replay shown as one block; the lines that name no source are never that.
          const begun = this.buffer.next > 1;
          for (const line of batch.lines) {
            const slot = this.sources.slotOf(line.source);
            this.stage.ingest(
              line,
              slot,
              started,
              catchUp,
              begun && slot !== 0 && !this.counters.seen(slot),
            );
          }

          // The first screen is decided when the first lines are in: the listing says by then which sources replay, and what the lines are held for is set before any of them is released.
          if (!this.opening.over && this.watch(started, batch.lines.length > 0)) {
            changed = true;
          }

          if (this.release(started)) {
            again = true;
            break;
          }
        } else {
          for (const line of batch.lines) {
            const slot = this.sources.slotOf(line.source);
            this.shifted += this.append(
              makeLineEntry(line, this.buffer.next, slot === 0 ? undefined : slot - 1),
            );
          }
        }

        if (batch.lines.length === 0 || batch.held === 0) {
          break;
        }

        if (this.now() - started >= FEED_BUDGET_MS) {
          again = true;
          break;
        }
      }

      // A feed that is over has no line left to wait for: what the stage holds goes, in the order of the clocks.
      if (this.ordering && !again && held === 0) {
        const state = this.stream.getSnapshot().state;
        if (state === 'ended' || state === 'failed') {
          if (this.openUp()) {
            changed = true;
          }

          this.stage.flush();
          again = this.release(started);
        }
      }
    }

    // The first lines the strip could tell of are told at once: it was told (empty) when the view started, and its clock would leave it saying `0 lines` over lines that are drawn.
    if (this.added > 0 && !this.toldLines) {
      this.toldLines = true;
      this.statsDue = true;
    }

    // A second source is heard of when its line is READ, and the column comes in that frame, though the line may be held by the stage and come after it: the shape of the log changes once, and not under a reader later.
    if (this.buffer.next > nextBefore || this.sources.count > 1 !== this.snapshot.sourceColumn) {
      changed = true;
    }

    if (this.sources.tags() !== tags || this.sources.words() !== words) {
      changed = true;
    }

    // The buffer lost entries whether or not the list showed them: a level filter hides lines, and an ordinal that names a line the buffer no longer holds
    // must not outlive it. `shifted` is only what the LIST lost.
    if (this.buffer.evicted > evictedBefore) {
      this.afterEviction(this.shifted, this.shiftedPx);
    }

    // The rows are taller than an engine can scroll: a line that is cut shows fewer rows from now (D11).
    if (this.layout?.tooTall === true) {
      this.guardHeight();
      changed = true;
    }

    if (this.search.step(SEARCH_SLICE_MS)) {
      again = true;
    }

    if (this.search.version !== this.searchRevision) {
      this.pickCurrent();
      changed = true;
    }

    if (changed) {
      this.publish(this.following ? 'end' : undefined);
    }

    if (again) {
      this.requestFrame();
    }

    this.armHold();

    // The strip is told HERE, in the frame, so its commit is the list's own (MNR-L2); the first frame tells at once and then at most every interval. The clock
    // below only asks for a frame when none is coming (a rate that decays, a paused feed's held lines).
    const at = this.now();
    if (this.statsDue || at - this.statsAt >= STATS_INTERVAL_MS) {
      this.statsDue = false;
      this.statsAt = at;
      this.tellCounts();
      if (
        this.tellStats() ||
        (this.rateKnown && this.lastRate > 0) ||
        this.stream.getSnapshot().paused
      ) {
        this.requestStats();
      }
    } else {
      this.requestStats();
    }
  }

  /**
   * What the listing and the clock say to the stage. A second source starts it. The first screen is held or shown (a log that has shown a line needs none); it stays undecided until the first lines have been taken in
   * (`taken`), so that sources that are listed as replaying by the time their lines come are waited for. A replay that was being collected is over when its source says so: it has caught up, will say nothing, or has
   * ended. Returns whether the first screen's progress changed or it ended, so the snapshot is published.
   */
  private watch(now: number, taken: boolean): boolean {
    if (this.sources.count > 1) {
      this.ordering = true;
    }

    if (!this.ordering) {
      return false;
    }

    let changed = false;
    if (!this.opening.over) {
      const was = this.opening.progress;
      const ended =
        this.buffer.next > 1
          ? this.opening.end()
          : this.opening.look(this.stream.getSnapshot().sources, now, this.stage.held, taken);
      this.stage.hold(this.opening.holding);
      if (ended) {
        this.stage.flush();
      }

      changed = ended || this.opening.progress !== was;
    }

    for (const slot of this.stage.collecting) {
      const listed = this.sources.listing(this.sources.idOfSlot(slot));
      if (
        listed !== undefined &&
        (listed.replay === 'live' ||
          listed.replay === 'unknown' ||
          listed.state === 'ended' ||
          listed.state === 'failed' ||
          listed.state === 'removed')
      ) {
        this.stage.settle(slot);
      }
    }

    return changed;
  }

  /** The first screen needs no more waiting: a pause, the end of the feed, a gap, a Clear. Says whether it was holding lines. */
  private openUp(): boolean {
    this.stage.hold(false);
    return this.opening.end();
  }

  /**
   * Lets the stage give up what goes now, a chunk at a time, and stops when the frame has spent its budget: the work of a merge is counted against it as the work of a read is (FEED_BUDGET_MS). Says whether
   * more is left to go and the budget stopped it.
   */
  private release(started: number): boolean {
    for (;;) {
      if (!this.stage.release(started, this.sink, RELEASE_CHUNK_LINES)) {
        return false;
      }

      if (this.now() - started >= FEED_BUDGET_MS) {
        return true;
      }
    }
  }

  /**
   * Arms the one timer that wakes the view when the stage holds a line that will be due, a first screen that will have waited long enough or a replay that will have: a quiet feed sends no line and no frame comes,
   * and what is held would stay. Nothing is armed while a frame is coming (it looks again), and a timer that is armed for a time that is early enough stays.
   */
  private armHold(): void {
    const at = Math.min(
      this.stage.wake() ?? Number.POSITIVE_INFINITY,
      this.opening.deadline ?? Number.POSITIVE_INFINITY,
    );
    if (at === Number.POSITIVE_INFINITY) {
      this.disarmHold();
      return;
    }

    if (this.cancelFrame !== undefined || (this.cancelHold !== undefined && this.holdAt <= at)) {
      return;
    }

    this.cancelHold?.();
    this.holdAt = at;
    this.cancelHold = this.timer(
      () => {
        this.cancelHold = undefined;
        this.holdAt = Number.POSITIVE_INFINITY;
        this.requestFrame();
      },
      Math.max(0, at - this.now()),
    );
  }

  private disarmHold(): void {
    this.cancelHold?.();
    this.cancelHold = undefined;
    this.holdAt = Number.POSITIVE_INFINITY;
  }

  /**
   * Makes the reader's change of sources: the view's index is built again from the buffer in one pass, the search starts over the lines that show, and a reader who had scrolled back keeps the first line they
   * were looking at (or the next that shows, when that one is hidden): the list is moved to its place in the new rows. A reader who follows the end goes on following it.
   */
  private applyFilter(): void {
    this.filterDirty = false;
    const anchor = this.anchor();
    const layout = this.layout;
    if (layout === undefined) {
      this.view.setHidden(this.sources.hidden);
    } else {
      // One pass over the buffer builds the index of the view and the rows of the layout together (LOGS-MS 4.3).
      layout.begin(this.buffer.length, false);
      this.view.setHidden(this.sources.hidden, layout.place);
      layout.finish(this.buffer, this.shows);
    }

    this.recountUnseen();
    this.search.restart();
    this.currentMatch = 0;
    this.autoCurrent = true;
    this.restore(anchor);

    this.tellSoon();
  }

  /** The reader is not at the end of the log any more: the lines that come from here are ones they have not seen. */
  private leaveEnd(): void {
    if (this.following) {
      this.following = false;
      this.unseenFrom = this.buffer.next;
    }
  }

  /**
   * What shows changed (the level, the sources): the lines that came since the reader left the end are counted again among the rows that show, and not as they were when they came. A reader who follows the end has none.
   */
  private recountUnseen(): void {
    if (this.following) {
      return;
    }

    let lines = 0;
    for (let index = this.view.lowerBound(this.unseenFrom); index < this.view.length; index += 1) {
      if (this.view.at(index).kind === 'line') {
        lines += 1;
      }
    }

    this.unseen = lines;
  }

  /** Whether the sources the reader hides hold every line the view has: asked when the list has no row, so the sum over the sources that show is rare. */
  private hidesEverything(): boolean {
    if (this.sources.hidden.count === 0 || this.buffer.lines === 0) {
      return false;
    }

    let shown = this.counters.retainedAt(0);
    for (let index = 0; index < this.sources.count; index += 1) {
      if (!this.sources.hidden.has(index)) {
        shown += this.counters.retainedAt(index + 1);
      }
    }

    return shown === 0;
  }

  /** Puts an entry at the end of the buffer and in the view; returns how many entries left the head of the view. */
  private append(entry: LogEntry): number {
    // Whether the list shows the entry is asked before it is in the view: a reader scrolled back is told of the lines that came that they can see.
    const shows = this.view.shows(entry);
    const evicted = this.buffer.push(entry);
    if (entry.kind === 'line') {
      this.leveled ||= entry.level !== undefined;
      this.timed ||= lineInstant(entry) !== undefined;
      this.added += 1;
      this.counters.add((entry.sourceIndex ?? -1) + 1);
      if (!this.following && shows) {
        this.unseen += 1;
      }
    }

    if (evicted?.kind === 'line') {
      this.counters.evict((evicted.sourceIndex ?? -1) + 1);
    }

    const layout = this.layout;
    if (layout === undefined) {
      return this.view.pushed(entry, evicted) + this.trim();
    }

    // A list that wraps keeps a row of its index for each entry of the buffer, and counts what left its head in px: a marker that became the lead is one row that did not leave (as in `LineView.pushed`).
    const lead = this.view.hasLead;
    const rows = this.view.pushed(entry, evicted);
    this.shiftedPx +=
      layout.append(entry, shows, evicted) - (!lead && this.view.hasLead ? layout.markerHeight : 0);
    return rows + this.trim();
  }

  /** Gives up the oldest entries past the buffer's bound of characters, as a smaller capacity does; returns how many rows left the head of the view. */
  private trim(): number {
    const lost = this.buffer.trim();
    if (lost.length === 0) {
      return 0;
    }

    for (const entry of lost) {
      if (entry.kind === 'line') {
        this.counters.evict((entry.sourceIndex ?? -1) + 1);
      }
    }

    const lead = this.view.hasLead;
    const rows = this.view.shrunk(lost);
    if (this.layout !== undefined) {
      this.shiftedPx +=
        this.layout.evict(lost) - (!lead && this.view.hasLead ? this.layout.markerHeight : 0);
    }

    return rows;
  }

  /**
   * The head of the buffer lost entries, and the list lost `shift` of them (fewer when a level filter hid some): the matches of those lines go, a selection is
   * clipped to what the buffer still holds, and a reader scrolled back stays on their line by the rows of the list that left, and moves for none when none did.
   */
  private afterEviction(shift: number, px: number): void {
    this.search.trim(this.buffer.first);
    this.selection = this.clip(this.selection);
    if (shift > 0 && !this.following) {
      this.scrollTop = Math.max(
        0,
        this.scrollTop - (this.layout === undefined ? shift * this.rowHeight : px),
      );
      this.issue(this.scrollTop);
    }
  }

  private clip(selection: Selection | undefined): Selection | undefined {
    if (selection === undefined) {
      return undefined;
    }

    const first = this.buffer.first;
    if (Math.max(selection.anchor, selection.focus) < first) {
      return undefined;
    }

    return selection.anchor >= first && selection.focus >= first
      ? selection
      : { anchor: Math.max(selection.anchor, first), focus: Math.max(selection.focus, first) };
  }

  /** The match that is current unless the reader chose one: the newest while following, else the first at or after the line they read. */
  private pickCurrent(): void {
    this.searchRevision = this.search.version;
    if (this.search.count === 0) {
      this.currentMatch = 0;
      return;
    }

    if (!this.autoCurrent && this.search.hit(this.currentMatch)) {
      return;
    }

    if (this.following) {
      this.currentMatch = this.search.at(this.search.count - 1);
      return;
    }

    const first = this.view.ordinalAt(this.firstRow(this.scrollTop));
    this.currentMatch = this.search.after(first - 1) ?? this.search.at(this.search.count - 1);
  }

  /** Scrolls the least that shows the row `index`; following ends when that leaves the end of the log, and begins when it reaches it. */
  private reveal(index: number): void {
    const top = this.effectiveTop();
    const rowTop = this.topOf(index);
    const height = this.heightOf(index);
    let next = top;
    if (rowTop < top) {
      next = rowTop;
    } else if (rowTop + height > top + this.viewport) {
      // A row taller than the view is shown from its top: a reader who steps into a long line starts at its start.
      next =
        this.layout !== undefined && height > this.viewport
          ? rowTop
          : rowTop + height - this.viewport;
    }

    if (next === top) {
      this.publish(undefined);
      return;
    }

    this.scrollTo(next);
  }

  /** Scrolls to `next` (clamped to the content); following ends when that leaves the end of the log, and begins when it reaches it. */
  private scrollTo(next: number): void {
    this.scrollTop = this.clampTop(next);
    if (this.scrollTop >= this.maxTop() - 1) {
      this.following = true;
      this.unseen = 0;
      this.tellSoon();
    } else {
      this.leaveEnd();
    }

    this.publish(this.scrollTop);
  }

  /**
   * An arrow or a page key while the active line is taller than the view and is in it: the view moves down or up inside the line, by a line of text for an arrow and by a page less a line (the context) for a page key, and the active line stays until the
   * edge of the line that the key goes to is in view; the key then moves to the next line, or the previous. Without it a page of a line of 924 px in a view of 600 px is one line, and the middle of the line is skipped. True when the view moved.
   */
  private scrollWithin(move: ActiveMove): boolean {
    const layout = this.layout;
    const focus = this.selection?.focus;
    if (
      layout === undefined ||
      focus === undefined ||
      move === 'home' ||
      move === 'end' ||
      this.viewport <= 0
    ) {
      return false;
    }

    const place = this.view.lowerBound(focus);
    if (place >= this.view.length || this.view.ordinalAt(place) !== focus) {
      return false;
    }

    const height = this.heightOf(place);
    const top = this.effectiveTop();
    const rowTop = this.topOf(place);
    if (height <= this.viewport || rowTop >= top + this.viewport || rowTop + height <= top) {
      return false;
    }

    const step =
      typeof move === 'number'
        ? layout.lineHeight
        : Math.max(layout.lineHeight, this.viewport - layout.lineHeight);
    const down = typeof move === 'number' ? move > 0 : move === 'pageDown';
    // Down while the bottom of the line is below the view, up while its top is above it (by the edge, which is the viewport's own, a px of nothing): the view goes by a step, and not past the edge it goes to.
    if (down && rowTop + height > top + this.viewport + BOTTOM_EDGE) {
      this.scrollTo(Math.min(top + step, rowTop + height - this.viewport));
      return true;
    }

    if (!down && rowTop < top - BOTTOM_EDGE) {
      this.scrollTo(Math.max(top - step, rowTop));
      return true;
    }

    return false;
  }

  /** Where the reader is, for a change of the rows to put them back: the line first in view, and how far into it. Undefined while they follow the end (the end is where they stay) and for a list with no row. */
  private anchor(): Anchor | undefined {
    return this.following ? undefined : this.anchorAt(this.scrollTop);
  }

  /** The line first in view when the list is scrolled to `top`, and how far into it: undefined for a list with no row. */
  private anchorAt(top: number): Anchor | undefined {
    if (this.view.length === 0) {
      return undefined;
    }

    const index = this.firstRow(top);
    return { ordinal: this.view.ordinalAt(index), within: top - this.topOf(index) };
  }

  /**
   * Puts a reader who is scrolled back on the line they were looking at: the line, or the next one that shows when the rows no longer have it. A list that wraps puts them as far into it as they were, or at its end when it is shorter now; a list
   * of one row height puts them at its top, as it always has. A reader who follows the end is left to the command that pins them to it.
   */
  private restore(anchor: Anchor | undefined, keepWithin = this.layout !== undefined): void {
    if (this.following) {
      return;
    }

    if (anchor === undefined) {
      this.scrollTop = this.clampTop(0);
    } else {
      const index = this.view.lowerBound(anchor.ordinal);
      const within =
        keepWithin && index < this.view.length && this.view.ordinalAt(index) === anchor.ordinal
          ? Math.min(anchor.within, Math.max(0, this.heightOf(index) - 1))
          : 0;
      this.scrollTop = this.clampTop(this.topOf(index) + within);
    }

    this.issue(this.scrollTop);
  }

  /** The rows are laid out again for other columns, another line height or another density: the reader keeps the line they were looking at, and a reader who follows the end stays at it. The layout chooses the cap of a line that is cut (from 50). */
  private relayout(anchor: Anchor | undefined): void {
    const layout = this.layout;
    if (layout === undefined) {
      return;
    }

    layout.rebuild(this.buffer, this.shows, false);
    this.restore(anchor);
    this.publish(this.following ? 'end' : undefined);
  }

  /** The rows are taller than an engine scrolls: they are built again, with the largest cap of a line that is cut under which they fit, and the reader keeps the line they were looking at. */
  private guardHeight(): void {
    const layout = this.layout;
    if (layout === undefined) {
      return;
    }

    const anchor = this.anchor();
    layout.rebuild(this.buffer, this.shows, false);
    this.restore(anchor);
  }

  // ---- geometry helpers ----

  private maxTop(): number {
    return Math.max(0, this.contentHeight() - this.viewport);
  }

  private clampTop(top: number): number {
    return Math.min(Math.max(0, top), this.maxTop());
  }

  /** Where the list is scrolled to: the end of the log while following, else where the reader left it. */
  private effectiveTop(): number {
    return this.following ? this.maxTop() : this.scrollTop;
  }

  /** How high the content is, in px: every row of the list, the lead's included. */
  private contentHeight(): number {
    const layout = this.layout;
    return layout === undefined
      ? this.view.length * this.rowHeight
      : (this.view.hasLead ? layout.markerHeight : 0) + layout.total;
  }

  /** How far down the top of row `index` of the list is, in px; the height of the content for the end. */
  private topOf(index: number): number {
    const layout = this.layout;
    if (layout === undefined) {
      return index * this.rowHeight;
    }

    if (index >= this.view.length) {
      return this.contentHeight();
    }

    if (this.view.hasLead) {
      return index === 0
        ? 0
        : layout.markerHeight + layout.offsetOf(this.view.ordinalAt(index) - this.buffer.first);
    }

    return layout.offsetOf(this.view.ordinalAt(index) - this.buffer.first);
  }

  /** How high row `index` of the list is, in px. */
  private heightOf(index: number): number {
    const layout = this.layout;
    if (layout === undefined) {
      return this.rowHeight;
    }

    return index === 0 && this.view.hasLead
      ? layout.markerHeight
      : layout.heightAt(this.view.ordinalAt(index) - this.buffer.first);
  }

  /**
   * Where a list that wraps scrolls to put the match of the line at `index` in the middle of the view: the middle of the visual row that holds the first match of the line (a match is a line, and a line with several is shown at its first). A line
   * that is cut and whose match is not drawn whole is expanded, so that the match is on the screen; an expansion that is refused leaves the line cut, and the last row it draws is the one shown.
   */
  private matchTop(layout: WrapLayout, index: number): number {
    const entry = this.view.at(index);
    const pattern = this.search.pattern;
    let row = 0;
    if (entry.kind === 'line' && pattern !== null) {
      const first = matchRanges(entry.text, pattern, 1)[0];
      if (first !== undefined) {
        if (first[1] > layout.drawn(entry)) {
          layout.toggle(entry.n - this.buffer.first, entry);
        }

        row = layout.rowOf(entry, first[0]);
      }
    }

    // The first row of text sits in the density's row, with half of what that row has over a line above it: the middle of the row `row` of text is that, and `row` lines, and half a line.
    return (
      this.topOf(index) +
      (layout.markerHeight - layout.lineHeight) / 2 +
      row * layout.lineHeight +
      layout.lineHeight / 2 -
      this.viewport / 2
    );
  }

  /** The row of a list that wraps which has the offset `px`, clamped to the rows there are: the lead is the first row, and the index says which entry the rest of the offset is in. A field, so that the window is given it as it is. */
  private readonly wrappedRowAt = (px: number): number => {
    const layout = this.layout;
    const count = this.view.length;
    if (layout === undefined || count === 0) {
      return 0;
    }

    let offset = px;
    if (this.view.hasLead) {
      if (offset < layout.markerHeight) {
        return 0;
      }

      offset -= layout.markerHeight;
    }

    return Math.min(count - 1, this.view.lowerBound(this.buffer.first + layout.rowAt(offset)));
  };

  /** The first row in view when the list is scrolled to `top`: the row that holds the offset. */
  private firstRow(top: number): number {
    return this.layout === undefined
      ? Math.min(this.view.length - 1, Math.floor(top / this.rowHeight))
      : this.wrappedRowAt(top);
  }

  /** The last row in view, the row the viewport's bottom edge cuts included (a row that begins at the edge is not in view), given the first. */
  private lastRow(top: number, first: number): number {
    if (this.layout === undefined) {
      return Math.min(
        this.view.length - 1,
        Math.max(first, Math.ceil((top + this.viewport) / this.rowHeight) - 1),
      );
    }

    return Math.max(first, this.wrappedRowAt(top + this.viewport - BOTTOM_EDGE));
  }

  /** The rows in view: the rows the viewport touches, one cut by its top or its bottom included (the mock's `visibleRows`: a page is that many less one). */
  private rowsInView(top: number, first: number): number {
    if (this.layout === undefined) {
      return Math.max(
        1,
        Math.ceil((top + this.viewport) / this.rowHeight) - Math.floor(top / this.rowHeight),
      );
    }

    return this.lastRow(top, first) - first + 1;
  }

  private computeWindow(): RowWindow {
    if (this.layout !== undefined) {
      // No row is mounted for a list that has not been told its columns: a line has none to break at, and drawn whole it may be a million characters, mounted in a commit before the one that measures the list.
      if (this.layout.columns === 0) {
        return { start: 0, end: 0 };
      }

      // The overscan is in px: a row is the height its text makes, and ten of them above the view and ten below it may be thousands of characters each.
      return windowOfPx({
        count: this.view.length,
        rowAt: this.wrappedRowAt,
        viewport: this.viewport,
        scrollTop: this.effectiveTop(),
        overscan: OVERSCAN_ROWS * this.rowHeight,
        step: RANGE_STEP * this.rowHeight,
      });
    }

    return windowOf({
      count: this.view.length,
      rowHeight: this.rowHeight,
      viewport: this.viewport,
      scrollTop: this.effectiveTop(),
      overscan: OVERSCAN_ROWS,
      step: RANGE_STEP,
    });
  }

  private sameWindow(): boolean {
    const next = this.computeWindow();
    return (
      next.start === this.snapshot.window.start &&
      next.end === this.snapshot.window.end &&
      this.view.length === this.snapshot.count
    );
  }

  // ---- publishing ----

  /** Records a scroll command (a place, or the end), without publishing. */
  private issue(top: number | 'end'): void {
    this.commandId += 1;
    this.command = { id: this.commandId, top };
  }

  private makeSearchSnapshot(): SearchSnapshot {
    const search = this.search;
    return {
      options: this.options,
      status: search.status,
      count: search.count,
      pattern: search.pattern,
      current: this.currentMatch,
      position: this.currentMatch === 0 ? 0 : search.indexOf(this.currentMatch) + 1,
      capped: search.status === 'capped',
      deepening: search.deepening,
    };
  }

  private makeSnapshot(): ViewSnapshot {
    const window = this.computeWindow();
    const pattern = this.searchSnapshot.pattern;
    const sourceColumn = this.sources.count > 1;
    const layout = this.layout;
    const rows: ViewRow[] = [];
    let measure = false;
    for (let index = window.start; index < window.end; index += 1) {
      const entry = this.view.at(index);
      const line = entry.kind === 'line';
      const wrap = layout === undefined || entry.kind !== 'line' ? undefined : layout.shape(entry);
      if (wrap?.measure === true) {
        measure = true;
      }

      rows.push({
        entry,
        hit: line && pattern !== null && this.search.hit(entry.n),
        source: sourceColumn && line ? this.sources.tag(entry.source) : undefined,
        wrap,
      });
    }

    return {
      version: this.revision,
      count: this.view.length,
      buffered: this.buffer.lines,
      rows,
      window,
      following: this.following,
      selection: this.selection,
      search: this.searchSnapshot,
      scroll: this.command,
      minRank: this.view.rank,
      sourceColumn,
      leveled: this.leveled,
      timed: this.timed,
      opening: this.opening.progress,
      sourcesHidden: this.view.length === 0 && this.hidesEverything(),
      sourceTags: this.sources.tags(),
      sourceWords: this.sources.words(),
      wrap:
        layout === undefined
          ? undefined
          : {
              height: this.contentHeight(),
              top: this.topOf(window.start),
              columns: layout.columns,
              cap: layout.cap,
              epoch: layout.epoch,
              measure,
            },
    };
  }

  /** Publishes a snapshot and tells the listeners; `command` is the place the list must go to, if it must move. */
  private publish(command: number | 'end' | undefined): void {
    if (command !== undefined) {
      this.issue(command);
    }

    const next = this.makeSearchSnapshot();
    const previous = this.searchSnapshot;
    if (
      next.status !== previous.status ||
      next.deepening !== previous.deepening ||
      next.count !== previous.count ||
      next.current !== previous.current ||
      next.position !== previous.position ||
      next.pattern !== previous.pattern ||
      next.options !== previous.options
    ) {
      this.searchSnapshot = next;
    }

    this.revision += 1;
    this.measureDue = false;
    this.snapshot = this.makeSnapshot();
    for (const listener of [...this.listeners]) {
      listener();
    }

    this.refreshControls();
    this.requestStats();
  }

  // ---- the controls ----

  private readControls(): LogViewState {
    const feed = this.stream.getSnapshot();
    return {
      following: this.following,
      drawn: this.view.lineCount > 0,
      held: this.buffer.lines > 0,
      paused: feed.paused,
      feed: feed.state,
    };
  }

  /** Reads what a control reads and tells its listeners when one of the five moved: a line that arrives moves none of them after the first. */
  private refreshControls(): void {
    const next = this.readControls();
    const was = this.controls;
    if (
      was.following === next.following &&
      was.drawn === next.drawn &&
      was.held === next.held &&
      was.paused === next.paused &&
      was.feed === next.feed
    ) {
      return;
    }

    this.controls = next;
    for (const listener of [...this.controlsListeners]) {
      listener();
    }
  }

  // ---- the strip ----

  /**
   * Starts the series of the feed's count of live lines against the clock. `fresh`: from the feed's count now (the view starts or comes back, and the lines the feed counted before are its past). Otherwise it is the
   * feed's wake-up, and a sample is taken only when the last is older than the window, which is a feed that was quiet and speaks: from the last count, which the quiet left unchanged, so the lines that woke it
   * are counted, and from now, so the quiet is not. The clock's tells take every other sample. A feed with no count (`live` undefined: its sources are replaying, or it never says) has no series: the rate is
   * not known, and it starts again from the count the feed gives when it has one.
   */
  private sample(fresh: boolean): void {
    const live = this.stream.stats().live;
    if (live === undefined) {
      this.loseRate();
      return;
    }

    const at = this.now();
    const last = this.arrivals.at(-1);
    if (this.rateKnown && !fresh && last !== undefined && at - last.at < RATE_WINDOW_MS) {
      return;
    }

    // A rate that was not known has no count to continue from: it starts from the one the feed gives now. A view that starts or comes back starts from it too.
    const count = fresh || last === undefined || !this.rateKnown ? live : last.live;
    this.startRate(at, count);
  }

  /** The feed has no count of live lines: no rate is known, and no series is kept for the next one. */
  private loseRate(): void {
    this.arrivals.length = 0;
    this.rateKnown = false;
    this.lastRate = 0;
  }

  /** The series starts at `at` from `live`. A rate that was not known reads 0.0 until a span long enough exists (the mock's strip reads 0.0 before its first live lines); one that was keeps what it last told. */
  private startRate(at: number, live: number): void {
    this.arrivals.length = 0;
    this.arrivals.push({ at, live });
    this.rateKnown = true;
  }

  private computeStats(): StatsSnapshot {
    const at = this.now();
    const feed = this.stream.stats();
    if (feed.live === undefined) {
      this.loseRate();
    } else if (!this.rateKnown) {
      this.startRate(at, feed.live);
    } else {
      // The baseline is the newest sample that is at least a window old, else the oldest: the series is the feed's counter against the wall clock, taken at each tell.
      while ((this.arrivals.at(1)?.at ?? Number.POSITIVE_INFINITY) <= at - RATE_WINDOW_MS) {
        this.arrivals.shift();
      }

      const base = this.arrivals.at(0);
      if (base !== undefined && at - base.at >= STATS_INTERVAL_MS) {
        this.lastRate = Math.round(((feed.live - base.live) / ((at - base.at) / 1000)) * 10) / 10;
      }

      this.arrivals.push({ at, live: feed.live });
    }

    return {
      shown: this.view.lineCount,
      total: this.buffer.lines,
      rate: this.rateKnown ? this.lastRate : undefined,
      held: feed.held,
      unseen: this.unseen,
      dropped: this.buffer.evictedLines + this.unread,
      unread: this.unread,
      capacity: this.buffer.capacity,
      charBound: this.buffer.actingCharBound,
    };
  }

  /** Takes the strip's numbers as they are now and tells its listeners when one moved; returns whether one did. */
  private tellStats(): boolean {
    const next = this.computeStats();
    if (sameStats(this.stats, next)) {
      return false;
    }

    this.stats = next;
    for (const listener of [...this.statsListeners]) {
      listener();
    }

    return true;
  }

  /**
   * Tells the counters whose lines a batch says were dropped: those the feed names (`droppedBySource`), exactly, and the rest of the drop, or the whole of it when the feed names none, to the source of the line that
   * follows the gap, as an estimate: the lines a feed drops are the oldest it holds, from whichever source, and the one most likely to be filling it is the source that is still writing.
   */
  private countDropped(batch: LogFeedBatch): void {
    let named = 0;
    for (const [id, lines] of Object.entries(batch.droppedBySource ?? {})) {
      if (lines > 0) {
        this.counters.drop(this.sources.slotOf(id), lines, true);
        named += lines;
      }
    }

    if (named < batch.dropped) {
      this.counters.drop(
        batch.lines[0] === undefined ? 0 : this.sources.slotOf(batch.lines[0].source),
        batch.dropped - named,
        false,
      );
    }
  }

  /** The strip is told, and with it the counts of the sources move on for a reader; whoever watches them is told when a count moved since the last time. */
  private tellCounts(): void {
    this.countsTick += 1;
    if (this.counters.version === this.countsToldAt) {
      return;
    }

    this.countsToldAt = this.counters.version;
    for (const listener of [...this.countsListeners]) {
      listener();
    }
  }

  /**
   * Arms the strip's clock: after STATS_INTERVAL_MS the strip is DUE, and a frame tells it. It is not told from the timer: a timer is its own task, and a commit in
   * it would be one more than the frame's own (MNR-L2: at most one commit a frame whatever the rate; the bench counted 64 a second at 60 frames).
   */
  private requestStats(): void {
    if (this.cancelStats !== undefined || this.unsubscribe === undefined) {
      return;
    }

    this.cancelStats = this.timer(() => {
      this.cancelStats = undefined;
      this.statsDue = true;
      this.requestFrame();
    }, STATS_INTERVAL_MS);
  }

  /** A person's action changed a number the strip counts (the minimum level, the end reached): the next frame tells it, not the clock. */
  private tellSoon(): void {
    this.statsDue = true;
    this.requestFrame();
  }
}
