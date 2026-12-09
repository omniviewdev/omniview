import { bucketMinutesFor, changeDensityOf, changeTimes, instantFromMillis, instantOf, isRangePresetValue, justBefore, observedBandsOf, parseInstant, presetInForce, presetRange, presetsForRecord, undatedChangeTimes, type CodeEditorMarker, type TimeSpan } from '@omniviewdev/kit';
import type { GraphHistoryCatalogRequest, GraphHistoryChanges, GraphHistoryChangesRequest, GraphHistoryDetails, GraphHistoryFindRequest, GraphHistoryInfo, GraphHistoryMatches, GraphHistoryNeighbourhoodRequest, GraphHistoryRequest, GraphHistoryStatementRequest, GraphHistoryVersion, GraphHistoryVersions } from '@omniviewdev/runtime/models';
import { coverageUnitsOf } from '@omniviewdev/runtime/ui/v1';
import type { GraphHistoryFollower } from '@omniviewdev/runtime/api';
import type { PageMemory } from '../../page';
import type { ConnectionsStore, HostConnection } from '../../plugins/host/connections';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import type { Json, Params } from '../../shell/core/tabs/types';
import { addressKeyOf, MAX_DEPTH, paramsOf, requestOf, sameRequest, type GraphPageView, type GraphRequest, type IgnoredParam } from '../route';
import { relationshipWord, STATEMENT } from '../words';
import { changeRowsOf, compareOf, gapsIn, type ChangeRows, type CompareData, type CompareRead } from './compare';
import { defaultSelection, detailOf, rowsOf, spansOf, type Entry, type HistoryRows, type VersionDetail } from './history';
import { normalised } from './diagnostic';
import { detailsOf, goneOf, inspectEdge, inspectNode, type Details, type EdgeInspector, type NodeInspector } from './inspector';
import { carriersFrom, CARRIERS_STATEMENT, type Carrier } from './carriers';
import { joinsFrom, JOINS_STATEMENT, type Join } from './joins';
import { cancellable, createLane, type Cancellable } from './lane';
import { problemOf, type Problem } from './problem';
import { sceneOf, type Scene } from './scene';
import { answerOf, failureOf, type Sent, type StatementView } from './statement';
import type { ZoneMode } from './time';
import { isStrings } from './wire';
import type {
  Access,
  AdvancedState,
  AxisView,
  CatalogView,
  Choice,
  CompareDetail,
  CompareState,
  CompareView,
  ConnectionsView,
  FinderMore,
  FinderResults,
  FinderType,
  FinderView,
  Found,
  GapsView,
  GoneView,
  GraphView,
  HistoryPort,
  HistoryView,
  KindsPort,
  Selection,
  Timers,
  UiState,
  VersionsView,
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
/** The pages the finder reads on its own for one search while the history keeps stopping before it has looked through everything and the pages hold few matches: past that it stops, says so, and waits for the person to ask it to keep looking. */
export const FIND_ROUND_PAGES = 8;
/** The versions of a resource the History view reads in a page. */
export const HISTORY_PAGE = 50;
/** The most resources a neighbourhood holds: the history's own bound. */
export const MAX_NODES = 250;
/** The page size of the changes read, and how many pages the density reads: at most this many changes are looked through. */
export const CHANGES_PAGE = 1_000;
export const CHANGES_PAGES = 4;
/** The depth the page uses when neither the route nor the history says one. */
const FALLBACK_DEPTH = 2;
/** The most rows a statement is asked for: the host's own default, which the table is made for. */
export const STATEMENT_ROWS = 1_000;
/** How long typing in the editor rests before the tab's memory holds what was typed. */
export const REMEMBER_MS = 500;
/** The longest statement the host reads, in bytes. */
const STATEMENT_BYTES = 16 * 1024;
const NO_MARKERS: readonly CodeEditorMarker[] = Object.freeze([]);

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
  /** When the resource the graph is centred on was removed, when the graph says it no longer exists. */
  readonly centreGone: GoneView;
  readonly finder: FinderView;
  readonly ui: UiState;
  /** The page's now, as an instant: the clock when the range of the axis was last decided. */
  readonly now: string;
  /** The graph shows now and is read again on a timer. */
  readonly following: boolean;
  /** The host tells the page of changes of the connection it shows: false while the host has not granted what the page follows with, has let go of it, or the page's events do not reach it. A page with nothing to follow is live. */
  readonly live: boolean;
  /** What the History view is of: the versions of the resource, the gaps, the list they make and the version that is chosen. Nothing while another view is shown. */
  readonly history: HistoryView;
  /** What the comparison of the graph at two times is, while the route names two: its reads, the list of changes, and what is selected in it. */
  readonly compare: CompareState;
  /** What the Advanced view is: the statement, what came of running it, and what the history holds. */
  readonly advanced: AdvancedState;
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
  /**
   * What tells the page that what the host records of its connection changed (the host's signal, `recording`): the access is asked again then, and not by the clock. Absent: a page that the host cannot tell, which asks again as it did.
   * The data of the graph is not followed here: its refresh is still the page's timer.
   */
  readonly follower?: GraphHistoryFollower | undefined;
};

