import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import { createOutput, type Output } from './output';
import { linesOfBatch, pluginsOfBatch, snapshotOf } from './core/read';
import { BOUNDS, plain } from './core/text';
import type { Action, DevPluginsClient, Phase, Plugin, Snapshot } from './core/types';
import { ACTION_FAILED } from './core/words';

// What the window holds of the plugins a developer links from a checkout: what the host says of each (`devtools/`, the descriptor), what the person asked of one and the host has not answered, and why the last thing asked of one failed. A framework-free store over the
// development service's seam (`DevPluginsClient`), shared by the page and by the Problems tool, so the window has ONE listener for `plugin/devtools/changed` however many of them read it.
//
// IT LISTENS ONLY WHILE SOMEBODY LISTENS TO IT. The first listener subscribes to the host's event and its reconnection and reads the list; the last one removes both, and what was read stays, so a page shown again has its cards at once while it reads again. There is no
// timer, no polling and no read on focus: the store reads when it is listened to, when the host says something changed, and when the events connection comes back. The host's output event is a second subscription, held while any plugin's output is read (`output`), and it is
// the same one for every output.

/** Where the store stands: the first read is under way, its snapshot is held, or the first read failed and nothing is known of the plugins. */
export type Status = 'loading' | 'ready' | 'failed';

export type DevPluginsSnapshot = {
  readonly status: Status;
  /** The host's revision of the snapshot held: a later one replaces it, an earlier one does not. */
  readonly revision: number;
  /** Every development plugin, in the order the host sends them. A plugin that did not change is the very object it was. */
  readonly plugins: readonly Plugin[];
  /** The phase of the plugin that most needs attention. */
  readonly worst: Phase | undefined;
  /** The action this window asked of each plugin and the host has not answered, by plugin. */
  readonly asked: Readonly<Record<string, Action>>;
  /** Why the last action this window asked of a plugin failed, in a sentence, by plugin; it stays until the next action or the person's dismissing it. */
  readonly failures: Readonly<Record<string, string>>;
};

export type DevPluginsStore = {
  /** The same object until something in it changes. */
  readonly getSnapshot: () => DevPluginsSnapshot;
  /** Calls the listener after each change; the first listener starts the store listening to the host, and the last one stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Reads the list again. Never rejects: a failure is the snapshot's. */
  readonly refresh: () => Promise<void>;
  /** Asks the host to run an action of a plugin. Never rejects: a refusal or a failure is the snapshot's `failures`. */
  readonly run: (id: string, action: Action) => Promise<void>;
  /** Forgets the failure of the last action of a plugin. */
  readonly dismiss: (id: string) => void;
  /** The output of a plugin, as a feed the log view reads (`output.ts`): the same object for as long as the store lives. */
  readonly output: (id: string) => Output;
};

export type DevPluginsStoreOptions = {
  readonly client: DevPluginsClient;
  /** Where the store says what it could not do. Default: nowhere. */
  readonly warn?: ((message: string, error?: unknown) => void) | undefined;
  /** The clock for the line that marks a new development session. Default: the platform's. */
  readonly clock?: (() => number) | undefined;
};

const NONE: Readonly<Record<string, never>> = Object.freeze({});

/** Whether two descriptors say the same: every member of what a card draws, compared one by one, so that a plugin that did not change keeps its object, and with it the card and the rows made from it. */
function same(a: Plugin, b: Plugin): boolean {
  return (
    a.id === b.id &&
    a.name === b.name &&
    a.version === b.version &&
    a.source === b.source &&
    a.phase === b.phase &&
    a.busy === b.busy &&
    a.ui === b.ui &&
    a.backend === b.backend &&
    a.devServer === b.devServer &&
    a.generation === b.generation &&
    a.error === b.error &&
    a.errors === b.errors &&
    a.warnings === b.warnings &&
    a.lastBuild?.at === b.lastBuild?.at &&
    a.lastBuild?.durationMs === b.lastBuild?.durationMs &&
    a.stages.length === b.stages.length &&
    a.stages.every(
      (stage, index) =>
        stage.name === b.stages[index]?.name && stage.state === b.stages[index].state,
    ) &&
    a.actions.length === b.actions.length &&
    a.actions.every(
      (action, index) =>
        action.action === b.actions[index]?.action && action.disabled === b.actions[index].disabled,
    ) &&
    a.problems.length === b.problems.length &&
    a.problems.every(
      (problem, index) =>
        problem.source === b.problems[index]?.source &&
        problem.severity === b.problems[index].severity &&
        problem.location === b.problems[index].location &&
        problem.message === b.problems[index].message,
    )
  );
}

/** What a refusal or a failure of the host says, as one plain sentence: its envelope's detail, else its title, else nothing. */
function sentenceOf(error: unknown): string {
  const { detail, title } = parseAppError(error);
  return plain(detail, BOUNDS.sentence) || plain(title, BOUNDS.sentence);
}

/** The record without `id`: the same object when it had none. */
function without<T>(record: Readonly<Record<string, T>>, id: string): Readonly<Record<string, T>> {
  if (!(id in record)) {
    return record;
  }

  return Object.fromEntries(Object.entries(record).filter(([key]) => key !== id));
}

