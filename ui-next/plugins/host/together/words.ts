import { saidOf } from '../../../shell/doubt';
import type { Environment } from '../../../shell/organization/types';
import { shortNames } from '../../../shell/core/title';
import type { HostConnection } from '../../../shell/connections/types';
import { labelIn } from '../../../shell/connections/labels';
import type { SaidHome, SaidRow } from '../../../shell/organization/types';
import type { Together } from './sets';

// What a set of connections is called, and which it has.

/** The host's word for what a connection reaches, one and several. */
export type Nouns = { readonly one: string; readonly other: string };

export function nounsOf(connections: readonly HostConnection[], plugin: string): Nouns {
  const one =
    connections.find((row) => row.plugin === plugin && row.reaches !== undefined)?.reaches ??
    'cluster';
  return { one, other: `${one}s` };
}

export const counted = (count: number, { one, other }: Nouns): string =>
  `${String(count)} ${count === 1 ? one : other}`;

export const capital = (word: string): string => word.slice(0, 1).toUpperCase() + word.slice(1);

/** What a folder of Home holds, as the host counts it for a list (`pin.go`): what is in it and in every folder below it, in the order of Home and each once; `undefined` where Home does not have the folder. */
export function inWholeFolder(
  home: SaidHome | undefined,
  folder: string,
): readonly SaidRow[] | undefined {
  if (home?.folders.some(({ key }) => key === folder) !== true) {
    return undefined;
  }

  const parents = new Map(home.folders.map(({ key, parent }) => [key, parent]));
  const within = (key: string | undefined): boolean => {
    const seen = new Set<string>();
    for (let at = key; at !== undefined && !seen.has(at); at = parents.get(at)) {
      if (at === folder) {
        return true;
      }

      seen.add(at);
    }

    return false;
  };
  const rows = new Set(home.folders.flatMap(({ key, rows: held }) => (within(key) ? held : [])));
  return [...rows].flatMap((at) => home.rows[at] ?? []);
}

/** Those of it that are of one plugin: the members of a list of the folder, wherever they are counted or named. */
export const inFolder = (
  home: SaidHome | undefined,
  folder: string,
  plugin: string,
): readonly SaidRow[] | undefined =>
  inWholeFolder(home, folder)?.filter((row) => row.plugin === plugin);

/** The connections of a set, in its order: of one that follows a folder, those that the folder has now. */
export const membersOf = (set: Together, home: SaidHome | undefined): readonly string[] =>
  (set.folder && inFolder(home, set.folder.key, set.plugin)?.map(({ key }) => key)) ??
  set.connections;

/** One that nobody ever told of. */
export const UNNAMED = 'Unnamed connection';

export function connectionNames(
  { plugin, names }: Pick<Together, 'plugin' | 'names'>,
  keys: readonly string[],
  connections: readonly HostConnection[],
  home: SaidHome | undefined,
): readonly string[] {
  return keys.map(
    (key) =>
      labelIn(connections, plugin, key) ??
      home?.rows.find((row) => row.plugin === plugin && row.key === key)?.name ??
      names?.[key] ??
      UNNAMED,
  );
}

/** The most characters of a member in the name of its set, and of two of them in one, which are both whole. */
const MEMBER = 16;
const BOTH = 20;

/** The first of some names, short, with one gap at the most: from where it differs from the others, or its beginning where that is enough. */
function firstOf(names: readonly string[]): string {
  const [name, ...others] = names;
  const short = shortNames(new Map(names.map((one) => [one, one])), MEMBER).get(name) ?? name;
  const [head, part, ...more] = short.split('…');
  if (short === name || (head === '' && more.length === 0)) {
    return short;
  }

  return head === ''
    ? `${part}…`
    : others.some((other) => other.startsWith(head))
      ? `…${more.at(-1) ?? part}`
      : `${head}…`;
}

/** What the name of a set ends with where it does not name them all. */
export const restOf = (names: readonly string[]): string => ` + ${String(names.length - 1)} more`;

/** The name of a set: its folder's, else its members': two that are short, else the first and how many more. */
export function setName(
  set: Together,
  names: readonly string[],
  home: SaidHome | undefined,
): string {
  if (set.folder !== undefined) {
    return home?.folders.find(({ key }) => key === set.folder?.key)?.name ?? set.folder.name;
  }

  if (names.length < 2) {
    return names[0] ?? 'No connection';
  }

  const both = names.join(' + ');
  return names.length === 2 && both.length <= BOTH ? both : `${firstOf(names)}${restOf(names)}`;
}

/** What a set must not leave unsaid of the environments of its members, and of how many it is said: production, else a word that may not hold, else one that nobody said is harmless. The count may not hold either where one of any of them does not. */
export function markOf(
  environments: ReadonlyArray<Environment | undefined>,
): { readonly environment: Environment; readonly count: number } | undefined {
  const known = environments.filter((one) => one !== undefined);
  const doubted = known.filter(({ doubt }) => doubt !== undefined);
  const production = known.filter(
    ({ word, production: is }) => is ?? /^prod(uction)?$/i.test(word.trim()),
  );
  const said =
    [production, doubted, known.filter((one) => saidOf(one) !== undefined)].find(
      ({ length }) => length > 0,
    ) ?? [];
  return said.length === 0
    ? undefined
    : { environment: { ...said[0], doubt: doubted[0]?.doubt }, count: said.length };
}
