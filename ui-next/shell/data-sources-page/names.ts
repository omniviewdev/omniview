import type { HostConnection } from '../connections/types';
import { keyOf, nameOf } from './model';
import { sourceWords } from './parts/UsedBy';
import type { Snapshot } from './reader';
import {
  nameIn,
  savedName,
  type PageState,
  type PageStore,
  type TypedName,
  type TypedNames,
} from './state';
import type { Binding, Saved, Target } from './types';

// What a connection is called in a source, typed and not saved, lives as long as the window, which asks about it before it goes. So it must not hold what nobody can save any more.

/** What the window calls a typed name when it asks: whose it is. */
export const titleOf = (
  snapshot: Snapshot,
  provider: Target,
  datasource: string,
  reader: string,
  input: string,
): string =>
  `Name of this ${nameOf(input)} in ${sourceWords(snapshot, provider.plugin, provider.connection, datasource)}, for ${reader}`;

/** The binding that a source's field is drawn from, by the keys of its connection and of the one that reads it: the first that is of the source, or of every one, whose id is empty (`bindingOf`). */
export const drawnBinding = (
  bindings: Saved['bindings'],
  from: string,
  id: string,
  reader: string,
): Saved['bindings'][number] | undefined =>
  bindings.find(
    ({ provider, datasource, about }) =>
      keyOf({ plugin: provider.pluginId, connection: provider.connection }) === from &&
      keyOf({ plugin: about.pluginId, connection: about.connection }) === reader &&
      (datasource === id || datasource === ''),
  );

/** Whether the list of bindings says nothing of what is typed: a save runs that it may not hold, or it was not read since one. */
export const isUnsettled = (
  saving: PageStore['saving'],
  key: string,
  bindings: Saved['bindings'] | undefined,
): boolean => {
  const since = saving.get(key);
  return since === 'running' || (since !== undefined && since === bindings);
};

/**
 * What another window made of a binding, from what was `seen` to what is saved `now`, where a save of what is `wanted` would replace it: a sentence for each that the fields do not say themselves. `undefined` where
 * nothing would be lost.
 */
export function changedElsewhere(
  seen: Binding | undefined,
  now: Binding | undefined,
  wanted: Binding['values'],
  typed: TypedNames | undefined,
  reader: string,
): string | undefined {
  if (now === undefined) {
    return `${reader} does not read this source any more: another window changed that.`;
  }

  const inputs = new Set([...(seen?.values ?? []), ...now.values].map(({ name }) => name));
  const lost = [...inputs].filter((input) => {
    const saved = savedName(now, input);
    return saved !== savedName(seen, input) && saved !== nameIn(wanted, input);
  });
  if (lost.length === 0) {
    return undefined;
  }

  const said = lost.flatMap((input) => {
    const saved = savedName(now, input);
    const own = typed?.get(input);
    if (own !== undefined && own.over !== saved) {
      return [];
    }

    return [
      saved === ''
        ? `Another window emptied the name of this ${nameOf(input)}.`
        : `Another window changed the name of this ${nameOf(input)} to \u201c${nameOf(saved)}\u201d.`,
    ];
  });
  return said.length === 0 ? '' : [...said, 'Press Save values again to save yours.'].join(' ');
}

/**
 * The typed names that are still to be saved, by the lists as they were just read. One goes where its value is saved by now, whoever saved it, and where its field is gone: with its binding, or with its source under a
 * binding of every source. The rest are called what their source and connection are called now, where these were read. While a binding is `saving`, its names stay as they are.
 */
export function openNames(
  names: PageState['names'],
  saving: PageStore['saving'],
  snapshot: Snapshot,
  connections: readonly HostConnection[],
): PageState['names'] {
  const { bindings = [], kept } = snapshot;
  const open = new Map<string, ReadonlyMap<string, TypedName>>();
  for (const [key, typed] of names) {
    if (isUnsettled(saving, key, snapshot.bindings)) {
      open.set(key, typed);
      continue;
    }

    const [from, id, reader] = JSON.parse(key) as [string, string, string];
    const read = kept.get(from);
    const listed =
      id === '' || read?.kind !== 'ready'
        ? undefined
        : read.sources.some(({ datasource }) => datasource.id === id);
    const binding = drawnBinding(bindings, from, id, reader);
    // The host takes the binding of one source away with it. One of every source outlives each of them.
    if (binding === undefined || (listed === false && binding.datasource !== id)) {
      continue;
    }

    const { provider } = binding;
    const target = { plugin: provider.pluginId, connection: provider.connection };
    const about = connections.find(
      (each) => keyOf({ plugin: each.plugin, connection: each.key }) === reader,
    );
    const left = [...typed].flatMap(([input, name]): Array<[string, TypedName]> =>
      name.value === savedName(binding, input)
        ? []
        : [
            [
              input,
              about === undefined || (id !== '' && listed !== true)
                ? name
                : { ...name, title: titleOf(snapshot, target, id, nameOf(about.name), input) },
            ],
          ],
    );
    if (left.length > 0) {
      open.set(key, new Map(left));
    }
  }

  return open;
}
