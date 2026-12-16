import type {
  GraphActionRun,
  GraphActionRunsResult,
  GraphHistoryCatalog,
  GraphHistoryCatalogRequest,
  GraphHistoryChanges,
  GraphHistoryChangesRequest,
  GraphHistoryCoverage,
  GraphHistoryCoverageRequest,
  GraphHistoryCoverageResult,
  GraphHistoryEdge,
  GraphHistoryFindRequest,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphHistoryMatch,
  GraphHistoryMatches,
  GraphHistoryNeighbourhood,
  GraphHistoryNeighbourhoodRequest,
  GraphHistoryNode,
  GraphHistoryNodeState,
  GraphHistoryRecording,
  GraphHistoryRequest,
  GraphHistoryResource,
  GraphHistoryStatementRequest,
  GraphHistoryStatementResult,
  GraphHistoryTruncation,
  GraphHistoryVersion,
  GraphHistoryVersions,
  ResourceAddress,
} from '@omniviewdev/runtime/models';
import type { GraphHistoryFollower } from '@omniviewdev/runtime/api';
import type { PageMemory } from '../page';
import type { ConnectionsState, ConnectOutcome } from '../plugins/host/connections';
import type { HostConnection } from '../plugins/host/connections';
import type { RecordedState } from '../shell/settings/model/recordedConnections';
import { recordedState } from '../shell/settings/model/testing';
import type { Json } from '../shell/core/tabs/types';
import { createGraphModel, type GraphModel, type GraphModelDeps } from './core/model';
import { CARRIERS_STATEMENT } from './core/carriers';
import { JOINS_STATEMENT } from './core/joins';
import { instantFromMillis } from '@omniviewdev/kit';
import { addressKey } from '@omniviewdev/runtime/ui/v2';
import { cancellable, type Cancellable } from './core/lane';
import type { HistoryPort, KindsPort } from './core/types';
import { createFollowerDouble } from '../testing/followerDouble';
import { paramsOf, type GraphRequest } from './route';
import { createWindowMemory, type WindowMemory } from './core/windowMemory';

// Test support for the Graph page: invented resources, the reads of the history as the host answers them, and a fake host whose every call waits for the test to answer it. Nothing here is a plugin's: the types are widgets and sprockets.

export const PLUGIN = 'acme';
export const CONNECTION = 'north';

export const address = (type: string, id: string, scope: ReadonlyArray<readonly [string, string]> = []): ResourceAddress => ({
  provider: PLUGIN,
  authority: 'north-authority',
  type,
  scope: scope.map(([dimension, value]) => ({ dimension, value })),
  id,
});

export const resource = (type: string, id: string, scope: ReadonlyArray<readonly [string, string]> = []): GraphHistoryResource => {
  const where = address(type, id, scope);
  return { pluginID: PLUGIN, route: { connection: CONNECTION }, reference: { address: where }, addressKey: keyOf(where) };
};

/** A neighbourhood node: the resource, how far it is from the centre, and how it stands. One the history holds a state of at the instant: `unresolved` is for a resource that only a relationship names. */
export const node = (type: string, id: string, depth: number, state: GraphHistoryNodeState = 'live', scope: ReadonlyArray<readonly [string, string]> = [], unresolved = false): GraphHistoryNode => ({ resource: resource(type, id, scope), depth, state, unresolved });

/** A node as the history gives it when it records which object held the name at the time read: the same node, with the incarnation of that object. */
export const incarnate = (held: GraphHistoryNode, incarnation: string): GraphHistoryNode => ({ ...held, resource: { ...held.resource, reference: { ...held.resource.reference, incarnation } } });

export const edge = (source: number, target: number, type = 'owns', from = '1000', to = ''): GraphHistoryEdge => ({ source, target, type, label: '', from, to });

export const COMPLETE: GraphHistoryCoverage = { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '1000000', beforeHistoryStart: false, skipped: [] };

export const neighbourhood = (nodes: readonly GraphHistoryNode[], edges: readonly GraphHistoryEdge[] = [], coverage: Partial<GraphHistoryCoverage> = {}, truncated: ReadonlyArray<'depth' | 'nodes' | 'edges' | 'fanOut' | 'rows' | 'scan'> = []): GraphHistoryNeighbourhood => ({
  nodes,
  edges,
  coverage: { ...COMPLETE, ...coverage },
  truncation: { truncated: truncated.length > 0, causes: truncated },
});

