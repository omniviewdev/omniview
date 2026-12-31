import * as React from 'react';
import type { SourceViewClient } from './store';

// What the host says of the lists of a type that this window has open and that a page is not told by the hook that reads them: which values of the scope the person may not list, and when the source last confirmed the rows. The host's
// own list page says both, whoever wrote the page.

/** The values of a scope that a source refused, for a list that goes on without them. */
export interface RefusedValues {
  readonly dimension: string;
  readonly values: readonly string[];
  /** How many more there are. */
  readonly more: number;
}

export interface ListStanding {
  /** Of each list that was refused a part, in no order. */
  readonly refused: readonly RefusedValues[];
  /** When a source last confirmed the rows of one of the lists, in milliseconds. */
  readonly confirmedAt?: number;
  /** A list among them is read once and not followed, and a read of it serves those who refresh it soon after. */
  readonly readOnce?: boolean;
}

/**
 * The type whose list the page around says the refused values of, beside the rows of the rest. Every other reader of a list that was refused a part is told that it was refused: rows with no word of what is missing would read as all there are,
 * or as a list that still loads.
 */
export const RefusedToldContext = React.createContext<string | undefined>(undefined);

const NOTHING: ListStanding = Object.freeze({ refused: Object.freeze([]) });

/** What is asked of one dimension of a scope, as a list and as a person's choice say it. */
interface ScopeChoice {
  readonly dimension: string;
  readonly match: string;
  readonly values?: readonly string[] | null;
}

interface Lists {
  /** Each open list, with the scope that it reads. */
  readonly views: Map<SourceViewClient, readonly ScopeChoice[]>;
  /** Who listens, each with what stops its listening to a view. A view that nobody listens to delivers nothing. */
  readonly listeners: Map<() => void, Map<SourceViewClient, () => void>>;
}
const lists = new Map<string, Lists>();

const keyOf = (plugin: string, connection: string, type: string) =>
  JSON.stringify([plugin, connection, type]);

function listsOf(key: string): Lists {
  let held = lists.get(key);
  if (!held) lists.set(key, (held = { views: new Map(), listeners: new Map() }));
  return held;
}

function dropEmpty(key: string, held: Lists) {
  if (held.views.size === 0 && held.listeners.size === 0 && lists.get(key) === held)
    lists.delete(key);
}

/** Has the view of a list counted until the returned function is called. */
export function standIn(
  plugin: string,
  connection: string,
  type: string,
  view: SourceViewClient,
  scope: readonly ScopeChoice[] = [],
): () => void {
  const key = keyOf(plugin, connection, type);
  const held = listsOf(key);
  held.views.set(view, scope);
  for (const [listener, stops] of held.listeners) {
    stops.set(view, view.subscribe(listener));
    listener();
  }
  return () => {
    held.views.delete(view);
    for (const [listener, stops] of held.listeners) {
      stops.get(view)?.();
      stops.delete(view);
      listener();
    }
    dropEmpty(key, held);
  };
}

function listen(key: string, listener: () => void): () => void {
  const held = listsOf(key);
  const stops = new Map<SourceViewClient, () => void>();
  for (const view of held.views.keys()) stops.set(view, view.subscribe(listener));
  held.listeners.set(listener, stops);
  return () => {
    held.listeners.delete(listener);
    for (const stop of stops.values()) stop();
    dropEmpty(key, held);
  };
}

const valuesOf = (choice: ScopeChoice | undefined): readonly string[] | undefined =>
  choice?.match === 'oneOf' ? (choice.values ?? []) : undefined;

/** Whether the list reads all that is chosen, and no more where `only` is set: a dimension that is not chosen is one that the page shows whole. */
function reads(
  scope: readonly ScopeChoice[],
  chosen: readonly ScopeChoice[],
  only: boolean,
): boolean {
  if (
    only &&
    scope.some(
      (held) =>
        valuesOf(held) !== undefined &&
        !chosen.some(({ dimension }) => dimension === held.dimension),
    )
  )
    return false;
  return chosen.every((choice) => {
    const read = valuesOf(scope.find(({ dimension }) => dimension === choice.dimension));
    const wanted = valuesOf(choice);
    if (read === undefined) return !only || wanted === undefined;
    return (
      wanted !== undefined &&
      wanted.every((value) => read.includes(value)) &&
      (!only || read.every((value) => wanted.includes(value)))
    );
  });
}

/** The lists that a page of the choice shows. A list that stays open behind it, or in another tab, reads another scope and says nothing of this one. A page may read more than was chosen and show a part. */
function shown(held: Lists | undefined, chosen: readonly ScopeChoice[]): SourceViewClient[] {
  const views = [...(held?.views ?? [])];
  const exact = views.filter(([, scope]) => reads(scope, chosen, true));
  return (exact.length > 0 ? exact : views.filter(([, scope]) => reads(scope, chosen, false))).map(
    ([view]) => view,
  );
}

function standingOf(key: string, chosen: readonly ScopeChoice[]): string {
  const refused: RefusedValues[] = [];
  let confirmedAt: number | undefined;
  let readOnce: true | undefined;
  for (const view of shown(lists.get(key), chosen)) {
    const { status, state } = view.getSnapshot();
    if (status?.refused) {
      const { dimension, values, more } = status.refused;
      const wanted = valuesOf(chosen.find((choice) => choice.dimension === dimension));
      const named = (values ?? []).filter((value) => wanted?.includes(value) ?? true);
      if (named.length > 0 || more) refused.push({ dimension, values: named, more: more ?? 0 });
    }
    if (view.mode === 'snapshot') readOnce = true;
    if (state.asOf !== undefined) confirmedAt = Math.max(confirmedAt ?? 0, Date.parse(state.asOf));
  }
  return refused.length === 0 && confirmedAt === undefined
    ? ''
    : JSON.stringify({ refused, confirmedAt, readOnce });
}

const EVERYTHING: readonly ScopeChoice[] = Object.freeze([]);

/** What the host says of the open list of a type through a connection that shows what the person chose of its scope. */
export function useListStanding(
  plugin: string,
  connection = '',
  type = '',
  chosen: readonly ScopeChoice[] = EVERYTHING,
): ListStanding {
  const key = keyOf(plugin, connection, type);
  const subscribe = React.useCallback((listener: () => void) => listen(key, listener), [key]);
  const told = React.useSyncExternalStore(subscribe, () => standingOf(key, chosen));
  return React.useMemo(() => (told === '' ? NOTHING : (JSON.parse(told) as ListStanding)), [told]);
}
