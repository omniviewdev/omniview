import { createContext } from 'react';

/**
 * Where a plugin's component is drawn, as far as a kept draft is about it (`draftHook.ts`): the tab, the page's identity in it (a sub-tab of the page is none of it), the page's plugin and connection, and for a contributed view the contribution. It is the host's
 * alone: nothing of a plugin provides it or reads it.
 */
export type DraftPlaceValue = {
  readonly tab: string | undefined;
  readonly page: string;
  readonly owner: string;
  readonly offer: string | undefined;
  readonly connection: string | undefined;
  /** What the tab is called now: what a question says the text is about. */
  readonly where: () => string | undefined;
};

/** None outside a tab's page (the sidebar): a draft there is its plugin's and title's alone. */
export const DraftPlace = createContext<DraftPlaceValue | undefined>(undefined);
