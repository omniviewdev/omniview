import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { Chip, Sheet, Stack, tip, type SheetProps, type IdentityRef } from '@omniviewdev/kit';
import { QueryClientContext } from '@tanstack/react-query';
import { useCallback, useContext, useId, useSyncExternalStore } from 'react';
import { catalogQueryKey } from '../../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog';
import type {
  Catalog,
  ResourceAddress,
} from '../../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import { connectionNameOf, type ConnectionNames } from '../../../shell/connections/connectionName';
import { ConnectionInWords } from '../../../shell/organization/environment';
import { drawnText } from '../../../consent/words';
import { actionTitle, counted } from './title';
import type { ActionItemV1 } from './types';
import styles from './ActionPlace.module.css';

/** The types of the catalogs the window already holds of a route. Nothing is read for them: a dialog opens over a page that has read them, or says no type. */
function useHeldTypes(
  plugin: string,
  route: ActionItemV1['ref']['target']['route'],
): Catalog['types'] {
  // A form is also drawn where nothing was read, with no store of reads: there are no types then.
  const client = useContext(QueryClientContext);
  // The key ends in the connection's generation: every generation the window holds is looked at.
  const held =
    client?.getQueriesData<Catalog>({
      queryKey: catalogQueryKey(plugin, route, undefined).slice(0, -1),
    }) ?? [];
  return held.flatMap(([, catalog]) => catalog?.types ?? []);
}

/** A type of the held catalogs: the last one that names it says it. */
export function useHeldType(
  plugin: string,
  route: ActionItemV1['ref']['target']['route'],
  type: string | undefined,
): Catalog['types'][number] | undefined {
  const types = useHeldTypes(plugin, route);
  return type === undefined ? undefined : types.findLast((one) => one.type === type);
}

/** The names of the types of the held catalogs, by their tokens. */
export function useHeldKinds(
  plugin: string,
  route: ActionItemV1['ref']['target']['route'],
): ReadonlyMap<string, string> {
  return new Map(useHeldTypes(plugin, route).map(({ type, displayName }) => [type, displayName]));
}

/** `actionTitle` of a dialog, which names several chosen objects of one kind by that kind where the window holds its name. */
export function useActionTitle(
  items: readonly ActionItemV1[],
  targets: number,
  subject?: string,
): string {
  const [first] = items;
  const {
    descriptor,
    ref: { target },
  } = first;
  const kinds = useHeldKinds(descriptor.connectionOwner ?? target.pluginID, target.route);
  const type = target.reference?.address.type;
  const one =
    descriptor.accepts !== undefined &&
    items.every(({ ref }) => ref.target.reference?.address.type === type);
  const kind = one && type !== undefined ? kinds.get(type) : undefined;
  return actionTitle(first, targets, subject, kind === '' ? undefined : kind);
}

/** The most values of a scope that the tip and the name of its count list before they count the rest. */
const LISTED = 40;

/** Each part of the targets' scopes with every value once: what differs between the targets of a batch is all said. */
function scopesOf(
  items: readonly ActionItemV1[],
): ReadonlyArray<readonly [string, readonly string[]]> {
  const parts = new Map<string, Set<string>>();
  for (const {
    ref: { target },
  } of items) {
    for (const { dimension, value } of target.reference?.address.scope ?? []) {
      parts.set(dimension, (parts.get(dimension) ?? new Set()).add(value));
    }
  }

  return [...parts].map(([dimension, values]) => [dimension, [...values]]);
}

/** A name that is cut in its middle where the line is too short, so that the end that tells it from its siblings is kept. */
const chip = (key: string, text: string, said: string = text, identity?: IdentityRef) => (
  <Chip key={key} size="small" tone="neutral" cut="middle" tip={said} identity={identity}>
    {text}
  </Chip>
);

