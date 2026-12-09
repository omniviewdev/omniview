import { Events } from '@wailsio/runtime';
import { observeEventsLink, onEventsReconnect, type EventsLink } from '../../eventsReconnect';
import { Subscribe, Unsubscribe } from './graph-history-client';
import type { GraphHistorySubscribeRequest } from './graph-history';

// Live graph history: a window that shows the history of a connection reads it again when the history changed, and on no other cause. The host tells it (`resource/graph-history/changed`): the plugin, the connection and three flags, and
// nothing of what changed, so a window that hears it reads again with its own admission and its own limits, as it does for every read. This is the window's side of that: one listener of the host's event and one interest at the host for each
// connection a page follows, shared by every page of the window that follows it, and let go with the last of them.
//
// WHEN A PAGE IS TOLD. At most once for each turn of the event loop, with the flags of everything that came meanwhile put together. Never while the document is hidden: what comes then is not delivered, and when the document is visible again each page is told
// ONCE, with every flag it asked for, whether or not something came (a hidden page may have been frozen and have missed the events). A page that reads again on every call it is given therefore reads once for a tab it comes back to. A page is told once
// too, with every flag it asked for, when the host grants its interest: the host takes the state it tells a window against when it grants the interest, so what changed between the page's first read and that moment is never told otherwise.
//
// WHEN A PAGE IS NOT LIVE. A page draws that it is not told of changes when the host has not granted what it asked (the call is under way, was refused, the interest the host holds has no data for a page that reads, or the host let go of it for room),
// or when the page's events do not reach it: the events connection is down. The connection is the transport's own state (`observeEventsLink`); no heartbeat is invented, and a socket that the page never saw made, as the first one of a page that was
// loaded before anything listened, is not taken for one that is down. A native window has no events socket (its events come over the native bridge), so it is as live as its interest is. A page that is not live reads when it is told that it is live
// again, because it was told once on the way back (the catch-up above).
//
// WHEN THE HOST REFUSES OR LETS GO. A refused ask is made again after a second, and after twice as long each time, up to half a minute, for as long as a page follows the connection: the host answers from what it holds in memory and refuses for want of room or when a
// call failed, so a refusal is a state that passes, and nothing else would ask again in a window that has no events socket to bring back. A page that is hidden asks nothing, and asks when it is shown again. The host lets go of an interest when a newer page load of the
// window needs the room, and names it (below): that is a refusal after the fact, and is answered the same way. The page drops the interest, draws that it is not live, and asks again after a wait that is a second the first time and twice as long each time the host lets go
// again within half a minute, up to half a minute, so that two pages that are both alive take each other's room at most once for each wait and are told everything when their interests are granted, and a page that was let go of while it sat idle (a window that stayed
// open) is live again without anybody touching it.
//
// WHEN AN INTEREST ENDS. Interests are a window's at the host, and the host lets them go when the window is gone, so what a page does is to let go when it is: on `pagehide` every interest is let go, whether the page is closed, reloaded or kept for the back
// button, and a page that is shown again from that (`pageshow`) takes them again. The identifier of a page load is made in memory when this module is loaded, which is what a page load is: nothing is kept in `sessionStorage` to say which load replaced
// which, because what a web view does with it across a reload cannot be proved from here. A load that was reloaded without its `pagehide` being heard leaves interests that the host lets go of when a newer load of the window asks for more than its bound. The host
// names the interests it let go of by their identifiers, which it made when it granted them and which are used once, and not the page loads, whose identifiers a page chooses: a page drops the interests it is told of and no others, so that a notice that comes after the
// page took another interest does not end that one, and an identifier that a window made up names nothing of this page. An interest that is named before the page has read the answer to the ask that took it is dropped when the answer is read.
//
// WHEN A PAGE CANNOT BE TOLD. What is told is told in a turn of the event loop that the follower asks the page's platform for (`schedule`). When that cannot be asked for, or the telling fails in a way that is not a page's own, nothing can be told: every page that follows draws that
// it is not live, and the failure is said once for as long as it lasts, to the page's global error handler (`report`), which is where the app logs what it hears. A page that is told nothing and shows nothing of it is the failure this is for. The next signal asks again, and a turn
// that runs ends it. A page whose own listener throws is not that: it is said, and the others are told.
//
// THE PLATFORM'S FUNCTIONS. A function of the platform (`queueMicrotask`, `setTimeout`, `crypto.randomUUID`, a method of the document or of the window) is refused by the engine when it is called on an object that is not the page's own ("Illegal invocation"), and
// `deps.schedule(task)` calls a member of `deps` on `deps`. So none is stored as a member and called through it: each is called as itself, inside a function of this module's own, where `this` is nobody's.
//
// WHO IS HEARD. Only what the host emitted: Wails names the window that emitted an event (`sender`), empty when the host did, and an event of this name that has a sender was emitted by a window or by a plugin's code, which says nothing of the host's history.

