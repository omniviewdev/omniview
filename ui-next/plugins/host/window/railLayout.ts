import { PluginManager } from '@omniviewdev/runtime/api';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import { inventoryEvents } from './extensionWindow';

// The order of the window's rail is the HOST's (`backend/pkg/plugin/rail`): one order for every window, kept across restarts, in which a plugin that is new takes the place after the others and one that is
// updated or reinstalled keeps its own. This is the window's side of it, and it decides none of it: the window reads the order, says what the person did (a plugin dropped before another, taken off the rail
// or put back) and draws what it is told. Framework-free like `pluginStore.ts`: `PluginHostScreen` reads it through `useSyncExternalStore`, and the host's calls are injected, so every rule here is a test with no host.

/** The host's word that the order changed, or may have: a plugin was placed, moved, hidden or shown (`EventRailChanged`). */
export const RAIL_CHANGED_EVENT = 'plugin/rail_changed';

/** The place of one plugin on the rail: the host's `rail.Entry`. */
export type RailPlace = {
  readonly id: string;
  /** The person took the plugin off the rail. It keeps its place, and the rail's overflow menu lists it. */
  readonly hidden: boolean;
};

export type RailLayoutState = {
  /** `loading` until the host has answered once, `failed` when it could not (the window then draws the plugins in the order they declare, and asks again when the host says the order changed). */
  readonly status: 'loading' | 'ready' | 'failed';
  /** Every place the host keeps, in order. It names plugins that are not installed now too: the window draws the ones it has an interface of. */
  readonly places: readonly RailPlace[];
};

/** What the window is told of the order, and what it can say of it: `PluginHost` draws the rail from it. */
export type RailControls = {
  readonly status: RailLayoutState['status'];
  /** The plugins the person took off the rail. */
  readonly hidden: ReadonlySet<string>;
  /** An entry was dropped before another (none: last). */
  readonly onMove: (id: string, before: string | undefined) => void;
  /** An entry was taken off the rail, or put back. */
  readonly onHide: (id: string, hidden: boolean) => void;
};

/** The host's calls and the events that say its order changed, as this reads them. */
export type RailClient = {
  readonly read: () => Promise<readonly RailPlace[]>;
  /** `before` is empty for last, as the host reads it. */
  readonly move: (id: string, before: string) => Promise<readonly RailPlace[]>;
  readonly hide: (id: string, hidden: boolean) => Promise<readonly RailPlace[]>;
  /** Calls the listener when the order changed or may have (the host said so, or the events connection came back). Answers the function that stops it. */
  readonly onChanged: (listener: () => void) => () => void;
};

const NO_PLACES: readonly RailPlace[] = [];

/**
 * The places after `id` was dropped before `before` (none: last). The host's rule (`backend/pkg/plugin/rail`, `moved`) applied at once, so that the rail shows the drop in the frame it is made in; the host's
 * answer then replaces it. A place the order does not hold changes nothing, as the host refuses it.
 */
export function moved(
  places: readonly RailPlace[],
  id: string,
  before: string | undefined,
): readonly RailPlace[] {
  const place = places.find((one) => one.id === id);
  if (
    place === undefined ||
    id === before ||
    (before !== undefined && !places.some((one) => one.id === before))
  ) {
    return places;
  }

  const rest = places.filter((one) => one !== place);
  const at = before === undefined ? rest.length : rest.findIndex((one) => one.id === before);
  const next = [...rest.slice(0, at), place, ...rest.slice(at)];
  return next.every((one, index) => one === places[index]) ? places : next;
}

/** The places with the visibility of `id` set. A place the order does not hold, and one that is so already, change nothing. */
export function shown(
  places: readonly RailPlace[],
  id: string,
  hidden: boolean,
): readonly RailPlace[] {
  const at = places.findIndex((place) => place.id === id);
  if (at < 0 || places[at]?.hidden === hidden) {
    return places;
  }

  return places.map((place, index) => (index === at ? { id, hidden } : place));
}

const sameAs = (a: readonly RailPlace[], b: readonly RailPlace[]): boolean =>
  a.length === b.length &&
  a.every((place, index) => place.id === b[index]?.id && place.hidden === b[index].hidden);

