import { vi } from 'vitest';
import type { EndFeed } from '../../../shell/panel/ports/ends';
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
  /** The host says a forward ended and was not closed. */
  readonly ended: (id: string, state: 'FAILED' | 'STOPPED', reason?: string) => void;
  /** The connections that are not connected. */
  readonly away: Set<string>;
  /** The window's events came back after a gap, and what the host lists then. */
  readonly reconnected: () => void;
  readonly list: ReturnType<typeof vi.fn<EndFeed['list']>>;
};

export function ledgerWorld(): LedgerWorld {
  const closedListeners = new Set<(sessionId: string) => void>();
  const pluginListeners = new Set<() => void>();
  const gone = new Set<string>();
  const away = new Set<string>();
  const endListeners = new Set<Parameters<LedgerDeps['ends']['onEnded']>[0]>();
  const reconnectListeners = new Set<() => void>();
  const list = vi.fn<EndFeed['list']>(async () => []);
  const made = { closed: 0, plugins: 0 };
  return {
    away,
    list,
    ended: (id, state, reason) => {
      for (const listener of [...endListeners]) {
        listener({ id, state, reason });
      }
    },
    reconnected: () => {
      for (const listener of [...reconnectListeners]) {
        listener();
      }
    },
    deps: {
      ends: {
        list,
        connected: (_, connection) => !away.has(connection),
        onEnded: (listener) => {
          endListeners.add(listener);
          return () => {
            endListeners.delete(listener);
          };
        },
        onReconnect: (listener) => {
          reconnectListeners.add(listener);
          return () => {
            reconnectListeners.delete(listener);
          };
        },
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
