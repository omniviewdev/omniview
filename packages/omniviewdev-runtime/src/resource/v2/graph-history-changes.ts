import { Events } from '@wailsio/runtime';
import { parseAppError } from '../../errors/parseAppError';
import { observeEventsLink, onEventsReconnect, type EventsLink } from '../../eventsReconnect';
import { Unwatch, Watch, WatchNext } from './graph-query-client';
import type { GraphWatch, GraphWatchDelta, GraphWatchRequest } from './graph-history';

// Live graph history: a window that shows the history of a connection reads it again when the history changed, and on no other cause. The host tells it (`resource/graph-watch/changed`): a token and three flags, and nothing of what changed, so a window that
// hears it reads again with its own admission and its own limits, as it does for every read. This is the window's side of that: one listener of the host's event and one watch at the host for each connection a page follows, shared by every page of the window that
// follows it, and let go with the last of them. The watch follows the connection's state (recording and the record), and its data when a page reads it; the pages are told the three flags, as they always were, and read again through the normal reads.
//
// WHEN A PAGE IS TOLD. At most once for each turn of the event loop, with the flags of everything that came meanwhile put together. Never while the document is hidden: what comes then is not delivered, and when the document is visible again each watch is read once
// with the cursor the follower holds (`WatchNext`), and each page is told, once, with the flags of what came and of what the read says changed. A watch that has nothing since its cursor tells no page: a page that is shown again with nothing changed reads nothing.
// A page is told once, with every flag it asked for, when the host grants its watch: the host takes the state it tells a window against when it grants the watch, so what changed between the page's first read and that moment is never told otherwise.
//
// WHAT A NUDGE SAYS. A native window is told by its own, with the token of the watch and its flags, and the page is told them. The page of a browser cannot be addressed: Wails sends an event to every page, so what it hears holds no token and no flag, and says only that
// something a page watches may have changed. The follower then reads every watch the page holds with `WatchNext`, from its cursor, and tells the page what the read says: a change, a reset, or the flags of the state. A watch the host does not know answers as an unknown
// token does, and is taken again like one that was let go of. The cursor is the one the host gave: the one the watch was granted with, and the one of the last read. A watch that was told a flag since then holds a cursor that is behind what the pages read, so its next
// read can tell a page something it has already read once; it never tells a page less.
//
// WHEN A PAGE IS NOT LIVE. A page draws that it is not told of changes when the host has not granted what it asked (the call is under way, was refused, the watch the host holds has no data for a page that reads, or the host let go of it for room), or when the page's
// events do not reach it: the events connection is down. The connection is the transport's own state (`observeEventsLink`); no heartbeat is invented, and a socket that the page never saw made, as the first one of a page that was loaded before anything listened, is not
// taken for one that is down. A native window has no events socket (its events come over the native bridge), so it is as live as its watch is. A page that is not live reads when it is told that it is live again, because it was told once on the way back.
//
// WHEN THE HOST REFUSES OR LETS GO. A refused ask is made again after a second, and after twice as long each time, up to half a minute, for as long as a page follows the connection: the host answers from what it holds in memory and refuses for want of room or when a call
// failed, so a refusal is a state that passes, and nothing else would ask again in a window that has no events socket to bring back. A page that is hidden asks nothing, and asks when it is shown again. The host lets go of a watch when a newer page load of the window needs
// the room, and tells that watch by its token (`ended`): that is a refusal after the fact, and is answered the same way. The page drops the watch, draws that it is not live, and asks again after a wait that is a second the first time and twice as long each time the host
// lets go again within half a minute, up to half a minute, so that two pages that are both alive take each other's room at most once for each wait and are told everything when their watches are granted, and a page that was let go of while it sat idle (a window that stayed
// open) is live again without anybody touching it.
//
// WHEN A WATCH ENDS. Watches are a window's at the host, and the host lets them go when the window is gone, so what a page does is to let go when it is: on `pagehide` every watch is let go, whether the page is closed, reloaded or kept for the back button, and a page that
// is shown again from that (`pageshow`) takes them again. The identifier of a page load is made in memory when this module is loaded, which is what a page load is: nothing is kept in `sessionStorage` to say which load replaced which, because what a web view does with it
// across a reload cannot be proved from here. A load that was reloaded without its `pagehide` being heard leaves watches that the host lets go of when a newer load of the window asks for more than its bound. The host names the watches it let go of by their tokens, which it
// made when it granted them and which are used once: a page drops the watches it is told of and no others, so that a notice that comes after the page took another watch does not end that one, and a token that a window made up names nothing of this page. A watch that is named
// before the page has read the answer to the ask that took it is dropped when the answer is read.
//
// WHEN A PAGE CANNOT BE TOLD. What is told is told in a turn of the event loop that the follower asks the page's platform for (`schedule`). When that cannot be asked for, or the telling fails in a way that is not a page's own, nothing can be told: every page that follows
// draws that it is not live, and the failure is said once for as long as it lasts, to the page's global error handler (`report`), which is where the app logs what it hears. A page that is told nothing and shows nothing of it is the failure this is for. The next nudge asks
// again, and a turn that runs ends it. A page whose own listener throws is not that: it is said, and the others are told.
//
// THE PLATFORM'S FUNCTIONS. A function of the platform (`queueMicrotask`, `setTimeout`, `crypto.randomUUID`, a method of the document or of the window) is refused by the engine when it is called on an object that is not the page's own ("Illegal invocation"), and
// `deps.schedule(task)` calls a member of `deps` on `deps`. So none is stored as a member and called through it: each is called as itself, inside a function of this module's own, where `this` is nobody's.
//
// WHO IS HEARD. Only what the host emitted: Wails names the window that emitted an event (`sender`), empty when the host did, and an event of this name that has a sender was emitted by a window or by a plugin's code, which says nothing of the host's history.

