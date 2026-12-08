import { faceOf, parseStatus, sameFace, type WkPerfFace, type WkPerfLive, type WkPerfStatus } from './status';

// The window's copy of the host's recorder status (docs/development-wkperf.md, "The status bar"). The host tells it by an event, and only when what the bar draws changes or while a window shows the detail, so nothing here is
// read on a timer but the one ask that keeps the detail coming while it is on screen.

/** How often a window that shows the detail asks the host to keep it coming. The host's lease is eight seconds, so a missed ask is not the end of it, and the ask is rarer than the events it keeps. */
export const WATCH_INTERVAL_MS = 5000;

/** What the store needs of the host: its status events, its status, a lease on the detail for this window, and the two things the detail asks of it. The window's own runtime is the one implementation (`host.ts`); a test gives another. */
export type WkPerfHost = {
  /** Calls `listener` with the payload of each status event. Answers the function that stops it. */
  readonly onStatus: (listener: (data: unknown) => void) => () => void;
  /** The host's status now. */
  readonly status: () => Promise<unknown>;
  /** The host's status now, and a lease on the detail for the window named: the host keeps it coming for the next few seconds. */
  readonly watch: (window: string) => Promise<unknown>;
  /** The window stopped showing the detail: its lease ends at once. */
  readonly unwatch: (window: string) => Promise<void>;
  /** Shows the trace file in the system's file manager. */
  readonly revealTrace: () => Promise<void>;
  /** Puts text on the clipboard; whether it did. */
  readonly copy: (text: string) => Promise<boolean>;
};

/** The marks the window writes to the trace when it shows the detail and when it stops: the detail costs the page a little work each second, and an analysis can leave that stretch out. */
export const PANEL_OPEN = 'wkperf.panel.open';
export const PANEL_CLOSE = 'wkperf.panel.close';

type Listener = () => void;

/** A store a component reads with `useSyncExternalStore`. */
export type WkPerfFeed<T> = {
  readonly subscribe: (listener: Listener) => () => void;
  readonly getSnapshot: () => T;
};

export type WkPerfStore = {
  /** What the host's boot script told the page; `undefined` when the host launched with no recorder. */
  readonly boot: WkPerfStatus | undefined;
  /** What the status bar draws. Its listeners are called only when that changes, so a status that changes only the detail does not render the bar. */
  readonly face: WkPerfFeed<WkPerfFace>;
  /** The newest status, for the detail. Its listeners are called for each status that arrives. */
  readonly detail: WkPerfFeed<WkPerfLive | undefined>;
  /** A window shows the detail: asks the host for it now and keeps asking, until the function it answers is called, which tells the host to stop. The trace gets a mark at each end. */
  readonly watch: () => () => void;
  /** Shows the trace in the file manager; whether the host did. */
  readonly revealTrace: () => Promise<boolean>;
  /** Copies the path of the trace; whether it was copied. */
  readonly copyTrace: () => Promise<boolean>;
};

/**
 * The store of one window. It listens to the host's events only while something reads it, and asks the host for its status when the first reader comes, because an event that came before the page loaded is not told again. With no recorder
 * (`boot` undefined) it has nothing to ask and nothing to listen to. `mark` writes a stage to the trace through the probe.
 */
export function createWkPerfStore(boot: WkPerfStatus | undefined, host: WkPerfHost, mark: (stage: string) => void = () => undefined): WkPerfStore {
  // The window's name to the host, which keeps a lease on the detail for each window that shows it.
  const windowId = `w${Math.random().toString(36).slice(2, 10)}`;
  let live: WkPerfLive | undefined;
  let face = faceOf(boot, undefined);
  const faceListeners = new Set<Listener>();
  const detailListeners = new Set<Listener>();
  let stopEvents: (() => void) | undefined;

  const tell = (listeners: ReadonlySet<Listener>) => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  // A status that is not one, or that is older than the one held, is dropped: an answer to an ask can arrive after the event that came later.
  const apply = (data: unknown) => {
    const next = parseStatus(data);
    if (next === undefined || (live !== undefined && next.seq <= live.seq)) {
      return;
    }

    live = next;
    const nextFace = faceOf(boot, next);
    if (!sameFace(face, nextFace)) {
      face = nextFace;
      tell(faceListeners);
    }

    tell(detailListeners);
  };

  // The host is asked for a status that is wanted, and a host that does not answer leaves the window with the one it has.
  const ask = (request: Promise<unknown>) => {
    request.then(apply, () => undefined);
  };

  const readers = () => faceListeners.size + detailListeners.size;
  const subscribeTo = (listeners: Set<Listener>) => (listener: Listener) => {
    if (boot === undefined) {
      return () => undefined;
    }

    listeners.add(listener);
    if (stopEvents === undefined) {
      stopEvents = host.onStatus(apply);
      ask(host.status());
    }

    return () => {
      listeners.delete(listener);
      if (readers() === 0) {
        stopEvents?.();
        stopEvents = undefined;
      }
    };
  };

  let watchers = 0;
  let stopAsking: (() => void) | undefined;
  const watch = () => {
    if (boot === undefined) {
      return () => undefined;
    }

    watchers += 1;
    if (watchers === 1) {
      mark(PANEL_OPEN);
      ask(host.watch(windowId));
      const timer = setInterval(() => {
        ask(host.watch(windowId));
      }, WATCH_INTERVAL_MS);
      stopAsking = () => {
        clearInterval(timer);
      };
    }

    let stopped = false;
    return () => {
      if (stopped) {
        return;
      }

      stopped = true;
      watchers -= 1;
      if (watchers === 0) {
        stopAsking?.();
        stopAsking = undefined;
        host.unwatch(windowId).catch(() => undefined);
        mark(PANEL_CLOSE);
      }
    };
  };

  return {
    boot,
    face: { subscribe: subscribeTo(faceListeners), getSnapshot: () => face },
    detail: { subscribe: subscribeTo(detailListeners), getSnapshot: () => live },
    watch,
    revealTrace: async () => {
      try {
        await host.revealTrace();
        return true;
      } catch {
        return false;
      }
    },
    copyTrace: async () => (boot === undefined ? false : host.copy(boot.trace)),
  };
}
