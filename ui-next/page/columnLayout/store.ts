import type { DataTableLayout } from '@omniviewdev/kit';
import {
  CHROME_KEY,
  detailKey,
  entryFrom,
  entryOf,
  fitsLimit,
  isScope,
  layoutOf,
  listKey,
  listOf,
  MAX_COLUMNS,
  namedList,
  namesOf,
  pageKey,
  readDocument,
  sameEntry,
  sidebarKey,
  writeDocument,
  type ArrangedItem,
  type StoredDocument,
  type StoredEntry,
  type StoredList,
  type StoredItem,
} from './document';

// The window's copy of the person's arrangements (`document.ts`): the column choices of every list, the tab and section choices of every detail page, the trees of every sidebar and the order of the bars' items, ONE document that the host keeps as a settings category.
// The layout chosen for each page that offers several is in it too.
// A store in React's sense: framework-free, read through `useSyncExternalStore`, with the host's calls injected (`LayoutBackend`), so every rule below is a test with no host.
//
// READ. The window subscribes once, when it starts (`activate`), before any page is drawn, so that a list finds its choices where it first looks (docs/ui-next/optimisations.md T-17: the columns of the first frame are the person's). A list that
// opens while the first read is still out WAITS for it (`waiting`), but for no longer than `FIRST_READ_MS`: then it is drawn with the defaults the plugin declares and no way to change them (`writable: false`), and the answer, when it comes,
// is applied once. Nothing is ever written before a read has answered: a write is made on what was read, and a store that had read nothing would replace the person's choices with its own.
//
// WHAT A LIST SEES. One snapshot for each scope (`snapshot`), that is the same object for as long as THAT scope's content is the same: a change to another list, a remote write that leaves this list as it was, an echo of this window's own
// write, change nothing a list reads, so the list and its rows are not drawn again. The kit's table is given the `layout` of the snapshot and nothing else. A detail page and the bars read their entries the same way.
//
// WRITE. A choice is shown at once (the optimistic overlay: what the person chose is what the page reads until the store holds it) and written once for each burst of choices, `SAVE_DELAY_MS` after the last, and at once when the page
// is hidden or goes away (`lifecycle.onHide`). The write is a compare-and-swap on the revision that was read, made on a document that keeps every other entry as it was read; a conflict (another window wrote first) re-reads the document and
// applies the entries this window changed to what is there now. A document over `LAYOUT_LIMIT` is refused and so is a group with more than `MAX_COLUMNS` items.
//
// OWNERS. The document files an entry under `<owner>/<scope>`; `createColumnLayouts` gives each owner a view of the one store whose scopes are filed so, and a view that is not one owner (no id, or one with a slash) reads and writes nothing.

/** The longest a list waits for the first read: the one documented exception to "a list's columns are the person's from its first frame" (T-17), for a host that does not answer. */
export const FIRST_READ_MS = 150;

/** Quiet time after the last choice of a burst before the write. */
export const SAVE_DELAY_MS = 300;

/** Conflicts in a row that one write re-applies through before it is given back to the next change. */
const ATTEMPTS = 5;

/** What the store has read of the host's document: `ready` when `value` is what the host holds, `error` when the host could not be asked (`value` and `revision` are what was read last), `loading` before the first answer. */
export type LayoutSnapshot = {
  readonly phase: 'loading' | 'ready' | 'error';
  readonly value: unknown;
  readonly revision: string;
};

/** What the host answered to a write: `swapped`, `conflict` (the document is not the revision that was read), `refused` (the host will not keep it as it is) or `failed`. */
export type LayoutSwap =
  | { readonly kind: 'swapped' }
  | { readonly kind: 'conflict' }
  | { readonly kind: 'refused'; readonly reason: string }
  | { readonly kind: 'failed'; readonly error: unknown };

