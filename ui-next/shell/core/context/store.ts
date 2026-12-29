import {
  dataOf,
  type SubjectV1,
} from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { TabsStore } from '../tabs/store';
import { placeOf as keyOfPlace } from '../tabs/state';
import type { Location, TabId, TabsState } from '../tabs/types';
import {
  admitSelection,
  admitSubjectForRecord,
  freezeSelection,
  sameLabelled,
  sameSelection,
} from './admit';
import type { SelectionV1 } from './types';

// The per-tab store: what a page says it is focused on, and what is selected in it, for each tab that is open. It is not saved with the session: a restored tab has neither. It is the place views V8 adds hover, time and variables to.
//
// The parts belong to a PAGE INSTANCE, not to a tab id. A tab keeps its id through a navigation, a reload and a close and reopen, and a page that the tab has left can still be running (the page host holds the page a tab left while the next one loads, and a
// page's effect can run after its tab closed). So a page writes with the instance it was drawn for: `instance(tab, location)` answers one for the place the tab is at now and none for a place it has left, and the same one for as long as the tab stays at
// that place (the same `key` and `generation`: a sub-tab, and a route that is said in fuller words (`Location.place`), is not a new instance, a navigation and a reload are). An instance the tab has left writes nothing, and its parts go with it. The window gives a page its instance when the page is drawn, from the
// `Location` it is drawn for, and never from the tab's current one: the page that is held is drawn for the place it left.
//
// What a page writes is plugin-influenced data. `set` reads it as own data once, bounds it (a label at 120 units, at most 20 selection subjects, no subject that could not be in the record) and holds a frozen copy, so what a page does to
// the object it gave afterwards changes nothing here. Nothing a page gives can throw out of `set`: what cannot be read is refused. The store keeps nothing for a tab that is not in the strip: it holds parts only while attached to the window's tabs.

/** What a page says it is focused on and what is selected in it. */
export type TabParts = {
  readonly focus?: SubjectV1;
  readonly selection?: SelectionV1;
  /**
   * What the selection was read in, as the window's host says it (the connection and the scope choice of the page, as one text of at most `SELECTION_SCOPE_UNITS` units). It is held beside the selection and with it: the record names a selection only while the page is still
   * read in what it says, so a page that has not yet told the store of its new scope is not given the old selection. Absent: the writer binds the selection to nothing. Held for nothing when there is no selection, and a selection bound to what is not text,
   * or to more than `SELECTION_SCOPE_UNITS`, is not held: it could not be matched to a page.
   */
  readonly selectionScope?: string;
};

/** The most a selection's scope may be, in UTF-16 units. */
const SELECTION_SCOPE_UNITS = 2048;

/** One page of one tab: what `set` is bound to. Opaque: only `instance` makes one, and it stays current for as long as the tab stays at its place. */
export type PageInstance = { readonly tab: TabId };

export type TabContextStore = {
  /** The page instance of a place the tab is at now: the same object while it stays there, and `undefined` for a tab that is not open, a place it has left, or a store that is not attached. */
  readonly instance: (
    tab: TabId,
    location: Pick<Location, 'key' | 'generation' | 'place'>,
  ) => PageInstance | undefined;
  /** The parts of the page a tab is at: the same object until they change. */
  readonly get: (tab: TabId) => TabParts | undefined;
  /** Replaces the parts of that page. An instance the tab has left, and a value equal to what is held, change nothing and notify nobody. */
  readonly set: (page: PageInstance, parts: TabParts) => void;
  readonly subscribe: (listener: () => void) => () => void;
  /** Follows the window's tabs: a tab that leaves the strip, or leaves the place a page was drawn for, loses its parts. The store listens to one tabs store at a time; the function it returns stops it and drops everything held. */
  readonly attach: (tabs: Pick<TabsStore, 'getSnapshot' | 'subscribe'>) => () => void;
};

type Source = {
  readonly tabs: Pick<TabsStore, 'getSnapshot' | 'subscribe'>;
  readonly unsubscribe: () => void;
};

/** The instance a tab's page has now, and the place it was made for. */
type Issued = { readonly page: PageInstance; readonly key: string; readonly generation: number };

