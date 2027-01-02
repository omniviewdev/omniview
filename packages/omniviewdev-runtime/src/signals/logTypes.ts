// The types of a log session: what `openSignalLogs` (src/signals/logs.ts) hands back, as the curated entry `@omniviewdev/runtime/ui/v2` exports them.
//
// A session shows the lines of a SET of sources: the pods that a workload owns, the log files of the instances of a group. The plugin owns the catalog of the sources of a resource, which of them stream, and the limit on how many do; the session keeps
// the lines of the ones that stream and says, for each source, what it is doing. The object it hands back is a kit `LogFeed` as it is (a type test proves it: ui-next/plugins/contract/logFeedSession.test.ts), with a `close`, and with more that a viewer
// of several sources needs: the sources and their states, the counts of the session, what its resource declares, and the calls that page its catalog and change its selection.

import type { AppError } from '../errors/types';
import type { SignalSubjectRequest } from './request';

/** How serious a line is: the source's word, or what the host read in the text of the line. */
export type LogLineLevel = 'trace' | 'debug' | 'info' | 'warn' | 'error' | 'fatal';

/** `previous` is output kept from an earlier instance of the source, `system` a message of the plugin's reader itself. */
export type LogLineOrigin = 'current' | 'previous' | 'system';

/** One line of a log. Immutable: a consumer may keep the object and compare it by identity. */
export interface LogLine {
  /** The line's number in the log, from 1, in the order that a reader sees. A jump is a gap: the host no longer had the lines between. */
  readonly seq: number;
  /** The id of the source the line came from (for a Pod, `pod/container`); '' when the backend names none. The same string for every line of a source. */
  readonly source: string;
  /** When the backend says the line was written, as the RFC 3339 text it sent; '' when it has no time for it, and for a line that says it as a number (`atUs`). */
  readonly timestamp: string;
  /** When the source says the line was written, in microseconds since the Unix epoch: the time of a signal log's line. A view orders and shows the line by it. */
  readonly atUs?: number | undefined;
  /** The line as a person reads it: the colors that its writer gave it are in `spans`, and its escapes are gone. */
  readonly text: string;
  /** The level of the line; undefined when neither its source gave one nor its text says one. */
  readonly level: LogLineLevel | undefined;
  /** Where the line comes from. */
  readonly origin: LogLineOrigin;
  /** The places of the text that stand out, for the kit's log view to color (`LogFeedLine.spans`). Absent: none. */
  readonly spans?: string | undefined;
  /** The line is the log's own word that the lines of a source that joined later follow, and none that a source wrote. */
  readonly marker?: boolean | undefined;
}

/** What one `read` returns. A batch ends where lines are missing, whatever it was asked for, and the batch that gives the lines after them says how many, so the row that says it stands where they were. */
export interface LogSessionBatch {
  /** At most the `max` asked for, oldest first. Empty while the session is paused or closed, or when nothing is held. */
  readonly lines: readonly LogLine[];
  /** How many lines are missing between the previous batch and `lines[0]`: the host no longer had them. */
  readonly dropped: number;
  /** How many lines are still held after this batch. A consumer that stopped at `max` reads again while this is above 0. */
  readonly held: number;
  /** These are the first lines of another log: what was read before is no part of it. It is so once a session has other sources than another that shared its log. */
  readonly fresh?: boolean | undefined;
}

/**
 * `starting` until the backend says the sources are connected or a line arrives; `streaming`; `paused` while `pause()` holds reads (the backend still
 * sends); `ended` when the session is over, which a finite read does by itself and `close()` does by hand; `failed` with a `cause`.
 */
export type LogStreamState = 'starting' | 'streaming' | 'paused' | 'ended' | 'failed';

/**
 * Where a source stands in the replay of the lines it already held when its stream opened, as the BACKEND says it (never as the session works it out): `replaying` while markers will come for the session
 * and the source's word that its replay is over is not in yet; `live` from that word (SOURCE_CAUGHT_UP) on; `unknown` when the backend will say nothing about it. A source that reopens is `replaying` again
 * from the word that it did, and `live` again at its next marker; a source that is never marked stays `replaying` (it is not turned `live` by waiting).
 */
