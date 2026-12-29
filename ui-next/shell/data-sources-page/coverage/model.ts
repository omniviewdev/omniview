import type { HostConnection } from '../../../plugins/host/connections/types';
import { givesOf, keyOf, nameOf, typeOf, type Product, type Source } from '../model';
import type { Snapshot } from '../reader';
import type { Target } from '../types';

// What each connection has of each kind of data, and whether something installed could fill what it lacks. What is only not known is never said to be missing.

export type Kind = { readonly label: string; readonly icon: string };
export const KINDS: readonly Kind[] = givesOf(['series', 'logs', 'events']);

export type Row = {
  readonly key: string;
  readonly target: Target;
  readonly name: string;
  /** Why nothing can be asked of the connection now. `checking`: the window has not listed it again since its plugin came back; `unread`: it was asked to and could not. */
  readonly why: 'disconnected' | 'unready' | 'checking' | 'unread' | undefined;
};
/** `away`: the plugin does not run, or its connections are not listed. `answer`: what the window said when a plugin that runs and lists none was asked to load them. */
export type Group = {
  readonly plugin: string;
  readonly name: string;
  readonly rows: readonly Row[];
  readonly away: boolean;
  readonly answer?: 'read' | 'failed' | undefined;
};

/**
 * Every connection of a plugin that serves signals, by its plugin: of those that do not run too, of which nothing is known. The window drops the connections of a plugin that stops before the host need have said so, and lists them a moment after it
 * is back. So an empty list on its own says nothing: those that were drawn `before` stay until the window, asked to load them, says there are none.
 */
export function groupsOf(
  snapshot: Snapshot,
  connections: readonly HostConnection[],
  before: readonly Group[] = [],
): readonly Group[] {
  const plugins = [
    ...snapshot.providers.map((provider) => ({
      plugin: provider.pluginId,
      name: nameOf(provider.name),
      runs: true,
    })),
    ...snapshot.idle.map(({ plugin, name }) => ({ plugin, name, runs: false })),
  ];
  // Between the two answers of the host one that is coming back may be in neither.
  const between = before
    .filter((group) => !plugins.some(({ plugin }) => plugin === group.plugin))
    .map(({ plugin, name }) => ({ plugin, name, runs: true }));
  return [...plugins, ...between].flatMap(({ plugin, name, runs }): Group[] => {
    const rows = connections
      .filter((each) => each.plugin === plugin)
      .map((each): Row => {
        const target = { plugin, connection: each.key };
        return {
          key: keyOf(target),
          target,
          name: nameOf(each.name),
          why: runs ? (each.state === 'connected' ? undefined : 'disconnected') : 'unready',
        };
      });
    if (rows.length > 0) {
      return [{ plugin, name, rows, away: !runs }];
    }

    const drawn = before.find((group) => group.plugin === plugin);
    if (drawn === undefined) {
      return [];
    }

    const answer = runs ? drawn.answer : undefined;
    // Nothing is said of a failure to load what is not among the plugins that serve signals: it may well be gone.
    if (
      answer === 'read' ||
      (answer === 'failed' && !snapshot.providers.some((provider) => provider.pluginId === plugin))
    ) {
      return [];
    }

    const why = !runs ? 'unready' : answer === 'failed' ? 'unread' : 'checking';
    return [
      { plugin, name, rows: drawn.rows.map((row): Row => ({ ...row, why })), away: true, answer },
    ];
  });
}

/** Whether a kind of the signals' vocabulary is of this column. */
const isOf =
  (kind: Kind) =>
  (of: string | undefined): boolean =>
    givesOf([of])[0]?.label === kind.label;

const claimsOf = (snapshot: Snapshot, row: Row, kind: Kind) => {
  const is = isOf(kind);
  return (snapshot.routes.get(row.key)?.signals ?? [])
    .flatMap((signal) => [signal, ...signal.alternatives])
    .filter((claim) => is(claim.kind));
};

/** The columns: each kind that an installed type gives, or that a connection was read to have. */
export function kindsOf(
  snapshot: Snapshot,
  groups: readonly Group[],
  products: readonly Product[],
): readonly Kind[] {
  return KINDS.filter(
    (kind) =>
      products.some((product) => product.type?.kinds.some(isOf(kind)) === true) ||
      groups.some(({ rows }) =>
        rows.some((row) => row.why === undefined && claimsOf(snapshot, row, kind).length > 0),
      ),
  );
}

