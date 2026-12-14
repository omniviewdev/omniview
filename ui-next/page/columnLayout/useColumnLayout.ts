import type { DataTableLayout } from '@omniviewdev/kit';
import { createContext, useSyncExternalStore } from 'react';
import type { ColumnLayouts, ColumnLayoutSnapshot, ColumnLayoutStore } from './store';

/** What a list is told of where its column choices are kept: its owner's store and the scope the list's choices are filed under. */
export type ColumnLayoutBinding = {
  readonly store: ColumnLayoutStore;
  readonly scope: string;
};

/** The window's stores of column choices, for the host's pages to find the one of their owner. Absent: a page that has no owner to keep them (a test, a standalone page) draws the columns it declares. */
export const ColumnLayoutsContext = createContext<ColumnLayouts | undefined>(undefined);

/**
 * The scope a list's choices are filed under: the exact type of resource it lists (its visual key, which is the same wherever and however often the list is opened), else the page's own id. One list of a plugin has one scope, so
 * every tab of it draws the same columns, in any connection.
 */
export function layoutScope(resourceType: string | undefined, pageId: string): string {
  return resourceType ?? `page:${pageId}`;
}

const NO_SCOPE: ColumnLayoutSnapshot = { layout: undefined, writable: false };

/** A store that holds nothing for every scope: what a list with no owner to keep its choices reads. */
const INERT: ColumnLayoutStore = {
  subscribe: () => () => undefined,
  snapshot: () => NO_SCOPE,
  waiting: () => false,
  unreadable: () => false,
  writer: () => () => undefined,
  activate: () => undefined,
  flush: () => undefined,
  dispose: () => undefined,
};

export type ColumnLayoutState = {
  /** The person's choice for the list, in the kit table's words; `undefined`: the defaults the columns declare. */
  readonly layout: DataTableLayout | undefined;
  /** What the table calls when the person changes the layout; `undefined` while a choice cannot be kept, and then the table offers none. */
  readonly onLayoutChange: ((next: DataTableLayout) => void) | undefined;
};

/**
 * The layout of a list, through `useSyncExternalStore`: the list is drawn again only when ITS scope's content changes (the store keeps one snapshot for each scope, the same object until its content does), never for another
 * list's change, a remote write that leaves this list as it was, or the echo of this window's own write. `onLayoutChange` is the same function for as long as the scope is.
 */
export function useColumnLayout(binding: ColumnLayoutBinding | undefined): ColumnLayoutState {
  const store = binding?.store ?? INERT;
  const scope = binding?.scope ?? '';
  const state = useSyncExternalStore(store.subscribe, () => store.snapshot(scope));
  return { layout: state.layout, onLayoutChange: state.writable ? store.writer(scope) : undefined };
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
