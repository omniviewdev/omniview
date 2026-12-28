import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import { compareValues } from './order';
import { MAX_VALUE_LENGTH } from './selection';

// The values of a scope dimension of a connection, as the plugin's backend lists them (SC1): what a picker offers. Framework-free, like the connection store. NO TIMER: whoever draws the picker asks for a read when it opens
// (`refresh`), and a window that draws the control of a dimension follows it (`follow`): the host says when the plugin's backend says the values changed (`ScopeValuesWatcher`; a plugin that does not watch the dimension never says it,
// and then nothing is read but when a picker opens), and each change is a read again. The backend is injected (`ScopeValuesReader`), so the rules here are tests with a table of promises and no host.
//
// STATE. A key nobody asked for is `idle`; a read in flight is `loading`; an answer is `ready`; a read that was refused is `failed`, with the code of the host's error (`RESOURCE_LIMIT` when the list is too long to read,
// `UNSUPPORTED` when the plugin does not list the dimension, `FORBIDDEN` and `UNAUTHORIZED` for a refusal) or none. `values` is the last list that was read, sorted and each once, and it stays through `loading` and `failed`:
// a list that could not be read again is still the best the window knows, and `kept` says it is one that was read (it may be empty) and not the nothing that is held before the first answer (`isListed`). The state is the same object until it changes, so a hook that reads it does not draw again for a read that said the same.
//
// READS. A read that is asked for while another of the same key is in flight shares it. A read that is aborted is over: its signal says so, its key goes back to what it was before it, and whatever it answers later is ignored, so
// the answer of an older read never replaces what a newer one said.

export type ScopeValuesState =
  | { readonly status: 'idle' | 'ready'; readonly values: readonly string[] }
  | { readonly status: 'loading'; readonly values: readonly string[]; readonly kept: boolean }
  | {
      readonly status: 'failed';
      readonly values: readonly string[];
      readonly code: string | undefined;
      readonly kept: boolean;
    };

/**
 * Whether `values` is a list that was read: a value that a list that was read does not hold is known to be missing, and before any read answered nothing is known of it. A list that was read stays one through the read that follows and through one that fails, and an empty list
 * that was read is one.
 */
export const isListed = (state: ScopeValuesState): boolean =>
  state.status === 'loading' || state.status === 'failed' ? state.kept : state.status === 'ready';

/** What the store asks of the host: the values the plugin lists for a dimension of a connection. Rejects with the host's error. The read is over when `signal` aborts: nothing it answers is taken. */
export type ScopeValuesReader = (
  plugin: string,
  connection: string,
  dimension: string,
  signal: AbortSignal,
) => Promise<readonly string[]>;

/** What the store asks of the host to be told that the values of a dimension of a connection changed: calls `onChanged` for each change, and answers the function that stops it. A host that does not watch the dimension never calls it. */
export type ScopeValuesWatcher = (
  plugin: string,
  connection: string,
  dimension: string,
  onChanged: () => void,
) => () => void;

export type ScopeValuesStore = {
  /** The state of the values of a dimension of a connection. The same object until it changes. */
  readonly get: (plugin: string, connection: string, dimension: string) => ScopeValuesState;
  /** Called after every change of any state. Answers the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Reads the values again. A call while a read of the key is in flight shares it. Never rejects: a refusal is the state `failed`. */
  readonly refresh: (plugin: string, connection: string, dimension: string) => Promise<void>;
  /** Ends the read of the key that is in flight, if there is one: the key is what it was before the read. */
  readonly abort: (plugin: string, connection: string, dimension: string) => void;
  /** Lets go of a connection that is gone: its lists, its reads in flight (aborted) and what is cached for it. Listeners are told when something was dropped. */
  readonly forget: (plugin: string, connection: string) => void;
  /** Ends every read in flight and forgets every listener. Nothing changes afterwards that anyone is told of. */
  readonly dispose: () => void;
  /** Follows the values of a dimension of a connection while something shows them: each change the host tells is a read again, and a key that holds a list that was read is read again as it is followed (what changed while nobody followed it was told to nobody). Answers the function that stops following. */
  readonly follow: (plugin: string, connection: string, dimension: string) => () => void;
};

