import type {
  Action,
  DevPluginsClient,
  WireLogEntry,
  WireLogPage,
  WirePlugin,
  WireSnapshot,
} from './core/types';

// The development service in memory, for tests and probes: a host that holds plugins and their output, tells what changed in its events as the real one does, and answers the calls of the seam (`DevPluginsClient`) from what it holds. It keeps the behaviours the page
// depends on: the output of a plugin is numbered from 1 and kept up to a capacity (the oldest lines roll off, and a read after a number the host no longer holds starts at the oldest it has), `Logs` returns at most `limit` lines after the one numbered `after` and says whether
// there are more, `Tail` returns the last `limit`, and the revision of the snapshot goes up by one each time it changes. What a test decides it decides here: a call it holds, a call that fails, the lines it writes. Nothing in the product imports it.

/** How many lines of a plugin's output the host keeps, as the real one does (`devserver.DefaultLogBufferSize`). */
export const CAPACITY = 5000;

/** A development plugin as the host describes it, with every member a test does not name at its default: a plugin that is ready, with its three stages, and the actions of a plugin that is running. */
export function devPlugin(overrides: Partial<WirePlugin> & { readonly id: string }): WirePlugin {
  return {
    name: overrides.id,
    version: '0.1.0',
    source: `/work/${overrides.id}`,
    phase: 'ready',
    ui: true,
    backend: true,
    devServer: '127.0.0.1:5173',
    generation: `${overrides.id}-g1`,
    stages: [
      { name: 'build', state: 'ready' },
      { name: 'ui', state: 'ready' },
      { name: 'backend', state: 'ready' },
      { name: 'controllers', state: 'ready' },
    ],
    lastBuild: { at: '2026-12-08T10:30:00Z', durationMs: 3100 },
    problems: [],
    errors: 0,
    warnings: 0,
    actions: [
      { action: 'restart' },
      { action: 'rebuild' },
      { action: 'reload' },
      { action: 'stop' },
    ],
    ...overrides,
  };
}

/** A plugin that is linked and not running: no session, no stage, and the one action it offers. */
export const stoppedPlugin = (
  overrides: Partial<WirePlugin> & { readonly id: string },
): WirePlugin =>
  devPlugin({
    phase: 'stopped',
    devServer: undefined,
    generation: undefined,
    stages: [],
    lastBuild: undefined,
    actions: [{ action: 'start' }],
    ...overrides,
  });

export type MemoryHost = {
  readonly client: DevPluginsClient;
  /** What the host holds now. */
  readonly snapshot: () => WireSnapshot;
  /** Replaces the plugins the host holds: the revision goes up by one and, unless `quiet`, the host says it in its event. */
  readonly set: (plugins: readonly WirePlugin[], options?: { readonly quiet?: boolean }) => void;
  /** Tells the host's change event a snapshot the test makes up: one that is older than what the window holds, or from a host that started over. */
  readonly say: (snapshot: WireSnapshot) => void;
  /** The host started over: it holds these plugins, and its revisions begin at 1 again. Nothing is told: a window learns of it when its connection comes back. */
  readonly restart: (plugins: readonly WirePlugin[]) => void;
  /** Writes lines into the output of a plugin: each is numbered after the last, and, unless `quiet`, told in the host's output event, as one batch. Answers the entries written. */
  readonly write: (
    id: string,
    lines: ReadonlyArray<string | { readonly text: string; readonly level?: string }>,
    options?: { readonly quiet?: boolean },
  ) => readonly WireLogEntry[];
  /** Tells the output event a batch the test makes up: a line of another plugin, a line out of order, a number that jumps. */
  readonly emit: (entries: readonly WireLogEntry[]) => void;
  /** A new development session of a plugin: its output is empty and numbered from 1 again. */
  readonly newSession: (id: string) => void;
  /** The events connection came back. */
  readonly reconnect: () => void;
  /** Every call the client got, in order: `list`, `run:rebuild:orders`, `tail:orders:1000`, `logs:orders:5:1000`. */
  readonly calls: string[];
  /** How many listeners each event has now. */
  readonly listening: () => {
    readonly changed: number;
    readonly log: number;
    readonly reconnect: number;
  };
  /** Holds the next call by this name until the test lets it go. */
  readonly hold: (name: Call) => { readonly release: () => void };
  /** Makes the next call by this name reject with the error. */
  readonly fail: (name: Call, error: unknown) => void;
  /** What a `run` does to the host, besides being counted: default nothing. */
  readonly onRun: (handler: (action: Action, id: string, host: MemoryHost) => void) => void;
};

const noop = (): void => undefined;

type Call = 'list' | 'tail' | 'logs' | 'run';

/** A promise that rejects with the reason a signal ended with. */
const endedBy = async (signal: AbortSignal): Promise<never> =>
  new Promise<never>((_resolve, reject) => {
    signal.addEventListener(
      'abort',
      () => {
        reject(signal.reason as Error);
      },
      { once: true },
    );
  });

