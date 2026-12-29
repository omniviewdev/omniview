import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { NoticesStore } from '../../../shell/core/notices';
import type { ScopeDimensionV1, ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { ScopeControl, ScopeControls } from '../../../shell/connections/connectionName';
import {
  faceText,
  MAX_CHOICES,
  MAX_VALUES,
  pickerOf,
  type HostScopes,
  type ScopeSelectionStore,
  type ScopeValuesState,
  type ScopeValuesStore,
} from '.';

// How the window's React tree reads what a person chose in a connection (SC1). The choice is the window's and the connection's: one store holds it (`selection.ts`), and every reader subscribes to what it is about, the plugin, the connection and the
// dimensions that plugin declared. A store answers the same array until one of its entries changes, so a reader is drawn again for a change of its own choice and for no other: a page of another connection, another plugin's page and the sidebar of another
// connection are left alone.

const ABSENT = {
  subscribe: (): (() => void) => () => undefined,
  getSnapshot: (): undefined => undefined,
};

/**
 * What the person chose in a connection, as a page's or the sidebar's context tells it (`ContextV1.scope`): one entry for each dimension the plugin declared, in order, the same array until the choice changes. `undefined` when there is nothing to tell: the window keeps no
 * choice, the route names no connection, or the plugin declares no dimension.
 */
export function useScope(
  selection: ScopeSelectionStore | undefined,
  plugin: string | undefined,
  connection: string | undefined,
  dimensions: readonly ScopeDimensionV1[] | undefined,
): readonly ScopeSelectionV1[] | undefined {
  const asked =
    selection !== undefined &&
    plugin !== undefined &&
    connection !== undefined &&
    dimensions !== undefined &&
    dimensions.length > 0;
  return useSyncExternalStore(
    asked ? selection.subscribe : ABSENT.subscribe,
    asked ? () => selection.get(plugin, connection, dimensions) : ABSENT.getSnapshot,
  );
}

/** The state of the values of each dimension, as an external store: its snapshot is one array, the same one until a state in it changes. */
function followed(
  values: ScopeValuesStore,
  plugin: string,
  connection: string,
  dimensions: readonly ScopeDimensionV1[],
) {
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
function useScopeValues(
  values: ScopeValuesStore | undefined,
  plugin: string | undefined,
  connection: string | undefined,
  dimensions: readonly ScopeDimensionV1[] | undefined,
): readonly ScopeValuesState[] | undefined {
  const source = useMemo(
    () =>
      values === undefined ||
      plugin === undefined ||
      connection === undefined ||
      dimensions === undefined ||
      dimensions.length === 0
        ? undefined
        : followed(values, plugin, connection, dimensions),
    [values, plugin, connection, dimensions],
  );
  return useSyncExternalStore(
    source?.subscribe ?? ABSENT.subscribe,
    source?.getSnapshot ?? ABSENT.getSnapshot,
  );
}

/**
 * What the window makes of the faces that name a dimension of the plugin on screen, in the connection the tab on screen is read in (`laneFor`): the text each says and the picker it opens, made from what is chosen and what the backend listed. A picker's open reads
 * the values again, a choice made in it is the connection's, and a read it started ends with the connection the tab leaves. `undefined` when the window makes none: it keeps no choice, the route names no connection, or the plugin declares no dimension. The same function, so the same
 * texts and pickers, until what they are made from changes. A choice the window cannot keep (`ScopeSelectionStore.set` answered `false`: it keeps at most 512 choices) is told in `notices` as an error, once for each press, and the face stays as it was.
 */
export function useScopeControls(
  scopes: HostScopes | undefined,
  plugin: string | undefined,
  connection: string | undefined,
  dimensions: readonly ScopeDimensionV1[] | undefined,
  notices: Pick<NoticesStore, 'notify'> | undefined,
): ScopeControls | undefined {
  const chosen = useScope(scopes?.selection, plugin, connection, dimensions);
  const listed = useScopeValues(scopes?.values, plugin, connection, dimensions);
  useEffect(() => {
    if (
      scopes === undefined ||
      plugin === undefined ||
      connection === undefined ||
      dimensions === undefined
    ) {
      return undefined;
    }

    return () => {
      for (const { dimension } of dimensions) {
        scopes.values.abort(plugin, connection, dimension);
      }
    };
  }, [scopes, plugin, connection, dimensions]);

  return useMemo(() => {
    if (
      scopes === undefined ||
      plugin === undefined ||
      connection === undefined ||
      dimensions === undefined ||
      chosen === undefined ||
      listed === undefined
    ) {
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
              if (!scopes.selection.set(plugin, connection, dimension, ids)) {
                notices?.notify({
                  severity: 'error',
                  title: `Couldn't keep the choice of ${dimension.label}`,
                  detail: `A window keeps at most ${String(MAX_CHOICES)} choices, each of at most ${String(MAX_VALUES)} values.`,
                  initiator: 'user',
                });
              }
            },
            onOpen: () => {
              void scopes.values.refresh(plugin, connection, dimension.dimension);
            },
          }),
        });
      }
    });
    return (name: string) => controls.get(name);
  }, [scopes, plugin, connection, dimensions, chosen, listed, notices]);
}

/**
 * Follows the values of the dimensions whose controls the lane on screen draws, in the connection the page is read in, while it draws them (SC1, S5b): the host says when the plugin's backend lists them otherwise, so a picker that is open, and what a chosen value that
 * is gone says, follow it with no timer. `connection` is `undefined` while there is nothing to follow in: no connection, or one that is not connected (its backend refuses a watch, and a watch is asked again when the connection is connected). `dimensions` is what the page
 * on screen places a control of, and `undefined` while the page has said nothing yet: a page a tab is moved to publishes its frame after its first draw, and that first draw is no lane that went. What was followed in the plugin's connection stays followed through it, so
 * that going from a page of a connection to another page of it does not let go of the stream the plugin holds for the window and ask for another; a dimension is let go of when a page that has said places no control for it, and all of them when the plugin or the
 * connection is another.
 */
export function useScopeFollow(
  values: ScopeValuesStore | undefined,
  plugin: string | undefined,
  connection: string | undefined,
  dimensions: readonly string[] | undefined,
): void {
  const said = dimensions === undefined ? undefined : JSON.stringify([...dimensions].sort());
  // State kept from the render before, as the window keeps what it derives from what changed: what a page last said of its controls, and where it said it.
  const [last, setLast] = useState({ plugin, connection, said: said ?? '[]' });
  if (
    said !== undefined &&
    (last.plugin !== plugin || last.connection !== connection || last.said !== said)
  ) {
    setLast({ plugin, connection, said });
  }

  const followed =
    said ?? (last.plugin === plugin && last.connection === connection ? last.said : '[]');
  useEffect(() => {
    const wanted = JSON.parse(followed) as readonly string[];
    if (
      values === undefined ||
      plugin === undefined ||
      connection === undefined ||
      wanted.length === 0
    ) {
      return undefined;
    }

    const stops = wanted.map((dimension) => values.follow(plugin, connection, dimension));
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  }, [values, plugin, connection, followed]);
}
