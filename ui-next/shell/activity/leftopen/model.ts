import {
  ACCESS_CHECKING,
  ACCESS_NOT_CHECKED,
  ACCESS_UNKNOWN,
  judgedTarget,
} from '../../../plugins/host/actions/availability';
import type { WindowActionHost } from '../../../plugins/host/actions/host';
import { RunIssue } from '../../../plugins/host/actions/run';
import type { ActionItemV1, ActionTargetV1 } from '../../../plugins/host/actions/types';
import type { LeftOpenEntry } from './types';

/** The host's service of what was left open (`leftopen/desktop`) and its event `leftopen:changed`. */
export type LeftOpenApi = {
  /** `dropped`: how many were let go to stay within the host's bound. `unsaved`: the host could not write the list, or found it damaged. */
  readonly list: () => Promise<{
    readonly entries: readonly LeftOpenEntry[];
    readonly dropped: number;
    readonly unsaved: boolean;
  }>;
  readonly dismiss: (id: string) => Promise<void>;
  readonly subscribe: (changed: () => void) => () => void;
};

export type LeftOpenRowData = {
  readonly entry: LeftOpenEntry;
  readonly offReason?: string | undefined;
  /** Runs the opposite, as the action it is, with its own question. Absent: it cannot be run now. */
  readonly run?: (() => void) | undefined;
};

export type LeftOpenDeps = {
  readonly api: LeftOpenApi;
  readonly actions?:
    | Pick<WindowActionHost, 'store' | 'runner' | 'connectionReady' | 'subscribe'>
    | undefined;
  readonly fail: (entry: LeftOpenEntry, error: unknown) => void;
};

const NONE: readonly LeftOpenRowData[] = [];
/** A read that failed is made again after a pause, twice as long each time, to a minute. */
const RETRY_MS = 1000;
const RETRY_MOST_MS = 60_000;
/** The host lets one window have this many questions of rights out, and answers one more `unknown` without asking the plugin. */
const ASKED_AT_ONCE = 4;

/** What the opposite runs on. The host gives it only while a held record shows the object open. */
const targetOf = ({ plugin, state, target }: LeftOpenEntry): ActionTargetV1 | undefined =>
  target === undefined || state !== 'open'
    ? undefined
    : judgedTarget({ pluginID: plugin, route: target.route, reference: target.reference });

/** Whether a read of the list still holds this row, on the same object. A read makes new objects: they are told apart by what they name. */
const stillOpen = (entries: readonly LeftOpenEntry[], { id, target }: LeftOpenEntry): boolean =>
  entries.some(
    (next) =>
      next.id === id &&
      next.target?.reference.incarnation === target?.reference.incarnation &&
      next.target !== undefined,
  );

/**
 * The one store of what was left open, for Activity and Home: it reads the list while someone listens, and again at each change. The catalog of a row's opposite is held only then too: it is what says whether the person may run it.
 */
