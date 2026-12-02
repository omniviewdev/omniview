import type { PanelStore, SessionId } from '../../core/panel';
import { DEFAULT_SELECTION, type LogSelectionResult, type LogSourceSelection } from './catalog';
import type { LogFeedHandle, LogFeedStatus, LogOpenOptions, LogTarget } from './feed';
import { sessionStateOf } from './state';
import { LOGS_TOOL_ID } from './tool';

// The registry of the feeds of the Logs tool, beside the panel model (framework-free: no React, no DOM). A plugin hands the host a TARGET (`open(target)`, the one entry point: a plugin's page or command
// today, a registry and a picker one day, decision A20) and the registry makes the session in the panel and owns the feed from then on, until the session goes:
//
//   - it copies what the feed says to what the session says (`sessionStateOf`): the card and the tab show it, whether the session is on screen or not;
//   - it closes the feed, and lets go of its own listener, when the session's tab closes, when its plugin unloads, and when the registry itself ends (the window). A session the unload ENDED is kept (A21,
//     `Session.held`): its stream is closed, but its entry stays, with the very feed object the view over it was made for, until the tab closes, so the lines a person was reading stay readable; a session
//     the unload did not end (one that had ended or failed on its own) is hidden with its plugin and released with it (PO1);
//   - it never reads the feed, and never pauses it: the view is the one reader (a feed has one), and a hidden view reads nothing while the feed goes on holding its lines, bounded;
//   - it knows a session by its plugin and its target's id (P1b3b-01, P1b-3d, A22): a target whose session is starting or running is not opened again, that session is shown (below, `sessionOf`); a target whose session is over gets a new one beside it;
//   - it keeps what a session of a set of sources streams (LOGS-MS S4b): the selection and the limit, in its record, which a reopening of the target starts from; it passes them, with the other options the host reopens a target with, to the plugin's `open`; and the
//     status of the stream is read from it (`statusOf`), so that a body that wants the sources and the counts does not add a listener to the feed.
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
 * limit it has, as the last change the feed answered (or the options the target was opened with), so that the session can be opened again with them.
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
};

/** The status of a stream, as a view reads it from the registry: `subscribe` and `getSnapshot` are the two functions `useSyncExternalStore` takes. The listener is the registry's, not the feed's. */
export type LogFeedStatusStore = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => LogFeedStatus;
};

export type LogStreamsOptions = {
  /** Makes a session id. Default: a random UUID. */
  readonly newId?: (() => SessionId) | undefined;
  /** Where the host says what it could not do for a plugin. Default: the console, with the `[panel]` prefix the panel's other messages have. */
  readonly warn?: ((message: string, error?: unknown) => void) | undefined;
};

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
  readonly open: (target: LogTarget, options?: LogOpenOptions) => LogOpened | undefined;
  /** The stream of a session the registry holds, by identity: the stream of a live session, or the closed one of a held session (A21); `undefined` for a session that has none (one that closed, one restored from the last run, one hidden with its plugin and back). */
  readonly feedOf: (session: SessionId) => LogFeedHandle | undefined;
  /** What stops this session and keeps its tab, which then says it ended (Stop session): `undefined` for a session that holds no stream now. */
  readonly stopOf: (session: SessionId) => (() => void) | undefined;
  /** What the card of a session needs of its stream; `undefined` when it has none. */
  readonly recordOf: (session: SessionId) => LogSessionRecord | undefined;
  /**
   * The status of a session's stream, for a view to read: the feed's own status, the same object until something in it changes, told to its listeners when the feed tells the registry (the registry's listener on the feed
   * is the only one, so this adds none to it). One object for a session, for as long as it has an entry; `undefined` for a session that has none.
   */
  readonly statusOf: (session: SessionId) => LogFeedStatusStore | undefined;
  /**
   * Changes which sources a session streams, and how many at once: asks the feed (`LogFeedHandle.sources.select`) and answers what it answered. When the feed accepted it, the selection and the limit it answered are the session's
   * record; of two calls in flight, the later one's stands whichever answers first. Rejects, asking nothing of the feed, when the session is not here, has ended, or its feed has no calls to choose with; rejects with the feed's own
   * reason when it refuses, and the record is as it was.
   */
  readonly select: (session: SessionId, selection: LogSourceSelection, limit?: number) => Promise<LogSelectionResult>;
};

