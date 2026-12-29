import type { LogSessionOpenRequest } from '@omniviewdev/runtime/ui/v2';
import type { PanelResult, PanelStore, SessionId } from '../../core/panel';
import { askBodyFocus, dropBodyFocus, takeBodyFocus } from '../bodyFocus';
import { subjectOfResource } from '../resourceSubject';
import { DEFAULT_SELECTION, type LogSelectionResult, type LogSourceSelection } from './catalog';
import type {
  LogFeedHandle,
  LogFeedStatus,
  LogOpenOptions,
  LogSourceListing,
  LogSupportedOptions,
  LogTarget,
} from './feed';
import type { KeptLog, LogKeep } from './kept';
import {
  SINCE_CHOICES,
  SOURCES_BUSY,
  type LogReadChange,
  type LogReads,
  type LogReadWords,
  type LogSince,
} from './reads';
import { sessionStateOf } from './state';
import { followedAgain, LOGS_RELOADED, LOGS_TOOL_ID } from './tool';

// The registry of the feeds of the Logs tool, beside the panel model (framework-free: no React, no DOM). A plugin hands the host a TARGET (`open(target)`, the one entry point: a plugin's page or command
// today, a registry and a picker one day, decision A20) and the registry makes the session in the panel and owns the feed from then on, until the session goes:
//
//   - it copies what the feed says to what the session says (`sessionStateOf`): the card and the tab show it, whether the session is on screen or not;
//   - it closes the feed, and lets go of its own listener, when the session's tab closes, when its plugin unloads, and when the registry itself ends (the window). A session the unload ENDED is kept (A21,
//     `Session.held`): its stream is closed, but its entry stays, with the very feed object the view over it was made for, until the tab closes, so the lines a person was reading stay readable; a session
//     the unload did not end (one that had ended or failed on its own) is hidden with its plugin and released with it (PO1);
//   - it never reads the feed, and never pauses it: the view is the one reader (a feed has one), and a hidden view reads nothing while the feed goes on holding its lines, bounded;
//   - it knows a session by its plugin and its target's id (P1b3b-01, P1b-3d, A22): a target whose session is starting or running is not opened again, that session is shown (below, `sessionOf`); a target whose session is over gets a new one beside it;
//   - it keeps what a session of a set of sources streams (LOGS-MS S4b): the selection and the limit, in its record, which a reading of the target again starts from; it passes them, with the other options the host reads a target with, to the plugin's `open`; and the
//     status of the stream is read from it (`statusOf`), so that a body that wants the sources and the counts does not add a listener to the feed;
//   - it reads a session again when the reader changes Since or Previous (LOGS-MS 3.3, `reopen`): the target is opened again with the session's selection and limit and the new options, and the new feed takes the place of the old one in the same panel
//     session (its tab, title and place stay) once it has left `starting`, and the old one is let go of then. Until then the old feed is the session's (its lines stay drawn, what the session says is what it says, `select` and another reading are refused, and
//     the status the views read says the session is being read again, with the reads that were asked for); a new feed that fails while it starts is closed and the session is as it was, with the reason in the answer. A plugin that cannot make the new
//     feed at all leaves the session as it was too. The two backend sessions therefore overlap for the time the new one takes to start: for that time a session may hold up to twice the stream limit (the specification of 3.3 says close, then open;
//     closing first would lose the old lines and the way back when the new session cannot be made, which only `CreateSession` can say, after `open` has returned). Every path closes each feed once, the new one when the session goes during the reading too.
//
// A feed's status is told to the registry's listener with every held line's first wake-up too; the listener compares the status with the last it saw and writes to the panel only for a new one, so a
// stream of 10,000 lines a second is a handful of writes in its life, never one a line.

export type LogOpened = {
  /** The id the panel knows the session by. */
  readonly id: SessionId;
  /** Closes the session's tab, and with it the stream. Safe to call again. */
  readonly close: () => void;
};

/**
 * What a session's card is made of, besides the session: what the target said of its resource, and the feed's status as it is now. A session that streams a set of sources also keeps what it streams: the selection and the
 * limit it has, as the last change the feed answered (or the options the target was opened with), so that the session can be opened again with them; and what it is read with, which the reader changes.
 */
export type LogSessionRecord = {
  /** The target's id: what is read, as its plugin names it. */
  readonly id: string;
  readonly plugin: string;
  readonly resource: LogTarget['resource'];
  readonly snapshot: LogFeedStatus;
  /** Which sources the session streams: the default selection until it is changed. */
  readonly selection: LogSourceSelection;
  /** How many sources may stream at once, as the feed last answered; undefined until the session chose one or was opened with one. */
  readonly limit: number | undefined;
  /** How far back the session is read from, as the reader chose it and the time it came to; undefined: the feed's own tail. */
  readonly since: LogSince | undefined;
  /** The previous instance of each source is read. */
  readonly previous: boolean;
  /** What the feeds of the session said their resource supports, as the last said it: a feed that was just opened has not heard from its plugin yet, and what the one before it said stands until it speaks. */
  readonly options: LogSupportedOptions | undefined;
};

/**
 * The listing of the stream a session had before the one it has now, which a view goes on showing until the new one lists its own: a reading made a new feed, and a feed that has just been opened has not said what its sources are, so a strip
 * that read only the feed's own listing would lose its chips for the time it takes to say them. Only the strip reads it: a fact that follows from a listing (that every source ended) is the feed's own, and is read from its own.
 */
export type LogCarried = {
  readonly sources: readonly LogSourceListing[];
  readonly dimensions: LogFeedStatus['dimensions'];
};

