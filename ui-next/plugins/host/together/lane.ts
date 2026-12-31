import { useMemo, useSyncExternalStore } from 'react';
import type { ScopeDimensionV1, ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { HostConnection } from '../../../shell/connections/types';
import type { ShellLaneFace } from '../../../shell/registration';
import { faceText, pickerOf, type ScopeValuesState, type ScopeValuesStore } from '../scopes';
import { compareValues } from '../scopes/order';
import type { ListRecords } from './route';
import type { Sets, Together } from './sets';
import type { Nouns } from './words';

// What the list is narrowed to. The choice is of this place alone: no connection's own choice is read or changed by it.

/** The dimensions of the plugin that a list is narrowed by: those that are a column of it. */
export const dimensionsOf = (
  dimensions: readonly ScopeDimensionV1[] | undefined,
  { columns }: Pick<ListRecords, 'columns'>,
): readonly ScopeDimensionV1[] =>
  dimensions?.filter(({ dimension }) => columns.includes(dimension)) ?? [];

export const chosenIn = (
  set: Pick<Together, 'scope'> | undefined,
  { dimension }: Pick<ScopeDimensionV1, 'dimension'>,
): ScopeSelectionV1 => {
  const values = set?.scope?.[dimension] ?? [];
  return values.length === 0 ? { dimension, match: 'any' } : { dimension, match: 'oneOf', values };
};

export type Values = { readonly name: string; readonly state: ScopeValuesState };

/** The values that any of the connections has, and of one that a single one has, whose it is. While one of them reads, the list is being read. */
export function valuesOf(all: readonly Values[]): {
  readonly state: ScopeValuesState;
  readonly only: ReadonlyMap<string, string>;
  /** Those that did not say which they have. */
  readonly refused: readonly string[];
} {
  const owners = new Map<string, string[]>();
  for (const { name, state } of all) {
    for (const value of state.values) {
      owners.set(value, [...(owners.get(value) ?? []), name]);
    }
  }

  const values = [...owners.keys()].sort(compareValues);
  const states = all.map(({ state }) => state);
  const status = (wanted: ScopeValuesState['status']) =>
    states.some((state) => state.status === wanted);
  // A value that is missing is only said to be so by a list of them all.
  const listed = states.length > 0 && states.every((state) => state.status === 'ready');
  const failed = states.find((state) => state.status === 'failed');
  const state: ScopeValuesState = status('loading')
    ? { status: 'loading', values, kept: false }
    : listed
      ? { status: 'ready', values }
      : failed !== undefined && values.length === 0
        ? { status: 'failed', values, code: failed.code, kept: false }
        : { status: 'idle', values };
  return {
    state,
    refused: all.flatMap((one) => (one.state.status === 'failed' ? [one.name] : [])),
    // While one of them is not known, a value may be in it too.
    only:
      all.length < 2 || !listed
        ? new Map()
        : new Map(
            [...owners].flatMap(([value, names]) =>
              names.length === 1 ? [[value, names[0]]] : [],
            ),
          ),
  };
}

const nothing = (): (() => void) => () => undefined;

/** The faces of a list over several connections, in the line of its page: one for each dimension that it is narrowed by. */
export function useTogetherLane({
  sets,
  set,
  members,
  names,
  connections,
  dimensions,
  values,
  reaches,
}: {
  readonly sets: Sets | undefined;
  readonly set: Together | undefined;
  readonly members: readonly string[];
  readonly names: readonly string[];
  readonly connections: readonly HostConnection[];
  readonly dimensions: readonly ScopeDimensionV1[];
  readonly values: ScopeValuesStore | undefined;
  readonly reaches: Nouns;
}): readonly ShellLaneFace[] | undefined {
  const plugin = set?.plugin ?? '';
  const read = useMemo(() => {
    let last: readonly ScopeValuesState[] = [];
    return () => {
      const next =
        values === undefined
          ? []
          : dimensions.flatMap(({ dimension }) =>
              members.map((key) => values.get(plugin, key, dimension)),
            );
      if (next.length !== last.length || next.some((one, at) => one !== last[at])) {
        last = next;
      }

      return last;
    };
  }, [values, dimensions, members, plugin]);
  const states = useSyncExternalStore(values?.subscribe ?? nothing, read);
  return useMemo(() => {
    if (sets === undefined || set === undefined || dimensions.length === 0) {
      return undefined;
    }

    // The backend of a connection that is not connected refuses the question.
    const up = new Set(
      connections.flatMap((row) =>
        row.plugin === set.plugin && row.state === 'connected' ? [row.key] : [],
      ),
    );
    return dimensions.map((dimension, at): ShellLaneFace => {
      const here = members.flatMap((key, member): readonly Values[] => {
        const state = states[at * members.length + member];
        return up.has(key) && state !== undefined ? [{ name: names[member], state }] : [];
      });
      const { state, only, refused } = valuesOf(here);
      const notes = [
        ...(here.length < members.length && here.length > 0
          ? [
              `Of ${String(here.length)} of ${String(members.length)} ${reaches.other}. The others are not connected.`,
            ]
          : []),
        ...(refused.length > 0 && refused.length < here.length
          ? [`${refused.join(', ')} did not say which there are.`]
          : []),
      ];
      const selection = chosenIn(set, dimension);
      const picker = pickerOf({
        dimension,
        values: state,
        selection,
        onChange: (ids) => {
          sets.change(set.id, { scope: { ...set.scope, [dimension.dimension]: ids } });
        },
        onOpen: () => {
          for (const key of members) {
            if (up.has(key)) {
              void values?.refresh(set.plugin, key, dimension.dimension);
            }
          }
        },
      });
      return {
        label: dimension.label,
        icon: dimension.icon,
        text: faceText(dimension, selection),
        dimension: dimension.dimension,
        picker: {
          ...picker,
          options: picker.options.map((option) => {
            const owner = only.get(option.id);
            return owner === undefined ? option : { ...option, detail: `only ${owner}` };
          }),
          ...(notes.length > 0 ? { note: notes.join(' ') } : {}),
        },
      };
    });
  }, [sets, set, dimensions, members, names, connections, states, values, reaches]);
}
