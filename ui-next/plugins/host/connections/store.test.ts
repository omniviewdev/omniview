import { silentSentence } from '../../../../packages/omniviewdev-runtime/src/connection/silentSentence';
import type { AppError } from '@omniviewdev/runtime/ui/v2';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ConnectionsApi, StartStatus, StateRecord } from './api';
import { NAME_MAX } from '../../../shell/connections/connectionName';
import { choiceOfList, resolveConnection } from '../context/connection';
import { unusedVerbs } from '../home/homeTesting';
import { createConnectionsStore, type ConnectionsStoreOptions } from './store';
import { type ConnectionsStore, type Hold } from '../../../shell/connections/contracts';
import { labelOf } from '../../../shell/connections/labels';
import type { ConnectOutcome, ConnectionState } from '../../../shell/connections/types';
import { DETAIL_MAX } from '../../../shell/connections/words';

// The connection store (store.ts) over a fake host: every call it makes is a promise the test settles, so the order in which the host answers is the test's. No runtime, no host, no timers except where a test says so.

type Answer = Readonly<Record<string, readonly StateRecord[]>>;
type Deferred<T> = {
  readonly promise: Promise<T>;
  readonly resolve: (value: T) => void;
  readonly reject: (reason: unknown) => void;
};
type Start = Deferred<StartStatus> & { readonly plugin: string; readonly key: string };
type Timer = { readonly run: () => void; readonly ms: number; isCancelled: boolean };

function deferred<T>(): Deferred<T> {
  const { promise, resolve, reject } = Promise.withResolvers<T>();
  return { promise, resolve, reject };
}

function fakeApi(overrides: Partial<ConnectionsApi> = {}) {
  const reads: Array<Deferred<Answer>> = [];
  const starts: Start[] = [];
  const statusListeners = new Set<() => void>();
  const everyStatusListener: Array<() => void> = [];
  const syncListeners = new Map<string, Set<() => void>>();
  const api: ConnectionsApi = {
    ...unusedVerbs,
    accept: async () => undefined,
    states: async () => {
      const read = deferred<Answer>();
      reads.push(read);
      return read.promise;
    },
    start: async (plugin, key) => {
      const start = { ...deferred<StartStatus>(), plugin, key };
      starts.push(start);
      return start.promise;
    },
    onStatus: (listener) => {
      statusListeners.add(listener);
      everyStatusListener.push(listener);
      return () => {
        statusListeners.delete(listener);
      };
    },
    onSync: (plugin, listener) => {
      const set = syncListeners.get(plugin) ?? new Set<() => void>();
      syncListeners.set(plugin, set);
      set.add(listener);
      return () => {
        set.delete(listener);
      };
    },
    ...overrides,
  };
  return {
    api,
    reads,
    starts,
    everyStatusListener,
    emitStatus: () => {
      for (const listener of [...statusListeners]) {
        listener();
      }
    },
    emitSync: (plugin: string) => {
      for (const listener of [...(syncListeners.get(plugin) ?? [])]) {
        listener();
      }
    },
    /** What the window follows now: how many status handlers, and the plugins whose sync has a handler. */
    following: () => ({
      status: statusListeners.size,
      sync: [...syncListeners]
        .filter(([, set]) => set.size > 0)
        .map(([plugin]) => plugin)
        .sort(),
    }),
  };
}

type World = ReturnType<typeof fakeApi> & {
  readonly store: ConnectionsStore;
  readonly timers: Timer[];
};

function build(
  options: ConnectionsStoreOptions = {},
  overrides: Partial<ConnectionsApi> = {},
): World {
  const fake = fakeApi(overrides);
  const timers: Timer[] = [];
  const schedule = (run: () => void, ms: number): (() => void) => {
    const timer: Timer = { run, ms, isCancelled: false };
    timers.push(timer);
    return () => {
      timer.isCancelled = true;
    };
  };

  return { ...fake, timers, store: createConnectionsStore(fake.api, { schedule, ...options }) };
}

const record = (
  id: string,
  name: string | undefined,
  readiness = 'CONNECTED',
  readinessError?: AppError,
): StateRecord => ({
  connection: name === undefined ? { id } : { id, name },
  readiness,
  ...(readinessError === undefined ? {} : { readinessError }),
});

/** The envelope as the host sends it, and as Wails delivers it. */
const envelope = (patch: Partial<AppError>): AppError => ({
  type: 'omniview:internal',
  title: 'Operation failed',
  status: 500,
  detail: 'The operation could not be completed.',
  ...patch,
});
const wails = (body: AppError): Error =>
  Object.assign(new Error(JSON.stringify(body)), { cause: body });
const UNAUTHORIZED = envelope({
  type: 'omniview:resource/unauthorized',
  title: 'Authentication required',
  status: 401,
  detail: 'The connection needs you to sign in.',
  code: 'UNAUTHORIZED',
  recovery: 'none',
});
const FORBIDDEN = envelope({
  type: 'omniview:resource/forbidden',
  title: 'Access denied',
  status: 403,
  detail: 'The role may not connect.',
  code: 'FORBIDDEN',
  recovery: 'none',
});
const NOT_RESPONDING = envelope({
  type: 'omniview:connection/failed',
  title: 'Source unavailable',
  status: 503,
  detail: 'The server refused the connection.',
  code: 'UNAVAILABLE',
  recovery: 'reconnect',
});
const TIMED_OUT = envelope({
  type: 'omniview:resource/timeout',
  title: 'Timed out',
  status: 408,
  detail: 'TLS handshake timed out.',
  code: 'TIMEOUT',
});
const BROKEN = envelope({ detail: 'The plugin could not open it.' });
const REFUSED = envelope({
  type: 'omniview:credential/store-unavailable',
  title: 'Credential not valid for this server',
  status: 424,
  code: 'CREDENTIAL_AUDIENCE_MISMATCH',
  recovery: 'none',
  detail:
    'The credential that was issued for this connection is not valid for the server that the connection points at, so it was not sent. '.repeat(
      2,
    ),
});

/**
 * What the host's list can say of a connection whose start failed: the readiness FAILED with its error (the host's public form, `readinessError`), the state that error is and the host's own line (none when the host gave no
 * error). The store keeps nothing of its own about a failed start: the connection is what the last list said, whoever made the start.
 */
const HOST_SAYS: Array<
  [name: string, error: AppError | undefined, state: ConnectionState, reason: string | undefined]
> = [
  ['a sign-in is needed', UNAUTHORIZED, 'unauthorized', 'The connection needs you to sign in.'],
  ['access is denied', FORBIDDEN, 'forbidden', 'The role may not connect.'],
  [
    'the server refused the connection',
    NOT_RESPONDING,
    'unreachable',
    'The server refused the connection.',
  ],
  [
    'the host name is unknown',
    envelope({ ...NOT_RESPONDING, detail: 'Host lookup failed.' }),
    'unreachable',
    'Host lookup failed.',
  ],
  [
    'the start got no answer',
    TIMED_OUT,
    'unreachable',
    'Does not answer. TLS handshake timed out.',
  ],
  [
    'the host refused the start on its credential',
    REFUSED,
    'failed',
    'Its credential is not valid for this server.',
  ],
  [
    'the start failed and the host did not classify it',
    BROKEN,
    'failed',
    'The plugin could not open it.',
  ],
  ['the start failed and the host gave no error', undefined, 'failed', undefined],
];

/** Lets every promise the store is waiting on run; a promise that is still pending after it is waiting for the test. */
const flush = async (): Promise<void> => {
  await new Promise<void>((resolve) => {
    setTimeout(resolve, 0);
  });
};

/** Whether a promise has settled, and with what, without waiting for it. */
function watch<T>(promise: Promise<T>): {
  readonly isDone: () => boolean;
  readonly value: () => T | undefined;
} {
  let isFinished = false;
  let result: T | undefined;
  void promise.then((value) => {
    isFinished = true;
    result = value;
  });
  return { isDone: () => isFinished, value: () => result };
}

/** Reads the host once and answers it. */
async function loadedWith(world: World, answer: Answer): Promise<void> {
  const done = world.store.refresh();
  world.reads[world.reads.length - 1].resolve(answer);
  await done;
}

const connection = (world: World, plugin: string, key: string) =>
  world.store
    .getSnapshot()
    .connections.find((entry) => entry.plugin === plugin && entry.key === key);
const stateOf = (world: World, plugin: string, key: string): ConnectionState | undefined =>
  connection(world, plugin, key)?.state;
const keys = (world: World): string[] =>
  world.store.getSnapshot().connections.map((entry) => `${entry.plugin}/${entry.key}`);

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('a list the host refuses while a connection is changing', () => {
  const CHANGING = envelope({
    type: 'omniview:resource/unavailable',
    title: 'Unavailable',
    status: 503,
    code: 'UNAVAILABLE',
    detail: 'Connection configuration is changing.',
  });

  it('is asked again by the window itself, and is not said to have failed', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    void world.store.refresh();
    world.reads[1].reject(wails(CHANGING));
    await flush();
    expect(world.store.getSnapshot().failed).toBe(false);

    world.timers.at(-1)?.run();
    await flush();
    world.reads[2].resolve({ acme: [record('main', 'Main', 'CONNECTED')] });
    await flush();
    expect(world.store.getSnapshot().failed).toBe(false);
    expect(stateOf(world, 'acme', 'main')).toBe('connected');
  });

  it('is asked again with what the host is still reading asked again, so that a plugin that listed none in between is not said to be at it', async () => {
    let atIt: readonly string[] = ['acme'];
    const world = build({}, { reading: async () => atIt });

    void world.store.refresh();
    await flush();
    world.reads[0].reject(wails(CHANGING));
    await flush();
    atIt = [];
    world.timers.at(-1)?.run();
    await flush();
    world.reads[1].resolve({});
    await flush();

    expect(world.store.getSnapshot()).toEqual({
      loaded: true,
      read: new Set(),
      failed: false,
      connections: [],
    });
  });

  it('is the only refusal that waits: a plugin that is unavailable for another reason is said to have failed at once', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    void world.store.refresh();
    world.reads[1].reject(wails(NOT_RESPONDING));
    await flush();

    expect(world.store.getSnapshot().failed).toBe(true);
    expect(world.timers).toHaveLength(0);
  });

  it('waits no longer once the list of a later read has landed', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    const first = watch(world.store.refresh());
    world.reads[1].reject(wails(CHANGING));
    await flush();
    const later = world.store.changed();
    world.reads[2].resolve({ acme: [record('main', 'Main', 'CONNECTED')] });
    await later;
    await flush();

    expect(first.isDone()).toBe(true);
    expect(world.timers.at(-1)?.isCancelled).toBe(true);
    expect(stateOf(world, 'acme', 'main')).toBe('connected');
  });

  it('takes the list of its second ask over that of a read begun before that ask and answered after it', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    void world.store.refresh();
    world.reads[1].reject(wails(CHANGING));
    await flush();
    void world.store.changed();
    world.timers.at(-1)?.run();
    await flush();
    world.reads[3].resolve({ acme: [record('main', 'Main', 'CONNECTED')] });
    await flush();
    world.reads[2].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();

    expect(stateOf(world, 'acme', 'main')).toBe('connected');
  });

  it('asks no more once the window has left', async () => {
    const world = build();
    const detach = world.store.attach();
    world.reads[0].reject(wails(CHANGING));
    await flush();
    detach();
    await flush();

    expect(world.timers.at(-1)?.isCancelled).toBe(true);
    expect(world.reads).toHaveLength(1);
  });

  it('is said to have failed where the host goes on refusing it', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    void world.store.refresh();
    for (const read of [1, 2, 3, 4]) {
      world.reads[read].reject(wails(CHANGING));
      await flush();
      world.timers.at(-1)?.run();
      await flush();
    }

    expect(world.reads).toHaveLength(5);
    expect(world.store.getSnapshot()).toMatchObject({
      failed: true,
      connections: [{ key: 'main' }],
    });
  });
});

