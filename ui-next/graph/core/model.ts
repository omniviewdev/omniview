import { bucketMinutesFor, changeDensityOf, changeTimes, instantFromMillis, instantOf, isRangePresetValue, observedBandsOf, parseInstant, presetInForce, presetRange, presetsForRecord, undatedChangeTimes } from '@omniviewdev/kit';
import type { GraphHistoryChanges, GraphHistoryChangesRequest, GraphHistoryFindRequest, GraphHistoryInfo, GraphHistoryMatches, GraphHistoryNeighbourhoodRequest, GraphHistoryRequest, GraphHistoryVersions, ResourceAddress } from '@omniviewdev/runtime/models';
import { coverageUnitsOf } from '@omniviewdev/runtime/ui/v1';
import type { PageMemory } from '../../page';
import type { ConnectionsStore, HostConnection } from '../../plugins/host/connections';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import type { Json, Params } from '../../shell/core/tabs/types';
import { addressKeyOf, MAX_DEPTH, paramsOf, requestOf, sameRequest, type GraphRequest, type IgnoredParam } from '../route';
import { detailsOf, inspectEdge, inspectNode, type Details, type EdgeInspector, type NodeInspector } from './inspector';
import { cancellable, createLane, type Cancellable } from './lane';
import { problemOf, type Problem } from './problem';
import { sceneOf, type Scene } from './scene';
import type { ZoneMode } from './time';
import type {
  Access,
  AxisView,
  Choice,
  ConnectionsView,
  FinderMore,
  FinderResults,
  FinderType,
  FinderView,
  Found,
  GraphView,
  HistoryPort,
  KindsPort,
  Selection,
  Timers,
  UiState,
} from './types';

// The model of one Graph tab: framework-free, one per page instance, and everything the page decides. React reads it with `useSyncExternalStore` (`getSnapshot`, `subscribe`) and draws the answers.
//
// WHAT IT HOLDS. The REQUEST (connection, resource, instant, depth) is the route's: it is the model's source of truth for what is shown, mirrored into the tab's route when the person changes it (`writeRoute`) and adopted from the route when
// the route changes some other way (`setRoute`: Back, Forward, a link). What the person chose that is not the route's (the filters, the view, the zone, the range, whether the axis shows) is the UI state, kept in the tab's memory.
//
// HOW IT READS. Each thing it reads has a lane (`lane.ts`): one read in flight, a new one ends the one before it, and an answer that arrives for a read that was ended is dropped. After every change `sync` compares what the state wants read with
// what each lane last started, and starts what differs; a read that failed is not started again until the person asks (`retry`), so nothing loops. The reads: the access (`Info`: is the history on for the connection, and what it records), the
// names of the types (the plugin's catalog), the neighbourhood, the coverage and the changes for the axis, the versions of the selected resource, and the finder.
//
// FOLLOWING LIVE. The host has no event for a change that was recorded (plan slice 3.3), so a graph that shows now is read again every `FOLLOW_MS`. Recorded changes reach a read in batches, so asking faster would mostly read what it just read.
// While the host has not named the connection's environment yet (recording was turned on a moment ago) the access is asked again every `STARTING_MS`.

/** How often the page's clock runs. */
export const TICK_MS = 5_000;
/** How often a graph that shows now is read again: the least interval, in milliseconds. */
export const FOLLOW_MS = 30_000;
/** How often the access is asked again while the history is starting. */
export const STARTING_MS = TICK_MS;
/** How long typing in the finder rests before it reads. */
export const FIND_REST_MS = 250;
/** The page size of the finder, and the most matches it lists: past that the person narrows the name. */
export const FIND_PAGE = 50;
export const FIND_MOST = 500;
/** The most resources a neighbourhood holds: the history's own bound. */
export const MAX_NODES = 250;
/** The page size of the changes read, and how many pages the density reads: at most this many changes are looked through. */
export const CHANGES_PAGE = 1_000;
export const CHANGES_PAGES = 4;
/** The depth the page uses when neither the route nor the history says one. */
const FALLBACK_DEPTH = 2;

export type GraphSnapshot = {
  readonly request: GraphRequest;
  readonly ignored: readonly IgnoredParam[];
  /** The steps around the resource that are read: the route's, else the person's setting. */
  readonly depth: number;
  readonly connections: ConnectionsView;
  readonly access: Access;
  /** Recording is being turned on from the page, and what came of it when it did not work. */
  readonly turningOn: { readonly busy: boolean; readonly failed: boolean };
  readonly kindName: (type: string) => string;
  readonly graph: GraphView;
  readonly scene: Scene | undefined;
  readonly axis: AxisView;
  readonly selection: Selection;
  readonly inspector: NodeInspector | EdgeInspector | undefined;
  readonly details: Details | undefined;
  readonly finder: FinderView;
  readonly ui: UiState;
  /** The page's now, as an instant: the clock when the range of the axis was last decided. */
  readonly now: string;
  /** The graph shows now and is read again on a timer. */
  readonly following: boolean;
};