export function createTabContextStore(): TabContextStore {
  const issued = new Map<TabId, Issued>();
  const held = new Map<TabId, { readonly page: PageInstance; readonly parts: TabParts }>();
  const listeners = new Set<() => void>();
  let source: Source | undefined;
  let seen: TabsState['tabs'] | undefined;

  const notify = () => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  /** Where the tab is now, by the window's tabs; `undefined` when it is not open. */
  const placeOf = (tab: TabId): Location | undefined => {
    if (source === undefined) {
      return undefined;
    }

    const { tabs } = source.tabs.getSnapshot();
    return Object.hasOwn(tabs, tab) ? tabs[tab]?.location : undefined;
  };

  /** Whether the page is the page its tab is at: the one the store gave out, for the place the tab is at now. Looks at the tabs as they are, so it is right when the tabs store has changed and this store has not heard yet. */
  const isCurrent = (page: PageInstance): boolean => {
    const entry = issued.get(page.tab);
    const place = placeOf(page.tab);
    return (
      entry?.page === page &&
      place !== undefined &&
      keyOfPlace(place) === entry.key &&
      place.generation === entry.generation
    );
  };

  /** Forgets every instance, and the parts with it, of a tab that left the strip or the place its page was drawn for. One look at each issued tab, and none when the strip's tabs are the object it saw. */
  const prune = (state: TabsState) => {
    if (state.tabs === seen) {
      return;
    }

    seen = state.tabs;
    let changed = false;
    for (const [tab, entry] of [...issued]) {
      const place = Object.hasOwn(state.tabs, tab) ? state.tabs[tab]?.location : undefined;
      if (
        place === undefined ||
        keyOfPlace(place) !== entry.key ||
        place.generation !== entry.generation
      ) {
        issued.delete(tab);
        changed = held.delete(tab) || changed;
      }
    }

    if (changed) {
      notify();
    }
  };

  const release = (current: Source) => {
    if (source !== current) {
      return;
    }

    source = undefined;
    seen = undefined;
    current.unsubscribe();
    issued.clear();
    if (held.size > 0) {
      held.clear();
      notify();
    }
  };

  return {
    instance: (tab, drawn) => {
      const place = placeOf(tab);
      if (
        place === undefined ||
        typeof drawn !== 'object' ||
        drawn === null ||
        keyOfPlace(place) !== keyOfPlace(drawn) ||
        place.generation !== drawn.generation
      ) {
        return undefined;
      }

      const entry = issued.get(tab);
      if (
        entry !== undefined &&
        entry.key === keyOfPlace(place) &&
        entry.generation === place.generation
      ) {
        return entry.page;
      }

      // The tab came to this place since its last instance: whatever that page held is not this page's.
      const page: PageInstance = Object.freeze({ tab });
      issued.set(tab, { page, key: keyOfPlace(place), generation: place.generation });
      if (held.delete(tab)) {
        notify();
      }

      return page;
    },

    get: (tab) => {
      const entry = held.get(tab);
      return entry !== undefined && isCurrent(entry.page) ? entry.parts : undefined;
    },

    set: (page, parts) => {
      if (!isCurrent(page)) {
        return;
      }

      const members = dataOf(parts, ['focus', 'selection', 'selectionScope']);
      const focus = admitSubjectForRecord(members?.[0]);
      const bound = members?.[2];
      const matchable =
        bound === undefined || (typeof bound === 'string' && bound.length <= SELECTION_SCOPE_UNITS);
      const selection = matchable ? admitSelection(members?.[1]) : undefined;
      const selectionScope =
        selection !== undefined && typeof bound === 'string' ? bound : undefined;
      // What was read may have run a page's own code (a Proxy's trap): the tab may have left the page since the check above.
      if (!isCurrent(page)) {
        return;
      }

      const before = held.get(page.tab);
      if (focus === undefined && selection === undefined) {
        if (held.delete(page.tab)) {
          notify();
        }

        return;
      }

      if (
        before !== undefined &&
        sameLabelled(before.parts.focus, focus) &&
        sameSelection(before.parts.selection, selection) &&
        before.parts.selectionScope === selectionScope
      ) {
        return;
      }

      held.set(page.tab, {
        page,
        parts: Object.freeze({
          ...(focus === undefined ? {} : { focus }),
          ...(selection === undefined ? {} : { selection: freezeSelection(selection) }),
          ...(selectionScope === undefined ? {} : { selectionScope }),
        }),
      });
      notify();
    },

    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },

    attach: (tabs) => {
      if (source !== undefined) {
        release(source);
      }

      const current: Source = {
        tabs,
        unsubscribe: tabs.subscribe(() => {
          prune(tabs.getSnapshot());
        }),
      };
      source = current;
      return () => {
        release(current);
      };
    },
  };
}