describe('a hold the host says ahead of its list', () => {
  it('says of a connection that its plugin did not say its state, until it does', async () => {
    let unanswered = true;
    const store = createConnectionsStore({
      ...unusedVerbs,
      states: async () =>
        Promise.resolve({
          acme: [
            {
              connection: { id: 'a', name: 'a' },
              readiness: 'FAILED',
              ...(unanswered ? { unanswered } : {}),
            },
          ],
        }),
      start: async () => Promise.resolve({ status: 'CONNECTED' }),
      onStatus: () => () => undefined,
      onSync: () => () => undefined,
    });
    await store.refresh();
    expect(store.getSnapshot().connections[0].unanswered).toBe(true);
    unanswered = false;
    await store.changed();
    expect(store.getSnapshot().connections[0]).not.toHaveProperty('unanswered');
  });

  it('is applied at once, is not undone by a read that began before it, and gives way to one that began after it', async () => {
    let say: (plugin: string, key: string, held: boolean) => void = () => undefined;
    const world = build(
      {},
      {
        onHeld: (listener) => {
          say = listener;
          return () => undefined;
        },
      },
    );
    const detach = world.store.attach();
    await loadedWith(world, { acme: [record('north', 'North')] });
    const before = world.store.refresh();

    say('acme', 'north', true);
    expect(connection(world, 'acme', 'north')?.held).toBe(true);

    world.reads[world.reads.length - 1].resolve({ acme: [record('north', 'North')] });
    await before;
    expect(connection(world, 'acme', 'north')?.held).toBe(true);

    await loadedWith(world, { acme: [record('north', 'North')] });
    expect(connection(world, 'acme', 'north')?.held).toBeUndefined();
    detach();
  });
});

describe('the list', () => {
  it('is empty, not loaded and not failed before anything was read', () => {
    expect(build().store.getSnapshot()).toEqual({
      loaded: false,
      read: new Set(),
      failed: false,
      connections: [],
    });
  });

  it('reads the host when asked, and lists what it said once the read has finished', async () => {
    const world = build();

    const done = world.store.refresh();
    expect(world.reads).toHaveLength(1);
    expect(world.store.getSnapshot().loaded).toBe(false);
    world.reads[0].resolve({
      acme: [record('main', 'Main'), record('spare', 'Spare', 'DISCONNECTED')],
    });
    await done;

    expect(world.store.getSnapshot()).toEqual({
      loaded: true,
      read: new Set(['acme']),
      failed: false,
      connections: [
        { plugin: 'acme', key: 'main', name: 'Main', state: 'connected', reason: undefined },
        { plugin: 'acme', key: 'spare', name: 'Spare', state: 'disconnected', reason: undefined },
      ],
    });
  });

  it('tells a plugin that has no connections from one of which the host said nothing, also after a read that failed', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main')], bare: [] });
    const { read } = world.store.getSnapshot();
    expect(read).toEqual(new Set(['acme', 'bare']));

    await loadedWith(world, { acme: [], bare: [] });
    expect(world.store.getSnapshot().read).toBe(read);

    const failing = world.store.refresh();
    world.reads.at(-1)?.reject(new Error('no answer'));
    await failing;
    expect(world.store.getSnapshot()).toMatchObject({ failed: true, connections: [] });
    expect(world.store.getSnapshot().read).toBe(read);

    await loadedWith(world, { bare: [] });
    expect(world.store.getSnapshot().read).toEqual(new Set(['bare']));
  });

  it('says which plugins the host is still reading, asked before the list', async () => {
    const asked: string[] = [];
    let atIt: readonly string[] = ['acme'];
    const world = build(
      {},
      {
        reading: async () => {
          asked.push('reading');
          return atIt;
        },
      },
    );
    void world.store.refresh();
    await flush();
    expect([asked.length, world.reads.length]).toEqual([1, 1]);
    world.reads[0].resolve({});
    await flush();
    expect(world.store.getSnapshot()).toEqual({
      loaded: true,
      read: new Set(),
      failed: false,
      connections: [],
      reading: ['acme'],
    });

    atIt = [];
    void world.store.changed();
    await flush();
    world.reads[1].resolve({});
    await flush();
    expect(world.store.getSnapshot().reading).toBeUndefined();
  });

  it('takes no plugin out of what is still being read without its list, and adds those named, where the list could not be read', async () => {
    let atIt: readonly string[] = ['acme'];
    const world = build({}, { reading: async () => atIt });
    const read = async (at: number) => {
      void world.store.changed();
      await flush();
      return world.reads[at];
    };
    (await read(0)).resolve({});
    await flush();

    atIt = [];
    (await read(1)).reject(wails(NOT_RESPONDING));
    await flush();
    expect(world.store.getSnapshot()).toMatchObject({ failed: true, reading: ['acme'] });

    atIt = ['beta'];
    (await read(2)).reject(wails(NOT_RESPONDING));
    await flush();
    expect(world.store.getSnapshot()).toMatchObject({ failed: true, reading: ['acme', 'beta'] });

    atIt = [];
    (await read(3)).resolve({});
    await flush();
    expect(world.store.getSnapshot()).toEqual({
      loaded: true,
      read: new Set(),
      failed: false,
      connections: [],
    });
  });

  it('is loaded with nothing in it when the host has no connections', async () => {
    const world = build();

    await loadedWith(world, {});

    expect(world.store.getSnapshot()).toEqual({
      loaded: true,
      read: new Set(),
      failed: false,
      connections: [],
    });
  });

  it("carries the plugin's description as the connection's detail, as one line, and none when the plugin gave none", async () => {
    const world = build();

    await loadedWith(world, {
      acme: [
        {
          connection: { id: 'with', name: 'With', description: '  EKS \n us-east-1 ' },
          readiness: 'CONNECTED',
        },
        {
          connection: { id: 'without', name: 'Without', description: '   ' },
          readiness: 'CONNECTED',
        },
        record('absent', 'Absent'),
      ],
    });

    expect(world.store.getSnapshot().connections.map((entry) => [entry.key, entry.detail])).toEqual(
      [
        ['absent', undefined],
        ['with', 'EKS us-east-1'],
        ['without', undefined],
      ],
    );
  });

  it("clips a name that is too long where the host's list comes in, with the same limit as a name a page's lane says: one million characters are NAME_MAX, and a name that fits is untouched (N2)", async () => {
    const world = build();
    const normal = 'gke_project-123456_europe-west1-b_production-cluster-1';

    await loadedWith(world, {
      acme: [
        {
          connection: {
            id: 'huge',
            name: 'n'.repeat(1_000_000),
            description: 'd'.repeat(1_000_000),
          },
          readiness: 'CONNECTED',
        },
        record('normal', normal),
      ],
    });

    expect(connection(world, 'acme', 'huge')?.name).toBe(`${'n'.repeat(NAME_MAX - 1)}…`);
    expect(connection(world, 'acme', 'huge')?.detail).toHaveLength(DETAIL_MAX);
    expect(connection(world, 'acme', 'normal')?.name).toBe(normal);
  });

  it('makes a new connection when only the detail changed, and keeps the very object when nothing did', async () => {
    const world = build();
    await loadedWith(world, {
      acme: [{ connection: { id: 'a', name: 'A', description: 'one' }, readiness: 'CONNECTED' }],
    });
    const first = connection(world, 'acme', 'a');

    await loadedWith(world, {
      acme: [{ connection: { id: 'a', name: 'A', description: 'one' }, readiness: 'CONNECTED' }],
    });
    expect(connection(world, 'acme', 'a')).toBe(first);

    await loadedWith(world, {
      acme: [{ connection: { id: 'a', name: 'A', description: 'two' }, readiness: 'CONNECTED' }],
    });
    expect(connection(world, 'acme', 'a')).not.toBe(first);
    expect(connection(world, 'acme', 'a')?.detail).toBe('two');
  });

  it("says each connection's state as the host's readiness says it, with the host's own line for a failure it classified", async () => {
    const world = build();

    await loadedWith(world, {
      acme: [
        record('a', 'A', 'CONNECTED'),
        record('b', 'B', 'PENDING'),
        record('c', 'C', 'DISCONNECTED'),
        record('d', 'D', 'UNKNOWN'),
        record('e', 'E', 'FAILED'),
        record('f', 'F', 'FAILED', UNAUTHORIZED),
        record('g', 'G', 'FAILED', FORBIDDEN),
        record('h', 'H', 'FAILED', NOT_RESPONDING),
      ],
    });

    expect(
      world.store.getSnapshot().connections.map((entry) => [entry.key, entry.state, entry.reason]),
    ).toEqual([
      ['a', 'connected', undefined],
      ['b', 'connecting', undefined],
      ['c', 'disconnected', undefined],
      ['d', 'disconnected', undefined],
      ['e', 'failed', undefined],
      ['f', 'unauthorized', 'The connection needs you to sign in.'],
      ['g', 'forbidden', 'The role may not connect.'],
      ['h', 'unreachable', 'The server refused the connection.'],
    ]);
  });

  it('sorts by plugin, then name (numbers by value, case ignored), then key, whatever order the host answered in', async () => {
    const world = build();

    await loadedWith(world, {
      west: [
        record('z', 'Zulu'),
        record('n10', 'Item 10'),
        record('n2', 'Item 2'),
        record('t2', 'Same'),
        record('t1', 'Same'),
      ],
      acme: [
        record('k1', 'Beta'),
        record('k2', 'alpha'),
        record('k3', 'Alpha'),
        record('k4', undefined),
      ],
    });

    expect(keys(world)).toEqual([
      'acme/k2',
      'acme/k3',
      'acme/k1',
      'acme/k4',
      'west/n2',
      'west/n10',
      'west/t1',
      'west/t2',
      'west/z',
    ]);
  });

  it('orders two connections that differ only in case the same way whatever order the host gave them in', async () => {
    const first = build();
    const second = build();

    await loadedWith(first, { acme: [record('k', 'Same'), record('K', 'Same')] });
    await loadedWith(second, { acme: [record('K', 'Same'), record('k', 'Same')] });

    expect(keys(first)).toEqual(keys(second));
  });

  it('says a name trimmed, and "Unnamed connection" when there is none: never the key', async () => {
    const world = build();

    await loadedWith(world, {
      acme: [record('k1', '  Main  '), record('k2', undefined), record('k3', '   ')],
    });

    expect(
      world.store.getSnapshot().connections.map((entry) => [entry.name, entry.unnamed]),
    ).toEqual([
      ['Main', undefined],
      ['Unnamed connection', true],
      ['Unnamed connection', true],
    ]);
  });

  it('keeps the connections of two plugins that use the same key apart', async () => {
    const world = build();
    await loadedWith(world, {
      acme: [record('main', 'Main', 'DISCONNECTED')],
      west: [record('main', 'Main', 'DISCONNECTED')],
    });

    void world.store.connect('west', 'main');

    expect(stateOf(world, 'west', 'main')).toBe('connecting');
    expect(stateOf(world, 'acme', 'main')).toBe('disconnected');
  });
});