type Entry = {
  readonly plugin: string;
  readonly target: string;
  readonly resource: LogTarget['resource'];
  readonly feed: LogFeedHandle;
  stop: () => void;
  /** The status the registry last copied to the session. */
  last: LogFeedStatus;
  /**
   * The registry stopped listening to the stream and closed it, and the session stays (A21): the entry is kept for the feed, which the view over it reads, and for the card's record, until the tab closes.
   * Nothing the closed stream says afterwards is the session's business, and it is closed only once.
   */
  ended: boolean;
  /** What a view reads once the registry closed the stream, when the feed does not say it ended or failed itself: the feed's status as it was, and the status that says `ended` in its place (see `closedStatus`). */
  closed: { readonly from: LogFeedStatus; readonly view: LogFeedStatus } | undefined;
  /** The record's selection and limit, and the number of the last call that set them (0: none yet) and of the calls made. */
  selection: LogSourceSelection;
  limit: number | undefined;
  applied: number;
  calls: number;
  /** The status the views of the session read, and who is waiting for it to change. */
  readonly status: LogFeedStatusStore;
  readonly watchers: Set<() => void>;
};

const MEMBERS = ['subscribe', 'getSnapshot', 'read', 'stats', 'pause', 'resume', 'close'] as const;
const CATALOG = ['list', 'facetValues', 'select'] as const;

/** A feed has all seven members, and when it has calls to choose its sources with, all three of them. A plugin that hands over less has made a mistake the host names, and does not run. */
function isFeed(value: unknown): value is LogFeedHandle {
  if (typeof value !== 'object' || value === null || !MEMBERS.every((name) => typeof Reflect.get(value, name) === 'function')) {
    return false;
  }

  const sources: unknown = Reflect.get(value, 'sources');
  return sources === undefined || (typeof sources === 'object' && sources !== null && CATALOG.every((name) => typeof Reflect.get(sources, name) === 'function'));
}

/**
 * What a view reads of a session's stream: the feed's own status, and, for a stream the registry closed (the session was stopped, or its plugin unloaded), that it ended: a feed that publishes nothing as it closes is over all the same,
 * and a view that reads the status from the registry must not offer to choose the sources of a session that has none to choose. A stream that ended or failed on its own says so itself, in its own words, and is not touched. The same
 * object for the same status of the feed, so that a view that reads it is drawn again for a change and not for a read.
 */
function closedStatus(entry: Entry | undefined, own: LogFeedStatus): LogFeedStatus {
  if (entry === undefined || !entry.ended || own.state === 'ended' || own.state === 'failed') {
    return own;
  }

  if (entry.closed?.from !== own) {
    entry.closed = { from: own, view: { ...own, state: 'ended' } };
  }

  return entry.closed.view;
}

/** Something that can at least be closed: what a feed that is not one may still hold in the backend. */
function hasClose(value: unknown): value is { readonly close: () => unknown } {
  return typeof value === 'object' && value !== null && typeof Reflect.get(value, 'close') === 'function';
}

