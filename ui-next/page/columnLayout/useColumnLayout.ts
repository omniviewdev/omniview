import type { DataTableLayout } from '@omniviewdev/kit';
import { createContext, useSyncExternalStore } from 'react';
import {
  INERT,
  INERT_DETAIL,
  type ColumnLayouts,
  type ColumnLayoutStore,
  type DetailArrangement,
  type DetailLayoutStore,
} from './store';

/** What a list is told of where its column choices are kept: its owner's view of the window's layout store and the scope the list's choices are filed under. */
export type ColumnLayoutBinding = { readonly store: ColumnLayoutStore; readonly scope: string };

/** The window's layout store, for the host's pages to find the view of their owner. Absent: a page that has no owner to keep them (a test, a standalone page) draws the columns it declares. */
export const ColumnLayoutsContext = createContext<ColumnLayouts | undefined>(undefined);

/**
 * The scope a list's choices are filed under: the exact type of resource it lists (its visual key, which is the same wherever and however often the list is opened), else the page's own id. One list of a plugin has one scope, so
 * every tab of it draws the same columns, in any connection.
 */
export function layoutScope(resourceType: string | undefined, pageId: string): string {
  return resourceType ?? `page:${pageId}`;
}

export type ColumnLayoutState = {
  /** The person's choice for the list, in the kit table's words; `undefined`: the defaults the columns declare. */
  readonly layout: DataTableLayout | undefined;
  /** What the table calls when the person changes the layout; `undefined` while a choice cannot be kept, and then the table offers none. */
  readonly onLayoutChange: ((next: DataTableLayout) => void) | undefined;
  /** What columns of other owners were last called, by id. */
  readonly names?: Readonly<Record<string, string>> | undefined;
};

/**
 * The layout of a list, through `useSyncExternalStore`: the list is drawn again only when ITS scope's content changes (the store keeps one snapshot for each scope, the same object until its content does), never for another
 * list's change, a remote write that leaves this list as it was, or the echo of this window's own write. `onLayoutChange` is the same function for as long as the scope is.
 */
export function useColumnLayout(binding: ColumnLayoutBinding | undefined): ColumnLayoutState {
  const store = binding?.store ?? INERT;
  const scope = binding?.scope ?? '';
  const state = useSyncExternalStore(store.subscribe, () => store.snapshot(scope));
  return {
    layout: state.layout,
    onLayoutChange: state.writable ? store.writer(scope) : undefined,
    names: state.names,
  };
}

/** What a detail page is told of where its tab and section choices are kept: its owner's view of the window's layout store and the scope the page's choices are filed under (`layoutScope`). The same shape as a list's. */
export type DetailLayoutBinding = { readonly store: DetailLayoutStore; readonly scope: string };

export type DetailLayoutState = {
  /** The person's order and hiding of the page's tabs and sections; nothing arranged says nothing. The same object until the scope's content changes. */
  readonly arrangement: DetailArrangement;
  /** What the page calls with the arrangement the person chose; `undefined` while a choice cannot be kept. */
  readonly onArrangementChange: ((next: DetailArrangement) => void) | undefined;
};

/** The arrangement of a detail page, through `useSyncExternalStore`: the page is drawn again only when ITS scope's content changes. */
export function useDetailLayout(binding: DetailLayoutBinding | undefined): DetailLayoutState {
  const store = binding?.store ?? INERT_DETAIL;
  const scope = binding?.scope ?? '';
  const state = useSyncExternalStore(store.subscribe, () => store.snapshot(scope));
  return {
    arrangement: state,
    onArrangementChange: state.writable ? store.writer(scope) : undefined,
  };
}

/** Whether the list's choices cannot be read (the owner's first read failed, or its document is another build's), as opposed to late: the list is drawn with the columns it declares and says which of the two it is. */
export function useColumnLayoutUnreadable(binding: ColumnLayoutBinding | undefined): boolean {
  const store = binding?.store ?? INERT;
  return useSyncExternalStore(store.subscribe, store.unreadable);
}

/** Whether the owner's first read is still out and within its time: the page that applies the choices waits to be drawn until it answers, so its columns are the person's from the first frame. */
export function useColumnLayoutWait(binding: ColumnLayoutBinding | undefined): boolean {
  const store = binding?.store ?? INERT;
  return useSyncExternalStore(store.subscribe, store.waiting);
}