describe('the snapshot', () => {
  it('is the same object, and tells nobody, after a read that says what the last one said', async () => {
    const world = build();
    await loadedWith(world, {
      acme: [record('main', 'Main'), record('spare', 'Spare', 'DISCONNECTED')],
    });
    const before = world.store.getSnapshot();
    const listener = vi.fn();
    world.store.subscribe(listener);

    await loadedWith(world, {
      acme: [record('spare', 'Spare', 'DISCONNECTED'), record('main', 'Main')],
    });

    expect(world.store.getSnapshot()).toBe(before);
    expect(listener).not.toHaveBeenCalled();
  });

  it('is a new object, and tells the listeners once, when something changed; the connections that did not change are the same objects', async () => {
    const world = build();
    await loadedWith(world, {
      acme: [record('main', 'Main'), record('spare', 'Spare', 'DISCONNECTED')],
    });
    const before = world.store.getSnapshot();
    const listener = vi.fn();
    const stop = world.store.subscribe(listener);

    await loadedWith(world, {
      acme: [record('main', 'Main'), record('spare', 'Spare', 'CONNECTED')],
    });

    const after = world.store.getSnapshot();
    expect(after).not.toBe(before);
    expect(after.connections[0]).toBe(before.connections[0]);
    expect(after.connections[1]).not.toBe(before.connections[1]);
    expect(after.connections[1]?.state).toBe('connected');
    expect(listener).toHaveBeenCalledTimes(1);

    stop();
    await loadedWith(world, {});
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it('does not let a listener that throws stop the others, nor turn a read into a rejection', async () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const world = build();
    world.store.subscribe(() => {
      throw new Error('a listener that fails');
    });
    const heard = vi.fn();
    world.store.subscribe(heard);

    await expect(loadedWith(world, { acme: [record('main', 'Main')] })).resolves.toBeUndefined();

    expect(heard).toHaveBeenCalledTimes(1);
    expect(logged).toHaveBeenCalled();
  });
});

describe('a read', () => {
  it('that fails keeps the list the last read that worked said, and says it failed; the next that works says it did not', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main')] });
    const connections = world.store.getSnapshot().connections;

    const failing = world.store.refresh();
    world.reads[1].reject(new Error('the host is gone'));
    await failing;

    expect(world.store.getSnapshot()).toEqual({
      loaded: true,
      read: new Set(['acme']),
      failed: true,
      connections,
    });
    expect(world.store.getSnapshot().connections).toBe(connections);

    await loadedWith(world, { acme: [record('main', 'Main')] });
    expect(world.store.getSnapshot().failed).toBe(false);
  });

  it('that fails first is loaded, failed and empty', async () => {
    const world = build();

    const failing = world.store.refresh();
    world.reads[0].reject(new Error('the host is gone'));
    await failing;

    expect(world.store.getSnapshot()).toEqual({
      loaded: true,
      read: new Set(),
      failed: true,
      connections: [],
    });
  });

  it('is a failure, never a rejection, when the host throws instead of rejecting or answers what is not a list', async () => {
    const throwing = build(
      {},
      {
        states: () => {
          throw new Error('no runtime');
        },
      },
    );
    await expect(throwing.store.refresh()).resolves.toBeUndefined();
    expect(throwing.store.getSnapshot()).toEqual({
      loaded: true,
      read: new Set(),
      failed: true,
      connections: [],
    });

    const nothing = build();
    const done = nothing.store.refresh();
    nothing.reads[0].resolve(undefined as unknown as Answer);
    await expect(done).resolves.toBeUndefined();
    expect(nothing.store.getSnapshot().failed).toBe(true);
  });

  it('is shared by the calls that overlap, and a call after it ended reads again', async () => {
    const world = build();

    const first = world.store.refresh();
    const second = world.store.refresh();
    expect(world.reads).toHaveLength(1);
    world.reads[0].resolve({});
    await Promise.all([first, second]);
    expect(world.reads).toHaveLength(1);

    const third = world.store.refresh();
    expect(world.reads).toHaveLength(2);
    world.reads[1].resolve({});
    await third;
  });

  it('that began before another that ended first never overwrites it, whichever way the host answers', async () => {
    const world = build();
    const stop = world.store.attach();
    // The first read is in flight; the host changes under it, so the read the event asks for is a new one (the first may not have seen the change).
    world.emitStatus();
    world.timers[0].run();
    expect(world.reads).toHaveLength(2);

    world.reads[1].resolve({ acme: [record('main', 'Newer')] });
    await flush();
    world.reads[0].resolve({ acme: [record('main', 'Older')] });
    await flush();
    expect(world.store.getSnapshot().connections.map((entry) => entry.name)).toEqual(['Newer']);

    // And when the older one ends first, it is taken, and the newer one that ends after it is what stays.
    world.emitStatus();
    world.timers[1].run();
    world.emitStatus();
    world.timers[2].run();
    expect(world.reads).toHaveLength(4);
    world.reads[2].resolve({ acme: [record('main', 'Second')] });
    await flush();
    expect(world.store.getSnapshot().connections.map((entry) => entry.name)).toEqual(['Second']);
    world.reads[3].resolve({ acme: [record('main', 'Third')] });
    await flush();
    expect(world.store.getSnapshot().connections.map((entry) => entry.name)).toEqual(['Third']);
    stop();
  });

  it('that fails after a newer one worked changes nothing', async () => {
    const world = build();
    const stop = world.store.attach();
    world.emitStatus();
    world.timers[0].run();

    world.reads[1].resolve({ acme: [record('main', 'Main')] });
    await flush();
    world.reads[0].reject(new Error('too late'));
    await flush();

    expect(world.store.getSnapshot().failed).toBe(false);
    expect(world.store.getSnapshot().connections).toHaveLength(1);
    stop();
  });
});