/** What the store needs of the host's document: the first subscriber makes the first read; a swap answers after the document was read again. */
export type LayoutBackend = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => LayoutSnapshot;
  readonly swap: (expectedRevision: string, value: unknown) => Promise<LayoutSwap>;
};

export type ColumnLayoutSnapshot = {
  /** What the person chose for the list, in the kit table's words; `undefined` for the defaults the columns declare. The same object until its content changes. */
  readonly layout: DataTableLayout | undefined;
  /** Whether a choice can be kept now: a read has answered, and what the host holds is a document this build reads. Without it the list shows what it has and offers no way to change it. */
  readonly writable: boolean;
  /** What columns that another owner declares were last called, by id. */
  readonly names?: Readonly<Record<string, string>> | undefined;
};

/** The order and hiding of the tabs and sections of the detail pages of one scope. An id the owner no longer offers stays in it. */
export type DetailArrangement = {
  readonly tabs: readonly ArrangedItem[];
  readonly sections: readonly ArrangedItem[];
  readonly panels: readonly ArrangedItem[];
};

export type DetailLayoutSnapshot = DetailArrangement & { readonly writable: boolean };

/** The order and hiding of the items of the window's bars. */
export type ChromeArrangement = {
  readonly statusBar: readonly ArrangedItem[];
  readonly topBar: readonly ArrangedItem[];
};

export type ChromeLayoutSnapshot = ChromeArrangement & { readonly writable: boolean };

/** The order and hiding of the trees of one plugin's sidebar. An id the plugin does not have now stays in it. */
export type SidebarLayoutSnapshot = {
  readonly trees: readonly ArrangedItem[];
  readonly writable: boolean;
};

type Reads = {
  readonly subscribe: (listener: () => void) => () => void;
  /** The first read is out and has not run out of time: a page that has its choices to apply holds its drawing. */
  readonly waiting: () => boolean;
  /** The choices cannot be read: the first read failed, or the host holds a document this build does not read. A store that has not been answered yet and has not failed is not unreadable, only late. */
  readonly unreadable: () => boolean;
};

export type ColumnLayoutStore = Reads & {
  /** The state of one list's scope. The same object while that scope's content and writability are the same. */
  readonly snapshot: (scope: string) => ColumnLayoutSnapshot;
  /** The function a list calls with the layout the person chose: one for each scope, the same function every time. It does nothing while the scope is not writable. */
  readonly writer: (scope: string) => (next: DataTableLayout) => void;
  /** Keeps what columns of the list are called (`ColumnLayoutSnapshot.names`): of those the list holds a choice of, by id. */
  readonly name: (scope: string, names: ReadonlyMap<string, string>) => void;
  /** Starts reading and following the document. While it is active, another call does nothing; after `dispose` it starts again, and does not wait for what it has read already. */
  readonly activate: () => void;
  /** Writes what is owed now (the page is going away). */
  readonly flush: () => void;
  /** Writes what is owed, and stops following the document and the page. */
  readonly dispose: () => void;
};

/** What a detail page reads and writes of its scope's tabs and sections: the shape of a list's seam. */
export type DetailLayoutStore = Reads & {
  readonly snapshot: (scope: string) => DetailLayoutSnapshot;
  /** The function a detail page calls with the arrangement the person chose: one for each scope, the same function every time. It does nothing while the scope is not writable. */
  readonly writer: (scope: string) => (next: DetailArrangement) => void;
};

/** What the bars read and write of the order of their items. */
export type ChromeLayoutStore = Reads & {
  readonly snapshot: () => ChromeLayoutSnapshot;
  readonly writer: () => (next: ChromeArrangement) => void;
};

/** What the window reads and writes of the trees of one plugin's sidebar. */
export type SidebarLayoutStore = Reads & {
  readonly snapshot: () => SidebarLayoutSnapshot;
  /** Keeps the order and hiding the person chose. It does nothing while they are not writable. */
  readonly write: (trees: readonly ArrangedItem[]) => void;
};

