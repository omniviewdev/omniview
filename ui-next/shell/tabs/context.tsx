import { createContext, useContext, type ReactNode } from 'react';
import type { TabRoute, TabsStore } from '../core/tabs';

// The tab model, handed down the shell's tree: the strip, the page host and the status bar each read their own slice of it (./hooks.ts). The model itself is framework-free
// (../core/tabs); what owns it is whoever mounts the shell.

const TabsContext = createContext<TabsStore | null>(null);
/** The model of the whole window, under a provider that hands down the tabs of one place alone. */
const WindowTabsContext = createContext<TabsStore | null>(null);

/** The address that opens a tab's place again, as the host writes it; `undefined` for a place that the window's links already say. The tab menu offers Copy link for a place that has one. */
export const TabAddressContext = createContext<
  ((route: TabRoute) => string | undefined) | undefined
>(undefined);

/** How the names of tabs are cut that would be drawn alike in their row, by the name (`cutAlike`). */
export const TabCutsContext = createContext<ReadonlyMap<string, readonly string[]>>(new Map());

export function TabsProvider({
  store,
  children,
}: {
  readonly store: TabsStore | null;
  readonly children: ReactNode;
}) {
  const whole = useContext(WindowTabsContext) ?? store;
  return (
    <WindowTabsContext value={whole}>
      <TabsContext value={store}>{children}</TabsContext>
    </WindowTabsContext>
  );
}

/** The tab model of the shell this component is in. */
/** Whether a page can open in a window of its own. */
export const useOpensWindows = (): boolean => useContext(TabsContext)?.windows !== undefined;

export function useTabs(): TabsStore {
  const store = useContext(TabsContext);
  if (store === null) {
    throw new Error('A component of the tab strip or the page host was rendered outside a Shell.');
  }

  return store;
}

/** The tab model of the window: every tab of it, where `useTabs` has those of the place on screen. */
export function useWindowTabs(): TabsStore {
  const row = useTabs();
  return useContext(WindowTabsContext) ?? row;
}