describe('connect', () => {
  it('is connecting at once, stays so while the list is read again, and is connected, with the outcome, after it', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    const outcome = watch(world.store.connect('acme', 'main'));

    expect(world.starts).toHaveLength(1);
    expect(world.starts[0]).toMatchObject({ plugin: 'acme', key: 'main' });
    expect(connection(world, 'acme', 'main')).toMatchObject({
      state: 'connecting',
      reason: undefined,
    });

    world.starts[0].resolve({ status: 'CONNECTED' });
    await flush();
    // The start ended and the list is being read again: it says connecting still, never what it said before the start, and the outcome waits for the read.
    expect(world.reads).toHaveLength(2);
    expect(stateOf(world, 'acme', 'main')).toBe('connecting');
    expect(outcome.isDone()).toBe(false);

    world.reads[1].resolve({ acme: [record('main', 'Main', 'CONNECTED')] });
    await flush();
    expect(outcome.value()).toEqual({ status: 'connected' });
    expect(stateOf(world, 'acme', 'main')).toBe('connected');
  });

  it.each([
    ['the answer was lost', () => new TypeError('Failed to fetch')],
    ['the host said that it failed, and another start got through', () => wails(TIMED_OUT)],
  ])('is connected where the list read after it says so, though %s', async (_name, refusal) => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject(refusal());
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'CONNECTED')] });
    await flush();

    expect(outcome.value()).toEqual({ status: 'connected' });
  });

  it('stays cancelled for the person who took it back, though the connection is connected by another start', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject(wails(envelope({ code: 'CANCELLED' })));
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'CONNECTED')] });
    await flush();

    expect(outcome.value()).toMatchObject({ status: 'failed', cancelled: true });
  });

  it('keeps the answer of the start while a login is open, though the list says connected', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject(new TypeError('Failed to fetch'));
    await flush();
    world.reads[1].resolve({
      acme: [{ ...record('main', 'Main', 'CONNECTED'), pending: 'login' }],
    });
    await flush();

    expect(outcome.value()).toMatchObject({ status: 'failed' });
  });

  it.each([
    ['during a start', false],
    ['during a start that was taken back', true],
  ])(
    'is connected for all that wait, where a login is started over %s and that answer was lost',
    async (_, takesBack) => {
      const overs: Array<(error: Error) => void> = [];
      const world = build(
        {},
        {
          cancel: async () => undefined,
          startOver: async () =>
            new Promise((_resolve, reject) => {
              overs.push(reject);
            }),
        },
      );
      const open: StateRecord = { ...record('main', 'Main', 'PENDING'), pending: 'login' };
      await loadedWith(world, { acme: [open] });
      const first = watch(world.store.connect('acme', 'main'));
      if (takesBack) {
        void world.store.cancel('acme', 'main');
      }

      const second = watch(world.store.startOver('acme', 'main'));
      expect(overs).toHaveLength(1);

      world.starts[0].reject(new Error('ended for the other'));
      overs[0](new TypeError('Failed to fetch'));
      for (let read = 1; read < 6; read += 1) {
        await flush();
        world.reads[read]?.resolve({ acme: [record('main', 'Main', 'CONNECTED')] });
      }

      await flush();

      expect([first.value(), second.value()]).toEqual([
        { status: 'connected' },
        { status: 'connected' },
      ]);
    },
  );

  /** A start whose answer was lost, and the reads that follow it: each answer is one read's, `undefined` one that fails. The window reads again when the test runs its timer. */
  async function lost(
    reads: Array<Answer | undefined>,
    before: () => Promise<void> = async () => undefined,
  ) {
    const world = build({}, { cancel: async () => undefined });
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });
    world.store.attach();
    await flush();
    world.reads[world.reads.length - 1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();

    const outcome = watch(world.store.connect('acme', 'main'));
    await before();
    world.starts[0].reject(new TypeError('Failed to fetch'));
    for (const answer of reads) {
      await flush();
      const read = world.reads[world.reads.length - 1];
      if (answer === undefined) {
        read.reject(new Error('the host is not there'));
      } else {
        read.resolve(answer);
      }

      await flush();
      expect(outcome.isDone()).toBe(answer === reads[reads.length - 1]);
      if (!outcome.isDone()) {
        expect(stateOf(world, 'acme', 'main')).toBe('connecting');
        world.timers
          .filter((timer) => !timer.isCancelled)
          .at(-1)
          ?.run();
      }
    }

    return outcome.value();
  }

  const pending: Answer = { acme: [record('main', 'Main', 'PENDING')] };
  const connected: Answer = { acme: [record('main', 'Main', 'CONNECTED')] };

  it('waits for the list to say how a start ended whose answer was lost while the host was still at it', async () => {
    expect(await lost([pending, pending, connected])).toEqual({ status: 'connected' });
  });

  it('waits for a read that lands where the answer was lost and the reads fail too', async () => {
    expect(await lost([undefined, undefined, connected])).toEqual({ status: 'connected' });
  });

  it('says the failure that the list says of a start whose answer was lost', async () => {
    expect(
      await lost([pending, { acme: [record('main', 'Main', 'FAILED', UNAUTHORIZED)] }]),
    ).toMatchObject({
      status: 'failed',
      state: 'unauthorized',
      reason: 'The connection needs you to sign in.',
    });
  });

  it('waits while the host is reading the plugin’s first list, which has no row of the connection to say anything by', async () => {
    let atIt: readonly string[] = [];
    const world = build({}, { reading: async () => atIt });
    world.store.attach();
    await flush();
    world.reads[world.reads.length - 1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();

    const outcome = watch(world.store.connect('acme', 'main'));
    atIt = ['acme'];
    world.starts[0].reject(new TypeError('Failed to fetch'));
    await flush();
    world.reads[world.reads.length - 1].resolve({});
    await flush();
    expect(outcome.isDone()).toBe(false);

    atIt = [];
    world.timers
      .filter((timer) => !timer.isCancelled)
      .at(-1)
      ?.run();
    await flush();
    world.reads[world.reads.length - 1].resolve(connected);
    await flush();
    expect(outcome.value()).toEqual({ status: 'connected' });
  });

  it('waits for the list where the answer was lost of the start that followed a sign-in', async () => {
    const world = build({}, { signIn: async () => ({ status: 'signed-in' }) });
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });
    world.store.attach();
    await flush();
    world.reads[world.reads.length - 1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject(wails(UNAUTHORIZED));
    await flush();
    world.starts[1].reject(new TypeError('Failed to fetch'));
    await flush();
    world.reads[world.reads.length - 1].resolve(pending);
    await flush();
    expect(outcome.isDone()).toBe(false);

    world.timers
      .filter((timer) => !timer.isCancelled)
      .at(-1)
      ?.run();
    await flush();
    world.reads[world.reads.length - 1].resolve(connected);
    await flush();
    expect(outcome.value()).toEqual({ status: 'connected' });
  });

  it('reads nothing more once the window that waits for the list has gone', async () => {
    const world = build();
    const detach = world.store.attach();
    await flush();
    world.reads[0].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject(new TypeError('Failed to fetch'));
    await flush();
    world.reads[1].resolve(pending);
    await flush();
    expect(outcome.isDone()).toBe(false);

    detach();
    await flush();

    expect(outcome.isDone()).toBe(true);
    expect(world.timers.filter((timer) => !timer.isCancelled)).toEqual([]);
    expect(world.reads).toHaveLength(2);
  });

  it('does not take a list that was asked before a start whose answer was lost as word of it', async () => {
    const world = build();
    world.store.attach();
    await flush();
    const before: Answer = { acme: [record('main', 'Main', 'DISCONNECTED')] };
    world.reads[0].resolve(before);
    await flush();
    void world.store.refresh();

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject(new TypeError('Failed to fetch'));
    await flush();
    world.reads[1].resolve(before);
    await flush();
    world.reads[2].reject(new Error('the host is not there'));
    await flush();
    expect(outcome.isDone()).toBe(false);

    world.timers
      .filter((timer) => !timer.isCancelled)
      .at(-1)
      ?.run();
    await flush();
    world.reads[3].resolve(connected);
    await flush();
    expect(outcome.value()).toEqual({ status: 'connected' });
  });

  it('does not tell the failure of a list that was asked before a start as how the start ended', async () => {
    const world = build();
    const before: Answer = { acme: [record('main', 'Main', 'FAILED', UNAUTHORIZED)] };
    await loadedWith(world, before);
    void world.store.refresh();

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].resolve({ status: 'CONNECTED' });
    await flush();
    world.reads[1].resolve(before);
    await flush();
    world.reads[2].reject(new Error('the host is not there'));
    await flush();
    expect(outcome.value()).toEqual({ status: 'connected' });
  });

  /** A list whose row says only that the plugin did not say the state in time. */
  const silent = (): Answer => ({
    acme: [{ ...record('main', 'Main', 'FAILED', NOT_RESPONDING), unanswered: true }],
  });

  it('is connected where a start whose answer was lost stands beside a row that only says its plugin was silent', async () => {
    expect(await lost([silent()])).toEqual({ status: 'connected' });
  });

  it.each([
    [
      'says nothing of a cancel whose own answer was lost',
      new TypeError('Failed to fetch'),
      undefined,
    ],
    [
      'says of a cancel that the host refused',
      wails(envelope({ code: 'DECLINED' })),
      'Not cancelled',
    ],
  ])('%s', async (_, answer, reason) => {
    const world = build({}, { cancel: async () => Promise.reject(answer) });
    world.store.attach();
    await flush();
    world.reads[0].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();

    const outcome = watch(world.store.connect('acme', 'main'));
    void world.store.cancel('acme', 'main');
    await flush();
    world.reads[1].resolve(pending);
    await flush();
    expect(connection(world, 'acme', 'main')).toMatchObject({ state: 'connecting', reason });

    // The start's own answer is lost too: only a cancel that the host may have taken makes it a cancelled one.
    world.starts[0].reject(new TypeError('Failed to fetch'));
    await flush();
    world.reads[2].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();
    expect(outcome.value()).toMatchObject({ status: 'failed' });
    expect('cancelled' in (outcome.value() ?? {})).toBe(reason === undefined);
  });

  it.each([
    ['', (): Answer => ({ acme: [record('main', 'Main', 'DISCONNECTED')] })],
    [', beside a row that only says its plugin was silent', silent],
  ])(
    'stays cancelled where a person took back a start whose answer was lost%s',
    async (_, after) => {
      const world = build({}, { cancel: async () => undefined });
      await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });
      world.store.attach();
      await flush();
      world.reads[world.reads.length - 1].resolve({
        acme: [record('main', 'Main', 'DISCONNECTED')],
      });
      await flush();

      const outcome = watch(world.store.connect('acme', 'main'));
      void world.store.cancel('acme', 'main');
      world.starts[0].reject(new TypeError('Failed to fetch'));
      for (let turn = 0; turn < 4 && !outcome.isDone(); turn += 1) {
        await flush();
        world.reads[world.reads.length - 1].resolve(after());
      }

      await flush();
      expect(outcome.value()).toMatchObject({ status: 'failed', cancelled: true });
    },
  );

  it('says that a start connected where the read after it fails, whatever the row said before', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'FAILED', UNAUTHORIZED)] });

    const outcome = watch(world.store.connect('acme', 'main'));
    await flush();

    world.starts[0].resolve({ status: 'CONNECTED' });
    await flush();
    world.reads[1].reject(new Error('Connection configuration is changing.'));
    await flush();

    expect(outcome.value()).toEqual({ status: 'connected' });
  });

  it('reads the list again after the start ended even when a read that began before it is in flight: that one may not have seen the connection come up', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });
    void world.store.refresh();
    expect(world.reads).toHaveLength(2);

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].resolve({ status: 'CONNECTED' });
    await flush();
    expect(world.reads).toHaveLength(3);

    world.reads[1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();
    expect(outcome.isDone()).toBe(false);
    world.reads[2].resolve({ acme: [record('main', 'Main', 'CONNECTED')] });
    await flush();

    expect(outcome.value()).toEqual({ status: 'connected' });
    expect(stateOf(world, 'acme', 'main')).toBe('connected');
  });

  it('does not start a connection that is listed and connected: it is connected, with no call, no read and nothing to tell', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'CONNECTED')] });
    const before = world.store.getSnapshot();
    const listener = vi.fn();
    world.store.subscribe(listener);

    await expect(world.store.connect('acme', 'main')).resolves.toEqual({ status: 'connected' });

    expect(world.starts).toHaveLength(0);
    expect(world.reads).toHaveLength(1);
    expect(world.store.getSnapshot()).toBe(before);
    expect(listener).not.toHaveBeenCalled();
  });

  it.each(['PENDING', 'DISCONNECTED', 'UNKNOWN', 'FAILED'])(
    'starts a connection that is listed as %s',
    async (readiness) => {
      const world = build();
      await loadedWith(world, { acme: [record('main', 'Main', readiness)] });

      void world.store.connect('acme', 'main');

      expect(world.starts).toHaveLength(1);
    },
  );

  it('still starts a connection the list does not hold: the host decides, and there is nothing to mark', async () => {
    const world = build();
    const listener = vi.fn();
    world.store.subscribe(listener);

    const outcome = watch(world.store.connect('acme', 'ghost'));

    expect(world.starts).toHaveLength(1);
    expect(world.starts[0]).toMatchObject({ plugin: 'acme', key: 'ghost' });
    expect(world.store.getSnapshot()).toEqual({
      loaded: false,
      read: new Set(),
      failed: false,
      connections: [],
    });
    expect(listener).not.toHaveBeenCalled();

    world.starts[0].resolve({ status: 'CONNECTED' });
    await flush();
    world.reads[0].resolve({ acme: [record('ghost', 'Ghost', 'CONNECTED')] });
    await flush();
    expect(outcome.value()).toEqual({ status: 'connected' });
    expect(stateOf(world, 'acme', 'ghost')).toBe('connected');
  });

  it('shares one start between the calls for one connection that overlap, before the start ended and while the list is read after it, and not with another connection', async () => {
    const world = build();
    await loadedWith(world, {
      acme: [record('main', 'Main', 'DISCONNECTED'), record('spare', 'Spare', 'DISCONNECTED')],
      west: [record('main', 'Main', 'DISCONNECTED')],
    });

    const first = watch(world.store.connect('acme', 'main'));
    const second = watch(world.store.connect('acme', 'main'));
    const spare = watch(world.store.connect('acme', 'spare'));
    const other = watch(world.store.connect('west', 'main'));
    expect(world.starts.map((start) => `${start.plugin}/${start.key}`)).toEqual([
      'acme/main',
      'acme/spare',
      'west/main',
    ]);

    world.starts[0].resolve({ status: 'CONNECTED' });
    await flush();
    const third = watch(world.store.connect('acme', 'main'));
    expect(world.starts).toHaveLength(3);

    world.reads[1].resolve({
      acme: [record('main', 'Main', 'CONNECTED'), record('spare', 'Spare', 'DISCONNECTED')],
      west: [record('main', 'Main', 'DISCONNECTED')],
    });
    await flush();

    expect([first.value(), second.value(), third.value()]).toEqual([
      { status: 'connected' },
      { status: 'connected' },
      { status: 'connected' },
    ]);
    expect(spare.isDone()).toBe(false);
    expect(other.isDone()).toBe(false);
    expect(stateOf(world, 'acme', 'main')).toBe('connected');
    expect(stateOf(world, 'acme', 'spare')).toBe('connecting');
    expect(stateOf(world, 'west', 'main')).toBe('connecting');
  });

  describe('that fails', () => {
    type Watched = {
      readonly isDone: () => boolean;
      readonly value: () => ConnectOutcome | undefined;
    };

    function rejecting(error: Error): (start: Start) => void {
      return (start) => {
        start.reject(error);
      };
    }

    function answering(status: StartStatus): (start: Start) => void {
      return (start) => {
        start.resolve(status);
      };
    }

    const FAILURES: Array<
      [name: string, fail: (start: Start) => void, state: ConnectionState, reason: string]
    > = [
      [
        'a sign-in is needed',
        rejecting(wails(UNAUTHORIZED)),
        'unauthorized',
        'The connection needs you to sign in.',
      ],
      ['access is denied', rejecting(wails(FORBIDDEN)), 'forbidden', 'The role may not connect.'],
      [
        'the server does not answer',
        rejecting(wails(NOT_RESPONDING)),
        'unreachable',
        'The server refused the connection.',
      ],
      [
        'the host says it did not start',
        rejecting(wails(BROKEN)),
        'failed',
        'The plugin could not open it.',
      ],
      [
        'the host answers UNAUTHORIZED',
        answering({ status: 'UNAUTHORIZED', error: 'The token has expired.' }),
        'unauthorized',
        'The token has expired.',
      ],
      [
        'the host answers FORBIDDEN',
        answering({ status: 'FORBIDDEN' }),
        'forbidden',
        'You do not have access to this connection.',
      ],
      [
        'the host answers FAILED',
        answering({ status: 'FAILED', details: 'The server is starting.' }),
        'failed',
        'The server is starting.',
      ],
      [
        'the host answers PENDING, which is no connection',
        answering({ status: 'PENDING' }),
        'failed',
        'The connection did not start.',
      ],
    ];

    async function failed(
      fail: (start: Start) => void,
    ): Promise<{ world: World; outcome: Watched }> {
      const world = build();
      await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });
      const outcome = watch(world.store.connect('acme', 'main'));
      fail(world.starts[0]);
      await flush();
      return { world, outcome };
    }

    it.each(FAILURES)(
      'when %s: is connecting until the list was read again, and answers its caller then with what the start came to',
      async (_name, fail, state, reason) => {
        const { world, outcome } = await failed(fail);

        // The start ended and the list is being read again. The window says nothing of its own about why it failed: the connection is connecting still, and the answer waits for the read.
        expect(connection(world, 'acme', 'main')).toMatchObject({
          state: 'connecting',
          reason: undefined,
        });
        expect(outcome.isDone()).toBe(false);

        world.reads[1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
        await flush();

        // The caller is answered from the start itself (its rejection, or the status it answered), whatever the list says: nothing of it is stored.
        expect(outcome.value()).toEqual({ status: 'failed', state, reason });
      },
    );

    it("shows no text the plugin wrote when what the host threw is not its envelope: the answer is failed, with the runtime's own sentence, and the store holds none of it", async () => {
      const { world, outcome } = await failed((start) => {
        start.reject(new Error('boom: token=abc123'));
      });
      world.reads[1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
      await flush();

      expect(outcome.value()).toMatchObject({ status: 'failed', state: 'failed' });
      expect(JSON.stringify(outcome.value())).not.toMatch(/boom|token|abc123/);
      expect(JSON.stringify(world.store.getSnapshot())).not.toMatch(/boom|token|abc123/);
    });

    it('is a failure, not a rejection, when the host throws instead of rejecting, and when it answers what is not a status', async () => {
      const throwing = build(
        {},
        {
          start: () => {
            throw new Error('no runtime');
          },
        },
      );
      const thrown = watch(throwing.store.connect('acme', 'main'));
      await flush();
      throwing.reads[0].resolve({});
      await flush();
      expect(thrown.value()).toMatchObject({ status: 'failed', state: 'failed' });

      const nothing = build();
      const outcome = watch(nothing.store.connect('acme', 'main'));
      nothing.starts[0].resolve(null as unknown as StartStatus);
      await flush();
      nothing.reads[0].resolve({});
      await flush();
      expect(outcome.value()).toMatchObject({ status: 'failed', state: 'failed' });
    });

    it('is connecting until the read that follows it has ended, also when that read fails: then it is what the last read that worked said, and the caller is answered all the same', async () => {
      const { world, outcome } = await failed((start) => {
        start.reject(wails(UNAUTHORIZED));
      });
      expect(connection(world, 'acme', 'main')).toMatchObject({
        state: 'connecting',
        reason: undefined,
      });

      world.reads[1].reject(new Error('the host is gone'));
      await flush();

      expect(outcome.value()).toEqual({
        status: 'failed',
        state: 'unauthorized',
        reason: 'The connection needs you to sign in.',
      });
      expect(connection(world, 'acme', 'main')).toMatchObject({
        state: 'disconnected',
        reason: undefined,
      });
      expect(world.store.getSnapshot().failed).toBe(true);
    });
  });
});