/** The layout a person chose for a page; `undefined` for none. It is what is stored, which this build may not know. */
export type PageLayoutSnapshot = {
  readonly layout: string | undefined;
  readonly writable: boolean;
};

/** What the window reads and writes of the layouts chosen for its pages, by the page's name (`<owner>/<page>`). */
export type PageLayoutStore = Reads & {
  readonly snapshot: (page: string) => PageLayoutSnapshot;
  /** Keeps the layout the person chose; `undefined` takes the choice back. It does nothing while the choice is not writable. */
  readonly write: (page: string, layout: string | undefined) => void;
};

/** The store of the window's document, by the names an entry is filed under (`<owner>/<scope>`; the bars are one entry). */
export type LayoutStore = ColumnLayoutStore & {
  readonly detail: (name: string) => DetailLayoutSnapshot;
  readonly detailWriter: (name: string) => (next: DetailArrangement) => void;
  readonly sidebar: (plugin: string) => SidebarLayoutSnapshot;
  readonly writeSidebar: (plugin: string, trees: readonly ArrangedItem[]) => void;
  readonly chrome: () => ChromeLayoutSnapshot;
  readonly chromeWriter: () => (next: ChromeArrangement) => void;
  readonly page: (name: string) => PageLayoutSnapshot;
  readonly writePage: (name: string, layout: string | undefined) => void;
};

export type ColumnLayoutStoreOptions = {
  readonly backend: LayoutBackend;
  /** Calls the listener when the page is hidden or going away; answers the function that stops it. */
  readonly lifecycle: { readonly onHide: (listener: () => void) => () => void };
  /** Where a problem is said (a refused choice, a document that was damaged, a write the host could not take): once for each kind of problem. Default: the console. */
  readonly report?: ((message: string, detail?: unknown) => void) | undefined;
};

type Held = { readonly snapshot: LayoutSnapshot; readonly document: StoredDocument };
type Cached = {
  readonly version: number;
  readonly entry: StoredEntry | undefined;
  readonly writable: boolean;
  readonly state: unknown;
};

const NO_ITEMS: readonly StoredItem[] = [];
const NO_SCOPE: ColumnLayoutSnapshot = { layout: undefined, writable: false };
const NO_DETAIL: DetailLayoutSnapshot = {
  tabs: NO_ITEMS,
  sections: NO_ITEMS,
  panels: NO_ITEMS,
  writable: false,
};
const NOTHING = (): void => undefined;
const NO_STOP = (): (() => void) => NOTHING;

/** A store that holds nothing for every scope and keeps nothing: what a list with no owner to keep its choices reads. */
export const INERT: ColumnLayoutStore = {
  subscribe: NO_STOP,
  snapshot: () => NO_SCOPE,
  waiting: () => false,
  unreadable: () => false,
  writer: () => NOTHING,
  name: NOTHING,
  activate: NOTHING,
  flush: NOTHING,
  dispose: NOTHING,
};

/** A store that holds nothing for every scope and keeps nothing: what a detail page with no owner to keep its arrangement reads. */
export const INERT_DETAIL: DetailLayoutStore = {
  subscribe: NO_STOP,
  snapshot: () => NO_DETAIL,
  waiting: () => false,
  unreadable: () => false,
  writer: () => NOTHING,
};

const warn = (message: string, detail?: unknown): void => {
  console.warn(`[layout] ${message}`, detail);
};