export function createDevPluginsStore({
  client,
  warn,
  clock,
}: DevPluginsStoreOptions): DevPluginsStore {
  let snapshot: DevPluginsSnapshot = {
    status: 'loading',
    revision: 0,
    plugins: [],
    worst: undefined,
    asked: NONE,
    failures: NONE,
  };
  const listeners = new Set<() => void>();
  const outputs = new Map<string, Output>();
  let stops: Array<() => void> = [];
  // The read that is pending, so that the last listener's leaving gives it up and a read does not overlap another.
  let reading: AbortController | undefined;
  let again = false;
  // How many outputs read now, and the one listener of the host's output event they share.
  let readers = 0;
  let stopLog: (() => void) | undefined;

  const publish = (next: DevPluginsSnapshot): void => {
    snapshot = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  /** Tells each output what its plugin is now, and lets go of the output of a plugin that is gone while nobody reads it. */
  const observe = (): void => {
    for (const [id, output] of outputs) {
      const plugin = snapshot.plugins.find((candidate) => candidate.id === id);
      output.observe(plugin);
      if (plugin === undefined && !output.reading()) {
        outputs.delete(id);
      }
    }
  };

  /** Replaces what the store holds with the host's snapshot when it is not an earlier one, keeping the object of every plugin that says what it said. */
  const apply = (next: Snapshot): void => {
    if (snapshot.status === 'ready' && next.revision < snapshot.revision) {
      return;
    }

    const before = new Map(snapshot.plugins.map((plugin) => [plugin.id, plugin]));
    const plugins = next.plugins.map((plugin) => {
      const held = before.get(plugin.id);
      return held !== undefined && same(held, plugin) ? held : plugin;
    });
    const unchanged =
      snapshot.status === 'ready' &&
      plugins.length === snapshot.plugins.length &&
      plugins.every((plugin, index) => plugin === snapshot.plugins[index]);
    // A plugin that is no longer there has nothing to say of its last action.
    const present = new Set(plugins.map((plugin) => plugin.id));
    const gone = Object.keys(snapshot.failures).filter((id) => !present.has(id));
    const failures = gone.reduce(without, snapshot.failures);
    if (
      unchanged &&
      failures === snapshot.failures &&
      next.worst === snapshot.worst &&
      next.revision === snapshot.revision
    ) {
      return;
    }

    publish({
      ...snapshot,
      status: 'ready',
      revision: next.revision,
      plugins: unchanged ? snapshot.plugins : plugins,
      worst: next.worst,
      failures,
    });
    observe();
  };

  const read = async (): Promise<void> => {
    if (reading !== undefined) {
      again = true;
      return;
    }

    const control = new AbortController();
    reading = control;
    try {
      apply(snapshotOf(await client.list(control.signal)));
    } catch (error: unknown) {
      if (!control.signal.aborted) {
        warn?.('[dev plugins] the list could not be read', error);
        if (snapshot.status === 'loading') {
          publish({ ...snapshot, status: 'failed' });
        }
      }
    } finally {
      if (reading === control) {
        reading = undefined;
      }
    }

    if (again && listeners.size > 0) {
      again = false;
      await read();
    }
  };

  const start = (): void => {
    stops = [
      client.onChanged((wire) => {
        apply(snapshotOf(wire));
      }),
      client.onReconnect(() => {
        // The host may be another one (it restarted): its revisions start again, and the one held is no reason to ignore them.
        snapshot = { ...snapshot, revision: 0 };
        void read();
        for (const output of outputs.values()) {
          output.resync();
        }
      }),
    ];
    void read();
  };

  const stop = (): void => {
    for (const off of stops) {
      off();
    }

    stops = [];
    reading?.abort();
    reading = undefined;
    again = false;
  };

  /** The one listener of the host's output event, held while any output reads: each batch goes to the outputs of the plugins it has lines of. */
  const listenForLines = (): (() => void) => {
    readers += 1;
    if (readers === 1) {
      stopLog = client.onLog((batch) => {
        for (const id of pluginsOfBatch(batch)) {
          outputs.get(id)?.deliver(linesOfBatch(batch, id));
        }
      });
    }

    let released = false;
    return () => {
      if (released) {
        return;
      }

      released = true;
      readers -= 1;
      if (readers === 0) {
        stopLog?.();
        stopLog = undefined;
      }
    };
  };

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        start();
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          stop();
        }
      };
    },
    refresh: read,
    run: async (id, action) => {
      const plugin = snapshot.plugins.find((candidate) => candidate.id === id);
      publish({
        ...snapshot,
        asked: { ...snapshot.asked, [id]: action },
        failures: without(snapshot.failures, id),
      });
      let failure: string | undefined;
      try {
        await client.run(action, id);
      } catch (error: unknown) {
        warn?.(`[dev plugins] ${action} of ${id} failed`, error);
        failure = `${ACTION_FAILED(action, plugin?.name ?? id)} ${sentenceOf(error)}`.trim();
      }

      publish({
        ...snapshot,
        asked: without(snapshot.asked, id),
        failures:
          failure === undefined ? snapshot.failures : { ...snapshot.failures, [id]: failure },
      });
      // The host tells what the action did in its own event, a moment after; reading once more is what holds when that event was lost.
      if (listeners.size > 0) {
        await read();
      }
    },
    dismiss: (id) => {
      const failures = without(snapshot.failures, id);
      if (failures !== snapshot.failures) {
        publish({ ...snapshot, failures });
      }
    },
    output: (id) => {
      let output = outputs.get(id);
      if (output === undefined) {
        output = createOutput({ id, client, listen: listenForLines, warn, clock });
        output.observe(snapshot.plugins.find((candidate) => candidate.id === id));
        outputs.set(id, output);
      }

      return output;
    },
  };
}