// The host remembers why a start failed (its list says FAILED with the error, and a `connection/status` event tells every window that something changed): the store keeps nothing of its own, so a connection is what the last list said,
// whichever window made the start, and a list that says something else the next time is believed.
describe('what the host says of a start that failed', () => {
  it.each(HOST_SAYS)(
    'is %s: an event from the host makes the window read a list that says FAILED, with no start made by this window',
    async (_name, error, state, reason) => {
      const world = build({ plugins: () => ['acme'] });
      const stop = world.store.attach();
      world.reads[0].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
      await flush();
      expect(connection(world, 'acme', 'main')).toMatchObject({
        state: 'disconnected',
        reason: undefined,
      });
      const listener = vi.fn();
      world.store.subscribe(listener);

      // A start of another window fails. The event says that something changed, not what: the window reads the list, and the list says it.
      world.emitStatus();
      expect(world.timers).toHaveLength(1);
      world.timers[0].run();
      world.reads[1].resolve({ acme: [record('main', 'Main', 'FAILED', error)] });
      await flush();

      expect(connection(world, 'acme', 'main')).toMatchObject({ state, reason });
      expect(world.starts).toHaveLength(0);
      expect(listener).toHaveBeenCalledTimes(1);
      stop();
    },
  );

  it.each(HOST_SAYS)(
    'is %s: after a start of this window that failed the state is what the list says, whatever the start said, and the caller is told the line the row shows',
    async (_name, error, state, reason) => {
      const world = build();
      await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });
      const outcome = watch(world.store.connect('acme', 'main'));
      world.starts[0].resolve({ status: 'PENDING' });
      await flush();

      world.reads[1].resolve({ acme: [record('main', 'Main', 'FAILED', error)] });
      await flush();

      expect(connection(world, 'acme', 'main')).toMatchObject({ state, reason });
      expect(outcome.value()).toEqual(
        reason === undefined
          ? { status: 'failed', state: 'failed', reason: 'The connection did not start.' }
          : { status: 'failed', state, reason },
      );
    },
  );

  it("stands where the start answered connected and the plugin is silent to the read after it, and not where the failure is the connection's", async () => {
    for (const unanswered of [true, false]) {
      const world = build();
      await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });
      const outcome = watch(world.store.connect('acme', 'main'));
      world.starts[0].resolve({ status: 'CONNECTED' });
      await flush();
      world.reads[1].resolve({
        acme: [{ ...record('main', 'Main', 'FAILED', NOT_RESPONDING), unanswered }],
      });
      await flush();

      // The row says what the host says of it either way.
      expect(connection(world, 'acme', 'main')).toMatchObject({ state: 'unreachable' });
      expect(outcome.value()?.status).toBe(unanswered ? 'connected' : 'failed');
    }
  });

  it('is connected, with no reason, when a later list says CONNECTED', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });
    void world.store.connect('acme', 'main');
    world.starts[0].reject(wails(NOT_RESPONDING));
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'FAILED', NOT_RESPONDING)] });
    await flush();
    expect(connection(world, 'acme', 'main')).toMatchObject({
      state: 'unreachable',
      reason: 'The server refused the connection.',
    });

    await loadedWith(world, { acme: [record('main', 'Main', 'CONNECTED')] });

    expect(connection(world, 'acme', 'main')).toMatchObject({
      state: 'connected',
      reason: undefined,
    });
  });

  it("keeps the host's code of a failure on the connection, leaves the snapshot alone for the same code again, and follows a change of the code", async () => {
    const world = build();
    const audience = envelope({
      type: 'omniview:credential/store-unavailable',
      status: 424,
      code: 'CREDENTIAL_AUDIENCE_MISMATCH',
      detail:
        'The credential that was issued for this connection is not valid for the server that the connection points at, so it was not sent. '.repeat(
          2,
        ),
    });
    await loadedWith(world, { acme: [record('main', 'Main', 'FAILED', audience)] });
    expect(connection(world, 'acme', 'main')).toMatchObject({
      state: 'failed',
      reason: 'Its credential is not valid for this server.',
      code: 'CREDENTIAL_AUDIENCE_MISMATCH',
    });
    const before = world.store.getSnapshot();
    await loadedWith(world, { acme: [record('main', 'Main', 'FAILED', audience)] });
    expect(world.store.getSnapshot()).toBe(before);
    await loadedWith(world, {
      acme: [record('main', 'Main', 'FAILED', { ...audience, code: 'CREDENTIAL_TARGET_MISMATCH' })],
    });
    expect(connection(world, 'acme', 'main')?.code).toBe('CREDENTIAL_TARGET_MISMATCH');
    await loadedWith(world, { acme: [record('main', 'Main', 'CONNECTED')] });
    expect(connection(world, 'acme', 'main')).not.toHaveProperty('code');
  });

  it('remembers nothing between reads: a list that says DISCONNECTED after a start that failed is disconnected, and the same list read again changes nothing', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });
    void world.store.connect('acme', 'main');
    world.starts[0].reject(wails(UNAUTHORIZED));
    await flush();

    world.reads[1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();
    expect(connection(world, 'acme', 'main')).toMatchObject({
      state: 'disconnected',
      reason: undefined,
    });

    const before = world.store.getSnapshot();
    const listener = vi.fn();
    world.store.subscribe(listener);
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    expect(world.store.getSnapshot()).toBe(before);
    expect(listener).not.toHaveBeenCalled();
  });

  it('tells a new connection from one of its name that is gone and still named by something open, until nothing names it', async () => {
    let named = [{ plugin: 'acme', key: 'old', name: 'prod' }];
    const world = build({ named: () => named });
    const said = () =>
      [...world.store.getSnapshot().connections, ...(world.store.getSnapshot().gone ?? [])].map(
        (one) => [one.key, labelOf(one)],
      );
    await loadedWith(world, { acme: [record('old', 'prod')] });
    expect(said()).toEqual([['old', 'prod']]);
    await loadedWith(world, { acme: [record('new', 'prod')] });
    const both = said();
    expect(both.map(([key]) => key)).toEqual(['new', 'old']);
    expect(both.every(([, label]) => /^prod \([0-9a-f]{4}\)$/.test(label))).toBe(true);

    // What is open says the label now, and that is no other name.
    named = [{ plugin: 'acme', key: 'old', name: both[1][1] }];
    world.store.relabel();
    expect(said()).toEqual(both);
    named = [];
    world.store.relabel();
    expect(said()).toEqual([['new', 'prod']]);
  });

  it('forgets a connection that neither the list nor anything open names', async () => {
    let named = [{ plugin: 'acme', key: 'old', name: 'prod' }];
    const world = build({ named: () => named });
    await loadedWith(world, { acme: [record('old', 'prod')] });
    await loadedWith(world, { acme: [] });
    expect(world.store.getSnapshot().gone?.map((one) => one.name)).toEqual(['prod']);

    named = [];
    world.store.relabel();
    named = [{ plugin: 'acme', key: 'old', name: 'as saved' }];
    world.store.relabel();
    // `relabel` reads what is open only where something was gone; the next read of the list does.
    await loadedWith(world, { acme: [] });
    expect(world.store.getSnapshot().gone?.map((one) => one.name)).toEqual(['as saved']);
  });

  it('lists what the host knows of a plugin whose list it could not read, and does not say that list is read', async () => {
    const world = build();
    await loadedWith(world, { acme: [{ ...record('live', 'live'), listUnread: true }], bare: [] });

    expect(world.store.getSnapshot().connections.map((row) => row.key)).toEqual(['live']);
    expect(world.store.getSnapshot().read).toEqual(new Set(['bare']));
    // The only one that is known is not the only one there is: a route that names none is not read in it.
    expect(choiceOfList(world.store.getSnapshot(), 'acme')).toEqual({
      state: 'unread',
      keys: ['live'],
    });
    expect(
      resolveConnection(
        { plugin: 'acme', contribution: 'items', params: { connection: 'gone' } },
        undefined,
        world.store.getSnapshot(),
      ),
    ).toEqual({ kind: 'reading', key: 'gone' });
  });

  it('follows the host both ways, read after read: FAILED, DISCONNECTED, FAILED again, each as that list says it, and the same list twice says the same twice', async () => {
    const world = build();
    const says = async (readiness: string, error?: AppError) => {
      await loadedWith(world, { acme: [record('main', 'Main', readiness, error)] });
      return connection(world, 'acme', 'main');
    };

    expect(await says('FAILED', FORBIDDEN)).toMatchObject({
      state: 'forbidden',
      reason: 'The role may not connect.',
    });
    const first = world.store.getSnapshot();
    expect(await says('FAILED', FORBIDDEN)).toMatchObject({
      state: 'forbidden',
      reason: 'The role may not connect.',
    });
    expect(world.store.getSnapshot()).toBe(first);
    expect(await says('DISCONNECTED')).toMatchObject({ state: 'disconnected', reason: undefined });
    expect(await says('FAILED', NOT_RESPONDING)).toMatchObject({
      state: 'unreachable',
      reason: 'The server refused the connection.',
    });
  });

  it('is connecting at once, with no reason, when a connection the list says FAILED is started again, and is what the list says when that start ended', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'FAILED', UNAUTHORIZED)] });
    expect(stateOf(world, 'acme', 'main')).toBe('unauthorized');

    const outcome = watch(world.store.connect('acme', 'main'));
    expect(connection(world, 'acme', 'main')).toMatchObject({
      state: 'connecting',
      reason: undefined,
    });

    world.starts[0].reject(wails(FORBIDDEN));
    await flush();
    expect(connection(world, 'acme', 'main')).toMatchObject({
      state: 'connecting',
      reason: undefined,
    });
    world.reads[1].resolve({ acme: [record('main', 'Main', 'FAILED', FORBIDDEN)] });
    await flush();

    expect(outcome.value()).toEqual({
      status: 'failed',
      state: 'forbidden',
      reason: 'The role may not connect.',
    });
    expect(connection(world, 'acme', 'main')).toMatchObject({
      state: 'forbidden',
      reason: 'The role may not connect.',
    });
  });
});