export function createLeftOpen({ api, actions, fail }: LeftOpenDeps) {
  let entries: readonly LeftOpenEntry[] = [];
  let rows = NONE;
  let dropped = 0;
  let unsaved = false;
  let chosen = false;
  let asked = 0;
  let pause = RETRY_MS;
  let again: ReturnType<typeof setTimeout> | undefined;
  let stop: (() => void) | undefined;
  const listeners = new Set<() => void>();
  const releases = new Map<string, () => void>();
  /** How many places draw each row now: the rights of the opposite are asked for those alone. */
  const looked = new Map<string, number>();
  const rights = new Map<string, () => void>();
  /** A row whose answer was `unknown` is asked again: when, and after how long the next time. */
  const unsure = new Map<string, ReturnType<typeof setTimeout>>();
  const unsurePause = new Map<string, number>();
  let asking = false;

  const rowOf = (entry: LeftOpenEntry): LeftOpenRowData => {
    const target = targetOf(entry);
    if (target === undefined || actions === undefined) {
      return { entry };
    }

    const { store, runner, connectionReady } = actions;
    const item: ActionItemV1 | undefined = store
      .items(target)
      .find(({ descriptor }) => descriptor.id === entry.reverse.id);
    if (item === undefined) {
      return { entry };
    }

    const current = () =>
      store.current(item) && connectionReady(entry.plugin, target.route.connection);
    return {
      entry,
      offReason: item.disabledReason,
      run: () => {
        if (item.disabledReason !== undefined || !current()) {
          return;
        }

        // The run holds the catalog of its own: the row may go, and the list be left, while it is under way.
        const release = store.retain(target);
        void runner
          .runAction(item, {
            current,
            // Before it is sent, a row that has gone takes its run with it. Once sent, its going is what the run was for.
            authorize: async () => stillOpen(entries, entry),
            watch: (changed) => {
              const stops = [store.subscribe(changed), actions.subscribe(changed)];
              return () => {
                for (const one of stops) {
                  one();
                }
              };
            },
          })
          .catch((error: unknown) => {
            if (!(error instanceof RunIssue)) {
              throw error;
            }
          })
          .finally(release);
      },
    };
  };

  function giveUp(id: string): void {
    const release = rights.get(id);
    rights.delete(id);
    release?.();
  }

  /**
   * A lease of the rights for each row that is looked at and whose opposite has them, once its catalog answered, four questions out at a time: the next when one is answered. Asking publishes, and comes back here: the one run that is under way
   * goes on over the new rows.
   */
  function askRights(): void {
    if (asking || actions === undefined) {
      return;
    }

    asking = true;
    const byId = () => new Map(rows.map((row) => [row.entry.id, row]));
    for (const id of new Set([...rights.keys(), ...unsure.keys()])) {
      if (!looked.has(id) || !byId().has(id)) {
        giveUp(id);
        clearTimeout(unsure.get(id));
        unsure.delete(id);
        unsurePause.delete(id);
      }
    }

    for (const id of looked.keys()) {
      const current = byId();
      const row = current.get(id);
      if (row?.offReason === ACCESS_UNKNOWN && rights.has(id) && !unsure.has(id)) {
        const pause = unsurePause.get(id) ?? RETRY_MS;
        unsurePause.set(id, Math.min(pause * 2, RETRY_MOST_MS));
        unsure.set(
          id,
          setTimeout(() => {
            unsure.delete(id);
            // The lease holds the answer: without it the row has none, and is asked again.
            giveUp(id);
            publish();
          }, pause),
        );
      }

      const out = [...rights.keys()].filter(
        (held) => current.get(held)?.offReason === ACCESS_CHECKING,
      ).length;
      const target =
        row?.offReason === ACCESS_NOT_CHECKED && out < ASKED_AT_ONCE
          ? targetOf(row.entry)
          : undefined;
      if (target !== undefined) {
        // A lease of a catalog that was read anew says nothing: it is given up for the new question.
        giveUp(id);
        rights.set(id, actions.store.requestAccess(target));
      }
    }

    asking = false;
  }

  function publish(): void {
    // A lease for each type that a row's opposite is on, on a connection that is up: a catalog is not asked of one that is off.
    const needed = new Map<string, ActionTargetV1>();
    for (const entry of actions === undefined || stop === undefined ? [] : entries) {
      const target = targetOf(entry);
      if (
        target?.reference !== undefined &&
        actions?.connectionReady(entry.plugin, target.route.connection)
      ) {
        needed.set(
          JSON.stringify([entry.plugin, target.route.connection, target.reference.address.type]),
          target,
        );
      }
    }

    for (const [key, release] of releases) {
      if (!needed.has(key)) {
        releases.delete(key);
        release();
      }
    }

    for (const [key, target] of needed) {
      if (!releases.has(key)) {
        releases.set(key, actions!.store.retain(target));
      }
    }

    rows = entries.map(rowOf);
    for (const listener of [...listeners]) {
      listener();
    }

    askRights();
  }

  function read(): void {
    const ticket = ++asked;
    clearTimeout(again);
    // A read that fails leaves what is held: a row never goes because it could not be read.
    void api.list().then(
      (next) => {
        if (ticket === asked && stop !== undefined) {
          pause = RETRY_MS;
          entries = next.entries;
          dropped = next.dropped;
          unsaved = next.unsaved;
          // The filter goes with its last row: it must not come back by itself over the list of runs.
          chosen &&= entries.length > 0 || unsaved;
          publish();
        }
      },
      (error: unknown) => {
        console.warn('Could not read what was left open', error);
        if (ticket === asked && stop !== undefined) {
          again = setTimeout(read, pause);
          pause = Math.min(pause * 2, RETRY_MOST_MS);
        }
      },
    );
  }

  function start(): () => void {
    const stops = [
      api.subscribe(read),
      ...(actions === undefined
        ? []
        : [actions.store.subscribe(publish), actions.subscribe(publish)]),
    ];
    return () => {
      for (const one of stops) {
        one();
      }
    };
  }

  function subscribe(listener: () => void): () => void {
    listeners.add(listener);
    if (stop === undefined) {
      stop = start();
      read();
    }

    return () => {
      listeners.delete(listener);
      if (listeners.size === 0) {
        stop?.();
        stop = undefined;
        clearTimeout(again);
        pause = RETRY_MS;
        publish();
      }
    };
  }

  return {
    subscribe,
    getSnapshot: (): readonly LeftOpenRowData[] => rows,
    getDropped: (): number => dropped,
    getUnsaved: (): boolean => unsaved,
    /** Whether the person looks at what was left open: Activity shows that filter. `choose(true)` before Activity is opened shows it there. */
    isChosen: (): boolean => chosen,
    choose: (next: boolean): void => {
      if (next !== chosen) {
        chosen = next;
        for (const listener of [...listeners]) {
          listener();
        }
      }
    },
    /** A place draws this row: ask what the person may do with it. Returns the end of the look. */
    look: (id: string): (() => void) => {
      looked.set(id, (looked.get(id) ?? 0) + 1);
      askRights();
      return () => {
        const left = (looked.get(id) ?? 1) - 1;
        if (left === 0) {
          looked.delete(id);
          askRights();
        } else {
          looked.set(id, left);
        }
      };
    },
    /** Answers whether the entry is gone. */
    dismiss: async (entry: LeftOpenEntry): Promise<boolean> =>
      api.dismiss(entry.id).then(
        () => {
          read();
          return true;
        },
        async (error: unknown) => {
          // Another window may have dismissed it first: it is a failure only while the host still lists it.
          const held = await api.list().then(
            (next) => next.entries.some(({ id }) => id === entry.id),
            () => true,
          );
          if (held) {
            fail(entry, error);
          } else {
            read();
          }

          return !held;
        },
      ),
  };
}

export type LeftOpen = ReturnType<typeof createLeftOpen>;
