import { addressKey } from '@omniviewdev/runtime/ui/v2';
import type { ResourceAddress } from '@omniviewdev/runtime/models';
import { normalised } from './diagnostic';

// What the Graph pages of one window remember between them, for as long as the window lives (nothing is kept across a restart): the resources that were centred, which the first open of the next tab offers, and the statements that were run, which the Query
// view offers again. It is made once for the window (`createGraphPage`) and holds nothing the history says is current: it is about what was seen. It lives in the window's memory only: it is never written to a tab's state, a route or the disk, and it is
// gone when the window is.

/** The most statements remembered as run, for the window. */
export const RECENT_STATEMENTS = 20;

/** The most resources remembered as centred, for one connection. */
export const RECENT_MOST = 8;

/** A resource that was centred: its address, and the host's key for it, which says whether it is one already remembered. */
export type Recent = { readonly address: ResourceAddress; readonly addressKey: string };

/** The window's memory. `connection` is the key the page makes of a plugin and a connection of it. */
export type WindowMemory = {
  /** The statements that were run in the window, whichever Graph page ran them. A statement is the text a person typed, and only that: no answer is kept. */
  readonly statements: {
    /** The statements, the latest first, each once (by its text with line breaks as line feeds). The same list is answered until another is run or the list is cleared. */
    readonly list: () => readonly string[];
    /** A statement was run: it goes first, and is not listed twice. The oldest is dropped past `RECENT_STATEMENTS`. Space alone is no statement. */
    readonly ran: (text: string) => void;
    /** Forgets every statement. */
    readonly clear: () => void;
    /** Tells `listener` whenever the list changes. */
    readonly subscribe: (listener: () => void) => () => void;
  };
  /** The resources of the connection that were centred, the latest first. The same list is answered until another is centred. */
  readonly recent: (connection: string) => readonly Recent[];
  /** A resource was centred: it goes first, and is not listed twice. */
  readonly centred: (connection: string, address: ResourceAddress) => void;
};

const NONE: readonly Recent[] = Object.freeze([]);
const NONE_RAN: readonly string[] = Object.freeze([]);

export function createWindowMemory(): WindowMemory {
  const recent = new Map<string, readonly Recent[]>();
  let ran: readonly string[] = NONE_RAN;
  const listeners = new Set<() => void>();
  const changed = (next: readonly string[]): void => {
    ran = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  return {
    statements: {
      list: () => ran,
      ran: (text) => {
        const held = normalised(text);
        if (held.trim() !== '' && ran[0] !== held) {
          changed(
            [held, ...ran.filter((statement) => statement !== held)].slice(0, RECENT_STATEMENTS),
          );
        }
      },
      clear: () => {
        if (ran.length > 0) {
          changed(NONE_RAN);
        }
      },
      subscribe: (listener) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
    },
    recent: (connection) => recent.get(connection) ?? NONE,
    centred: (connection, address) => {
      const key = addressKey(address);
      const held = recent.get(connection) ?? NONE;
      // An address the host would not write a key for is not a resource to offer again.
      if (key === undefined || held[0]?.addressKey === key) {
        return;
      }

      recent.set(
        connection,
        [{ address, addressKey: key }, ...held.filter((entry) => entry.addressKey !== key)].slice(
          0,
          RECENT_MOST,
        ),
      );
    },
  };
}