describe('attach', () => {
  it('reads once and follows the status event and the sync of each plugin that is listed', () => {
    const world = build({ plugins: () => ['west', 'acme'] });

    const stop = world.store.attach();

    expect(world.reads).toHaveLength(1);
    expect(world.timers).toHaveLength(0);
    expect(world.following()).toEqual({ status: 1, sync: ['acme', 'west'] });
    stop();
  });

  it('follows the status event alone when no plugins are listed', () => {
    const world = build();

    const stop = world.store.attach();

    expect(world.following()).toEqual({ status: 1, sync: [] });
    stop();
  });

  it('asks for one read, 100 ms after the first event of a burst, whatever the events are and however many; a later event asks again', async () => {
    const world = build({ plugins: () => ['acme', 'west'] });
    const stop = world.store.attach();
    world.reads[0].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();

    world.emitStatus();
    world.emitSync('acme');
    world.emitSync('west');
    world.emitStatus();

    expect(world.timers).toHaveLength(1);
    expect(world.timers[0].ms).toBe(100);
    expect(world.reads).toHaveLength(1);

    world.timers[0].run();
    expect(world.reads).toHaveLength(2);
    world.reads[1].resolve({ acme: [record('main', 'Main', 'CONNECTED')] });
    await flush();
    expect(stateOf(world, 'acme', 'main')).toBe('connected');

    world.emitSync('west');
    expect(world.timers).toHaveLength(2);
    world.timers[1].run();
    expect(world.reads).toHaveLength(3);
    stop();
  });

  it('waits the 100 ms on the real clock by default', async () => {
    vi.useFakeTimers();
    const fake = fakeApi();
    const store = createConnectionsStore(fake.api);
    const stop = store.attach();
    fake.reads[0].resolve({});
    await vi.advanceTimersByTimeAsync(0);

    fake.emitStatus();
    fake.emitStatus();
    await vi.advanceTimersByTimeAsync(99);
    expect(fake.reads).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(fake.reads).toHaveLength(2);

    fake.emitStatus();
    stop();
    await vi.advanceTimersByTimeAsync(1000);
    expect(fake.reads).toHaveLength(2);
  });

  it('follows the plugins that are listed after each read: the one that came is followed once and the list is read once more for it (what it told before is lost), the ones that left are not', async () => {
    let plugins = ['acme'];
    const world = build({ plugins: () => plugins });
    const stop = world.store.attach();
    expect(world.following().sync).toEqual(['acme']);

    plugins = ['acme', 'west'];
    world.reads[0].resolve({});
    await flush();
    expect(world.following().sync).toEqual(['acme', 'west']);
    expect(world.timers).toHaveLength(1);
    world.timers[0].run();
    expect(world.reads).toHaveLength(2);

    plugins = ['west'];
    world.reads[1].resolve({});
    await flush();
    expect(world.following().sync).toEqual(['west']);
    expect(world.timers).toHaveLength(1);
    stop();
  });

  it('follows a plugin as soon as the window says the plugins changed, not at the next read, and reads the list once more for it; undone with the store', async () => {
    let plugins: string[] = [];
    let told: (() => void) | undefined;
    const world = build({
      plugins: () => plugins,
      onPlugins: (listener) => {
        told = listener;
        return () => {
          told = undefined;
        };
      },
    });
    const stop = world.store.attach();
    world.reads[0].resolve({});
    await flush();
    expect(world.following().sync).toEqual([]);
    expect(world.timers).toHaveLength(0);

    plugins = ['acme'];
    told?.();
    expect(world.following().sync).toEqual(['acme']);
    expect(world.timers).toHaveLength(1);
    expect(world.timers[0].ms).toBe(100);
    world.timers[0].run();
    expect(world.reads).toHaveLength(2);

    told?.();
    expect(world.timers).toHaveLength(1);

    stop();
    expect(told).toBeUndefined();
    expect(world.following()).toEqual({ status: 0, sync: [] });
  });

  it('leaves nothing followed and nothing scheduled once undone, and a read that was in flight changes nothing and follows nothing', async () => {
    const world = build({ plugins: () => ['acme'] });
    const stop = world.store.attach();
    world.emitStatus();
    const before = world.store.getSnapshot();
    const listener = vi.fn();
    world.store.subscribe(listener);

    stop();

    expect(world.following()).toEqual({ status: 0, sync: [] });
    expect(world.timers[0].isCancelled).toBe(true);

    world.reads[0].resolve({ acme: [record('main', 'Main')] });
    await flush();
    expect(world.store.getSnapshot()).toBe(before);
    expect(world.store.getSnapshot().loaded).toBe(false);
    expect(listener).not.toHaveBeenCalled();
    expect(world.following()).toEqual({ status: 0, sync: [] });

    // An event that still arrives, and a scheduler that could not cancel, ask for nothing.
    world.everyStatusListener[0]();
    world.timers[0].run();
    expect(world.timers).toHaveLength(1);
    expect(world.reads).toHaveLength(1);
  });

  it('keeps one set of events until both of two attachments are undone, and undoing one twice undoes it once', () => {
    const world = build({ plugins: () => ['acme'] });

    const first = world.store.attach();
    const second = world.store.attach();
    expect(world.reads).toHaveLength(1);
    expect(world.following()).toEqual({ status: 1, sync: ['acme'] });

    first();
    first();
    expect(world.following()).toEqual({ status: 1, sync: ['acme'] });

    second();
    expect(world.following()).toEqual({ status: 0, sync: [] });
  });

  it('reads again when it is attached again after being undone, and takes that read and not the one that was in flight', async () => {
    const world = build();
    world.store.attach()();

    const stop = world.store.attach();
    expect(world.reads).toHaveLength(2);

    world.reads[1].resolve({ acme: [record('main', 'Main')] });
    await flush();
    world.reads[0].resolve({ acme: [record('main', 'Old'), record('spare', 'Old')] });
    await flush();

    expect(world.store.getSnapshot().connections.map((entry) => entry.name)).toEqual(['Main']);
    stop();
  });

  it('is attached to nothing when the events cannot be followed: the next attach starts from the beginning', () => {
    let isBroken = true;
    const world = build(
      {},
      {
        onStatus: (listener) => {
          if (isBroken) {
            throw new Error('no runtime');
          }

          return fakeApi().api.onStatus(listener);
        },
      },
    );

    expect(() => world.store.attach()).toThrow('no runtime');
    expect(world.reads).toHaveLength(0);

    isBroken = false;
    const stop = world.store.attach();
    expect(world.reads).toHaveLength(1);
    stop();
  });

  it('does not let a list of plugins that throws stop the read', async () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const world = build({
      plugins: () => {
        throw new Error('no plugins yet');
      },
    });

    const stop = world.store.attach();
    world.reads[0].resolve({ acme: [record('main', 'Main')] });
    await flush();

    expect(world.store.getSnapshot().loaded).toBe(true);
    expect(logged).toHaveBeenCalled();
    stop();
  });
});