/** What a view reads of a session's stream: the status of the feed (`LogFeedStatus`), and what only the registry knows. */
export type LogSessionStatus = LogFeedStatus & {
  /** The listing of the stream that went, while the one the session has lists none of its own and is not over. Absent otherwise. */
  readonly carried?: LogCarried | undefined;
  /** The reads the session is being read with: a new feed was made for them and is starting, and the feed the session has goes on until it has started. The controls show them, off, and the sources cannot be changed meanwhile. Absent when no reading is under way. */
  readonly reading?: LogReadWords | undefined;
};

/** The status of a stream, as a view reads it from the registry: `subscribe` and `getSnapshot` are the two functions `useSyncExternalStore` takes. The listener is the registry's, not the feed's. */
export type LogFeedStatusStore = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => LogSessionStatus;
};

/** What a reading of a session again came to: the session has the new feed (`reopened`), or the reading was refused or failed and the session is as it was, with the reason in a sentence. */
export type LogReadOutcome =
  | { readonly status: 'reopened' }
  | { readonly status: 'refused'; readonly message: string };

/**
 * What `reopen` answers: the outcome when it is known at once, or `reading` when the new feed is made and is still starting: the session goes on with its own feed, and `outcome` answers when the new feed has left `starting` (the session has it
 * from then on) or failed there, or the session went (the new feed is let go of): the reader is told what became of what they asked for when it does.
 */
export type LogReopened =
  | LogReadOutcome
  | { readonly status: 'reading'; readonly outcome: Promise<LogReadOutcome> };

export type LogStreamsOptions = {
  /** Makes a session id. Default: a random UUID. */
  readonly newId?: (() => SessionId) | undefined;
  /** Where the host says what it could not do for a plugin. Default: the console, with the `[panel]` prefix the panel's other messages have. */
  readonly warn?: ((message: string, error?: unknown) => void) | undefined;
  /** Where the logs that are open are kept over a reload of the window, and what opens one again from what was kept (`openLogSession`). Absent: none is. */
  readonly keep?:
    | (LogKeep & { readonly open: (request: LogSessionOpenRequest) => LogFeedHandle })
    | undefined;
};

/** How often what is kept of the open logs is brought up to their latest line. A page that crashes tells nobody, and what was read twice is better than what was not. */
const KEEP_EVERY_MS = 5000;

export type LogStreams = {
  /**
   * Starts listening to the panel: a session that closes, or a plugin that leaves, releases its stream (a session the plugin's unload ended is kept: its stream is closed and its entry stays until its tab
   * closes, A21). Returns what stops it, which also closes every stream still open and releases every entry (the window is going). It may be attached again after it was stopped.
   */
  readonly attach: () => () => void;
  /**
   * Opens a session in the Logs tool for a target: calls its `open` once, and makes the session in the panel (which opens on it). A session is its plugin's and its target's `id` (A22, `sessionOf`): a target
   * whose session is starting or running is not opened again, that session is shown (the panel opens, the Logs tool is chosen, the session is its tab, no focus moves) and answered, and the plugin's `open` is not
   * called, so no second stream starts; a target whose session has ended, failed, was kept by its plugin's unload (A21) or was restored opens a NEW session beside it, and the old one stays readable until its tab
   * closes. `undefined` when it could not, and why is in the log: the target is not well formed, the plugin's `open` threw or answered something that is not a feed, or the panel refused the session (the plugin
   * is not live); the stream is closed again in the last two cases.
   */
  readonly open: (
    target: LogTarget,
    options?: Pick<LogOpenOptions, 'selection' | 'limit'>,
  ) => LogOpened | undefined;
  /** The stream of a session the registry holds, by identity: the stream of a live session, or the closed one of a held session (A21); `undefined` for a session that has none (one that closed, one restored from the last run, one hidden with its plugin and back). */
  readonly feedOf: (session: SessionId) => LogFeedHandle | undefined;
  /** What stops this session and keeps its tab, which then says it ended (Stop session): `undefined` for a session that holds no stream now. */
  readonly stopOf: (session: SessionId) => (() => void) | undefined;
  /** What follows the log of this session again, in its tab, from its latest line on: for a log that was open when the window loaded again. `undefined` for any other. It has no change to tell: it goes with the session's new feed (`subscribeFeeds`). */
  readonly followOf: (session: SessionId) => (() => void) | undefined;
  /** What the card of a session needs of its stream; `undefined` when it has none. */
  readonly recordOf: (session: SessionId) => LogSessionRecord | undefined;
  /**
   * The status of a session's stream, for a view to read: the feed's own status, the same object until something in it changes, told to its listeners when the feed tells the registry (the registry's listener on the feed
   * is the only one, so this adds none to it). One object for a session, for as long as it has an entry; `undefined` for a session that has none.
   */
  readonly statusOf: (session: SessionId) => LogFeedStatusStore | undefined;
  /**
   * Follows which feed a session has: the listener is called, synchronously and with nothing, once after the session was given another feed (`reopen`), and reads `feedOf` again. With `feedOf`, which answers the same value between
   * two changes, it is an external store (`useSyncExternalStore(subscribeFeeds, () => feedOf(session))`): a body drawn while another feed was the session's is drawn again. Answers what stops it, which is safe to call again.
   */
  readonly subscribeFeeds: (listener: () => void) => () => void;
  /**
   * A signal for what runs for a session besides its stream and is not the view's (an export), aborted when the registry lets the session go: its tab closed, or the window is going. It is not aborted when the stream only stops (Stop session) or when
   * its plugin's unload ends it and the panel keeps the session (A21): the view over such a session is still there, with the lines it had, and what is written from them may be whole. A hidden body is no release either: the stream goes on while it is
   * hidden, and so does what is written. `undefined` for a session the registry does not hold; the signal that was given for a session it let go of is the aborted one.
   */
  readonly releasedOf: (session: SessionId) => AbortSignal | undefined;
  /**
   * Whether this session's body may take the keyboard now: the press that opened or showed the session asked for it, and the focus is somewhere the panel may take (`../bodyFocus.ts`).
   * True once, and only for a session the person opened: one the panel restored, or a stream a reload left, asks for nothing.
   */
  readonly takeFocus: (session: SessionId) => boolean;
  /**
   * Reads a session again with other options (Since, Previous; LOGS-MS 3.3): opens the target again with the selection and the limit the session has, the time the reader asked for (worked out from the range and the clock at every reading, so
   * that a range that is asked for again, or kept while the other option changes, is counted back from now) and whether the previous instance is read, puts the new feed in the session in place of the old one and lets the old one go. The panel session stays: its tab, its title and its place; its
   * state follows the new feed. A feed that has calls to choose with is asked once for the selection and the limit, as when a target is opened with them. The reading is refused, and the session is as it was (nothing is closed, nothing is
   * told), when the session is not here, has ended or failed, or its feed has not started; while a change of its sources is on its way to the feed (a call of `select` the feed has not answered: the reason is the words the controls give, `SOURCES_BUSY`);
   * when the feed does not say its resource supports the option; when the session is read that way already (no range, or the feed's own tail where it is the tail, and the previous instance as it is); and when the plugin cannot make the
   * feed (its `open` throws, or what it gave is not a feed). The reason is in the answer, as a sentence.
   */
  readonly reopen: (session: SessionId, change: LogReadChange) => LogReopened;
  /**
   * Changes which sources a session streams, and how many at once: asks the feed (`LogFeedHandle.sources.select`) and answers what it answered. When the feed accepted it, the selection and the limit it answered are the session's
   * record; of two calls in flight, the later one's stands whichever answers first. Rejects, asking nothing of the feed, when the session is not here, has ended, or its feed has no calls to choose with; rejects with the feed's own
   * reason when it refuses, and the record is as it was.
   */
  readonly select: (
    session: SessionId,
    selection: LogSourceSelection,
    limit?: number,
  ) => Promise<LogSelectionResult>;
};