export function createMemoryHost(initial: readonly WirePlugin[] = []): MemoryHost {
  let plugins: readonly WirePlugin[] = initial;
  let revision = 1;
  const outputs = new Map<string, WireLogEntry[]>();
  const counters = new Map<string, number>();
  const changed = new Set<(snapshot: WireSnapshot) => void>();
  const log = new Set<(entries: readonly WireLogEntry[]) => void>();
  const reconnects = new Set<() => void>();
  const holds = new Map<Call, Array<Promise<void>>>();
  const failures = new Map<Call, unknown[]>();
  let behaviour: (action: Action, id: string, host: MemoryHost) => void = noop;
  const calls: string[] = [];

  const snapshot = (): WireSnapshot => ({
    revision,
    plugins,
    worst:
      plugins.length === 0
        ? undefined
        : plugins.reduce(
            (worst, plugin) => (rank(plugin.phase) < rank(worst) ? plugin.phase : worst),
            plugins[0]?.phase ?? 'stopped',
          ),
  });

  const rank = (phase: string): number =>
    ['failed', 'building', 'starting', 'stopped', 'ready'].indexOf(phase);

  const entriesOf = (id: string): WireLogEntry[] => {
    let list = outputs.get(id);
    if (list === undefined) {
      list = [];
      outputs.set(id, list);
    }

    return list;
  };

  const page = (entries: readonly WireLogEntry[], after: number, more: boolean): WireLogPage => ({
    entries: [...entries],
    next: entries.at(-1)?.seq ?? after,
    more,
  });

  const host: MemoryHost = {
    calls,
    snapshot,
    set: (next, options) => {
      plugins = next;
      revision += 1;
      if (options?.quiet !== true) {
        for (const listener of [...changed]) {
          listener(snapshot());
        }
      }
    },
    say: (told) => {
      for (const listener of [...changed]) {
        listener(told);
      }
    },
    restart: (next) => {
      plugins = next;
      revision = 1;
    },
    write: (id, lines, options) => {
      const entries = entriesOf(id);
      const written = lines.map((line): WireLogEntry => {
        const seq = (counters.get(id) ?? 0) + 1;
        counters.set(id, seq);
        const entry = {
          seq,
          timestamp: '2026-12-08T10:30:00Z',
          source: 'go-build',
          level: typeof line === 'string' ? 'info' : (line.level ?? 'info'),
          message: typeof line === 'string' ? line : line.text,
          pluginID: id,
        };
        entries.push(entry);
        return entry;
      });
      if (entries.length > CAPACITY) {
        entries.splice(0, entries.length - CAPACITY);
      }

      if (options?.quiet !== true) {
        host.emit(written);
      }

      return written;
    },
    emit: (entries) => {
      for (const listener of [...log]) {
        listener(entries);
      }
    },
    newSession: (id) => {
      outputs.set(id, []);
      counters.set(id, 0);
    },
    reconnect: () => {
      for (const listener of [...reconnects]) {
        listener();
      }
    },
    listening: () => ({ changed: changed.size, log: log.size, reconnect: reconnects.size }),
    hold: (name) => {
      let release = noop;
      const held = new Promise<void>((resolve) => {
        release = resolve;
      });
      holds.set(name, [...(holds.get(name) ?? []), held]);
      return { release };
    },
    fail: (name, error) => {
      failures.set(name, [...(failures.get(name) ?? []), error]);
    },
    onRun: (handler) => {
      behaviour = handler;
    },
    client: {
      list: async (signal) => {
        calls.push('list');
        await wait('list', signal);
        return snapshot();
      },
      run: async (action, id) => {
        calls.push(`run:${action}:${id}`);
        await wait('run');
        behaviour(action, id, host);
        return plugins.find((plugin) => plugin.id === id);
      },
      tail: async (id, limit, signal) => {
        calls.push(`tail:${id}:${String(limit)}`);
        await wait('tail', signal);
        const entries = entriesOf(id);
        return page(entries.slice(-limit), 0, false);
      },
      logs: async (id, after, limit, signal) => {
        calls.push(`logs:${id}:${String(after)}:${String(limit)}`);
        await wait('logs', signal);
        const newer = entriesOf(id).filter((entry) => entry.seq > after);
        return page(newer.slice(0, limit), after, newer.length > limit);
      },
      onChanged: (listener) => {
        changed.add(listener);
        return () => {
          changed.delete(listener);
        };
      },
      onLog: (listener) => {
        log.add(listener);
        return () => {
          log.delete(listener);
        };
      },
      onReconnect: (listener) => {
        reconnects.add(listener);
        return () => {
          reconnects.delete(listener);
        };
      },
    },
  };

  /** A call waits for the hold a test put on it, ends with the signal that says so, and fails with what a test decided. */
  async function wait(name: Call, signal?: AbortSignal): Promise<void> {
    signal?.throwIfAborted();
    const held = holds.get(name)?.shift();
    if (held !== undefined) {
      await (signal === undefined ? held : Promise.race([held, endedBy(signal)]));
    }

    const error = failures.get(name)?.shift();
    if (error !== undefined) {
      // oxlint-disable-next-line typescript/only-throw-error -- the host rejects with its parsed envelope, a plain object, and that is what the store reads
      throw error;
    }
  }

  return host;
}
