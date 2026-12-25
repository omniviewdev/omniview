import type { IconName } from '@omniviewdev/kit';
import { useContext, useState, useSyncExternalStore } from 'react';
import { ColumnLayoutsContext, type PageLayoutSnapshot, type PageLayoutStore } from '../../../page/columnLayout';

// The pages that offer more than one layout, and the layout each is drawn in. A page is listed here to get its switch's memory: the window's one layout document keeps the choice (`page/columnLayout`), and the list is what Settings and the
// palette offer, so they know a page without having drawn it. A layout only arranges: what is open, typed or selected is the page's, above its layouts.

/** One layout of a page: the id that is stored, and one noun that says what it shows. */
export type PageLayout = { readonly id: string; readonly label: string; readonly icon: IconName; readonly hint?: string | undefined };

/** A page with layouts: its name in the document (`<owner>/<page>`), its title and its layouts, two or three, of which the first is the default. */
export type PageWithLayouts = { readonly page: string; readonly title: string; readonly layouts: readonly [PageLayout, PageLayout, ...PageLayout[]] };

export const RELATIONSHIPS_LAYOUTS: PageWithLayouts = {
  page: 'host/relationships',
  title: 'Relationships',
  layouts: [{ id: 'list', label: 'List', icon: 'list-ordered' }, { id: 'graph', label: 'Graph', icon: 'network' }],
};

export const PAGES_WITH_LAYOUTS: readonly PageWithLayouts[] = [RELATIONSHIPS_LAYOUTS];

/** The layout that is on: the one chosen when this build has it, else the default. What is stored is not touched. */
export const layoutOn = (page: PageWithLayouts, chosen: string | undefined): string => (page.layouts.some((layout) => layout.id === chosen) ? (chosen as string) : page.layouts[0].id);

const NOT_KEPT: PageLayoutSnapshot = { layout: undefined, writable: false };
/** A window with nothing to keep a choice in: what is chosen lasts as long as the page is drawn. */
const NOWHERE: PageLayoutStore = { subscribe: () => () => undefined, waiting: () => false, unreadable: () => true, snapshot: () => NOT_KEPT, write: () => undefined };

export type ShownLayout = {
  /** The layout to draw. `undefined` while the window's first read of the choices is out: the page draws none of them then, so that the other one never flashes. */
  readonly layout: string | undefined;
  readonly choose: (layout: string) => void;
};

/** The layout a page is drawn in, and what its switch calls. The choice is kept for every window; where it cannot be kept, for this page while it is drawn. */
export function usePageLayout(page: PageWithLayouts): ShownLayout {
  const store = useContext(ColumnLayoutsContext)?.pages ?? NOWHERE;
  const kept = useSyncExternalStore(store.subscribe, () => store.snapshot(page.page));
  const unreadable = useSyncExternalStore(store.subscribe, store.unreadable);
  const [unkept, setUnkept] = useState<string>();
  return {
    layout: kept.writable || unreadable ? layoutOn(page, kept.writable ? kept.layout : unkept) : undefined,
    choose: (layout) => {
      if (kept.writable) {
        store.write(page.page, layout);
      } else {
        setUnkept(layout);
      }
    },
  };
}
