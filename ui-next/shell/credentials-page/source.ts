import type { ListFilterSource } from '@omniviewdev/runtime/ui/pages/v1';
import type { SlotRow } from './core/slots';
import type { Row } from './core/types';
import type { CredentialsSnapshot, CredentialsStore } from './store';

// What the list page is told of the store: its rows, whether they are being read, and how far they can be trusted. The page owns the filter, the sort and the search; the store owns what there is.

/** The identity of this list for the page's saved filters: one list, one scope. */
export const CONTEXT = 'credentials';

/**
 * The store as the list page's source. The rows are the store's, all of them, in the order the list opens in. A failure to read the status, or the plugins, beside rows is the footer's `Load failed` and Refresh asks again; the events connection that
 * dropped is `stale`, which the page says in its header after a grace and keeps the rows. Nothing is a banner over the list.
 */
export function sourceOf(
  snapshot: CredentialsSnapshot,
  store: Pick<CredentialsStore, 'refresh'>,
): ListFilterSource<Row> {
  const failed = snapshot.statusFailed || snapshot.inventory === 'failed';
  const refresh = async (): Promise<void> => store.refresh();
  return {
    state: !snapshot.loaded
      ? { kind: 'loading' }
      : failed
        ? {
            kind: 'failed',
            retry: () => {
              void refresh();
            },
          }
        : { kind: 'ready' },
    rows: snapshot.rows,
    complete: snapshot.loaded,
    refreshing: snapshot.reading,
    refresh,
    filtering: {
      contextKey: CONTEXT,
      received: snapshot.loaded ? 'snapshot' : 'none',
      enumeration: 'exhausted',
      access: snapshot.stale ? 'stale' : 'readable',
    },
  };
}

/** The identity of the connections' list for the page's saved filters. */
export const SLOT_CONTEXT = 'connections';

/**
 * The same store as the source of the connections' list: the rows are the slots of each connection (`core/slots.ts`), which need what each plugin declares, so the list is loading until the declarations are read as well. Nothing here is a banner over the list either.
 */
export function slotSourceOf(
  snapshot: CredentialsSnapshot,
  rows: readonly SlotRow[],
  declared: boolean,
  store: Pick<CredentialsStore, 'refresh'>,
): ListFilterSource<SlotRow> {
  const failed = snapshot.statusFailed || snapshot.inventory === 'failed';
  const refresh = async (): Promise<void> => store.refresh();
  const known = snapshot.loaded && declared;
  return {
    state: !known
      ? { kind: 'loading' }
      : failed
        ? {
            kind: 'failed',
            retry: () => {
              void refresh();
            },
          }
        : { kind: 'ready' },
    rows,
    complete: known,
    refreshing: snapshot.reading,
    refresh,
    filtering: {
      contextKey: SLOT_CONTEXT,
      received: known ? 'snapshot' : 'none',
      enumeration: 'exhausted',
      access: snapshot.stale ? 'stale' : 'readable',
    },
  };
}
