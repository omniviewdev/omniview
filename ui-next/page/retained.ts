import { useEffect, useMemo, useState } from 'react';
import type { ListSource } from './definition';
import type { ListSelectionAction } from './selection';

// Stale-while-revalidate for list pages: a person who comes back to a list sees the rows of the last read after the first paint, with the page saying it is refreshing, and the new read replaces them.
// The cache is the host's, so every plugin gets it without writing anything. It holds the rows a source published, whether they are the whole set, and the evidence they were read under (never the source, which
// would keep the plugin's hook alive); the row objects are the plugin's and are never copied or changed. It lives in memory only (nothing is stored or sent), is bounded in lists and rows, holds one plugin
// generation's lists in one connection at a time, and is fenced by that generation: a plugin that reloads leaves nothing of its old rows to show.

/** Most lists kept. */
export const MAX_RETAINED_LISTS = 12;
/** Most rows kept in all lists together; the oldest lists go first. */
export const MAX_RETAINED_ROWS = 20_000;

/** What a page offered on its rows the last time it was ready: the selection actions, as the toolbar and the table's selection column draw them. */
export type OfferedAction = Pick<ListSelectionAction<unknown>, 'id' | 'label' | 'icon' | 'tone'>;

type Evidence = { readonly contextKey: string; readonly access: string; readonly received: string; readonly enumeration: string };
type Filtering = Partial<{ readonly filtering: Evidence }>;
type Held = {
  readonly group: string;
  readonly plugin: string;
  readonly generation: string;
  readonly rows: readonly unknown[];
  readonly complete: boolean;
  readonly filtering: Evidence | undefined;
};

const held = new Map<string, Held>();
/** What each list offered, kept apart from its rows: a list with no rows still remembers whether its page offers selection. */
const offered = new Map<string, readonly OfferedAction[]>();
let rowsHeld = 0;

/** The lists kept now, for tests and the performance harness. */
export function retainedStats(): { readonly lists: number; readonly rows: number } {
  return { lists: held.size, rows: rowsHeld };
}

function drop(key: string): void {
  const entry = held.get(key);
  if (entry !== undefined) {
    rowsHeld -= entry.rows.length;
    held.delete(key);
  }
}

/** Forgets every kept list, or the ones of a group (a plugin generation in a connection). */
export function forgetRetained(group?: string): void {
  for (const [key, entry] of held) {
    if (group === undefined || entry.group === group) {
      drop(key);
    }
  }

  if (group === undefined) {
    offered.clear();
  }
}

/** Forgets what a plugin kept under any generation but the one that runs now: its old rows were built by code that is gone. */
export function forgetOtherGenerations(plugin: string, generation: string): void {
  for (const [key, entry] of held) {
    if (entry.plugin === plugin && entry.generation !== generation) {
      drop(key);
    }
  }
}

/** What the page of this list offered on its rows when it was last ready. */
export function recallOffered(key: string | undefined): readonly OfferedAction[] | undefined {
  return key === undefined ? undefined : offered.get(key);
}

export function rememberOffered(key: string, actions: readonly OfferedAction[]): void {
  if (!offered.has(key) && offered.size >= MAX_RETAINED_LISTS * 4) {
    offered.delete(offered.keys().next().value!);
  }

  offered.delete(key);
  offered.set(key, actions);
}

type Scope = { readonly plugin: string; readonly generation: string; readonly connection: string };

function keep(scope: Scope, key: string, source: ListSource<unknown>): void {
  const group = JSON.stringify([scope.plugin, scope.generation, scope.connection]);
  drop(key);
  // Lists of another connection or generation are dropped: one connection's rows are never held beside another's.
  for (const [other, entry] of held) {
    if (entry.group !== group) {
      drop(other);
    }
  }

  if (source.rows.length > MAX_RETAINED_ROWS) {
    return;
  }

  const { filtering } = source as Filtering;
  held.set(key, {
    group, plugin: scope.plugin, generation: scope.generation, rows: source.rows, complete: source.complete,
    filtering: filtering === undefined ? undefined : { contextKey: filtering.contextKey, access: filtering.access, received: filtering.received, enumeration: filtering.enumeration },
  });
  rowsHeld += source.rows.length;
  for (const [oldest, entry] of held) {
    if (held.size <= MAX_RETAINED_LISTS && rowsHeld <= MAX_RETAINED_ROWS) {
      break;
    }

    rowsHeld -= entry.rows.length;
    held.delete(oldest);
  }
}