/** The host's event, `GraphHistoryChangedPayload`. */
export const GRAPH_HISTORY_CHANGED = 'resource/graph-history/changed';

/** How long after a refusal, or after the host let go of an interest, the host is asked again, and the longest wait between two asks. */
const RETRY_FIRST_MS = 1000;
const RETRY_CEILING_MS = 30_000;

/** How long an interest must be kept, after the host let go of one for room, before the next time the host does counts as the first again. */
const CALM_MS = RETRY_CEILING_MS;

/** How many identifiers of interests the host let go of a page remembers for an ask that is not answered yet: a notice can come before the answer to the ask it is about. */
const LOST_REMEMBERED = 256;

/** What the host puts in `lost` when it let go of more interests than a signal names: any interest may be one of them. */
const LOST_EVERYTHING = '*';

/** What a window's listener of the host's event is given: the payload, unread, and the name of the window that emitted the event, none when the host did. */
type HistoryEvent = { readonly data: unknown; readonly sender?: string | undefined };

/** What changed of the history a page follows, which is what the page reads again. */
export type GraphHistorySignal = {
  /** What a read of the connection's history returns changed. Never set for a page that did not ask for data. */
  readonly data: boolean;
  /** What `Info` says of the connection changed: it connected or stopped, recording went on or off, a kind began to record or was interrupted, the history was cleared, or the person chose another promptness. */
  readonly recording: boolean;
  /** What the host's record of choices about the connection's history says changed: the questions about older details, how far their removal has gone, and the clearings. */
  readonly record: boolean;
};

/** The connection a page follows. */
export type GraphHistoryFollowed = { readonly pluginID: string; readonly connectionID: string };

export type GraphHistoryFollowOptions = {
  /** The page reads the history of the connection and wants to be told when what a read returns changed. Without it the page hears of `recording` and `record` alone. */
  readonly data?: boolean | undefined;
};

/** What a page follows the history with. */
export type GraphHistoryFollower = {
  /**
   * Calls `listener` when the history of a connection changed, or, with no connection, when the recording or the record of any connection did (the settings of the history, which never hear `data`). Answers the function that stops it. The
   * host is asked to tell the window once for every connection followed, whoever follows it, and stops being asked when the last page stops. The listener is called once, with every flag it asked for, when the host grants the interest.
   */
  readonly onChange: (target: GraphHistoryFollowed | undefined, listener: (change: GraphHistorySignal) => void, options?: GraphHistoryFollowOptions) => () => void;
  /** Calls `listener` with whether the page is told of changes of the connection now, and each time that changes. Whether it is live is false until the host has granted the interest of a page that follows it, with data for a page that reads data. Answers the function that stops it. */
  readonly onLive: (target: GraphHistoryFollowed | undefined, listener: (live: boolean) => void) => () => void;
};