/** A reading that waits for its feed to start: the feed made for the session, the registry's listener on it, what the session is read with when it has the feed, what the status says of it, and what answers the reader. */
type Reading = {
  readonly feed: LogFeedHandle;
  readonly stop: () => void;
  readonly reads: LogReads;
  readonly words: LogReadWords;
  readonly settle: (outcome: LogReadOutcome) => void;
};

type Entry = {
  readonly plugin: string;
  /** The target's id, which with the plugin is the session's identity, and the target itself, which the host opens again when the reader changes how the session is read. */
  readonly target: string;
  readonly source: LogTarget;
  readonly resource: LogTarget['resource'];
  /** The stream the session has now: the feed its target made, or the one a reading made in its place. */
  feed: LogFeedHandle;
  stop: () => void;
  /** The status the registry last copied to the session. */
  last: LogFeedStatus;
  /**
   * The registry stopped listening to the stream and closed it, and the session stays (A21): the entry is kept for the feed, which the view over it reads, and for the card's record, until the tab closes.
   * Nothing the closed stream says afterwards is the session's business, and it is closed only once.
   */
  ended: boolean;
  /** What a view reads when it is not the feed's own status: the status of the stream the registry closed, which says `ended` in the feed's place, what the feeds of the session said they support when the feed in it has not said, the listing of the stream that went when the feed in it lists none, and that the session is being read again (see `viewOf`). */
  closed:
    | {
        readonly from: LogFeedStatus;
        readonly options: LogSupportedOptions | undefined;
        readonly over: boolean;
        readonly carried: LogCarried | undefined;
        readonly reading: LogReadWords | undefined;
        readonly view: LogSessionStatus;
      }
    | undefined;
  /** The listing of the stream the session had before this one, which `viewOf` gives the views until this one lists its own. */
  carried: LogCarried | undefined;
  /** The reading that waits for its feed to start; none when no reading is under way. The feed in `feed` is the session's until the reading's has left `starting`. */
  reading: Reading | undefined;
  /** The record's selection and limit, the number of the last call that set them (0: none yet), the number of the calls made, and how many of them the feed has not answered yet: a session is not read again while there are some. */
  selection: LogSourceSelection;
  limit: number | undefined;
  applied: number;
  calls: number;
  inflight: number;
  /** What the session is read with, and what its feeds said their resource supports. */
  since: LogSince | undefined;
  previous: boolean;
  options: LogSupportedOptions | undefined;
  /** The status the views of the session read, and who is waiting for it to change. */
  status: LogFeedStatusStore | undefined;
  readonly watchers: Set<() => void>;
  /** Aborted when the registry releases the session (`releasedOf`). */
  readonly released: AbortController;
};

const MEMBERS = ['subscribe', 'getSnapshot', 'read', 'stats', 'pause', 'resume', 'close'] as const;
const CATALOG = ['list', 'facetValues', 'select'] as const;

/** A feed has all seven members, and when it has calls to choose its sources with, all three of them. A plugin that hands over less has made a mistake the host names, and does not run. */
function isFeed(value: unknown): value is LogFeedHandle {
  if (
    typeof value !== 'object' ||
    value === null ||
    !MEMBERS.every((name) => typeof Reflect.get(value, name) === 'function')
  ) {
    return false;
  }

  const sources: unknown = Reflect.get(value, 'sources');
  return (
    sources === undefined ||
    (typeof sources === 'object' &&
      sources !== null &&
      CATALOG.every((name) => typeof Reflect.get(sources, name) === 'function'))
  );
}

/** Whether a feed says its resource supports anything: a feed that has not heard from its plugin says none, and says nothing. */
function hasOptions(options: LogSupportedOptions | undefined): options is LogSupportedOptions {
  return (
    options !== undefined &&
    (options.since !== undefined || options.previous !== undefined || options.tail !== undefined)
  );
}

/** Whether a feed has said what its sources are: it lists some, or it has told its counts. */
const hasListed = (status: LogFeedStatus): boolean =>
  (status.sources?.length ?? 0) > 0 || status.summary !== undefined;

