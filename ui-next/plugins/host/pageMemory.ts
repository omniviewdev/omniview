import type { PageMemory } from '../../page';
import type { LegacyFilterScope } from '../../page/ListPage';
import type { TabId, TabsStore } from '../../shell';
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

/**
 * A page's memory (`PageMemory`) in this window: the `pageState` of the tab the page is in. The tab model keeps it for as long as the tab is open and the window lives and never saves it to disk, and gives it back
 * when the tab is reloaded, when the tab is closed and reopened, and when the keep-alive cap let the page go and it is drawn again. When the tab moves to another entry of its history the entry it leaves keeps it, and
 * Back and Forward give it back to the page of that entry (`shell/core/tabs/resolve.ts`, `pushed` and `stepped`, H7); a navigation to a place the tab has been at starts with it, except where the page was scrolled.
 */
export function pageMemoryOf(tabs: TabsStore, tab: TabId): TabPageMemory {
  const current = () => tabs.selectors.tab(tabs.getSnapshot(), tab);
  return {
    read: () => current()?.pageState,
    write: (value) => {
      const before = current()?.pageState;
      if (!tabs.setPageState(tab, value) || !isPlainObject(before)) {
        return;
      }

      const scope = legacyScopeOf(before);
      if (scope === undefined) {
        return;
      }

      // Clear or a new operand gets a fresh lineage. Older visits still own what they held.
      const next = current()?.pageState;
      if (isPlainObject(next) && before.search === next.search && before.filter === next.filter) {
        legacyScopes.set(ensurePageStateLineage(next), scope);
      }
    },
    boundLegacyFilterScope: (kept) => isPlainObject(kept) ? legacyScopeOf(kept)?.getSnapshot() : undefined,
    legacyFilterScope: (kept) => {
      if (!isPlainObject(kept)) {
        return undefined;
      }

      const lineage = ensurePageStateLineage(kept);
      const present = legacyScopes.get(lineage);
      if (present !== undefined) {
        return present;
      }

      const scope = newLegacyScope();
      legacyScopes.set(lineage, scope);
      return scope;
    },
  };
}
