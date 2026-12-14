import type { DataTableLayout } from '@omniviewdev/kit';
import type { PluginData, PluginDataSnapshot } from '@omniviewdev/runtime/ui/v2';
import { fitsLimit, isScope, layoutOf, listOf, MAX_COLUMNS, readDocument, sameList, writeDocument, type StoredDocument, type StoredList } from './document';

// The window's copy of a plugin's column choices (`document.ts`), over the runtime's `pluginData` store for the key `LAYOUT_KEY` of that plugin. A store in React's sense: framework-free, read through `useSyncExternalStore`, with the
// host's calls injected, so every rule below is a test with no host.
//
// READ. The window subscribes when the plugin's interface activates, before any page of it is drawn (`activate`), so that a list finds its choices where it first looks (docs/ui-next/optimisations.md T-17: the columns of the first
// frame are the person's). A list that opens while the first read is still out WAITS for it (`waiting`), but for no longer than `FIRST_READ_MS`: then it is drawn with the defaults the plugin declares and no way to change them
// (`writable: false`), and the answer, when it comes, is applied once. Nothing is ever written before a read has answered: a write is made on what was read, and a store that had read nothing would replace the person's choices with its own.
//
// WHAT A LIST SEES. One snapshot for each scope (`snapshot`), that is the same object for as long as THAT scope's content is the same: a change to another list, a remote write that leaves this list as it was, an echo of this window's own
// write, change nothing a list reads, so the list and its rows are not drawn again. The kit's table is given the `layout` of the snapshot and nothing else.
//
// WRITE. A choice is shown at once (the optimistic overlay: what the person chose is what the list reads until the store holds it) and written once for each burst of choices, `SAVE_DELAY_MS` after the last, and at once when the page
// is hidden or goes away (`lifecycle.onHide`). The write is a compare-and-swap on the revision that was read, made on a document that keeps every other list as it was read; a conflict (another window wrote first) re-reads the key and
// applies the lists this window changed to what is there now. A document over `LAYOUT_LIMIT` is refused and so is a list with more than `MAX_COLUMNS` columns.

/** The longest a list waits for the first read: the one documented exception to "a list's columns are the person's from its first frame" (T-17), for a host that does not answer. */
export const FIRST_READ_MS = 150;

/** Quiet time after the last choice of a burst before the write. */
export const SAVE_DELAY_MS = 300;

/** Conflicts in a row that one write re-applies through before it is given back to the next change. */
const ATTEMPTS = 5;

/** What the store needs of the runtime's `PluginData`: the first subscriber makes the first read; a swap answers after the key was read again. */
export type LayoutBackend = Pick<PluginData, 'subscribe' | 'getSnapshot' | 'swap'>;

export type ColumnLayoutSnapshot = {
  /** What the person chose for the list, in the kit table's words; `undefined` for the defaults the columns declare. The same object until its content changes. */
  readonly layout: DataTableLayout | undefined;
  /** Whether a choice can be kept now: a read has answered, and what the host holds is a document this build reads. Without it the list shows what it has and offers no way to change it. */
  readonly writable: boolean;
};

export type ColumnLayoutStore = {
  readonly subscribe: (listener: () => void) => () => void;
  /** The state of one list's scope. The same object while that scope's content and writability are the same. */
  readonly snapshot: (scope: string) => ColumnLayoutSnapshot;
  /** The first read is out and has not run out of time: a list that has its choices to apply holds its drawing. */
  readonly waiting: () => boolean;
  /** The choices cannot be read: the first read failed, or the host holds a document this build does not read. A store that has not been answered yet and has not failed is not unreadable, only late. */
  readonly unreadable: () => boolean;
  /** The function a list calls with the layout the person chose: one for each scope, the same function every time. It does nothing while the scope is not writable. */
  readonly writer: (scope: string) => (next: DataTableLayout) => void;
  /** Starts reading and following the key. While it is active, another call does nothing; after `dispose` it starts again, and does not wait for what it has read already. */
  readonly activate: () => void;
  /** Writes what is owed now (the page is going away). */
  readonly flush: () => void;
  /** Writes what is owed, and stops following the key and the page. */
  readonly dispose: () => void;
};

export type ColumnLayoutStoreOptions = {
  readonly backend: LayoutBackend;
  /** Calls the listener when the page is hidden or going away; answers the function that stops it. */
  readonly lifecycle: { readonly onHide: (listener: () => void) => () => void };
  /** Where a problem is said (a refused choice, a document that was damaged, a write the host could not take): once for each kind of problem. Default: the console. */
  readonly report?: ((message: string, detail?: unknown) => void) | undefined;
};

type Held = { readonly snapshot: PluginDataSnapshot; readonly document: StoredDocument };
type Cached = { readonly version: number; readonly list: StoredList | undefined; readonly state: ColumnLayoutSnapshot };

const warn = (message: string, detail?: unknown): void => {
  console.warn(`[columns] ${message}`, detail);
};

