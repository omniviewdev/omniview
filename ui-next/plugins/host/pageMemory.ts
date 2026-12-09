import { useMemo } from 'react';
import type { PageMemory } from '../../page';
import type { LegacyFilterScope } from '../../page/ListPage';
import { keptSearch } from '../../page/kept';
import { normalizeSearch } from '../../page/view';
import { useDrawnPage, type TabId, type TabsStore } from '../../shell';
import { isPlainObject } from '../../shell/core/tabs/json';
import { ensurePageStateLineage, pageStateLineage, type PageStateLineage } from '../../shell/core/tabs/resolve';

// A seeded history visit shares the binding even if no list hook ran during that visit.
const legacyScopes = new WeakMap<PageStateLineage, LegacyFilterScope>();

export type TabPageMemory = PageMemory & {
  readonly boundLegacyFilterScope: (kept: unknown) => string | undefined;
  readonly legacyFilterScope: (kept: unknown) => LegacyFilterScope | undefined;
};

function legacyScopeOf(kept: Readonly<Record<string, unknown>>): LegacyFilterScope | undefined {
  const lineage = pageStateLineage(kept);
  return lineage === undefined ? undefined : legacyScopes.get(lineage);
}

function canHaveLegacyCriteria(kept: Readonly<Record<string, unknown>>): boolean {
  const preset = kept.filter ?? undefined;
  return !Object.hasOwn(kept, 'listFilters') && (preset === undefined || typeof preset === 'string');
}

function sameLegacyCriteria(before: Readonly<Record<string, unknown>>, next: Readonly<Record<string, unknown>>): boolean {
  const preset = before.filter ?? undefined;
  if (!canHaveLegacyCriteria(before) || !canHaveLegacyCriteria(next) || preset !== (next.filter ?? undefined)) {
    return false;
  }

  const search = keptSearch(before);
  const nextSearch = keptSearch(next);
  if (search === nextSearch) {
    return search !== '' || preset !== undefined;
  }

  return search !== '' && nextSearch !== '' && normalizeSearch(search) === normalizeSearch(nextSearch);
}

function newLegacyScope(): LegacyFilterScope {
  let bound: string | undefined;
  const listeners = new Set<() => void>();
  return {
    getSnapshot: () => bound,
    subscribe: (notify) => {
      listeners.add(notify);
      return () => {
        listeners.delete(notify);
      };
    },
    bind: (scope) => {
      if (bound === undefined) {
        bound = scope;
        for (const notify of listeners) {
          notify();
        }
      }
    },
  };
}

function ensureLegacyScope(kept: Readonly<Record<string, unknown>>): LegacyFilterScope {
  const lineage = ensurePageStateLineage(kept);
  const present = legacyScopes.get(lineage);
  if (present !== undefined) {
    return present;
  }

  const scope = newLegacyScope();
  legacyScopes.set(lineage, scope);
  return scope;
}

/**
 * A page's memory (`PageMemory`) in this window: the `pageState` of the tab the page is in. The tab model keeps it for as long as the tab is open and the window lives and never saves it to disk, and gives it back
 * when the tab is reloaded, when the tab is closed and reopened, and when the keep-alive cap let the page go and it is drawn again. When the tab moves to another entry of its history the entry it leaves keeps it, and
 * Back and Forward give it back to the page of that entry (`shell/core/tabs/resolve.ts`, `pushed` and `stepped`, H7); a navigation to a place the tab has been at starts with it, except where the page was scrolled.
 * It is held to the page it is drawn for (`current`): once the tab is at another page (this one is held on screen while that page loads, or is on its way out), the tab's state is that page's, so a write does nothing and a
 * read gives what this page last had.
 */
export function pageMemoryOf(tabs: TabsStore, tab: TabId, current: () => boolean): TabPageMemory {
  const stateOf = () => tabs.selectors.tab(tabs.getSnapshot(), tab)?.pageState;
  // What the page last had of its entry, while the tab was at it.
  let seen = current() ? stateOf() : undefined;
  return {
    read: () => {
      if (current()) {
        seen = stateOf();
      }

      return seen;
    },
    write: (value) => {
      if (!current()) {
        return;
      }

      const before = stateOf();
      const accepted = tabs.setPageState(tab, value);
      seen = stateOf();
      if (!accepted || !isPlainObject(before)) {
        return;
      }

      // Keep sharing the scope with seeded visits, even before any view has bound it.
      if (isPlainObject(seen) && sameLegacyCriteria(before, seen)) {
        legacyScopes.set(ensurePageStateLineage(seen), ensureLegacyScope(before));
      }
    },
    boundLegacyFilterScope: (kept) => isPlainObject(kept) ? legacyScopeOf(kept)?.getSnapshot() : undefined,
    legacyFilterScope: (kept) => isPlainObject(kept) && canHaveLegacyCriteria(kept) &&
      (typeof kept.filter === 'string' || keptSearch(kept) !== '') ? ensureLegacyScope(kept) : undefined,
  };
}

/** A page drawn outside a page host (a test that draws a page alone) is always at its tab. */
const always = () => true;

/**
 * The memory of the page this component is drawn in, held to that page (`useDrawnPage`): a page the tab left, held on screen while the page it moved to loads, reads what it had and writes nothing into the page the tab is at. The same object for as long as the page is,
 * so the page's own hooks may depend on it.
 */
export function usePageMemory(tabs: TabsStore, tab: TabId): TabPageMemory {
  const current = useDrawnPage()?.current ?? always;
  return useMemo(() => pageMemoryOf(tabs, tab, current), [tabs, tab, current]);
}
