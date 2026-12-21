import { dataOf, type SubjectV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { TabsStore } from '../tabs/store';
import type { TabId, TabsState } from '../tabs/types';
import { admitSelection, admitSubjectForRecord, freezeSelection, sameLabelled, sameSelection } from './admit';
import type { SelectionV1 } from './types';

// The per-tab store: what a page says it is focused on, and what is selected in it, for each tab that is open. It is not saved with the session: a restored tab has neither. It is the place views V8 adds hover, time and variables to.
//
// What a page writes is plugin-influenced data. `set` reads it as own data once, bounds it (a label at 120 units, at most 20 selection subjects, no subject that could not be in the record) and holds a frozen copy, so what a page does to
// the object it gave afterwards changes nothing here. The store keeps nothing for a tab that is not in the strip: it holds parts only while attached to the window's tabs, and drops a tab's parts when the tab leaves the strip.

/** What a page says it is focused on and what is selected in it. */
export type TabParts = { readonly focus?: SubjectV1; readonly selection?: SelectionV1 };

export type TabContextStore = {
  /** The parts of an open tab: the same object until they change. */
  readonly get: (tab: TabId) => TabParts | undefined;
  /** Replaces that tab's parts. A tab that is not open, a store that is not attached, and a value equal to what is held change nothing and notify nobody. */
  readonly set: (tab: TabId, parts: TabParts) => void;
  readonly subscribe: (listener: () => void) => () => void;
  /** Follows the window's tabs: a tab that leaves the strip loses its parts. The store listens to one tabs store at a time; the function it returns stops it and drops everything held. */
  readonly attach: (tabs: Pick<TabsStore, 'getSnapshot' | 'subscribe'>) => () => void;
};

type Source = { readonly tabs: Pick<TabsStore, 'getSnapshot' | 'subscribe'>; readonly unsubscribe: () => void };

export function createTabContextStore(): TabContextStore {
  const held = new Map<TabId, TabParts>();
  const listeners = new Set<() => void>();
  let source: Source | undefined;
  let seen: TabsState['tabs'] | undefined;

  const notify = () => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  /** Forgets the parts of every tab that is not in the strip. Its work is one look at each held tab, and none when the strip's tabs are the object it saw. */
  const prune = (state: TabsState) => {
    if (state.tabs === seen) {
      return;
    }

    seen = state.tabs;
    let changed = false;
    for (const tab of [...held.keys()]) {
      if (!Object.hasOwn(state.tabs, tab)) {
        held.delete(tab);
        changed = true;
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
    if (held.size > 0) {
      held.clear();
      notify();
    }
  };

  return {
    get: (tab) => held.get(tab),

    set: (tab, parts) => {
      if (source === undefined || typeof tab !== 'string' || !Object.hasOwn(source.tabs.getSnapshot().tabs, tab)) {
        return;
      }

      const members = dataOf(parts, ['focus', 'selection']);
      const focus = admitSubjectForRecord(members?.[0]);
      const selection = admitSelection(members?.[1]);
      const before = held.get(tab);
      if (focus === undefined && selection === undefined) {
        if (held.delete(tab)) {
          notify();
        }

        return;
      }

      if (before !== undefined && sameLabelled(before.focus, focus) && sameSelection(before.selection, selection)) {
        return;
      }

      held.set(tab, Object.freeze({ ...(focus === undefined ? {} : { focus }), ...(selection === undefined ? {} : { selection: freezeSelection(selection) }) }));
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