/** A source that was ready, with rows, and (for a filter list) authorised: the only kind worth keeping. */
function worthKeeping(source: ListSource<unknown>): boolean {
  if (source.state.kind !== 'ready' || source.refreshing || source.rows.length === 0) {
    return false;
  }

  const { filtering } = source as Filtering;
  return filtering === undefined || (filtering.access === 'readable' && filtering.received !== 'none');
}

/**
 * Whether the plugin's present evidence lets an earlier read be shown: a list with no evidence, or one whose access is neither unavailable nor denied and which has either received nothing (it names no publication), or names the one still
 * being resolved (`pending`), or the one the rows were read under. Anything else is the plugin saying the earlier rows are not the current authority's.
 */
function mayShow(evidence: Pick<Evidence, 'access' | 'received' | 'contextKey'> | undefined, earlier: Held): boolean {
  if (evidence === undefined) {
    return earlier.filtering === undefined;
  }

  // Evidence that has received nothing names no publication, so its key (which changes with every read that is resolved) cannot contradict the earlier one.
  return evidence.access !== 'unavailable' && evidence.access !== 'denied'
    && (evidence.received === 'none' || evidence.contextKey === 'pending' || evidence.contextKey === earlier.filtering?.contextKey);
}

export type Retained<TSource> = {
  /** What the page draws. */
  readonly source: TSource;
  /** The rows are those of an earlier read: the page offers nothing on them. */
  readonly retained: boolean;
};

/**
 * The source the page draws. The first commit of a visit is always the plugin's own source (the chrome and the placeholder rows, no heavier than a first visit); once that is on screen the earlier rows replace the
 * placeholders in a transition, so the cache never makes the first paint later. They are shown only while the plugin's source is loading and its evidence allows it (`mayShow`), ready and refreshing; once the source
 * has anything of its own, it is that. `scope` names the plugin generation and connection the lists are read in; `key` names the list. With no scope or key nothing is kept.
 */
export function useRetainedSource<TSource extends ListSource<unknown>>(scope: Scope | undefined, key: string | undefined, source: TSource): Retained<TSource> {
  const loading = source.state.kind === 'loading';
  const evidence = (source as Filtering).filtering;
  const hasEvidence = evidence !== undefined;
  const access = evidence?.access;
  const received = evidence?.received;
  const contextKey = evidence?.contextKey;
  const group = scope === undefined ? undefined : JSON.stringify([scope.plugin, scope.generation, scope.connection]);
  const earlier = useMemo(() => {
    const entry = loading && key !== undefined ? held.get(key) : undefined;
    return entry !== undefined && entry.group === group && mayShow(hasEvidence ? { access: access ?? '', received: received ?? '', contextKey: contextKey ?? '' } : undefined, entry) ? entry : undefined;
  }, [loading, key, group, hasEvidence, access, received, contextKey]);
  const { refresh } = source;
  const stale = useMemo(() => earlier === undefined ? undefined : {
    ...source, rows: earlier.rows, complete: earlier.complete, state: { kind: 'ready' as const }, refreshing: true, refresh,
    ...(earlier.filtering === undefined ? {} : { filtering: earlier.filtering }),
  },
  // eslint-disable-next-line react-hooks/exhaustive-deps
  [earlier, refresh]);
  // The earlier rows are let in after the first paint of the visit: a frame later than the one that painted the chrome and the placeholder rows, so they never delay it.
  const [painted, setPainted] = useState(false);
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const frame = requestAnimationFrame(() => {
      timer = setTimeout(() => {
        setPainted(true);
      });
    });
    return () => {
      cancelAnimationFrame(frame);
      clearTimeout(timer);
    };
  }, []);
  const keepable = scope !== undefined && key !== undefined && worthKeeping(source);
  useEffect(() => {
    if (keepable) {
      keep(scope, key, source);
    }
  }, [keepable, scope, key, source]);
  const shown = loading && painted ? stale : undefined;
  return { source: shown ?? source, retained: shown !== undefined };
}
