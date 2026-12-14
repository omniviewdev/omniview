import type { PluginDataSnapshot, PluginDataSwap } from '@omniviewdev/runtime/ui/v2';
import type { LayoutBackend } from '../../page/columnLayout';
import { MAIN_WINDOW, type WindowState } from '../../shell/session/window';

// Where the host's own tables keep the columns a person chose: no plugin owns them, so they are not in a plugin's saved data. They are in a slot of the saved state the host's window service holds (`backend/window`: `GetState` and `SaveState`,
// persisted to `windows.json` in the instance's state root), the place the window's session, its notices and its scope choices already are, and the store over it is the one the plugins' lists have (`page/columnLayout`).
//
// ONE SLOT FOR THE HOST, in the main window's slots. A window's slots are its own (`SaveState(name, slot, json)`), and a window that is not the main one has no slot that the others read; the main window is the one name every window has and every
// window can name, so the slot is kept there and every window of the host, native or a browser's tab, reads and writes the same one: the choices follow a person's tabs into a window they tear off. What the service does not do is tell another window
// that a slot changed (the data of a plugin has an event for that, the window service has none): a window reads the slot when its store starts, and sees another window's later choice when it is next started or when it writes.
//
// A SWAP IS NOT ATOMIC. The runtime's saved data swaps over a revision in one call under the host's lock; the window service has only a read and a write. `swap` reads the slot again, compares what is there with the text the caller read, and writes only
// when they are the same: two windows that write in the few milliseconds between that read and that write can lose the earlier of the two choices. The store re-applies a write that loses to another on what is there now, so the case is one choice
// made twice in one round trip, by two people or two hands, and it is made again by the next.

/** The slot of the main window that holds the host's column choices. */
export const COLUMNS_SLOT = 'columns';

/** One text a slot holds, as the window service reads and writes it. */
export type TextSlot = {
  /** What the slot holds, `undefined` for a slot nobody wrote. Rejects when the host cannot be asked. */
  readonly read: () => Promise<string | undefined>;
  readonly write: (text: string) => Promise<void>;
};

/** The host's column choices as the main window's `columns` slot of the window service. */
export function columnsSlot(client: WindowState): TextSlot {
  return {
    read: async () => (await client.GetState(MAIN_WINDOW))[COLUMNS_SLOT],
    write: async (text) => {
      await client.SaveState(MAIN_WINDOW, COLUMNS_SLOT, text);
    },
  };
}

const NOTHING_STORED: PluginDataSnapshot = { phase: 'ready', value: undefined, revision: '' };

/**
 * The store of one text slot, as the column layout store reads the runtime's saved data (`LayoutBackend`: the part of `PluginData` it uses): the first listener makes the first read and the last one to leave lets go, a read that finds what the
 * store holds tells nobody, and the revision is the slot's text (the empty text for a slot nobody wrote), so two reads that found the same bytes found the same revision. A text that is not JSON, or a host that cannot be asked, is the `error` phase,
 * which keeps what was read last.
 */
export function slotBackend(slot: TextSlot): LayoutBackend {
  const listeners = new Set<() => void>();
  let snapshot: PluginDataSnapshot = { phase: 'loading', value: undefined, revision: '' };
  // Reads are made one at a time: what asks while one is out shares it.
  let reading: Promise<void> | undefined;

  const hold = (next: PluginDataSnapshot): void => {
    if (next.phase === snapshot.phase && next.revision === snapshot.revision) {
      return;
    }

    snapshot = next;
    for (const listener of [...listeners]) {
      try {
        listener();
      } catch (error) {
        queueMicrotask(() => {
          throw error;
        });
      }
    }
  };

  const load = async (): Promise<PluginDataSnapshot> => {
    const text = await slot.read();
    return text === undefined ? NOTHING_STORED : { phase: 'ready', value: JSON.parse(text) as unknown, revision: text };
  };

  const read = async (): Promise<void> => {
    try {
      hold(await load());
    } catch {
      hold({ ...snapshot, phase: 'error' });
    }
  };

  const refresh = async (): Promise<void> => {
    reading ??= read().finally(() => {
      reading = undefined;
    });
    return reading;
  };

  const swap = async (expectedRevision: string, value: unknown): Promise<PluginDataSwap> => {
    let text: string | undefined;
    try {
      text = JSON.stringify(value);
    } catch {
      text = undefined;
    }

    if (text === undefined) {
      return { kind: 'refused', reason: 'not-json' };
    }

    let current: PluginDataSnapshot;
    try {
      current = await load();
    } catch (error) {
      hold({ ...snapshot, phase: 'error' });
      return { kind: 'failed', error };
    }

    if (current.revision !== expectedRevision) {
      hold(current);
      return { kind: 'conflict' };
    }

    try {
      await slot.write(text);
    } catch (error) {
      return { kind: 'failed', error };
    }

    hold({ phase: 'ready', value: JSON.parse(text) as unknown, revision: text });
    return { kind: 'swapped' };
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        void refresh();
      }

      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => snapshot,
    swap,
  };
}
