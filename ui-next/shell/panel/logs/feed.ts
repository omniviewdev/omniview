import type { LogFeed, LogFeedDimension, LogFeedSnapshot, LogFeedSource } from '@omniviewdev/kit';
import type { LogSessionHandover } from '@omniviewdev/runtime/ui/v2';
import type { RouteInput, TabContext } from '../../core/tabs';
import type { ResourceIdentity } from '../resourceSubject';
import type { LogSourceCatalog, LogSourceSelection } from './catalog';

// What the Logs tool of the host reads and is told, in the host's own terms. A plugin's `LogFeedV1` and `LogTargetV1` (plugins/contract/v1.ts) are the same shapes written for plugins; the shell never
// imports the contract (the contract imports the shell), so the host maps one to the other where it hands a target over (plugins/host/panel/panelHost.ts), and a type test keeps the two apart from drifting.

/** A source a feed lists, as the host draws it: what the kit's `LogFeedSource` says, and whether the selection takes it, whether it names it, why it waits and how it failed. */
export type LogSourceListing = LogFeedSource & {
  /** The selection takes the source: it streams, or waits for a slot. Absent: the feed does not say, and a source that is listed and not merely known is taken to be followed. */
  readonly selected?: boolean | undefined;
  /** The selection names the source: it stays selected whatever the rules say. */
  readonly pinned?: boolean | undefined;
  /** Why the source waits, when it does (`limit`: the session's limit on the sources that stream at once). */
  readonly waitingReason?: string | undefined;
  /** The class of the failure of a failed source. */
  readonly code?: string | undefined;
};

/** The counts of a session, as the feed says them. A count it does not know is absent, never 0. */
export type LogSummary = {
  /** How many sources the catalog holds. */
  readonly total?: number | undefined;
  /** How many sources the catalog leaves out, when the feed says. */
  readonly unlisted?: number | undefined;
  /** How many of them are selected. */
  readonly selected?: number | undefined;
  /** How many hold a slot. */
  readonly streaming: number;
  readonly waiting?: number | undefined;
  readonly pending?: number | undefined;
  readonly failed?: number | undefined;
  /** The class of the failure that holds promotions back, or of the latest failed source; empty or absent when there is none. */
  readonly failureClass?: string | undefined;
  /** How many sources may stream at once now, and the most the feed allows. */
  readonly limit: number;
  readonly ceiling: number;
  /** Counts the changes of the selection, the limit and the catalog; a change of the state of a source does not count. */
  readonly revision: number;
  /** The feed has stopped following its catalog: the list is no longer live, and the sources that stream keep streaming. */
  readonly catalogStopped?: boolean | undefined;
};

/** Which of the options a session may be opened with the feed's resource supports, each with the word a view shows for it. */
export type LogSupportedOptions = {
  readonly since?: { readonly label: string } | undefined;
  readonly previous?: { readonly label: string } | undefined;
  readonly tail?: { readonly label: string } | undefined;
};

/** Why nothing streams while the session stays open: every selected source failed. */
export type LogStalled = {
  readonly failureClass?: string | undefined;
  /** How many selected sources failed. */
  readonly failed: number;
  /** One sentence to show: the words of the first source that failed. */
  readonly message: string;
};

/** Why nothing streams while the feed goes on trying: every source it follows is opened again after a failure that may pass. */
export type LogRetrying = {
  readonly failureClass?: string | undefined;
  /** One sentence to show: the class of the failure in words. */
  readonly message: string;
};

/**
 * The status of a feed as the host reads it: the kit's (the state, the pause, the cause, the sources it lists and the dimensions they vary by) and what only a feed of a set of sources says: the counts (`summary`), what its
 * resource supports (`options`), why nothing streams (`stalled`, or `retrying` while it goes on trying) and how the session ended (`endMessage`). The same object until something in it changes.
 */
