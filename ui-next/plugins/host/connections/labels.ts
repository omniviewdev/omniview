import { clip } from '../../../shell';
import { CODE, codeOf } from '../../../shell/core/title';

// What a person reads for a connection, the ONE label of it: the picker, the tabs, the breadcrumb, the bottom panel and the questions say it. The connections store makes it (`HostConnection.label`) from the host's list and from what is gone from the list and is still named by
// something open, so it is the same whatever page is on screen. It is the connection's name; where its plugin has another of that name, with what the host says beside it, and where that tells none apart, with a short code made from the key.

/** A connection of the host's list, as far as its label goes. */
export type Labelled = {
  readonly plugin: string;
  readonly key: string;
  readonly name: string;
  readonly detail?: string | undefined;
  /** Its label, where that is not its name. */ readonly label?: string | undefined;
};

/** The longest secondary text that goes into a label: a longer one is a sentence, a path or an address, and the code tells it apart. */
const DETAIL_IN_LABEL = 24;
/** The longest label (`NAME_MAX`, which clips every name that comes in). */
const LABEL_MAX = 200;
const idOf = (plugin: string, key: string): string => JSON.stringify([plugin, key]);
/** As a person sees it: runs of white space are one space. */
const seen = (label: string): string => label.replace(/\s+/g, ' ').trim();

/** The ways to say a connection whose name another has, from the shortest. */
function waysOf({ name, detail }: Labelled, code: string, place: number): readonly string[] {
  const beside = detail !== undefined && detail.length <= DETAIL_IN_LABEL ? detail : undefined;
  const said = (inside: string): string => {
    const end = ` (${inside})`;
    return `${clip(name, LABEL_MAX - end.length)}${end}`;
  };

  const codes = [
    code.slice(0, CODE),
    code,
    ...(place === 0 ? [] : [`${code}, ${String(place + 1)}`]),
  ];
  return beside === undefined
    ? codes.map(said)
    : [said(beside), ...codes.map((one) => said(`${beside}, ${one}`))];
}

/** The labels of the connections of one plugin. */
function label(
  rows: readonly Labelled[],
  labels: Map<string, string>,
  code: (key: string) => string,
): void {
  const names = new Map<string, number>();
  for (const { name } of rows) {
    names.set(seen(name), (names.get(seen(name)) ?? 0) + 1);
  }

  let open = rows
    .filter((row) => names.get(seen(row.name)) !== 1)
    .map((row) => {
      // Its place among those of the name that have its code, by key: two keys with one code are as good as never met.
      const alike = rows.filter(
        (one) => seen(one.name) === seen(row.name) && code(one.key) === code(row.key),
      );
      return {
        row,
        ways: waysOf(row, code(row.key), alike.filter((one) => one.key < row.key).length),
      };
    });
  for (const row of rows) {
    labels.set(idOf(row.plugin, row.key), row.name);
  }

  // A way that is another connection's too, or its name, says nothing: all that share it take their next.
  for (let way = 0; open.length > 0; way += 1) {
    const taken = new Map<string, number>();
    for (const { row, ways } of open) {
      const said = ways[Math.min(way, ways.length - 1)];
      labels.set(idOf(row.plugin, row.key), said);
    }

    for (const row of rows) {
      const said = seen(labels.get(idOf(row.plugin, row.key)) ?? '');
      taken.set(said, (taken.get(said) ?? 0) + 1);
    }

    open = open.filter(({ row, ways }) => {
      const said = seen(labels.get(idOf(row.plugin, row.key)) ?? '');
      return way < ways.length - 1 && ((taken.get(said) ?? 0) > 1 || names.has(said));
    });
  }
}

/** The connections with their labels, told apart from each other and from those of `beside`. The very same object for one whose label is its name. */
export function labelled<T extends Labelled>(
  connections: readonly T[],
  beside: readonly Labelled[] = [],
  code: (key: string) => string = codeOf,
): readonly T[] {
  const all = [...connections, ...beside];
  const labels = new Map<string, string>();
  for (const one of new Set(all.map((row) => row.plugin))) {
    label(
      all.filter((row) => row.plugin === one),
      labels,
      code,
    );
  }

  return connections.map((row) => {
    const said = labels.get(idOf(row.plugin, row.key));
    return said === undefined || said === row.name ? row : { ...row, label: said };
  });
}

/** What a person reads for the connection. */
export const labelOf = ({ name, label: said }: Pick<Labelled, 'name' | 'label'>): string =>
  said ?? name;

/** What the connection `key` of `plugin` is called in this list; `undefined` where it is not listed. */
export function labelIn(
  connections: readonly Labelled[],
  plugin: string,
  key: string,
): string | undefined {
  const row = connections.find((one) => one.plugin === plugin && one.key === key);
  return row && labelOf(row);
}

/** The label where the connections of several apps stand in one place (the bottom panel): with the app beside it where one of another app is called the same. `labels`: what is known, by app. */
export const besideApp = (
  said: string,
  plugin: string,
  app: string,
  labels: Iterable<{ readonly plugin: string; readonly label: string }>,
): string => {
  for (const other of labels) {
    if (other.plugin !== plugin && seen(other.label) === seen(said)) {
      return `${said} · ${app}`;
    }
  }

  return said;
};