describe('labels', () => {
  it('carries the labels that are text, none for a backend that put none, and keeps the connection the same object while a read says the same labels again, in a new object and in another order', async () => {
    const world = build();
    const labelled = (labels: unknown): StateRecord => ({
      connection: { id: 'main', name: 'Main', labels },
      readiness: 'CONNECTED',
    });
    const others = [
      record('plain', 'Plain'),
      { connection: { id: 'none', name: 'None', labels: null }, readiness: 'CONNECTED' },
    ];
    await loadedWith(world, {
      acme: [labelled({ env: 'prod', team: 'core', replicas: 3 }), ...others],
    });
    const first = connection(world, 'acme', 'main');

    expect(first?.labels).toEqual({ env: 'prod', team: 'core' });
    expect(connection(world, 'acme', 'plain')?.labels).toBeUndefined();
    expect(connection(world, 'acme', 'none')?.labels).toBeUndefined();

    await loadedWith(world, { acme: [labelled({ team: 'core', env: 'prod' }), ...others] });
    expect(connection(world, 'acme', 'main')).toBe(first);

    await loadedWith(world, { acme: [labelled({ env: 'dev', team: 'core' }), ...others] });
    expect(connection(world, 'acme', 'main')).not.toBe(first);
    expect(connection(world, 'acme', 'main')?.labels).toEqual({ env: 'dev', team: 'core' });
  });
});

describe('source names', () => {
  it('carries the name the source gave a connection a person named, cut as a name is, and none for one nobody named: the connection is the same object while the host says the same and another when it stops', async () => {
    const world = build();
    const named = (sourceName?: string): StateRecord => ({
      connection: { id: 'main', name: 'North prod' },
      readiness: 'CONNECTED',
      ...(sourceName === undefined ? {} : { sourceName }),
    });
    const huge: StateRecord = {
      connection: { id: 'huge', name: 'Huge' },
      sourceName: 'n'.repeat(1_000_000),
      readiness: 'CONNECTED',
    };
    await loadedWith(world, { acme: [named('  kind-dev '), record('plain', 'Plain'), huge] });
    const first = connection(world, 'acme', 'main');

    expect([
      first?.sourceName,
      connection(world, 'acme', 'plain')?.sourceName,
      connection(world, 'acme', 'huge')?.sourceName,
    ]).toEqual(['kind-dev', undefined, `${'n'.repeat(NAME_MAX - 1)}…`]);
    await loadedWith(world, { acme: [named('kind-dev'), record('plain', 'Plain'), huge] });
    expect(connection(world, 'acme', 'main')).toBe(first);
    await loadedWith(world, { acme: [named('kind-dev-2'), record('plain', 'Plain'), huge] });
    expect(connection(world, 'acme', 'main')?.sourceName).toBe('kind-dev-2');
    await loadedWith(world, { acme: [named(), record('plain', 'Plain'), huge] });
    expect(connection(world, 'acme', 'main')?.sourceName).toBeUndefined();
  });
});

/** What a hold lets go of: the test takes it for granted that the connection was held. */
const releaseOf = async (held: Hold): Promise<void> => {
  if (!held.ok) {
    throw new Error(held.reason);
  }

  return held.release();
};

describe('hold', () => {
  it('marks the connection busy and refuses every other verb on it, a start included, until it is released: the list is read again first, and the mark goes after the read has landed', async () => {
    const world = build();
    await loadedWith(world, {
      acme: [record('main', 'Main'), record('spare', 'Spare', 'DISCONNECTED')],
    });

    const held = world.store.hold('acme', 'main', 'disconnecting');

    expect(held.ok).toBe(true);
    expect(connection(world, 'acme', 'main')).toMatchObject({
      state: 'connected',
      busy: 'disconnecting',
    });
    expect(connection(world, 'acme', 'spare')?.busy).toBeUndefined();
    const refusal = 'Main is disconnecting. Try again when it has finished.';
    expect(world.store.hold('acme', 'main', 'checking')).toEqual({ ok: false, reason: refusal });
    await expect(world.store.connect('acme', 'main')).resolves.toEqual({
      status: 'failed',
      state: 'failed',
      reason: refusal,
    });
    expect(world.starts).toHaveLength(0);

    const released = watch(releaseOf(held));
    expect(world.reads).toHaveLength(2);
    expect(connection(world, 'acme', 'main')?.busy).toBe('disconnecting');
    world.reads[1].resolve({
      acme: [record('main', 'Main', 'DISCONNECTED'), record('spare', 'Spare', 'DISCONNECTED')],
    });
    await flush();

    expect(released.isDone()).toBe(true);
    expect(connection(world, 'acme', 'main')?.state).toBe('disconnected');
    expect(connection(world, 'acme', 'main')?.busy).toBeUndefined();
    expect(world.store.hold('acme', 'main', 'removing').ok).toBe(true);
  });

  it("does not hold what is not listed, nor a connection that is connecting, whether this window started it or the host says so: the host's stop would wait behind the start", async () => {
    const world = build();
    await loadedWith(world, {
      acme: [record('main', 'Main', 'DISCONNECTED'), record('other', 'Other', 'PENDING')],
    });

    expect(world.store.hold('acme', 'gone', 'removing')).toEqual({
      ok: false,
      reason: 'This connection is not in the list any more.',
    });
    expect(world.store.hold('acme', 'other', 'disconnecting')).toEqual({
      ok: false,
      reason: 'Other is connecting. Try again when it has finished.',
    });

    void world.store.connect('acme', 'main');

    expect(world.store.hold('acme', 'main', 'disconnecting')).toEqual({
      ok: false,
      reason: 'Main is connecting. Try again when it has finished.',
    });
  });
});

describe('reload', () => {
  it("asks the plugin's backend to load its connections and reads the list only after it has answered, and calls that overlap share one load", async () => {
    const loads: Array<{ readonly plugin: string; readonly resolve: (value: unknown) => void }> =
      [];
    const world = build(
      {},
      {
        load: async (plugin) => {
          const load = deferred<unknown>();
          loads.push({ plugin, resolve: load.resolve });
          return load.promise;
        },
      },
    );
    await loadedWith(world, { acme: [record('main', 'Main')] });

    const first = watch(world.store.reload('acme'));
    const second = world.store.reload('acme');

    expect(loads.map((load) => load.plugin)).toEqual(['acme']);
    expect(world.reads).toHaveLength(1);
    loads[0].resolve(undefined);
    await flush();
    expect(world.reads).toHaveLength(2);
    world.reads[1].resolve({ acme: [record('main', 'Main'), record('new', 'New')] });
    await second;

    expect(first.isDone()).toBe(true);
    expect(keys(world)).toEqual(['acme/main', 'acme/new']);
  });

  it("says the connections could not be read when the load failed, since the host clears the plugin's list for it, until a read lands that no failed load came before", async () => {
    const world = build(
      {},
      {
        load: async () => {
          throw new Error('the plugin could not read its connections');
        },
      },
    );
    await loadedWith(world, { acme: [record('main', 'Main')] });

    const done = world.store.reload('acme');
    await flush();
    world.reads[1].resolve({});
    await done;

    expect(world.store.getSnapshot()).toMatchObject({
      loaded: true,
      failed: true,
      connections: [],
    });

    await loadedWith(world, { acme: [record('main', 'Main')] });
    expect(world.store.getSnapshot()).toMatchObject({
      failed: false,
      connections: [{ key: 'main' }],
    });
  });
});