export type LogSourceReplay = 'replaying' | 'live' | 'unknown';

/** Counters of the buffer. Read them when a frame draws: they change with every batch and are not part of the snapshot. */
export interface LogStreamStats {
  /** Lines accepted since the session opened, dropped ones included. */
  readonly received: number;
  /** Lines that the host no longer had when it came to them. */
  readonly dropped: number;
  /** Lines held now, waiting for `read`. */
  readonly held: number;
  /**
   * The lines a rate may be made of, counted as they come: those that are neither part of a replay nor older than the look of the view, of a source that has said that its replay is over. It only goes up. `undefined` while no source that is still going has said so.
   */
  readonly live: number | undefined;
}

/** A narrowing by one dimension (a key of the labels of the sources): the sources whose value for `key` is one of `values`, or, with `not`, is none of them. A source with no value for the key fails a positive filter and passes a negated one. */
export interface LogSourceFilter {
  readonly key: string;
  readonly values: readonly string[];
  readonly not?: boolean | undefined;
}

/** What a search says, kept as a rule: a source matches it when it satisfies every part that is set. */
export interface LogSourceRule {
  /** Only the sources inside the plugin's default rule (for a workload: its regular containers). */
  readonly defaultsOnly?: boolean | undefined;
  /** A case-insensitive substring of the source's label, id or one of its values of a dimension. */
  readonly text?: string | undefined;
  readonly where?: readonly LogSourceFilter[] | undefined;
}

/**
 * Which sources of a session stream: the sources any rule matches, and the ones named in `include` (pinned), and never the ones in `exclude`. A selection with no rule is fixed: sources that join the catalog later are not selected.
 * A source is named by the id that its lines and its listing carry (`LogLine.source`, `LogSessionSource.id`), which the plugin gave it.
 */
export interface LogSourceSelection {
  readonly rules: readonly LogSourceRule[];
  readonly include: readonly string[];
  readonly exclude: readonly string[];
}

/** What to read, and how. What cannot change (follow, tail, since, previous) is fixed for the life of the session. */
export interface SignalLogRequest {
  /** The plugin that serves the signal, by the id it is installed under: it is the subject's plugin. */
  readonly plugin: string;
  /** The connection to read through: the subject's. */
  readonly connection: string;
  /** The one resource whose log is read; left out, the connection itself. */
  readonly subject?: Pick<SignalSubjectRequest, 'reference' | 'part'> | undefined;
  /** The id of a logs signal, as the catalog of the subject lists it. */
  readonly signal: string;
  /** Which sources stream. Absent: the source's default sources; to select none, give a selection with nothing in it. */
  readonly selection?: LogSourceSelection | undefined;
  /** How many sources may stream at once. Absent or 0: the source's default. */
  readonly limit?: number | undefined;
  /** Keep reading as lines are written (default true). */
  readonly follow?: boolean | undefined;
  /** The lines wanted for the whole view, which the sources share (default 1,000, and none with a time to start from). 0 sets no tail. */
  readonly tail?: number | undefined;
  /** Start from this many seconds ago (0 is none). */
  readonly sinceSeconds?: number | undefined;
  /** Start from this time. Not with `sinceSeconds`. */
  readonly since?: Date | undefined;
  /** Read the previous instance of each source. */
  readonly previous?: boolean | undefined;
  /**
   * What each source is drawn as where it is a control of its own (a chip, a row of the picker; never a line): the keys of the window's visual store for it, made with the visual key helpers (a container is its Pod's
   * key with `['container', name]`). Called once for a source and again only when its labels change, so a source's object stays the same. Absent: sources carry no visual.
   */
  readonly sourceVisual?:
    | ((source: LogSourceVisualInput) => LogSourceVisual | undefined)
    | undefined;
}

/** What `sourceVisual` is told of a source. */
export interface LogSourceVisualInput {
  readonly id: string;
  readonly label: string;
  readonly labels: Readonly<Record<string, string>>;
}