/** What a person chose: one object by its kind and name, several as their number with the list of them. */
function Chosen({
  chosen,
  kinds,
}: {
  readonly chosen: readonly ResourceAddress[];
  readonly kinds: ReadonlyMap<string, string>;
}) {
  const [first, second] = chosen;
  const mixed = chosen.some(({ type }) => type !== first.type);
  const named = ({ type, id, scope }: ResourceAddress, kind: boolean) => {
    // One name in two places is told apart by where.
    const where =
      chosen.filter((other) => other.id === id && other.type === type).length > 1
        ? scope.map(({ value }) => drawnText(value)).join(', ')
        : '';
    return `${kind && kinds.get(type) ? `${drawnText(kinds.get(type)!)} ` : ''}${drawnText(id)}${where === '' ? '' : ` (${where})`}`;
  };

  if (second === undefined) {
    return chip('chosen', named(first, true));
  }

  // All of them: an action takes at most 64.
  const listed = chosen.map((one) => named(one, mixed));
  const kind = mixed ? '' : (kinds.get(first.type) ?? '');
  const count = counted(kind === '' ? 'object' : kind, chosen.length);
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.count}
      aria-label={`${count}: ${listed.join(', ')}`}
      {...tip(listed.join('\n'))}
    >
      <Chip size="small" tone="neutral">
        {count}
      </Chip>
    </button>
  );
}

/**
 * Where an action runs, as chips: first the connection, which is said by its name and never by its key (`../connections/connectionName.ts`), then the type of its target and the parts of its scope. All are shown. The items are one action's
 * targets: several for a batch, where a part with several values is their number and the list of them.
 */
export function ActionPlace({
  id,
  items,
  names,
}: {
  readonly id?: string | undefined;
  readonly items: readonly ActionItemV1[];
  readonly names: ConnectionNames;
}) {
  const [
    {
      descriptor,
      ref: { target },
    },
  ] = items;
  const {
    pluginID,
    route: { connection },
    reference,
  } = target;
  // A borrowed action runs on another plugin's connection: its name and its types are that plugin's.
  const owner = descriptor.connectionOwner ?? pluginID;
  const subscribe = useCallback((changed: () => void) => names.onListed(changed), [names]);
  const name = useSyncExternalStore(subscribe, () =>
    connection === '' ? undefined : connectionNameOf(undefined, names, owner, connection),
  );
  const type = useHeldType(owner, target.route, reference?.address.type)?.displayName;
  const kinds = useHeldKinds(owner, target.route);
  // A run on chosen objects says which they are, in every one of its dialogs: the connection alone would not.
  const chosen =
    descriptor.accepts === undefined
      ? []
      : items.flatMap((one) => one.ref.target.reference?.address ?? []);
  return (
    <div id={id} className={styles.place} data-ov-action-place="">
      {connection === ''
        ? null
        : name === undefined
          ? chip('connection', 'Connection not known')
          : chip(
              'connection',
              drawnText(name),
              undefined,
              connectionIdentity({ plugin: owner, key: connection, name }),
            )}
      {connection === '' ? null : <ConnectionInWords of={{ plugin: owner, key: connection }} />}
      {chosen.length === 0 ? (
        type === undefined || type === '' ? null : (
          chip('type', drawnText(type))
        )
      ) : (
        <Chosen chosen={chosen} kinds={kinds} />
      )}
      {scopesOf(items).map(([dimension, values]) => {
        const [first, second] = values;
        if (second === undefined) {
          return chip(
            dimension,
            drawnText(first ?? ''),
            `${drawnText(dimension)} ${drawnText(first ?? '')}`,
          );
        }

        const listed = [
          ...values.slice(0, LISTED).map(drawnText),
          ...(values.length > LISTED ? [`and ${String(values.length - LISTED)} more`] : []),
        ];
        const count = counted(dimension, values.length);
        return (
          <button
            key={dimension}
            type="button"
            tabIndex={0}
            className={styles.count}
            aria-label={`${count}: ${listed.join(', ')}`}
            {...tip(listed.join('\n'))}
          >
            <Chip size="small" tone="neutral">
              {count}
            </Chip>
          </button>
        );
      })}
    </div>
  );
}

/**
 * The anatomy of every dialog of an action: where it runs comes first in the body and is read with the dialog's description. `names` is the window's names of its connections; a caller that has none draws no place.
 */
export function ActionSheet({
  items,
  names,
  describedBy,
  children,
  ...sheet
}: Omit<SheetProps, 'size'> & {
  readonly items: readonly ActionItemV1[];
  readonly names: ConnectionNames | undefined;
}) {
  const placeId = useId();
  const described = [names === undefined ? undefined : placeId, describedBy]
    .filter((part) => part !== undefined)
    .join(' ');
  return (
    <Sheet {...sheet} size="narrow" describedBy={described === '' ? undefined : described}>
      <Stack gap={12} align="stretch">
        {names === undefined ? null : <ActionPlace id={placeId} items={items} names={names} />}
        {children}
      </Stack>
    </Sheet>
  );
}