export type LogFeedStatus = Omit<LogFeedSnapshot, 'sources' | 'dimensions'> & {
  readonly sources?: readonly LogSourceListing[] | undefined;
  readonly dimensions?: readonly LogFeedDimension[] | undefined;
  readonly summary?: LogSummary | undefined;
  readonly options?: LogSupportedOptions | undefined;
  readonly stalled?: LogStalled | undefined;
  readonly retrying?: LogRetrying | undefined;
  /** The words the end of the session carried, whatever its cause. Absent while it runs and when the end carried none. */
  readonly endMessage?: string | undefined;
};

/**
 * The stream of a Logs session as the host holds it: what the kit's log view reads (`LogFeed`, whose status lists the sources the stream follows, `LogFeedSnapshot.sources`: an id and a label, which the view
 * draws in its Source column and the card names), and `close`, which the host calls once, when the session's tab closes or its plugin unloads: it releases every listener and what the feed holds in the
 * backend. A `close` that rejects or throws is logged; the feed is closed either way. A feed of a set of sources says more in its status (`LogFeedStatus`) and has calls that page its catalog and change which of its
 * sources stream (`sources`); a feed without them has the view-only source filter.
 */
export type LogFeedHandle = Omit<LogFeed, 'getSnapshot'> & {
  readonly getSnapshot: () => LogFeedStatus;
  readonly close: () => Promise<void> | void;
  readonly sources?: LogSourceCatalog | undefined;
  /** What a page that is loaded again takes the log over with, as plain data; absent for a stream that the host does not hold. */
  readonly handover?: (() => LogSessionHandover) | undefined;
};

/**
 * What the host opens a target with when it opens it again: the selection and the limit the session had (kept in its record), and the options a feed of a resource that declares them is opened with. A target
 * that is opened for the first time is opened with none of them.
 */
export type LogOpenOptions = {
  readonly selection?: LogSourceSelection | undefined;
  readonly limit?: number | undefined;
  /** Start from this time. */
  readonly since?: Date | undefined;
  /** Read the previous instance of each source. */
  readonly previous?: boolean | undefined;
};

/**
 * What opens a Logs session: the descriptor owner decision A20 asks for. Plain data and one function. Who supplies it (a plugin's resource view or command today, a registry and a picker one day) is not
 * the host's business: `LogStreams.open` is the one entry point for all of them.
 */
export type LogTarget = {
  /** The plugin that supplies the stream, by the id it is installed under: the session is its, and it ends with the plugin. With `id` it is the session's identity (P1b-3d). */
  readonly plugin: string;
  /**
   * Names what is read, as the plugin knows it, and is the same each time the same thing is opened. With the plugin it is the session's identity (P1b-3d, A22): a press for a target whose session is starting or running
   * is not opened again, its session is shown and the stream is not started a second time; a session that has ended, failed or was kept opens a new one beside it; the same title and scope of another `id` is another session, a twin.
   */
  readonly id: string;
  /** What the tab is called; the shell cuts a long one (SCT1). Presentation only: it is not part of the session's identity. */
  readonly title: string;
  /** The muted qualifier after the title, which the tab draws only to tell two sessions of one title apart (TI1). Presentation only: it is not part of the session's identity. */
  readonly scope?: string | undefined;
  /** The resource the lines belong to: its display text, the word of the card's button, its glyph and its page (a route of the tab model), and the host's key for it and its type, from which the tab and the card draw it as a badge (`ResourceIdentity`). */
  readonly resource?:
    | ({
        readonly label: string;
        readonly kind?: string | undefined;
        readonly icon?: string | undefined;
        readonly route?: RouteInput | undefined;
      } & ResourceIdentity)
    | undefined;
  /** Where the session belongs (`TabContext`), as the host's registration says it: the plugin, the connection and the resource. Absent: the host says none. */
  readonly context?: TabContext | undefined;
  /** Starts the stream. Called once, when the session opens, and with the options the host reopens it with (none the first time). */
  readonly open: (options?: LogOpenOptions) => LogFeedHandle;
};
