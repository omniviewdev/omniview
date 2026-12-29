import type {
  GraphActionRun,
  GraphCatalogResult,
  GraphChanges,
  GraphCoverage,
  GraphCoverageResult,
  GraphEdge,
  GraphHistoryInfo,
  GraphMatch,
  GraphMatches,
  GraphNeighbourhood,
  GraphNode,
  GraphHistoryNodeState,
  GraphHistoryRecording,
  GraphResource,
  GraphStatementResult,
  GraphTruncation,
  GraphVersion,
  GraphHistoryResult,
  GraphWatchEdgeChange,
  ResourceAddress,
} from '@omniviewdev/runtime/models';
import type { PageMemory } from '../page';
import type { ConnectionsState, ConnectOutcome } from '../plugins/host/connections';
import type { HostConnection } from '../plugins/host/connections';
import type { RecordedState } from '../shell/settings/model/recordedConnections';
import { recordedState } from '../shell/settings/model/testing';
import type { Json } from '../shell/core/tabs/types';
import { createGraphModel, type GraphModel, type GraphModelDeps } from './core/model';
import { instantFromMillis } from '@omniviewdev/kit';
import { addressKey } from '@omniviewdev/runtime/ui/v2';
import { cancellable } from './core/lane';
import type { HistoryPort, KindsPort } from './core/types';
import {
  createGraphDouble,
  deferred,
  type Deferred,
  type GraphDouble,
} from '../testing/graphDouble';
import { paramsOf, type GraphRequest } from './route';
import { createWindowMemory, type WindowMemory } from './core/windowMemory';

// Test support for the Graph page: invented resources, the reads of the history as the host answers them, and a fake host whose every call waits for the test to answer it. Nothing here is a plugin's: the types are widgets and sprockets.

export const PLUGIN = 'acme';
export const CONNECTION = 'north';

/** The facts a flow asks for besides the ones a lens, a pack or the status name: the host says them as chips of its own. The time a status began follows them when the status is asked for. */
export const HOST_FACTS = ['restarts', 'readyReplicas', 'desiredReplicas', 'createdAt'] as const;
export const STATUS_SINCE = 'statusSince';

export const address = (
  type: string,
  id: string,
  scope: ReadonlyArray<readonly [string, string]> = [],
): ResourceAddress => ({
  provider: PLUGIN,
  authority: 'north-authority',
  type,
  scope: scope.map(([dimension, value]) => ({ dimension, value })),
  id,
});

export const resource = (
  type: string,
  id: string,
  scope: ReadonlyArray<readonly [string, string]> = [],
): GraphResource => {
  const where = address(type, id, scope);
  return {
    pluginID: PLUGIN,
    route: { connection: CONNECTION },
    reference: { address: where },
    addressKey: keyOf(where),
  };
};

/** A neighbourhood node: the resource, how far it is from the centre, and how it stands. One the history holds a state of at the instant: `unresolved` is for a resource that only a relationship names. */
export const node = (
  type: string,
  id: string,
  depth: number,
  state: GraphHistoryNodeState = 'live',
  scope: ReadonlyArray<readonly [string, string]> = [],
  unresolved = false,
): GraphNode => ({ resource: resource(type, id, scope), depth, state, unresolved });

/** A resource of another plugin and connection than the page's: what a link of keys reaches. */
export const farResource = (
  plugin: string,
  connection: string,
  type: string,
  id: string,
): GraphResource => {
  const where: ResourceAddress = {
    provider: plugin,
    authority: `${connection}-authority`,
    type,
    scope: [],
    id,
  };
  return {
    pluginID: plugin,
    route: { connection },
    reference: { address: where },
    addressKey: keyOf(where),
  };
};

/** A node of another plugin's connection, as a link of keys brings it. */
export const farNode = (
  plugin: string,
  connection: string,
  type: string,
  id: string,
  depth: number,
  state: GraphHistoryNodeState = 'live',
): GraphNode => ({
  resource: farResource(plugin, connection, type, id),
  depth,
  state,
  unresolved: false,
});

/** What the hub tells of a resource that a link reaches and the caller may not read: the plugin and the kind, and no reference, no address key and no connection. */
export const stubNode = (plugin: string, type: string, depth: number): GraphNode => ({
  resource: {
    pluginID: plugin,
    route: { connection: '' },
    addressKey: '',
  } as unknown as GraphResource,
  depth,
  state: 'live',
  unresolved: false,
  stub: { plugin, type },
});

