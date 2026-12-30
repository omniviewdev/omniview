import type { PortForwardEndReasonV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { endReasonOf, hasEnded, type EndFeed } from '../../../shell/panel/ports/ends';

// The count a window keeps of the forwards it has started (PF2, `portForward.ts`): how many a plugin holds in a connection, and how many the window holds in all, so that neither passes its cap. The host keeps no such count: a
// forward has no window owner (W-PF1), so the host cannot say how many this window started, and the count is the window's own, of the forwards started through the handles it gave its plugins. Another window counts its own, and so does
// a page that was reloaded: the cap is what one window and one page's life can ask, not what the host holds.
//
// A PLACE is taken at the call, synchronously, before the host is asked, so that a thousand calls made while the host is still answering take the cap's worth of places and the rest are refused at once. It is held while the forward
// lives and given back when the forward ends: when the start fails; when the forward's `stop` has closed it; when the host says that the forward is closed, whoever closed it (an event of the host's, which says nothing of a forward that
// ended on its own or whose plugin died); and when its plugin stops, which is the window's own store's to say (a plugin that stops takes its tunnels with it, and the host says nothing of it, so a plugin that crashed with forwards
// would hold places for ever and could not forward again). A forward whose tunnel ended on its own or whose connection was retired stays listed as stopped, and so counted, until it is closed: it is in the Ports tool, where it can be.
//
// The ledger listens to the host's closed events and to the window's plugins ONLY while it holds a place: the first place takes the two subscriptions and the last place gives them back, so that a window that forwards nothing has no
// listener on either.

/** What the window knows of whether a plugin runs: whether it does now, and when that may have changed. */
export type PluginPresence = {
  readonly running: (plugin: string) => boolean;
  readonly subscribe: (listener: () => void) => () => void;
};

/** The host's word that a forward is closed: calls `listener` with the id of each forward it closed, and answers the function that stops the calls. */
export type ClosedFeed = (listener: (sessionId: string) => void) => () => void;

/** What the ledger listens to. */
export type LedgerDeps = {
  readonly onClosed: ClosedFeed;
  readonly plugins: PluginPresence;
  readonly ends: EndFeed;
};

/** What a plugin may hold in one connection, and what the window may hold in all. */
export type Limits = { readonly connection: number; readonly window: number };

/** A place a forward holds. */
export type Place = {
  /** Says which forward the place is held for, once the host has answered the start, so that the host's word that it is closed gives the place back. A place that was given back holds nothing. `ended` is called once, when the window learns that the forward ended. */
  readonly hold: (sessionId: string, ended?: (reason: PortForwardEndReasonV1) => void) => void;
  /** Nobody is to be told of the end any more. */
  readonly forget: () => void;
  /** Gives the place back. Safe to call again: a place is given back once. */
  readonly release: () => void;
};

/** A place, or the cap that is full and the number of it. A connection's cap is said before the window's when both are full: it is the one a person can do something about. */
export type Taken =
  | { readonly kind: 'place'; readonly place: Place }
  | { readonly kind: 'full'; readonly scope: 'connection' | 'window'; readonly limit: number };

export type ForwardLedger = {
  /** Takes a place for a forward of `plugin` in `connection`, or says which cap is full. Counts at the call: nothing awaits. */
  readonly reserve: (plugin: string, connection: string) => Taken;
  /** What was asked to be forwarded and not heard of: the answer was lost, so it may be running (`portForward.ts`). The window's, as the count is. */
  readonly unheard: Set<string>;
};

/** What the ledger knows of a place that is taken. */
type Held = {
  readonly plugin: string;
  readonly connection: string;
  /** The plugin and the connection together, which a name cannot imitate. */
  readonly key: string;
  /** The forward the place is held for, once it is known. */
  session: string | undefined;
  /** Who is told of the forward's end, until it is told. */
  ended: ((reason: PortForwardEndReasonV1) => void) | undefined;
};

/** How the host says a forward ended. */
type Ended = Parameters<typeof endReasonOf>[0];

export function createForwardLedger(deps: LedgerDeps, limits: Limits): ForwardLedger {
  const places = new Set<Held>();
  const perConnection = new Map<string, number>();
  const bySession = new Map<string, Held>();
  /** What the host said of ids while a place did not yet know its own: a forward can be closed, or end, before the call that started it has heard that it started. */
  const early = new Map<string, 'closed' | Ended>();
  /** The places that do not yet know their id. */
  let unassigned = 0;
  let stopListening: (() => void) | undefined;

  const forgetEarly = (): void => {
    if (unassigned === 0) {
      early.clear();
    }
  };

  /** Says the end once. A forward that ended by itself keeps its place: the host lists it until it is closed. */
  const end = (held: Held, reason: PortForwardEndReasonV1): void => {
    const { ended } = held;
    held.ended = undefined;
    ended?.(reason);
  };

  const endedBy = (held: Held, how: Ended): void => {
    end(held, endReasonOf(how, deps.ends.connected(held.plugin, held.connection)));
  };

  const release = (held: Held, reason: PortForwardEndReasonV1): void => {
    if (!places.delete(held)) {
      return;
    }

    end(held, reason);

    const left = (perConnection.get(held.key) ?? 1) - 1;
    if (left === 0) {
      perConnection.delete(held.key);
    } else {
      perConnection.set(held.key, left);
    }

    if (held.session === undefined) {
      unassigned -= 1;
      forgetEarly();
    } else if (bySession.get(held.session) === held) {
      // A later place may hold the same id, which the host keeps one session of: it is not this one's to forget.
      bySession.delete(held.session);
    }

    if (places.size === 0) {
      stopListening?.();
      stopListening = undefined;
    }
  };

  const hold = (held: Held, session: string, ended: Held['ended']): void => {
    if (!places.has(held)) {
      // Its plugin stopped before the host answered.
      ended?.('plugin');
      return;
    }

    held.ended = ended;
    const told = early.get(session);
    if (told === 'closed') {
      release(held, 'stopped');
      return;
    }

    held.session = session;
    bySession.set(session, held);
    unassigned -= 1;
    forgetEarly();
    if (told !== undefined) {
      endedBy(held, told);
    }
  };

  const closed = (session: string): void => {
    const held = bySession.get(session);
    if (held !== undefined) {
      release(held, 'stopped');
    } else if (unassigned > 0) {
      early.set(session, 'closed');
    }
  };

  const heardEnd = ({ id, ...how }: Ended & { readonly id: string }): void => {
    const held = bySession.get(id);
    if (held !== undefined) {
      endedBy(held, how);
    } else if (unassigned > 0 && !early.has(id)) {
      early.set(id, how);
    }
  };

  /** After a gap in the events: one the host lists as ended has ended. One it does not list may be a plugin's that did not answer, and says nothing. */
  const caughtUp = async (): Promise<void> => {
    const asked = [...bySession.values()];
    try {
      const sessions = new Map(
        ((await deps.ends.list()) ?? []).flatMap((session) =>
          session === null ? [] : [[session.id, session] as const],
        ),
      );
      for (const held of asked) {
        const session = sessions.get(held.session ?? '');
        if (session !== undefined && hasEnded(session.state)) {
          endedBy(held, session);
        }
      }
    } catch (error) {
      console.warn('[ports] the forwards could not be read after the events came back', error);
    }
  };

  const changed = (): void => {
    for (const held of [...places]) {
      if (!deps.plugins.running(held.plugin)) {
        release(held, 'plugin');
      }
    }
  };

  /** Listens to the feeds. When one cannot be listened to, none is left listening: a failure takes nothing. */
  const listen = (): void => {
    const stops: Array<() => void> = [];
    const stop = () => {
      for (const each of stops) {
        each();
      }
    };

    try {
      stops.push(deps.onClosed(closed));
      stops.push(deps.plugins.subscribe(changed));
      stops.push(deps.ends.onEnded(heardEnd));
      stops.push(
        deps.ends.onReconnect(() => {
          void caughtUp();
        }),
      );
    } catch (error) {
      stop();
      throw error;
    }

    stopListening = stop;
  };

  return {
    unheard: new Set(),
    reserve: (plugin, connection) => {
      const key = JSON.stringify([plugin, connection]);
      if ((perConnection.get(key) ?? 0) >= limits.connection) {
        return { kind: 'full', scope: 'connection', limit: limits.connection };
      }

      if (places.size >= limits.window) {
        return { kind: 'full', scope: 'window', limit: limits.window };
      }

      // Before anything is counted, so that a feed that cannot be listened to leaves the counts as they were.
      if (places.size === 0) {
        listen();
      }

      const held: Held = { plugin, connection, key, session: undefined, ended: undefined };
      places.add(held);
      perConnection.set(key, (perConnection.get(key) ?? 0) + 1);
      unassigned += 1;
      return {
        kind: 'place',
        place: {
          hold: (session, ended) => {
            hold(held, session, ended);
          },
          forget: () => {
            held.ended = undefined;
          },
          release: () => {
            release(held, 'stopped');
          },
        },
      };
    },
  };
}
