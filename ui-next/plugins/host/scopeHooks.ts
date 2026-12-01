import { useEffect, useMemo, useSyncExternalStore } from 'react';
import type { ScopeDimensionV1, ScopeSelectionV1 } from '../contract/v1';
import type { ScopeControl, ScopeControls } from './connectionName';
import { faceText, pickerOf, type HostScopes, type ScopeSelectionStore, type ScopeValuesState, type ScopeValuesStore } from './scopes';

// How the window's React tree reads what a person chose in a connection (SC1). The choice is the window's and the connection's: one store holds it (`scopes/selection.ts`), and every reader subscribes to what it is about, the plugin, the connection and the
// dimensions that plugin declared. A store answers the same array until one of its entries changes, so a reader is drawn again for a change of its own choice and for no other: a page of another connection, another plugin's page and the sidebar of another
// connection are left alone.

const ABSENT = { subscribe: (): (() => void) => () => undefined, getSnapshot: (): undefined => undefined };

/**
 * What the person chose in a connection, as a page's or the sidebar's context tells it (`ContextV1.scope`): one entry for each dimension the plugin declared, in order, the same array until the choice changes. `undefined` when there is nothing to tell: the window keeps no
 * choice, the route names no connection, or the plugin declares no dimension.
 */
export function useScope(selection: ScopeSelectionStore | undefined, plugin: string | undefined, connection: string | undefined, dimensions: readonly ScopeDimensionV1[] | undefined): readonly ScopeSelectionV1[] | undefined {
  const asked = selection !== undefined && plugin !== undefined && connection !== undefined && dimensions !== undefined && dimensions.length > 0;
  return useSyncExternalStore(asked ? selection.subscribe : ABSENT.subscribe, asked ? () => selection.get(plugin, connection, dimensions) : ABSENT.getSnapshot);
}

/** The state of the values of each dimension, as an external store: its snapshot is one array, the same one until a state in it changes. */
function followed(values: ScopeValuesStore, plugin: string, connection: string, dimensions: readonly ScopeDimensionV1[]) {
  let last: readonly ScopeValuesState[] | undefined;
  return {
    subscribe: values.subscribe,
    getSnapshot: (): readonly ScopeValuesState[] => {
      const next = dimensions.map(({ dimension }) => values.get(plugin, connection, dimension));
      if (last?.length !== next.length || last.some((state, index) => state !== next[index])) {
        last = next;
      }

      return last;
    },
  };
}

/** What the backend listed of each dimension of the connection, and how the read stands: one entry for each, in order, the same array until one changes. `undefined` when no picker is to be made (the same cases as `useScope`). */
function useScopeValues(values: ScopeValuesStore | undefined, plugin: string | undefined, connection: string | undefined, dimensions: readonly ScopeDimensionV1[] | undefined): readonly ScopeValuesState[] | undefined {
  const source = useMemo(
    () => (values === undefined || plugin === undefined || connection === undefined || dimensions === undefined || dimensions.length === 0 ? undefined : followed(values, plugin, connection, dimensions)),
    [values, plugin, connection, dimensions],
  );
  return useSyncExternalStore(source?.subscribe ?? ABSENT.subscribe, source?.getSnapshot ?? ABSENT.getSnapshot);
}

/**
 * What the window makes of the faces that name a dimension of the plugin on screen, in the connection the tab on screen is read in (`laneFor`): the text each says and the picker it opens, made from what is chosen and what the backend listed. A picker's open reads
 * the values again, a choice made in it is the connection's, and a read it started ends with the connection the tab leaves. `undefined` when the window makes none: it keeps no choice, the route names no connection, or the plugin declares no dimension. The same function, so the same
 * texts and pickers, until what they are made from changes.
 */
export function useScopeControls(scopes: HostScopes | undefined, plugin: string | undefined, connection: string | undefined, dimensions: readonly ScopeDimensionV1[] | undefined): ScopeControls | undefined {
  const chosen = useScope(scopes?.selection, plugin, connection, dimensions);
  const listed = useScopeValues(scopes?.values, plugin, connection, dimensions);
  useEffect(() => {
    if (scopes === undefined || plugin === undefined || connection === undefined || dimensions === undefined) {
      return undefined;
    }

    return () => {
      for (const { dimension } of dimensions) {
        scopes.values.abort(plugin, connection, dimension);
      }
    };
  }, [scopes, plugin, connection, dimensions]);

  return useMemo(() => {
    if (scopes === undefined || plugin === undefined || connection === undefined || dimensions === undefined || chosen === undefined || listed === undefined) {
      return undefined;
    }

    const controls = new Map<string, ScopeControl>();
    dimensions.forEach((dimension, index) => {
      const selection = chosen[index];
      const values = listed[index];
      if (selection !== undefined && values !== undefined) {
        controls.set(dimension.dimension, {
          text: faceText(dimension, selection),
          picker: pickerOf({
            dimension,
            values,
            selection,
            onChange: (ids) => {
              scopes.selection.set(plugin, connection, dimension, ids);
            },
            onOpen: () => {
              void scopes.values.refresh(plugin, connection, dimension.dimension);
            },
          }),
        });
      }
    });
    return (name: string) => controls.get(name);
  }, [scopes, plugin, connection, dimensions, chosen, listed]);
}
