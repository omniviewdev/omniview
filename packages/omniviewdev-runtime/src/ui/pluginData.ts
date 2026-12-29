import { Events } from '@wailsio/runtime';
import {
  CompareAndSwap,
  GetSnapshot,
} from '../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/data/servicewrapper';
import { onEventsReconnect } from '../eventsReconnect';

// A plugin's own saved data (LH2): one JSON value under a key of the plugin's store in the host (`<state root>/plugins/<id>/data/<key>.json`, `backend/pkg/plugin/data`), read and written through the host's data service as it is: no method was added for it. A read answers
// the value and its REVISION (the SHA-256 of the stored bytes; the empty string for a key nobody wrote), and a write is a compare-and-swap on the revision the writer read, so a write never replaces what it did not read.
//
// ONE STORE FOR EACH PLUGIN AND KEY, per window, and it is a store in React's sense (`useSyncExternalStore(store.subscribe, store.getSnapshot)`): the first subscriber makes the first read, the others share it, and the last one to leave lets go of the host's events.
// A store with no subscriber holds what it last read and listens to nothing, so its next first subscriber reads again.
//
// WHAT KEEPS IT TRUE. The host tells every window `plugin/data/changed` (`{ pluginID, key }`) after a write changed a key, and the store reads the key again when the event names it; nothing is replayed to a window that was away (a page served to a browser
// loses events while its socket is down), so the store reads again when the events connection comes back as well. Reads are made one at a time, and a caller of `refresh` or `swap` is answered by the first read that STARTS after its call (an answer that was already on its way may
// be older than what the caller was told), so what is asked while a read is out shares the one read that follows it, and a stream of events never holds an answer, and an answer is never applied after a newer one. A call that the host does not answer within 10 s is given up and its late
// answer is dropped: a read is then the `error` phase and a swap is `failed`.
//
// A SUBSCRIBER THAT THROWS costs the others, and the caller of `swap` or `refresh`, nothing: each listener is called inside its own `try`, and its error is rethrown from a microtask, where the error of an event handler is reported.
//
// WHO SEES WHAT, and R10 (docs/ui-next/decisions.md). The plugin is a parameter and the host does not check who asks, so any plugin's code can read and write another plugin's keys by naming its ID. That is accepted, and this accessor is not a boundary: the contributor's copy of
// this entry has no `pluginData` (`ui-next/plugins/host/extensionRuntime.ts`), which keeps the owner's data out of the code the owner did not write and is minimisation, not isolation. The event is told to every window and session of the host, so any code there can see THAT a plugin
// wrote a key, and when; it holds no value.

/** The text of a value that `swap` sends is at most this many bytes of UTF-8: 512 KiB. The host's `CompareAndSwap` has a limit of its own, 8 MiB (`ErrValueTooLarge`); this one is for the callers of this store. */
const LIMIT = 512 * 1024;

/** How long the host has to answer a call before the store stops waiting for it. */
const ANSWER_MS = 10_000;

/** What the host tells every window after a write changed a key (`backend/pkg/plugin/data`, `ChangedEvent`). */
const CHANGED = 'plugin/data/changed';

/** Where a store stands: `loading` until the first read has answered, `ready` while the latest read answered, `error` while the latest read failed or was not answered in time. */
export type PluginDataPhase = 'loading' | 'ready' | 'error';

/** What a store holds at a moment: where it stands, and the value and revision of the last answer. */
export interface PluginDataSnapshot {
  /** `loading` until the first read has answered. */
  readonly phase: PluginDataPhase;
  /** What the host holds under the key, as JSON data to read and never to change in place; `undefined` where nothing is stored, and `null` for a stored JSON `null`. In the `error` phase it is what the last answer held, if there was one. */
  readonly value: unknown;
  /** Names the stored bytes: the revision `swap` writes over. The empty string says nothing is stored (a stored JSON `null` has a revision); in the `error` phase it is the last answer's. */
  readonly revision: string;
}

/**
 * What `swap` came to. It is always an answer and never a rejection, and the store has read the key again before it says so.
 * - `swapped`: the value was written, and the snapshot holds it with the revision it was given.
 * - `conflict`: the key had changed since the revision was read, so nothing was written; the snapshot holds the key as it is now, for the caller to try again on.
 * - `refused`: nothing was written and the host was not asked: the value has no JSON text (`undefined`, a function, a cycle, a BigInt), or its text is over 512 KiB of UTF-8.
 * - `failed`: the host could not do it (the call failed, or was not answered within 10 s). Whether it wrote anything is what the snapshot says.
 */
export type PluginDataSwap =
  | { readonly kind: 'swapped' }
  | { readonly kind: 'conflict' }
  | { readonly kind: 'refused'; readonly reason: 'not-json' | 'too-large' }
  | { readonly kind: 'failed'; readonly error: unknown };

/** The store of one key of a plugin's saved data: what React's `useSyncExternalStore` takes (`subscribe`, `getSnapshot`), and the two calls that write and read. */
export interface PluginData {
  /** Calls `listener` when the snapshot changes; answers the function that stops it. The first subscriber makes the store read the key. */
  readonly subscribe: (listener: () => void) => () => void;
  /** The same object until the snapshot changes. */
  readonly getSnapshot: () => PluginDataSnapshot;
  /** Writes `value` where the key still has `expectedRevision` (the empty string for a key that is not stored yet). */
  readonly swap: (expectedRevision: string, value: unknown) => Promise<PluginDataSwap>;
  /** Reads the key again. It resolves once the first read that started after the call has answered, and never rejects: a failed read is the `error` phase. */
  readonly refresh: () => Promise<void>;
}