describe('a loss of health the host found', () => {
  it('lists a started connection the host says is not answering as not responding, by name and since when it was found, and as connected again when the host says so', async () => {
    const world = build();
    const found = '2026-12-07T14:32:10Z';
    await loadedWith(world, {
      acme: [{ ...record('main', 'Main', 'FAILED', NOT_RESPONDING), readinessSince: found }],
    });

    expect(connection(world, 'acme', 'main')).toMatchObject({
      state: 'unreachable',
      reason: silentSentence(undefined, Date.parse(found), 'The server refused the connection.'),
      since: Date.parse(found),
    });
    expect(connection(world, 'acme', 'main')?.reason).toMatch(
      /^Does not answer since .*\d+:\d\d [AP]M\. The server refused the connection\.$/,
    );

    const again = world.store.refresh();
    world.reads[1].resolve({ acme: [record('main', 'Main')] });
    await again;
    expect(connection(world, 'acme', 'main')).toMatchObject({ state: 'connected' });
    expect(connection(world, 'acme', 'main')).not.toHaveProperty('since');
  });

  it('names the failure of a start, and not the error of a read that was not answered, which is another each time', async () => {
    const world = build();
    const named = envelope({ code: 'FORBIDDEN', status: 403, requestId: 'r-1' });
    await loadedWith(world, {
      acme: [
        record('main', 'Main', 'FAILED', named),
        { ...record('other', 'Other', 'FAILED', named), unanswered: true },
      ],
    });
    expect(connection(world, 'acme', 'main')).toMatchObject({ failure: 'r-1' });
    expect(connection(world, 'acme', 'other')).not.toHaveProperty('failure');

    const before = connection(world, 'acme', 'main');
    const again = world.store.refresh();
    world.reads[1].resolve({
      acme: [
        record('main', 'Main', 'FAILED', { ...named, requestId: 'r-2' }),
        { ...record('other', 'Other', 'FAILED', named), unanswered: true },
      ],
    });
    await again;
    expect(connection(world, 'acme', 'main')).not.toBe(before);
    expect(connection(world, 'acme', 'main')).toMatchObject({ failure: 'r-2' });
  });

  it('says a server that answered with an error as a connection that failed, not as a silent one', async () => {
    const world = build();
    const failing = envelope({
      type: 'omniview:resource/provider',
      title: 'Provider operation failed',
      status: 502,
      detail: 'The provider could not complete the operation.',
      code: 'PROVIDER_ERROR',
    });
    await loadedWith(world, {
      acme: [
        { ...record('main', 'Main', 'FAILED', failing), readinessSince: '2026-12-07T14:32:10Z' },
      ],
    });

    expect(connection(world, 'acme', 'main')).toMatchObject({
      state: 'failed',
      reason: 'No reason was given.',
    });
  });

  it('answers a start that met a connection the host had lost with what the list says of it', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });
    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].resolve({ status: 'FAILED' });
    await flush();

    world.reads[1].resolve({
      acme: [
        {
          ...record('main', 'Main', 'FAILED', NOT_RESPONDING),
          readinessSince: '2026-12-07T14:32:10Z',
        },
      ],
    });
    await flush();

    expect(outcome.value()).toMatchObject({
      status: 'failed',
      state: 'unreachable',
      reason: expect.stringMatching(/^Does not answer since /),
    });
  });

  it('asks nothing of the host on its own: the only reads are the ones events and verbs ask for', async () => {
    const world = build();
    world.store.attach();
    world.reads[0].resolve({ acme: [record('main', 'Main')] });
    await flush();

    expect(world.reads).toHaveLength(1);
    expect(world.timers).toHaveLength(0);
  });
});

describe('a start that no person pressed for', () => {
  /** A host with both starts: the person's (`start`), which ends the hold of a disconnect, and the plain one. */
  const both = () => {
    const signIn = vi.fn(async () => ({ status: 'signed-in' as const }));
    const plain: Array<Deferred<StartStatus>> = [];
    const world = build(
      {},
      {
        signIn,
        startUnasked: async () => {
          const start = deferred<StartStatus>();
          plain.push(start);
          return start.promise;
        },
      },
    );
    return { world, signIn, plain };
  };

  it('is the plain start, which signs nothing in where the login has expired', async () => {
    const { world, signIn, plain } = both();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    const outcome = watch(world.store.startUnasked('acme', 'main'));
    expect(stateOf(world, 'acme', 'main')).toBe('connecting');
    plain[0]?.reject(wails(UNAUTHORIZED));
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();

    expect(signIn).not.toHaveBeenCalled();
    expect(world.starts, "the person's start, which would end a hold, is not asked").toHaveLength(
      0,
    );
    expect(outcome.value()).toMatchObject({ status: 'failed', state: 'unauthorized' });
  });

  it('leaves the failure that the host said on the row, until a person presses', async () => {
    const { world, plain } = both();
    await loadedWith(world, { acme: [record('main', 'Main', 'FAILED', NOT_RESPONDING)] });

    void world.store.startUnasked('acme', 'main');
    expect(plain).toHaveLength(1);
    expect(stateOf(world, 'acme', 'main')).toBe('unreachable');
    void world.store.connect('acme', 'main');
    expect(stateOf(world, 'acme', 'main')).toBe('connecting');
    plain[0]?.reject(wails(NOT_RESPONDING));
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'FAILED', NOT_RESPONDING)] });
    await flush();
    expect(world.starts).toHaveLength(1);
    expect(stateOf(world, 'acme', 'main')).toBe('connecting');
  });

  it('is not started again by a press that waited behind it, where a person cancelled it', async () => {
    const { world, plain } = both();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    void world.store.startUnasked('acme', 'main');
    const pressed = watch(world.store.connect('acme', 'main'));
    plain[0]?.reject({
      type: 'omniview:cancelled',
      title: 'Cancelled',
      status: 499,
      detail: 'The operation was cancelled.',
      code: 'CANCELLED',
    });
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();

    expect(world.starts).toHaveLength(0);
    expect(pressed.value()).toMatchObject({ status: 'failed', cancelled: true });
    expect(stateOf(world, 'acme', 'main')).toBe('disconnected');
  });

  it('is gone on after by the press behind it, where it ended because another window started over', async () => {
    const { world, plain } = both();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    void world.store.startUnasked('acme', 'main');
    void world.store.connect('acme', 'main');
    plain[0]?.reject({
      type: 'omniview:cancelled',
      title: 'Cancelled',
      status: 499,
      detail: 'The operation was cancelled.',
      code: 'CANCELLED',
    });
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'PENDING')] });
    await flush();

    expect(world.starts).toHaveLength(1);
  });

  it('starts nothing on a host that has no plain start', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    await expect(world.store.startUnasked('acme', 'main')).resolves.toMatchObject({
      status: 'failed',
    });
    expect(world.starts).toHaveLength(0);
  });

  it('does not stand in for a press that finds it under way: that one starts after it', async () => {
    const { world, plain } = both();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    void world.store.startUnasked('acme', 'main');
    const pressed = watch(world.store.connect('acme', 'main'));
    expect(world.starts).toHaveLength(0);
    plain[0]?.reject(wails(UNAUTHORIZED));
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();

    expect(world.starts).toHaveLength(1);
    world.starts[0].resolve({ status: 'CONNECTED' });
    await flush();
    world.reads[2].resolve({ acme: [record('main', 'Main', 'CONNECTED')] });
    await flush();
    expect(pressed.value()).toEqual({ status: 'connected' });
  });
});

describe('a start that needs a sign-in', () => {
  it('is signed in by the host and started again, connecting all along, and connected after', async () => {
    const signIn = vi.fn(async () => ({ status: 'signed-in' as const }));
    const world = build({}, { signIn });
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject(wails(UNAUTHORIZED));
    await flush();

    expect(signIn).toHaveBeenCalledWith('acme', 'main');
    expect(world.starts).toHaveLength(2);
    expect(world.starts[1]).toMatchObject({ plugin: 'acme', key: 'main' });
    expect(stateOf(world, 'acme', 'main')).toBe('connecting');

    world.starts[1].resolve({ status: 'CONNECTED' });
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'CONNECTED')] });
    await flush();
    expect(outcome.value()).toEqual({ status: 'connected' });
  });

  it.each([
    [
      'the connection has no sign-in the host can run',
      { status: 'unavailable' as const },
      { reason: 'The connection needs you to sign in.' },
    ],
    [
      'a person cancelled the sign-in',
      { status: 'cancelled' as const },
      { reason: 'The connection needs you to sign in.', cancelled: true },
    ],
    [
      'the person did not approve it',
      { status: 'ended' as const, reason: 'The sign-in was denied.' },
      { reason: 'The sign-in was denied.' },
    ],
  ])('still needs a sign-in, and starts nothing again, when %s', async (_name, result, said) => {
    const world = build({}, { signIn: async () => result });
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject(wails(UNAUTHORIZED));
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();

    expect(world.starts).toHaveLength(1);
    expect(outcome.value()).toEqual({ status: 'failed', state: 'unauthorized', ...said });
  });

  it('stays cancelled where the list says that the start needs the sign-in the person cancelled', async () => {
    const world = build({}, { signIn: async () => ({ status: 'cancelled' as const }) });
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject(wails(UNAUTHORIZED));
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'FAILED', UNAUTHORIZED)] });
    await flush();

    expect(world.starts).toHaveLength(1);
    expect(outcome.value()).toMatchObject({
      status: 'failed',
      state: 'unauthorized',
      cancelled: true,
    });
  });

  it('stays cancelled where the start and the list word the same need of a sign-in differently', async () => {
    const world = build({}, { signIn: async () => ({ status: 'cancelled' as const }) });
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].resolve({ status: 'UNAUTHORIZED', error: 'Certificate Expired' });
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'FAILED', UNAUTHORIZED)] });
    await flush();

    expect(outcome.value()).toMatchObject({
      status: 'failed',
      state: 'unauthorized',
      cancelled: true,
    });
  });

  it('says a new failure where the start after an approved sign-in was cancelled', async () => {
    const world = build({}, { signIn: async () => ({ status: 'signed-in' as const }) });
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject(wails(UNAUTHORIZED));
    await flush();
    world.starts[1].reject({
      type: 'omniview:cancelled',
      title: 'Cancelled',
      status: 499,
      detail: 'The operation was cancelled.',
      code: 'CANCELLED',
    });
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'FAILED', BROKEN)] });
    await flush();

    expect(outcome.value()).toEqual({
      status: 'failed',
      state: expect.any(String),
      reason: 'The plugin could not open it.',
    });
  });

  it('stays cancelled where the list still holds the failure of the attempt before', async () => {
    const world = build();
    const before = record('main', 'Main', 'FAILED', NOT_RESPONDING);
    await loadedWith(world, { acme: [before] });

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject({
      type: 'omniview:cancelled',
      title: 'Cancelled',
      status: 499,
      detail: 'The operation was cancelled.',
      code: 'CANCELLED',
    });
    await flush();
    world.reads[1].resolve({ acme: [before] });
    await flush();

    expect(outcome.value()).toMatchObject({ status: 'failed', cancelled: true });
  });

  it("says the failure where a cancelled start left the row a new one: the plugin's own cancel, or another window that started over and failed", async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'FAILED', NOT_RESPONDING)] });

    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject({
      type: 'omniview:cancelled',
      title: 'Cancelled',
      status: 499,
      detail: 'The operation was cancelled.',
      code: 'CANCELLED',
    });
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'FAILED', BROKEN)] });
    await flush();

    expect(outcome.value()).toEqual({
      status: 'failed',
      state: expect.any(String),
      reason: 'The plugin could not open it.',
    });
  });

  it('is not asked of a host that offers no sign-in', async () => {
    const world = build();
    await loadedWith(world, { acme: [record('main', 'Main', 'DISCONNECTED')] });
    const outcome = watch(world.store.connect('acme', 'main'));
    world.starts[0].reject(wails(UNAUTHORIZED));
    await flush();
    world.reads[1].resolve({ acme: [record('main', 'Main', 'DISCONNECTED')] });
    await flush();
    expect(outcome.value()).toMatchObject({ status: 'failed', state: 'unauthorized' });
  });
});