/** What the window's listeners and interests come to: a test that follows and stops 100 times asks that it is none. */
export type GraphHistoryFollowerStats = { readonly listeners: number; readonly interests: number; readonly attached: boolean };

/** What the watcher is made over: the host's calls, its event, and the parts of the page it is bound to. A test gives a stand-in for each. */
export type GraphHistoryFollowerDeps = {
  readonly subscribe: (request: GraphHistorySubscribeRequest) => Promise<string>;
  readonly unsubscribe: (id: string) => Promise<void>;
  /** Hears the host's event, with the name of the window that emitted it, which is none when the host did. Answers the function that stops listening. */
  readonly listen: (handler: (event: HistoryEvent) => void) => () => void;
  readonly document: Pick<Document, 'visibilityState' | 'addEventListener' | 'removeEventListener'>;
  readonly page: Pick<Window, 'addEventListener' | 'removeEventListener'>;
  /** Calls the function each time the page's events connection opens, which after the first is when it came back. */
  readonly onReconnect: (listener: () => void) => () => void;
  /** Calls the function with what the page knows of its events connection now, and each time that changes. */
  readonly observeLink: (listener: (link: EventsLink) => void) => () => void;
  /** True in the app's own window: its events do not come over a socket. */
  readonly native: boolean;
  /** The identifier of this page load. */
  readonly load: string;
  /** Runs a task after the event that is being handled, once the others that came with it have been. */
  readonly schedule: (task: () => void) => void;
  /** Runs a task after a time, and answers the function that cancels it: a refused ask is made again by it. */
  readonly delay: (task: () => void, milliseconds: number) => () => void;
  /** Says an error where the page's global error handler hears it, as an uncaught exception is heard: a page whose listener threw, and a window whose pages cannot be told. It does not depend on `schedule`. */
  readonly report: (error: unknown) => void;
};

type Flags = { readonly data: boolean; readonly recording: boolean; readonly record: boolean };

const EVERYTHING: Flags = { data: true, recording: true, record: true };

type Listener = {
  readonly fn: (change: GraphHistorySignal) => void;
  readonly data: boolean;
  /** What came since the page was last told, put together. */
  pending: Flags | undefined;
};

type Interest = { readonly data: boolean; id?: string; dead: boolean };

type Entry = {
  readonly key: string;
  readonly target: GraphHistoryFollowed | undefined;
  readonly listeners: Set<Listener>;
  readonly watchers: Set<(live: boolean) => void>;
  /** The interest the host granted. */
  interest: Interest | undefined;
  /** The interest that was asked and not granted yet. */
  taking: Interest | undefined;
  /** How many asks in a row were refused, and how many times in a row the host let go of the interest for room; the function that cancels the next ask, which waits; and the one that ends the half minute after which the second count starts again. */
  refusals: number;
  losses: number;
  retry: (() => void) | undefined;
  calm: (() => void) | undefined;
  live: boolean;
};

const GLOBAL = '*';

const keyOf = (target: GraphHistoryFollowed | undefined): string => (target === undefined ? GLOBAL : JSON.stringify([target.pluginID, target.connectionID]));

/** What the host's payload says, or nothing when it is not a payload of the event. */
type Read = { readonly key: string; readonly flags: Flags; readonly lost: readonly string[] };

function readPayload(payload: unknown): Read | undefined {
  if (typeof payload !== 'object' || payload === null) {
    return undefined;
  }

  const { pluginID, connectionID, data, recording, record, lost } = payload as Record<string, unknown>;
  if (typeof pluginID !== 'string' || typeof connectionID !== 'string') {
    return undefined;
  }

  return {
    key: keyOf({ pluginID, connectionID }),
    flags: { data: data === true, recording: recording === true, record: record === true },
    lost: Array.isArray(lost) ? lost.filter((load): load is string => typeof load === 'string') : [],
  };
}