/** A link that keys made, from the node at `source` to the one at `target`: `strength` says whether it is sure, and `kind` is the kind of key. */
export const keyEdge = (
  source: number,
  target: number,
  strength: 'strong' | 'weak' = 'strong',
  kind = 'network.address',
  rule = 'shared-address',
): GraphEdge => ({
  ...edge(source, target, 'linked', '', ''),
  sense: 'symmetric',
  origin: 'keys',
  via: { kind, value: 'value', rule, strength },
});

/** A node as the history gives it when it records which object held the name at the time read: the same node, with the incarnation of that object. */
export const incarnate = (held: GraphNode, incarnation: string): GraphNode => ({
  ...held,
  resource: { ...held.resource, reference: { ...held.resource.reference, incarnation } },
});

export const edge = (
  source: number,
  target: number,
  type = 'owns',
  from = '1000',
  to = '',
): GraphEdge => ({ source, target, type, label: '', from, to });

export const COMPLETE: GraphCoverage = {
  partial: false,
  unobserved: [],
  unobservedTotal: 0,
  historyStart: '1000000',
  beforeHistoryStart: false,
  skipped: [],
};

export const neighbourhood = (
  nodes: readonly GraphNode[],
  edges: readonly GraphEdge[] = [],
  coverage: Partial<GraphCoverage> = {},
  truncated: ReadonlyArray<'depth' | 'nodes' | 'edges' | 'fanOut' | 'rows' | 'scan'> = [],
): GraphNeighbourhood => ({
  nodes,
  edges,
  coverage: { ...COMPLETE, ...coverage },
  truncation: { truncated: truncated.length > 0, causes: truncated },
});

/** A resource of a find: how it stands now compared with the time that was read, and, for one that did not exist then, when its last state ended (`gap`: the start of the gap it ended in, when the host noticed it after one). */
export const match = (
  type: string,
  id: string,
  scope: ReadonlyArray<readonly [string, string]> = [],
  state: GraphHistoryNodeState = 'live',
  removal?: { readonly at: string; readonly gap?: string },
): GraphMatch => ({
  resource: resource(type, id, scope),
  state,
  removed: removal !== undefined,
  removedAt: removal?.at ?? '',
  removedGap: removal?.gap ?? '',
});

/** A page of a find: its matches, the cursor of the next page (none on the last), what was observed and which bounds ended it. */
export const matches = (
  found: readonly GraphMatch[],
  next = '',
  coverage: Partial<GraphCoverage> = {},
  truncated: GraphTruncation['causes'] = [],
): GraphMatches => ({
  matches: found,
  next,
  coverage: { ...COMPLETE, ...coverage },
  truncation: { truncated: truncated.length > 0, causes: truncated },
});

export const recording = (
  overrides: Partial<GraphHistoryRecording> = {},
): GraphHistoryRecording => ({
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
  usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' },
  size: { usedBytes: 0, capBytes: 0, overCap: false },
  historyStart: '1000000',
  settings: [],
  neighbourhoodDepth: 2,
  recording: recording(),
  skipped: [],
  ...overrides,
});

export const off = (): GraphHistoryInfo => ({
  available: false,
  reason: 'off',
  usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' },
  size: { usedBytes: 0, capBytes: 0, overCap: false },
  historyStart: '',
  settings: [],
  neighbourhoodDepth: 0,
  skipped: [],
});