export type GraphModelDeps = {
  readonly history: HistoryPort;
  /** The names of the kinds of a connection: its plugin's catalog. */
  readonly kinds: KindsPort;
  /** The window's connections. Absent: a window with no connection API, which offers none. */
  readonly connections: Pick<ConnectionsStore, 'getSnapshot' | 'subscribe'> | undefined;
  readonly recorded: Pick<RecordedStore, 'getSnapshot' | 'subscribe' | 'record'>;
  /** Writes what the person changed into the tab's route: `replace` keeps the history entry, `push` makes a new one. */
  readonly writeRoute: (params: Record<string, Json>, how: 'replace' | 'push') => void;
  readonly memory: PageMemory;
  /** The wall clock, and a monotonic one for timing a read, both in milliseconds. */
  readonly clock: { readonly now: () => number; readonly tick: () => number };
  readonly timers: Timers;
};

export type GraphModel = {
  readonly getSnapshot: () => GraphSnapshot;
  readonly subscribe: (listener: () => void) => () => void;
  /** Starts what the model runs on: the window's stores, and the timers. The reads begin. The function it answers stops them all and ends every read in flight: a page that is hidden holds none. */
  readonly attach: () => () => void;
  /** The tab's route changed: adopts it when it is not what the model already shows. */
  readonly setRoute: (params: Params) => void;
  readonly chooseConnection: (plugin: string, key: string) => void;
  readonly centreOn: (address: ResourceAddress) => void;
  /** Shows the graph as of an instant, or now (`'live'`). */
  readonly setInstant: (at: string | 'live') => void;
  readonly setDepth: (depth: number) => void;
  readonly select: (selection: Selection) => void;
  /** Clears the selection when it is of that kind, and leaves it when it is not: the canvas says "no connection selected" as it selects a node, and that must not end the selection it just asked for. */
  readonly deselect: (kind: 'node' | 'edge') => void;
  readonly setView: (view: UiState['view']) => void;
  readonly toggleKind: (type: string) => void;
  readonly toggleRelationship: (type: string) => void;
  readonly setShowRemoved: (show: boolean) => void;
  readonly setAxisHidden: (hidden: boolean) => void;
  readonly setZone: (zone: ZoneMode) => void;
  readonly setPreset: (preset: UiState['preset']) => void;
  readonly setFinderType: (type: string) => void;
  readonly setFinderText: (text: string) => void;
  /** Asks for the next page of what the finder found: its matches are added to the list. */
  readonly findMore: () => void;
  /** Asks again for what failed: `access`, `graph`, `coverage`, `changes`, `details` or `finder`. */
  readonly retry: (what: 'access' | 'graph' | 'coverage' | 'changes' | 'details' | 'finder') => void;
  /** Turns recording on for the connection the page is about, and reads again. */
  readonly turnOn: () => Promise<void>;
};

// The range opens on the last week: a day of history is often a handful of bars, and everything is as many as the history holds (the density reads a bounded number of changes), so the week is the range that is read the same in a young history and an old one.
const DEFAULT_UI: UiState = Object.freeze({ view: 'graph', hiddenKinds: [], hiddenRelationships: [], showRemoved: true, axisHidden: false, zone: 'local', preset: '7d', finderType: undefined });

const isStrings = (value: unknown): value is string[] => Array.isArray(value) && value.every((item) => typeof item === 'string');

/** What the tab's memory held, as far as it is what this model wrote: a part of another shape is the default. */
function uiOf(held: unknown): { readonly ui: UiState; readonly selection: Selection } {
  const memory = typeof held === 'object' && held !== null ? (held as Record<string, unknown>) : {};
  const selection = memory.selection;
  const kept = typeof selection === 'object' && selection !== null ? (selection as Record<string, unknown>) : undefined;
  return {
    ui: {
      view: memory.view === 'list' ? 'list' : 'graph',
      hiddenKinds: isStrings(memory.hiddenKinds) ? memory.hiddenKinds : [],
      hiddenRelationships: isStrings(memory.hiddenRelationships) ? memory.hiddenRelationships : [],
      showRemoved: memory.showRemoved !== false,
      axisHidden: memory.axisHidden === true,
      zone: memory.zone === 'utc' ? 'utc' : 'local',
      preset: isRangePresetValue(memory.preset) ? memory.preset : DEFAULT_UI.preset,
      finderType: typeof memory.finderType === 'string' ? memory.finderType : undefined,
    },
    selection: (kept?.kind === 'node' || kept?.kind === 'edge') && typeof kept.id === 'string' ? { kind: kept.kind, id: kept.id } : undefined,
  };
}

/** Two reads in flight as one that can be cancelled. */
function both<A, B>(first: Cancellable<A>, second: Cancellable<B>): Cancellable<readonly [A, B]> {
  return cancellable(Promise.all([first, second]), () => {
    first.cancel();
    second.cancel();
  });
}