export type GraphModel = {
  readonly getSnapshot: () => GraphSnapshot;
  readonly subscribe: (listener: () => void) => () => void;
  /** Starts what the model runs on: the window's stores, and the timers. The reads begin. The function it answers stops them all and ends every read in flight: a page that is hidden holds none. */
  readonly attach: () => () => void;
  /** The tab's route changed: adopts it when it is not what the model already shows. */
  readonly setRoute: (params: Params) => void;
  readonly chooseConnection: (plugin: string, key: string) => void;
  /** Opens a resource the finder found. One that did not exist at the time the finder read opens as it was at the last instant it did, and the page then shows that time. */
  readonly openFound: (found: Found) => void;
  /** Shows the graph as of an instant, or now (`'live'`). */
  readonly setInstant: (at: string | 'live') => void;
  readonly setDepth: (depth: number) => void;
  readonly select: (selection: Selection) => void;
  /** Clears the selection when it is of that kind, and leaves it when it is not: the canvas says "no connection selected" as it selects a node, and that must not end the selection it just asked for. */
  readonly deselect: (kind: 'node' | 'edge') => void;
  /** How the graph is shown: drawn, or as the list that is its text alternative. */
  readonly setDisplay: (display: UiState['display']) => void;
  /** Shows another view of the page. The History view is about one resource: the one that is selected on the graph when there is one, else the one the graph is centred on. */
  readonly setView: (view: GraphPageView) => void;
  /** Chooses the version the History view says in full, by the id of its row, or none. */
  readonly selectVersion: (id: string | undefined) => void;
  /** Asks for the next page of versions, which is added to the list. */
  readonly loadMoreVersions: () => void;
  /** Shows the graph as of an instant the History view names: when a version began, the last instant before a removal, or the start of a gap. */
  readonly showGraphAt: (at: string) => void;
  /** Turns the comparison of the graph at two times on or off. On, it compares the earliest time of the range with the time the page shows (now when it follows it); off, the later time stays. */
  readonly setCompare: (on: boolean) => void;
  /** Moves the two times of the comparison: the earlier, and the later (`live` for now). */
  readonly setWindow: (from: string, to: string) => void;
  /** Chooses, on the graph, what a row of the list of changes stands for. */
  readonly selectChange: (id: string) => void;
  readonly toggleKind: (type: string) => void;
  readonly toggleRelationship: (type: string) => void;
  readonly setShowRemoved: (show: boolean) => void;
  readonly setAxisHidden: (hidden: boolean) => void;
  readonly setZone: (zone: ZoneMode) => void;
  readonly setPreset: (preset: UiState['preset']) => void;
  readonly setFinderType: (type: string) => void;
  readonly setFinderText: (text: string) => void;
  /** Turns on or off whether the finder includes the resources that were removed. */
  readonly setFinderRemoved: (on: boolean) => void;
  /** Asks for the next page of what the finder found: its matches are added to the list. */
  readonly findMore: () => void;
  /** The statement in the editor changed. What a refusal pointed at no longer describes it, so the next snapshot has no markers. */
  readonly setStatement: (text: string) => void;
  /** Chooses the time a statement reads as of: the time the page shows (now when it shows now), or now. */
  readonly setStatementAt: (at: UiState['statementAt']) => void;
  /** Runs the statement in the editor over what the connection records, and ends the run before it. An empty statement is not sent. */
  readonly runStatement: () => void;
  /** Ends the run in flight: nothing is delivered for it, and the page says it was cancelled. */
  readonly cancelStatement: () => void;
  /** Asks again for what failed: `access`, `graph`, `coverage`, `changes`, `details` or `finder`, the versions the History view reads (`history`) and the gaps among them (`gaps`), and what the Advanced view lists (`catalog`). */
  readonly retry: (what: 'access' | 'graph' | 'coverage' | 'changes' | 'details' | 'finder' | 'history' | 'gaps' | 'catalog') => void;
  /** Turns recording on for the connection the page is about, and reads again. */
  readonly turnOn: () => Promise<void>;
};

// The range opens on the last week: a day of history is often a handful of bars, and everything is as many as the history holds (the density reads a bounded number of changes), so the week is the range that is read the same in a young history and an old one.
const DEFAULT_UI: UiState = Object.freeze({ display: 'graph', hiddenKinds: [], hiddenRelationships: [], showRemoved: true, axisHidden: false, zone: 'local', preset: '7d', finderType: undefined, finderRemoved: undefined, statementAt: 'shown' });

