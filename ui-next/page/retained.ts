import { useEffect, useMemo } from 'react';
import type { ListSource } from './definition';

// Stale-while-revalidate for list pages: a person who comes back to a list sees the rows of the last read at once, with the page saying it is refreshing, and the new read replaces them.
// The cache is the host's, so every plugin gets it without writing anything: the rows are what the plugin's own source published and are never changed. It lives in memory only (nothing
// is stored or sent) and is bounded in entries and in rows. It holds one connection's entries at a time: a list read in another connection drops the others, so rows of one cluster are never
// shown for another and a connection the person left holds no memory.

/** Most lists kept. */
export const MAX_RETAINED_LISTS = 12;
/** Most rows kept in all lists together; the oldest lists go first. */
export const MAX_RETAINED_ROWS = 20_000;

type Held = { readonly group: string; readonly source: ListSource<unknown> };

const held = new Map<string, Held>();
let rowsHeld = 0;

/** The lists kept now, for tests and the performance harness. */
export function retainedStats(): { readonly lists: number; readonly rows: number } {
  return { lists: held.size, rows: rowsHeld };
}

/** Forgets every kept list, or the ones of a group. */
export function forgetRetained(group?: string): void {
  for (const [key, entry] of held) {
    if (group === undefined || entry.group === group) {
      rowsHeld -= entry.source.rows.length;
      held.delete(key);
    }
  }
}

function keep(group: string, key: string, source: ListSource<unknown>): void {
  const previous = held.get(key);
  if (previous !== undefined) {
    rowsHeld -= previous.source.rows.length;
    held.delete(key);
  }

  // Lists of another connection are dropped: the group is the plugin and the connection the lists are read in.
  for (const [other, entry] of held) {
    if (entry.group !== group) {
      rowsHeld -= entry.source.rows.length;
      held.delete(other);
    }
  }

  if (source.rows.length > MAX_RETAINED_ROWS) {
    return;
  }

  held.set(key, { group, source });
  rowsHeld += source.rows.length;
  for (const [oldest, entry] of held) {
    if (held.size <= MAX_RETAINED_LISTS && rowsHeld <= MAX_RETAINED_ROWS) {
      break;
    }

    rowsHeld -= entry.source.rows.length;
    held.delete(oldest);
  }
}

/** A source with rows that are the plugin's and have been read to the end of what it said: the only kind worth keeping. */
function worthKeeping(source: ListSource<unknown>): boolean {
  if (source.state.kind !== 'ready' || source.refreshing || source.rows.length === 0) {
    return false;
  }

  const { filtering } = source as Partial<{ readonly filtering: { readonly access: string; readonly received: string } }>;
  return filtering === undefined || (filtering.access === 'readable' && filtering.received !== 'none');
}

function waiting(source: ListSource<unknown>): boolean {
  return source.state.kind === 'loading';
}

/**
 * The source the page draws. While the plugin's source is loading with nothing to show and the list was read before in the same connection, it is the rows of that read, ready and refreshing
 * (the page shows them, and says "Refreshing…", and offers no action on them); once the source has anything of its own, it is that. `group` names what a connection's lists have in common (the plugin and the
 * connection); `key` names the list (its page, the connection and the choice of scope). With no key nothing is kept: a page that has no stable identity cannot be kept.
 */
export function useRetainedSource<TSource extends ListSource<unknown>>(group: string | undefined, key: string | undefined, source: TSource): TSource {
  const loading = waiting(source);
  const earlier = useMemo(() => {
    const entry = loading && key !== undefined ? held.get(key) : undefined;
    return (entry?.group === group ? entry?.source : undefined) as TSource | undefined;
  }, [loading, key, group]);
  const { refresh } = source;
  const stale = useMemo(() => earlier === undefined ? undefined : { ...earlier, state: { kind: 'ready' as const }, refreshing: true, refresh }, [earlier, refresh]);
  const keepable = group !== undefined && key !== undefined && worthKeeping(source);
  useEffect(() => {
    if (keepable) {
      keep(group, key, source);
    }
  }, [keepable, group, key, source]);
  return stale ?? source;
}