/** The versions of a resource at an instant, and for one that is gone the newest it has: two reads as one, or the first alone. */
function versionsRead(history: HistoryPort, at: GraphHistoryRequest, newest: GraphHistoryRequest | undefined): Cancellable<readonly [GraphHistoryVersions, GraphHistoryVersions | undefined]> {
  const first = history.history(at);
  if (newest !== undefined) {
    return both(first, history.history(newest));
  }

  return cancellable(Promise.resolve(first).then((versions) => [versions, undefined] as const), () => {
    first.cancel();
  });
}

type ChangesRead = { readonly pages: readonly GraphHistoryChanges[]; readonly cut: boolean };

/** The changes of a window, a page at a time, up to a few pages: it says whether it left some out. */
function readChanges(history: HistoryPort, base: GraphHistoryChangesRequest, pages: number): Cancellable<ChangesRead> {
  let ended = false;
  let current: Cancellable<GraphHistoryChanges> | undefined;
  const promise = (async (): Promise<ChangesRead> => {
    const read: GraphHistoryChanges[] = [];
    let cursor = '';
    for (let page = 0; page < pages; page += 1) {
      current = history.changes({ ...base, cursor });
      const answer = await current;
      read.push(answer);
      if (answer.next === '') {
        // A page with no next that the history itself cut (at its own bound) is cut all the same.
        return { pages: read, cut: answer.truncation.truncated && answer.truncation.causes.includes('rows') };
      }

      if (ended) {
        break;
      }

      cursor = answer.next;
    }

    return { pages: read, cut: true };
  })();
  return cancellable(promise, () => {
    ended = true;
    current?.cancel();
  });
}

const connectionKey = (request: GraphRequest): string => JSON.stringify([request.plugin, request.connection]);

const namesOf = (types: ReadonlyMap<string, string>): ((type: string) => string) => (type) => types.get(type) ?? type;

/** What is left of a find after a page: nothing when the history gave no cursor, and no more is offered when the list holds as many matches as it lists at most. */
const moreOf = (next: string, listed: number): FinderMore => (next === '' ? { kind: 'end' } : listed >= FIND_MOST ? { kind: 'limit' } : { kind: 'available' });

/** The matches of a page, as the finder lists them: the address a route holds, the host's key for it and how it stands now. */
const foundOf = (page: GraphHistoryMatches): Found[] => page.matches.map((match) => ({ address: match.resource.reference.address, addressKey: match.resource.addressKey, state: match.state }));