/** A source's keys in the window's visual store: its own visual, and the type it defaults to. The view draws its own glyph while the store has neither. */
export interface LogSourceVisual {
  readonly visual?: string | undefined;
  readonly type?: string | undefined;
}

/** How a session begins. */
export interface LogSessionOpenOptions {
  /** The session of a page before this one (`LogSessionHandover.session`) whose log is read on, from its first line that is held. That session ends. Absent: the log is asked for anew. */
  readonly resume?: string | undefined;
}

/** What a source is doing, as the host says it: `available` is in the catalog and not selected, `waiting` is selected and without a slot, `pending` is not openable yet; the rest is what a stream is doing. */
export type LogSessionSourceState =
  | 'available'
  | 'waiting'
  | 'pending'
  | 'connecting'
  | 'streaming'
  | 'reconnecting'
  | 'ended'
  | 'failed'
  | 'removed';

/** Why a source waits: the session's limit on the sources that stream at once, or a breaker that holds promotions back after failures of one class. A reason this runtime does not know is none. */
export type LogSessionWaitingReason = 'limit' | 'breaker';

/** What a page that is loaded again needs to read on the log of a session ({@link LogSession.handover}): plain data. */
export interface LogSessionHandover {
  /** What `LogSessionOpenOptions.resume` takes. It is another one after a connection to the host that was lost. */
  readonly session: string;
  /** What the log was asked for, with the sources that were chosen since. */
  readonly request: SignalLogRequest;
}

/** A source of a session, as far as the host's listing and events tell. An object for a source is the same until something in it changes. */
export interface LogSessionSource {
  /** The id that lines name in `LogLine.source`, which the plugin gave the source. */
  readonly id: string;
  /** The full name of the source, for a tooltip, a copy and an export; its id when the plugin gave none. */
  readonly label: string;
  /** The values of the dimensions of the source (for a container: `pod`, `container`, `node`). */
  readonly labels: Readonly<Record<string, string>>;
  readonly state: LogSessionSourceState;
  /** The plugin's last words about the source: how it failed, why it ended, the error behind a reconnect. */
  readonly message?: string | undefined;
  /** The class of the failure of a failed source (`FORBIDDEN`, `NOT_FOUND`, ...). */
  readonly code?: string | undefined;
  /** Why the source waits, when it does. */
  readonly waitingReason?: LogSessionWaitingReason | undefined;
  /** Where the source stands in the replay of the lines it already held when its stream opened, as the host says it: `replaying` until it says the replay is over, `live` after, `unknown` when it says nothing. */
  readonly replay: LogSourceReplay;
  /** The source is selected: it streams, or waits for a slot. */
  readonly selected: boolean;
  /** The selection names the source: it stays selected whatever the rules say. */
  readonly pinned: boolean;
  /** The source's keys in the window's visual store, from the request's `sourceVisual`. Absent: none. */
  readonly visual?: LogSourceVisual | undefined;
}

/** The counts of a session, as the plugin says them. A count it does not know is absent, never 0. */
export interface LogSessionSummary {
  /** How many sources the catalog holds. */
  readonly total?: number | undefined;
  /** How many of them are selected. */
  readonly selected?: number | undefined;
  /** How many hold a slot. */
  readonly streaming: number;
  readonly waiting?: number | undefined;
  readonly pending?: number | undefined;
  readonly failed?: number | undefined;
  /** The class of the failure that holds promotions back, or of the latest failed source; empty when there is none. */
  readonly failureClass: string;
  /** How many sources may stream at once now, and the most the resource allows. */
  readonly limit: number;
  readonly ceiling: number;
  /** Counts the changes of the selection, the limit and the catalog (it starts at 1); a change of the state of a source does not count. */
  readonly revision: number;
  /** The plugin has stopped following its catalog: the list is no longer live, and the sources that stream keep streaming. */
  readonly catalogStopped: boolean;
  /** How many sources the catalog leaves out, when the source says (a signal log does). */
  readonly unlisted?: number | undefined;
}