/** A resource of a find: how it stands now compared with the time that was read, and, for one that did not exist then, when its last state ended (`gap`: the start of the gap it ended in, when the host noticed it after one). */
export const match = (type: string, id: string, scope: ReadonlyArray<readonly [string, string]> = [], state: GraphHistoryNodeState = 'live', removal?: { readonly at: string; readonly gap?: string }): GraphHistoryMatch => ({
  resource: resource(type, id, scope),
  state,
  removed: removal !== undefined,
  removedAt: removal?.at ?? '',
  removedGap: removal?.gap ?? '',
});

/** A page of a find: its matches, the cursor of the next page (none on the last), what was observed and which bounds ended it. */
export const matches = (found: readonly GraphHistoryMatch[], next = '', coverage: Partial<GraphHistoryCoverage> = {}, truncated: GraphHistoryTruncation['causes'] = []): GraphHistoryMatches => ({
  matches: found,
  next,
  coverage: { ...COMPLETE, ...coverage },
  truncation: { truncated: truncated.length > 0, causes: truncated },
});

export const recording = (overrides: Partial<GraphHistoryRecording> = {}): GraphHistoryRecording => ({
  connected: true,
  environment: true,
  types: [
    { type: 'widgets', state: 'recording', partial: false, details: 'recorded' },
    { type: 'sprockets', state: 'recording', partial: true, details: 'undeclared' },
    { type: 'gadgets', state: 'unsupportedScope', partial: false },
  ],
  unrecordedRelationships: ['selects'],
  ...overrides,
});

export const info = (overrides: Partial<GraphHistoryInfo> = {}): GraphHistoryInfo => ({
  available: true,
  usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' }, size: { usedBytes: 0, capBytes: 0, overCap: false },
  historyStart: '1000000',
  settings: [],
  neighbourhoodDepth: 2,
  recording: recording(),
  skipped: [],
  ...overrides,
});

