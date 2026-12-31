import { addListener, tellAll } from '../../../listen';
import { isPlainObject } from '../../../shell/core/tabs/json';
import type { Route } from '../../../shell/core/tabs';
import { normaliseRoute } from '../../../shell/core/tabs/route';

// The sets of connections that the window has a list of. A tab names one by its id (`route.ts`); which connections it has, and what the person chose for the place, is here and is saved with the session. Nothing here connects anything.

export type Together = {
  readonly id: string;
  readonly plugin: string;
  /** In the order in which the person chose them. Of a folder: those that it had last. */
  readonly connections: readonly string[];
  /** What each was called last: one that is removed is still said by its name. */
  readonly names?: Readonly<Record<string, string>> | undefined;
  /** The folder of Home that it follows. Absent: the person ticked the connections. */
  readonly folder?: { readonly key: string; readonly name: string } | undefined;
  /** The page that it was opened from, which its last tab leads back to. */
  readonly from?: Route | undefined;
  /** What the list is narrowed to, by the name of the dimension. It is of this place alone. */
  readonly scope?: Readonly<Record<string, readonly string[]>> | undefined;
};

/** How many are kept: those of open tabs, and the last ones besides, for a tab that is opened again. */
export const KEPT = 32;
/** The most connections in one list. */
export const MOST = 10;

export type Sets = {
  readonly getSnapshot: () => readonly Together[];
  readonly subscribe: (listener: () => void) => () => void;
  readonly get: (id: string | undefined) => Together | undefined;
  /** The one of these connections that `open` says a tab is of. One without a tab is the memory of a closed place: nothing new is opened from it. */
  readonly find: (
    of: Pick<Together, 'plugin' | 'connections' | 'folder'>,
    open: (id: string) => boolean,
  ) => Together | undefined;
  /** Keeps a new one and answers its id. */
  readonly make: (set: Omit<Together, 'id'>) => string;
  readonly change: (id: string, to: Partial<Omit<Together, 'id' | 'plugin'>>) => void;
  /** Takes one as another window or a session kept it, unless it is here. */
  readonly take: (value: unknown) => void;
  /** Says which ones a tab is of: they are not forgotten. */
  readonly uses: (used: () => ReadonlySet<string>) => void;
};

const text = (value: unknown): value is string => typeof value === 'string' && value !== '';
const texts = (value: unknown): value is readonly string[] =>
  Array.isArray(value) && value.every(text);

function read(value: unknown): Together | undefined {
  if (!isPlainObject(value)) {
    return undefined;
  }

  const { id, plugin, connections, names, folder, from, scope } = value;
  if (!text(id) || !text(plugin) || !texts(connections)) {
    return undefined;
  }

  const kept =
    isPlainObject(folder) && text(folder.key) && typeof folder.name === 'string'
      ? { key: folder.key, name: folder.name }
      : undefined;
  const page = normaliseRoute(from);
  const narrowed = isPlainObject(scope)
    ? Object.fromEntries(
        Object.entries(scope).filter((one): one is [string, readonly string[]] => texts(one[1])),
      )
    : {};
  return {
    id,
    plugin,
    connections,
    ...(isPlainObject(names)
      ? {
          names: Object.fromEntries(
            Object.entries(names).filter((one): one is [string, string] => text(one[1])),
          ),
        }
      : {}),
    ...(kept === undefined ? {} : { folder: kept }),
    ...(page === undefined ? {} : { from: page }),
    ...(Object.keys(narrowed).length === 0 ? {} : { scope: narrowed }),
  };
}

const same = (a: readonly string[], b: readonly string[]): boolean =>
  a.length === b.length && a.every((one) => b.includes(one));

export function createSets(saved?: unknown): Sets {
  const listeners = new Set<() => void>();
  let used: () => ReadonlySet<string> = () => new Set();
  let sets: readonly Together[] = [];

  const put = (set: Together): void => {
    const next = [...sets, set];
    const busy = next.length > KEPT ? used() : new Set<string>();
    while (next.length > KEPT) {
      const oldest = next.findIndex(({ id }) => id !== set.id && !busy.has(id));
      if (oldest < 0) {
        break;
      }

      next.splice(oldest, 1);
    }

    sets = next;
    tellAll(listeners);
  };

  const get = (id: string | undefined): Together | undefined => sets.find((one) => one.id === id);
  const take = (value: unknown): void => {
    const set = read(value);
    if (set !== undefined && get(set.id) === undefined) {
      put(set);
    }
  };

  // All that was saved: which of them a tab is of is known only once the tabs are back, and the next new one lets go of the rest.
  for (const one of Array.isArray(saved) ? (saved as readonly unknown[]) : []) {
    const set = read(one);
    if (set !== undefined && get(set.id) === undefined) {
      sets = [...sets, set];
    }
  }

  return {
    getSnapshot: () => sets,
    subscribe: (listener) => addListener(listeners, listener),
    get,
    find: ({ plugin, connections, folder }, open) =>
      sets.find(
        (one) =>
          open(one.id) &&
          one.plugin === plugin &&
          (folder === undefined
            ? one.folder === undefined && same(one.connections, connections)
            : one.folder?.key === folder.key),
      ),
    make: (set) => {
      const id = crypto.randomUUID();
      put({ ...set, id });
      return id;
    },
    change: (id, to) => {
      const was = get(id);
      if (was === undefined) {
        return;
      }

      const next: Together = { ...was, ...to };
      if (JSON.stringify(next) !== JSON.stringify(was)) {
        sets = sets.map((one) => (one === was ? next : one));
        tellAll(listeners);
      }
    },
    take,
    uses: (next) => {
      used = next;
    },
  };
}