export function createColumnLayoutStore({
  backend,
  lifecycle,
  report = warn,
}: ColumnLayoutStoreOptions): LayoutStore {
  const listeners = new Set<() => void>();
  const cache = new Map<string, Cached>();
  const writers = new Map<string, (next: DataTableLayout) => void>();
  const detailWriters = new Map<string, (next: DetailArrangement) => void>();
  // What the person chose and the store does not hold yet, by key (`listKey`, `detailKey`, `CHROME_KEY`): the entry to show (`null`: the choices of the key taken out).
  const overlay = new Map<string, StoredEntry | null>();
  // The keys of `overlay` that no write has taken yet.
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
  let chromeWriter: ((next: ChromeArrangement) => void) | undefined;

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

  /** What the host holds, read once for each answer of the backend. */
  const stored = (): Held => {
    const snapshot = backend.getSnapshot();
    if (held?.snapshot !== snapshot) {
      held = { snapshot, document: readDocument(snapshot.value) };
    }

    return held;
  };

  /** The entry in force for a key: the person's choice not yet held, else what the host holds. */
  const entryOfKey = (key: string, document: StoredDocument): StoredEntry | undefined =>
    overlay.has(key) ? (overlay.get(key) ?? undefined) : entryOf(document, key);

  /** The state of one key, derived once for each content: the same object while the entry and the writability are the same. */
  const project = <State>(
    key: string,
    derive: (entry: StoredEntry | undefined, writable: boolean) => State,
  ): State => {
    const cached = cache.get(key);
    if (cached?.version === version) {
      return cached.state as State;
    }

    const { document } = stored();
    const entry = loaded ? entryOfKey(key, document) : undefined;
    const writable = loaded && !document.foreign;
    const same = cached?.writable === writable && sameEntry(cached.entry, entry);
    const state = same ? (cached.state as State) : derive(entry, writable);
    cache.set(key, { version, entry, writable, state });
    return state;
  };

  const endWait = (): void => {
    waits = false;
    clearTimeout(deadline);
    deadline = undefined;
  };

  /**
   * What the person chose and no write has taken, by key: the overlay's entry for each key that is owed. A key that is owed and has no entry was released while the write that carried it was out (`observe` saw the host hold the choice:
   * another window wrote the same entry, or the write landed and its answer failed), so there is nothing to send for it and it is owed no more. A missing entry is not a reset: that is an entry of `null`.
   */
  const pending = (): Map<string, StoredEntry | null> => {
    const choices = new Map<string, StoredEntry | null>();
    for (const key of owed) {
      const entry = overlay.get(key);
      if (entry === undefined) {
        owed.delete(key);
      } else {
        choices.set(key, entry);
      }
    }

    return choices;
  };

  /** A choice the store holds is no longer the overlay's to show. */
  const release = (sent: ReadonlyMap<string, StoredEntry | null>): void => {
    for (const [key, entry] of sent) {
      // A choice made while the write was out is another choice, and stays.
      if (overlay.get(key) === entry) {
        overlay.delete(key);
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
        say(
          'damaged',
          `${String(document.dropped)} saved layout choices could not be read and were left out`,
        );
      }

      if (document.foreign) {
        // Another build's document: what this window had chosen is not written over it, and the pages are drawn as the defaults.
        owed.clear();
        overlay.clear();
        clearTimeout(timer);
        timer = undefined;
      }

      for (const [key, entry] of overlay) {
        if (!owed.has(key) && sameEntry(entryOf(document, key), entry ?? undefined)) {
          overlay.delete(key);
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
        const changes = new Map(
          [...sent].filter(
            ([key, entry]) => !sameEntry(entryOf(document, key), entry ?? undefined),
          ),
        );
        if (changes.size === 0) {
          release(sent);
          notify();
          continue;
        }

        const next = writeDocument(snapshot.value, changes);
        if (!fitsLimit(next)) {
          say(
            'too-large',
            'The layout choices do not fit in what the host keeps for them, so the last change was not saved',
          );
          release(sent);
          notify();
          continue;
        }

        const answer = await backend.swap(snapshot.revision, next);
        if (answer.kind === 'swapped') {
          conflicts = 0;
          // The backend has read the document again before it answered. If that read failed, its echo comes with the next one, and the overlay stays until then.
          if (stored().snapshot.phase === 'ready') {
            release(sent);
            notify();
          }

          continue;
        }

        if (answer.kind === 'refused') {
          say('refused', `The layout choices cannot be saved (${answer.reason})`);
          release(sent);
          notify();
          continue;
        }

        for (const key of sent.keys()) {
          owed.add(key);
        }

        if (answer.kind === 'conflict') {
          conflicts += 1;
          if (conflicts >= ATTEMPTS) {
            say(
              'conflicts',
              'The layout choices could not be saved: another window kept changing them',
            );
            return;
          }

          retrying = true;
          continue;
        }

        say(
          'failed',
          'The layout choices could not be saved; they stay in this window and are tried again with the next change',
          answer.error,
        );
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

  /** Keeps a choice of one key, shown at once and written with its burst. `name` is the scope the key files it under, `undefined` for the bars. */
  const write = (key: string, name: string | undefined, entry: StoredEntry | undefined): void => {
    const { snapshot, document } = stored();
    if (!loaded || document.foreign) {
      return;
    }

    if (
      (name !== undefined && !isScope(name)) ||
      (entry !== undefined &&
        Object.values(entry).some((items) => (items?.length ?? 0) > MAX_COLUMNS))
    ) {
      say('refused-choice', 'This choice cannot be kept: its scope or its items are out of bounds');
      return;
    }

    if (sameEntry(entry, entryOfKey(key, document))) {
      return;
    }

    const wanted = pending();
    wanted.set(key, entry ?? null);
    if (!fitsLimit(writeDocument(snapshot.value, wanted))) {
      say(
        'too-large',
        'The layout choices do not fit in what the host keeps for them, so the last change was not saved',
      );
      return;
    }

    overlay.set(key, entry ?? null);
    owed.add(key);
    arm();
    notify();
  };

  const subscribe = (listener: () => void): (() => void) => {
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  };

  return {
    subscribe,
    snapshot: (name) =>
      project(listKey(name), (entry, writable): ColumnLayoutSnapshot => ({
        layout: layoutOf(entry),
        writable,
        names: namesOf(entry),
      })),
    detail: (name) =>
      project(detailKey(name), (entry, writable): DetailLayoutSnapshot => ({
        tabs: entry?.tabs ?? NO_ITEMS,
        sections: entry?.sections ?? NO_ITEMS,
        panels: entry?.panels ?? NO_ITEMS,
        writable,
      })),
    sidebar: (plugin) =>
      project(sidebarKey(plugin), (entry, writable): SidebarLayoutSnapshot => ({
        trees: entry?.trees ?? NO_ITEMS,
        writable,
      })),
    writeSidebar: (plugin, trees) => {
      write(sidebarKey(plugin), plugin, entryFrom({ trees }));
    },
    page: (name) =>
      project(pageKey(name), (entry, writable): PageLayoutSnapshot => ({
        layout: entry?.layout?.[0]?.id,
        writable,
      })),
    writePage: (name, layout) => {
      write(
        pageKey(name),
        name,
        entryFrom({ layout: layout === undefined ? [] : [{ id: layout }] }),
      );
    },
    chrome: () =>
      project(CHROME_KEY, (entry, writable): ChromeLayoutSnapshot => ({
        statusBar: entry?.statusBar ?? NO_ITEMS,
        topBar: entry?.topBar ?? NO_ITEMS,
        writable,
      })),
    waiting: () => waits,
    unreadable: () => (loaded ? stored().document.foreign : stored().snapshot.phase === 'error'),
    name: (name, names) => {
      const before = entryOfKey(listKey(name), stored().document);
      if (before?.columns !== undefined) {
        write(listKey(name), name, namedList(before as StoredList, before, names));
      }
    },
    writer: (name) => {
      let writer = writers.get(name);
      if (writer === undefined) {
        writer = (next) => {
          write(
            listKey(name),
            name,
            namedList(listOf(next), entryOfKey(listKey(name), stored().document)),
          );
        };

        writers.set(name, writer);
      }

      return writer;
    },
    detailWriter: (name) => {
      let writer = detailWriters.get(name);
      if (writer === undefined) {
        writer = (next) => {
          write(
            detailKey(name),
            name,
            entryFrom({ tabs: next.tabs, sections: next.sections, panels: next.panels }),
          );
        };

        detailWriters.set(name, writer);
      }

      return writer;
    },
    chromeWriter: () => {
      chromeWriter ??= (next) => {
        write(CHROME_KEY, undefined, entryFrom({ statusBar: next.statusBar, topBar: next.topBar }));
      };

      return chromeWriter;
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
      // A backend that has read before holds its answer already: it is not waited for.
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

/** The name an entry of one owner's scope is filed under. */
const filed = (owner: string, scope: string): string => `${owner}/${scope}`;

/** The stores of a window: ONE store of the window's document, and for each owner (a plugin, or the host's own tables) the view of it whose scopes are filed under the owner's name. */
export type ColumnLayouts = {
  /** The view of the lists of one owner: its scopes are filed `<owner>/<scope>`, so an owner reads and writes its own scopes and no other's. An owner that is not one id (empty, or with a slash) gets a view that holds nothing. */
  readonly of: (owner: string) => ColumnLayoutStore;
  /** The view of one owner's detail pages, filed in the same way. */
  readonly detailsOf: (owner: string) => DetailLayoutStore;
  /** The view of the trees of one plugin's sidebar. */
  readonly sidebarOf: (plugin: string) => SidebarLayoutStore;
  /** The bars' items. */
  readonly chrome: ChromeLayoutStore;
  /** The layouts chosen for pages. */
  readonly pages: PageLayoutStore;
  /** The window starts the store: it reads the document and follows it. Idempotent. */
  readonly activate: () => void;
  /** The window is going: the store writes what it owes and lets go. */
  readonly dispose: () => void;
};

export type ColumnLayoutsOptions = ColumnLayoutStoreOptions;

export function createColumnLayouts(options: ColumnLayoutsOptions): ColumnLayouts {
  const store = createColumnLayoutStore(options);
  const lists = new Map<string, ColumnLayoutStore>();
  const details = new Map<string, DetailLayoutStore>();
  const sidebars = new Map<string, SidebarLayoutStore>();
  const isOwner = (owner: string): boolean => owner !== '' && !owner.includes('/');
  const reads: Reads = {
    subscribe: store.subscribe,
    waiting: store.waiting,
    unreadable: store.unreadable,
  };

  return {
    of: (owner) => {
      let view = lists.get(owner);
      if (view === undefined) {
        view = isOwner(owner)
          ? {
              ...reads,
              snapshot: (scope) => store.snapshot(filed(owner, scope)),
              writer: (scope) => store.writer(filed(owner, scope)),
              name: (scope, names) => {
                store.name(filed(owner, scope), names);
              },
              activate: store.activate,
              flush: store.flush,
              dispose: store.dispose,
            }
          : INERT;
        lists.set(owner, view);
      }

      return view;
    },
    detailsOf: (owner) => {
      let view = details.get(owner);
      if (view === undefined) {
        view = isOwner(owner)
          ? {
              ...reads,
              snapshot: (scope) => store.detail(filed(owner, scope)),
              writer: (scope) => store.detailWriter(filed(owner, scope)),
            }
          : INERT_DETAIL;
        details.set(owner, view);
      }

      return view;
    },
    sidebarOf: (plugin) => {
      let view = sidebars.get(plugin);
      if (view === undefined) {
        view = {
          ...reads,
          snapshot: () => store.sidebar(plugin),
          write: (trees) => {
            store.writeSidebar(plugin, trees);
          },
        };
        sidebars.set(plugin, view);
      }

      return view;
    },
    chrome: { ...reads, snapshot: store.chrome, writer: store.chromeWriter },
    pages: { ...reads, snapshot: store.page, write: store.writePage },
    activate: store.activate,
    dispose: store.dispose,
  };
}