export function createGraphModel(deps: GraphModelDeps, params: Params): GraphModel {
  const { history, kinds, connections, recorded, writeRoute, memory, clock, timers } = deps;
  const listeners = new Set<() => void>();
  const first = requestOf(params);
  const remembered = uiOf(memory.read());

  // ---- State ----
  let request = first.request;
  let ignored = first.ignored;
  let ui = remembered.ui;
  let selection = remembered.selection;
  let nowMs = clock.now();
  let info: { readonly kind: 'idle' } | { readonly kind: 'loading' } | { readonly kind: 'ready'; readonly value: GraphHistoryInfo } | { readonly kind: 'failed'; readonly problem: Problem } = { kind: 'idle' };
  let kindNames: ReadonlyMap<string, string> = new Map();
  let graph: GraphView = { kind: 'idle' };
  let coverage: { readonly state: AxisView['coverage']; readonly bands: AxisView['bands']; readonly unitsCut: boolean } = { state: 'idle', bands: undefined, unitsCut: false };
  let changes: { readonly state: AxisView['changes']; readonly times: readonly bigint[]; readonly undated: readonly bigint[]; readonly cut: boolean; readonly scanCut: boolean; readonly range: string } = { state: 'idle', times: [], undated: [], cut: false, scanCut: false, range: '' };
  let details: Details | undefined;
  let finderText = '';
  let finderQuery = '';
  let finderResults: FinderResults = { kind: 'idle' };
  /** What the finder's list is of, apart from the page and the retries: another search starts the list again, and the next page of the same one is added to it. */
  let finderBase = '';
  /** The cursor of the page the finder asks for (empty: the first), and the one the last page gave for the page after it. */
  let finderCursor = '';
  let finderNext = '';
  let turningOn = { busy: false, failed: false };

  // Counters that make a read ask again for what is otherwise the same: a refresh while following live, and a retry of a failure.
  let refreshes = 0;
  const retries = { access: 0, graph: 0, coverage: 0, changes: 0, details: 0, finder: 0 };
  /** What the last graph read was for, apart from refreshes: a read for the same base that is asked again keeps drawing the last answer while it runs. */
  let graphBase = '';
  let tick = 0;

  // ---- Lanes ----
  const infoLane = createLane((asked: { readonly pluginID: string; readonly connection: string }) => history.info({ pluginID: asked.pluginID, route: { connection: asked.connection } }));
  const kindsLane = createLane((asked: { readonly plugin: string; readonly connection: string }) => kinds(asked.plugin, asked.connection));
  const graphLane = createLane((asked: GraphHistoryNeighbourhoodRequest) => history.neighbourhood(asked));
  const coverageLane = createLane((asked: Parameters<HistoryPort['coverage']>[0]) => history.coverage(asked));
  const changesLane = createLane((asked: GraphHistoryChangesRequest) => readChanges(history, asked, CHANGES_PAGES));
  const detailsLane = createLane((asked: { readonly at: GraphHistoryRequest; readonly newest: GraphHistoryRequest | undefined }) => versionsRead(history, asked.at, asked.newest));
  const findLane = createLane((asked: GraphHistoryFindRequest) => history.find(asked));
  let findRest: (() => void) | undefined;

  // ---- Derived ----
  const setupFor = (): ConnectionsView => {
    if (connections === undefined) {
      return { kind: 'failed' };
    }

    const known = connections.getSnapshot();
    const list = recorded.getSnapshot();
    if (list.phase === 'failed' || (known.loaded && known.failed && known.connections.length === 0)) {
      return { kind: 'failed' };
    }

    if (list.phase === 'loading' || !known.loaded) {
      return { kind: 'loading' };
    }

    const isRecorded = (connection: HostConnection): boolean => list.recorded.some((entry) => entry.plugin === connection.plugin && entry.connection === connection.key);
    const choices = known.connections.map((connection): Choice => ({ plugin: connection.plugin, key: connection.key, name: connection.name, connected: connection.state === 'connected', recorded: isRecorded(connection) }));
    const current = choices.find((choice) => choice.plugin === request.plugin && choice.key === request.connection);
    return { kind: 'ready', choices, current, recordedCount: list.recorded.length };
  };

  const candidates = (view: ConnectionsView): readonly Choice[] => (view.kind === 'ready' ? view.choices.filter((choice) => choice.recorded && choice.connected) : []);

  const accessOf = (view: ConnectionsView): Access => {
    if (request.connection === '') {
      if (view.kind === 'loading') {
        return { kind: 'loading' };
      }

      if (view.kind === 'failed') {
        return { kind: 'none', why: 'unreadable' };
      }

      const open = candidates(view);
      return open.length > 1 ? { kind: 'choose' } : open.length === 1 ? { kind: 'loading' } : { kind: 'none', why: view.recordedCount === 0 ? 'nothing-recorded' : 'none-connected' };
    }

    if (info.kind === 'failed') {
      return { kind: 'failed', problem: info.problem };
    }

    if (info.kind !== 'ready') {
      return { kind: 'loading' };
    }

    const { value } = info;
    if (!value.available) {
      // graph-history: remove at publication
      return value.reason === 'off' ? { kind: 'off' } : { kind: 'unavailable', reason: value.reason === 'notInBuild' ? 'notInBuild' : 'file' };
    }

    const { recording } = value;
    if (!recording?.connected) {
      return { kind: 'not-connected' };
    }

    if (!recording.environment) {
      // No environment is named until a kind is recorded: when every kind the host planned is one it will not record, none ever will be, and waiting for it would be a dead end.
      const refused = recording.types.length > 0 && recording.types.every((type) => type.state === 'noEnvironment' || type.state === 'overLimit' || type.state === 'unsupportedScope');
      return refused ? { kind: 'unrecordable', recording } : { kind: 'starting' };
    }

    return { kind: 'ready', recording, historyStart: value.historyStart, depth: value.neighbourhoodDepth >= 1 ? Math.min(MAX_DEPTH, value.neighbourhoodDepth) : FALLBACK_DEPTH };
  };

  const depthOf = (access: Access): number => request.depth ?? (access.kind === 'ready' ? access.depth : FALLBACK_DEPTH);

  const instantNow = (): string => instantFromMillis(nowMs);

  const rangeNow = (access: Access) => {
    const start = access.kind === 'ready' ? parseInstant(access.historyStart) : undefined;
    const now = parseInstant(instantNow()) ?? 0n;
    return presetRange(ui.preset, now, start);
  };

  // ---- Snapshots ----
  let cached: GraphSnapshot | undefined;
  let scene: { readonly read: unknown; readonly hiddenKinds: UiState['hiddenKinds']; readonly hiddenRelationships: UiState['hiddenRelationships']; readonly showRemoved: boolean; readonly names: ReadonlyMap<string, string>; readonly value: Scene } | undefined;

  const sceneNow = (): Scene | undefined => {
    if (graph.kind !== 'ready') {
      return undefined;
    }

    const read = graph.data.read;
    if (scene?.read === read && scene.hiddenKinds === ui.hiddenKinds && scene.hiddenRelationships === ui.hiddenRelationships && scene.showRemoved === ui.showRemoved && scene.names === kindNames) {
      return scene.value;
    }

    const value = sceneOf(read, { hiddenKinds: new Set(ui.hiddenKinds), hiddenRelationships: new Set(ui.hiddenRelationships), showRemoved: ui.showRemoved, kindName: namesOf(kindNames) });
    scene = { read, hiddenKinds: ui.hiddenKinds, hiddenRelationships: ui.hiddenRelationships, showRemoved: ui.showRemoved, names: kindNames, value };
    return value;
  };

  const finderOf = (access: Access): FinderView => {
    const types: FinderType[] = access.kind === 'ready'
      ? access.recording.types.filter((type) => type.state === 'recording' || type.state === 'starting' || type.state === 'interrupted' || type.state === 'stopped').map((type) => ({ id: type.type, label: namesOf(kindNames)(type.type), partial: type.partial })).sort((a, b) => a.label.localeCompare(b.label))
      : [];
    const chosen = ui.finderType !== undefined && types.some((type) => type.id === ui.finderType) ? ui.finderType : undefined;
    return { types, type: chosen, text: finderText, results: finderResults };
  };

  const build = (): GraphSnapshot => {
    const view = setupFor();
    const access = accessOf(view);
    const now = sceneNow();
    const nowInstant = instantNow();
    const range = rangeNow(access);
    const span = (parseInstant(range.to) ?? 0n) - (parseInstant(range.from) ?? 0n);
    const minutes = bucketMinutesFor(span);
    const historyStart = access.kind === 'ready' ? parseInstant(access.historyStart) : undefined;
    const presets = presetsForRecord(parseInstant(nowInstant) ?? 0n, historyStart);
    const chosen = selection;
    const node = chosen?.kind === 'node' && now !== undefined ? inspectNode(now, chosen.id) : undefined;
    const edge = chosen?.kind === 'edge' && now !== undefined ? inspectEdge(now, chosen.id) : undefined;
    return {
      request,
      ignored,
      depth: depthOf(access),
      connections: view,
      access,
      turningOn,
      kindName: namesOf(kindNames),
      graph,
      scene: now,
      axis: {
        range,
        bucketMinutes: minutes,
        bands: coverage.bands,
        coverage: coverage.state,
        unitsCut: coverage.unitsCut,
        density: changes.state === 'ready' ? changeDensityOf(changes.times, range, minutes, changes.undated) : undefined,
        changes: changes.state,
        changesCut: changes.cut,
        changesScanCut: changes.scanCut,
        changeTimes: changes.times,
        presets,
        preset: presetInForce(ui.preset, presets),
      },
      selection: node === undefined && edge === undefined ? undefined : chosen,
      inspector: node ?? edge,
      details: node === undefined ? undefined : details,
      finder: finderOf(access),
      ui,
      now: nowInstant,
      following: request.at === undefined && access.kind === 'ready' && request.resource !== undefined,
    };
  };

  const emit = (): void => {
    cached = undefined;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const remember = (): void => {
    memory.write({ ...ui, selection });
  };

  // ---- Reads ----
  const syncInfo = (view: ConnectionsView): void => {
    if (request.connection === '') {
      infoLane.stop();
      if (info.kind !== 'idle') {
        info = { kind: 'idle' };
      }

      return;
    }

    const choice = view.kind === 'ready' ? view.current : undefined;
    const key = JSON.stringify([request.plugin, request.connection, choice?.connected ?? null, choice?.recorded ?? null, retries.access]);
    if (infoLane.key() === key) {
      return;
    }

    // A first answer for a connection is waited for; a new one for the same connection (it connected, or recording was turned on) leaves the last answer in place until it comes.
    if (info.kind !== 'ready') {
      info = { kind: 'loading' };
    }

    infoLane.start(key, { pluginID: request.plugin, connection: request.connection }, (outcome) => {
      info = outcome.ok ? { kind: 'ready', value: outcome.answer } : { kind: 'failed', problem: problemOf(outcome.error) };
      sync();
      emit();
    });
  };

  const syncKinds = (access: Access): void => {
    if (access.kind !== 'ready' && access.kind !== 'unrecordable') {
      kindsLane.stop();
      return;
    }

    const key = connectionKey(request);
    if (kindsLane.key() === key) {
      return;
    }

    kindsLane.start(key, { plugin: request.plugin, connection: request.connection }, (outcome) => {
      // The names are for reading: a catalog that cannot be read leaves each type under its own token, and nothing else is lost.
      kindNames = outcome.ok ? outcome.answer : new Map();
      emit();
    });
  };

  const neighbourhoodRequest = (access: Access): GraphHistoryNeighbourhoodRequest | undefined =>
    request.resource === undefined || access.kind !== 'ready'
      ? undefined
      : { target: { pluginID: request.plugin, route: { connection: request.connection }, reference: { address: request.resource } }, at: request.at ?? '', up: depthOf(access), down: depthOf(access), relationships: [], maxNodes: MAX_NODES };

  const syncGraph = (access: Access): void => {
    const asked = neighbourhoodRequest(access);
    if (asked === undefined) {
      graphLane.stop();
      graph = { kind: 'idle' };
      graphBase = '';
      return;
    }

    const base = JSON.stringify([request.plugin, request.connection, request.resource === undefined ? '' : addressKeyOf(request.resource), request.at ?? null, depthOf(access), retries.graph]);
    const key = JSON.stringify([base, refreshes]);
    if (graphLane.key() === key) {
      return;
    }

    const refreshing = base === graphBase && graph.kind === 'ready';
    const was = graph;
    graphBase = base;
    graph = refreshing && was.kind === 'ready' ? { ...was, refreshing: true } : { kind: 'loading' };
    const at = request.at;
    const began = clock.tick();
    graphLane.start(key, asked, (outcome) => {
      if (outcome.ok) {
        graph = { kind: 'ready', data: { read: outcome.answer, at, readMs: Math.max(0, Math.round(clock.tick() - began)), readAt: instantFromMillis(clock.now()) }, refreshing: false, stale: undefined };
      } else {
        const problem = problemOf(outcome.error);
        graph = refreshing && was.kind === 'ready' ? { ...was, refreshing: false, stale: problem } : problem.kind === 'not-found' ? { kind: 'absent', problem } : { kind: 'failed', problem };
      }

      sync();
      emit();
    });
  };

  const syncAxis = (access: Access): void => {
    if (access.kind !== 'ready' || request.resource === undefined) {
      coverageLane.stop();
      changesLane.stop();
      coverage = { state: 'idle', bands: undefined, unitsCut: false };
      changes = { state: 'idle', times: [], undated: [], cut: false, scanCut: false, range: '' };
      return;
    }

    const range = rangeNow(access);
    const rangeKey = JSON.stringify([range.from, range.to]);
    const depth = depthOf(access);
    const target = { pluginID: request.plugin, route: { connection: request.connection } };

    const changesKey = JSON.stringify([request.plugin, request.connection, addressKeyOf(request.resource), depth, rangeKey, retries.changes, refreshes]);
    if (changesLane.key() !== changesKey) {
      // Another range or resource is not answered with the last one's bars; a read of the same range again (following live) keeps them until it answers.
      const same = changes.range === rangeKey && changes.state !== 'idle';
      changes = same ? { ...changes, state: 'loading' } : { state: 'loading', times: [], undated: [], cut: false, scanCut: false, range: rangeKey };
      changesLane.start(changesKey, { target: { ...target, reference: { address: request.resource } }, up: depth, down: depth, relationships: [], from: range.from, to: range.to, limit: CHANGES_PAGE, cursor: '' }, (outcome) => {
        changes = outcome.ok
          ? { state: 'ready', times: changeTimes(outcome.answer.pages), undated: undatedChangeTimes(outcome.answer.pages), cut: outcome.answer.cut, scanCut: outcome.answer.pages.some((page) => page.truncation.causes.includes('scan')), range: rangeKey }
          : { state: 'failed', times: [], undated: [], cut: false, scanCut: false, range: rangeKey };
        emit();
      });
    }

    // The populations in view come from the neighbourhood once it is read: the kinds and scopes of what is drawn. Until then, and when it could not be read, the resource's own population stands for them, so the axis can be used to move to a time
    // when the resource was there.
    const { units, cut } = coverageUnitsOf(graph.kind === 'ready' ? graph.data.read.nodes.map((node) => node.resource.reference.address) : [request.resource]);
    const coverageKey = JSON.stringify([request.plugin, request.connection, rangeKey, units, retries.coverage, refreshes]);
    if (coverageLane.key() !== coverageKey) {
      coverage = { state: 'loading', bands: coverage.bands, unitsCut: cut };
      coverageLane.start(coverageKey, { target, units, from: range.from, to: range.to }, (outcome) => {
        if (!outcome.ok) {
          coverage = { state: 'failed', bands: undefined, unitsCut: cut };
        } else {
          const bands = observedBandsOf({ coverage: outcome.answer, range, recordStart: parseInstant(access.historyStart), kindName: namesOf(kindNames) });
          coverage = bands === undefined && outcome.answer.truncation.truncated ? { state: 'too-many-gaps', bands: undefined, unitsCut: cut } : { state: 'ready', bands, unitsCut: cut };
        }

        emit();
      });
    }
  };

  /** A selection that is no longer drawn (another read, a filter that left it out) is no selection. */
  const syncSelection = (): void => {
    const now = sceneNow();
    if (graph.kind === 'ready' && selection !== undefined && now !== undefined && !(selection.kind === 'node' ? now.nodes.some((node) => node.id === selection?.id) : now.edges.some((edge) => edge.id === selection?.id))) {
      selection = undefined;
      remember();
    }
  };

  const syncDetails = (access: Access): void => {
    const now = sceneNow();
    const picked = selection?.kind === 'node' && now !== undefined ? now.byId.get(selection.id) : undefined;
    if (access.kind !== 'ready' || picked === undefined || graph.kind !== 'ready') {
      detailsLane.stop();
      details = undefined;
      return;
    }

    const at = graph.data.at;
    const key = JSON.stringify([request.plugin, request.connection, picked.id, at ?? null, picked.state, retries.details, graph.data.readAt]);
    if (detailsLane.key() === key) {
      return;
    }

    const point = at === undefined ? undefined : parseInstant(at);
    const target = { pluginID: request.plugin, route: { connection: request.connection }, reference: picked.resource.reference };
    details = { kind: 'loading' };
    detailsLane.start(key, { at: { target, ...(point === undefined ? {} : { to: instantOf(point + 1n) }), limit: 1 }, newest: picked.state === 'live' ? undefined : { target, limit: 1 } }, (outcome) => {
      if (!outcome.ok) {
        details = { kind: 'failed' };
      } else {
        const [versions, newest] = outcome.answer;
        details = detailsOf(at, versions.versions, newest?.versions[0], [versions, newest].some((read) => read?.truncation.causes.includes('scan') === true));
      }

      emit();
    });
  };

  const syncFinder = (access: Access): void => {
    const type = finderOf(access).type;
    if (type === undefined) {
      findLane.stop();
      finderResults = { kind: 'idle' };
      finderBase = '';
      finderCursor = '';
      return;
    }

    // The list is of one search: the connection, the kind, the start of the name and the time. Another search starts it again; the next page of the same one is added to it.
    const base = JSON.stringify([request.plugin, request.connection, type, finderQuery, request.at ?? null]);
    if (base !== finderBase) {
      finderBase = base;
      finderCursor = '';
    }

    const key = JSON.stringify([base, finderCursor, retries.finder]);
    if (findLane.key() === key) {
      return;
    }

    const before = finderCursor !== '' && finderResults.kind === 'ready' ? finderResults : undefined;
    finderResults = before === undefined ? { kind: 'loading' } : { ...before, more: { kind: 'reading' } };
    findLane.start(key, { target: { pluginID: request.plugin, route: { connection: request.connection } }, type, prefix: finderQuery, at: request.at ?? '', limit: FIND_PAGE, cursor: finderCursor }, (outcome) => {
      if (outcome.ok) {
        const found = [...(before?.found ?? []), ...foundOf(outcome.answer)];
        finderNext = outcome.answer.next;
        finderResults = { kind: 'ready', found, more: moreOf(outcome.answer.next, found.length), coverage: outcome.answer.coverage, scanCut: outcome.answer.truncation.causes.includes('scan') };
      } else {
        const problem = problemOf(outcome.error);
        finderResults = before === undefined ? { kind: 'failed', problem } : { ...before, more: { kind: 'failed', problem } };
      }

      emit();
    });
  };

  /** A window with one connection that records and is connected opens the page on it, as if the route had named it. */
  const adopt = (view: ConnectionsView): void => {
    if (request.connection !== '' || view.kind !== 'ready') {
      return;
    }

    const open = candidates(view);
    const only = open.length === 1 ? open[0] : undefined;
    if (only !== undefined) {
      request = { ...request, plugin: only.plugin, connection: only.key };
      writeRoute(paramsOf(request), 'replace');
    }
  };

  let attached = 0;

  function sync(): void {
    if (attached === 0) {
      return;
    }

    adopt(setupFor());
    const view = setupFor();
    syncInfo(view);
    const access = accessOf(view);
    syncKinds(access);
    syncGraph(access);
    syncSelection();
    syncAxis(access);
    syncDetails(access);
    syncFinder(access);
  }

  /** Forgets what was read for a connection when the page is about another: nothing of one connection is drawn in another. */
  const resetConnection = (): void => {
    for (const lane of [infoLane, kindsLane, graphLane, coverageLane, changesLane, detailsLane, findLane]) {
      lane.stop();
    }

    findRest?.();
    findRest = undefined;
    info = { kind: 'idle' };
    kindNames = new Map();
    graph = { kind: 'idle' };
    graphBase = '';
    coverage = { state: 'idle', bands: undefined, unitsCut: false };
    changes = { state: 'idle', times: [], undated: [], cut: false, scanCut: false, range: '' };
    details = undefined;
    finderResults = { kind: 'idle' };
    finderText = '';
    finderQuery = '';
    finderBase = '';
    finderCursor = '';
    finderNext = '';
    selection = undefined;
    turningOn = { busy: false, failed: false };
  };

  /** Makes `next` what the page shows, and tells the route when the person did it. */
  const move = (next: GraphRequest, how: 'replace' | 'push' | undefined): void => {
    if (sameRequest(next, request)) {
      return;
    }

    if (connectionKey(next) !== connectionKey(request)) {
      resetConnection();
    }

    request = next;
    if (how !== undefined) {
      writeRoute(paramsOf(request), how);
    }

    sync();
    emit();
  };

  const press = (change: (ui: UiState) => UiState): void => {
    ui = change(ui);
    remember();
    sync();
    emit();
  };

  const toggled = (list: readonly string[], item: string): readonly string[] => (list.includes(item) ? list.filter((held) => held !== item) : [...list, item]);

  const ticker = (): void => {
    tick += 1;
    const access = accessOf(setupFor());
    if (access.kind === 'starting' || access.kind === 'unrecordable') {
      retries.access += 1;
      sync();
      emit();
      return;
    }

    if (tick % (FOLLOW_MS / TICK_MS) === 0 && request.at === undefined && access.kind === 'ready' && request.resource !== undefined && graph.kind === 'ready' && !graphLane.busy()) {
      nowMs = clock.now();
      refreshes += 1;
      sync();
      emit();
    }
  };

  return {
    getSnapshot: () => {
      cached ??= build();
      return cached;
    },
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    attach: () => {
      attached += 1;
      const stops = [
        ...(connections === undefined ? [] : [connections.subscribe(() => {
          sync();
          emit();
        })]),
        recorded.subscribe(() => {
          sync();
          emit();
        }),
        timers.every(TICK_MS, ticker),
      ];
      // What was read while the page was away is not trusted: a page that comes back reads again, drawing the last answer until the new one comes.
      refreshes += 1;
      nowMs = clock.now();
      sync();
      emit();
      return () => {
        attached -= 1;
        for (const stop of stops) {
          stop();
        }

        for (const lane of [infoLane, kindsLane, graphLane, coverageLane, changesLane, detailsLane, findLane]) {
          lane.stop();
        }

        findRest?.();
        findRest = undefined;
      };
    },
    setRoute: (next) => {
      const read = requestOf(next);
      const same = sameRequest(read.request, request) && read.ignored.join() === ignored.join();
      if (same) {
        return;
      }

      ignored = read.ignored;
      if (sameRequest(read.request, request)) {
        emit();
        return;
      }

      move(read.request, undefined);
    },
    chooseConnection: (plugin, key) => {
      move({ plugin, connection: key, resource: undefined, at: undefined, depth: undefined }, 'push');
    },
    centreOn: (address) => {
      selection = undefined;
      move({ ...request, resource: address }, 'push');
    },
    setInstant: (at) => {
      nowMs = clock.now();
      move({ ...request, at: at === 'live' ? undefined : at }, 'replace');
    },
    setDepth: (depth) => {
      move({ ...request, depth: Math.min(MAX_DEPTH, Math.max(1, Math.round(depth))) }, 'replace');
    },
    select: (next) => {
      selection = next;
      remember();
      sync();
      emit();
    },
    deselect: (kind) => {
      if (selection?.kind === kind) {
        selection = undefined;
        remember();
        sync();
        emit();
      }
    },
    setView: (view) => {
      press((held) => ({ ...held, view }));
    },
    toggleKind: (type) => {
      press((held) => ({ ...held, hiddenKinds: toggled(held.hiddenKinds, type) }));
    },
    toggleRelationship: (type) => {
      press((held) => ({ ...held, hiddenRelationships: toggled(held.hiddenRelationships, type) }));
    },
    setShowRemoved: (show) => {
      press((held) => ({ ...held, showRemoved: show }));
    },
    setAxisHidden: (hidden) => {
      press((held) => ({ ...held, axisHidden: hidden }));
    },
    setZone: (zone) => {
      press((held) => ({ ...held, zone }));
    },
    setPreset: (preset) => {
      nowMs = clock.now();
      press((held) => ({ ...held, preset }));
    },
    setFinderType: (type) => {
      findRest?.();
      findRest = undefined;
      finderText = '';
      finderQuery = '';
      press((held) => ({ ...held, finderType: type }));
    },
    setFinderText: (text) => {
      finderText = text;
      findRest?.();
      findRest = timers.after(FIND_REST_MS, () => {
        findRest = undefined;
        finderQuery = text;
        sync();
        emit();
      });
      emit();
    },
    findMore: () => {
      if (finderResults.kind !== 'ready' || finderResults.more.kind !== 'available') {
        return;
      }

      finderCursor = finderNext;
      sync();
      emit();
    },
    retry: (what) => {
      retries[what] += 1;
      sync();
      emit();
    },
    turnOn: async () => {
      if (request.connection === '' || turningOn.busy) {
        return;
      }

      turningOn = { busy: true, failed: false };
      emit();
      try {
        await recorded.record({ plugin: request.plugin, connection: request.connection }, true);
        turningOn = { busy: false, failed: false };
      } catch {
        turningOn = { busy: false, failed: true };
      }

      retries.access += 1;
      sync();
      emit();
    },
  };
}