/** What `createGraphHistoryFollower` makes: the watcher, and what it holds. */
export type GraphHistoryWatcher = GraphHistoryFollower & { readonly stats: () => GraphHistoryFollowerStats };

/** The watcher over a page. */
export function createGraphHistoryFollower(deps: GraphHistoryFollowerDeps): GraphHistoryWatcher {
  const entries = new Map<string, Entry>();
  let detach: (() => void) | undefined;
  let scheduled = false;
  // Whether what a page is told can reach it at all: false from the moment a turn of the event loop could not be asked for until one has run.
  let undeliverable = false;
  let linkDown = false;
  // Interests are let go while the page is not shown (`pagehide`): a page that is hidden by the back button keeps its listeners and takes the interests again when it is shown.
  let released = false;
  // The identifiers of interests the host said it let go of that the page holds no interest of yet: the notice can come before the answer to the ask that took it.
  const lostSeen = new Set<string>();

  const hidden = (): boolean => deps.document.visibilityState === 'hidden';

  const letGo = (id: string): void => {
    deps.unsubscribe(id).catch(() => undefined);
  };

  const wantsData = (entry: Entry): boolean => [...entry.listeners].some((listener) => listener.data);

  /** Says an error where it can be seen. What says it must not be able to stop the follower. */
  const say = (error: unknown): void => {
    try {
      deps.report(error);
    } catch {
      // There is nothing left to say it with.
    }
  };

  const refresh = (entry: Entry): void => {
    // The interest the host holds serves a page that reads only when it has data.
    const granted = entry.interest?.id !== undefined && (entry.interest.data || !wantsData(entry));
    const live = !released && !undeliverable && (deps.native || !linkDown) && granted;
    if (live !== entry.live) {
      entry.live = live;
      for (const watcher of [...entry.watchers]) {
        try {
          watcher(live);
        } catch (error) {
          // A page that throws is not the others' business.
          say(error);
        }
      }
    }
  };

  const refreshAll = (): void => {
    for (const entry of [...entries.values()]) {
      refresh(entry);
    }
  };

  /** Pages that cannot be told are not live, and say so for as long as it lasts; the failure is said once for that long, and not for every signal that comes after it. */
  const failedToDeliver = (error: unknown): void => {
    if (undeliverable) {
      return;
    }

    undeliverable = true;
    refreshAll();
    say(error);
  };

  const flush = (): void => {
    scheduled = false;
    try {
      const away = hidden();
      if (undeliverable) {
        // A turn of the event loop that was asked for has run, and the page could be asked whether it is shown: pages can be told again.
        undeliverable = false;
        refreshAll();
      }

      if (away) {
        return;
      }

      for (const entry of [...entries.values()]) {
        for (const listener of [...entry.listeners]) {
          const { pending } = listener;
          if (pending === undefined) {
            continue;
          }

          listener.pending = undefined;
          try {
            listener.fn(pending);
          } catch (error) {
            // A page that throws is not the others' business: it is said where it can be seen, after the rest have been told.
            say(error);
          }
        }
      }
    } catch (error) {
      failedToDeliver(error);
    }
  };

  const tell = (listener: Listener, flags: Flags): void => {
    const own: Flags = { data: flags.data && listener.data, recording: flags.recording, record: flags.record };
    if (!own.data && !own.recording && !own.record) {
      return;
    }

    const { pending } = listener;
    listener.pending = { data: (pending?.data ?? false) || own.data, recording: (pending?.recording ?? false) || own.recording, record: (pending?.record ?? false) || own.record };
    if (!scheduled) {
      scheduled = true;
      let asked = false;
      try {
        deps.schedule(flush);
        asked = true;
      } catch (error) {
        failedToDeliver(error);
      } finally {
        // A turn that was not asked for will never clear the flag, and nothing would be told again.
        if (!asked) {
          scheduled = false;
        }
      }
    }
  };

  /** Tells every page of the entry once, with everything it asked for: it may have missed what came while it was hidden, frozen, cut off, or before the host began to tell it. */
  const tellEverything = (entry: Entry): void => {
    for (const listener of entry.listeners) {
      listener.pending = undefined;
      tell(listener, EVERYTHING);
    }
  };

  const catchUp = (): void => {
    for (const entry of entries.values()) {
      tellEverything(entry);
    }
  };

  /** Stops the wait for the next ask of the entry. */
  const stopWaiting = (entry: Entry): void => {
    entry.retry?.();
    entry.retry = undefined;
    entry.refusals = 0;
  };

  /** Lets go of what the host holds for the entry, now and when it is granted. */
  const abandon = (entry: Entry): void => {
    for (const interest of [entry.interest, entry.taking]) {
      if (interest !== undefined) {
        interest.dead = true;
        if (interest.id !== undefined) {
          letGo(interest.id);
        }
      }
    }

    entry.interest = undefined;
    entry.taking = undefined;
    entry.losses = 0;
    entry.calm?.();
    entry.calm = undefined;
    stopWaiting(entry);
  };

  /** Asks again later: after a wait that is a second the first time and twice as long each time, up to half a minute, and not while the page is hidden, when it is asked as soon as the page is shown again. Nothing is asked for a page that is gone or that nobody follows. */
  const askLater = (entry: Entry, count: 'refusals' | 'losses', ask: () => void): void => {
    if (released || entry.listeners.size === 0 || entry.retry !== undefined) {
      return;
    }

    const wait = Math.min(RETRY_CEILING_MS, RETRY_FIRST_MS * 2 ** entry[count]);
    entry[count] += 1;
    entry.retry = deps.delay(() => {
      entry.retry = undefined;
      if (!hidden()) {
        ask();
      }
    }, wait);
  };

  /** What the host is asked: the connection the entry follows and, for the page that follows every connection, none. The request leaves `target` out for that: a route is decoded as a route of the host, which has a connection, so `route: { connection: '' }` is refused as an invalid request before the call is made. */
  const requestFor = (entry: Entry, data: boolean): GraphHistorySubscribeRequest =>
    entry.target === undefined
      ? { data, load: deps.load, replaces: '' }
      : { target: { pluginID: entry.target.pluginID, route: { connection: entry.target.connectionID } }, data, load: deps.load, replaces: '' };

  /** Makes the host's interest what the page asks: one with data when a page reads, and one at all while a page follows. */
  const reconcile = (entry: Entry): void => {
    if (released || entry.listeners.size === 0) {
      return;
    }

    const data = wantsData(entry);
    const satisfied = (interest: Interest | undefined): boolean => interest !== undefined && (interest.data || !data);
    if (satisfied(entry.taking) || (entry.taking === undefined && satisfied(entry.interest))) {
      return;
    }

    entry.retry?.();
    entry.retry = undefined;
    const next: Interest = { data, dead: false };
    entry.taking = next;
    deps.subscribe(requestFor(entry, data)).then(
      (id) => {
        if (next.dead || entry.taking !== next) {
          letGo(id);
          return;
        }

        if (lostSeen.delete(id)) {
          // The host let go of it before the page read the answer, and said so: there is nothing to let go of, and it is asked for again like any other that was let go of.
          entry.taking = undefined;
          refresh(entry);
          askLater(entry, 'losses', () => {
            reconcile(entry);
          });
          return;
        }

        const previous = entry.interest;
        next.id = id;
        entry.taking = undefined;
        entry.interest = next;
        entry.refusals = 0;
        if (previous?.id !== undefined) {
          letGo(previous.id);
        }

        refresh(entry);
        if (entry.losses > 0) {
          // The count of the times the host let go of it starts again when one is kept for half a minute.
          entry.calm?.();
          entry.calm = deps.delay(() => {
            entry.losses = 0;
            entry.calm = undefined;
          }, CALM_MS);
        }

        if (previous === undefined || (next.data && !previous.data)) {
          // The host takes what it tells a window against when it grants the interest, so what changed since the page first read is never told otherwise.
          tellEverything(entry);
        }
      },
      () => {
        if (entry.taking !== next) {
          return;
        }

        entry.taking = undefined;
        refresh(entry);
        askLater(entry, 'refusals', () => {
          reconcile(entry);
        });
      },
    );
  };

  /** The host let go of interests of this window for room, and names them: they are gone there, so there is nothing to let go of, and the page asks for them again after a wait that grows each time the host does it again within half a minute. */
  const lostInterests = (ids: readonly string[]): void => {
    const everything = ids.includes(LOST_EVERYTHING);
    for (const id of ids) {
      if (id !== LOST_EVERYTHING) {
        lostSeen.add(id);
      }
    }

    for (const entry of [...entries.values()]) {
      const { interest } = entry;
      const id = interest?.id;
      if (interest === undefined || id === undefined) {
        continue;
      }

      const named = lostSeen.delete(id);
      if (!everything && !named) {
        continue;
      }

      interest.dead = true;
      entry.interest = undefined;
      entry.calm?.();
      entry.calm = undefined;
      refresh(entry);
      askLater(entry, 'losses', () => {
        reconcile(entry);
      });
    }

    while (lostSeen.size > LOST_REMEMBERED) {
      const oldest = lostSeen.values().next();
      if (oldest.done === true) {
        break;
      }

      lostSeen.delete(oldest.value);
    }
  };

  const onSignal = (event: HistoryEvent): void => {
    // Only what the host emitted is heard: a window, or a plugin's code, can emit an event of this name, and Wails names the window that did.
    if (event.sender !== undefined && event.sender !== '') {
      return;
    }

    const read = readPayload(event.data);
    if (read === undefined) {
      return;
    }

    if (read.lost.length > 0) {
      lostInterests(read.lost);
    }

    for (const key of [read.key, GLOBAL]) {
      for (const listener of entries.get(key)?.listeners ?? []) {
        tell(listener, read.flags);
      }
    }
  };

  const onVisibility = (): void => {
    if (hidden()) {
      return;
    }

    catchUp();
    // An ask that was due while the page was hidden was not made: it is made now, by the entries that wait for nothing else.
    for (const entry of [...entries.values()]) {
      if (entry.retry === undefined) {
        reconcile(entry);
      }
    }
  };

  const onPageHide = (): void => {
    released = true;
    for (const entry of entries.values()) {
      abandon(entry);
      refresh(entry);
    }
  };

  /** Takes every interest again: the page is shown again, or its events connection came back. Each page is told when its interest is granted. */
  const retake = (): void => {
    for (const entry of entries.values()) {
      abandon(entry);
      reconcile(entry);
      refresh(entry);
    }
  };

  const onPageShow = (): void => {
    if (released) {
      released = false;
      retake();
    }
  };

  const onReconnect = (): void => {
    if (!released) {
      retake();
    }
  };

  const onLink = (link: EventsLink): void => {
    linkDown = link === 'down';
    for (const entry of entries.values()) {
      refresh(entry);
    }
  };

  const attach = (): void => {
    if (detach !== undefined) {
      return;
    }

    const stopListening = deps.listen(onSignal);
    deps.document.addEventListener('visibilitychange', onVisibility);
    deps.page.addEventListener('pagehide', onPageHide);
    deps.page.addEventListener('pageshow', onPageShow);
    const stopReconnect = deps.onReconnect(onReconnect);
    const stopLink = deps.observeLink(onLink);
    detach = () => {
      stopListening();
      deps.document.removeEventListener('visibilitychange', onVisibility);
      deps.page.removeEventListener('pagehide', onPageHide);
      deps.page.removeEventListener('pageshow', onPageShow);
      stopReconnect();
      stopLink();
    };
  };

  /** The entry of a connection, made when somebody asks for it, and dropped when nobody follows it or watches it. */
  const entryOf = (target: GraphHistoryFollowed | undefined): Entry => {
    const key = keyOf(target);
    let entry = entries.get(key);
    if (entry === undefined) {
      entry = { key, target, listeners: new Set(), watchers: new Set(), interest: undefined, taking: undefined, refusals: 0, losses: 0, retry: undefined, calm: undefined, live: false };
      entries.set(key, entry);
    }

    return entry;
  };

  const settle = (entry: Entry): void => {
    if (entry.listeners.size === 0) {
      abandon(entry);
    }

    if (entry.listeners.size === 0 && entry.watchers.size === 0) {
      entries.delete(entry.key);
    }

    if (entries.size === 0 && detach !== undefined) {
      detach();
      detach = undefined;
      scheduled = false;
    }
  };

  return {
    onChange: (target, listener, options) => {
      attach();
      const entry = entryOf(target);
      const own: Listener = { fn: listener, data: target !== undefined && options?.data === true, pending: undefined };
      entry.listeners.add(own);
      reconcile(entry);
      refresh(entry);
      return () => {
        if (entry.listeners.delete(own)) {
          reconcile(entry);
          refresh(entry);
          settle(entry);
        }
      };
    },
    onLive: (target, listener) => {
      attach();
      const entry = entryOf(target);
      entry.watchers.add(listener);
      listener(entry.live);
      return () => {
        if (entry.watchers.delete(listener)) {
          settle(entry);
        }
      };
    },
    stats: () => ({
      listeners: [...entries.values()].reduce((count, entry) => count + entry.listeners.size, 0),
      interests: [...entries.values()].reduce((count, entry) => count + (entry.interest === undefined ? 0 : 1) + (entry.taking === undefined ? 0 : 1), 0),
      attached: detach !== undefined,
    }),
  };
}