const text = (value: unknown): string => (typeof value === 'string' ? value.trim() : '');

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

  /**
   * Stops listening to a session's stream and closes it, and keeps the entry: the session stays and its view reads the feed it already has. Once: an entry that is ended is not closed again. It is marked
   * first, so nothing the stream publishes as it closes (a real one tells its listeners it ended) is heard.
   */
  const end = (entry: Entry): void => {
    if (entry.ended) {
      return;
    }

    entry.ended = true;
    try {
      entry.stop();
    } catch (error) {
      // The plugin's unsubscribe is the plugin's: the feed is closed whatever it does.
      warn(`[panel] ${entry.plugin} could not stop listening to the log stream`, error);
    }

    closeFeed(entry.plugin, (): Promise<void> | void => entry.feed.close());
    // A stream that is closed says it ended (and how): a view that reads the status from the registry reads it from the closed feed, and is told once.
    tell(entry);
  };

  /** Lets a session's stream go: out of the registry first (a feed that publishes as it closes finds nobody), then its listener, then the feed, unless an unload already ended it. */
  const release = (id: SessionId): void => {
    const entry = entries.get(id);
    if (entry === undefined) {
      return;
    }

    entries.delete(id);
    end(entry);
  };

  /**
   * The panel changed: a session that is gone has no use for its stream, and neither has one whose plugin is off, except that a session the unload ended and the panel kept (held, A21) is still being
   * read: its stream is closed once and its entry stays, until its tab closes.
   */
  const reconcile = (): void => {
    if (entries.size === 0) {
      return;
    }

    const state = store.getSnapshot();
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
    store.setSessionState(id, sessionStateOf(snapshot));
    tell(entry);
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
      if (entry.plugin === plugin && entry.target === target && !entry.ended && session !== undefined && session.held !== true && (session.state === 'starting' || session.state === 'running')) {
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
  const choose = async (session: SessionId, selection: LogSourceSelection, limit?: number): Promise<LogSelectionResult> => {
    const entry = entries.get(session);
    if (entry === undefined) {
      throw new Error('There is no log session to choose the sources of.');
    }

    if (entry.ended) {
      throw new Error('The log session has ended.');
    }

    const catalog = entry.feed.sources;
    if (catalog === undefined) {
      throw new Error('The stream of this log session cannot choose its sources.');
    }

    entry.calls += 1;
    const call = entry.calls;
    const result = await catalog.select(selection, limit);
    // Of two calls in flight the later one's stands, whichever the feed answers first.
    if (call > entry.applied) {
      entry.applied = call;
      entry.selection = selection;
      entry.limit = result.limit;
    }

    return result;
  };

  return {
    attach: () => {
      const stop = store.subscribe(reconcile);
      reconcile();
      return () => {
        stop();
        for (const id of [...entries.keys()]) {
          release(id);
        }
      };
    },

    open: (target, options) => {
      const plugin = text(target.plugin);
      // The id is the plugin's own and is compared exactly as it gave it (CodeRabbit, #609): `item/a` and `item/a ` are two targets, each with its own stream. Only a blank one is refused.
      const targetId = typeof target.id === 'string' ? target.id : '';
      if (plugin === '' || targetId.trim() === '' || text(target.title) === '' || typeof target.open !== 'function') {
        warn(`[panel] ${plugin === '' ? 'a plugin' : plugin} could not open a log stream: a target needs a plugin, an id, a title and a way to open it`);
        return undefined;
      }

      // A target that has a session is not opened again, whatever the panel can do with it: the session is shown and nothing the plugin does starts. When the panel cannot show it (the Logs tool is gone: there is
      // nowhere to put it) the session stays as it is, hidden with its tool, and the press answers it all the same, so a target never has two live sessions, a hidden one included (CodeRabbit, #609).
      const existing = sessionOf(plugin, targetId);
      if (existing !== undefined) {
        store.revealSession(existing);
        return handleOf(existing);
      }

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

        warn(`[panel] ${plugin} gave no log feed for ${targetId}: a feed has ${MEMBERS.join(', ')} and, when it has sources, list, facetValues and select`);
        return undefined;
      }

      // The registry knows the session before the panel does, so nothing that hears of the new session (a render, a listener) can find it without its stream.
      const id = newId();
      let first: LogFeedStatus;
      try {
        first = feed.getSnapshot();
      } catch (error) {
        closeFeed(plugin, (): Promise<void> | void => feed.close());
        warn(`[panel] ${plugin} gave a log stream for ${targetId} whose status cannot be read`, error);
        return undefined;
      }

      const watchers = new Set<() => void>();
      const status: LogFeedStatusStore = {
        subscribe: (listener) => {
          watchers.add(listener);
          return () => {
            watchers.delete(listener);
          };
        },
        getSnapshot: () => closedStatus(entries.get(id), feed.getSnapshot()),
      };
      const entry: Entry = {
        plugin,
        target: targetId,
        resource: target.resource,
        feed,
        stop: () => undefined,
        last: first,
        ended: false,
        closed: undefined,
        selection: options?.selection ?? DEFAULT_SELECTION,
        limit: options?.limit,
        applied: 0,
        calls: 0,
        status,
        watchers,
      };
      entries.set(id, entry);
      const opened = store.openSession({ id, tool: LOGS_TOOL_ID, plugin, title: target.title, scope: target.scope, route: target.resource?.route, ...sessionStateOf(first) });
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

      // A target that was opened with a selection or a limit (the options the host reopens it with) on a feed that has calls to choose with is asked for them once more through that feed. A plugin whose `open` took the options runs
      // them already, and this changes nothing (a selection that does not change is a no-op to the feed); one whose `open` takes no parameter runs the default selection, and this is what puts the session as the host holds it, so
      // that what a person presses next starts from the selection the feed runs.
      if (feed.sources !== undefined && (options?.selection !== undefined || options?.limit !== undefined)) {
        choose(id, entry.selection, options.limit).catch((error: unknown) => {
          warn(`[panel] ${plugin} could not choose the sources of ${targetId} that its log stream was reopened with`, error);
        });
      }

      return handleOf(id);
    },

    feedOf: (session) => entries.get(session)?.feed,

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
        : { id: entry.target, plugin: entry.plugin, resource: entry.resource, snapshot: entry.feed.getSnapshot(), selection: entry.selection, limit: entry.limit };
    },

    statusOf: (session) => entries.get(session)?.status,

    select: choose,
  };
}