export const off = (): GraphHistoryInfo => ({ available: false, reason: 'off', usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' }, size: { usedBytes: 0, capBytes: 0, overCap: false }, historyStart: '', settings: [], neighbourhoodDepth: 0, skipped: [] });

export const version = (from: string, to = '', overrides: Partial<GraphHistoryVersion> = {}): GraphHistoryVersion => ({
  from,
  to,
  incarnation: '',
  labels: { app: 'checkout' },
  withheldLabels: [],
  attributes: { phase: 'Running', restarts: 1 },
  endReason: to === '' ? '' : 'changed',
  sourceRevision: '',
  eventTime: '',
  endEventTime: '',
  fromGap: '',
  toGap: '',
  ...overrides,
});

export const versions = (list: readonly GraphHistoryVersion[]): GraphHistoryVersions => ({ versions: list, next: '', coverage: COMPLETE, truncation: { truncated: false, causes: [] } });

export const actionRun = (actionID: string, overrides: Partial<GraphActionRun> = {}): GraphActionRun => ({
  runID: `run-${actionID}`,
  actionID,
  actorKind: 'person',
  sessionLabel: '',
  started: '1700000000000000',
  finished: '1700000002000000',
  outcome: 'succeeded',
  role: 'target',
  disposition: '',
  incomplete: false,
  ...overrides,
});

/** A read that the history's bound on its work ended: it names `scan`, besides what cut it already. */
export const scanned = <Read extends { readonly truncation: GraphHistoryTruncation }>(read: Read): Read => ({ ...read, truncation: { truncated: true, causes: [...read.truncation.causes, 'scan'] } });

/** `gap`: the start of the gap each change was found after, as the host marks a change whose time is not known. */
export const changes = (at: readonly string[], next = '', gap = ''): GraphHistoryChanges => ({
  nodes: at.map((instant) => ({ kind: 'modified', at: instant, atGap: gap, resource: resource('widgets', 'w1') })),
  edges: [],
  next,
  coverage: COMPLETE,
  truncation: { truncated: next !== '', causes: next === '' ? [] : ['rows'] },
});

/** A page of changes holding the changes it is given; `next` is the cursor of the page after it. */
export const changePage = (nodes: GraphHistoryChanges['nodes'] = [], edges: GraphHistoryChanges['edges'] = [], next = ''): GraphHistoryChanges => ({
  nodes,
  edges,
  next,
  coverage: COMPLETE,
  truncation: { truncated: next !== '', causes: next === '' ? [] : ['rows'] },
});

/** One change to a resource; `gap` is the start of the gap it was found after. */
export const nodeChange = (kind: 'added' | 'removed' | 'modified', at: string, type: string, id: string, gap = '', scope: ReadonlyArray<readonly [string, string]> = []): GraphHistoryChanges['nodes'][number] => ({ kind, at, atGap: gap, resource: resource(type, id, scope) });

export const coverageResult = (populations: GraphHistoryCoverageResult['populations'], truncated = false): GraphHistoryCoverageResult => ({
  populations,
  coverage: COMPLETE,
  truncation: { truncated, causes: truncated ? ['rows'] : [] },
});

/** A read that waits for the test to answer it, and says whether it was cancelled. */
export type Deferred<T> = Cancellable<T> & {
  readonly resolve: (value: T) => void;
  readonly reject: (error: unknown) => void;
  readonly cancelled: () => boolean;
};

export function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  let cancelled = false;
  const promise = new Promise<T>((done, fail) => {
    resolve = done;
    reject = fail;
  });
  return Object.assign(promise, {
    cancel: () => {
      cancelled = true;
    },
    resolve,
    reject,
    cancelled: () => cancelled,
  });
}

export type Call<Request, Answer> = Deferred<Answer> & { readonly request: Request };

/** Each call to the host's graph history, in order, with what it asked and the means to answer it. */
export type FakeHistoryCalls = {
  readonly info: Array<Call<GraphHistoryInfoRequest, GraphHistoryInfo>>;
  readonly neighbourhood: Array<Call<GraphHistoryNeighbourhoodRequest, GraphHistoryNeighbourhood>>;
  readonly changes: Array<Call<GraphHistoryChangesRequest, GraphHistoryChanges>>;
  readonly coverage: Array<Call<GraphHistoryCoverageRequest, GraphHistoryCoverageResult>>;
  readonly history: Array<Call<GraphHistoryRequest, GraphHistoryVersions>>;
  readonly actionRuns: Array<Call<GraphHistoryRequest, GraphActionRunsResult>>;
  readonly find: Array<Call<GraphHistoryFindRequest, GraphHistoryMatches>>;
  /** The statements a person ran. */
  readonly statement: Array<Call<GraphHistoryStatementRequest, GraphHistoryStatementResult>>;
  /** The statement the page makes itself, to read how the kinds are joined (`JOINS_STATEMENT`): kept apart, so that the runs of a person are the same whether the list of what is recorded was read or not. */
  readonly joins: Array<Call<GraphHistoryStatementRequest, GraphHistoryStatementResult>>;
  /** The same, for which kinds carry which label keys (`CARRIERS_STATEMENT`). */
  readonly carriers: Array<Call<GraphHistoryStatementRequest, GraphHistoryStatementResult>>;
  readonly catalog: Array<Call<GraphHistoryCatalogRequest, GraphHistoryCatalog>>;
};

export type FakeHistory = {
  readonly port: HistoryPort;
  readonly calls: FakeHistoryCalls;
  /** What the host last answered when it was asked what it records of the connection. */
  readonly said: () => GraphHistoryInfo | undefined;
};

/** The host's graph history, answering nothing until the test says: each call is kept, in order, with what it asked. */
export function fakeHistory(): FakeHistory {
  const calls: FakeHistoryCalls = { info: [], neighbourhood: [], changes: [], coverage: [], history: [], actionRuns: [], find: [], statement: [], joins: [], carriers: [], catalog: [] };
  const make = <Request, Answer>(list: Array<Call<Request, Answer>>) => (request: Request): Cancellable<Answer> => {
    const call = Object.assign(deferred<Answer>(), { request });
    list.push(call);
    return call;
  };

  const runs = make(calls.statement);
  const joins = make(calls.joins);
  const carriers = make(calls.carriers);
  const infos = make(calls.info);
  let said: GraphHistoryInfo | undefined;

  const port: HistoryPort = {
    info: (request) => {
      const call = infos(request);
      void Promise.resolve(call).then(
        (answer) => {
          said = answer;
        },
        () => undefined,
      );
      return call;
    },
    neighbourhood: make(calls.neighbourhood),
    changes: make(calls.changes),
    coverage: make(calls.coverage),
    history: make(calls.history),
    actionRuns: make(calls.actionRuns),
    find: make(calls.find),
    statement: (request) => (request.text === JOINS_STATEMENT ? joins(request) : request.text === CARRIERS_STATEMENT ? carriers(request) : runs(request)),
    catalog: make(calls.catalog),
  };
  return { port, calls, said: () => said };
}

/** An instant of the wire, as the history writes one in an answer to a statement. */
export const WIRE_TIME = '2026-11-17T03:00:00.000000Z';

/** A resource of the graph of an answer to a statement. One with no `valid_from` is one that only a relationship names. */
export const wireNode = (kind: string, name: string, scope = 'region=checkout', recorded = true) => ({
  id: `${kind}/${name}`,
  ref: { connection: 'c1', kind, scope, name },
  ...(recorded ? { valid_from: '2026-11-17T02:14:00.000000Z' } : {}),
  labels: {},
  withheld_labels: [],
  attrs: {},
});

/** The meta of an answer to a statement: read now, nothing cut, nothing left out. */
export const wireMeta = (over: Record<string, unknown> = {}) => ({ as_of: WIRE_TIME, live: true, complete: true, truncated: [], cuts: [], limit_reached: false, partial: false, unobserved: [], unobserved_total: 0, budgets: { max_rows: 1000 }, notices: [], ...over });

/** The answer to a statement, as the host passes it on: columns of `[name, type]`, rows of cells, the graph the cells name, and what the meta says. */
export function answerRows(columns: ReadonlyArray<readonly [string, string]>, rows: ReadonlyArray<readonly unknown[]>, over: { readonly graph?: { readonly nodes: readonly unknown[]; readonly edges: readonly unknown[] }; readonly meta?: Record<string, unknown> } = {}): GraphHistoryStatementResult {
  return {
    envelopeVersion: 2,
    envelope: { version: 2, columns: columns.map(([name, type]) => ({ name, type })), rows, graph: over.graph ?? { nodes: [], edges: [] }, meta: wireMeta(over.meta) },
    diagnostic: null,
    skipped: [],
  };
}

/** A statement the host refused, and what it says is wrong with it and where. */
export const refusal = (message: string, line: number, column: number): GraphHistoryStatementResult => ({ envelopeVersion: 0, envelope: null, diagnostic: { message, line, column }, skipped: [] });

/** What the history of the connection holds: the kinds, relationships and label keys of the invented widgets. */
export const catalogOf = (over: Partial<GraphHistoryCatalog> = {}): GraphHistoryCatalog => ({
  types: [{ name: 'widgets', count: 12 }, { name: 'sprockets', count: 3 }],
  relationships: [{ name: 'owns', count: 9 }, { name: 'runs_on', count: 2 }],
  labelKeys: [{ name: 'app', count: 10 }],
  coverage: COMPLETE,
  truncation: { truncated: false, causes: [] },
  ...over,
});

/** The plugin's catalog as a test holds it: the port the page reads through, and each call to it, in order. */
export type FakeKinds = {
  readonly port: KindsPort;
  readonly calls: Array<Deferred<ReadonlyMap<string, string>> & { readonly plugin: string; readonly connection: string }>;
};

/** The plugin's catalog, answering nothing until the test says: each call is kept, in order. */
export function fakeKinds(provider = PLUGIN): FakeKinds {
  const calls: FakeKinds['calls'] = [];
  const port: KindsPort = (plugin, connection) => {
    const call = Object.assign(deferred<ReadonlyMap<string, string>>(), { plugin, connection });
    calls.push(call);
    return cancellable(
      Promise.resolve(call).then((names) => ({ provider, names })),
      () => {
        call.cancel();
      },
    );
  };

  return { port, calls };
}

/**
 * Timers a test runs by hand, on a clock of their own that moves when the test says (`advance`): a timer waits for the time it asked for, and `advance` runs those that fall due, in the order of their time. `moved` is told how far the clock has moved before each one runs, so that
 * the clocks that go with it (the model's) stand where they would.
 */
export function fakeTimers(moved: (elapsed: number) => void = () => undefined) {
  let elapsed = 0;
  const waiting: Array<{ readonly due: number; readonly run: () => void; live: boolean }> = [];
  return {
    timers: {
      after: (ms: number, run: () => void) => {
        const timer = { due: elapsed + ms, run, live: true };
        waiting.push(timer);
        return () => {
          timer.live = false;
        };
      },
    },
    /** Moves the clock on by `ms`, running every timer that falls due on the way, including one that a timer asks for. */
    advance: (ms: number) => {
      const until = elapsed + ms;
      for (;;) {
        const next = waiting.filter((timer) => timer.live && timer.due <= until).sort((a, b) => a.due - b.due)[0];
        if (next === undefined) {
          break;
        }

        elapsed = Math.max(elapsed, next.due);
        moved(elapsed);
        next.live = false;
        next.run();
      }

      elapsed = until;
      moved(elapsed);
    },
    /** Runs the timers that are waiting, once each, whatever they wait for. */
    rest: () => {
      for (const timer of waiting.filter((held) => held.live)) {
        timer.live = false;
        timer.run();
      }
    },
    /** How many timers wait. */
    pending: () => waiting.filter((timer) => timer.live).length,
  };
}

export const connection = (key: string, state: HostConnection['state'] = 'connected', plugin = PLUGIN): HostConnection => ({ plugin, key, name: key === CONNECTION ? 'North' : key, state, reason: undefined });

export function fakeConnections(initial: readonly HostConnection[] = [connection(CONNECTION)]) {
  let state: ConnectionsState = { loaded: true, failed: false, connections: initial };
  const listeners = new Set<() => void>();
  /** The starts the page asked for, each ended by the test with what the host answered. */
  const starts: Array<{ readonly plugin: string; readonly key: string; readonly end: (outcome: ConnectOutcome) => void }> = [];
  return {
    source: {
      getSnapshot: () => state,
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      connect: async (plugin: string, key: string) =>
        new Promise<ConnectOutcome>((resolve) => {
          starts.push({ plugin, key, end: resolve });
        }),
    },
    starts,
    set: (next: Partial<ConnectionsState>) => {
      state = { ...state, ...next };
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

export function fakeRecorded(initial: ReadonlyArray<{ readonly plugin: string; readonly connection: string }> = [{ plugin: PLUGIN, connection: CONNECTION }], on = true, mode: RecordedState['mode'] = 'chosen') {
  let state: RecordedState = recordedState(initial, { on, mode });
  const listeners = new Set<() => void>();
  const written: Array<{ readonly plugin: string; readonly connection: string; readonly on: boolean }> = [];
  const set = (next: RecordedState): void => {
    state = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  return {
    source: {
      getSnapshot: () => state,
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      record: async (entry: { readonly plugin: string; readonly connection: string }, on: boolean) => {
        written.push({ ...entry, on });
        // The switch writes the list the mode uses: the chosen ones to record, or the ones left out not to.
        const key = state.mode === 'all' ? 'excluded' : 'chosen';
        const listed = state.mode === 'all' ? !on : on;
        const without = state[key].filter((held) => held.connection !== entry.connection);
        set({ ...state, [key]: listed ? [...without, entry] : without });
      },
    },
    set,
    written,
  };
}

export function fakeMemory(initial?: unknown): PageMemory & { readonly writes: unknown[] } {
  let held = initial;
  const writes: unknown[] = [];
  return {
    read: () => held,
    write: (value) => {
      held = value;
      writes.push(value);
    },
    writes,
  };
}

export const REQUEST: GraphRequest = { plugin: PLUGIN, connection: CONNECTION, resource: address('widgets', 'w1', [['region', 'checkout']]), at: undefined, depth: undefined, compare: undefined, view: 'explore' };

/** A model over a fake host, with the route written to a list instead of a tab. */
export function world(options: { readonly params?: Record<string, Json>; readonly connections?: readonly HostConnection[]; readonly recorded?: ReadonlyArray<{ readonly plugin: string; readonly connection: string }>; readonly historyOn?: boolean; readonly recordMode?: RecordedState['mode']; readonly memory?: unknown; readonly nowMs?: number; readonly window?: WindowMemory; readonly follower?: GraphHistoryFollower } = {}) {
  const host = fakeHistory();
  const kinds = fakeKinds();
  const connections = fakeConnections(options.connections);
  const recorded = fakeRecorded(options.recorded, options.historyOn, options.recordMode);
  const memory = fakeMemory(options.memory);
  const shared = options.window ?? createWindowMemory();
  let now = options.nowMs ?? 1_700_000_000_000;
  let monotonic = 0;
  const start = { now, monotonic };
  const timers = fakeTimers((elapsed) => {
    now = start.now + elapsed;
    monotonic = start.monotonic + elapsed;
  });
  // The window's follower of the host's signal has a stand-in: the test says when the host says that something changed, and whether the page is told. A test that asks what the page makes the host watch gives the real one, over a host of its own.
  const follower = createFollowerDouble();
  const routes: Array<{ readonly params: Record<string, Json>; readonly how: 'replace' | 'push' }> = [];
  const deps: GraphModelDeps = {
    history: host.port,
    kinds: kinds.port,
    connections: connections.source,
    recorded: recorded.source,
    writeRoute: (params, how) => {
      routes.push({ params, how });
    },
    memory,
    clock: { now: () => now, tick: () => monotonic },
    timers: timers.timers,
    follower: options.follower ?? follower.follower,
    window: shared,
  };
  const params = options.params ?? paramsOf(REQUEST);
  const model: GraphModel = createGraphModel(deps, params);
  return {
    model,
    host,
    kinds,
    connections,
    recorded,
    memory,
    window: shared,
    timers,
    follower,
    routes,
    /** Moves the clocks on, and runs the timers that fall due on the way. */
    advance: timers.advance,
    /** The instant now is, for the answers that carry one. */
    instant: () => instantFromMillis(now),
    attach: () => model.attach(),
  };
}

/** The address key of an address the host would write one for (the test's invented addresses all are): what a route carries for a resource, and what the host gives the resource as `addressKey`. */
export function keyOf(where: ResourceAddress): string {
  const key = addressKey(where);
  if (key === undefined) {
    throw new Error(`The host writes no address key for ${JSON.stringify(where)}.`);
  }

  return key;
}

/** The answers reach the model through promise chains: a few turns of the microtask queue deliver them, with no clock involved. */
export const settle = async (): Promise<void> => {
  for (let turn = 0; turn < 24; turn += 1) {
    await Promise.resolve();
  }
};

/**
 * Refuses a read of the history, as a host that has closed it does. The page tells such a refusal only once it has asked what the host records of the connection again and the answer is in: that is `said`, else what the host said last, else what a connection that
 * records everything says.
 */
export async function refuse(host: FakeHistory, call: { readonly reject: (error: unknown) => void } | undefined, error: unknown, said?: GraphHistoryInfo): Promise<void> {
  call?.reject(error);
  await settle();
  host.calls.info.at(-1)?.resolve(said ?? host.said() ?? info());
  await settle();
}

export type World = ReturnType<typeof world>;

/** A page that is attached and has been answered what the connection records, so that its first neighbourhood read is in flight. */
export async function opened(options: Parameters<typeof world>[0] = {}, answer: GraphHistoryInfo = info()): Promise<World & { readonly detach: () => void }> {
  const made = world(options);
  const detach = made.attach();
  made.host.calls.info[0]?.resolve(answer);
  await settle();
  return { ...made, detach };
}

/** The same, and the neighbourhood answered with `read`. */
export async function drawn(read: GraphHistoryNeighbourhood, options: Parameters<typeof world>[0] = {}): Promise<World & { readonly detach: () => void }> {
  const made = await opened(options);
  made.host.calls.neighbourhood[0]?.resolve(read);
  await settle();
  return made;
}

/** jsdom has no `showModal` or `close`, which the Legend sheet uses: stand-ins that set and remove the attribute, as the markup would. The top layer, Tab wrapping and Escape belong to a real engine. */
export function installDialog(): void {
  const proto = HTMLDialogElement.prototype as unknown as { showModal?: () => void; close?: () => void };
  proto.showModal ??= function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };

  proto.close ??= function close(this: HTMLDialogElement) {
    this.removeAttribute('open');
  };
}

/** The names the fixtures give to what the page draws (the kinds), which the guard of the tips does not count as words. */
export const TIP_NAMES = ['Widget', 'Sprocket', 'Gadget', 'Cog', 'Report'] as const;

/** The columns of the statement that reads how the kinds are joined (`JOINS_STATEMENT`). */
const JOINS_COLUMNS: ReadonlyArray<readonly [string, string]> = [['type', 'string'], ['src_kind', 'string'], ['dst_kind', 'string'], ['inverse', 'bool'], ['count', 'integer'], ['exact', 'bool']];

/**
 * What the history answers to the statement that reads how the kinds are joined: a row for each sense that the relationships of a pair are stored in (`inverse`: `false` from the kind that holds the relationship to the kind it names, `true` the other way, `null` when the history
 * does not know), with how many there are and whether that is all of them. `over.meta` says what else of the answer: `{ truncated: ['scan'] }` when the history stopped looking before it knew the sense of some.
 */
export const joinsAnswer = (rows: ReadonlyArray<readonly [type: string, from: string, to: string, inverse: boolean | null, count: number, exact?: boolean]>, over: Parameters<typeof answerRows>[2] = {}): GraphHistoryStatementResult =>
  answerRows(JOINS_COLUMNS, rows.map(([type, from, to, inverse, count, exact = true]) => [{ string: type }, { string: from }, { string: to }, inverse === null ? null : { bool: inverse }, { int: count }, { bool: exact }]), over);