export function createColumnLayoutStore({ backend, lifecycle, report = warn }: ColumnLayoutStoreOptions): ColumnLayoutStore {
  const listeners = new Set<() => void>();
  const cache = new Map<string, Cached>();
  const writers = new Map<string, (next: DataTableLayout) => void>();
  // What the person chose and the store does not hold yet, by scope: the list to show (`null`: the choices of the scope taken out).
  const overlay = new Map<string, StoredList | null>();
  // The scopes of `overlay` that no write has taken yet.
  const owed = new Set<string>();
  const said = new Set<string>();
  let version = 0;
  let started = false;
  let loaded = false;
  let waits = false;
  let held: Held | undefined;
  let stopFollowing: (() => void) | undefined;
  let stopHide: (() => void) | undefined;
  let deadline: ReturnType<typeof setTimeout> | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let sending = false;
  let again = false;

  const say = (kind: string, message: string, detail?: unknown): void => {
    if (!said.has(kind)) {
      said.add(kind);
      report(message, detail);
    }
  };

  const notify = (): void => {
    version += 1;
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

  /** What the host holds, read once for each answer of the runtime's store. */
  const stored = (): Held => {
    const snapshot = backend.getSnapshot();
    if (held?.snapshot !== snapshot) {
      held = { snapshot, document: readDocument(snapshot.value) };
    }

    return held;
  };

  /** The list in force for a scope: the person's choice not yet held, else what the host holds. */
  const listOfScope = (name: string, document: StoredDocument): StoredList | undefined => (overlay.has(name) ? overlay.get(name) ?? undefined : document.lists.get(name));

  const snapshotOf = (name: string): ColumnLayoutSnapshot => {
    const cached = cache.get(name);
    if (cached?.version === version) {
      return cached.state;
    }

    const { document } = stored();
    const list = loaded ? listOfScope(name, document) : undefined;
    const writable = loaded && !document.foreign;
    const layout = cached !== undefined && sameList(cached.list, list) ? cached.state.layout : layoutOf(list);
    const state = cached !== undefined && cached.state.layout === layout && cached.state.writable === writable ? cached.state : { layout, writable };
    cache.set(name, { version, list, state });
    return state;
  };

  const endWait = (): void => {
    waits = false;
    clearTimeout(deadline);
    deadline = undefined;
  };

  /**
   * What the person chose and no write has taken, by scope: the overlay's entry for each scope that is owed. A scope that is owed and has no entry was released while the write that carried it was out (`observe` saw the host
   * hold the choice: another window wrote the same list, or the write landed and its answer failed), so there is nothing to send for it and it is owed no more. A missing entry is not a reset: that is an entry of `null`.
   */
  const pending = (): Map<string, StoredList | null> => {
    const choices = new Map<string, StoredList | null>();
    for (const name of owed) {
      const list = overlay.get(name);
      if (list === undefined) {
        owed.delete(name);
      } else {
        choices.set(name, list);
      }
    }

    return choices;
  };

  /** A choice the store holds is no longer the overlay's to show. */
  const release = (sent: ReadonlyMap<string, StoredList | null>): void => {
    for (const [name, list] of sent) {
      // A choice made while the write was out is another choice, and stays.
      if (overlay.get(name) === list) {
        overlay.delete(name);
      }
    }
  };

  const observe = (): void => {
    const { snapshot, document } = stored();
    if (!loaded) {
      if (snapshot.phase === 'ready') {
        loaded = true;
        endWait();
      } else if (snapshot.phase === 'error') {
        // The read failed: waiting longer helps nobody, and what answers it later is applied when it does.
        endWait();
      }
    }

    if (loaded) {
      if (document.dropped > 0) {
        say('damaged', `${String(document.dropped)} saved column choices could not be read and were left out`);
      }

      if (document.foreign) {
        // Another build's document: what this window had chosen is not written over it, and the lists are drawn as the defaults.
        owed.clear();
        overlay.clear();
        clearTimeout(timer);
        timer = undefined;
      }

      for (const [name, list] of overlay) {
        if (!owed.has(name) && sameList(document.lists.get(name), list ?? undefined)) {
          overlay.delete(name);
        }
      }
    }

    notify();
  };

  const send = async (): Promise<void> => {
    if (sending) {
      again = true;
      return;
    }

    sending = true;
    try {
      let conflicts = 0;
      // A choice made while a write was out belongs to the next burst: it waits for its own quiet time (`arm`) and is not sent the moment the write before it lands, which would write once for each choice of a burst
      // that outlasts a round trip. Only the retry of a write that lost to another window goes on at once, with whatever is chosen by then.
      let retrying = false;
      while (owed.size > 0 && (retrying || timer === undefined)) {
        retrying = false;
        const { snapshot, document } = stored();
        if (!loaded || document.foreign) {
          // `observe` has dropped what was owed when the host's document turned foreign.
          owed.clear();
          return;
        }

        const sent = pending();
        owed.clear();
        // What the host already holds is not written again.
        const changes = new Map([...sent].filter(([name, list]) => !sameList(document.lists.get(name), list ?? undefined)));
        if (changes.size === 0) {
          release(sent);
          notify();
          continue;
        }

        const next = writeDocument(snapshot.value, changes);
        if (!fitsLimit(next)) {
          say('too-large', 'The column choices do not fit in what a plugin may keep, so the last change was not saved');
          release(sent);
          notify();
          continue;
        }

        const answer = await backend.swap(snapshot.revision, next);
        if (answer.kind === 'swapped') {
          conflicts = 0;
          // The runtime's store has read the key again before it answered. If that read failed, its echo comes with the next one, and the overlay stays until then.
          if (stored().snapshot.phase === 'ready') {
            release(sent);
            notify();
          }

          continue;
        }

        if (answer.kind === 'refused') {
          say('refused', `The column choices cannot be saved (${answer.reason})`);
          release(sent);
          notify();
          continue;
        }

        for (const name of sent.keys()) {
          owed.add(name);
        }

        if (answer.kind === 'conflict') {
          conflicts += 1;
          if (conflicts >= ATTEMPTS) {
            say('conflicts', 'The column choices could not be saved: another window kept changing them');
            return;
          }

          retrying = true;
          continue;
        }

        say('failed', 'The column choices could not be saved; they stay in this window and are tried again with the next change', answer.error);
        return;
      }
    } finally {
      sending = false;
      if (again) {
        again = false;
        void send();
      }
    }
  };

  const arm = (): void => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      timer = undefined;
      void send();
    }, SAVE_DELAY_MS);
  };

  const flush = (): void => {
    if (owed.size === 0) {
      return;
    }

    clearTimeout(timer);
    timer = undefined;
    void send();
  };

  const write = (name: string, layout: DataTableLayout): void => {
    if (!snapshotOf(name).writable) {
      return;
    }

    const list = listOf(layout);
    if (!isScope(name) || (list !== undefined && list.columns.length > MAX_COLUMNS)) {
      say('refused-choice', 'This list\'s column choice cannot be kept: its scope or its columns are out of bounds');
      return;
    }

    const { snapshot, document } = stored();
    if (sameList(list, listOfScope(name, document))) {
      return;
    }

    const wanted = pending();
    wanted.set(name, list ?? null);
    if (!fitsLimit(writeDocument(snapshot.value, wanted))) {
      say('too-large', 'The column choices do not fit in what a plugin may keep, so the last change was not saved');
      return;
    }

    overlay.set(name, list ?? null);
    owed.add(name);
    arm();
    notify();
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    snapshot: snapshotOf,
    waiting: () => waits,
    unreadable: () => (loaded ? stored().document.foreign : stored().snapshot.phase === 'error'),
    writer: (name) => {
      let writer = writers.get(name);
      if (writer === undefined) {
        writer = (next) => {
          write(name, next);
        };

        writers.set(name, writer);
      }

      return writer;
    },
    activate: () => {
      if (started) {
        return;
      }

      started = true;
      // A store that read once, and is started again, shows what it read and is not waited for.
      waits = !loaded;
      if (waits) {
        deadline = setTimeout(() => {
          deadline = undefined;
          if (waits) {
            waits = false;
            notify();
          }
        }, FIRST_READ_MS);
      }

      stopFollowing = backend.subscribe(observe);
      stopHide = lifecycle.onHide(flush);
      // A store of the runtime that has been read before holds its answer already: it is not waited for.
      observe();
    },
    flush,
    dispose: () => {
      flush();
      endWait();
      clearTimeout(timer);
      timer = undefined;
      stopFollowing?.();
      stopFollowing = undefined;
      stopHide?.();
      stopHide = undefined;
      started = false;
    },
  };
}