export type RailLayoutStore = {
  readonly getSnapshot: () => RailLayoutState;
  readonly subscribe: (listener: () => void) => () => void;
  /** Reads the order, and again each time the host says it changed; answers the function that stops. Starts nothing twice for one window: the caller starts it once the host can answer. */
  readonly start: () => () => void;
  /** The person dropped an entry before another (none: last): the rail shows it at once, and the host keeps it. */
  readonly move: (id: string, before: string | undefined) => void;
  /** The person took an entry off the rail, or put it back. */
  readonly setHidden: (id: string, hidden: boolean) => void;
};

/**
 * The window's copy of the host's order. What the person does is shown at once and sent to the host, one call at a time and in the order it was done; the host's answer to the last of them is what stays (an
 * answer that has a later change of the person's behind it would put the rail back for a moment, so it waits). A change the host refused, or could not keep, is told to `fail` and the order is read again.
 * Something else that moves the order (another window, a plugin installed) arrives as the host's event and is read again, with one read on its way at a time.
 */
export function createRailLayout(
  client: RailClient,
  fail: (message: string, error: unknown) => void = () => undefined,
): RailLayoutStore {
  let state: RailLayoutState = { status: 'loading', places: NO_PLACES };
  const listeners = new Set<() => void>();
  let running = 0;
  let reading = false;
  let again = false;
  // What the person has changed so far, and how many of the changes are on their way to the host.
  let changes = 0;
  let sending = 0;
  // A read whose answer was not shown because a change was on its way, or was made: the host may have said more since, and nothing else would ask again.
  let stale = false;
  let queue: Promise<void> = Promise.resolve();

  const publish = (status: RailLayoutState['status'], next: readonly RailPlace[]): void => {
    const places = sameAs(next, state.places) ? state.places : next;
    if (status === state.status && places === state.places) {
      return;
    }

    state = { status, places };
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const read = async (): Promise<void> => {
    if (reading) {
      again = true;
      return;
    }

    reading = true;
    try {
      do {
        again = false;
        const asked = changes;
        try {
          const places = await client.read();
          // The person has changed the order since the question was asked, or is changing it: the host's answer to that change is the one to show.
          if (asked === changes && sending === 0) {
            publish('ready', places);
          } else {
            stale = true;
          }
        } catch (error) {
          fail('The order of the rail could not be read from the host', error);
          if (state.status === 'loading') {
            publish('failed', NO_PLACES);
          }
        }
      } while (again && running > 0);
    } finally {
      reading = false;
    }
  };

  const send = (change: () => Promise<readonly RailPlace[]>): void => {
    changes += 1;
    sending += 1;
    queue = queue.then(async () => {
      try {
        const places = await change();
        if (sending === 1) {
          publish('ready', places);
        }
      } catch (error) {
        fail('The order of the rail could not be changed', error);
        sending -= 1;
        stale = false;
        await read();
        return;
      }

      sending -= 1;
      if (sending === 0 && stale) {
        stale = false;
        await read();
      }
    });
  };

  return {
    getSnapshot: () => state,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    start: () => {
      running += 1;
      const stop = client.onChanged(() => {
        void read();
      });
      void read();
      let stopped = false;
      return () => {
        if (!stopped) {
          stopped = true;
          running -= 1;
          stop();
        }
      };
    },
    move: (id, before) => {
      const next = moved(state.places, id, before);
      if (next === state.places) {
        return;
      }

      publish('ready', next);
      send(async () => client.move(id, before ?? ''));
    },
    setHidden: (id, hidden) => {
      const next = shown(state.places, id, hidden);
      if (next === state.places) {
        return;
      }

      publish('ready', next);
      send(async () => client.hide(id, hidden));
    },
  };
}

const placesOf = (layout: {
  readonly entries: ReadonlyArray<{ readonly id: string; readonly hidden: boolean }>;
}): readonly RailPlace[] => layout.entries.map(({ id, hidden }) => ({ id, hidden }));

/** The host's own: the runtime's calls and events. The order is read again when a plugin is installed, updated or turned on or off (a plugin new to the order is placed when the host is asked) and when the events connection comes back. */
export const hostRailClient: RailClient = {
  read: async () => placesOf(await PluginManager.GetRailLayout()),
  move: async (id, before) => placesOf(await PluginManager.MoveRailEntry(id, before)),
  hide: async (id, hidden) => placesOf(await PluginManager.SetRailEntryHidden(id, hidden)),
  onChanged: (listener) => {
    const stops = [
      ...[...inventoryEvents, RAIL_CHANGED_EVENT].map((name) => Events.On(name, listener)),
      onEventsReconnect(listener),
    ];
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  },
};
