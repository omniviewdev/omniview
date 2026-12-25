import { Chip, ChipRow } from '@omniviewdev/kit';
import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useSyncExternalStore } from 'react';
import { catalogQueryKey } from '../../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog';
import type { Catalog } from '../../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import { connectionNameOf, type ConnectionNames } from '../connectionName';
import { drawnText } from './title';
import type { ActionItemV1 } from './types';

/** The name of a type in the catalogs the window already holds of a route. Nothing is read for it: a dialog opens over a page that has read them, or says no type. */
function useHeldTypeName(plugin: string, route: ActionItemV1['ref']['target']['route'], type: string | undefined): string | undefined {
  const client = useQueryClient();
  if (type === undefined) {
    return undefined;
  }

  // The key ends in the connection's generation: every generation the window holds is looked at, and the last one that names the type says it.
  const held = client.getQueriesData<Catalog>({ queryKey: catalogQueryKey(plugin, route, undefined).slice(0, -1) });
  return held.flatMap(([, catalog]) => catalog?.types ?? []).findLast((one) => one.type === type)?.displayName;
}

/** How many values of one part of a scope are named beside each other before the rest are counted. */
const NAMED = 3;

/** Each part of the targets' scopes with every value once: what differs between the targets of a batch is all said. */
function scopesOf(items: readonly ActionItemV1[]): ReadonlyArray<readonly [string, readonly string[]]> {
  const parts = new Map<string, Set<string>>();
  for (const { ref: { target } } of items) {
    for (const { dimension, value } of target.reference?.address.scope ?? []) {
      parts.set(dimension, (parts.get(dimension) ?? new Set()).add(value));
    }
  }

  return [...parts].map(([dimension, values]) => [dimension, [...values]]);
}

const chip = (key: string, label: string) => ({ key, label, chrome: 14, node: <Chip size="small" tone="neutral">{label}</Chip> });

/**
 * Where an action runs, as chips: the type of its target, the parts of its scope and the connection, each only where it is known. A connection is said by its name and never by its key
 * (`../connectionName.ts`). The items are one action's targets: several for a batch.
 */
export function ActionPlace({ items, names }: { readonly items: readonly ActionItemV1[]; readonly names: ConnectionNames }) {
  const [{ descriptor, ref: { target } }] = items;
  const { pluginID, route: { connection }, reference } = target;
  // A borrowed action runs on another plugin's connection: its name and its types are that plugin's.
  const owner = descriptor.connectionOwner ?? pluginID;
  const subscribe = useCallback((changed: () => void) => names.onListed(changed), [names]);
  const name = useSyncExternalStore(subscribe, () => (connection === '' ? undefined : connectionNameOf(undefined, names, owner, connection)));
  const type = useHeldTypeName(owner, target.route, reference?.address.type);
  const chips = [
    ...(type === undefined || type === '' ? [] : [chip('type', drawnText(type))]),
    ...scopesOf(items).flatMap(([dimension, values]) => [
      ...values.slice(0, NAMED).map((value) => chip(`${dimension}\u0000${value}`, `${drawnText(dimension)}: ${drawnText(value)}`)),
      ...(values.length > NAMED ? [chip(dimension, `${drawnText(dimension)}: +${String(values.length - NAMED)} more`)] : []),
    ]),
    ...(name === undefined ? [] : [chip('connection', drawnText(name))]),
  ];

  return chips.length === 0 ? null : <ChipRow items={chips} data-ov-action-place="" />;
}
