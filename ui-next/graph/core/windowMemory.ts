import { addressKey } from '@omniviewdev/runtime/ui/v2';
import type { ResourceAddress } from '@omniviewdev/runtime/models';

// What the Graph pages of one window remember between them, for as long as the window lives (nothing is kept across a restart): the resources that were centred, which the first open of the next tab offers. It is made once for the window (`createGraphPage`)
// and holds nothing the history says is current: it is about what was seen.

/** The most resources remembered as centred, for one connection. */
export const RECENT_MOST = 8;

/** A resource that was centred: its address, and the host's key for it, which says whether it is one already remembered. */
export type Recent = { readonly address: ResourceAddress; readonly addressKey: string };

/** The window's memory. `connection` is the key the page makes of a plugin and a connection of it. */
export type WindowMemory = {
  /** The resources of the connection that were centred, the latest first. The same list is answered until another is centred. */
  readonly recent: (connection: string) => readonly Recent[];
  /** A resource was centred: it goes first, and is not listed twice. */
  readonly centred: (connection: string, address: ResourceAddress) => void;
};

const NONE: readonly Recent[] = Object.freeze([]);

export function createWindowMemory(): WindowMemory {
  const recent = new Map<string, readonly Recent[]>();
  return {
    recent: (connection) => recent.get(connection) ?? NONE,
    centred: (connection, address) => {
      const key = addressKey(address);
      const held = recent.get(connection) ?? NONE;
      // An address the host would not write a key for is not a resource to offer again.
      if (key === undefined || held[0]?.addressKey === key) {
        return;
      }

      recent.set(connection, [{ address, addressKey: key }, ...held.filter((entry) => entry.addressKey !== key)].slice(0, RECENT_MOST));
    },
  };
}
