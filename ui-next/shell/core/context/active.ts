import type { Location, Tab, TabId, TabsState } from '../tabs/types';

/** The page on screen: the tab, the visit that shows it, and where it is. */
export type ActivePage = { readonly tabId: TabId; readonly visit: number; readonly location: Location; readonly tab: Tab };

/** Stub: filled in by the change that follows the tests. */
export function activePageOf(_state: TabsState, _before?: ActivePage): ActivePage | undefined {
  return undefined;
}