/** What the tab's memory held, as far as it is what this model wrote: a part of another shape is the default. */
function uiOf(held: unknown): { readonly ui: UiState; readonly selection: Selection; readonly statement: string } {
  const memory = typeof held === 'object' && held !== null ? (held as Record<string, unknown>) : {};
  const selection = memory.selection;
  const kept = typeof selection === 'object' && selection !== null ? (selection as Record<string, unknown>) : undefined;
  return {
    ui: {
      display: memory.display === 'list' ? 'list' : 'graph',
      hiddenKinds: isStrings(memory.hiddenKinds) ? memory.hiddenKinds : [],
      hiddenRelationships: isStrings(memory.hiddenRelationships) ? memory.hiddenRelationships : [],
      showRemoved: memory.showRemoved !== false,
      axisHidden: memory.axisHidden === true,
      zone: memory.zone === 'utc' ? 'utc' : 'local',
      preset: isRangePresetValue(memory.preset) ? memory.preset : DEFAULT_UI.preset,
      finderType: typeof memory.finderType === 'string' ? memory.finderType : undefined,
      finderRemoved: typeof memory.finderRemoved === 'boolean' ? memory.finderRemoved : undefined,
      statementAt: memory.statementAt === 'live' ? 'live' : 'shown',
    },
    selection: (kept?.kind === 'node' || kept?.kind === 'edge') && typeof kept.id === 'string' ? { kind: kept.kind, id: kept.id } : undefined,
    statement: typeof memory.statement === 'string' ? memory.statement : '',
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

type CompareAsk = { readonly a: GraphHistoryNeighbourhoodRequest; readonly b: GraphHistoryNeighbourhoodRequest; readonly changes: GraphHistoryChangesRequest };

/** The neighbourhood at each of two times and the changes between them, read together: ending the read ends all three. */
function readCompare(history: HistoryPort, asked: CompareAsk, pages: number): Cancellable<CompareRead> {
  const hoods = both(history.neighbourhood(asked.a), history.neighbourhood(asked.b));
  const changes = readChanges(history, asked.changes, pages);
  return cancellable(
    Promise.all([hoods, changes]).then(([[a, b], read]): CompareRead => ({ a, b, changes: read.pages, changesCut: read.cut })),
    () => {
      hoods.cancel();
      changes.cancel();
    },
  );
}

const connectionKey = (request: GraphRequest): string => JSON.stringify([request.plugin, request.connection]);

const namesOf = (types: ReadonlyMap<string, string>): ((type: string) => string) => (type) => types.get(type) ?? type;

/** What is left of a find after a page: nothing when the history gave no cursor, and no more is offered when the list holds as many matches as it lists at most. */
const moreOf = (next: string, listed: number): FinderMore => (next === '' ? { kind: 'end' } : listed >= FIND_MOST ? { kind: 'limit' } : { kind: 'available' });

/** The matches of a page, as the finder lists them: the address a route holds, the host's key for it, how it stands now and, for one that did not exist at the time that was read, when it was removed. */
const foundOf = (page: GraphHistoryMatches): Found[] =>
  page.matches.map((match) => ({ address: match.resource.reference.address, addressKey: match.resource.addressKey, state: match.state, removed: match.removed ? { at: match.removedAt, after: match.removedGap } : undefined }));

export function createGraphModel(deps: GraphModelDeps, params: Params): GraphModel {
  const { history, kinds, connections, recorded, writeRoute, memory, clock, timers, follower } = deps;
  const listeners = new Set<() => void>();
  const first = requestOf(params);
  const remembered = uiOf(memory.read());

  // ---- State ----
  let request = first.request;
  // Whether the host's signal reaches the page, as the follower says (see `follow`): true when the page follows nothing.
  let told = true;
  let ignored = first.ignored;
  let ui = remembered.ui;
  let selection = remembered.selection;
  let nowMs = clock.now();
  let info: { readonly kind: 'idle' } | { readonly kind: 'loading' } | { readonly kind: 'ready'; readonly value: GraphHistoryInfo } | { readonly kind: 'failed'; readonly problem: Problem } = { kind: 'idle' };
  /** The instant the person last chose to clear the history of the connection, as the host said it when this page last read what it records of it, or undefined before it read any. Another instant means that what the page drew of the history is of what was deleted. */
  let clearedSeen: string | undefined;
  let kindNames: ReadonlyMap<string, string> = new Map();
  let graph: GraphView = { kind: 'idle' };
  let coverage: { readonly state: AxisView['coverage']; readonly bands: AxisView['bands']; readonly unitsCut: boolean } = { state: 'idle', bands: undefined, unitsCut: false };
  let changes: { readonly state: AxisView['changes']; readonly times: readonly bigint[]; readonly undated: readonly bigint[]; readonly cut: boolean; readonly scanCut: boolean; readonly range: string } = { state: 'idle', times: [], undated: [], cut: false, scanCut: false, range: '' };
  let details: Details | undefined;
  let gone: GoneView = { kind: 'idle' };
  let compareView: CompareView = { kind: 'off' };
  let compareBase = '';
  let compareDetail: CompareDetail = { kind: 'idle' };
  let versions: VersionsView = { kind: 'idle' };
  let gaps: GapsView = { kind: 'idle' };
  /** What the list of versions is of, apart from the page and the retries: another resource starts it again, and the next page of the same one is added to it. */
  let historyBase = '';
  /** The cursor of the page of versions that is asked for (empty: the first), and the one the last page gave for the page after it. */
  let historyCursor = '';
  let historyNext = '';
  /** The row of the list of versions that the person chose: `null` when they closed it, and `undefined` while they chose none, which leaves it to the page. */
  let historySelected: string | null | undefined;
  let finderText = '';
  let finderQuery = '';
  let finderResults: FinderResults = { kind: 'idle' };
  /** What the finder's list is of, apart from the page and the retries: another search starts the list again, and the next page of the same one is added to it. */
  let finderBase = '';
  /** The cursor of the page the finder asks for (empty: the first), and the one the last page gave for the page after it. */
  let finderCursor = '';
  let finderNext = '';
  /** The pages the finder has read since the person last asked for the search or for more of it, and how many matches they brought: what decides whether it reads the next page on its own. */
  let finderRound = { pages: 0, gained: 0 };
  /** The page being read is one the finder asked for by itself. */
  let finderAuto = false;
  let turningOn = { busy: false, failed: false };

  // Counters that make a read ask again for what is otherwise the same: a refresh while following live, and a retry of a failure.
  let refreshes = 0;
  const retries = { access: 0, graph: 0, coverage: 0, changes: 0, details: 0, finder: 0, history: 0, gaps: 0, catalog: 0 };
  /** What the last graph read was for, apart from refreshes: a read for the same base that is asked again keeps drawing the last answer while it runs. */
  let graphBase = '';
  let tick = 0;
  /** The statement in the editor: the page's own while the person types, and the tab's memory holds it when typing rests. */
  let statementText = remembered.statement;
  /** What the last run sent, what came of it, and how many runs there were: the key of the one in flight. */
  let statementSent: Sent | undefined;
  let statementView: StatementView = { kind: 'idle' };
  let statementRuns = 0;
  let catalog: CatalogView = { kind: 'idle' };
  /** How the kinds of the connection are joined, as the history says it: what the examples are made from. None until it says, and when it never does. */
  let joins: readonly Join[] = [];
  /** Which kinds of the connection carry which label keys, as the history says it: what the example of a label is made from. None until it says, and when it never does. */
  let carriers: readonly Carrier[] = [];
  /** The provider that serves the kinds of the connection: what the address of a resource of an answer names. */
  let kindProvider = '';
  let rememberRest: (() => void) | undefined;

  // ---- Lanes ----
  const infoLane = createLane((asked: { readonly pluginID: string; readonly connection: string }) => history.info({ pluginID: asked.pluginID, route: { connection: asked.connection } }));
  const kindsLane = createLane((asked: { readonly plugin: string; readonly connection: string }) => kinds(asked.plugin, asked.connection));
  const graphLane = createLane((asked: GraphHistoryNeighbourhoodRequest) => history.neighbourhood(asked));
  const coverageLane = createLane((asked: Parameters<HistoryPort['coverage']>[0]) => history.coverage(asked));
  const changesLane = createLane((asked: GraphHistoryChangesRequest) => readChanges(history, asked, CHANGES_PAGES));
  const detailsLane = createLane((asked: { readonly at: GraphHistoryRequest; readonly newest: GraphHistoryRequest | undefined }) => versionsRead(history, asked.at, asked.newest));
  const findLane = createLane((asked: GraphHistoryFindRequest) => history.find(asked));
  const goneLane = createLane((asked: GraphHistoryRequest) => history.history(asked));
  const historyLane = createLane((asked: GraphHistoryRequest) => history.history(asked));
  const gapsLane = createLane((asked: Parameters<HistoryPort['coverage']>[0]) => history.coverage(asked));
  const compareLane = createLane((asked: CompareAsk) => readCompare(history, asked, CHANGES_PAGES));
  const compareDetailLane = createLane((asked: { readonly at: GraphHistoryRequest; readonly newest: GraphHistoryRequest | undefined }) => versionsRead(history, asked.at, asked.newest));
  const statementLane = createLane((asked: GraphHistoryStatementRequest) => history.statement(asked));
  const catalogLane = createLane((asked: GraphHistoryCatalogRequest) => history.catalog(asked));
  const joinsLane = createLane((asked: GraphHistoryStatementRequest) => history.statement(asked));
  const carriersLane = createLane((asked: GraphHistoryStatementRequest) => history.statement(asked));
  /** Every lane, to end them all. */
  const lanes: ReadonlyArray<{ readonly stop: () => void }> = [infoLane, kindsLane, graphLane, coverageLane, changesLane, detailsLane, findLane, goneLane, historyLane, gapsLane, compareLane, compareDetailLane, statementLane, catalogLane, joinsLane, carriersLane];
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

    // The history is being cleared: a person chose it, and nothing can be read until the host has finished. "Starting" would not be true.
    if (recording.clearing === true) {
      return { kind: 'clearing' };
    }

    // A kind is followed while the host reads it with this connection. The environment the host names is shared by every connection to the same system, so its being named promises nothing of this one: when no kind is followed, because each is one the host will not record or one the connection's own access does not let it read, nothing is recorded with it and waiting would be a dead end.
    const following = recording.types.some((type) => type.state === 'recording' || type.state === 'starting' || type.state === 'interrupted');
    if (recording.types.length > 0 && !following) {
      return { kind: 'unrecordable', recording };
    }

    if (!recording.environment) {
      return { kind: 'starting' };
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
  let scene: { readonly read: unknown; readonly marks: unknown; readonly hiddenKinds: UiState['hiddenKinds']; readonly hiddenRelationships: UiState['hiddenRelationships']; readonly showRemoved: boolean; readonly names: ReadonlyMap<string, string>; readonly value: Scene } | undefined;

  const sceneNow = (): Scene | undefined => {
    if (graph.kind !== 'ready') {
      return undefined;
    }

    const read = graph.data.read;
    const marks = compareView.kind === 'ready' ? compareView.data.marks : undefined;
    if (scene?.read === read && scene.marks === marks && scene.hiddenKinds === ui.hiddenKinds && scene.hiddenRelationships === ui.hiddenRelationships && scene.showRemoved === ui.showRemoved && scene.names === kindNames) {
      return scene.value;
    }

    const value = sceneOf(read, { hiddenKinds: new Set(ui.hiddenKinds), hiddenRelationships: new Set(ui.hiddenRelationships), showRemoved: ui.showRemoved, kindName: namesOf(kindNames), marks });
    scene = { read, marks, hiddenKinds: ui.hiddenKinds, hiddenRelationships: ui.hiddenRelationships, showRemoved: ui.showRemoved, names: kindNames, value };
    return value;
  };

  /** Whether the finder asks for the resources that were removed: the person's choice, else while a name is typed, because a whole kind is the widest search the history is asked and a name narrows it. */
  const includesRemoved = (): boolean => ui.finderRemoved ?? finderQuery !== '';

  const finderOf = (access: Access): FinderView => {
    const types: FinderType[] = access.kind === 'ready'
      ? access.recording.types.filter((type) => type.state === 'recording' || type.state === 'starting' || type.state === 'interrupted' || type.state === 'incomplete' || type.state === 'stopped').map((type) => ({ id: type.type, label: namesOf(kindNames)(type.type), partial: type.partial })).sort((a, b) => a.label.localeCompare(b.label))
      : [];
    const chosen = ui.finderType !== undefined && types.some((type) => type.id === ui.finderType) ? ui.finderType : undefined;
    return { types, type: chosen, text: finderText, results: finderResults, includeRemoved: includesRemoved() };
  };

  let listCache: { readonly versions: readonly GraphHistoryVersion[]; readonly complete: boolean; readonly gaps: GapsView; readonly start: string; readonly value: HistoryRows } | undefined;
  let detailCache: { readonly entry: Entry; readonly details: GraphHistoryDetails | undefined; readonly value: VersionDetail } | undefined;

  /** The rows of the list of versions: made again only when the versions, the gaps or the start of the history are not what they were made of. */
  const rowsNow = (access: Access): HistoryRows | undefined => {
    if (versions.kind !== 'ready' || access.kind !== 'ready') {
      return undefined;
    }

    const complete = versions.more.kind === 'end';
    if (listCache?.versions !== versions.versions || listCache.complete !== complete || listCache.gaps !== gaps || listCache.start !== access.historyStart) {
      listCache = { versions: versions.versions, complete, gaps, start: access.historyStart, value: rowsOf({ versions: versions.versions, complete, gaps: gaps.kind === 'ready' ? gaps.spans : undefined, historyStart: access.historyStart }) };
    }

    return listCache.value;
  };

  const historyOf = (access: Access): HistoryView => {
    const list = rowsNow(access);
    const subject = request.resource;
    const kind = access.kind === 'ready' && subject !== undefined ? access.recording.types.find((type) => type.type === subject.type)?.details : undefined;
    const chosen = list !== undefined && typeof historySelected === 'string' && list.entries.has(historySelected) ? historySelected : undefined;
    const selectedId = list === undefined || historySelected === null ? undefined : (chosen ?? defaultSelection(list, versions.kind === 'ready' ? versions.versions : [], request.at));
    const entry = selectedId === undefined ? undefined : list?.entries.get(selectedId);
    let selected: VersionDetail | undefined;
    if (entry !== undefined) {
      if (detailCache?.entry !== entry || detailCache.details !== kind) {
        detailCache = { entry, details: kind, value: detailOf(entry, kind) };
      }

      selected = detailCache.value;
    }

    return { versions, gaps, list, selectedId, selected };
  };

  let compareCache: { readonly data: CompareData; readonly names: ReadonlyMap<string, string>; readonly bands: AxisView['bands']; readonly to: string; readonly gaps: readonly TimeSpan[] | undefined; readonly rows: ChangeRows } | undefined;

  /** What the comparison is: the list of changes (made again only when what it is made of changes), and the row of it that stands for what is selected. */
  const compareStateNow = (): CompareState => {
    if (compareView.kind !== 'ready') {
      return { view: compareView, rows: undefined, gaps: undefined, selectedRowId: undefined, detail: compareDetail };
    }

    const { data } = compareView;
    const to = data.b === 'live' ? instantNow() : data.b;
    if (compareCache?.data !== data || compareCache.names !== kindNames || compareCache.bands !== coverage.bands || compareCache.to !== to) {
      const gaps = gapsIn(coverage.bands, { from: data.a, to });
      compareCache = { data, names: kindNames, bands: coverage.bands, to, gaps, rows: changeRowsOf({ changes: data.changes, gaps: gaps ?? [], kindName: namesOf(kindNames), relationshipName: relationshipWord }) };
    }

    const { rows, gaps } = compareCache;
    const drawn = sceneNow();
    const picked = selection;
    const edge = picked?.kind === 'edge' ? drawn?.edgeById.get(picked.id) : undefined;
    const selectedRowId = rows.rows.find((row) => {
      const target = row.kind === 'change' ? rows.targets.get(row.id) : undefined;
      return target === undefined ? false : picked?.kind === 'node' ? target.kind === 'node' && target.id === picked.id : edge !== undefined && target.kind === 'edge' && target.type === edge.edge.type && target.source === edge.source && target.target === edge.target;
    })?.id;
    return { view: compareView, rows, gaps, selectedRowId, detail: compareDetail };
  };

  /** What the Advanced view is. A refusal's markers are the ones of the text that was refused: once the text is another they are none, and while it is the same they are the same array, so the editor does not draw them again. */
  const advancedNow = (): AdvancedState => {
    const changed = statementSent !== undefined && normalised(statementText) !== statementSent.text;
    return {
      text: statementText,
      sent: statementSent,
      view: statementView,
      markers: statementView.kind === 'refused' && !changed ? statementView.markers : NO_MARKERS,
      changed,
      at: ui.statementAt === 'live' ? '' : (request.at ?? ''),
      catalog,
      joins,
      carriers,
      provider: kindProvider,
    };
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
      centreGone: gone,
      history: historyOf(access),
      compare: compareStateNow(),
      advanced: advancedNow(),
      finder: finderOf(access),
      ui,
      now: nowInstant,
      following: access.kind === 'ready' && request.resource !== undefined && request.view === 'explore' && (request.compare === undefined ? request.at === undefined : request.compare === 'live'),
      live: told,
    };
  };

  const emit = (): void => {
    cached = undefined;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const remember = (): void => {
    memory.write({ ...ui, statement: statementText, selection });
  };

  /** Typing writes into the tab's memory when it rests, and what is typed last is written when the page goes. */
  const rememberSoon = (): void => {
    rememberRest?.();
    rememberRest = timers.after(REMEMBER_MS, () => {
      rememberRest = undefined;
      remember();
    });
  };

  const rememberNow = (): void => {
    rememberRest?.();
    rememberRest = undefined;
    remember();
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
      if (outcome.ok) {
        const cleared = outcome.answer.recording?.cleared ?? '';
        // The history was cleared since the page read it: every answer it holds, and every read in flight, is of what was deleted, and none of it is drawn again. The host has no event for it, so this is how a page learns that: by the next time it asks.
        if (clearedSeen !== undefined && clearedSeen !== cleared) {
          resetConnection();
        }

        clearedSeen = cleared;
        info = { kind: 'ready', value: outcome.answer };
      } else {
        info = { kind: 'failed', problem: problemOf(outcome.error) };
      }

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
      kindNames = outcome.ok ? outcome.answer.names : new Map();
      kindProvider = outcome.ok ? outcome.answer.provider : '';
      emit();
    });
  };

  const syncCatalog = (access: Access): void => {
    if (request.view !== 'advanced' || access.kind !== 'ready') {
      catalogLane.stop();
      joinsLane.stop();
      carriersLane.stop();
      return;
    }

    const key = JSON.stringify([request.plugin, request.connection, retries.catalog, refreshes]);
    if (catalogLane.key() === key) {
      return;
    }

    // A first answer is waited for; a later one leaves the last list in place until it comes, and a later one that fails leaves it in place and says so.
    if (catalog.kind !== 'ready') {
      catalog = { kind: 'loading' };
    }

    catalogLane.start(key, { target: { pluginID: request.plugin, route: { connection: request.connection } } }, (outcome) => {
      if (outcome.ok) {
        catalog = { kind: 'ready', catalog: outcome.answer, stale: undefined };
      } else {
        const problem = problemOf(outcome.error);
        catalog = catalog.kind === 'ready' ? { ...catalog, stale: problem } : { kind: 'failed', problem };
      }

      emit();
    });

    // How the kinds are joined makes the examples and nothing else: a read that fails leaves what was read before, and none at all leaves the examples that need no join.
    joinsLane.start(key, { target: { pluginID: request.plugin, route: { connection: request.connection } }, text: JOINS_STATEMENT, at: '', explain: false, maxRows: STATEMENT_ROWS }, (outcome) => {
      joins = outcome.ok ? joinsFrom(outcome.answer) : joins;
      emit();
    });

    // Which kinds carry which label keys makes the example of a label and nothing else: a read that fails leaves what was read before, and none at all leaves the examples without it.
    carriersLane.start(key, { target: { pluginID: request.plugin, route: { connection: request.connection } }, text: CARRIERS_STATEMENT, at: '', explain: false, maxRows: STATEMENT_ROWS }, (outcome) => {
      carriers = outcome.ok ? carriersFrom(outcome.answer) : carriers;
      emit();
    });
  };

  const neighbourhoodRequest = (access: Access): GraphHistoryNeighbourhoodRequest | undefined =>
    request.resource === undefined || access.kind !== 'ready' || request.view !== 'explore'
      ? undefined
      : { target: { pluginID: request.plugin, route: { connection: request.connection }, reference: { address: request.resource } }, at: request.at ?? '', up: depthOf(access), down: depthOf(access), relationships: [], maxNodes: MAX_NODES };

  const syncGraph = (access: Access): void => {
    const asked = neighbourhoodRequest(access);
    if (asked === undefined) {
      graphLane.stop();
      compareLane.stop();
      graph = { kind: 'idle' };
      compareView = { kind: 'off' };
      graphBase = '';
      compareBase = '';
      return;
    }

    if (request.compare !== undefined) {
      graphLane.stop();
      syncCompare(asked, access);
      return;
    }

    compareLane.stop();
    compareView = { kind: 'off' };
    compareBase = '';

    const base = JSON.stringify([request.plugin, request.connection, request.resource === undefined ? '' : addressKeyOf(request.resource), request.at ?? null, depthOf(access), retries.graph]);
    const kindState = kindStateOf(access, request.resource);
    const key = JSON.stringify([base, refreshes, kindState ?? '']);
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
        graph = refreshing && was.kind === 'ready' ? { ...was, refreshing: false, stale: problem } : absentOr(problem, kindState);
      }

      sync();
      emit();
    });
  };

  /** What the host does with the kind of a resource, as the access says it: nothing is said until the host has said what it records of the connection. */
  const kindStateOf = (access: Access, subject: { readonly type: string } | undefined): string | undefined => {
    if (subject === undefined || (access.kind !== 'ready' && access.kind !== 'unrecordable')) {
      return undefined;
    }

    return access.recording.types.find((type) => type.type === subject.type)?.state;
  };

  /** A resource the history answers is not there for is absent only while the host records its kind: while it is listing it, trying it again or reading only part of it, the resource is not being read, and the read is made again when the kind is recording. */
  const absentOr = (problem: Problem, state: string | undefined): { readonly kind: 'absent'; readonly problem: Problem } | { readonly kind: 'failed'; readonly problem: Problem } => (problem.kind === 'not-found' && (state === undefined || state === 'recording') ? { kind: 'absent', problem } : { kind: 'failed', problem });

  /** The graph at two times and the changes between them, read as one: what is drawn is the union of the two neighbourhoods, marked. Until it is read the canvas says it is loading, and one that was read is drawn while it is read again. */
  const syncCompare = (asked: GraphHistoryNeighbourhoodRequest, access: Access): void => {
    const from = request.at ?? '';
    const to = request.compare ?? '';
    const base = JSON.stringify([request.plugin, request.connection, request.resource === undefined ? '' : addressKeyOf(request.resource), from, to, depthOf(access), retries.graph]);
    const kindState = kindStateOf(access, request.resource);
    const key = JSON.stringify([base, to === 'live' ? refreshes : 0, kindState ?? '']);
    if (compareLane.key() === key) {
      return;
    }

    const refreshing = base === compareBase && compareView.kind === 'ready';
    const was = compareView;
    const wasGraph = graph;
    compareBase = base;
    compareView = refreshing ? was : { kind: 'loading' };
    graph = refreshing && wasGraph.kind === 'ready' ? { ...wasGraph, refreshing: true } : { kind: 'loading' };
    const depth = depthOf(access);
    const later = to === 'live' ? '' : to;
    const began = clock.tick();
    compareLane.start(key, { a: { ...asked, at: from }, b: { ...asked, at: later }, changes: { target: asked.target, up: depth, down: depth, relationships: [], from, to: later, limit: 0, cursor: '' } }, (outcome) => {
      if (outcome.ok) {
        const data = compareOf(outcome.answer, { a: from, b: to });
        compareView = { kind: 'ready', data };
        graph = { kind: 'ready', data: { read: data.read, at: from, readMs: Math.max(0, Math.round(clock.tick() - began)), readAt: instantFromMillis(clock.now()) }, refreshing: false, stale: undefined };
      } else {
        const problem = problemOf(outcome.error);
        if (refreshing && was.kind === 'ready' && wasGraph.kind === 'ready') {
          compareView = was;
          graph = { ...wasGraph, refreshing: false, stale: problem };
        } else {
          compareView = absentOr(problem, kindState);
          graph = absentOr(problem, kindState);
        }
      }

      sync();
      emit();
    });
  };

  /** The versions at the two times of a resource that the comparison marks as changed and that is selected, for the comparison of them. */
  const syncCompareDetail = (access: Access): void => {
    const picked = selection?.kind === 'node' && compareView.kind === 'ready' && compareView.data.marks.nodes.get(selection.id) === 'changed' ? sceneNow()?.byId.get(selection.id) : undefined;
    if (picked === undefined || request.compare === undefined || access.kind !== 'ready') {
      compareDetailLane.stop();
      compareDetail = { kind: 'idle' };
      return;
    }

    const from = request.at ?? '';
    const to = request.compare;
    const key = JSON.stringify([request.plugin, request.connection, picked.id, from, to, retries.details, to === 'live' ? refreshes : 0]);
    if (compareDetailLane.key() === key) {
      return;
    }

    compareDetail = { kind: 'loading' };
    const target = { pluginID: request.plugin, route: { connection: request.connection }, reference: picked.resource.reference };
    // A read of the versions up to an instant ends just after it, as the inspector's does.
    const upTo = (instant: string): string => instantOf((parseInstant(instant) ?? 0n) + 1n);
    compareDetailLane.start(key, { at: { target, limit: 1, to: upTo(from) }, newest: to === 'live' ? { target, limit: 1 } : { target, limit: 1, to: upTo(to) } }, (outcome) => {
      compareDetail = outcome.ok ? { kind: 'ready', before: outcome.answer[0].versions[0], after: outcome.answer[1]?.versions[0] } : { kind: 'failed' };
      emit();
    });
  };

  const syncAxis = (access: Access): void => {
    if (access.kind !== 'ready' || request.resource === undefined || request.view !== 'explore') {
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
    // A resource that a relationship only names has no state at the time shown: there is nothing to read, and the inspector says so.
    if (access.kind !== 'ready' || picked === undefined || picked.unresolved || graph.kind !== 'ready' || request.compare !== undefined) {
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
      finderRound = { pages: 0, gained: 0 };
      finderAuto = false;
      return;
    }

    // The list is of one search: the connection, the kind, the start of the name, whether the removed resources are in it and the time. Another search starts the list again; the next page of the same one is added to it.
    const removed = includesRemoved();
    const base = JSON.stringify([request.plugin, request.connection, type, finderQuery, request.at ?? null, removed]);
    if (base !== finderBase) {
      finderBase = base;
      finderCursor = '';
      finderRound = { pages: 0, gained: 0 };
      finderAuto = false;
    }

    const key = JSON.stringify([base, finderCursor, retries.finder]);
    if (findLane.key() === key) {
      return;
    }

    const before = finderCursor !== '' && finderResults.kind === 'ready' ? finderResults : undefined;
    finderResults = before === undefined ? { kind: 'loading' } : { ...before, more: finderAuto ? { kind: 'looking', pages: finderRound.pages } : { kind: 'reading' } };
    findLane.start(key, { target: { pluginID: request.plugin, route: { connection: request.connection } }, type, prefix: finderQuery, at: request.at ?? '', limit: FIND_PAGE, cursor: finderCursor, includeRemoved: removed }, (outcome) => {
      finderAuto = false;
      if (outcome.ok) {
        const page = outcome.answer;
        const found = [...(before?.found ?? []), ...foundOf(page)];
        const scanCut = page.truncation.causes.includes('scan');
        finderNext = page.next;
        finderRound = { pages: finderRound.pages + 1, gained: finderRound.gained + page.matches.length };
        const more = moreOf(page.next, found.length);
        // A page that the history's bound on its work ended holds few matches or none, and has a next: the finder reads the next page by itself, up to a few, so that nobody presses a button for each one; then it stops and says so.
        const goOn = more.kind === 'available' && scanCut && finderRound.gained < FIND_PAGE && finderRound.pages < FIND_ROUND_PAGES;
        finderResults = { kind: 'ready', found, more: goOn ? { kind: 'looking', pages: finderRound.pages } : more, coverage: page.coverage, scanCut, pages: finderRound.pages };
        if (goOn) {
          finderCursor = page.next;
          finderAuto = true;
          sync();
        }
      } else {
        const problem = problemOf(outcome.error);
        finderResults = before === undefined ? { kind: 'failed', problem } : { ...before, more: { kind: 'failed', problem } };
      }

      emit();
    });
  };

  /** When the resource the graph is centred on was removed, when the graph says it no longer exists: the graph says only that it is gone, and the end of the newest version of the resource says when. */
  const syncGone = (access: Access): void => {
    const drawn = sceneNow();
    const centre = drawn === undefined ? undefined : drawn.byId.get(drawn.centreId);
    if (access.kind !== 'ready' || graph.kind !== 'ready' || centre === undefined || centre.unresolved || centre.state === 'live') {
      goneLane.stop();
      gone = { kind: 'idle' };
      return;
    }

    if (centre.state === 'historical') {
      // Its name holds another object now: the newest version is that object's, and says nothing of when this one ended.
      goneLane.stop();
      gone = { kind: 'ready', gone: undefined };
      return;
    }

    const key = JSON.stringify([request.plugin, request.connection, centre.id, retries.details]);
    if (goneLane.key() === key) {
      return;
    }

    gone = { kind: 'loading' };
    goneLane.start(key, { target: { pluginID: request.plugin, route: { connection: request.connection }, reference: centre.resource.reference }, limit: 1 }, (outcome) => {
      gone = outcome.ok ? { kind: 'ready', gone: goneOf(outcome.answer.versions[0]) } : { kind: 'failed' };
      emit();
    });
  };

  /** The versions of the resource the History view is about, a page at a time, and the stretches in which its kind was not observed, which the list draws in place among them. Nothing is read while another view is shown. */
  const syncHistory = (access: Access): void => {
    const subject = request.view === 'history' && access.kind === 'ready' ? request.resource : undefined;
    if (subject === undefined) {
      historyLane.stop();
      gapsLane.stop();
      versions = { kind: 'idle' };
      gaps = { kind: 'idle' };
      historyBase = '';
      historyCursor = '';
      historyNext = '';
      return;
    }

    const base = JSON.stringify([request.plugin, request.connection, addressKeyOf(subject)]);
    if (base !== historyBase) {
      historyBase = base;
      historyCursor = '';
      historyNext = '';
      historySelected = undefined;
    }

    const target = { pluginID: request.plugin, route: { connection: request.connection } };
    const kindState = kindStateOf(access, subject);
    const versionsKey = JSON.stringify([base, historyCursor, retries.history, kindState ?? '']);
    if (historyLane.key() !== versionsKey) {
      const before = historyCursor !== '' && versions.kind === 'ready' ? versions : undefined;
      versions = before === undefined ? { kind: 'loading' } : { ...before, more: { kind: 'reading' } };
      historyLane.start(versionsKey, { target: { ...target, reference: { address: subject } }, limit: HISTORY_PAGE, cursor: historyCursor }, (outcome) => {
        if (outcome.ok) {
          const page = outcome.answer;
          historyNext = page.next;
          versions = { kind: 'ready', versions: [...(before?.versions ?? []), ...page.versions], more: page.next === '' ? { kind: 'end' } : { kind: 'available' }, scanCut: (before?.scanCut ?? false) || page.truncation.causes.includes('scan') };
        } else {
          const problem = problemOf(outcome.error);
          versions = before === undefined ? absentOr(problem, kindState) : { ...before, more: { kind: 'failed', problem } };
        }

        emit();
      });
    }

    const gapsKey = JSON.stringify([base, retries.gaps]);
    if (gapsLane.key() !== gapsKey) {
      gaps = { kind: 'loading' };
      gapsLane.start(gapsKey, { target, units: coverageUnitsOf([subject]).units, from: '', to: '' }, (outcome) => {
        gaps = outcome.ok ? { kind: 'ready', spans: spansOf(outcome.answer), cut: outcome.answer.truncation.truncated } : { kind: 'failed' };
        emit();
      });
    }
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
    syncGone(access);
    syncHistory(access);
    syncCompareDetail(access);
    syncFinder(access);
    syncCatalog(access);
  }

  /** Forgets what was read for a connection when the page is about another, or when its history was cleared: nothing of one connection is drawn in another, and nothing of a history is drawn once it was deleted. */
  function resetConnection(): void {
    for (const lane of lanes) {
      lane.stop();
    }

    findRest?.();
    findRest = undefined;
    info = { kind: 'idle' };
    clearedSeen = undefined;
    kindNames = new Map();
    graph = { kind: 'idle' };
    graphBase = '';
    coverage = { state: 'idle', bands: undefined, unitsCut: false };
    changes = { state: 'idle', times: [], undated: [], cut: false, scanCut: false, range: '' };
    details = undefined;
    gone = { kind: 'idle' };
    finderResults = { kind: 'idle' };
    finderText = '';
    finderQuery = '';
    finderBase = '';
    finderCursor = '';
    finderNext = '';
    versions = { kind: 'idle' };
    gaps = { kind: 'idle' };
    historyBase = '';
    historyCursor = '';
    historyNext = '';
    historySelected = undefined;
    compareView = { kind: 'off' };
    compareBase = '';
    compareDetail = { kind: 'idle' };
    finderRound = { pages: 0, gained: 0 };
    finderAuto = false;
    selection = undefined;
    turningOn = { busy: false, failed: false };
    statementSent = undefined;
    statementView = { kind: 'idle' };
    catalog = { kind: 'idle' };
    joins = [];
    carriers = [];
    kindProvider = '';
  }

  // ---- The host's signal ----
  let following: { readonly key: string; readonly stop: () => void } | undefined;
  /** Follows what the host records of the connection the page shows while the page is attached, and stops following the one it showed: another connection is another interest. Only `recording` is followed: the page reads no data from the signal yet. */
  const follow = (): void => {
    const key = follower === undefined || attached === 0 || request.connection === '' ? undefined : connectionKey(request);
    if (following?.key === key) {
      return;
    }

    following?.stop();
    following = undefined;
    told = true;
    if (follower !== undefined && key !== undefined) {
      const target = { pluginID: request.plugin, connectionID: request.connection };
      // The page is not told until the follower says that it is.
      told = false;
      const stopChanges = follower.onChange(target, ({ recording }) => {
        if (recording) {
          retries.access += 1;
          sync();
          emit();
        }
      });
      let starting = true;
      const stopLive = follower.onLive(target, (isLive) => {
        told = isLive;
        if (!starting) {
          emit();
        }
      });
      starting = false;
      following = {
        key,
        stop: () => {
          stopChanges();
          stopLive();
        },
      };
    }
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
    follow();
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
    // A resource whose kind the host is listing, trying again or reads only in part cannot be read yet. A page that the host tells (`follower`) asks the access when the host says that what it records changed, which is when the kind is recording; a page it cannot tell asks it again each tick, so that the read is made again as soon as the kind is recording.
    const state = kindStateOf(access, request.resource);
    if (access.kind === 'starting' || access.kind === 'clearing' || access.kind === 'unrecordable' || state === 'starting' || state === 'interrupted' || state === 'incomplete') {
      if (follower === undefined) {
        retries.access += 1;
        sync();
        emit();
      }

      return;
    }

    if (tick % (FOLLOW_MS / TICK_MS) !== 0 || access.kind !== 'ready') {
      return;
    }

    // What the host records with the connection changes under an open page (a credential is refused, a kind stops), and what a read reaches with it. The host says so to a page it can tell; a page it cannot tell asks the access again on the tick that follows live, so that it does not say "Recording" over what can no longer be read for longer than that.
    if (follower === undefined) {
      retries.access += 1;
    }

    if (request.at === undefined && request.resource !== undefined && graph.kind === 'ready' && !graphLane.busy()) {
      nowMs = clock.now();
      refreshes += 1;
    }

    sync();
    emit();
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
      follow();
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
        follow();
        for (const stop of stops) {
          stop();
        }

        for (const lane of lanes) {
          lane.stop();
        }

        // A statement that was running is ended with the page, and says so when the page comes back.
        if (statementView.kind === 'running') {
          statementView = { kind: 'cancelled' };
        }

        rememberNow();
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
      move({ plugin, connection: key, resource: undefined, at: undefined, depth: undefined, compare: undefined, view: request.view }, 'push');
    },
    openFound: (found) => {
      // A resource that did not exist at the time the finder read opens as it was at the last instant it did: the one before its last state ended. The page then shows that time.
      const at = found.removed === undefined ? undefined : justBefore(found.removed.at);
      selection = undefined;
      if (at !== undefined) {
        nowMs = clock.now();
      }

      move({ ...request, resource: found.address, ...(at === undefined ? {} : { at }) }, 'push');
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
    setDisplay: (display) => {
      press((held) => ({ ...held, display }));
    },
    setView: (next) => {
      if (next === request.view) {
        return;
      }

      // The History view is about one resource: the one that is selected on the graph when there is one, else the one it is centred on.
      const drawn = sceneNow();
      const picked = next === 'history' && selection?.kind === 'node' && drawn !== undefined ? drawn.byId.get(selection.id)?.resource.reference.address : undefined;
      if (picked !== undefined) {
        selection = undefined;
      }

      // A statement reads as of one time: leaving a comparison for it keeps the later end, as turning the comparison off does.
      const single = next === 'advanced' && request.compare !== undefined ? { at: request.compare === 'live' ? undefined : request.compare, compare: undefined } : {};
      move({ ...request, view: next, ...(picked === undefined ? {} : { resource: picked }), ...single }, 'push');
    },
    selectVersion: (id) => {
      historySelected = id ?? null;
      emit();
    },
    loadMoreVersions: () => {
      if (versions.kind !== 'ready' || versions.more.kind !== 'available') {
        return;
      }

      historyCursor = historyNext;
      sync();
      emit();
    },
    showGraphAt: (at) => {
      nowMs = clock.now();
      move({ ...request, view: 'explore', at, compare: undefined }, 'push');
    },
    setCompare: (on) => {
      if (on) {
        const later = request.at ?? 'live';
        const access = accessOf(setupFor());
        const range = rangeNow(access).from;
        // A time before the history starts is a time nothing is known of: the comparison begins at the start of the history at the earliest.
        const earliest = access.kind === 'ready' && (parseInstant(range) ?? 0n) < (parseInstant(access.historyStart) ?? 0n) ? access.historyStart : range;
        const earlier = later === 'live' || (parseInstant(earliest) ?? 0n) < (parseInstant(later) ?? 0n) ? earliest : justBefore(later);
        move({ ...request, at: earlier, compare: later }, 'push');
      } else {
        move({ ...request, at: request.compare === 'live' ? undefined : request.compare, compare: undefined }, 'push');
      }
    },
    setWindow: (from, to) => {
      nowMs = clock.now();
      // A later end at or after now is the live end: the comparison then follows it.
      move({ ...request, at: from, compare: (parseInstant(to) ?? 0n) >= (parseInstant(instantNow()) ?? 0n) ? 'live' : to }, 'replace');
    },
    selectChange: (id) => {
      const target = compareStateNow().rows?.targets.get(id);
      const drawn = sceneNow();
      if (target === undefined || drawn === undefined) {
        return;
      }

      if (target.kind === 'node') {
        if (!drawn.byId.has(target.id)) {
          return;
        }

        selection = { kind: 'node', id: target.id };
      } else {
        const found = [...drawn.edgeById.values()].find((edge) => edge.edge.type === target.type && edge.source === target.source && edge.target === target.target);
        if (found === undefined) {
          return;
        }

        selection = { kind: 'edge', id: found.id };
      }

      remember();
      sync();
      emit();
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
    setFinderRemoved: (on) => {
      press((held) => ({ ...held, finderRemoved: on }));
    },
    findMore: () => {
      if (finderResults.kind !== 'ready' || finderResults.more.kind !== 'available') {
        return;
      }

      // The person asked for more: a new round of pages begins.
      finderRound = { pages: 0, gained: 0 };
      finderCursor = finderNext;
      sync();
      emit();
    },
    setStatement: (text) => {
      if (text === statementText) {
        return;
      }

      statementText = text;
      rememberSoon();
      emit();
    },
    setStatementAt: (at) => {
      press((held) => ({ ...held, statementAt: at }));
    },
    runStatement: () => {
      const access = accessOf(setupFor());
      const text = normalised(statementText);
      if (access.kind !== 'ready' || request.view !== 'advanced' || text.trim() === '') {
        return;
      }

      const sent: Sent = { text, at: ui.statementAt === 'live' ? '' : (request.at ?? '') };
      statementSent = sent;
      rememberNow();
      const bytes = new TextEncoder().encode(text).length;
      if (bytes > STATEMENT_BYTES) {
        statementLane.stop();
        statementView = { kind: 'failed', problem: { kind: 'other', title: STATEMENT.tooLong.title, detail: STATEMENT.tooLong.detail(Math.ceil(bytes / 1024)), requestId: undefined } };
        emit();
        return;
      }

      statementRuns += 1;
      statementView = { kind: 'running' };
      const started = clock.tick();
      statementLane.start(String(statementRuns), { target: { pluginID: request.plugin, route: { connection: request.connection } }, text, at: sent.at, explain: false, maxRows: STATEMENT_ROWS }, (outcome) => {
        const now = accessOf(setupFor());
        statementView = outcome.ok ? answerOf(outcome.answer, sent, Math.max(0, Math.round(clock.tick() - started))) : failureOf(problemOf(outcome.error), sent, now.kind === 'ready' ? now.historyStart : '');
        emit();
      });
      emit();
    },
    cancelStatement: () => {
      if (statementView.kind !== 'running') {
        return;
      }

      statementLane.stop();
      statementView = { kind: 'cancelled' };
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