/**
 * What a view reads of a session's stream: the feed's own status, and, for a stream the registry closed (the session was stopped, or its plugin unloaded), that it ended: a feed that publishes nothing as it closes is over all the same,
 * and a view that reads the status from the registry must not offer to choose the sources of a session that has none to choose. A stream that ended or failed on its own says so itself, in its own words, and is not touched. A feed that has
 * not said what its resource supports (a feed that was just opened: the plugin's answer comes after it) is given what the feeds of the session said, so that the controls that follow from it do not go for a moment; and a feed that has said
 * nothing of its sources is given the listing of the stream that went (`carried`), so that the strip does not lose its chips for the time it takes the feed to say them, unless the session is over; and while the session is being read again it
 * says so (`reading`: the reads that were asked for, which the controls show). The same object for the same status of the feed, so that a view that reads it is drawn again for a change and not for a read.
 */
function viewOf(entry: Entry | undefined, own: LogFeedStatus): LogSessionStatus {
  if (entry === undefined) {
    return own;
  }

  const over = entry.ended && own.state !== 'ended' && own.state !== 'failed';
  const options = hasOptions(own.options) ? own.options : entry.options;
  const finished = entry.ended || own.state === 'ended' || own.state === 'failed';
  const carried = finished || hasListed(own) ? undefined : entry.carried;
  const reading = entry.reading?.words;
  if (!over && options === own.options && carried === undefined && reading === undefined) {
    return own;
  }

  const cached = entry.closed;
  if (
    cached?.from === own &&
    cached.options === options &&
    cached.over === over &&
    cached.carried === carried &&
    cached.reading === reading
  ) {
    return cached.view;
  }

  const view: LogSessionStatus = {
    ...own,
    ...(over ? { state: 'ended' as const } : {}),
    ...(options === undefined ? {} : { options }),
    ...(carried === undefined ? {} : { carried }),
    ...(reading === undefined ? {} : { reading }),
  };
  entry.closed = { from: own, options, over, carried, reading, view };
  return view;
}

/** Something that can at least be closed: what a feed that is not one may still hold in the backend. */
function hasClose(value: unknown): value is { readonly close: () => unknown } {
  return (
    typeof value === 'object' && value !== null && typeof Reflect.get(value, 'close') === 'function'
  );
}

const text = (value: unknown): string => (typeof value === 'string' ? value.trim() : '');

/** What a plugin's refusal says, in its own words: an error's message, or a text that was thrown; nothing when it said none. */
const said = (error: unknown): string =>
  error instanceof Error ? error.message.trim() : text(error);

const refused = (message: string): LogReadOutcome => ({ status: 'refused', message });

/** What a feed that failed says as its reason: the cause's own words, or a sentence of the host's when it gave none. */
const startFailure = (status: LogFeedStatus): string =>
  (status.cause?.message.trim() ?? '') === ''
    ? 'The plugin could not start the log again.'
    : (status.cause?.message.trim() ?? '');