/** A key the sources of a resource vary by, as the plugin declares it, in the order that matters. */
export interface LogSessionDimension {
  readonly key: string;
  /** What a person calls it. */
  readonly label: string;
}

/** An option of the logs of a resource that the plugin supports, with the word a view shows for it. */
export interface LogSessionOption {
  readonly label: string;
}

/** Which of the options that a session may be opened with the resource of the session supports. A view offers an option only when it is here. */
export interface LogSessionSupportedOptions {
  /** Start from a time. */
  readonly since?: LogSessionOption | undefined;
  /** Read the previous instance. */
  readonly previous?: LogSessionOption | undefined;
  /** Share a tail budget out. */
  readonly tail?: LogSessionOption | undefined;
}

/** Why a session failed. It is the failure of the session itself, which the kit shows for a feed whose state is `failed`: that every selected source failed is a `LogSessionStalled`, and not a cause. */
export interface LogSessionCause {
  /** `create`: the call that opens the session failed. `session`: the session failed, its plugin stopped, or the connection to it was lost. */
  readonly stage: 'create' | 'session';
  /** One sentence to show: the host's or the plugin's own message, or what the runtime makes of the failed call. */
  readonly message: string;
  /** The class of the failure (`FORBIDDEN`, `NOT_FOUND`, ...), when one is named. */
  readonly failureClass?: string | undefined;
  /** The runtime's reading of the error, when a call failed (stage `create`). */
  readonly error?: AppError | undefined;
}

/**
 * Why nothing streams while the session stays open: no source holds a slot, at least one selected source failed, and none waits for a slot or is not openable yet, so nothing starts by itself. The session is not failed, and its `cause` stays undefined: a view says it in the place
 * of the lines ("No source is streaming · 20 failed: Forbidden"). It is taken back as soon as a source holds a slot again.
 */
export interface LogSessionStalled {
  /** The class of the failure that holds promotions back, as the plugin gives it, or else the class of the first source that failed (`FORBIDDEN`, `NOT_FOUND`, ...), when one is named. */
  readonly failureClass?: string | undefined;
  /** How many selected sources failed: the plugin's count when it gave one, and the listing's otherwise. */
  readonly failed: number;
  /** One sentence to show: the words of the first source that failed, or the runtime's own when it gave none. */
  readonly message: string;
}

/**
 * Why nothing streams yet, or any more, while the session goes on trying: no source streams, and the sources that hold a slot failed for a reason that may pass and are opened again after a wait. It holds through each new attempt, and is
 * gone as soon as a source streams or none is tried any more.
 */
export interface LogSessionRetrying {
  /** The class of the failure, as the plugin gives it (`unavailable`, `deadline`, `internal`, ...). */
  readonly failureClass: string;
  /** One sentence to show: the class in words. */
  readonly message: string;
}

/**
 * The status of a session. A new object when something in it changed, the same one otherwise: the state, the pause, the cause, the stall, the list of sources, the counts, and what the resource declares. Changes to the sources, the counts, the stall and the declarations reach
 * subscribers at most every 50 ms (and before the lines of a source whose change is not published yet are announced); a change of the state or the pause, at once.
 */