/** The stores of a window, one for each plugin that owns lists: made when first asked for, and warm from `activate`. */
export type ColumnLayouts = {
  readonly of: (plugin: string) => ColumnLayoutStore;
  /** The plugin's interface is up: its store reads and follows the plugin's choices. Idempotent. */
  readonly activate: (plugin: string) => void;
  /** The window is going: every store writes what it owes and lets go. */
  readonly dispose: () => void;
};

export type ColumnLayoutsOptions = Pick<ColumnLayoutStoreOptions, 'lifecycle' | 'report'> & {
  /** The runtime's store of the key `LAYOUT_KEY` of a plugin's data. */
  readonly backend: (plugin: string) => LayoutBackend;
};

export function createColumnLayouts({ backend, lifecycle, report }: ColumnLayoutsOptions): ColumnLayouts {
  const stores = new Map<string, ColumnLayoutStore>();
  const of = (plugin: string): ColumnLayoutStore => {
    let store = stores.get(plugin);
    if (store === undefined) {
      store = createColumnLayoutStore({ backend: backend(plugin), lifecycle, report });
      stores.set(plugin, store);
    }

    return store;
  };

  return {
    of,
    activate: (plugin) => {
      of(plugin).activate();
    },
    dispose: () => {
      for (const store of stores.values()) {
        store.dispose();
      }
    },
  };
}