/** Whether what each running plugin's connections give is known, so that the columns are. */
export const settled = (snapshot: Snapshot, groups: readonly Group[]): boolean =>
  groups.every(({ rows }) => {
    const asked = rows.filter((row) => row.why === undefined);
    return (
      asked.length === 0 ||
      asked.some((row) => {
        const routes = snapshot.routes.get(row.key);
        return routes !== undefined && (routes.read || routes.unread !== undefined);
      })
    );
  });

/** What fills a place: a saved source, or a plugin's own connection that is bound. */
export type From = {
  readonly key: string;
  readonly name: string;
  readonly source: Source | undefined;
};

export type Cell = {
  readonly level: 'from' | 'own' | 'current' | 'empty' | 'closed' | 'unknown';
  readonly why?: 'checking' | 'unread' | Row['why'];
  readonly from: readonly From[];
  /** The connection's own plugin gives it: with its history, or only as it is now. */
  readonly own: 'history' | 'current' | undefined;
  /** An installed type can fill what is not there. */
  readonly offers: boolean;
  /** Whether a source of these kinds would fill it. */
  readonly wants: (kinds: readonly string[]) => boolean;
};

export function cellOf(
  snapshot: Snapshot,
  products: readonly Product[],
  row: Row,
  kind: Kind,
): Cell {
  const routes = snapshot.routes.get(row.key);
  const is = isOf(kind);
  const claims = claimsOf(snapshot, row, kind);
  const known = row.why === undefined && routes?.read === true && routes.unread === undefined;
  const fills = known ? routes.fills : [];
  const mine = known ? claims.filter((claim) => claim.provider.pluginId === row.target.plugin) : [];
  const now =
    mine.some((claim) => claim.kind === 'numeric') &&
    !mine.some((claim) => claim.kind === 'series');
  const own = mine.length === 0 ? undefined : now ? 'current' : 'history';
  // Where the connection gives the value of now, what is lacking is its history.
  const wanted = own === 'current' ? (of: string) => of === 'series' : is;
  const wants = (kinds: readonly string[]) => kinds.some(wanted);
  const offers =
    fills.some(wanted) &&
    products.some(
      (product) =>
        product.keeper.target.plugin !== row.target.plugin && wants(product.type?.kinds ?? []),
    );

  const from = new Map<string, From>();
  // Something is shared whose own connection could not be looked at.
  let unseen = false;
  for (const binding of routes?.bindings ?? []) {
    const target = { plugin: binding.provider.pluginId, connection: binding.provider.connection };
    const kept = snapshot.kept.get(keyOf(target));
    const claimed = claims.filter(
      (claim) =>
        claim.provider.pluginId === target.plugin &&
        claim.provider.connectionId === target.connection,
    );
    if (kept === undefined || kept.kind === 'loading' || kept.kind === 'failed') {
      unseen = true;
    } else if (kept.kind === 'none') {
      // A connection that takes no source is read as a whole.
      if (claimed.length > 0) {
        from.set(keyOf(target), {
          key: keyOf(target),
          name: nameOf(kept.keeper.provider.name),
          source: undefined,
        });
      }
    } else {
      for (const source of kept.sources) {
        if (binding.datasource !== '' && binding.datasource !== source.datasource.id) {
          continue;
        }

        const read = claimed.some((claim) => claim.source.datasourceUid === source.datasource.id);
        const kinds = typeOf(source.form, source.datasource)?.kinds;
        // Its product says what it gives, unless the connection is known to read none of that; a plugin built before products says nothing, and the claims do.
        if (kinds === undefined ? read : kinds.some(is) && (!known || read || fills.some(is))) {
          from.set(source.key, { key: source.key, name: nameOf(source.datasource.name), source });
        }
      }
    }
  }

  const cell = { from: [...from.values()], own, offers, wants } as const;
  if (from.size > 0) {
    return { ...cell, level: 'from' };
  }

  if (!known) {
    return {
      ...cell,
      level: 'unknown',
      why:
        row.why ?? (routes?.read === true || routes?.unread !== undefined ? 'unread' : 'checking'),
    };
  }

  // What the connection gives itself is known whatever else is not, and so is that no history comes with it: nothing shared gives one now.
  if (own !== undefined) {
    return { ...cell, level: own === 'current' ? 'current' : 'own' };
  }

  if (unseen) {
    return { ...cell, level: 'unknown', why: 'unread' };
  }

  if (offers) {
    return { ...cell, level: 'empty' };
  }

  // A form that is not read yet may be of a type that fills it.
  return fills.some(is) &&
    [...snapshot.kept.values()].some((each) => each.kind === 'loading' || each.kind === 'failed')
    ? { ...cell, level: 'unknown', why: 'checking' }
    : { ...cell, level: 'closed' };
}