export interface LogSessionSnapshot {
  /** The session's id, which is another one after a connection to the host that was lost. */
  readonly id: string;
  /** Where the session is. `paused` while `pause()` holds reads, unless it has ended or failed. */
  readonly state: LogStreamState;
  /** True from `pause()` to `resume()`, whatever `state` says. */
  readonly paused: boolean;
  /** True, and for good, once access to the logs has ended: the session holds nothing, and a view lets go of what it was given (`LogFeedSnapshot.revoked`). */
  readonly revoked?: boolean | undefined;
  /** Why the session failed: defined when `state` is `failed`, and only then, which is how a view reads it. That every selected source failed is `stalled`. */
  readonly cause: LogSessionCause | undefined;
  /** Why nothing streams while the session stays open, when every selected source failed; undefined otherwise. */
  readonly stalled?: LogSessionStalled | undefined;
  /** Why nothing streams while the session opens its sources again after failures; undefined otherwise. */
  readonly retrying?: LogSessionRetrying | undefined;
  /** The first lines wait until the sources that were there at the start have caught up with what they held: how many have, of how many. Undefined when nothing waits. */
  readonly opening?: { readonly ready: number; readonly of: number } | undefined;
  /**
   * The sources the host listed, in the order the session heard of them: the whole catalog while it is small (50 sources), and otherwise the selected ones, which are those that hold a slot and then the rest in streaming order. A source
   * a line names that the host did not list is listed as streaming. To read the rest of a large catalog, page it with `sources.list`.
   */
  readonly sources: readonly LogSessionSource[];
  /** The keys the sources of the resource vary by, as the plugin declares them; undefined until the plugin has been asked (for each session), and when it does not list the resource. */
  readonly dimensions: readonly LogSessionDimension[] | undefined;
  /** The counts of the session; undefined until the host has said them. */
  readonly summary: LogSessionSummary | undefined;
  /** What the resource supports of since, previous and the tail budget; none until the plugin has been asked. */
  readonly options: LogSessionSupportedOptions;
}

/** What a page of the catalog is asked for: the sources that match the text, every filter and one of the states. */
export interface LogSourceQuery {
  /** A case-insensitive substring of the label, the id or a value of a dimension. */
  readonly text?: string | undefined;
  readonly where?: readonly LogSourceFilter[] | undefined;
  /** The states a source may be in; none: every state but `removed`. */
  readonly states?: readonly LogSessionSourceState[] | undefined;
  /** How many sources a page holds, from 1 to 200 (default 50). */
  readonly limit?: number | undefined;
}

/** A source of the catalog, as a page lists it. */
export interface LogSourceRow extends Omit<LogSessionSource, 'replay'> {
  /** The plugin's kind of the source. */
  readonly kind: string;
  /** The source is inside the plugin's default rule: a rule that selects the defaults covers it. */
  readonly default: boolean;
}

/** A value of a dimension, with how many sources have it when the plugin knows. */
export interface LogFacetValue {
  readonly value: string;
  readonly count?: number | undefined;
}

/** The values of one dimension among the sources that match every filter but its own: at most twenty, the most frequent first. */
export interface LogFacet {
  readonly key: string;
  readonly values: readonly LogFacetValue[];
  /** The dimension has more values than listed: `facetValues` pages through all of them. */
  readonly more: boolean;
}

/** A page of the catalog, in label order and then id. */
export interface LogSourcePage {
  /** The sources of the page that this runtime knows the state of: a source in a state it does not know is left out. */
  readonly sources: readonly LogSourceRow[];
  /** The cursor of the next page, to keep whole and give back with the same query; absent on the last. */
  readonly next: string | undefined;
  /** The revision of the catalog the page was read at. */
  readonly revision: number;
  /** How many sources the catalog holds, and how many match the query; absent when the plugin does not know. They come with the first page. */
  readonly total?: number | undefined;
  readonly matching?: number | undefined;
  /** The values of each dimension, with counts. They come with the first page. */
  readonly facets?: readonly LogFacet[] | undefined;
}

/** A page of the values of one dimension, in value order. */
export interface LogFacetValuePage {
  readonly values: readonly LogFacetValue[];
  /** The cursor of the next page; absent on the last. */
  readonly next: string | undefined;
}

/** What a new selection did: the revision it produced (a summary with this revision or a later one reflects it) and the limit after the host clamped it. */
export interface LogSelectionResult {
  readonly revision: number;
  readonly limit: number;
}

/**
 * The calls that page the catalog of a session and change its selection. Each waits for the call that opens the session to answer, and fails with its failure when that failed, and with "The log session is closed." for a session that is closed.
 * A call that takes a signal is cancelled when the signal aborts, and rejects with the signal's reason.
 */