/** Which key of which plugin's data a store is for. */
export interface PluginDataOptions {
  /** The plugin whose store it is. Any plugin's ID can be named: the host does not check who asks (R10). */
  readonly pluginID: string;
  /** The key in that plugin's data. The host refuses a name it cannot store, and the store then says so in its `error` phase. */
  readonly key: string;
}

/** Why a value is not sent to the host, if it is not: it has no JSON text, or its text is over the limit in UTF-8 bytes. */
function refusalOf(value: unknown): 'not-json' | 'too-large' | undefined {
  let text: string | undefined;
  try {
    text = JSON.stringify(value) as string | undefined;
  } catch {
    return 'not-json';
  }

  if (text === undefined) {
    return 'not-json';
  }

  // A character is at least one byte, so a text over the limit in characters is over it in bytes and is not encoded to find out.
  return text.length > LIMIT || new TextEncoder().encode(text).length > LIMIT
    ? 'too-large'
    : undefined;
}

/** The call's answer, or a rejection once the host has had `ANSWER_MS`. The call itself is not stopped: whatever it answers later is nobody's. */
async function within<T>(call: PromiseLike<T>): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  // The executor form because this package's lib predates `Promise.withResolvers`.
  const late = new Promise<never>((_, reject) => {
    timer = setTimeout(reject, ANSWER_MS, new Error('The host did not answer in time.'));
  });
  try {
    return await Promise.race([call, late]);
  } finally {
    clearTimeout(timer);
  }
}

function createStore(pluginID: string, key: string): PluginData {
  const listeners = new Set<() => void>();
  let snapshot: PluginDataSnapshot = { phase: 'loading', value: undefined, revision: '' };
  let stopListening: (() => void) | undefined;
  let reading = false;
  // The callers that a read which has not started yet will answer.
  let waiting: Array<() => void> = [];

  // Equal revisions are equal bytes, so a read that finds what the store holds changes nothing and tells nobody.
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

  const ask = async (): Promise<PluginDataSnapshot> => {
    try {
      const { value, revision } = await within(GetSnapshot(pluginID, key));
      return { phase: 'ready', value: revision === '' ? undefined : value, revision };
    } catch {
      return { ...snapshot, phase: 'error' };
    }
  };

  // One read at a time. A read answers the callers that were waiting when it started, so a call made while one is out is answered by the read that follows it and by no later one.
  const read = async (): Promise<void> => {
    try {
      while (waiting.length > 0) {
        const answered = waiting;
        waiting = [];
        hold(await ask());
        for (const resolve of answered) {
          resolve();
        }
      }
    } finally {
      reading = false;
    }
  };

  const refresh = async (): Promise<void> => {
    const answered = new Promise<void>((resolve) => {
      waiting.push(resolve);
    });
    if (!reading) {
      reading = true;
      void read();
    }

    return answered;
  };

  const subscribe = (listener: () => void): (() => void) => {
    listeners.add(listener);
    if (listeners.size === 1) {
      // The events are listened to before the first read goes out, so a change that lands while it is out is not missed.
      const stopEvents = Events.On(CHANGED, ({ data }) => {
        const told = data as
          | { readonly pluginID?: unknown; readonly key?: unknown }
          | null
          | undefined;
        if (told?.pluginID === pluginID && told.key === key) {
          void refresh();
        }
      });
      const stopReconnect = onEventsReconnect(() => void refresh());
      stopListening = () => {
        stopEvents();
        stopReconnect();
      };
      void refresh();
    }

    return () => {
      if (listeners.delete(listener) && listeners.size === 0) {
        stopListening?.();
        stopListening = undefined;
      }
    };
  };

  const swap = async (expectedRevision: string, value: unknown): Promise<PluginDataSwap> => {
    const reason = refusalOf(value);
    if (reason !== undefined) {
      return { kind: 'refused', reason };
    }

    let answer: PluginDataSwap;
    try {
      answer = (await within(CompareAndSwap(pluginID, key, expectedRevision, value)))
        ? { kind: 'swapped' }
        : { kind: 'conflict' };
    } catch (error) {
      answer = { kind: 'failed', error };
    }

    // Every answer of the host is followed by a read. After a write it is how the store learns the revision of what it wrote (the host says only that it wrote), after a conflict it is the key as it is now, and after a failure it is what the host holds, which a write that failed half way may have changed.
    await refresh();
    return answer;
  };

  return { subscribe, getSnapshot: () => snapshot, swap, refresh };
}

const stores = new Map<string, PluginData>();

/**
 * The store of one plugin's key (LH2): its value as JSON, read when the first subscriber arrives, written by compare-and-swap, and followed across windows. The same call with the same plugin and key gives the same store. A host that predates this name leaves it out of the entry, so a plugin tests
 * for it (`typeof pluginData === 'function'`) and hides what needs it. The contributor's copy of the entry has no such name: a contribution never reads its owner's data.
 */
export function pluginData({ pluginID, key }: PluginDataOptions): PluginData {
  const id = JSON.stringify([pluginID, key]);
  let store = stores.get(id);
  if (store === undefined) {
    store = createStore(pluginID, key);
    stores.set(id, store);
  }

  return store;
}