/** Whether the page runs in the app's own window, whose web view carries the message handler the Wails runtime talks to the app through (the same two properties the runtime picks its transport by). */
function runsNatively(scope: unknown): boolean {
  try {
    const { chrome, webkit } = scope as { readonly chrome?: { readonly webview?: { readonly postMessage?: unknown } }; readonly webkit?: { readonly messageHandlers?: { readonly external?: { readonly postMessage?: unknown } } } };
    return typeof chrome?.webview?.postMessage === 'function' || typeof webkit?.messageHandlers?.external?.postMessage === 'function';
  } catch {
    return false;
  }
}

/** Raises an error where the page's global error handler hears it, as an uncaught exception is heard (the app logs what it hears there). */
function reportToPage(error: unknown): void {
  if (typeof reportError === 'function') {
    reportError(error);
    return;
  }

  setTimeout(() => {
    throw error;
  }, 0);
}

let page: GraphHistoryWatcher | undefined;

/** The watcher of this page, made on the first ask: one for the window and every page and plugin in it. */
export function graphHistoryFollower(): GraphHistoryFollower {
  page ??= createGraphHistoryFollower({
    subscribe: async (request) => Subscribe(request),
    unsubscribe: async (id) => {
      await Unsubscribe(id);
    },
    listen: (handler) =>
      Events.On(GRAPH_HISTORY_CHANGED, ({ data, sender }) => {
        handler({ data, sender });
      }),
    document,
    page: window,
    onReconnect: onEventsReconnect,
    observeLink: observeEventsLink,
    native: runsNatively(window),
    load: crypto.randomUUID(),
    // Each function of the platform is called as itself, in a function of ours: stored as a member of this object and called as `deps.schedule(task)`, it would be called on the object, which the engine refuses.
    schedule: (task) => {
      queueMicrotask(task);
    },
    delay: (task, milliseconds) => {
      const timer = setTimeout(task, milliseconds);
      return () => {
        clearTimeout(timer);
      };
    },
    report: reportToPage,
  });
  return page;
}