/** The host's event, `graphquery.Nudge`: a token and flags, or nothing at all for the pages of a browser. */
export const GRAPH_WATCH_CHANGED = 'resource/graph-watch/changed';

/** How long after a refusal, or after the host let go of a watch, the host is asked again, and the longest wait between two asks. */
const RETRY_FIRST_MS = 1000;
const RETRY_CEILING_MS = 30_000;

/** How long a watch must be kept, after the host let go of one for room, before the next time the host does counts as the first again. */
const CALM_MS = RETRY_CEILING_MS;

/** How many watches are read at once: browser pages share eight call places at the host, and a read that waits for one is refused. */
const READS_AT_ONCE = 2;

/** How many pages of one delta a read follows before it takes the watch again. */
const PAGES_PER_READ = 4;

/** The codes of the host that say a refusal will not pass by waiting: the connection may not be read, has no history, or the window was retired. */
const PERMANENT_CODES: ReadonlySet<string> = new Set(['FORBIDDEN', 'UNAUTHORIZED', 'NOT_FOUND', 'INVALID_REQUEST']);

/** The codes that say the host is busy or cannot answer now: the read is owed to the next nudge. */
const BUSY_CODES: ReadonlySet<string> = new Set(['RESOURCE_LIMIT', 'UNAVAILABLE']);

/** How many tokens of watches the host let go of a page remembers for an ask that is not answered yet: a notice can come before the answer to the ask it is about. */
const LOST_REMEMBERED = 256;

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
   * host is asked to tell the window once for every connection followed, whoever follows it, and stops being asked when the last page stops. The listener is called once, with every flag it asked for, when the host grants the watch.
   */
  readonly onChange: (target: GraphHistoryFollowed | undefined, listener: (change: GraphHistorySignal) => void, options?: GraphHistoryFollowOptions) => () => void;
  /** Calls `listener` with whether the page is told of changes of the connection now, and each time that changes. Whether it is live is false until the host has granted the watch of a page that follows it, with data for a page that reads data. Answers the function that stops it. */
  readonly onLive: (target: GraphHistoryFollowed | undefined, listener: (live: boolean) => void) => () => void;
};