export const version = (
  from: string,
  to = '',
  overrides: Partial<GraphVersion> = {},
): GraphVersion => ({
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

export const versions = (list: readonly GraphVersion[]): GraphHistoryResult => ({
  versions: list,
  next: '',
  coverage: COMPLETE,
  truncation: { truncated: false, causes: [] },
});

export const actionRun = (
  actionID: string,
  overrides: Partial<GraphActionRun> = {},
): GraphActionRun => ({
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
export const scanned = <Read extends { readonly truncation: GraphTruncation }>(
  read: Read,
): Read => ({
  ...read,
  truncation: { truncated: true, causes: [...read.truncation.causes, 'scan'] },
});

/** `gap`: the start of the gap each change was found after, as the host marks a change whose time is not known. */
export const changes = (at: readonly string[], next = '', gap = ''): GraphChanges => ({
  nodes: at.map((instant) => ({
    kind: 'modified',
    at: instant,
    atGap: gap,
    resource: resource('widgets', 'w1'),
  })),
  edges: [],
  next,
  coverage: COMPLETE,
  truncation: { truncated: next !== '', causes: next === '' ? [] : ['rows'] },
});

/** A page of changes holding the changes it is given; `next` is the cursor of the page after it. */
export const changePage = (
  nodes: GraphChanges['nodes'] = [],
  edges: GraphChanges['edges'] = [],
  next = '',
): GraphChanges => ({
  nodes,
  edges,
  next,
  coverage: COMPLETE,
  truncation: { truncated: next !== '', causes: next === '' ? [] : ['rows'] },
});

/** One change to a resource; `gap` is the start of the gap it was found after. */
export const nodeChange = (
  kind: 'added' | 'removed' | 'modified',
  at: string,
  type: string,
  id: string,
  gap = '',
  scope: ReadonlyArray<readonly [string, string]> = [],
): GraphChanges['nodes'][number] => ({ kind, at, atGap: gap, resource: resource(type, id, scope) });

/** A change of a relationship as the host's watch tells it: between two resources, each by its type, id and place, reading from `source` to `target`. */
export const edgeChange = (
  kind: 'added' | 'removed' | 'modified',
  at: string,
  source: readonly [type: string, id: string, scope?: ReadonlyArray<readonly [string, string]>],
  target: readonly [type: string, id: string, scope?: ReadonlyArray<readonly [string, string]>],
  type = 'owns',
): GraphWatchEdgeChange => ({
  kind,
  at,
  atGap: '',
  source: resource(source[0], source[1], source[2]),
  target: resource(target[0], target[1], target[2]),
  type,
  label: '',
  sense: 'forward',
  origin: 'stored',
});

export const coverageResult = (
  populations: GraphCoverageResult['populations'],
  truncated = false,
): GraphCoverageResult => ({
  populations,
  coverage: COMPLETE,
  truncation: { truncated, causes: truncated ? ['rows'] : [] },
});

/** An instant of the wire, as the history writes one in a cell of an answer to a statement. */
export const WIRE_TIME = '2026-11-17T03:00:00.000000Z';

/** The same instant, as the hub writes one: microseconds since the epoch, in text. */
export const WIRE_INSTANT = '1794884400000000';

/** The resource that the host names a resource of the graph of an answer to a statement by: the plugin and the connection of the page, and the address, whose scope is the dimensions of a scope key (`a=b&c=d`) in order. */
export const wireResource = (type: string, id: string, scope = 'region=checkout') => ({
  pluginID: PLUGIN,
  route: { connection: CONNECTION },
  reference: {
    address: {
      provider: PLUGIN,
      authority: `authority:${CONNECTION}`,
      type,
      scope: [...new URLSearchParams(scope)].map(([dimension, value]) => ({ dimension, value })),
      id,
    },
  },
  addressKey: JSON.stringify([
    'omniview.address.v1',
    PLUGIN,
    `authority:${CONNECTION}`,
    type,
    [...new URLSearchParams(scope)],
    id,
  ]),
});

/** A resource of the graph of an answer to a statement. One that is not `recorded` is one that only a relationship names. */
export const wireNode = (
  kind: string,
  name: string,
  scope = 'region=checkout',
  recorded = true,
) => ({
  resource: wireResource(kind, name, scope),
  from: recorded ? '1794881640000000' : '',
  to: '',
  fromGap: '',
  toGap: '',
  labels: {},
  withheldLabels: [],
  attributes: null,
  unresolved: !recorded,
});

/** A relationship of the graph of an answer to a statement, from the node at `source` to the one at `target`, in the sense its type reads. */
export const wireEdge = (source: number, target: number, over: Record<string, unknown> = {}) => ({
  source,
  target,
  type: 'owns',
  label: '',
  sense: 'forward',
  origin: 'stored',
  from: '',
  to: '',
  fromGap: '',
  toGap: '',
  ...over,
});

/** The meta of an answer to a statement: read now, nothing cut, nothing left out. */
export const wireMeta = (over: Record<string, unknown> = {}) => ({
  asOf: WIRE_INSTANT,
  live: true,
  complete: true,
  truncated: [],
  cuts: [],
  limitReached: false,
  partial: false,
  unobserved: [],
  unobservedTotal: 0,
  maxRows: 1000,
  boundedInstants: false,
  ...over,
});

/** The answer to a statement, as the host passes it on: columns of `[name, type]`, rows of cells, the graph the cells name, and what the meta says. */
export function answerRows(
  columns: ReadonlyArray<readonly [string, string]>,
  rows: ReadonlyArray<readonly unknown[]>,
  over: {
    readonly graph?: { readonly nodes: readonly unknown[]; readonly edges: readonly unknown[] };
    readonly meta?: Record<string, unknown>;
  } = {},
): GraphStatementResult {
  return {
    envelopeVersion: 3,
    envelope: {
      version: 3,
      columns: columns.map(([name, type]) => ({ name, type })),
      rows,
      graph: over.graph ?? { nodes: [], edges: [] },
      meta: wireMeta(over.meta),
    },
    diagnostic: null,
    skipped: [],
  };
}

/** A statement the host refused, and what it says is wrong with it and where. */
export const refusal = (message: string, line: number, column: number): GraphStatementResult => ({
  envelopeVersion: 0,
  envelope: null,
  diagnostic: { message, line, column },
  skipped: [],
});

/** What the history of the connection holds: the kinds, relationships and label keys of the invented widgets. */
export const catalogOf = (over: Partial<GraphCatalogResult> = {}): GraphCatalogResult => ({
  types: [
    { name: 'widgets', count: 12 },
    { name: 'sprockets', count: 3 },
  ],
  relationships: [
    { name: 'owns', count: 9 },
    { name: 'runs_on', count: 2 },
  ],
  labelKeys: [{ name: 'app', count: 10 }],
  coverage: COMPLETE,
  truncation: { truncated: false, causes: [] },
  ...over,
});

/** The plugin's catalog as a test holds it: the port the page reads through, and each call to it, in order. */
export type FakeKinds = {
  readonly port: KindsPort;
  readonly calls: Array<
    Deferred<ReadonlyMap<string, string>> & { readonly plugin: string; readonly connection: string }
  >;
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
        const next = waiting
          .filter((timer) => timer.live && timer.due <= until)
          .sort((a, b) => a.due - b.due)[0];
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

export const connection = (
  key: string,
  state: HostConnection['state'] = 'connected',
  plugin = PLUGIN,
): HostConnection => ({
  plugin,
  key,
  name: key === CONNECTION ? 'North' : key,
  state,
  reason: undefined,
});

export function fakeConnections(initial: readonly HostConnection[] = [connection(CONNECTION)]) {
  let state: ConnectionsState = {
    loaded: true,
    read: new Set(initial.map(({ plugin }) => plugin)),
    failed: false,
    connections: initial,
  };
  const listeners = new Set<() => void>();
  /** The starts the page asked for, each ended by the test with what the host answered. */
  const starts: Array<{
    readonly plugin: string;
    readonly key: string;
    readonly end: (outcome: ConnectOutcome) => void;
  }> = [];
  /** The starts the page made that no person pressed for (`startUnasked`), ended the same way. */
  const unasked: typeof starts = [];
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
      startUnasked: async (plugin: string, key: string) =>
        new Promise<ConnectOutcome>((resolve) => {
          unasked.push({ plugin, key, end: resolve });
        }),
    },
    starts,
    unasked,
    set: (next: Partial<ConnectionsState>) => {
      state = { ...state, ...next };
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

export function fakeRecorded(
  initial: ReadonlyArray<{ readonly plugin: string; readonly connection: string }> = [
    { plugin: PLUGIN, connection: CONNECTION },
  ],
  on = true,
  mode: RecordedState['mode'] = 'chosen',
) {
  let state: RecordedState = recordedState(initial, { on, mode });
  const listeners = new Set<() => void>();
  const written: Array<{
    readonly plugin: string;
    readonly connection: string;
    readonly on: boolean;
  }> = [];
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
      record: async (
        entry: { readonly plugin: string; readonly connection: string },
        on: boolean,
      ) => {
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

export const REQUEST: GraphRequest = {
  plugin: PLUGIN,
  connection: CONNECTION,
  resource: address('widgets', 'w1', [['region', 'checkout']]),
  at: undefined,
  depth: undefined,
  compare: undefined,
  view: 'explore',
};

/** The memory of a tab whose person chose Rings on both surfaces: a graph with no facts, which the feed's changes are applied to. A test of the default passes a memory of its own. */
export const CHOSE_RINGS = {
  projection: { layout: 'rings' },
  queryProjection: { layout: 'rings' },
};

/** A model over a fake host, with the route written to a list instead of a tab. */
export function world(
  options: {
    readonly params?: Record<string, Json>;
    readonly connections?: readonly HostConnection[];
    readonly recorded?: ReadonlyArray<{ readonly plugin: string; readonly connection: string }>;
    readonly historyOn?: boolean;
    readonly recordMode?: RecordedState['mode'];
    readonly memory?: unknown;
    readonly nowMs?: number;
    readonly window?: WindowMemory;
    readonly explain?: HistoryPort['explain'];
    readonly authority?: GraphModelDeps['authority'];
  } = {},
) {
  const host = createGraphDouble();
  const kinds = fakeKinds();
  const connections = fakeConnections(options.connections);
  const recorded = fakeRecorded(options.recorded, options.historyOn, options.recordMode);
  const memory = fakeMemory(options.memory ?? CHOSE_RINGS);
  const shared = options.window ?? createWindowMemory();
  let now = options.nowMs ?? 1_700_000_000_000;
  let monotonic = 0;
  const start = { now, monotonic };
  const timers = fakeTimers((elapsed) => {
    now = start.now + elapsed;
    monotonic = start.monotonic + elapsed;
  });
  const routes: Array<{ readonly params: Record<string, Json>; readonly how: 'replace' | 'push' }> =
    [];
  const deps: GraphModelDeps = {
    history:
      options.explain === undefined ? host.reads : { ...host.reads, explain: options.explain },
    ...(options.authority === undefined ? {} : { authority: options.authority }),
    kinds: kinds.port,
    connections: connections.source,
    recorded: recorded.source,
    writeRoute: (params, how) => {
      routes.push({ params, how });
    },
    memory,
    clock: { now: () => now, tick: () => monotonic },
    timers: timers.timers,
    window: shared,
  };
  const params = options.params ?? paramsOf(REQUEST);
  const model: GraphModel = createGraphModel(deps, params);
  // The page binds what the model follows and tells it what the bindings say; a model with no page is played one by the double of the host, which says what the test says of each binding and nothing else.
  host.bindings.drive(model);
  return {
    model,
    host,
    kinds,
    connections,
    recorded,
    memory,
    window: shared,
    timers,
    bindings: host.bindings,
    /** The host's word that what the page follows changed (`BindingsDouble.signal`). */
    signal: host.bindings.signal,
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
export async function refuse(
  host: GraphDouble,
  call: { readonly reject: (error: unknown) => void } | undefined,
  error: unknown,
  said?: GraphHistoryInfo,
): Promise<void> {
  call?.reject(error);
  await settle();
  host.calls.info.at(-1)?.resolve(said ?? host.said() ?? info());
  await settle();
}

export type World = ReturnType<typeof world>;

/** A page that is attached and has been answered what the connection records, so that its first neighbourhood read is in flight. */
export async function opened(
  options: Parameters<typeof world>[0] = {},
  answer: GraphHistoryInfo = info(),
): Promise<World & { readonly detach: () => void }> {
  const made = world(options);
  const detach = made.attach();
  made.host.calls.info[0]?.resolve(answer);
  await settle();
  return { ...made, detach };
}

/** The same, and the neighbourhood answered with `read`. */
export async function drawn(
  read: GraphNeighbourhood,
  options: Parameters<typeof world>[0] = {},
): Promise<World & { readonly detach: () => void }> {
  const made = await opened(options);
  made.host.calls.neighbourhood[0]?.resolve(read);
  await settle();
  return made;
}

/** jsdom has no `showModal` or `close`, which the Legend sheet uses: stand-ins that set and remove the attribute, as the markup would. The top layer, Tab wrapping and Escape belong to a real engine. */
export function installDialog(): void {
  const proto = HTMLDialogElement.prototype as unknown as {
    showModal?: () => void;
    close?: () => void;
  };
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
const JOINS_COLUMNS: ReadonlyArray<readonly [string, string]> = [
  ['type', 'string'],
  ['src_kind', 'string'],
  ['dst_kind', 'string'],
  ['inverse', 'bool'],
  ['count', 'integer'],
  ['exact', 'bool'],
];

/**
 * What the history answers to the statement that reads how the kinds are joined: a row for each sense that the relationships of a pair are stored in (`inverse`: `false` from the kind that holds the relationship to the kind it names, `true` the other way, `null` when the history
 * does not know), with how many there are and whether that is all of them. `over.meta` says what else of the answer: `{ truncated: ['scan'] }` when the history stopped looking before it knew the sense of some.
 */
export const joinsAnswer = (
  rows: ReadonlyArray<
    readonly [
      type: string,
      from: string,
      to: string,
      inverse: boolean | null,
      count: number,
      exact?: boolean,
    ]
  >,
  over: Parameters<typeof answerRows>[2] = {},
): GraphStatementResult =>
  answerRows(
    JOINS_COLUMNS,
    rows.map(([type, from, to, inverse, count, exact = true]) => [
      { string: type },
      { string: from },
      { string: to },
      inverse === null ? null : { bool: inverse },
      { int: count },
      { bool: exact },
    ]),
    over,
  );
