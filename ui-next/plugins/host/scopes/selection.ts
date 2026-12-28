import type { ScopeDimensionV1, ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';

// What a person chose of each scope dimension of each connection (SC1): one, several or every value. Framework-free, like the connection store: React reads it through `useSyncExternalStore`, and `get` answers the same
// array, holding the same entries, until the choice it describes changes, so a hook that reads it neither draws again nor opens a source again for a change that was none.
//
// THE KEY is (plugin, connection key, dimension): the choice is a connection's, and the window's (not a tab's). A dimension nobody chose is every value (`any`); a choice is NEVER an empty list of values, which a query
// would read as "no value at all": an empty choice is every value. The values of a choice are each held once and in one order, so two equal choices are the same object.
//
// WHAT IS SAVED is `serialise()`; `persist.ts` keeps it and reads it back. What is read back is not believed (`persist.ts`), and every limit that applies to it applies to a choice made here as well.

/** The version of the saved document. */
export const SCOPES_VERSION = 1;

/** The most values one choice holds, and the most characters of one value. A value past either is dropped. */
export const MAX_VALUES = 256;
export const MAX_VALUE_LENGTH = 253;
/** The most choices (a dimension of a connection with something chosen) a window keeps. */
export const MAX_CHOICES = 512;
/** The most characters of a plugin's id, a connection's key or a dimension's name in a saved choice. */
export const MAX_NAME_LENGTH = 512;

/** One choice as it is saved: what is chosen of a dimension of a connection, at least one value. */
export type SavedChoice = {
  readonly plugin: string;
  readonly connection: string;
  readonly dimension: string;
  readonly values: readonly string[];
};

export type ScopesDocument = {
  readonly version: typeof SCOPES_VERSION;
  /** Sorted by plugin, connection and dimension, so the same choices are the same text. */
  readonly choices: readonly SavedChoice[];
};

/**
 * The values of a choice as the store holds them. Only text of 1 to 253 characters is a value. A dimension that takes one keeps the last value that is one; any other keeps each once in one order, at most 256, and drops the rest.
 * Nothing left: the choice is every value.
 */
export function valuesOf(ids: readonly unknown[], one: boolean): readonly string[] {
  const valid = validIn(ids);
  if (one) {
    const last = valid.at(-1);
    return Object.freeze(last === undefined ? [] : [last]);
  }

  return Object.freeze([...new Set(valid)].sort(rawOrder).slice(0, MAX_VALUES));
}

function validIn(ids: readonly unknown[]): string[] {
  return ids.filter(
    (id): id is string => typeof id === 'string' && id.length > 0 && id.length <= MAX_VALUE_LENGTH,
  );
}

// Code units, not the locale: the order of what is stored must be the same in every window, for every person.
function rawOrder(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

export type ScopeSelectionStore = {
  /**
   * What is chosen of each of `dimensions` (a plugin's declared ones) in a connection: one entry for each, in their order, `{ match: 'any' }` for one nothing was chosen of. The same array until one of its entries changes,
   * whichever array of dimensions asks; an entry is the same object until its choice changes. A dimension that takes one answers one value, whatever was saved for it.
   */
  readonly get: (
    plugin: string,
    connection: string,
    dimensions: readonly ScopeDimensionV1[],
  ) => readonly ScopeSelectionV1[];
  /**
   * Chooses `ids` of a dimension of a connection. `[]` is every value. A dimension that takes one keeps the last id. Answers whether the choice stands as it was asked: `true` for one made, for the one held and for one taken away, `false` for one that is refused (more than 256
   * different values, or a new choice when the window keeps 512): the choice held stays. The store's listeners are told of what changed and of nothing else, so the one who asked is the one who says a refusal.
   */
  readonly set: (
    plugin: string,
    connection: string,
    dimension: ScopeDimensionV1,
    ids: readonly string[],
  ) => boolean;
  /** Lets go of what is cached for a connection that is gone (the answers `get` gave). The choice itself stays: it is saved, and the connection may come back. */
  readonly forget: (plugin: string, connection: string) => void;
  /** Called after every change of a choice. Answers the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  /** What is chosen, as it is saved. */
  readonly serialise: () => ScopesDocument;
};

type Held = SavedChoice & { readonly selection: ScopeSelectionV1 };

const connectionKey = (plugin: string, connection: string): string =>
  JSON.stringify([plugin, connection]);

const keyOf = (plugin: string, connection: string, dimension: string): string =>
  JSON.stringify([plugin, connection, dimension]);

/** A store that starts from the choices that were saved (already believed: `restoreScopes`). */
export function createScopeSelection(initial: readonly SavedChoice[] = []): ScopeSelectionStore {
  const held = new Map<string, Held>();
  const listeners = new Set<() => void>();
  // The entries nothing was chosen of, one for each dimension; the one entry that a several-valued choice is for a dimension that takes one, for each choice; and the answers `get` gave, by what they were for.
  const anys = new Map<string, ScopeSelectionV1>();
  const narrowed = new WeakMap<Held, ScopeSelectionV1>();
  const answers = new Map<string, Map<string, readonly ScopeSelectionV1[]>>();

  for (const choice of initial) {
    const values = valuesOf(choice.values, false);
    if (values.length > 0) {
      held.set(keyOf(choice.plugin, choice.connection, choice.dimension), {
        plugin: choice.plugin,
        connection: choice.connection,
        dimension: choice.dimension,
        values,
        selection: Object.freeze({ dimension: choice.dimension, match: 'oneOf', values }),
      });
    }
  }

  const anyOf = (dimension: string): ScopeSelectionV1 => {
    let entry = anys.get(dimension);
    if (entry === undefined) {
      entry = Object.freeze({ dimension, match: 'any' });
      anys.set(dimension, entry);
    }

    return entry;
  };

  const entryOf = (
    plugin: string,
    connection: string,
    dimension: ScopeDimensionV1,
  ): ScopeSelectionV1 => {
    const choice = held.get(keyOf(plugin, connection, dimension.dimension));
    if (choice === undefined) {
      return anyOf(dimension.dimension);
    }

    if (dimension.select !== 'one' || choice.values.length < 2) {
      return choice.selection;
    }

    let one = narrowed.get(choice);
    if (one === undefined) {
      one = Object.freeze({
        dimension: dimension.dimension,
        match: 'oneOf',
        values: valuesOf(choice.values, true),
      });
      narrowed.set(choice, one);
    }

    return one;
  };

  return {
    get: (plugin, connection, dimensions) => {
      const entries = dimensions.map((dimension) => entryOf(plugin, connection, dimension));
      const asked = JSON.stringify(dimensions.map((dimension) => dimension.dimension));
      const mine =
        answers.get(connectionKey(plugin, connection)) ??
        new Map<string, readonly ScopeSelectionV1[]>();
      answers.set(connectionKey(plugin, connection), mine);
      const before = mine.get(asked);
      if (
        before?.length === entries.length &&
        before.every((entry, index) => entry === entries[index])
      ) {
        return before;
      }

      Object.freeze(entries);
      mine.set(asked, entries);
      return entries;
    },
    forget: (plugin, connection) => {
      answers.delete(connectionKey(plugin, connection));
    },
    set: (plugin, connection, dimension, ids) => {
      const key = keyOf(plugin, connection, dimension.dimension);
      const one = dimension.select === 'one';
      if (!one && new Set(validIn(ids)).size > MAX_VALUES) {
        return false;
      }

      const values = valuesOf(ids, one);
      const before = held.get(key);
      if (values.length === 0) {
        if (before === undefined) {
          return true;
        }

        held.delete(key);
      } else {
        if (
          before?.values.length === values.length &&
          before.values.every((value, index) => value === values[index])
        ) {
          return true;
        }

        // The cap is kept as the cap on values is: what does not fit is refused, and what is held stays. A window saves what it holds and reads back at most `MAX_CHOICES`, in the order they are saved in, so a choice held beyond the cap would be lost, and
        // it need not be the last one made. Changing a choice that is held, or taking it away, is never refused.
        if (before === undefined && held.size >= MAX_CHOICES) {
          return false;
        }

        held.set(key, {
          plugin,
          connection,
          dimension: dimension.dimension,
          values,
          selection: Object.freeze({ dimension: dimension.dimension, match: 'oneOf', values }),
        });
      }

      for (const listener of [...listeners]) {
        listener();
      }

      return true;
    },
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    serialise: () => ({
      version: SCOPES_VERSION,
      choices: [...held.entries()]
        .sort(([a], [b]) => rawOrder(a, b))
        .map(([, { plugin, connection, dimension, values }]) => ({
          plugin,
          connection,
          dimension,
          values: [...values],
        })),
    }),
  };
}
