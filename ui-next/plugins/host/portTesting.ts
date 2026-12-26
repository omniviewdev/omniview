import { vi } from 'vitest';
import type { TunnelFeed } from './portEnds';
import type { LedgerDeps } from './portLedger';

// Test support for the forwards a window counts (`portLedger.ts`): the host's word that a forward is closed, and the window's word on which plugins run, as a test controls them, in the order the test chooses. Nothing in the
// product imports this file.

/** How many listeners each of the two feeds has. */
export type Listening = { readonly closed: number; readonly plugins: number };

export type LedgerWorld = {
  /** What the ledger is given. A plugin runs until `stopped` says it does not. */
  readonly deps: LedgerDeps;
  /** The listeners each feed has now: none while nothing is counted. */
  readonly listening: () => Listening;
  /** The subscriptions each feed has had in all, those that were removed too: a feed that is listened to again is a subscription more. */
  readonly subscribed: () => Listening;
  /** The host says it closed the forward with this id. */
  readonly closed: (sessionId: string) => void;
  /** A plugin stops running, and the window's store says so. */
  readonly stopped: (plugin: string) => void;
  /** What the host's list says of each forward: running, unless the test says a state, or `null` for one it does not list. */
  readonly states: Map<string, string | null>;
  /** The connections the window's store says are gone, and its word that something changed. */
  readonly disconnect: (connection: string) => void;
  readonly list: ReturnType<typeof vi.fn<TunnelFeed['list']>>;
  /** How many listen to the connections, and whether the window can be seen. */
  readonly window: { connections: number; visible: boolean };
  /** The forwards the host's list names. */
  readonly listed: Set<string>;
};

export function ledgerWorld(): LedgerWorld {
  const closedListeners = new Set<(sessionId: string) => void>();
  const pluginListeners = new Set<() => void>();
  const gone = new Set<string>();
  const states = new Map<string, string | null>();
  const listed = new Set<string>();
  const away = new Set<string>();
  const connectionListeners = new Set<() => void>();
  const window = { connections: 0, visible: true };
  const list = vi.fn<TunnelFeed['list']>(async () => [...listed].flatMap((id) => {
    const state = states.get(id) ?? 'ACTIVE';
    return states.get(id) === null ? [] : [{ id, state }];
  }));
  const made = { closed: 0, plugins: 0 };
  return {
    states,
    list,
    window,
    listed,
    disconnect: (connection) => {
      away.add(connection);
      for (const listener of [...connectionListeners]) {
        listener();
      }
    },
    deps: {
      tunnels: {
        list,
        connected: (_, connection) => !away.has(connection),
        onConnections: (listener) => {
          connectionListeners.add(listener);
          window.connections = connectionListeners.size;
          return () => {
            connectionListeners.delete(listener);
            window.connections = connectionListeners.size;
          };
        },
        visible: () => window.visible,
      },
      onClosed: (listener) => {
        made.closed += 1;
        closedListeners.add(listener);
        return () => {
          closedListeners.delete(listener);
        };
      },
      plugins: {
        running: (plugin) => !gone.has(plugin),
        subscribe: (listener) => {
          made.plugins += 1;
          pluginListeners.add(listener);
          return () => {
            pluginListeners.delete(listener);
          };
        },
      },
    },
    listening: () => ({ closed: closedListeners.size, plugins: pluginListeners.size }),
    subscribed: () => ({ ...made }),
    closed: (sessionId) => {
      for (const listener of [...closedListeners]) {
        listener(sessionId);
      }
    },
    stopped: (plugin) => {
      gone.add(plugin);
      for (const listener of [...pluginListeners]) {
        listener();
      }
    },
  };
}