export interface LogSessionCatalog {
  /** One page of the catalog: the sources that match the query, from the cursor the previous page gave (undefined for the first). The host holds the catalog; nothing of it is kept here. */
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
  /** Replaces the selection, and the limit unless it is left out (or 0). It answers the revision it produced and never waits for output. */
  readonly select: (selection: LogSourceSelection, limit?: number) => Promise<LogSelectionResult>;
}

/** A name in a line and its value. */
export interface LogLineField {
  /** The name as the line has it; for a member of an object in the line, the path to it (`http.status`). */
  readonly name: string;
  readonly value: string;
  /** The color of the value, as `LogLine.spans` numbers the colors, for the kit's log view to draw. 0 is none. */
  readonly color: number;
}

/** What one line says, as the host read it. */
export interface LogLineDetail {
  /** What the line is written as: `json`, `logfmt`, `klog`, `access`, or `plain` for anything else. */
  readonly format: string;
  /** What the line tells a person: the whole line where no part of it is a message, and '' for a JSON line that has none. */
  readonly message: string;
  /** In the order of the line. */
  readonly fields: readonly LogLineField[];
  /** The line is too long, or has too many fields, for all of them to be here. */
  readonly cut: boolean;
}

/** How many lines of a log were written when. */
export interface LogLineCounts {
  /** When the first step begins, in microseconds since the Unix epoch. */
  readonly fromUs: number;
  /** How long a step is, in microseconds: a round time, chosen so that there are at most 120. */
  readonly stepUs: number;
  /** A step after another with no gap, up to the newest line: how many lines there are of each level, by its rank (1 `trace` to 6 `fatal`), and first of those that have none. Empty when no line has a time. */
  readonly steps: ReadonlyArray<readonly number[]>;
}

/** The store of one log session: its lines, its status, the controls, and the calls on its catalog. Every member works unbound, as `useSyncExternalStore` needs. */
export interface LogSession {
  /** The session's id. */
  readonly id: string;
  /**
   * `useSyncExternalStore`'s first argument. The listener runs when `getSnapshot()` changed, and when held lines (or a count of lost lines, which a batch with no line says) became readable after a `read`, at most once between two reads; in the second case the snapshot is the
   * same object. Returns the function that removes the listener.
   */
  readonly subscribe: (listener: () => void) => () => void;
  /** `useSyncExternalStore`'s second argument. */
  readonly getSnapshot: () => LogSessionSnapshot;
  /** Takes up to `maxLines` held lines out of the session, oldest first. Only one consumer may read a session. */
  readonly read: (maxLines: number) => LogSessionBatch;
  /** What the buffer has taken and let go; read when a frame draws. */
  readonly stats: () => LogStreamStats;
  /** Holds reads: `read` returns nothing until `resume()`. The log goes on in the host. */
  readonly pause: () => void;
  /** Lets reads through again; the lines held come out in slices of the consumer's choosing. */
  readonly resume: () => void;
  /**
   * Stops listening, releases the buffer, every listener and every timer, and closes the session in the host. It is the window's own end of the session, which the host tells nothing of: the state is `ended` at once (`failed` for a session that had failed). The returned
   * promise settles when the host holds nothing of the session: a close that the host refuses is tried again. Safe to call twice.
   */
  readonly close: () => Promise<void>;
  /** The catalog of the session and its selection. */
  readonly sources: LogSessionCatalog;
  /** Whether a view looks at the log (it does from the start). The lines of one that none looks at stay with the host, and come when one does. */
  readonly show: (looked: boolean) => void;
  /** What a page that is loaded again needs to read on this log. */
  readonly handover: () => LogSessionHandover;
  /** What the line of a number (`LogLine.seq`) says: its message and its fields. Undefined when the host does not hold the line any more. */
  readonly readLine: (seq: number) => Promise<LogLineDetail | undefined>;
  /** Counts the lines that the host holds by their time and level, from the line of the number `from` on and without those of the sources `hidden` (their ids). It is asked for; nothing says that the counts are others but the lines that come. */
  readonly countLines: (from: number, hidden: readonly string[]) => Promise<LogLineCounts>;
}