/** What the window's listeners and watches come to: a test that follows and stops 100 times asks that it is none. */
export type GraphHistoryFollowerStats = { readonly listeners: number; readonly watches: number; readonly attached: boolean };

/** What the watcher is made over: the host's calls, its event, and the parts of the page it is bound to. A test gives a stand-in for each. */
export type GraphHistoryFollowerDeps = {
  readonly watch: (request: GraphWatchRequest) => Promise<GraphWatch>;
  readonly unwatch: (token: string) => Promise<void>;
  /** Reads what a watch says changed after a cursor. It resolves nothing when the host knows no such watch, as it answers a token that it does not know, and is refused for any other cause. */
  readonly next: (token: string, cursor: string) => Promise<GraphWatchDelta | undefined>;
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

/** A watch of the host: asked for with data or without, and, once granted, its token and the cursor the follower holds for it. */
type Held = {
  readonly data: boolean;
  token?: string;
  /** Where the host is asked to read from next: the cursor the watch was granted with, and then the one of the last read. */
  cursor: string;
  /** Something was told to the pages, or came while the document was hidden, since the cursor: a read from it can tell what a page has already read. */
  dirty: boolean;
  dead: boolean;
};

type Entry = {
  readonly key: string;
  readonly target: GraphHistoryFollowed | undefined;
  readonly listeners: Set<Listener>;
  readonly watchers: Set<(live: boolean) => void>;
  /** The watch the host granted. */
  watch: Held | undefined;
  /** The watch that was asked and not granted yet. */
  taking: Held | undefined;
  /** How many asks in a row were refused, and how many times in a row the host let go of the watch for room; the function that cancels the next ask, which waits; and the one that ends the half minute after which the second count starts again. */
  refusals: number;
  losses: number;
  retry: (() => void) | undefined;
  calm: (() => void) | undefined;
  /** The host refused the watch for good (not permitted, no history, the owner retired): it is asked again only when a page asks again, or the page is shown again. */
  refused: boolean;
  /** A read of the watch is under way, and another was asked for while it was. */
  reading: boolean;
  again: boolean;
  live: boolean;
};

const GLOBAL = '*';

const keyOf = (target: GraphHistoryFollowed | undefined): string => (target === undefined ? GLOBAL : JSON.stringify([target.pluginID, target.connectionID]));

/** What the host's payload says: the watch it is about, empty for the nudge that reaches every page, what changed, and, for a watch that no longer exists, why. */
type Nudge = { readonly token: string; readonly flags: Flags; readonly ended: string | undefined };

function readNudge(payload: unknown): Nudge | undefined {
  if (typeof payload !== 'object' || payload === null || Array.isArray(payload)) {
    return undefined;
  }

  const { token, data, recording, record, ended } = payload as Record<string, unknown>;
  if ((token !== undefined && typeof token !== 'string') || (ended !== undefined && typeof ended !== 'string')) {
    return undefined;
  }

  return {
    token: token ?? '',
    flags: { data: data === true, recording: recording === true, record: record === true },
    ended: ended === undefined || ended === '' ? undefined : ended,
  };
}

/** What a read says changed, as the three flags a page is told: a change of what the watch follows, or a reset, is data, and the state is what it says. */
function flagsOf(delta: GraphWatchDelta, data: boolean): Flags {
  const changed = delta.more || delta.reset !== undefined || delta.nodes.length > 0 || delta.edges.length > 0 || delta.keys.length > 0 || delta.runs.length > 0;
  return { data: data && changed, recording: delta.state.recording, record: delta.state.record };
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
  // Watches are let go while the page is not shown (`pagehide`): a page that is hidden by the back button keeps its listeners and takes the watches again when it is shown.
  let released = false;
  // The tokens of watches the host said it let go of that the page holds no watch of yet: the notice can come before the answer to the ask that took it.
  const lostSeen = new Set<string>();

  const hidden = (): boolean => deps.document.visibilityState === 'hidden';

  const letGo = (token: string): void => {
    deps.unwatch(token).catch(() => undefined);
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
    // The watch the host holds serves a page that reads only when it has data.
    const granted = entry.watch?.token !== undefined && (entry.watch.data || !wantsData(entry));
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

  /** Pages that cannot be told are not live, and say so for as long as it lasts; the failure is said once for that long, and not for every nudge that comes after it. */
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

  /** Asks the platform for a turn of the event loop that tells the pages what is pending. */
  const schedule = (): void => {
    if (scheduled) {
      return;
    }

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
  };

  const tell = (listener: Listener, flags: Flags): void => {
    const own: Flags = { data: flags.data && listener.data, recording: flags.recording, record: flags.record };
    if (!own.data && !own.recording && !own.record) {
      return;
    }

    const { pending } = listener;
    listener.pending = { data: (pending?.data ?? false) || own.data, recording: (pending?.recording ?? false) || own.recording, record: (pending?.record ?? false) || own.record };
    schedule();
  };

  /** Tells every page of the entry, with the flags it asked for. */
  const tellAll = (entry: Entry, flags: Flags): void => {
    for (const listener of entry.listeners) {
      tell(listener, flags);
    }
  };

  /** Tells every page of the entry once, with everything it asked for: it may have missed what came while it was hidden, frozen, cut off, or before the host began to tell it. */
  const tellEverything = (entry: Entry): void => {
    for (const listener of entry.listeners) {
      listener.pending = undefined;
      tell(listener, EVERYTHING);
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
    for (const held of [entry.watch, entry.taking]) {
      if (held !== undefined) {
        held.dead = true;
        if (held.token !== undefined) {
          letGo(held.token);
        }
      }
    }

    entry.watch = undefined;
    entry.taking = undefined;
    entry.losses = 0;
    entry.calm?.();
    entry.calm = undefined;
    entry.refused = false;
    stopWaiting(entry);
  };

  /** Asks again later: after a wait that is a second the first time and twice as long each time, up to half a minute, and not while the page is hidden, when it is asked as soon as the page is shown again. Nothing is asked for a page that is gone or that nobody follows. */
  const askLater = (entry: Entry, count: 'refusals' | 'losses', ask: () => void): void => {
    if (released || entry.listeners.size === 0 || entry.retry !== undefined || hidden()) {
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

  /** What the host is asked: the state of the connection the entry follows, and its data when a page reads it. For the page that follows every connection the state names none, and there is no data. */
  const requestFor = (entry: Entry, data: boolean): GraphWatchRequest => {
    const { target } = entry;
    if (target === undefined) {
      return { state: { pluginID: '', connection: '' }, load: deps.load, replaces: '' };
    }

    const state = { pluginID: target.pluginID, connection: target.connectionID };
    return data ? { changes: { connections: [{ pluginID: target.pluginID, connection: target.connectionID }] }, state, load: deps.load, replaces: '' } : { state, load: deps.load, replaces: '' };
  };

  /** Makes the host's watch what the page asks: one with data when a page reads, and one at all while a page follows. */
  const reconcile = (entry: Entry): void => {
    if (released || entry.listeners.size === 0 || entry.refused) {
      return;
    }

    const data = wantsData(entry);
    const satisfied = (held: Held | undefined): boolean => held !== undefined && (held.data || !data);
    if (satisfied(entry.taking) || (entry.taking === undefined && satisfied(entry.watch))) {
      return;
    }

    entry.retry?.();
    entry.retry = undefined;
    const next: Held = { data, cursor: '', dirty: false, dead: false };
    entry.taking = next;
    deps.watch(requestFor(entry, data)).then(
      (granted) => {
        if (next.dead || entry.taking !== next) {
          letGo(granted.token);
          return;
        }

        if (lostSeen.delete(granted.token)) {
          // The host let go of it before the page read the answer, and said so: there is nothing to let go of, and it is asked for again like any other that was let go of.
          entry.taking = undefined;
          refresh(entry);
          askLater(entry, 'losses', () => {
            reconcile(entry);
          });
          return;
        }

        const previous = entry.watch;
        next.token = granted.token;
        next.cursor = granted.cursor;
        entry.taking = undefined;
        entry.watch = next;
        entry.refusals = 0;
        if (previous?.token !== undefined) {
          letGo(previous.token);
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
          // The host takes what it tells a window against when it grants the watch, so what changed since the page first read is never told otherwise.
          tellEverything(entry);
        }
      },
      (error: unknown) => {
        if (entry.taking !== next) {
          return;
        }

        entry.taking = undefined;
        refresh(entry);
        if (PERMANENT_CODES.has(parseAppError(error).code ?? '')) {
          entry.refused = true;
          return;
        }

        askLater(entry, 'refusals', () => {
          reconcile(entry);
        });
      },
    );
  };

  /** Drops the watch the host let go of, or does not know: it is gone there, so there is nothing to let go of, and the page asks for it again after a wait that grows each time the host does it again within half a minute. */
  const lose = (entry: Entry, held: Held): void => {
    held.dead = true;
    entry.watch = undefined;
    entry.calm?.();
    entry.calm = undefined;
    refresh(entry);
    askLater(entry, 'losses', () => {
      reconcile(entry);
    });
  };

  /** The host let go of a watch of this window, and names it: it is gone there. A token that no watch of the page holds is remembered for the answer that may be on its way. */
  const ended = (token: string): void => {
    lostSeen.add(token);
    for (const entry of [...entries.values()]) {
      const held = entry.watch;
      if (held?.token === token && lostSeen.delete(token)) {
        lose(entry, held);
      }
    }

    while (lostSeen.size > LOST_REMEMBERED) {
      const oldest = lostSeen.values().next();
      if (oldest.done === true) {
        break;
      }

      lostSeen.delete(oldest.value);
    }
  };

  /**
   * Reads what the watch of the entry says changed after the cursor the follower holds, and tells the pages what it says: a change, a reset, or a flag of the state. A read that says nothing tells nobody. It is not made while the document is hidden. A watch the host does
   * not know is dropped like one it let go of; a read that is refused tells the pages everything, which is what they would read anyway.
   */
  const read = async (entry: Entry): Promise<void> => {
    if (entry.watch?.token === undefined || released || hidden()) {
      return;
    }

    if (entry.reading) {
      entry.again = true;
      return;
    }

    entry.reading = true;
    try {
      await readPages(entry);
    } finally {
      entry.reading = false;
    }

    // Cleared on every way out of a read, so that a watch that died or was lost leaves none owed.
    const again = entry.again;
    entry.again = false;
    if (again) {
      await read(entry);
    }
  };

  /** How many reads are in flight, and the reads that wait for one to end: at most `READS_AT_ONCE` run, whatever the number of watches. */
  let inFlight = 0;
  const queued: Array<() => void> = [];
  const takeTurn = async (): Promise<void> => {
    if (inFlight < READS_AT_ONCE) {
      inFlight += 1;
      return;
    }

    await new Promise<void>((resolve) => {
      queued.push(resolve);
    });
  };

  const endTurn = (): void => {
    const next = queued.shift();
    if (next === undefined) {
      inFlight -= 1;
    } else {
      next();
    }
  };

  /**
   * One read of the watch: its pages, up to `PAGES_PER_READ`, are read without telling, and the page is told once at the end. A delta that is longer than that takes the watch again, which tells its pages everything when it is granted. A read that the host
   * refuses as busy keeps the cursor and is owed to the next nudge: nothing is told and no timer is armed.
   */
  const readPages = async (entry: Entry): Promise<void> => {
    const held = entry.watch;
    if (held?.token === undefined) {
      return;
    }

    await takeTurn();
    try {
      let told: Flags = { data: false, recording: false, record: false };
      for (let page = 1; ; page++) {
        if (released || hidden() || held.dead || entry.watch !== held || held.token === undefined) {
          return;
        }

        const delta = await deps.next(held.token, held.cursor);
        if (held.dead || entry.watch !== held) {
          return;
        }

        if (delta === undefined) {
          lose(entry, held);
          return;
        }

        held.cursor = delta.cursor === '' ? held.cursor : delta.cursor;
        held.dirty = delta.more;
        const flags = flagsOf(delta, held.data);
        told = { data: told.data || flags.data, recording: told.recording || flags.recording, record: told.record || flags.record };
        if (!delta.more) {
          break;
        }

        if (page >= PAGES_PER_READ) {
          // Too long to follow: the watch is taken again, and its pages are told everything when it is granted.
          held.dead = true;
          letGo(held.token);
          entry.watch = undefined;
          refresh(entry);
          reconcile(entry);
          return;
        }
      }

      tellAll(entry, told);
    } catch (error) {
      if (held.dead || entry.watch !== held) {
        return;
      }

      if (!BUSY_CODES.has(parseAppError(error).code ?? '')) {
        tellEverything(entry);
      }
    } finally {
      endTurn();
    }
  };

  /** Reads every watch, as a page that was away, or cut off, must: what it says changed is told, once, and nothing is told for a watch that says nothing. */
  const catchUp = (): void => {
    void Promise.all([...entries.values()].map(read)).then(schedule, schedule);
  };

  const onSignal = (event: HistoryEvent): void => {
    // Only what the host emitted is heard: a window, or a plugin's code, can emit an event of this name, and Wails names the window that did.
    if (event.sender !== undefined && event.sender !== '') {
      return;
    }

    const nudge = readNudge(event.data);
    if (nudge === undefined) {
      return;
    }

    if (nudge.token === '') {
      // The nudge that reaches every page says nothing of which watch, so each is read.
      for (const entry of [...entries.values()]) {
        if (entry.watch !== undefined) {
          entry.watch.dirty = true;
          void read(entry).then(schedule, schedule);
        }
      }

      return;
    }

    if (nudge.ended !== undefined) {
      ended(nudge.token);
      return;
    }

    for (const entry of [...entries.values()]) {
      if (entry.watch?.token === nudge.token) {
        entry.watch.dirty = true;
        tellAll(entry, nudge.flags);
      }
    }
  };

  const onVisibility = (): void => {
    if (hidden()) {
      // A page that is hidden holds no timer: what waits is asked again when it is shown.
      for (const entry of entries.values()) {
        entry.retry?.();
        entry.retry = undefined;
        entry.calm?.();
        entry.calm = undefined;
      }

      return;
    }

    catchUp();
    // An ask that was due while the page was hidden was not made, and a refusal that was final is asked again now that the page is shown.
    for (const entry of [...entries.values()]) {
      entry.refused = false;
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

  /** Takes every watch again: the page is shown again from the back button. Each page is told when its watch is granted. */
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
      catchUp();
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
      entry = { key, target, listeners: new Set(), watchers: new Set(), watch: undefined, taking: undefined, refusals: 0, losses: 0, retry: undefined, calm: undefined, refused: false, reading: false, again: false, live: false };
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
      entry.refused = false;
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
      watches: [...entries.values()].reduce((count, entry) => count + (entry.watch === undefined ? 0 : 1) + (entry.taking === undefined ? 0 : 1), 0),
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
    watch: async (request) => Watch(request),
    unwatch: async (token) => {
      await Unwatch(token);
    },
    next: async (token, cursor) => {
      try {
        return await WatchNext(token, cursor);
      } catch (error) {
        // The host answers a token that it does not know, and one that another window holds, with the same words: the watch is not this window's any more.
        if (parseAppError(error).code === 'NOT_FOUND') {
          return undefined;
        }

        throw error;
      }
    },
    listen: (handler) =>
      Events.On(GRAPH_WATCH_CHANGED, ({ data, sender }) => {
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