/** The platform's `crypto`, which every engine the app runs in has, and a test environment may not. */
const platform: { readonly crypto?: Crypto | undefined } = globalThis;
let fallbackCounter = 0;
/** A random id from the platform; without one the clock and a counter stand in, which is unique within a run (the panel's own fallback). */
function newUuid(): SessionId {
  if (typeof platform.crypto?.randomUUID === 'function') {
    return platform.crypto.randomUUID();
  }

  fallbackCounter += 1;
  return `log-${Date.now().toString(36)}-${fallbackCounter.toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
}

const consoleWarn = (message: string, error?: unknown): void => {
  if (error === undefined) {
    console.warn(message);
  } else {
    console.warn(message, error);
  }
};

export function createLogStreams(store: PanelStore, options: LogStreamsOptions = {}): LogStreams {
  const newId = options.newId ?? newUuid;
  const warn = options.warn ?? consoleWarn;
  const entries = new Map<SessionId, Entry>();
  const { keep } = options;
  /** The logs that were open when the window loaded again, and were not followed since. */
  const left = new Map<SessionId, KeptLog>(Object.entries(keep?.read() ?? {}));
  let keeping: ReturnType<typeof setInterval> | undefined;
  /** The window goes: what it lets go of now stays kept, for it may only load again. */
  let leaving = false;

  /** Keeps what is open now, and what was left. A log that ended is over: there is nothing to follow. */
  const keepOpen = (): void => {
    if (keep === undefined || leaving) {
      return;
    }

    const open = new Map(left);
    for (const [id, entry] of entries) {
      const on =
        entry.ended || entry.last.state === 'ended' || entry.last.state === 'failed'
          ? undefined
          : entry.feed.continuation?.();
      if (on !== undefined) {
        open.set(id, {
          target: entry.target,
          resource: entry.resource,
          request: { ...on.request, selection: entry.selection, limit: entry.limit },
          missing: on.missing,
        });
      }
    }

    keep.write(Object.fromEntries(open));
    if (entries.size === 0) {
      clearInterval(keeping);
      keeping = undefined;
    } else {
      keeping ??= setInterval(keepOpen, KEEP_EVERY_MS);
    }
  };

  /** Closes a feed. A close that throws or rejects is the plugin's: it goes to the log, and the feed is closed either way. */
  const closeFeed = (plugin: string, close: () => unknown): void => {
    try {
      void Promise.resolve(close()).catch((error: unknown) => {
        warn(`[panel] ${plugin} could not close the log stream`, error);
      });
    } catch (error) {
      warn(`[panel] ${plugin} could not close the log stream`, error);
    }
  };

  /** The views that read a session's status are told that it may have changed: the registry's own listener on the feed is the only one the feed has. */
  const tell = (entry: Entry): void => {
    for (const watcher of [...entry.watchers]) {
      watcher();
    }
  };

  const feedListeners = new Set<() => void>();

  /** Tells whoever follows which feed a session has (`subscribeFeeds`) that it changed, once, now. A listener that throws is the host's own fault: it goes to the log, and the others, and what the registry was doing, go on. */
  const feedsChanged = (): void => {
    for (const listener of [...feedListeners]) {
      if (feedListeners.has(listener)) {
        try {
          listener();
        } catch (error) {
          warn('[panel] a listener of the log feeds failed', error);
        }
      }
    }
  };

  /** Stops listening to a stream and closes it. The plugin's unsubscribe and close are the plugin's: whatever they do, the stream is let go of. */
  const letGo = (plugin: string, feed: LogFeedHandle, stop: () => void): void => {
    try {
      stop();
    } catch (error) {
      warn(`[panel] ${plugin} could not stop listening to the log stream`, error);
    }

    closeFeed(plugin, (): Promise<void> | void => feed.close());
  };

  /**
   * Gives up a reading that waits for its feed to start: the feed made for it is let go of (listener first, so that what it publishes as it closes is nobody's), the reading is over and the reader is told why. Nothing for a session that is not being read again.
   * The feed the session has is not touched: it is the session's, and goes on, or is let go of by whatever made the reading end.
   */
  const abandon = (entry: Entry, message: string): void => {
    const { reading } = entry;
    if (reading === undefined) {
      return;
    }

    entry.reading = undefined;
    letGo(entry.plugin, reading.feed, reading.stop);
    reading.settle(refused(message));
  };

  /**
   * Stops listening to a session's stream and closes it, and keeps the entry: the session stays and its view reads the feed it already has. Once: an entry that is ended is not closed again. It is marked
   * first, so nothing the stream publishes as it closes (a real one tells its listeners it ended) is heard.
   */
  const end = (entry: Entry): void => {
    if (entry.ended) {
      return;
    }

    entry.ended = true;
    // A reading that waits for its feed is over with the session: the feed made for it is closed too, and the reader is told that the session ended.
    abandon(entry, 'The log session has ended.');
    letGo(entry.plugin, entry.feed, entry.stop);
    keepOpen();
    // A stream that is closed says it ended (and how): a view that reads the status from the registry reads it from the closed feed, and is told once.
    tell(entry);
  };

  /** Lets a session's stream go: out of the registry first (a feed that publishes as it closes finds nobody), then its listener, then the feed, unless an unload already ended it. What runs for the session besides its stream is told the session is gone. */
  const release = (id: SessionId): void => {
    const entry = entries.get(id);
    if (entry === undefined) {
      return;
    }

    entries.delete(id);
    dropBodyFocus(store, id);
    entry.released.abort();
    end(entry);
    keepOpen();
  };

  /**
   * The panel changed: a session that is gone has no use for its stream, and neither has one whose plugin is off, except that a session the unload ended and the panel kept (held, A21) is still being
   * read: its stream is closed once and its entry stays, until its tab closes.
   */
  const reconcile = (): void => {
    if (entries.size === 0 && left.size === 0) {
      return;
    }

    const state = store.getSnapshot();
    for (const id of [...left.keys()]) {
      if (!Object.hasOwn(state.sessions, id)) {
        left.delete(id);
        keepOpen();
      }
    }

    for (const [id, entry] of [...entries]) {
      if (!Object.hasOwn(state.sessions, id)) {
        release(id);
      } else if (!state.live.includes(entry.plugin)) {
        if (state.sessions[id]?.held === true) {
          end(entry);
        } else {
          release(id);
        }
      }
    }
  };

  /** A feed told its listeners something: only a new status is the session's business, and not once the registry has closed the stream (the session is ended for good, with its own cause). */
  const heard = (id: SessionId): void => {
    const entry = entries.get(id);
    if (entry === undefined || entry.ended) {
      return;
    }

    const snapshot = entry.feed.getSnapshot();
    if (snapshot === entry.last) {
      return;
    }

    entry.last = snapshot;
    if (hasOptions(snapshot.options)) {
      entry.options = snapshot.options;
    }

    // What was carried is let go of once the feed says its sources, or is over: no view reads it from then on (`viewOf`).
    if (
      entry.carried !== undefined &&
      (hasListed(snapshot) || snapshot.state === 'ended' || snapshot.state === 'failed')
    ) {
      entry.carried = undefined;
    }

    store.setSessionState(id, sessionStateOf(snapshot));
    tell(entry);
    if (snapshot.state === 'ended' || snapshot.state === 'failed') {
      keepOpen();
    }
  };

  /**
   * The session a press of a target is for, if it has one (A22, the lead's ruling): the session of this plugin and this target's id that is starting or running. The mock re-activates a session that is not failed or
   * expired (`openLogsFor`, shell-panel.js:2564-2565), an ended one included; the host does not, because the mock has a Reconnect for an ended session and the host has none, so a dead tab shown again would leave a
   * person no way to fresh lines. Not these, so a new session opens beside them and they stay readable (their lines are evidence): an ENDED session, a FAILED one, a session a plugin's unload KEPT (A21: its stream is
   * closed and it never changes again), and one that is not here, restored from the last run, which the registry never held. Of several, the newest.
   */
  const sessionOf = (plugin: string, target: string): SessionId | undefined => {
    const { sessions } = store.getSnapshot();
    let found: SessionId | undefined;
    for (const [id, entry] of entries) {
      const session = Object.hasOwn(sessions, id) ? sessions[id] : undefined;
      if (
        entry.plugin === plugin &&
        entry.target === target &&
        !entry.ended &&
        session !== undefined &&
        session.held !== true &&
        (session.state === 'starting' || session.state === 'running')
      ) {
        found = id;
      }
    }

    return found;
  };

  const handleOf = (id: SessionId): LogOpened => ({
    id,
    close: () => {
      store.closeSession(id);
    },
  });

  /** Changes which sources a session streams: the call of the feed, and the record it keeps (see `LogStreams.select`). */
  const choose = async (
    session: SessionId,
    selection: LogSourceSelection,
    limit?: number,
  ): Promise<LogSelectionResult> => {
    const entry = entries.get(session);
    if (entry === undefined) {
      throw new Error('There is no log session to choose the sources of.');
    }

    if (entry.ended) {
      throw new Error('The log session has ended.');
    }

    // The session is being read again: the feed it has is going to be let go of, and the one that is starting is not its feed yet. The reading is over before the sources can be chosen again.
    if (entry.reading !== undefined) {
      throw new Error('The log is being read again.');
    }

    const catalog = entry.feed.sources;
    if (catalog === undefined) {
      throw new Error('The stream of this log session cannot choose its sources.');
    }

    entry.calls += 1;
    const call = entry.calls;
    entry.inflight += 1;
    try {
      const result = await catalog.select(selection, limit);
      // Of two calls in flight the later one's stands, whichever the feed answers first.
      if (call > entry.applied) {
        entry.applied = call;
        entry.selection = selection;
        entry.limit = result.limit;
      }

      return result;
    } finally {
      entry.inflight -= 1;
    }
  };

  /**
   * A feed that has calls to choose with is asked for the selection and the limit the session has, once more: a plugin whose `open` took the options runs them already, and this changes nothing (a selection that does not change is a
   * no-op to the feed); one whose `open` takes no parameter runs the default selection, and this is what puts the session as the host holds it, so that what a person presses next starts from the selection the feed runs.
   */
  const restoreChoice = (id: SessionId, entry: Entry): void => {
    choose(id, entry.selection, entry.limit).catch((error: unknown) => {
      warn(
        `[panel] ${entry.plugin} could not choose the sources of ${entry.target} that its log stream was reopened with`,
        error,
      );
    });
  };

  /**
   * The session has the feed a reading made from here, listened to before the old one goes: the old one is let go of (stopped listening to first, so that what it publishes as it closes is not the session's), the session's state is the new
   * feed's, and the views that read the status or follow the feeds are told. The strip goes on showing the sources the old feed listed (what its own status listed, or what that one was carrying) until the new feed lists its own.
   */
  const take = (
    session: SessionId,
    entry: Entry,
    feed: LogFeedHandle,
    stop: () => void,
    first: LogFeedStatus,
    reads: LogReads,
  ): void => {
    const old = { feed: entry.feed, stop: entry.stop };
    const before = old.feed.getSnapshot();
    entry.carried =
      (before.sources?.length ?? 0) > 0
        ? { sources: before.sources ?? [], dimensions: before.dimensions }
        : viewOf(entry, before).carried;
    entry.feed = feed;
    entry.stop = stop;
    entry.last = first;
    entry.closed = undefined;
    entry.since = reads.since;
    entry.previous = reads.previous;
    if (hasOptions(first.options)) {
      entry.options = first.options;
    }

    letGo(entry.plugin, old.feed, old.stop);
    store.setSessionState(session, sessionStateOf(first));
    tell(entry);
    feedsChanged();
    if (feed.sources !== undefined) {
      restoreChoice(session, entry);
    }
  };

  /**
   * The feed made for a reading told its listeners something. While it starts nothing it says is the session's business. Once it has left `starting` the session takes it and the reader is told so; a feed that failed there is let go of, the session
   * goes on with the feed it had, and the reader is told why. The feed is the session's own after that, and `heard` is what listens to it.
   */
  const readingHeard = (session: SessionId, entry: Entry, feed: LogFeedHandle): void => {
    const { reading } = entry;
    if (reading?.feed !== feed) {
      return;
    }

    const snapshot = feed.getSnapshot();
    if (snapshot.state === 'starting') {
      return;
    }

    entry.reading = undefined;
    if (snapshot.state === 'failed') {
      letGo(entry.plugin, feed, reading.stop);
      tell(entry);
      reading.settle(refused(startFailure(snapshot)));
      return;
    }

    take(session, entry, feed, reading.stop, snapshot, reading.reads);
    reading.settle({ status: 'reopened' });
  };

  /** Opens the stream of a target for the session `id`, which `show` puts in the panel; see `LogStreams.open` for what it answers. */
  const start = (
    id: SessionId,
    target: LogTarget,
    targetId: string,
    options: Pick<LogOpenOptions, 'selection' | 'limit'> | undefined,
    show: (id: SessionId, first: LogFeedStatus) => PanelResult,
  ): LogOpened | undefined => {
    const plugin = text(target.plugin);
    let feed: unknown;
    try {
      feed = options === undefined ? target.open() : target.open(options);
    } catch (error) {
      warn(`[panel] ${plugin} could not open a log stream for ${targetId}`, error);
      return undefined;
    }

    if (!isFeed(feed)) {
      // Whatever it is, it may hold something in the backend: close it if it can be.
      if (hasClose(feed)) {
        closeFeed(plugin, () => feed.close());
      }

      warn(
        `[panel] ${plugin} gave no log feed for ${targetId}: a feed has ${MEMBERS.join(', ')} and, when it has sources, list, facetValues and select`,
      );
      return undefined;
    }

    // The registry knows the session before the panel does, so nothing that hears of the new session (a render, a listener) can find it without its stream.
    let first: LogFeedStatus;
    try {
      first = feed.getSnapshot();
    } catch (error) {
      closeFeed(plugin, (): Promise<void> | void => feed.close());
      warn(
        `[panel] ${plugin} gave a log stream for ${targetId} whose status cannot be read`,
        error,
      );
      return undefined;
    }

    const watchers = new Set<() => void>();
    const entry: Entry = {
      plugin,
      target: targetId,
      source: target,
      resource: target.resource,
      feed,
      stop: () => undefined,
      last: first,
      ended: false,
      closed: undefined,
      carried: undefined,
      reading: undefined,
      selection: options?.selection ?? DEFAULT_SELECTION,
      limit: options?.limit,
      applied: 0,
      calls: 0,
      inflight: 0,
      since: undefined,
      previous: false,
      options: hasOptions(first.options) ? first.options : undefined,
      status: undefined,
      watchers,
      released: new AbortController(),
    };
    entry.status = {
      subscribe: (listener) => {
        watchers.add(listener);
        return () => {
          watchers.delete(listener);
        };
      },
      getSnapshot: () => viewOf(entries.get(id), entry.feed.getSnapshot()),
    };
    entries.set(id, entry);
    const opened = show(id, first);
    if (opened.status === 'refused') {
      entries.delete(id);
      closeFeed(plugin, (): Promise<void> | void => feed.close());
      warn(`[panel] ${plugin} could not open a log stream for ${targetId}: ${opened.message}`);
      return undefined;
    }

    try {
      entry.stop = feed.subscribe(() => {
        heard(id);
      });
    } catch (error) {
      // A feed that cannot be listened to cannot be followed: the session goes with its stream.
      warn(`[panel] ${plugin} gave a log stream for ${targetId} that cannot be listened to`, error);
      store.closeSession(id);
      release(id);
      return undefined;
    }

    // A status that changed since the first read (while the panel announced the session) is the session's state now: a subscription only tells of what changes after it.
    heard(id);

    // A target that was opened with a selection or a limit on a feed that has calls to choose with is asked for them once more through that feed (see `restoreChoice`).
    if (
      feed.sources !== undefined &&
      (options?.selection !== undefined || options?.limit !== undefined)
    ) {
      restoreChoice(id, entry);
    }

    // The press that opened these logs wants to read them: the keyboard goes to the session it made (./bodyFocus.ts), which takes it once its view is drawn.
    askBodyFocus(store, id);
    keepOpen();
    return handleOf(id);
  };

  const follow = (id: SessionId, { target, resource, request, missing }: KeptLog): void => {
    const session = store.getSnapshot().sessions[id];
    if (session === undefined || keep === undefined) {
      return;
    }

    // The person opened the same log meanwhile: a target has one live session.
    const existing = sessionOf(session.plugin, target);
    if (existing !== undefined) {
      store.revealSession(existing);
      return;
    }

    const { sinceTime, tailBudget, ...rest } = request;
    const { selection, limit, previous } = request;
    const again: LogTarget = {
      plugin: session.plugin,
      id: target,
      title: session.title,
      scope: session.scope,
      resource,
      // The first opening reads on; a later one is the reader's own choice of Since and Previous.
      open: (asked) =>
        keep.open({
          ...rest,
          selection: asked?.selection,
          limit: asked?.limit,
          ...(asked?.previous === undefined
            ? { sinceTime, tailBudget, opening: followedAgain(sinceTime, missing) }
            : { sinceTime: asked.since, previous: asked.previous }),
        }),
    };
    if (
      start(id, again, target, { selection, limit }, (_, first) =>
        store.setSessionState(id, sessionStateOf(first)),
      ) !== undefined
    ) {
      left.delete(id);
      const entry = entries.get(id);
      if (entry !== undefined) {
        entry.previous = previous === true;
      }

      keepOpen();
      feedsChanged();
    }
  };

  return {
    attach: () => {
      leaving = false;
      const stop = store.subscribe(reconcile);
      reconcile();
      for (const id of left.keys()) {
        store.setSessionState(id, { state: 'ended', cause: `${LOGS_RELOADED.title}.` });
      }

      return () => {
        stop();
        keepOpen();
        leaving = true;
        clearInterval(keeping);
        keeping = undefined;
        for (const id of [...entries.keys()]) {
          release(id);
        }
      };
    },

    open: (target, options) => {
      const plugin = text(target.plugin);
      // The id is the plugin's own and is compared exactly as it gave it (CodeRabbit, #609): `item/a` and `item/a ` are two targets, each with its own stream. Only a blank one is refused.
      const targetId = typeof target.id === 'string' ? target.id : '';
      if (
        plugin === '' ||
        targetId.trim() === '' ||
        text(target.title) === '' ||
        typeof target.open !== 'function'
      ) {
        warn(
          `[panel] ${plugin === '' ? 'a plugin' : plugin} could not open a log stream: a target needs a plugin, an id, a title and a way to open it`,
        );
        return undefined;
      }

      // A target that has a session is not opened again, whatever the panel can do with it: the session is shown and nothing the plugin does starts. When the panel cannot show it (the Logs tool is gone: there is
      // nowhere to put it) the session stays as it is, hidden with its tool, and the press answers it all the same, so a target never has two live sessions, a hidden one included (CodeRabbit, #609).
      const existing = sessionOf(plugin, targetId);
      if (existing !== undefined) {
        store.revealSession(existing);
        // The press that asked for this target's logs wants to read them: the keyboard goes to the session on screen (./bodyFocus.ts), which takes it once its view is drawn.
        askBodyFocus(store, existing);
        return handleOf(existing);
      }

      return start(newId(), target, targetId, options, (id, first) =>
        store.openSession({
          id,
          tool: LOGS_TOOL_ID,
          plugin,
          title: target.title,
          scope: target.scope,
          route: target.resource?.route,
          subject: subjectOfResource(target.resource),
          context: target.context,
          ...sessionStateOf(first),
        }),
      );
    },

    feedOf: (session) => entries.get(session)?.feed,
    releasedOf: (session) => entries.get(session)?.released.signal,
    takeFocus: (session) => takeBodyFocus(store, session),
    followOf: (session) => {
      const log = left.get(session);
      return log === undefined
        ? undefined
        : () => {
            follow(session, log);
          };
    },

    stopOf: (session) => {
      const entry = entries.get(session);
      if (entry === undefined || entry.ended) {
        return undefined;
      }

      return () => {
        end(entry);
        store.setSessionState(session, { state: 'ended' });
      };
    },

    recordOf: (session) => {
      const entry = entries.get(session);
      return entry === undefined
        ? undefined
        : {
            id: entry.target,
            plugin: entry.plugin,
            resource: entry.resource,
            snapshot: entry.feed.getSnapshot(),
            selection: entry.selection,
            limit: entry.limit,
            since: entry.since,
            previous: entry.previous,
            options: entry.options,
          };
    },

    statusOf: (session) => entries.get(session)?.status,

    subscribeFeeds: (listener) => {
      feedListeners.add(listener);
      return () => {
        feedListeners.delete(listener);
      };
    },

    reopen: (session, change) => {
      const entry = entries.get(session);
      if (entry === undefined) {
        return refused('There is no log session to read again.');
      }

      if (entry.ended) {
        return refused('The log session has ended.');
      }

      const { state } = entry.feed.getSnapshot();
      if (state === 'ended' || state === 'failed') {
        return refused(`The log session has ${state === 'ended' ? 'ended' : 'failed'}.`);
      }

      // A reading is under way when the session has asked for a feed that is still starting: a second one would let go of a stream that is still being made.
      if (state === 'starting' || entry.reading !== undefined) {
        return refused('The log is still connecting.');
      }

      // A change of the sources that the feed has not answered is on its way to the feed the session has: a log read again now would be asked for the selection the record holds and the feed has not taken. It is the reason the controls give.
      if (entry.inflight > 0) {
        return refused(SOURCES_BUSY);
      }

      // What the reader asks for must be what the feed says its resource supports (turning an option off is always allowed), and must be a change.
      const { since: asked, previous: wanted } = change;
      const choice =
        typeof asked === 'string' ? SINCE_CHOICES.find((one) => one.id === asked) : undefined;
      if (
        (typeof asked === 'string' &&
          (choice === undefined || entry.options?.since === undefined)) ||
        (wanted === true && entry.options?.previous === undefined)
      ) {
        return refused('This log cannot be read that way.');
      }

      // A range the reader asks for is read again, the one the session has included: its time is counted back from now, so that pressing it again moves it. There is no time to count for the feed's own tail, so asking for it when the session has it,
      // asking for nothing and asking for the previous instance as it is are no change.
      const noRange = asked === undefined || (asked === null && entry.since === undefined);
      if (noRange && (wanted === undefined || wanted === entry.previous)) {
        return refused('The log is read that way already.');
      }

      // The time is worked out from the range now, at each reading: a range that is kept while the other option changes is counted back from this reading, so that what the control says is what is read.
      const range =
        choice ??
        (asked === undefined ? SINCE_CHOICES.find((one) => one.id === entry.since?.id) : undefined);
      const reads: LogReads = {
        since:
          range === undefined ? undefined : { id: range.id, from: new Date(Date.now() - range.ms) },
        previous: wanted ?? entry.previous,
      };
      let feed: unknown;
      try {
        feed = entry.source.open({
          selection: entry.selection,
          limit: entry.limit,
          since: reads.since?.from,
          previous: reads.previous,
        });
      } catch (error) {
        warn(`[panel] ${entry.plugin} could not read the log again for ${entry.target}`, error);
        return refused(
          said(error) === '' ? 'The plugin could not open the log again.' : said(error),
        );
      }

      if (!isFeed(feed)) {
        // Whatever it is, it may hold something in the backend: close it if it can be.
        if (hasClose(feed)) {
          closeFeed(entry.plugin, () => feed.close());
        }

        warn(
          `[panel] ${entry.plugin} gave no log feed for ${entry.target}: a feed has ${MEMBERS.join(', ')} and, when it has sources, list, facetValues and select`,
        );
        return refused('The plugin gave no log stream.');
      }

      let first: LogFeedStatus;
      try {
        first = feed.getSnapshot();
      } catch (error) {
        closeFeed(entry.plugin, (): Promise<void> | void => feed.close());
        warn(
          `[panel] ${entry.plugin} gave a log stream for ${entry.target} whose status cannot be read`,
          error,
        );
        return refused('The plugin gave a log stream whose status cannot be read.');
      }

      let stop: () => void;
      try {
        stop = feed.subscribe(() => {
          // The feed is the session's after the reading (`take`): what it says is then the session's, and before that it is the reading's.
          if (entry.feed === feed) {
            heard(session);
          } else {
            readingHeard(session, entry, feed);
          }
        });
      } catch (error) {
        closeFeed(entry.plugin, (): Promise<void> | void => feed.close());
        warn(
          `[panel] ${entry.plugin} gave a log stream for ${entry.target} that cannot be listened to`,
          error,
        );
        return refused('The plugin gave a log stream that cannot be listened to.');
      }

      // A feed that failed in the time the plugin took has failed while it started: it is let go of, and the session is as it was.
      if (first.state === 'failed') {
        letGo(entry.plugin, feed, stop);
        return refused(startFailure(first));
      }

      // A feed that has started takes the session's place at once; one that is still starting waits (the old one is the session's, and its lines stay drawn) until it has left `starting`: the plugin's `open` returns before the session is created.
      if (first.state !== 'starting') {
        take(session, entry, feed, stop, first, reads);
        return { status: 'reopened' };
      }

      // The promise of the outcome is made here and its resolver kept in the reading: the executor runs at once.
      const outcome = new Promise<LogReadOutcome>((settle) => {
        entry.reading = {
          feed,
          stop,
          reads,
          words: { since: reads.since?.id, previous: reads.previous },
          settle,
        };
      });
      tell(entry);
      return { status: 'reading', outcome };
    },

    select: choose,
  };
}
