import { useContext, useState, useSyncExternalStore } from 'react';
import { ColumnLayoutsContext, type PageLayoutSnapshot, type PageLayoutStore } from '.';
import { layoutOn, type PageWithLayouts } from './pageLayouts';

// How a page reads its layout. Apart from the list of pages (`pageLayouts.ts`), which every start of the window holds for the palette, so that this is loaded with the pages that draw.

const NOT_KEPT: PageLayoutSnapshot = { layout: undefined, writable: false };
/** A window with nothing to keep a choice in: what is chosen lasts as long as the page is drawn. */
const NOWHERE: PageLayoutStore = {
  subscribe: () => () => undefined,
  waiting: () => false,
  unreadable: () => true,
  snapshot: () => NOT_KEPT,
  write: () => undefined,
};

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
    layout:
      kept.writable || unreadable
        ? layoutOn(page, kept.writable ? kept.layout : unkept)
        : undefined,
    choose: (layout) => {
      if (kept.writable) {
        store.write(page.page, layout);
      } else {
        setUnkept(layout);
      }
    },
  };
}