const IDLE: ScopeValuesState = Object.freeze({ status: 'idle', values: Object.freeze([]) });

type Running = { readonly controller: AbortController; done: Promise<void> };

type Entry = {
  readonly plugin: string;
  readonly connection: string;
  readonly dimension: string;
  /** What the last read that ended said (or `idle`). */
  settled: ScopeValuesState;
  /** What `get` answers: `settled`, or `loading` over its list while a read runs. */
  shown: ScopeValuesState;
  running: Running | undefined;
  /** Who follows the key (`follow`), and what stops the host's watch of it while anybody does. */
  readonly followers: Set<symbol>;
  stopWatch: (() => void) | undefined;
  /** A change was told while a read was in flight: that read may have started before it, so one more follows it. */
  again: boolean;
};

const sameList = (a: readonly string[], b: readonly string[]): boolean =>
  a.length === b.length && a.every((value, index) => value === b[index]);

/** What the backend answered, as the list the store keeps: text of at most 253 characters, each once, A to Z. A list with no entry arrives as `null` (a Go nil slice): it is a list with no value. `undefined`: it is not a list. */
function listOf(answer: unknown): readonly string[] | undefined {
  if (answer === null) {
    return IDLE.values;
  }

  if (!Array.isArray(answer)) {
    return undefined;
  }

  return Object.freeze(
    [
      ...new Set(
        (answer as readonly unknown[]).filter(
          (value): value is string =>
            typeof value === 'string' && value.length > 0 && value.length <= MAX_VALUE_LENGTH,
        ),
      ),
    ].sort(compareValues),
  );
}

export function createScopeValues(
  read: ScopeValuesReader,
  watch?: ScopeValuesWatcher,
): ScopeValuesStore {
  const entries = new Map<string, Entry>();
  const listeners = new Set<() => void>();
  const keyOf = (plugin: string, connection: string, dimension: string): string =>
    JSON.stringify([plugin, connection, dimension]);

  const notify = (): void => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const failedFor = (before: ScopeValuesState, error: unknown): ScopeValuesState => {
    const { code } = parseAppError(error);
    return before.status === 'failed' && before.code === code
      ? before
      : { status: 'failed', values: before.values, code, kept: isListed(before) };
  };

  const entryOf = (plugin: string, connection: string, dimension: string): Entry => {
    const key = keyOf(plugin, connection, dimension);
    let entry = entries.get(key);
    if (entry === undefined) {
      entry = {
        plugin,
        connection,
        dimension,
        settled: IDLE,
        shown: IDLE,
        running: undefined,
        followers: new Set(),
        stopWatch: undefined,
        again: false,
      };
      entries.set(key, entry);
    }

    return entry;
  };

  /** Answers whether one more read is due: a change was told while this one ran and somebody still follows the key. The state of a read that is followed by another is not told (the other tells `loading`). */
  const answer = async (
    entry: Entry,
    running: Running,
    plugin: string,
    connection: string,
    dimension: string,
  ): Promise<boolean> => {
    let next: ScopeValuesState;
    try {
      const list = listOf(await read(plugin, connection, dimension, running.controller.signal));
      next =
        list === undefined
          ? failedFor(entry.settled, undefined)
          : entry.settled.status === 'ready' && sameList(entry.settled.values, list)
            ? entry.settled
            : { status: 'ready', values: list };
    } catch (error) {
      next = failedFor(entry.settled, error);
    }

    // A read that was aborted, or that a newer one has taken the place of, says nothing.
    if (entry.running !== running) {
      return false;
    }

    entry.running = undefined;
    entry.settled = next;
    entry.shown = next;
    const due = entry.again && entry.followers.size > 0;
    entry.again = false;
    if (!due) {
      notify();
    }

    return due;
  };

  const refresh = async (plugin: string, connection: string, dimension: string): Promise<void> => {
    const entry = entryOf(plugin, connection, dimension);
    if (entry.running !== undefined) {
      return entry.running.done;
    }

    const running: Running = { controller: new AbortController(), done: Promise.resolve() };
    entry.running = running;
    entry.shown = {
      status: 'loading',
      values: entry.settled.values,
      kept: isListed(entry.settled),
    };
    running.done = answer(entry, running, plugin, connection, dimension).then((due) => {
      if (!due) {
        return;
      }

      // A tick lies between the end of the read and here, and in it the connection can be forgotten, the store disposed or the last follower let go of. `refresh` finds the entry by its key, so it would bring back the entry of a forgotten connection and read for a
      // key that nobody follows: the one more read is made only while the entry is the one the store holds and is followed. `answer` told nobody what the read found, as the next read was to tell `loading`: when there is none, it is told now.
      if (entries.get(keyOf(plugin, connection, dimension)) === entry && entry.followers.size > 0) {
        void refresh(plugin, connection, dimension);
      } else {
        notify();
      }
    });
    notify();
    return running.done;
  };

  /** The host said the values of the key changed: a read now, or, while one is in flight (it may have started before the change), one more after it. */
  const changed = (entry: Entry): void => {
    if (entry.followers.size === 0) {
      return;
    }

    if (entry.running !== undefined) {
      entry.again = true;
      return;
    }

    void refresh(entry.plugin, entry.connection, entry.dimension);
  };

  const stopWatching = (entry: Entry): void => {
    entry.followers.clear();
    entry.again = false;
    const stop = entry.stopWatch;
    entry.stopWatch = undefined;
    stop?.();
  };

  return {
    get: (plugin, connection, dimension) =>
      entries.get(keyOf(plugin, connection, dimension))?.shown ?? IDLE,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    refresh,
    abort: (plugin, connection, dimension) => {
      const entry = entries.get(keyOf(plugin, connection, dimension));
      if (entry?.running === undefined) {
        return;
      }

      entry.running.controller.abort();
      entry.running = undefined;
      entry.again = false;
      entry.shown = entry.settled;
      notify();
    },
    forget: (plugin, connection) => {
      let dropped = false;
      for (const [key, entry] of entries) {
        if (entry.plugin === plugin && entry.connection === connection) {
          entry.running?.controller.abort();
          entry.running = undefined;
          stopWatching(entry);
          entries.delete(key);
          dropped = true;
        }
      }

      if (dropped) {
        notify();
      }
    },
    follow: (plugin, connection, dimension) => {
      if (watch === undefined) {
        return () => undefined;
      }

      const entry = entryOf(plugin, connection, dimension);
      const joining = entry.followers.size > 0;
      const follower = Symbol('follower');
      entry.followers.add(follower);
      entry.stopWatch ??= watch(plugin, connection, dimension, () => {
        changed(entry);
      });
      // What changed while nobody in the window followed the key was told to nobody, and a stream that another window keeps open gives no first signal to a window that joins it: a key that holds a list that was read is read again, once, as it is followed (through
      // `refresh`, so a read that is in flight, a picker's open, is shared). A follower that joins a key that is followed is told its changes. A key that was never read is not read by being followed: nothing it shows can be old, and the picker's open reads it.
      if (!joining && isListed(entry.settled)) {
        void refresh(plugin, connection, dimension);
      }

      return () => {
        // A follower that was let go of (the connection was forgotten, the store disposed) has nothing to stop, and never stops one that came after it.
        if (entry.followers.delete(follower) && entry.followers.size === 0) {
          stopWatching(entry);
        }
      };
    },
    dispose: () => {
      listeners.clear();
      for (const entry of entries.values()) {
        entry.running?.controller.abort();
        entry.running = undefined;
        entry.shown = entry.settled;
        stopWatching(entry);
      }
    },
  };
}
