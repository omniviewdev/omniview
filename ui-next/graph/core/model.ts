import {
  bucketMinutesFor,
  changeDensityOf,
  changeTimes,
  formatUnit,
  instantFromMillis,
  instantOf,
  isRangePresetValue,
  isSeverity,
  isStatusRole,
  justBefore,
  observedBandsOf,
  parseInstant,
  PENDING_DELAY_MS,
  presetInForce,
  presetRange,
  presetsForRecord,
  undatedChangeTimes,
  type AxisChange,
  type CodeEditorMarker,
  type GraphChip,
  type RangePresetValue,
  type TimeSpan,
} from '@omniviewdev/kit';
import type {
  GraphActionRunsRequest,
  GraphCatalogRequest,
  GraphChanges,
  GraphChangesRequest,
  GraphHistoryDetails,
  GraphFindRequest,
  GraphHistoryInfo,
  GraphHistoryRecording,
  GraphMatches,
  GraphNeighbourhood,
  GraphNeighbourhoodRequest,
  GraphHistoryRequest,
  GraphResource,
  ResourceAddress,
  GraphStatementRequest,
  GraphStatementResult,
  GraphHistoryTypeState,
  GraphVersion,
  GraphHistoryResult,
} from '@omniviewdev/runtime/models';
import {
  coverageUnitsOf,
  type DataState,
  type GraphLens,
  type VisualReader,
} from '@omniviewdev/runtime/ui/v2';
import {
  axisChangesOf,
  defaultVersionRow,
  gapSpansOf,
  ghostOf,
  graphAgesMatter,
  joinTail,
  joinVersions,
  membersOf,
  NAME_FACT,
  recordedName,
  sameNeighbourhood,
  sceneOf,
  versionDetailOf,
  versionRowsOf,
  withGhost,
  type GraphFeed,
  type Scene,
  type SceneGhost,
  type VersionDetail,
  type VersionRowEntry,
  type AuthorityClient,
  type VersionRows,
} from '@omniviewdev/runtime/api';
import type { PageMemory } from '../../page';
import { line } from '../../shell/core/notices/text';
import type { ConnectionsStore } from '../../shell/connections/contracts';
import {
  recordsConnection,
  type RecordedStore,
} from '../../shell/settings/model/recordedConnections';
import type { Json, Params } from '../../shell/core/tabs/types';
import { GRAPH_KIT } from '../kit';
import {
  MAX_DEPTH,
  paramsOf,
  requestOf,
  sameRequest,
  subjectKey,
  type GraphPageView,
  type GraphRequest,
  type IgnoredParam,
} from '../route';
import { relationshipWord, SCENE_WORDS, STATEMENT, VERSION_WORDS } from '../words';
import {
  changeRowsOf,
  compareOf,
  gapsIn,
  sayReplaced,
  type ChangeRows,
  type CompareData,
  type CompareRead,
} from './compare';
import { normalised, rawOffset, type Within } from './diagnostic';
import { edgeExplanations, type ExplainEdge } from './explainEdge';
import {
  createGraphVisuals,
  readProjection,
  type GraphProjection,
  type SavedProjection,
} from './graphVisuals';
import {
  detailsOf,
  goneOf,
  inspectEdge,
  inspectNode,
  inspectMissing,
  inspectStub,
  type Details,
  type EdgeInspector,
  type NodeInspector,
  type MissingInspector,
  type StubInspector,
} from './inspector';
import { readCarriers, type Carrier } from './carriers';
import { CARRIERS_STATEMENT, JOINS_STATEMENT } from './catalogStatements';
import { readJoins, type Join } from './joins';
import { readsAgain } from './delta';
import { cancellable, createLane, type Cancellable } from './lane';
import type { createCheck } from './language/check';
import type { partOf, Range } from './language/split';
import { explainOf } from './names';
import { bindingsOf, draftOf, parametersOf, type Drafts } from './parameters';
import { MOST_TABS, readQuery, STATEMENT_BYTES, writeQuery, type Draft } from './queryMemory';
import { invalidatesHistoryAccess, mayBeClosed, problemOf, type Problem } from './problem';
import {
  answerOf,
  failureOf,
  LIST_ROWS,
  moreRowsOf,
  refusalOf,
  STATEMENT_PAGE,
  STATEMENT_SIZES,
  type Sent,
  type StatementAnswer,
  type StatementView,
} from './statement';
import type { ZoneMode } from './time';
import { isStrings } from './wire';
import {
  NO_SCHEMA,
  sameSchema,
  schemaOf,
  type Read,
  type SchemaMap,
  type SchemaState,
  type SchemaView,
} from './schema';
import type { WindowMemory } from './windowMemory';
import type {
  Access,
  ActionsView,
  QueryProjection,
  QueryState,
  AxisView,
  CatalogView,
  Choice,
  CompareDetail,
  CompareState,
  CompareView,
  ConnectionsView,
  FeedBinding,
  FinderMore,
  FinderResults,
  FinderType,
  FinderView,
  Follows,
  Found,
  GapsView,
  GoneView,
  GraphData,
  GraphView,
  HistoryPort,
  Heard,
  HistoryView,
  InfoBinding,
  NeighbourhoodBinding,
  VersionsBinding,
  KindsPort,
  Selection,
  Timers,
  UiState,
  VersionsMore,
  VersionsView,
} from './types';
import { addListener, tellAll } from '../../listen';

// The model of one Graph tab: framework-free, one per page instance, and everything the page decides. React reads it with `useSyncExternalStore` (`getSnapshot`, `subscribe`) and draws the answers.
//
// WHAT IT HOLDS. The REQUEST (connection, resource, instant, depth) is the route's: it is the model's source of truth for what is shown, mirrored into the tab's route when the person changes it (`writeRoute`) and adopted from the route when
// the route changes some other way (`setRoute`: Back, Forward, a link). What the person chose that is not the route's (the filters, the view, the zone, the range, whether the axis shows) is the UI state, kept in the tab's memory.
//
// HOW IT READS. Each thing it reads has a lane (`lane.ts`): one read in flight, a new one ends the one before it, and an answer that arrives for a read that was ended is dropped. After every change `sync` compares what the state wants read with
// what each lane last started, and starts what differs; a read that failed is asked again for the next signal of the host, or when the person asks (`retry`), and never otherwise, so nothing loops. The reads: the access (`Info`: is the history on for the connection, and what it records), the
// names of the types (the plugin's catalog), the neighbourhood, the coverage and the changes for the axis, the versions of the selected resource, and the finder.
//
// FOLLOWING LIVE. The host keeps the page told, through bindings of its graph arm that the page binds while it is attached (`follows`): what the host records of the connection, and what the page shows. Nothing is read by the clock, and the model holds no watch: the host holds one
// for every reader of a binding in the window and tells the page only what is new. A graph that shows now is the answer of a `neighbourhood` binding (`hearGraph`): the host reads once for a change and tells an answer that differs, which the page takes as the graph. It reads no
// changes feed for it and applies nothing. The history of the resource the inspector is on is a `history` binding (`hearDetails`), so that a change of that resource reads its versions though the graph's answer says the same. A comparison that ends now, the History view, the
// Query view and a graph that cannot be read follow a feed of changes (`hearFeed`). Each other part of the page that is kept current (the changes and the coverage of the axis while it is shown, what is recorded in the Query view and on the map, the finder's list while it is drawn)
// reads again once the page was told something since its last read began and none of its reads is in flight: for a graph that shows now that is another answer of it, so the bars of the axis wait for one. The finder also asks again when it is opened. A page that is not told (the
// host does not keep it current, or the page is hidden and so holds nothing) reads nothing again, and reads once when it is told. What the host records of the connection (`recording`) is asked again when the host says it changed, which is how a history that is starting, or was
// cleared, is found out. The page's instant while it follows now is the instant the last answer says it is complete up to (`settled`), or the clock when it names none: it moves when the page reads or is told, and never by itself.
//
// WHAT IS REFUSED. A read that failed, was refused, or was left waiting is asked again for the next signal the page is told of, whatever the page shows. A refusal that can mean that the host closed the history (it has nothing recorded for the connection, it is not reading the kind
// just now, the connection changed) is not told as a failure at once: the page asks what the host records of the connection again (`doubted`), and tells the refusal only if the host says the same. A clearing is said in that answer: the page ends every read, draws nothing of the
// history but that it is clearing, and keeps what the person typed in the finder and selected. A read about a kind the host is listing or trying again (`starting`, `interrupted`) waits for it instead of failing, and the finder asks about no kind that is not recorded.

/** The least time the page says that its graph is being updated once it does, which is when the read again has lasted `PENDING_DELAY_MS`: a read that is quick is not announced, and the mark does not blink. */
export const UPDATING_LEAST_MS = 600;
/** How long typing in the finder rests before it reads. */
export const FIND_REST_MS = 250;
/** The page size of the finder, and the most matches it lists: past that the person narrows the name. */
export const FIND_PAGE = 50;
export const FIND_MOST = 500;
/** The pages the finder reads on its own for one search while the history keeps stopping before it has looked through everything and the pages hold few matches: past that it stops, says so, and waits for the person to ask it to keep looking. */
export const FIND_ROUND_PAGES = 8;
/** The most matches one read of a find holds: the history's own bound on a page. A signal reads the list again, from its start, in one read of as many matches as the list shows, so a list longer than this is cut back to it and the person asks for the rest again. */
export const FIND_READ = 250;
/** The versions of a resource the History view reads in a page. */
export const HISTORY_PAGE = 50;
/** The terminal action runs for one resource incarnation read in a page. */
const ACTION_RUNS_PAGE = 50;
/** The most resources a neighbourhood holds: the history's own bound. */
export const MAX_NODES = 250;
/** The page size of the changes read, and how many pages the density reads: at most this many changes are looked through. */
export const CHANGES_PAGE = 1_000;
export const CHANGES_PAGES = 4;
/** The depth the page uses when neither the route nor the history says one. */
const FALLBACK_DEPTH = 2;
/** How long typing in the editor rests before the tab's memory holds what was typed. */
export const REMEMBER_MS = 500;
const NO_MARKERS: readonly CodeEditorMarker[] = Object.freeze([]);
const NO_VALUES: ReadonlyMap<string, readonly GraphChip[]> = new Map();
const NO_FOLLOWS: Follows = Object.freeze({
  info: undefined,
  feed: undefined,
  graph: undefined,
  details: undefined,
});
/** The most changes the first page of the feed holds: what came after the graph was read, which is few. A page that is cut is not applied, and the graph is read again. */
const FEED_PAGE = 250;

/**
 * What the host records of a connection that decides what it can say of the graph, as a word to compare: whether it is connected and has named its environment, whether its history was cleared, and what it records of each type. What stands of the older details of a type is the host's
 * record of the connection, and it moves with every step of a removal: it is no part of this.
 */
const recordingStampOf = (recording: GraphHistoryRecording | undefined): unknown =>
  recording === undefined
    ? null
    : [
        recording.connected,
        recording.environment,
        recording.cleared ?? '',
        recording.clearing ?? false,
        recording.types.map(({ type, state, partial, details }) => [
          type,
          state,
          partial,
          details ?? null,
        ]),
        recording.unrecordedRelationships,
      ];

/** What the page has heard of the feed it follows: which feed, its first page and the deltas it has counted, and whether the host kept it current when it was last told. */
type FeedHeld = {
  readonly key: string;
  ready: boolean;
  first: unknown;
  counted: number;
  live: boolean | undefined;
};

/** The authority that is current for a kind of a connection, as its plugin was asked for it: a saved route or a link holds the one that was current when it was made, which a binding is refused with. */
type Authority = { value?: string; problem?: Problem; cancel?: () => void };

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
  readonly scene: Scene<GraphResource> | undefined;
  /** The picture is a current flow that asked for live status, drawn as one picture (never a comparison): the page may ask the signals for the value chips of the cards in view. */
  readonly valuesOn: boolean;
  /** Why two ends of a relationship of the picture are linked, asked for by a card that shows it: nothing is read until it is, and the answer is of this picture alone. Absent where the host has no such read, and where the picture is not one: a comparison, or a read that failed again. */
  readonly explainEdge: ExplainEdge | undefined;
  /** What the centre offers: the built-ins that its lines can draw, and the presets of its visual pack. The one in use is always among them. */
  readonly graphLensChoices: readonly GraphLens[];
  /** What the neighbourhood is drawn through now. A preset the person chose that the centre does not offer yet is not the lens until a read offers it. */
  readonly projection: GraphProjection;
  /** What the graph of the statement is drawn through, and whether it is drawn or listed: its own choices, apart from the explorer's. */
  readonly queryProjection: QueryProjection;
  /** The window's setting that shows live status (`graph.liveStatus`) is on and the page draws a flow of now: the canvas may play the changes it draws as motion (`GraphCanvas`' `animate`). Off, rings and a past time draw each change at once. */
  readonly animate: boolean;
  readonly axis: AxisView;
  readonly selection: Selection;
  readonly inspector: NodeInspector | EdgeInspector | StubInspector | MissingInspector | undefined;
  readonly details: Details | undefined;
  /** When the resource the graph is centred on was removed, when the graph says it no longer exists. */
  readonly centreGone: GoneView;
  readonly finder: FinderView;
  readonly ui: UiState;
  /** The page's now, as an instant: while it follows now, the instant its last answer is complete up to (the clock when the answer names none), which moves when the page reads and never by itself; otherwise the clock when the person last moved the page. */
  readonly now: string;
  /** The graph shows now and the host tells the page when it changes: the page is live, and follows now. */
  readonly following: boolean;
  /**
   * What is drawn is an answer the page has reason to take as the graph now: it is attached, the last read answered, and every change told since is in it. Not while a change that was told waits for the read that holds it (a removal, a change told while that read is out, a page that was away or that the host stopped telling and then told again), and not
   * after a read that failed again. It is current again with a read that answers and began after the last change, or when the changes told are applied to it.
   */
  readonly current: boolean;
  /** The host tells the page of changes of the connection it shows: false while the host has not granted what the page follows with, has let go of it, or the page's events do not reach it. A page with nothing to follow is live. */
  readonly live: boolean;
  /** The graph is being read again, and has been for a while: a read that is quick is not announced, and one that was announced stays for a moment (`PENDING_DELAY_MS`, `UPDATING_LEAST_MS`). */
  readonly updating: boolean;
  /** What the page asks the host to keep it told of: the page binds each (`useGraphBinding`) and says what they answer (`hearInfo`, `hearFeed`). Nothing while the page is not attached. */
  readonly follows: Follows;
  /** What the History view is of: the versions of the resource, the gaps, the list they make and the version that is chosen. Nothing while another view is shown. */
  readonly history: HistoryView;
  /** What the comparison of the graph at two times is, while the route names two: its reads, the list of changes, and what is selected in it. */
  readonly compare: CompareState;
  /** What the Query view is: the statement, what came of running it, and what the history holds. */
  readonly query: QueryState;
  /** What the first open of Explore is, while Explore has nothing centred: the map of the connection's kinds, and what the pane beside it says of the connection and of the kind that is chosen on it. */
  readonly schema: SchemaState;
};

export type GraphModelDeps = {
  readonly history: HistoryPort;
  /** The window's resolved visuals, read and followed only for known types. */
  readonly graphVisuals?: VisualReader;
  /** The names of the kinds of a connection: its plugin's catalog. */
  readonly kinds: KindsPort;
  /** The window's connections. Absent: a window with no connection API, which offers none. */
  readonly connections:
    | Pick<ConnectionsStore, 'getSnapshot' | 'subscribe' | 'connect' | 'startUnasked'>
    | undefined;
  readonly recorded: Pick<RecordedStore, 'getSnapshot' | 'subscribe' | 'record'>;
  /** Writes what the person changed into the tab's route: `replace` keeps the history entry, `push` makes a new one. Answers whether the tab is at it: the graph of another connection opens as another tab. */
  readonly writeRoute: (params: Record<string, Json>, how: 'replace' | 'push') => boolean;
  readonly memory: PageMemory;
  /** The wall clock, and a monotonic one for timing a read, both in milliseconds. */
  readonly clock: { readonly now: () => number; readonly tick: () => number };
  readonly timers: Timers;
  /** What the Graph pages of this window remember between them: how the relationships of a connection read, which is asked once, and the resources that were centred. */
  readonly window: WindowMemory;
  /** The runtime's `ResourceClient.ResolveTarget`: the authority that is current for a kind, which a binding of a resource is made with. Absent: the address is bound as it is. */
  readonly authority?: AuthorityClient['resolve'];
};

export type GraphModel = {
  readonly getSnapshot: () => GraphSnapshot;
  readonly subscribe: (listener: () => void) => () => void;
  /** What the host says of what it records of the connection (`GraphSnapshot.follows.info`): when it says another, the access, the bands of the axis and the gaps of the versions are asked again. `binding` is the one it is said of: what is said of another is not heard. */
  readonly hearInfo: (binding: InfoBinding | undefined, heard: Heard<GraphHistoryInfo>) => void;
  /** What the host says of the changes of what the page follows with a feed (`GraphSnapshot.follows.feed`): each is a signal. */
  readonly hearFeed: (binding: FeedBinding | undefined, heard: Heard<GraphFeed<'changes'>>) => void;
  /** The answer of the graph that shows now (`GraphSnapshot.follows.graph`), which is the graph, and its state. `undefined` says that no binding is held, which the page says when it has let go of one. */
  readonly hearGraph: (
    binding: NeighbourhoodBinding | undefined,
    heard: Heard<GraphNeighbourhood> & { readonly refresh?: () => Promise<unknown> },
  ) => void;
  /** The history of the resource the inspector is on (`GraphSnapshot.follows.details`): a change of it reads the versions again. */
  readonly hearDetails: (
    binding: VersionsBinding | undefined,
    heard: Heard<GraphFeed<'history'>>,
  ) => void;
  /** The person went to the finder: the list it holds is asked for again. */
  readonly openFinder: () => void;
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
  /**
   * A lens selects flow; without one, use rings unless the person selects flow with the types' own defaults. Every call says the whole choice: `groupBy` (an empty list turns frames off, `undefined` leaves them to the lens) and `direction`
   * (`undefined` leaves it to the lens) are those of the last call. Rings keep the choices and use none of them. Only a lens or frames that need other facts read again, and turning the drawing never does.
   */
  readonly setProjection: (
    lens: GraphLens | undefined,
    status: boolean,
    layout?: GraphProjection['layout'],
    groupBy?: GraphProjection['groupBy'],
    direction?: GraphProjection['direction'],
  ) => void;
  /** The host's status preference is independent of the tab's lens and layout. Off also excludes status from recorded projections. */
  readonly setLiveStatus: (enabled: boolean) => void;
  /** The result of a statement is drawn from its own nodes and edges, never from a neighbourhood read: a choice here reads nothing. */
  readonly setQueryProjection: (next: QueryProjection) => void;
  /** The chips that a live source says of the cards in view, by node: drawn after each card's own on a current flow, and in the card and the inspector alike. An empty map takes them away. */
  readonly hearValues: (values: ReadonlyMap<string, readonly GraphChip[]>) => void;
  readonly select: (selection: Selection) => void;
  /** Clears the selection when it is of that kind, and leaves it when it is not: the canvas says "no connection selected" as it selects a node, and that must not end the selection it just asked for. */
  readonly deselect: (kind: 'node' | 'edge') => void;
  /** The person's choice about the details pane of the view that is shown (History keeps its own); until they make one the page decides. */
  readonly setDetails: (details: 'open' | 'closed') => void;
  /** How the graph is shown: drawn, or as the list that is its text alternative. */
  readonly setDisplay: (display: UiState['display']) => void;
  /**
   * Which links the page asks the hub to cross when it reads the neighbourhood: the choice is the tab's (its memory, never the route), and a different one reads the graph, the changes around it and the comparison again. The page applies nothing for it: what the hub answers is
   * what is drawn.
   */
  readonly setLinks: (links: UiState['links']) => void;
  /** Shows another view of the page. The History view is about one resource: the one that is selected on the graph when there is one, else the one the graph is centred on. */
  readonly setView: (view: GraphPageView) => void;
  /** Chooses the version the History view says in full, by the id of its row, or none. */
  readonly selectVersion: (id: string | undefined) => void;
  /** Asks for the next page of versions, which is added to the list. */
  readonly loadMoreVersions: () => void;
  /** Asks for the next page of action runs, which is added to the list. */
  readonly loadMoreActionRuns: () => void;
  /** Returns to the newest action runs when older pages are shown. */
  readonly refreshActionRuns: () => void;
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
  /** Chooses the kind the finder looks through, or none (`undefined`). With nothing centred it is the kind chosen on the map. */
  readonly setFinderType: (type: string | undefined) => void;
  readonly setFinderText: (text: string) => void;
  /** Asks for the next page of what the finder found: its matches are added to the list. */
  readonly findMore: () => void;
  /** The editor brings the check lane with it and lets go of it on close. */
  readonly attachChecks: (create: typeof createCheck) => () => void;
  /** The editor brings with it what cuts a text into statements (`partOf`), which the page does not load otherwise, and lets go of it on close. Without it a run sends all of the text. */
  readonly attachParts: (part: typeof partOf) => () => void;
  /** The statement in the editor changed. What a refusal pointed at no longer describes it, so the next snapshot has no markers. */
  readonly setStatement: (text: string) => void;
  /** Where the caret, or the selection, is in the text of the editor, as offsets of it: a run sends the selection, or the statement at the caret when the text holds more than one. Nothing is drawn or read for it. */
  readonly setStatementSelection: (selection: Range) => void;
  /** Opens a new, empty statement tab and shows it. Nothing when the Graph tab holds `MOST_TABS` already. */
  readonly openStatementTab: () => void;
  /** Shows a statement tab. The run in flight in the tab that is left is ended, and says so when the person comes back. */
  readonly selectStatementTab: (id: string) => void;
  /** Closes a statement tab with its answer; the last one left is emptied instead. */
  readonly closeStatementTab: (id: string) => void;
  /** Puts a statement that was run in the window into the tab that is open (`here`: its text is replaced) or into a new one (`new`: nothing when the Graph tab holds `MOST_TABS` already). Nothing is run. */
  readonly openRecent: (text: string, where: 'here' | 'new') => void;
  /** Forgets the statements that were run in the window, for every page of it. */
  readonly clearRecent: () => void;
  /** A parameter's draft is JSON text. Missing or invalid values are marked on submission, not sent. */
  readonly setStatementParam: (name: string, json: string) => void;
  /** Chooses the time a statement reads as of: the time the page shows (now when it shows now), or now. */
  readonly setStatementAt: (at: UiState['statementAt']) => void;
  /** Chooses how many rows a statement is asked for (one of `STATEMENT_SIZES`). The answer that is shown is read again with it, over the text and the time that it was read with, and it stays where it is, with its scroll, until the new one comes. */
  readonly setStatementRows: (rows: number) => void;
  /** Asks for the next step of rows for the answer that is shown, when the rows are what cut it and the step is not past the most the host returns. One read at a time: it does nothing while one is in flight. */
  readonly loadMoreRows: () => void;
  /** Runs the statement in the editor over what the connection records, and ends the run before it. An empty statement is not sent. */
  readonly runStatement: () => void;
  /** Asks only for the plan of the editor's statement. */
  readonly explainStatement: () => void;
  /** Retrying an explanation of shown rows explains those same rows, not intervening edits. */
  readonly retryStatement: () => void;
  /** Return to the table (or its graph), or ask for a plan of the shown answer. Never start a run. */
  readonly showStatementResult: (explain: boolean, view?: 'graph' | 'table') => void;
  /** One bounded walk owned by the displayed answer, separate from Explore. */
  readonly readResultNeighbours: HistoryPort['neighbourhood'];
  /** Ends the run in flight: nothing is delivered for it, and the page says it was cancelled. */
  readonly cancelStatement: () => void;
  /** Asks again for what failed, including an action run page. */
  readonly retry: (
    what:
      | 'access'
      | 'graph'
      | 'coverage'
      | 'changes'
      | 'details'
      | 'finder'
      | 'history'
      | 'gaps'
      | 'actions'
      | 'catalog',
  ) => void;
  /** Starts the connection the page is about, and reads again when the start is over. Its state, while it runs and when it failed, is the `current` choice of `connections`. */
  readonly connect: () => Promise<void>;
  /** Turns recording on for the connection the page is about, and reads again. */
  readonly turnOn: () => Promise<void>;
};

// The range opens on the last week: a day of history is often a handful of bars, and everything is as many as the history holds (the density reads a bounded number of changes), so the week is the range that is read the same in a young history and an old one.
const DEFAULT_UI: UiState = Object.freeze({
  display: 'graph',
  links: 'strong',
  hiddenKinds: [],
  hiddenRelationships: [],
  showRemoved: true,
  details: undefined,
  historyDetails: undefined,
  axisHidden: false,
  zone: 'local',
  preset: '7d',
  finderType: undefined,
  statementAt: 'shown',
  statementRows: STATEMENT_PAGE,
  resultView: 'auto',
});

/** What a statement tab that is not open keeps of its last run: in the page only, never in the memory of the tab. */
type Parked = {
  readonly sent: Sent | undefined;
  readonly view: StatementView;
  readonly paired: StatementAnswer | undefined;
  readonly ran: boolean;
  readonly tableId: number;
  readonly planId: number;
  readonly sentDrafts: Drafts;
};

/** A statement tab: its id, what is in its editor and the drafts of its parameters (those of the open tab are kept up to date apart from the record, and the record is written when it is left), and what its last run came to while it is not open. */
type StatementTab = {
  readonly id: string;
  text: string;
  params: Drafts;
  caret: Range;
  parked: Parked | undefined;
};

/** What the tab's memory held, as far as it is what this model wrote: a part of another shape is the default. */
function uiOf(held: unknown): {
  readonly ui: UiState;
  readonly selection: Selection;
  readonly tabs: readonly Draft[];
  readonly active: string;
  readonly projection: SavedProjection;
  readonly queryProjection: QueryProjection;
} {
  const memory = typeof held === 'object' && held !== null ? (held as Record<string, unknown>) : {};
  const selection = memory.selection;
  const kept =
    typeof selection === 'object' && selection !== null
      ? (selection as Record<string, unknown>)
      : undefined;
  return {
    ui: {
      display: memory.display === 'list' ? 'list' : 'graph',
      links: memory.links === 'off' || memory.links === 'all' ? memory.links : 'strong',
      hiddenKinds: isStrings(memory.hiddenKinds) ? memory.hiddenKinds : [],
      hiddenRelationships: isStrings(memory.hiddenRelationships) ? memory.hiddenRelationships : [],
      showRemoved: memory.showRemoved !== false,
      details:
        memory.details === 'open' || memory.details === 'closed' ? memory.details : undefined,
      historyDetails:
        memory.historyDetails === 'open' || memory.historyDetails === 'closed'
          ? memory.historyDetails
          : undefined,
      axisHidden: memory.axisHidden === true,
      zone: memory.zone === 'utc' ? 'utc' : 'local',
      preset: isRangePresetValue(memory.preset) ? memory.preset : DEFAULT_UI.preset,
      finderType: typeof memory.finderType === 'string' ? memory.finderType : undefined,
      statementAt: memory.statementAt === 'live' ? 'live' : 'shown',
      statementRows:
        STATEMENT_SIZES.find((size) => size === memory.statementRows) ?? STATEMENT_PAGE,
      resultView:
        memory.resultView === 'graph' || memory.resultView === 'table' ? memory.resultView : 'auto',
    },
    selection:
      (kept?.kind === 'node' || kept?.kind === 'edge') && typeof kept.id === 'string'
        ? { kind: kept.kind, id: kept.id }
        : undefined,
    projection: readProjection(memory.projection),
    queryProjection: readProjection(memory.queryProjection).state,
    ...readQuery(memory),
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
function versionsRead(
  history: HistoryPort,
  at: GraphHistoryRequest,
  newest: GraphHistoryRequest | undefined,
): Cancellable<readonly [GraphHistoryResult, GraphHistoryResult | undefined]> {
  const first = history.history(at);
  if (newest !== undefined) {
    return both(first, history.history(newest));
  }

  return cancellable(
    Promise.resolve(first).then((versions) => [versions, undefined] as const),
    () => {
      first.cancel();
    },
  );
}

type ChangesRead = { readonly pages: readonly GraphChanges[]; readonly cut: boolean };

/** What one read of the changes asks: the request, and how many pages of it are read (a read again of what came after the changes held is one page). */
type ChangesAsk = { readonly request: GraphChangesRequest; readonly pages: number };

/** The changes of a window, a page at a time, up to a few pages: it says whether it left some out. */
function readChanges(
  history: HistoryPort,
  base: GraphChangesRequest,
  pages: number,
): Cancellable<ChangesRead> {
  let ended = false;
  let current: Cancellable<GraphChanges> | undefined;
  const promise = (async (): Promise<ChangesRead> => {
    const read: GraphChanges[] = [];
    let cursor = '';
    for (let page = 0; page < pages; page += 1) {
      current = history.changes({ ...base, cursor });
      const answer = await current;
      read.push(answer);
      if (answer.next === '') {
        // A page with no next that the history itself cut (at its own bound) is cut all the same.
        return {
          pages: read,
          cut: answer.truncation.truncated && answer.truncation.causes.includes('rows'),
        };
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

type CompareAsk = {
  readonly a: GraphNeighbourhoodRequest;
  readonly b: GraphNeighbourhoodRequest;
  readonly changes: GraphChangesRequest;
};

/** The neighbourhood at each of two times and the changes between them, read together: ending the read ends all three. */
function readCompare(
  history: HistoryPort,
  asked: CompareAsk,
  pages: number,
): Cancellable<CompareRead> {
  const hoods = both(history.neighbourhood(asked.a), history.neighbourhood(asked.b));
  const changes = readChanges(history, asked.changes, pages);
  return cancellable(
    Promise.all([hoods, changes]).then(([[a, b], read]): CompareRead => ({
      a,
      b,
      changes: read.pages,
      changesCut: read.cut,
    })),
    () => {
      hoods.cancel();
      changes.cancel();
    },
  );
}

const connectionKey = (request: GraphRequest): string =>
  JSON.stringify([request.plugin, request.connection]);

const namesOf =
  (types: ReadonlyMap<string, string>): ((type: string) => string) =>
  (type) =>
    types.get(type) ?? type;

/** What is left of a find after a page: nothing when the history gave no cursor, and no more is offered when the list holds as many matches as it lists at most. */
const moreOf = (next: string, listed: number): FinderMore =>
  next === '' ? { kind: 'end' } : listed >= FIND_MOST ? { kind: 'limit' } : { kind: 'available' };

/** The matches of a page, as the finder lists them: the address a route holds, the host's key for it, how it stands now and, for one that did not exist at the time that was read, when it was removed. */
const foundOf = (page: GraphMatches): Found[] =>
  page.matches.map((match) => ({
    address: match.resource.reference.address,
    name: recordedName(match.attributes),
    addressKey: match.resource.addressKey,
    state: match.state,
    removed: match.removed ? { at: match.removedAt, after: match.removedGap } : undefined,
  }));

/** What a lane that follows the host's signal has read as of: the signals that had come when its last read began (`seen`), and how many times it was asked to read again (`times`), which its key holds. */
type Reread = { seen: number; times: number };
const pace = (): Reread => ({ seen: 0, times: 0 });

/** What a lane's last read left in the page (see `startable`): what it read is drawn (`shown`), nothing is because it was refused or failed or waits for the host (`failed`), or no read of it was made (`nothing`). */
type Drawn = 'nothing' | 'failed' | 'shown';

/**
 * What the axis holds of the changes of its range: the state of the read, the changes (as the strip reads them) and the times and bars made of them, what they are a read of (`range`: the resource, the steps and the preset of the range; `read`: that, the retries and
 * what the host recorded when it was asked), the instant they are complete up to (`settled`, empty when the host named none: what comes after them can then not be joined to them), whether the bars are drawn while a read of the range is under way (`drawn`), how
 * many times the person had asked again when they were read (`retried`) and which resources the graph held then (`members`, empty until a graph is held: the host scopes the changes of a range to the resources of the neighbourhood, so what came after is joined only while
 * the graph holds the same).
 */
type ChangesHeld = {
  readonly state: AxisView['changes'];
  readonly entries: readonly AxisChange[];
  readonly times: readonly bigint[];
  readonly undated: readonly bigint[];
  readonly cut: boolean;
  readonly scanCut: boolean;
  readonly range: string;
  readonly read: string;
  readonly settled: string;
  readonly drawn: boolean;
  readonly retried: number;
  readonly members: string;
};
const IDLE_CHANGES: ChangesHeld = {
  state: 'idle',
  entries: [],
  times: [],
  undated: [],
  cut: false,
  scanCut: false,
  range: '',
  read: '',
  settled: '',
  drawn: false,
  retried: 0,
  members: '',
};

/** The changes of the axis, from the changes that were read. */
const heldChanges = (
  entries: readonly AxisChange[],
  rest: Pick<ChangesHeld, 'cut' | 'scanCut' | 'range' | 'read' | 'settled' | 'retried' | 'members'>,
): ChangesHeld => {
  const pages = [{ nodes: entries, edges: [] }];
  return {
    state: 'ready',
    entries,
    times: changeTimes(pages),
    undated: undatedChangeTimes(pages),
    drawn: true,
    ...rest,
  };
};

/** The changes of the axis, from the whole range that was read. */
const wholeChanges = (
  { pages, cut }: ChangesRead,
  range: string,
  read: string,
  retried: number,
  members: string,
): ChangesHeld =>
  heldChanges(axisChangesOf(pages), {
    cut,
    scanCut: pages.some((page) => page.truncation.causes.includes('scan')),
    range,
    read,
    settled: cut ? '' : (pages[0]?.settled ?? ''),
    retried,
    members,
  });

/** What the axis holds of what was observed: the state of the read, the bands, whether the units in view were cut, and what it is a read of (`base`). */
type CoverageHeld = {
  readonly state: AxisView['coverage'];
  readonly bands: AxisView['bands'];
  readonly unitsCut: boolean;
  readonly base: string;
};
const IDLE_COVERAGE: CoverageHeld = { state: 'idle', bands: undefined, unitsCut: false, base: '' };
const IDLE_ACTIONS: ActionsView = { kind: 'idle' };
const UNAVAILABLE_ACTIONS: ActionsView = { kind: 'unavailable' };

/** An instant in milliseconds: nothing for text that is none. */
const millisOf = (instant: string): number | undefined => {
  const micros = parseInstant(instant);
  return micros === undefined ? undefined : Number(micros / 1000n);
};

export function createGraphModel(deps: GraphModelDeps, params: Params): GraphModel {
  const {
    history,
    kinds,
    connections,
    recorded,
    writeRoute,
    memory,
    clock,
    timers,
    window: shared,
  } = deps;
  const listeners = new Set<() => void>();
  const first = requestOf(params);
  const remembered = uiOf(memory.read());

  // ---- State ----
  let request = first.request;
  // Whether the host keeps the page told of changes, as the binding that carries what it shows says (see `follow`): true when the page follows nothing.
  let told = true;
  let ignored = first.ignored;
  let ui = remembered.ui;
  let selection = remembered.selection;
  let queryProjection = remembered.queryProjection;
  /** The page's instant: the clock until an answer says what it is complete up to, and that while the page follows now. */
  let nowMs = clock.now();
  let info:
    | { readonly kind: 'idle' }
    | { readonly kind: 'loading' }
    | { readonly kind: 'ready'; readonly value: GraphHistoryInfo }
    | { readonly kind: 'failed'; readonly problem: Problem } = { kind: 'idle' };
  /** The instant the person last chose to clear the history of the connection, as the host said it when this page last read what it records of it, or undefined before it read any. Another instant means that what the page drew of the history is of what was deleted. */
  let clearedSeen: string | undefined;
  let kindNames: ReadonlyMap<string, string> = new Map();
  let kindName = namesOf(kindNames);
  let graph: GraphView = { kind: 'idle' };
  /** What the page asks the host to keep it told of now, the instant it began to follow, what each binding last said of itself, what the host last said it records of the connection, and what the feed has told (see `follow`). */
  let followed: Follows = NO_FOLLOWS;
  let followedFrom = '';
  const heardState: {
    info: DataState | undefined;
    feed: DataState | undefined;
    graph: DataState | undefined;
  } = { info: undefined, feed: undefined, graph: undefined };
  let recordingHeard: string | undefined;
  let feedHeld: FeedHeld | undefined;
  /** What the status of the graph binding was asked with, and when it was made: a read that asked for none draws none. */
  let graphAsked = { liveStatus: false, recordedStatus: false, at: 0 };
  /** What the graph binding last told, so that hearing it again says nothing. */
  let graphHeard:
    | { readonly data: GraphNeighbourhood | undefined; readonly state: DataState }
    | undefined;
  /** Reads the graph binding again: the page's Try again. */
  let graphRefresh: (() => Promise<unknown>) | undefined;
  /** The host withholds the graph binding: its view is over, so it is bound again for the next thing that is told. */
  let withheld = false;
  /** The graph binding is to be let go of and made again: the page says when it has let go (`hearGraph`). */
  let unbound = false;
  /** The authority was resolved again for a refusal, which is done once until an answer comes, or until a lookup that failed is made again. */
  let resolvedAgain = false;
  /** An address could not be given an authority: the connection is followed until the graph has one, so that its next change asks again. */
  let unaddressed = false;
  /** The instant from which a graph that shows now and has no binding that tells it anything follows its connection; empty while its own binding follows it. */
  let recoveryFrom = '';
  const authorities = new Map<string, Authority>();
  /** What the binding of the inspector's history has told: its first page and how many changes. */
  let detailsFeed: { key: string; first: GraphHistoryResult; count: number } | undefined;
  /** The newest version the details that are drawn were made of, as text: a first page that says another is a change. */
  let detailsVersion = '';
  let detailsAsk = false;
  let finderAsk = false;
  /** The instant the graph that is drawn was read as of: what the feed of a comparison asks the changes from, so that nothing between the read and the host's watch is lost. */
  let baseSettled = '';
  /** The latest count of signals that a read of a comparison had seen when it began and has answered. */
  let compareAnswered = 0;
  /** The host read the first page of the feed again, from the instant it began (it keeps so many deltas): the feed is bound again, from the instant the read that answers is complete up to, and not before. */
  let rebindFeed = false;
  /** The graph of a time that does not follow the host, or of a comparison, is to be read again though no signal came: what the host records changed, or the host did not keep the page told for a while. */
  let graphOwed = false;
  /**
   * The signals that the graph that is held is known to hold: those that had come when the last read that answered began, or when the feed's changes were last all applied to it. A signal that came after is a change that the graph may not hold, and until a read answers for it (or
   * the page has applied it) the graph is not the graph now (`current`).
   */
  let graphSeen = 0;
  /**
   * How many times what the page holds of the graph was found not to be what a read gives (`invalidations`), and how many of them a read that answered has made good (`made`). The graph that is drawn is read again until they are as many, though the read may fail: what the host told meanwhile is not
   * applied to a graph that is out of date, and a failed read does not make it current.
   */
  let invalidations = 0;
  let made = 0;
  /** Which of the bindings that the host withholds it has said so of, and not said otherwise since: a denial is one episode however many times the host says it again, and the graph is let go of once for it. */
  const denied = { info: new Set<string>(), feed: new Set<string>(), graph: new Set<string>() };
  let coverage: CoverageHeld = IDLE_COVERAGE;
  let changes: ChangesHeld = IDLE_CHANGES;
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
  let actions: ActionsView = IDLE_ACTIONS;
  /** A different resource, incarnation or recording epoch cannot draw runs of the last read. */
  let actionsBase = '';
  let actionsEpoch = 0;
  /** The signals that had come when the last first-page read began. */
  let actionsSeen = 0;
  let actionsNext = '';
  /** A request for more can wait for a first-page read, then use its cursor before another refresh. */
  let actionsRequested: 'next' | 'refresh' | undefined;
  let finderText = '';
  let finderQuery = '';
  let finderResults: FinderResults = { kind: 'idle' };
  /** What the finder's list is of, apart from the page and the retries: another search starts the list again, and the next page of the same one is added to it. */
  let finderBase = '';
  /** The cursor of the page the finder asks for (empty: the first), and the one the last page gave for the page after it. */
  let finderCursor = '';
  let finderNext = '';
  /** What the list the finder holds was last read with (its search, the page it asked for and the retries), or nothing: the list that a signal asks for again, where a page that is not held is asked for as it is. */
  let finderHeld = '';
  /** The pages the finder has read since the person last asked for the search or for more of it, and how many matches they brought: what decides whether it reads the next page on its own. */
  let finderRound = { pages: 0, gained: 0 };
  /** The page being read is one the finder asked for by itself. */
  let finderAuto = false;
  let turningOn = { busy: false, failed: false };

  // What makes a read ask again for what is otherwise the same: the person's retry of a failure, and the host's signal.
  const retries = {
    access: 0,
    graph: 0,
    coverage: 0,
    changes: 0,
    details: 0,
    finder: 0,
    history: 0,
    gaps: 0,
    catalog: 0,
  };
  /** The data signals that came while the page was attached, and the times the host said what it records of the connection changed: a lane compares the first with how many had come when its last read began, and the second is part of what the bands and the gaps are read for. */
  let signals = 0;
  let epoch = 0;
  const rereads = {
    graph: pace(),
    compare: pace(),
    changes: pace(),
    coverage: pace(),
    details: pace(),
    compareDetail: pace(),
    history: pace(),
    catalog: pace(),
    kinds: pace(),
    find: pace(),
    gone: pace(),
    gaps: pace(),
  };
  /** The count of signals when the last read of the graph that has answered began: the changes after the ones the axis holds are read once a graph read that began after the last of theirs has answered, which says whether a resource came or went. */
  let graphAnswered = 0;
  /** What the last graph read was for, apart from reads again: a read for the same base that is asked again keeps drawing the last answer while it runs. */
  let graphBase = '';
  /** The nodes the details are of, and the versions of what is compared at the two times are of: a read again of the same keeps drawing the last. */
  let detailsBase = '';
  let compareDetailBase = '';
  /** The graph that is drawn is being read again, and whether the page says so (see `reading`). */
  let rereading = false;
  let updating = false;
  let updatingSince = 0;
  let updatingWait: (() => void) | undefined;
  let updatingHold: (() => void) | undefined;
  /** The resource that was selected and that what was read last no longer holds: it stays where it was, as a resource that is gone, until the person selects another. */
  let ghost: SceneGhost<GraphResource> | undefined;
  /**
   * The statement tabs of the Graph tab, and the one that is open. What the open tab holds is the page's own while the person types (`statementText`, `drafts`, and everything of the last run below), and is written into its record when the person leaves it: the
   * others keep their text, their drafts and what their last run came to (`parked`), in the page and nowhere else.
   */
  const tabs: StatementTab[] = remembered.tabs.map(({ id, statement, params }) => ({
    id,
    text: statement,
    params,
    caret: { start: 0, end: 0 },
    parked: undefined,
  }));
  let activeTab = remembered.active;
  const opening = tabs.find(({ id }) => id === activeTab);
  /** The statement in the editor: the page's own while the person types, and the tab's memory holds it when typing rests. */
  let statementText = opening?.text ?? '';
  let parameters = parametersOf(normalised(statementText));
  let drafts = opening?.params ?? {};
  let sentDrafts = drafts;
  /** Where the caret or the selection is in the editor, which decides what a run sends, and what reads it (the editor's). */
  let caret: Range = { start: 0, end: 0 };
  let cutter: typeof partOf | undefined;
  /** The part of the text that a run would send now (none: all of it), made again only when the text or the caret is another. */
  let partHeld:
    | {
        readonly text: string;
        readonly caret: Range;
        readonly cutter: typeof partOf | undefined;
        readonly part: Range | undefined;
      }
    | undefined;
  const partNow = (): Range | undefined => {
    if (
      partHeld === undefined ||
      partHeld.text !== statementText ||
      partHeld.caret !== caret ||
      partHeld.cutter !== cutter
    ) {
      partHeld = { text: statementText, caret, cutter, part: cutter?.(statementText, caret) };
    }

    return partHeld.part;
  };

  const partKey = (): string => {
    const part = partNow();
    return part === undefined ? '' : `${part.start}:${part.end}`;
  };

  /** At most the other result of the same request. Switching views must never start a run. */
  let paired: StatementAnswer | undefined;
  let statementRan = false;
  let tableId = 0;
  let planId = 0;
  /** What the last run sent, what came of it, and how many runs there were: the key of the one in flight. */
  let statementSent: Sent | undefined;
  let statementView: StatementView = { kind: 'idle' };
  let checked: ReturnType<typeof refusalOf> | null | undefined;
  let statementRuns = 0;
  /** The budget belongs to the caller, not the statement or the connection. Keep the person's saved page size separate. */
  let statementLimit: number | undefined;
  const rememberBudget = ({ budget }: GraphStatementResult): void => {
    if (budget !== undefined) {
      statementLimit = budget.unbounded ? Number.POSITIVE_INFINITY : budget.rows;
    }
  };

  const pageRows = (): number => Math.min(ui.statementRows, statementLimit ?? ui.statementRows);
  /** The shown answer is being read again with another page size: it stays until the new one comes, and nothing else is read meanwhile. */
  let statementAgain = false;
  let catalog: CatalogView = { kind: 'idle' };
  /** How the kinds of the connection are joined, as the history says it: what the examples are made from. None until it says, and when it never does. */
  let joins: readonly Join[] = [];
  /** Which kinds of the connection carry which label keys, as the history says it: what the example of a label is made from. None until it says, and when it never does. */
  let carriers: readonly Carrier[] = [];
  /** How the reads of how the kinds are joined, and of which keys they carry, have come to: the map says that it does not know when it was not read, and never draws it as none. */
  let joinsRead: Read = 'idle';
  /** The history stopped looking (`scan`) before it knew which way some of the relationships read: the map says that some lines are drawn with no head. */
  let joinsCut = false;
  let carriersRead: Read = 'idle';
  /** The map is asked which keys the kinds carry once a kind has been chosen on it, and goes on asking for as long as it is shown. */
  let labelKeysAsked = false;
  /** The provider that serves the kinds of the connection: what the address of a resource of an answer names. */
  let kindProvider = '';
  /** The catalog of the kinds could not be read: the next signal asks for it again. */
  let kindsFailed = false;
  /** The reads of the history that wait for what the host says it records of the connection (see `doubted`): each is settled when an answer is in. */
  const accessWaiters = new Set<() => void>();
  let rememberRest: (() => void) | undefined;

  // ---- Lanes ----
  /** What the page knows of what the host reads of the connection, as one string: the access, and the state of each kind. Another one after a read was refused means that the host's word changed meanwhile (see `doubted`). */
  const accessStamp = (): string => {
    const now = accessOf(setupFor());
    return now.kind === 'ready' || now.kind === 'unrecordable'
      ? JSON.stringify([now.kind, now.recording.types.map((type) => [type.type, type.state])])
      : now.kind;
  };

  /** Asks the host what it records of the connection again, unless that is being asked, and settles once an answer is in; `leave` ends the wait for a read that was ended. */
  const reasked = (): { readonly answer: Promise<void>; readonly leave: () => void } => {
    let leave = (): void => undefined;
    // The app's TypeScript library (ES2023) has no `Promise.withResolvers`: the promise is made with the executor.
    const answer = new Promise<void>((resolve) => {
      accessWaiters.add(resolve);
      leave = () => {
        accessWaiters.delete(resolve);
      };
    });
    if (!infoLane.busy()) {
      retries.access += 1;
      sync();
    }

    return { answer, leave };
  };

  /** The answer about the connection is in: the reads that waited for it go on. */
  const answered = (): void => {
    const waiting = [...accessWaiters];
    accessWaiters.clear();
    for (const resolve of waiting) {
      resolve();
    }
  };

  /**
   * A read of the history that is refused in a way that can mean the host has closed it (it has nothing recorded for the connection, it is not reading the kind just now, the connection changed) is not told as a failure at once. The host may have closed the history since the page
   * last asked what it records of the connection (a person cleared it, a kind was interrupted), and it says so in `Info`: the page asks it again, and waits for the answer. When the answer says what it said before, the refusal is the read's own and is told. When it says
   * another (the page is not ready to read, or a kind is in another state), the page has already decided what it reads, and a read that it still wants is asked once more: the refusal is not told, since it was of what the host no longer says.
   */
  function doubted<Request, Answer>(
    read: (request: Request) => Cancellable<Answer>,
  ): (request: Request) => Cancellable<Answer> {
    return (asked) => {
      let ended = false;
      let current: Cancellable<Answer> | undefined;
      let leave: (() => void) | undefined;
      const promise = (async (): Promise<Answer> => {
        current = read(asked);
        try {
          return await current;
        } catch (error) {
          if (ended || !mayBeClosed(error)) {
            throw error;
          }

          const before = accessStamp();
          const waiting = reasked();
          leave = waiting.leave;
          await waiting.answer;
          if (ended || accessStamp() === before) {
            throw error;
          }

          current = read(asked);
          return current;
        }
      })();
      return cancellable(promise, () => {
        ended = true;
        current?.cancel();
        leave?.();
      });
    };
  }

  const infoLane = createLane((asked: { readonly pluginID: string; readonly connection: string }) =>
    history.info({ pluginID: asked.pluginID, route: { connection: asked.connection } }),
  );
  const kindsLane = createLane((asked: { readonly plugin: string; readonly connection: string }) =>
    kinds(asked.plugin, asked.connection),
  );
  const graphLane = createLane(
    doubted((asked: GraphNeighbourhoodRequest) => history.neighbourhood(asked)),
  );
  const coverageLane = createLane(
    doubted((asked: Parameters<HistoryPort['coverage']>[0]) => history.coverage(asked)),
  );
  const changesLane = createLane(
    doubted((asked: ChangesAsk) => readChanges(history, asked.request, asked.pages)),
  );
  // The versions of a resource of another connection are the history of that connection: a refusal of them says nothing of what the page's own connection records, so it is not asked again for them (`doubted`), and it is told as it comes.
  type VersionsAsk = {
    readonly at: GraphHistoryRequest;
    readonly newest: GraphHistoryRequest | undefined;
    readonly foreign: boolean;
  };
  const ownVersions = doubted((asked: VersionsAsk) =>
    versionsRead(history, asked.at, asked.newest),
  );
  const versionsOf = (
    asked: VersionsAsk,
  ): Cancellable<readonly [GraphHistoryResult, GraphHistoryResult | undefined]> =>
    asked.foreign ? versionsRead(history, asked.at, asked.newest) : ownVersions(asked);
  const detailsLane = createLane(versionsOf);
  const findLane = createLane(doubted((asked: GraphFindRequest) => history.find(asked)));
  const goneLane = createLane(doubted((asked: GraphHistoryRequest) => history.history(asked)));
  const historyLane = createLane(doubted((asked: GraphHistoryRequest) => history.history(asked)));
  const gapsLane = createLane(
    doubted((asked: Parameters<HistoryPort['coverage']>[0]) => history.coverage(asked)),
  );
  const actionsLane = createLane((asked: GraphActionRunsRequest) => history.actionRuns(asked));
  const compareLane = createLane(
    doubted((asked: CompareAsk) => readCompare(history, asked, CHANGES_PAGES)),
  );
  const compareDetailLane = createLane(versionsOf);
  const statementLane = createLane((asked: GraphStatementRequest) => history.statement(asked));
  const statementAt = () => (ui.statementAt === 'live' ? '' : (request.at ?? ''));
  let check: ReturnType<typeof createCheck> | undefined;
  let checkingAt: string | undefined;
  const stopChecking = (): void => {
    check?.stop();
    checked = undefined;
    checkingAt = undefined;
  };

  const catalogLane = createLane(doubted((asked: GraphCatalogRequest) => history.catalog(asked)));
  const joinsLane = createLane((asked: GraphStatementRequest) => history.statement(asked));
  const carriersLane = createLane((asked: GraphStatementRequest) => history.statement(asked));
  /** Every lane, to end them all. */
  const lanes: ReadonlyArray<{ readonly stop: () => void }> = [
    infoLane,
    kindsLane,
    graphLane,
    coverageLane,
    changesLane,
    detailsLane,
    findLane,
    goneLane,
    historyLane,
    gapsLane,
    actionsLane,
    compareLane,
    compareDetailLane,
    statementLane,
    { stop: stopChecking },
    catalogLane,
    joinsLane,
    carriersLane,
  ];
  let findRest: (() => void) | undefined;

  // ---- Derived ----
  const setupFor = (): ConnectionsView => {
    if (connections === undefined) {
      return { kind: 'failed' };
    }

    const known = connections.getSnapshot();
    const list = recorded.getSnapshot();
    if (
      list.phase === 'failed' ||
      (known.loaded && known.failed && known.connections.length === 0)
    ) {
      return { kind: 'failed' };
    }

    if (list.phase === 'loading' || !known.loaded) {
      return { kind: 'loading' };
    }

    const choices = known.connections.map((connection): Choice => ({
      plugin: connection.plugin,
      key: connection.key,
      name: connection.label ?? connection.name,
      connected: connection.state === 'connected',
      connecting: connection.state === 'connecting' || connection.busy === 'connecting',
      stopped:
        connection.state === 'disconnected' &&
        connection.held !== true &&
        connection.busy === undefined &&
        connection.moved === undefined,
      failure:
        connection.state === 'connected' ||
        connection.state === 'connecting' ||
        connection.state === 'disconnected'
          ? undefined
          : (connection.reason ?? ''),
      recorded: recordsConnection(list, { plugin: connection.plugin, connection: connection.key }),
    }));
    const current = choices.find(
      (choice) => choice.plugin === request.plugin && choice.key === request.connection,
    );
    // Nothing is recorded when the person chose none, or when every connection there is was left out: a window with no connection yet has left none out.
    const nothingRecorded =
      list.mode === 'all'
        ? choices.length > 0 && choices.every((choice) => !choice.recorded)
        : list.chosen.length === 0;
    return { kind: 'ready', choices, current, nothingRecorded };
  };

  const candidates = (view: ConnectionsView): readonly Choice[] =>
    view.kind === 'ready'
      ? view.choices.filter((choice) => choice.recorded && choice.connected)
      : [];

  const accessOf = (view: ConnectionsView): Access => {
    if (request.connection === '') {
      if (view.kind === 'loading') {
        return { kind: 'loading' };
      }

      if (view.kind === 'failed') {
        return { kind: 'none', why: 'unreadable' };
      }

      const open = candidates(view);
      return open.length > 1
        ? { kind: 'choose' }
        : open.length === 1
          ? { kind: 'loading' }
          : { kind: 'none', why: view.nothingRecorded ? 'nothing-recorded' : 'none-connected' };
    }

    if (info.kind === 'failed') {
      return { kind: 'failed', problem: info.problem };
    }

    if (info.kind !== 'ready') {
      return { kind: 'loading' };
    }

    const { value } = info;
    if (!value.available) {
      // A build without the history provider answers `notInBuild`, and any other reason is the file.
      return value.reason === 'off'
        ? { kind: 'off', whole: !recorded.getSnapshot().on }
        : { kind: 'unavailable', reason: value.reason === 'notInBuild' ? 'notInBuild' : 'file' };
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
    const following = recording.types.some(
      (type) =>
        type.state === 'recording' || type.state === 'starting' || type.state === 'interrupted',
    );
    if (recording.types.length > 0 && !following) {
      return { kind: 'unrecordable', recording };
    }

    if (!recording.environment) {
      return { kind: 'starting', recording };
    }

    return {
      kind: 'ready',
      recording,
      historyStart: value.historyStart,
      depth:
        value.neighbourhoodDepth >= 1
          ? Math.min(MAX_DEPTH, value.neighbourhoodDepth)
          : FALLBACK_DEPTH,
    };
  };

  const depthOf = (access: Access): number =>
    request.depth ?? (access.kind === 'ready' ? access.depth : FALLBACK_DEPTH);

  const instantNow = (): string => instantFromMillis(nowMs);

  const rangeNow = (access: Access) => {
    const start = access.kind === 'ready' ? parseInstant(access.historyStart) : undefined;
    const now = parseInstant(instantNow()) ?? 0n;
    return presetRange(ui.preset, now, start);
  };

  // ---- Snapshots ----
  let cached: GraphSnapshot | undefined;
  let scene:
    | {
        readonly read: unknown;
        readonly marks: unknown;
        readonly liveStatus: boolean;
        readonly recordedStatus: boolean;
        readonly missing: boolean;
        readonly pictureAt: string | undefined;
        readonly ghost: SceneGhost<GraphResource> | undefined;
        readonly hiddenKinds: UiState['hiddenKinds'];
        readonly hiddenRelationships: UiState['hiddenRelationships'];
        readonly showRemoved: boolean;
        readonly names: ReadonlyMap<string, string>;
        readonly direction: Scene<GraphResource>['direction'];
        value: Scene<GraphResource>;
      }
    | undefined;
  /** The accepted read explicitly requested recorded facts for the inspector, independently of live marks. */
  let recordedStatusRead = false;

  /** A retained picture can outlive the permission or freshness of its status facts. Only a successful read can restore them. Whether anything was retired. */
  const retireStatus = (): boolean => {
    const recorded = recordedStatusRead;
    recordedStatusRead = false;
    if (graph.kind !== 'ready' || !graph.data.liveStatus) {
      return recorded;
    }

    graph = { ...graph, data: { ...graph.data, liveStatus: false } };
    return true;
  };

  // A lens or a pack can change the picture without changing the facts the next read needs. Turning the drawing changes neither the picture's lines nor its facts.
  const projection = createGraphVisuals(deps.graphVisuals, remembered.projection, (cause) => {
    if (cause !== 'visuals') {
      remember();
    }

    if (cause !== 'direction') {
      scene = undefined;
      if (!projection.currentStatus && !projection.recordedStatus) {
        retireStatus();
      }

      sync();
    }

    emit();
  });

  /** What the instant of a picture says to its cards: the instant while a resource was made lately enough to say an age as of it (`graphAgesMatter`), else nothing, which is what a card of such a read says at any instant. */
  let aged:
    | {
        readonly read: GraphData['read'];
        readonly instant: string | undefined;
        readonly says: string | undefined;
      }
    | undefined;
  const instantSaid = (
    read: GraphData['read'],
    instant: string | undefined,
  ): string | undefined => {
    if (aged?.read !== read || aged.instant !== instant) {
      aged = {
        read,
        instant,
        says:
          instant !== undefined && graphAgesMatter(read.nodes, parseInstant(instant))
            ? instant
            : undefined,
      };
    }

    return aged.says;
  };

  /** The scene of what was read, with the resource that was selected and is no longer read drawn where it was, as one that is gone, until another is selected. */
  const sceneNow = (): Scene<GraphResource> | undefined => {
    if (graph.kind !== 'ready') {
      return undefined;
    }

    const read = graph.data.read;
    const marks = compareView.kind === 'ready' ? compareView.data.marks : undefined;
    const kept =
      ghost !== undefined && selection?.kind === 'node' && selection.id === ghost.id
        ? ghost
        : undefined;
    // Status is drawn only from a read that asked for it while the preference holds, and only while the answer is current: a read that failed again or a feed that is not kept current leaves the last picture without it.
    const fresh =
      graph.stale === undefined && (followed.graph === undefined ? feedHeld?.live !== false : told);
    const liveStatus = fresh && projection.liveStatus && graph.data.liveStatus === true;
    const recordedStatus = fresh && projection.recordedStatus && recordedStatusRead;
    // What is not there is said of now alone, by an answer that is kept current.
    const missing = fresh && graph.data.at === undefined && compareView.kind === 'off';
    const { layout, lens, groupBy, direction } = projection.active;
    // The picture's own instant, for the age a flow's card says of what was made lately: the one asked for, or the host's watermark of the read of now, never the clock. It moves with every read, and moves the picture only while a resource is young
    // enough to say an age: a read of nothing so new is not drawn again for it. Rings draw no age, so it never makes them again.
    const pictureAt =
      layout === 'flow'
        ? instantSaid(
            read,
            graph.data.at ?? (graph.data.settled === '' ? undefined : graph.data.settled),
          )
        : undefined;
    if (
      scene?.read !== read ||
      scene.marks !== marks ||
      scene.liveStatus !== liveStatus ||
      scene.recordedStatus !== recordedStatus ||
      scene.missing !== missing ||
      scene.pictureAt !== pictureAt ||
      scene.ghost !== kept ||
      scene.hiddenKinds !== ui.hiddenKinds ||
      scene.hiddenRelationships !== ui.hiddenRelationships ||
      scene.showRemoved !== ui.showRemoved ||
      scene.names !== kindNames
    ) {
      const drawn = sceneOf(read, {
        hiddenKinds: new Set(ui.hiddenKinds),
        hiddenRelationships: new Set(ui.hiddenRelationships),
        showRemoved: ui.showRemoved,
        kindName,
        words: SCENE_WORDS,
        // The comparison union can retain the earlier row when the later end only names a reference.
        marks:
          (liveStatus || recordedStatus) && compareView.kind === 'ready'
            ? { ...compareView.data.marks, unknown: compareView.data.unknown }
            : marks,
        layout,
        lens,
        groupBy,
        graphVisuals: deps.graphVisuals,
        formatUnit,
        liveStatus,
        recordedStatus,
        missing,
        isStatusRole,
        isSeverity,
        parseInstant,
        pictureAt,
      });
      const said =
        compareView.kind === 'ready' ? sayReplaced(drawn, compareView.data.replaced) : drawn;
      const value = kept === undefined ? said : withGhost(said, kept, SCENE_WORDS);
      scene = {
        read,
        marks,
        liveStatus,
        recordedStatus,
        missing,
        pictureAt,
        ghost: kept,
        hiddenKinds: ui.hiddenKinds,
        hiddenRelationships: ui.hiddenRelationships,
        showRemoved: ui.showRemoved,
        names: kindNames,
        direction: value.direction,
        value,
      };
    }

    // Turning the drawing keeps the same nodes, lines and memberships. Clearing the choice restores the direction the lens asks for.
    const facing = layout === 'flow' ? (direction ?? scene.direction) : scene.direction;
    if (scene.value.direction !== facing) {
      scene.value = { ...scene.value, direction: facing };
    }

    return scene.value;
  };

  /** What a live source said of the cards in view, by node (`hearValues`). */
  let values: ReadonlyMap<string, readonly GraphChip[]> = NO_VALUES;
  let valued:
    | {
        readonly base: Scene<GraphResource>;
        readonly values: ReadonlyMap<string, readonly GraphChip[]>;
        readonly value: Scene<GraphResource>;
      }
    | undefined;

  /** The cards of a picture that values are on, each with its own chips and then the values of its measures. A card that is not present has none; the scene is the same object while neither it nor the values changed. */
  const withValues = (
    base: Scene<GraphResource> | undefined,
    on: boolean,
  ): Scene<GraphResource> | undefined => {
    if (base === undefined || values.size === 0 || !on) {
      return base;
    }

    if (valued?.base !== base || valued.values !== values) {
      const nodes = base.nodes.map((node) => {
        const more = values.get(node.id);
        return more === undefined || node.state !== 'present'
          ? node
          : { ...node, chips: [...(node.chips ?? []), ...more] };
      });
      valued = { base, values, value: { ...base, nodes } };
    }

    return valued.value;
  };

  /** The explanations of the relationships of one picture: made with it and let go of with it, so that an answer is never of another. */
  let explaining:
    | {
        readonly data: GraphData;
        readonly scene: Scene<GraphResource>;
        readonly ask: ExplainEdge;
        readonly stop: () => void;
      }
    | undefined;

  const stopExplaining = (): void => {
    explaining?.stop();
    explaining = undefined;
  };

  /** The host refused an explanation as it would refuse any read of the connection: what the page may read of it is asked again. */
  const refused = (): void => {
    retries.access += 1;
    sync();
    emit();
  };

  const explainerOf = (base: Scene<GraphResource> | undefined): ExplainEdge | undefined => {
    const read = deps.history.explain;
    if (
      read === undefined ||
      base === undefined ||
      attached === 0 ||
      graph.kind !== 'ready' ||
      graph.stale !== undefined ||
      request.compare !== undefined
    ) {
      stopExplaining();
      return undefined;
    }

    if (explaining?.data !== graph.data || explaining.scene !== base) {
      stopExplaining();
      explaining = {
        data: graph.data,
        scene: base,
        ...edgeExplanations(
          read,
          {
            data: graph.data,
            scene: base,
            at: graph.data.at ?? '',
            plugin: request.plugin,
            connection: request.connection,
          },
          refused,
        ),
      };
    }

    return explaining.ask;
  };

  const finderOf = (access: Access): FinderView => {
    const types: FinderType[] =
      access.kind === 'ready'
        ? access.recording.types
            .filter(
              (type) =>
                type.state === 'recording' ||
                type.state === 'starting' ||
                type.state === 'interrupted' ||
                type.state === 'incomplete' ||
                type.state === 'stopped',
            )
            .map((type) => ({ id: type.type, label: kindName(type.type), partial: type.partial }))
            .sort((a, b) => a.label.localeCompare(b.label))
        : [];
    const chosen =
      ui.finderType !== undefined && types.some((type) => type.id === ui.finderType)
        ? ui.finderType
        : undefined;
    return { types, type: chosen, text: finderText, results: finderResults };
  };

  let listCache:
    | {
        readonly versions: readonly GraphVersion[];
        readonly complete: boolean;
        readonly gaps: GapsView;
        readonly start: string;
        readonly value: VersionRows;
      }
    | undefined;
  let detailCache:
    | {
        readonly entry: VersionRowEntry;
        readonly details: GraphHistoryDetails | undefined;
        readonly value: VersionDetail;
      }
    | undefined;

  /** The rows of the list of versions: made again only when the versions, the gaps or the start of the history are not what they were made of. */
  const rowsNow = (access: Access): VersionRows | undefined => {
    if (versions.kind !== 'ready' || access.kind !== 'ready') {
      return undefined;
    }

    const complete = versions.more.kind === 'end';
    if (
      listCache?.versions !== versions.versions ||
      listCache.complete !== complete ||
      listCache.gaps !== gaps ||
      listCache.start !== access.historyStart
    ) {
      listCache = {
        versions: versions.versions,
        complete,
        gaps,
        start: access.historyStart,
        value: versionRowsOf({
          versions: versions.versions,
          complete,
          gaps: gaps.kind === 'ready' ? gaps.spans : undefined,
          historyStart: access.historyStart,
          words: VERSION_WORDS,
          kit: GRAPH_KIT,
        }),
      };
    }

    return listCache.value;
  };

  const selectedEntryOf = (list: VersionRows | undefined): VersionRowEntry | undefined => {
    if (list === undefined || historySelected === null || versions.kind !== 'ready') {
      return undefined;
    }

    const chosen = historySelected === undefined ? undefined : list.entries.get(historySelected);
    if (chosen !== undefined) {
      return chosen;
    }

    const id = defaultVersionRow(list, versions.versions, request.at, GRAPH_KIT);
    return id === undefined ? undefined : list.entries.get(id);
  };

  const historyOf = (access: Access): HistoryView => {
    const list = rowsNow(access);
    const subject = request.resource;
    const kind =
      access.kind === 'ready' && subject !== undefined
        ? access.recording.types.find((type) => type.type === subject.type)?.details
        : undefined;
    const entry = selectedEntryOf(list);
    let selected: VersionDetail | undefined;
    if (entry !== undefined) {
      if (detailCache?.entry !== entry || detailCache.details !== kind) {
        detailCache = {
          entry,
          details: kind,
          value: versionDetailOf(entry, kind, VERSION_WORDS, GRAPH_KIT),
        };
      }

      selected = detailCache.value;
    }

    return { versions, gaps, list, selectedId: entry?.id, selected, actions };
  };

  let compareCache:
    | {
        readonly data: CompareData;
        readonly names: ReadonlyMap<string, string>;
        readonly bands: AxisView['bands'];
        readonly to: string;
        readonly gaps: readonly TimeSpan[] | undefined;
        readonly rows: ChangeRows;
      }
    | undefined;

  /** What the comparison is: the list of changes (made again only when what it is made of changes), and the row of it that stands for what is selected. */
  const compareStateNow = (): CompareState => {
    if (compareView.kind !== 'ready') {
      return {
        view: compareView,
        rows: undefined,
        gaps: undefined,
        selectedRowId: undefined,
        detail: compareDetail,
      };
    }

    const { data } = compareView;
    const to = data.b === 'live' ? instantNow() : data.b;
    if (
      compareCache?.data !== data ||
      compareCache.names !== kindNames ||
      compareCache.bands !== coverage.bands ||
      compareCache.to !== to
    ) {
      const gaps = gapsIn(coverage.bands, { from: data.a, to });
      compareCache = {
        data,
        names: kindNames,
        bands: coverage.bands,
        to,
        gaps,
        rows: changeRowsOf({
          changes: data.changes,
          gaps: gaps ?? [],
          kindName,
          relationshipName: relationshipWord,
          nodes: data.read.nodes,
        }),
      };
    }

    const { rows, gaps } = compareCache;
    const drawn = sceneNow();
    const picked = selection;
    const edge = picked?.kind === 'edge' ? drawn?.edgeById.get(picked.id) : undefined;
    const selectedRowId = rows.rows.find((row) => {
      const target = row.kind === 'change' ? rows.targets.get(row.id) : undefined;
      return target === undefined
        ? false
        : picked?.kind === 'node'
          ? target.kind === 'node' && target.id === picked.id
          : edge !== undefined &&
            target.kind === 'edge' &&
            target.type === edge.edge.type &&
            target.source === edge.source &&
            target.target === edge.target;
    })?.id;
    return { view: compareView, rows, gaps, selectedRowId, detail: compareDetail };
  };

  /** Undoing an edit restores the answer. A draft for a name no longer in the statement does not change that answer. `text` is the text of the editor, which is what a run that sent a part of it is told from. */
  const edited = (text: string): boolean =>
    statementSent !== undefined &&
    (text !== (statementSent.within?.text ?? statementSent.text) ||
      (drafts !== sentDrafts &&
        parameters.some(({ name }) => draftOf(drafts, name) !== draftOf(sentDrafts, name))));

  /** Whether the part that a run would send now is the one the last run sent: the refusal of a run is drawn for that part, and the check of another is drawn for the others. */
  const sentIsActive = (): boolean => {
    const part = partNow();
    const within = statementSent?.within;
    if (part === undefined || within === undefined) {
      return part === undefined && within === undefined;
    }

    return (
      normalised(statementText.slice(0, part.start)).length === within.start &&
      normalised(statementText.slice(part.start, part.end)).length === statementSent?.text.length
    );
  };

  /** The tabs as the snapshot says them, the same list until a tab opens, closes or its text changes. */
  let tabsHeld: QueryState['tabs'] = [];
  const tabsNow = (): QueryState['tabs'] => {
    const next = tabs.map(({ id, text }) => ({
      id,
      text: id === activeTab ? statementText : text,
    }));
    if (
      next.length !== tabsHeld.length ||
      next.some(
        ({ id, text }, index) => id !== tabsHeld[index]?.id || text !== tabsHeld[index].text,
      )
    ) {
      tabsHeld = next;
    }

    return tabsHeld;
  };

  /** Keep the same marker array until a change, so the editor does not draw it again. */
  const queryNow = (): QueryState => {
    const changed = edited(normalised(statementText));
    const fault =
      statementView.kind === 'refused' &&
      !changed &&
      statementSent?.at === statementAt() &&
      sentIsActive()
        ? statementView
        : checked;
    return {
      text: statementText,
      part: partNow(),
      caret,
      tabs: tabsNow(),
      activeTab,
      tabsFull: tabs.length >= MOST_TABS,
      recent: shared.statements.list(),
      parameters,
      params: drafts,
      paired,
      ran: statementRan,
      resultId: statementSent?.explain ? planId : tableId,
      sent: statementSent,
      view: statementView,
      checked: fault,
      markers: fault?.markers ?? NO_MARKERS,
      changed,
      rows: pageRows(),
      rowLimit: statementLimit,
      again: statementAgain,
      at: statementAt(),
      catalog,
      joins,
      carriers,
      provider: kindProvider,
    };
  };

  let schemaHeld:
    | {
        readonly catalog: unknown;
        readonly joins: readonly Join[];
        readonly joinsRead: Read;
        readonly joinsCut: boolean;
        readonly recording: unknown;
        readonly names: ReadonlyMap<string, string>;
        readonly provider: string;
        readonly map: SchemaMap;
      }
    | undefined;

  /** The map of the kinds of the connection. Made again only when what it is made of changed, and a read that says what the last said keeps the last map, so that what the canvas draws of it is not made again. */
  const schemaMap = (
    access: Access,
    held: Extract<CatalogView, { readonly kind: 'ready' }>['catalog'],
  ): SchemaMap => {
    const recording = access.kind === 'ready' ? access.recording : undefined;
    if (
      schemaHeld?.catalog !== held ||
      schemaHeld.joins !== joins ||
      schemaHeld.joinsRead !== joinsRead ||
      schemaHeld.joinsCut !== joinsCut ||
      schemaHeld.recording !== recording ||
      schemaHeld.names !== kindNames ||
      schemaHeld.provider !== kindProvider
    ) {
      const made = schemaOf({
        catalog: held,
        joins: joinsRead === 'ready' ? joins : [],
        sensesCut: joinsRead === 'ready' && joinsCut,
        recording,
        kindName,
        provider: kindProvider,
      });
      schemaHeld = {
        catalog: held,
        joins,
        joinsRead,
        joinsCut,
        recording,
        names: kindNames,
        provider: kindProvider,
        map: schemaHeld !== undefined && sameSchema(schemaHeld.map, made) ? schemaHeld.map : made,
      };
    }

    return schemaHeld.map;
  };

  /** What the first open is: nothing unless Explore shows the map. */
  const schemaNow = (access: Access): SchemaState => {
    if (!mapShown(access)) {
      return NO_SCHEMA;
    }

    const view: SchemaView =
      catalog.kind === 'ready'
        ? { kind: 'ready', map: schemaMap(access, catalog.catalog), stale: catalog.stale }
        : catalog.kind === 'failed'
          ? { kind: 'failed', problem: catalog.problem }
          : { kind: 'loading' };
    const told = info.kind === 'ready' ? info.value : undefined;
    return {
      shown: true,
      view,
      joins: joinsRead,
      labelKeys: { read: carriersRead, carriers },
      selected:
        view.kind === 'ready' && ui.finderType !== undefined && view.map.byToken.has(ui.finderType)
          ? ui.finderType
          : undefined,
      recent: shared.recent(connectionKey(request)),
      // The host tells the size of the connection's history to the person's own window and says zero to every other: zero is no figure.
      usedBytes: told === undefined || told.size.usedBytes === 0 ? undefined : told.size.usedBytes,
      updates:
        told?.promptness === 'live' || told?.promptness === 'economy' ? told.promptness : undefined,
    };
  };

  const build = (): GraphSnapshot => {
    const view = setupFor();
    const access = accessOf(view);
    const drawn = sceneNow();
    // The picture is a current flow of live status, as one picture: a comparison has two, and the status of neither is the person's now. `sceneNow` is read first, so the memo is of this picture.
    const valuesOn =
      drawn !== undefined && scene?.liveStatus === true && request.compare === undefined;
    const now = withValues(drawn, valuesOn);
    const nowInstant = instantNow();
    const range = rangeNow(access);
    const span = (parseInstant(range.to) ?? 0n) - (parseInstant(range.from) ?? 0n);
    const minutes = bucketMinutesFor(span);
    const historyStart = access.kind === 'ready' ? parseInstant(access.historyStart) : undefined;
    const presets = presetsForRecord(parseInstant(nowInstant) ?? 0n, historyStart);
    const chosen = selection;
    const node =
      chosen?.kind === 'node' && now !== undefined
        ? (inspectNode(now, chosen.id) ??
          inspectStub(now, chosen.id) ??
          inspectMissing(now, chosen.id))
        : undefined;
    const edge =
      chosen?.kind === 'edge' && now !== undefined ? inspectEdge(now, chosen.id) : undefined;
    // With a graph centred and nothing selected, the inspector says what is at the centre, the resource the graph is about, from what the graph holds of it: its versions are read when it is selected, as any resource's are.
    const centre =
      chosen === undefined && request.compare === undefined && now !== undefined
        ? inspectNode(now, now.centreId)
        : undefined;
    return {
      request,
      ignored,
      depth: depthOf(access),
      connections: view,
      access,
      turningOn,
      kindName,
      graph,
      scene: now,
      valuesOn,
      explainEdge: explainerOf(drawn),
      graphLensChoices: projection.choicesFor(now?.centreRoles),
      projection: projection.active,
      queryProjection,
      animate: projection.liveStatus,
      axis: {
        range,
        bucketMinutes: minutes,
        bands: coverage.bands,
        coverage: coverage.state,
        unitsCut: coverage.unitsCut,
        density:
          changes.state === 'ready' || (changes.state === 'loading' && changes.drawn)
            ? changeDensityOf(changes.times, range, minutes, changes.undated)
            : undefined,
        changes: changes.state,
        changesCut: changes.cut,
        changesScanCut: changes.scanCut,
        changeTimes: changes.times,
        presets,
        preset: presetInForce(ui.preset, presets),
      },
      selection: node === undefined && edge === undefined ? undefined : chosen,
      inspector: node ?? edge ?? centre,
      details: node === undefined ? undefined : details,
      centreGone: gone,
      history: historyOf(access),
      compare: compareStateNow(),
      query: queryNow(),
      schema: schemaNow(access),
      finder: finderOf(access),
      ui,
      now: nowInstant,
      following:
        access.kind === 'ready' &&
        request.resource !== undefined &&
        request.view === 'explore' &&
        (request.compare === undefined ? request.at === undefined : request.compare === 'live') &&
        told,
      current:
        attached > 0 &&
        graph.kind === 'ready' &&
        graph.stale === undefined &&
        (followed.graph !== undefined
          ? told && heardState.graph?.phase === 'ready'
          : request.compare === undefined
            ? invalidations <= made && graphSeen >= signals
            : compareView.kind === 'ready' && compareAnswered >= signals),
      live: told,
      follows: followed,
      updating,
    };
  };

  const emit = (): void => {
    cached = undefined;
    tellAll(listeners);
  };

  const remember = (): void => {
    // A preset is kept by its id, never as a copy of a pack: the centre that offers it is read again before it is the lens.
    const { layout, groupBy, direction } = projection.active;
    writeQuery(
      memory,
      {
        ...ui,
        selection,
        projection: { layout, lens: projection.preset, groupBy, direction },
        queryProjection: { ...queryProjection, lens: queryProjection.lens?.id },
      },
      tabs.map(({ id, text, params }) =>
        id === activeTab
          ? { id, statement: statementText, params: drafts }
          : { id, statement: text, params },
      ),
      activeTab,
    );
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
  /**
   * The key of the read a lane is to start, or nothing when it has none to start. `drawn` is what the lane's last read left in the page. `shown`: what it read is drawn already, so a read of it is a read again: it is made when a signal came after the last read of the lane began,
   * none of its reads is in flight and the page `follows` (it is told of changes, and what it draws is what the host tells of). `failed`: nothing of it is drawn, because the read was refused or failed, or because the host was not reading what it asked about and the read waits
   * for it: it is made again for the next signal the page is told of, whether or not the page follows, once what the host says it records of the connection is answered if that is being asked (the refusal may have been of what it no longer says). A page that does not follow is
   * left with what it has, and reads when it does. A read of what is not drawn is made when it is not the one last started.
   */
  const startable = (
    counter: Reread,
    lane: { readonly key: () => string | undefined; readonly busy: () => boolean },
    parts: readonly unknown[],
    drawn: Drawn,
    follows: boolean,
    owed = false,
    requested = false,
  ): string | undefined => {
    // A projection change replaces even an in-flight read at a fixed instant, keeping the last picture until it answers.
    if (
      requested ||
      (owed && drawn === 'shown' && !lane.busy()) ||
      (told &&
        !lane.busy() &&
        signals > counter.seen &&
        ((drawn === 'shown' && follows) || (drawn === 'failed' && !infoLane.busy())))
    ) {
      counter.times += 1;
    }

    const key = JSON.stringify([parts, counter.times]);
    if (
      lane.key() === key ||
      (!requested && drawn === 'shown' && !follows && !(owed && !lane.busy()))
    ) {
      return undefined;
    }

    counter.seen = signals;
    return key;
  };

  /** Says whether the graph that is drawn is being read again. The page says so only once that has lasted `PENDING_DELAY_MS`, and for at least `UPDATING_LEAST_MS` once it does: a read that is quick is not announced, and the mark does not blink. */
  const readingAgain = (on: boolean): void => {
    if (on === rereading) {
      return;
    }

    rereading = on;
    if (on) {
      updatingHold?.();
      updatingHold = undefined;
      if (!updating) {
        updatingWait ??= timers.after(PENDING_DELAY_MS, () => {
          updatingWait = undefined;
          if (rereading) {
            updating = true;
            updatingSince = clock.tick();
            emit();
          }
        });
      }

      return;
    }

    updatingWait?.();
    updatingWait = undefined;
    if (updating) {
      const left = updatingSince + UPDATING_LEAST_MS - clock.tick();
      if (left > 0) {
        updatingHold ??= timers.after(left, () => {
          updatingHold = undefined;
          updating = false;
          emit();
        });
      } else {
        updating = false;
      }
    }
  };

  /** Ends what says the graph is being updated, and what waits to: nothing is held. */
  const quieten = (): void => {
    updatingWait?.();
    updatingWait = undefined;
    updatingHold?.();
    updatingHold = undefined;
    rereading = false;
    updating = false;
  };

  /** Whether a resource is of the connection the page is about. A link brings resources of other plugins and connections, which the page reads nothing of but what its own window may read of them, and keeps nothing of once it may not. */
  const ownsResource = ({ pluginID, route }: Pick<GraphResource, 'pluginID' | 'route'>): boolean =>
    pluginID === request.plugin && route.connection === request.connection;

  /** The resource that is selected and that the read just answered no longer holds stays where it was, as one that is gone, until another is selected. `before` is what was drawn before the answer. A resource of another connection does not: it may have become a stub, or the window may no longer read it, and nothing that names it is kept. */
  const keepSelected = (before: Scene<GraphResource> | undefined): void => {
    ghost = undefined;
    if (before === undefined || selection?.kind !== 'node') {
      return;
    }

    const after = sceneNow();
    const held = before.byId.get(selection.id);
    if (
      after !== undefined &&
      !after.byId.has(selection.id) &&
      held !== undefined &&
      ownsResource(held.resource)
    ) {
      ghost = ghostOf(before, selection.id);
    }
  };

  /**
   * The window may not read the resource of another connection that is selected: the selection, what was said of it and what is held of it are let go of, and nothing is asked about its reference again. As for a denial of the graph itself, what is drawn of the graph is let go of
   * with it (the resource, its links and what opens it), and the graph is read again before the resource is exposed again.
   */
  const letGoOfForeign = (): void => {
    selection = undefined;
    ghost = undefined;
    details = undefined;
    detailsBase = '';
    compareDetailLane.stop();
    compareDetail = { kind: 'idle' };
    compareDetailBase = '';
    remember();
    letGoOfGraph();
  };

  const syncInfo = (view: ConnectionsView): void => {
    if (request.connection === '') {
      infoLane.stop();
      if (info.kind !== 'idle') {
        info = { kind: 'idle' };
      }

      return;
    }

    const choice = view.kind === 'ready' ? view.current : undefined;
    const key = JSON.stringify([
      request.plugin,
      request.connection,
      choice?.connected ?? null,
      choice?.recorded ?? null,
      retries.access,
    ]);
    if (infoLane.key() === key) {
      return;
    }

    // A page that is shown again has what it read before and reads it when the host tells it so, which it does when it grants what the page follows with; one that is told already reads it now.
    if (infoLane.key() === undefined && info.kind === 'ready' && !told) {
      return;
    }

    // A first answer for a connection is waited for; a new one for the same connection (it connected, or recording was turned on) leaves the last answer in place until it comes.
    if (info.kind !== 'ready') {
      info = { kind: 'loading' };
    }

    infoLane.start(key, { pluginID: request.plugin, connection: request.connection }, (outcome) => {
      if (outcome.ok) {
        const cleared = outcome.answer.recording?.cleared ?? '';
        // The history was cleared since the page read it: every answer it holds, and every read in flight, is of what was deleted, and none of it is drawn again. What the person typed and selected is theirs, and stays. The host has no event for it, so this is how a page
        // learns that: by the next time it asks.
        if (clearedSeen !== undefined && clearedSeen !== cleared) {
          resetConnection(true);
        }

        clearedSeen = cleared;
        info = { kind: 'ready', value: outcome.answer };
      } else {
        info = { kind: 'failed', problem: problemOf(outcome.error) };
      }

      sync();
      emit();
      answered();
    });
  };

  const syncKinds = (access: Access): void => {
    if (access.kind !== 'ready' && access.kind !== 'unrecordable') {
      kindsLane.stop();
      return;
    }

    // The catalog that could not be read is asked again for the next signal.
    const key = startable(
      rereads.kinds,
      kindsLane,
      [connectionKey(request)],
      kindsFailed ? 'failed' : 'nothing',
      told,
    );
    if (key === undefined) {
      return;
    }

    kindsLane.start(key, { plugin: request.plugin, connection: request.connection }, (outcome) => {
      // The names are for reading: a catalog that cannot be read leaves each type under its own token, and nothing else is lost.
      kindsFailed = !outcome.ok;
      kindNames = outcome.ok ? outcome.answer.names : new Map();
      kindName = namesOf(kindNames);
      kindProvider = outcome.ok ? outcome.answer.provider : '';
      emit();
    });
  };

  /**
   * Whether the first open's map is what Explore shows: the history can be read, no resource is centred, and it is now that is shown (what the history holds is not read as of a time). The map is made of the catalog and of how the kinds are joined, which the history says
   * with the sense each relationship reads in, and these are asked while it is shown and at no other time.
   */
  const mapShown = (access: Access): boolean =>
    access.kind === 'ready' &&
    request.view === 'explore' &&
    request.resource === undefined &&
    request.at === undefined;

  /**
   * Whether a list that was asked for `asked` rows is asked for again: the rows cut it, and the answer says that its caller has no budget of the hub's, which nothing had said when the list was first asked for the rows of a guest (`rememberBudget`). It is
   * asked for again with the host's own `LIST_ROWS`, and a list that was asked for these is not, so that a list is read once more at the most, and never in a loop.
   */
  const listedAgain = (asked: number, rowsCut: boolean): boolean =>
    rowsCut && asked < LIST_ROWS && statementLimit === Number.POSITIVE_INFINITY;

  /** Reads how the kinds are joined for `key`, asking for `rows`: what was read before stays until the answer comes, a read that fails leaves it, and a list that the rows cut is read again when its caller turns out to have no budget (`listedAgain`). */
  const readJoinsFor = (
    key: string,
    target: GraphStatementRequest['target'],
    rows: number,
  ): void => {
    joinsLane.start(
      key,
      { target, text: JOINS_STATEMENT, at: '', explain: false, maxRows: rows },
      (outcome) => {
        const read = outcome.ok ? readJoins(outcome.answer, rows) : undefined;
        if (outcome.ok) {
          rememberBudget(outcome.answer);
          joins = read?.joins ?? [];
          joinsCut = read?.cut ?? false;
          joinsRead = read === undefined ? 'failed' : 'ready';
        } else if (joinsRead !== 'ready') {
          joinsRead = 'failed';
        }

        if (read !== undefined && listedAgain(rows, read.rowsCut)) {
          readJoinsFor(key, target, LIST_ROWS);
        }

        emit();
      },
    );
  };

  /** Reads which kinds carry which label keys for `key`, asking for `rows`, as `readJoinsFor` reads how the kinds are joined. */
  const readCarriersFor = (
    key: string,
    target: GraphStatementRequest['target'],
    rows: number,
  ): void => {
    carriersLane.start(
      key,
      { target, text: CARRIERS_STATEMENT, at: '', explain: false, maxRows: rows },
      (outcome) => {
        const read = outcome.ok ? readCarriers(outcome.answer, rows) : undefined;
        if (outcome.ok) {
          rememberBudget(outcome.answer);
          carriers = read?.carriers ?? [];
          carriersRead = read === undefined ? 'failed' : 'ready';
        } else if (carriersRead !== 'ready') {
          carriersRead = 'failed';
        }

        if (read !== undefined && listedAgain(rows, read.rowsCut)) {
          readCarriersFor(key, target, LIST_ROWS);
        }

        emit();
      },
    );
  };

  const syncCatalog = (access: Access): void => {
    const query = request.view === 'query' && access.kind === 'ready';
    if (!query) {
      stopChecking();
    } else if (checkingAt !== undefined && checkingAt !== statementAt()) {
      // The host binds the shown time before compiling. Its answer only
      // describes that instant, even if the text in the editor has not moved.
      scheduleCheck();
    }

    const mapped = mapShown(access);
    if (!query && !mapped) {
      catalogLane.stop();
      joinsLane.stop();
      carriersLane.stop();
      labelKeysAsked = false;
      return;
    }

    if (mapped && ui.finderType !== undefined) {
      labelKeysAsked = true;
    }

    // What is recorded is read again when the host says the history changed, while the page shows now; the last list stays until the next comes. A list that could not be read is asked again for the next signal.
    const key = startable(
      rereads.catalog,
      catalogLane,
      [request.plugin, request.connection, retries.catalog],
      catalog.kind === 'ready' ? 'shown' : catalog.kind === 'failed' ? 'failed' : 'nothing',
      told && request.at === undefined,
    );
    const target = { pluginID: request.plugin, route: { connection: request.connection } };
    // Until an answer tells us the caller's budget, start with the page that fits a guest.
    const maxRows = Math.min(LIST_ROWS, statementLimit ?? STATEMENT_PAGE);
    if (key !== undefined) {
      // A first answer is waited for; a later one leaves the last list in place until it comes, and a later one that fails leaves it in place and says so.
      if (catalog.kind !== 'ready') {
        catalog = { kind: 'loading' };
      }

      catalogLane.start(key, { target }, (outcome) => {
        if (outcome.ok) {
          catalog = { kind: 'ready', catalog: outcome.answer, stale: undefined };
        } else {
          const problem = problemOf(outcome.error);
          catalog =
            catalog.kind === 'ready' ? { ...catalog, stale: problem } : { kind: 'failed', problem };
        }

        sync();
        emit();
      });

      // How the kinds are joined makes the examples and the map: a read that fails leaves what was read before, and none at all leaves the examples that need no join, and a map that says it does not know.
      if (joinsRead !== 'ready') {
        joinsRead = 'loading';
      }

      readJoinsFor(key, target, maxRows);
    }

    // Which kinds carry which label keys makes the example of a label and the card of a kind: the Query view reads it with the list, and the map once a kind has been chosen on it, and again with the list for as long as the map is shown. A read that fails leaves what was read before, and none at all leaves the examples without it.
    const current = key ?? catalogLane.key();
    if (!query && !labelKeysAsked) {
      carriersLane.stop();
      return;
    }

    if (current === undefined || carriersLane.key() === current) {
      return;
    }

    if (carriersRead !== 'ready') {
      carriersRead = 'loading';
    }

    readCarriersFor(current, target, maxRows);
  };

  /** What the page says of the links it asks for: nothing for the hub's own default, which is what a page that was never asked says. */
  const linksAsked = (): { readonly links?: UiState['links'] } =>
    ui.links === 'strong' ? {} : { links: ui.links };

  const neighbourhoodRequest = (access: Access): GraphNeighbourhoodRequest | undefined =>
    request.resource === undefined || access.kind !== 'ready' || request.view !== 'explore'
      ? undefined
      : {
          target: {
            pluginID: request.plugin,
            route: { connection: request.connection },
            reference: { address: request.resource },
          },
          at: request.at ?? '',
          up: depthOf(access),
          down: depthOf(access),
          relationships: [],
          maxNodes: MAX_NODES,
          ...linksAsked(),
        };

  /** Whether the graph that is shown is the one the host reads for a binding: the neighbourhood of a resource, as it is now. */
  const showsNow = (access: Access): boolean =>
    access.kind === 'ready' &&
    request.view === 'explore' &&
    request.resource !== undefined &&
    request.at === undefined &&
    request.compare === undefined;

  /** What the graph that shows now is of: another is drawn from nothing. */
  const liveBase = (access: Access): string =>
    JSON.stringify([
      request.plugin,
      request.connection,
      subjectKey(request),
      'now',
      depthOf(access),
      ui.links,
    ]);

  const forgetAuthorities = (): void => {
    for (const held of authorities.values()) {
      held.cancel?.();
    }

    authorities.clear();
  };

  /** A lookup that failed is not kept past the host's next word of a change: the next read that needs the address asks again. */
  const forgetFailedLookups = (): void => {
    for (const [key, held] of authorities) {
      if (held.problem !== undefined) {
        authorities.delete(key);
        resolvedAgain = false;
      }
    }
  };

  const authorityKey = (plugin: string, connection: string, type: string): string =>
    JSON.stringify([plugin, connection, type]);

  /** The address with the authority that is current for its kind, or nothing while its plugin is asked for it or when it could not say. */
  const currentAddress = (
    plugin: string,
    connection: string,
    address: ResourceAddress,
  ): ResourceAddress | undefined => {
    if (deps.authority === undefined) {
      return address;
    }

    const key = authorityKey(plugin, connection, address.type);
    const held = authorities.get(key);
    if (held !== undefined) {
      return held.value === undefined ? undefined : { ...address, authority: held.value };
    }

    const asking: Authority = {};
    authorities.set(key, asking);
    const call = deps.authority(plugin, { route: { connection }, type: address.type });
    asking.cancel = () => {
      call.cancel();
    };

    const answered = (): void => {
      if (authorities.get(key) === asking) {
        unaddressed ||= asking.problem !== undefined;
        sync();
        emit();
      }
    };

    call.then(
      ({ target }) => {
        if (target.provider !== undefined && target.provider !== address.provider) {
          asking.problem = {
            kind: 'other',
            title: '',
            detail: 'The resource does not belong to the plugin of this connection.',
            requestId: undefined,
          };
        } else {
          asking.value = target.authority;
        }

        answered();
      },
      (error: unknown) => {
        asking.problem = problemOf(error);
        answered();
      },
    );
    return undefined;
  };

  const syncGraph = (access: Access): void => {
    projection.setTime(
      request.compare === 'live' ? 'compare-live' : request.at === undefined ? 'now' : 'fixed',
    );
    const asked = neighbourhoodRequest(access);
    if (asked === undefined) {
      graphLane.stop();
      compareLane.stop();
      graph = { kind: 'idle' };
      compareView = { kind: 'off' };
      graphBase = '';
      compareBase = '';
      graphOwed = false;
      made = invalidations;
      ghost = undefined;
      readingAgain(false);
      return;
    }

    if (request.compare !== undefined) {
      graphLane.stop();
      graphBase = '';
      syncCompare(asked, access);
      return;
    }

    compareLane.stop();
    compareView = { kind: 'off' };
    compareBase = '';

    if (showsNow(access)) {
      graphLane.stop();
      readingAgain(false);
      graphOwed = false;
      made = invalidations;
      const now = liveBase(access);
      if (now !== graphBase) {
        graphBase = now;
        graph = { kind: 'loading' };
        ghost = undefined;
        withheld = false;
        heardState.graph = undefined;
      }

      const refused =
        request.resource === undefined
          ? undefined
          : authorities.get(authorityKey(request.plugin, request.connection, request.resource.type))
              ?.problem;
      if (refused !== undefined && graph.kind === 'loading') {
        graph = { kind: 'failed', problem: refused };
      } else if (refused !== undefined && graph.kind === 'ready' && graph.stale === undefined) {
        // What is drawn is kept, and is no longer followed: it is out of date until an address is had again.
        retireStatus();
        graph = { ...graph, stale: refused };
      }

      return;
    }

    // Hints learned from an answer belong on the next read, never in the key that would start it.
    const base = JSON.stringify([
      request.plugin,
      request.connection,
      subjectKey(request),
      request.at ?? null,
      depthOf(access),
      ui.links,
      retries.graph,
    ]);
    const kindState = kindStateOf(access, request.resource);
    // What is drawn is read again when the host says the history changed, while the page is told and shows now: a graph of a time in the past is not read again, and the last graph stays drawn until the next comes.
    const shown = base === graphBase && graph.kind === 'ready';
    // A graph that was refused or failed is asked again for the next signal, and when the host is not reading the kind just now it waits for it.
    const unanswered =
      base === graphBase &&
      (graph.kind === 'failed' ||
        graph.kind === 'absent' ||
        (graph.kind === 'loading' && !graphLane.busy()));
    // A read that failed leaves the graph out of date: it is read again for the next thing the host tells.
    const failedOwed =
      invalidations > made &&
      graph.kind === 'ready' &&
      graph.stale !== undefined &&
      signals > rereads.graph.seen;
    const key = startable(
      rereads.graph,
      graphLane,
      [base, kindState ?? ''],
      shown ? 'shown' : unanswered ? 'failed' : 'nothing',
      false,
      (graphOwed || failedOwed) && shown && told,
      projection.requested,
    );
    if (key === undefined) {
      return;
    }

    graphOwed = false;
    const invalidated = invalidations;
    projection.started();
    const { attributes, currentStatus: liveStatus, recordedStatus } = projection;

    const was = graph;
    if (!shown) {
      ghost = undefined;
    }

    graphBase = base;
    graph = shown && was.kind === 'ready' ? was : { kind: 'loading' };
    readingAgain(shown);
    const at = request.at;
    const began = clock.tick();
    const startedAt = rereads.graph.seen;
    graphLane.start(key, attributes.length === 0 ? asked : { ...asked, attributes }, (outcome) => {
      graphAnswered = Math.max(graphAnswered, startedAt);
      readingAgain(false);
      if (outcome.ok) {
        const before = shown && was.kind === 'ready' ? sceneNow() : undefined;
        // An answer that says what the last said keeps the last: nothing that is drawn is made again for it.
        const read =
          shown && was.kind === 'ready' && sameNeighbourhood(was.data.read, outcome.answer)
            ? was.data.read
            : outcome.answer;
        const settled = outcome.answer.settled ?? '';
        baseSettled = '';
        made = Math.max(made, invalidated);
        recordedStatusRead = recordedStatus;
        graph = {
          kind: 'ready',
          data: {
            read,
            at,
            liveStatus,
            readMs: Math.max(0, Math.round(clock.tick() - began)),
            readAt: instantFromMillis(clock.now()),
            settled,
          },
          stale: undefined,
        };
        graphSeen = Math.max(graphSeen, startedAt);
        projection.receive(read);
        keepSelected(before);
        if (asked.target.reference !== undefined && outcome.answer.nodes.length > 0) {
          shared.centred(connectionKey(request), asked.target.reference.address);
        }
      } else if (shown && was.kind === 'ready') {
        // A graph that a failed read leaves out of date is owed a read, whatever asked for it (the facts, the lens, a signal): the next signal reads it again, and nothing is applied to it until then.
        graph = { ...was, stale: problemOf(outcome.error) };
        invalidations += 1;
      } else if (closedForNow(kindState)) {
        // The host is not reading the kind just now: nothing of that is drawn as a failure, and the graph is read again when it is.
        return;
      } else {
        graph = absentOr(problemOf(outcome.error), kindState);
      }

      // A gap or an access change during the read invalidates its facts. An ordinary change that comes while the old feed drains only queues a newer read: the accepted marks stay.
      if (graphOwed || feedHeld?.live === false) {
        retireStatus();
      }

      sync();
      emit();
    });
  };

  /** What the host does with the kind of a resource, as the access says it: nothing is said until the host has said what it records of the connection. */
  const kindStateOf = (
    access: Access,
    subject: { readonly type: string } | undefined,
  ): GraphHistoryTypeState | undefined => {
    if (subject === undefined || (access.kind !== 'ready' && access.kind !== 'unrecordable')) {
      return undefined;
    }

    return access.recording.types.find((type) => type.type === subject.type)?.state;
  };

  /** A kind the host is not reading just now but will: it is listing it for the first time (`starting`), or trying it again after a wait (`interrupted`). What a read about it is refused with says no more than that, and it is not drawn as a failure: the read waits, and is asked again when the host says it reads the kind. */
  const closedForNow = (state: GraphHistoryTypeState | undefined): boolean =>
    state === 'starting' || state === 'interrupted';

  /** A resource the history answers is not there for is absent only while the host records its kind: while it is listing it, trying it again or reading only part of it, the resource is not being read, and the read is made again when the kind is recording. */
  const absentOr = (
    problem: Problem,
    state: string | undefined,
  ):
    | { readonly kind: 'absent'; readonly problem: Problem }
    | { readonly kind: 'failed'; readonly problem: Problem } =>
    problem.kind === 'not-found' && (state === undefined || state === 'recording')
      ? { kind: 'absent', problem }
      : { kind: 'failed', problem };

  /** The graph at two times and the changes between them, read as one: what is drawn is the union of the two neighbourhoods, marked. Until it is read the canvas says it is loading, and one that was read is drawn while it is read again. */
  const syncCompare = (asked: GraphNeighbourhoodRequest, access: Access): void => {
    const from = request.at ?? '';
    const to = request.compare ?? '';
    const base = JSON.stringify([
      request.plugin,
      request.connection,
      subjectKey(request),
      from,
      to,
      depthOf(access),
      ui.links,
      retries.graph,
    ]);
    const kindState = kindStateOf(access, request.resource);
    const shown = base === compareBase && compareView.kind === 'ready';
    // A comparison that was refused or failed is asked again for the next signal, and when the host is not reading the kind just now it waits for it.
    const unanswered =
      base === compareBase &&
      (compareView.kind === 'failed' ||
        compareView.kind === 'absent' ||
        (compareView.kind === 'loading' && !compareLane.busy()));
    const key = startable(
      rereads.compare,
      compareLane,
      [base, kindState ?? ''],
      shown ? 'shown' : unanswered ? 'failed' : 'nothing',
      told && to === 'live',
      false,
      projection.requested,
    );
    if (key === undefined) {
      return;
    }

    projection.started();
    const { attributes, earlierAttributes, currentStatus: liveStatus, recordedStatus } = projection;
    const was = compareView;
    const wasGraph = graph;
    if (!shown) {
      ghost = undefined;
    }

    compareBase = base;
    compareView = shown ? was : { kind: 'loading' };
    graph = shown && wasGraph.kind === 'ready' ? wasGraph : { kind: 'loading' };
    readingAgain(shown);
    const depth = depthOf(access);
    const later = to === 'live' ? '' : to;
    const began = clock.tick();
    const startedAt = rereads.compare.seen;
    // The preference reads the system as it is now: only the end that is now asks for it, while both ends keep the facts a lens or an explicit projection needs.
    const askedAt = (facts: readonly string[], at: string) => ({
      ...asked,
      at,
      ...(facts.length === 0 ? {} : { attributes: facts }),
    });
    compareLane.start(
      key,
      {
        a: askedAt(earlierAttributes, from),
        b: askedAt(attributes, later),
        changes: {
          target: asked.target,
          up: depth,
          down: depth,
          relationships: [],
          from,
          to: later,
          limit: 0,
          cursor: '',
          ...linksAsked(),
        },
      },
      (outcome) => {
        readingAgain(false);
        if (outcome.ok) {
          const before = shown && wasGraph.kind === 'ready' ? sceneNow() : undefined;
          const data = compareOf(outcome.answer, { a: from, b: to });
          const settled = outcome.answer.b.settled ?? '';
          // A comparison that ends now is followed from the instant its later read is complete up to, as the graph is.
          baseSettled = to === 'live' ? settled : '';
          compareAnswered = Math.max(compareAnswered, startedAt);
          compareView = { kind: 'ready', data };
          recordedStatusRead = recordedStatus;
          graph = {
            kind: 'ready',
            data: {
              read: data.read,
              at: from,
              liveStatus,
              readMs: Math.max(0, Math.round(clock.tick() - began)),
              readAt: instantFromMillis(clock.now()),
              settled,
            },
            stale: undefined,
          };
          projection.receive(data.read);
          if (to === 'live') {
            nowMs = millisOf(settled) ?? clock.now();
          }

          keepSelected(before);
          follow();
          if (asked.target.reference !== undefined && data.read.nodes.length > 0) {
            shared.centred(connectionKey(request), asked.target.reference.address);
          }
        } else if (shown && was.kind === 'ready' && wasGraph.kind === 'ready') {
          compareView = was;
          graph = { ...wasGraph, stale: problemOf(outcome.error) };
        } else if (closedForNow(kindState)) {
          // The host is not reading the kind just now: nothing of that is drawn as a failure, and the comparison is read again when it is.
          return;
        } else {
          const problem = problemOf(outcome.error);
          compareView = absentOr(problem, kindState);
          graph = absentOr(problem, kindState);
        }

        sync();
        emit();
      },
    );
  };

  /** The versions at the two times of a resource that the comparison marks as changed and that is selected, for the comparison of them. A resource that was replaced is not read: its two versions are of two objects, and the page compares none. */
  const syncCompareDetail = (access: Access): void => {
    const picked =
      selection?.kind === 'node' &&
      compareView.kind === 'ready' &&
      compareView.data.marks.nodes.get(selection.id) === 'changed' &&
      !compareView.data.replaced.has(selection.id)
        ? sceneNow()?.byId.get(selection.id)
        : undefined;
    if (picked === undefined || request.compare === undefined || access.kind !== 'ready') {
      compareDetailLane.stop();
      compareDetail = { kind: 'idle' };
      compareDetailBase = '';
      return;
    }

    const from = request.at ?? '';
    const to = request.compare;
    const base = JSON.stringify([
      picked.resource.pluginID,
      picked.resource.route.connection,
      picked.id,
      from,
      to,
      retries.details,
    ]);
    const shown = compareDetail.kind === 'ready' && compareDetailBase === base;
    const key = startable(
      rereads.compareDetail,
      compareDetailLane,
      [base],
      shown
        ? 'shown'
        : compareDetailBase === base && compareDetail.kind === 'failed'
          ? 'failed'
          : 'nothing',
      told && to === 'live',
    );
    if (key === undefined) {
      return;
    }

    compareDetailBase = base;
    if (!shown) {
      compareDetail = { kind: 'loading' };
    }

    // The comparison joins by address. The selected node comes from the union and its incarnation need not stand at both instants.
    const target = {
      pluginID: picked.resource.pluginID,
      route: { connection: picked.resource.route.connection },
      reference: { address: picked.resource.reference.address },
    };
    // A read of the versions up to an instant ends just after it, as the inspector's does.
    const upTo = (instant: string): string => instantOf((parseInstant(instant) ?? 0n) + 1n);
    compareDetailLane.start(
      key,
      {
        at: { target, limit: 1, to: upTo(from) },
        newest: to === 'live' ? { target, limit: 1 } : { target, limit: 1, to: upTo(to) },
        foreign: !ownsResource(picked.resource),
      },
      (outcome) => {
        if (
          !outcome.ok &&
          !ownsResource(picked.resource) &&
          invalidatesHistoryAccess(outcome.error)
        ) {
          letGoOfForeign();
        } else {
          compareDetail = outcome.ok
            ? {
                kind: 'ready',
                before: outcome.answer[0].versions[0],
                after: outcome.answer[1]?.versions[0],
              }
            : shown
              ? compareDetail
              : { kind: 'failed' };
        }

        sync();
        emit();
      },
    );
  };

  /** The preset of the range that is in force: the person's choice where the history is old enough for it, else all of it. */
  const presetOf = (access: Access): RangePresetValue => {
    const start = access.kind === 'ready' ? parseInstant(access.historyStart) : undefined;
    return presetInForce(ui.preset, presetsForRecord(parseInstant(instantNow()) ?? 0n, start));
  };

  const syncAxis = (access: Access): void => {
    // The axis collapsed to its readout draws no bars and no bands, so a page that shows now reads nothing for it, for a signal or at all: each part is read once when the axis is shown. A time in the past is not read again for a signal, and its bands are the banner's and the
    // canvas's too, so they are read while the axis is collapsed and its bars are not (below).
    if (
      access.kind !== 'ready' ||
      request.resource === undefined ||
      request.view !== 'explore' ||
      (ui.axisHidden && request.at === undefined)
    ) {
      coverageLane.stop();
      changesLane.stop();
      coverage = IDLE_COVERAGE;
      changes = IDLE_CHANGES;
      return;
    }

    const range = rangeNow(access);
    const depth = depthOf(access);
    const preset = presetOf(access);
    const target = { pluginID: request.plugin, route: { connection: request.connection } };
    // A comparison that ends now is followed as the graph that shows now is: what is told reads its axis again.
    const follows = told && (request.at === undefined || request.compare === 'live');
    const centreKind = kindStateOf(access, request.resource);

    // The changes of the range. What is held is a read of this range, resource and steps unless one of them changed, the person asked again, or the host said that what it records of the connection changed: the whole range is then read, and what is held stays drawn
    // (and ready) until it answers, unless the person asked again, which the strip says. What is held is read again when the host says the history changed and the page shows now. The host scopes the changes of a range to the resources of the neighbourhood, so when the graph
    // is read again at the same time the read waits for its answer: if the resources are the same only what came after what is held is read and joined to it, and if they are not (a resource came or went) the whole range is read, since a resource that came has changes from
    // before. The whole range is read too when what came after cannot be joined. A range that was cut is not read again by a signal: what came after it would not be in it.
    const rangeId = JSON.stringify([
      request.plugin,
      request.connection,
      subjectKey(request),
      depth,
      ui.links,
      preset,
    ]);
    const readId = JSON.stringify([rangeId, retries.changes, epoch]);
    // The resources the changes are scoped to: those of the graph that shows now, or of the later end of a comparison that ends now (the graph of a comparison is the union of two times, which is no scope of the later one).
    const members =
      graph.kind !== 'ready'
        ? ''
        : request.at === undefined
          ? membersOf(graph.data.read)
          : request.compare === 'live' && compareView.kind === 'ready'
            ? compareView.data.members
            : '';
    let held = changes.state === 'ready' && changes.read === readId ? changes : undefined;
    if (held?.members === '' && members !== '') {
      // The graph came after the changes: it is what they were read against, or near enough that a graph that differs from it later is a resource that came or went.
      changes = { ...held, members };
      held = changes;
    }

    const asked: GraphChangesRequest = {
      target: { ...target, reference: { address: request.resource } },
      up: depth,
      down: depth,
      relationships: [],
      from: range.from,
      to: range.to,
      limit: CHANGES_PAGE,
      cursor: '',
      ...linksAsked(),
    };
    const turn = rereads.changes;
    // What came after the held changes is read once a read of the graph that began after their last read has answered, so that it is known whether a resource came or went; and the graph's reads that follow do not hold it back, however fast the signals come.
    const caughtUp = !(graph.kind === 'ready' && graphLane.busy()) || graphAnswered > turn.seen;
    // The same for a comparison that ends now: its later read says which resources the changes are scoped to.
    const compareCaughtUp = !compareLane.busy() || compareAnswered > turn.seen;
    const again =
      follows && !changesLane.busy() && signals > turn.seen && caughtUp && compareCaughtUp;
    // A resource came or went since the held changes were read: the host scoped them to the resources of the neighbourhood then, and a resource that came has changes from before. The whole range is read, whether or not another signal came, and what is held stays drawn.
    const moved =
      follows &&
      !changesLane.busy() &&
      held !== undefined &&
      !held.cut &&
      held.members !== '' &&
      members !== '' &&
      held.members !== members;
    if (held !== undefined && moved) {
      changes = { ...held, read: '' };
      held = undefined;
    }

    if (ui.axisHidden) {
      // Collapsed on a time in the past: the bands are read below, the bars are not drawn.
      changesLane.stop();
      changes = IDLE_CHANGES;
    } else if (held === undefined) {
      // A whole read of what was held is asked again by the next signal. So is one that failed, or that the host was not reading the kind for just now and that waits: for any signal the page is told of.
      const unanswered =
        changes.read === readId &&
        (changes.state === 'failed' || (changes.state === 'loading' && !changesLane.busy()));
      if (
        (changes.state === 'ready' && (again || moved)) ||
        (unanswered && told && signals > turn.seen)
      ) {
        turn.times += 1;
      }

      const key = JSON.stringify([readId, turn.times]);
      if (changesLane.key() !== key) {
        turn.seen = signals;
        const sameRange = changes.range === rangeId && changes.state !== 'idle';
        const background =
          sameRange && changes.state === 'ready' && changes.retried === retries.changes;
        if (!background) {
          changes = sameRange
            ? { ...changes, state: 'loading', read: readId, retried: retries.changes }
            : {
                ...IDLE_CHANGES,
                state: 'loading',
                range: rangeId,
                read: readId,
                retried: retries.changes,
              };
        }

        changesLane.start(key, { request: asked, pages: CHANGES_PAGES }, (outcome) => {
          if (outcome.ok) {
            changes = wholeChanges(outcome.answer, rangeId, readId, retries.changes, members);
          } else if (!background) {
            // The host is not reading the kind just now: nothing of that is drawn as a failure, and the range is read again when it is.
            if (closedForNow(centreKind)) {
              return;
            }

            changes = { ...IDLE_CHANGES, state: 'failed', range: rangeId, read: readId };
          }

          sync();
          emit();
        });
      }
    } else if (again && !held.cut) {
      turn.times += 1;
      turn.seen = signals;
      const tail = held.settled !== '';
      changesLane.start(
        JSON.stringify([readId, turn.times]),
        {
          request: tail ? { ...asked, from: held.settled, to: '' } : asked,
          pages: tail ? 1 : CHANGES_PAGES,
        },
        (outcome) => {
          // A read again that fails leaves what is held: the next signal asks again.
          if (outcome.ok) {
            const joined = tail
              ? joinTail(
                  held.entries,
                  held.settled,
                  outcome.answer.pages,
                  outcome.answer.cut,
                  GRAPH_KIT,
                )
              : undefined;
            if (!tail) {
              changes = wholeChanges(outcome.answer, rangeId, readId, held.retried, members);
            } else if (joined === undefined) {
              // What came after cannot be joined to what is held: the whole range is read, and what is held stays drawn until it answers.
              turn.times += 1;
              changes = { ...held, read: '' };
            } else {
              changes = heldChanges(joined.entries, {
                cut: false,
                scanCut: held.scanCut || joined.scanCut,
                range: rangeId,
                read: readId,
                settled: joined.settled,
                retried: held.retried,
                members: held.members,
              });
            }
          }

          sync();
          emit();
        },
      );
    }

    // The populations in view come from the neighbourhood once it is read: the kinds and scopes of what is drawn. Until then, and when it could not be read, the resource's own population stands for them, so the axis can be used to move to a time
    // when the resource was there.
    // The coverage is of this connection: a resource of another connection or plugin that a link brought (or a stub, which stands for no resource) is no population of it.
    const { units, cut } = coverageUnitsOf(
      graph.kind === 'ready'
        ? graph.data.read.nodes.flatMap(({ resource, stub }) =>
            stub === undefined &&
            resource.reference !== undefined &&
            resource.reference !== null &&
            resource.pluginID === request.plugin &&
            resource.route.connection === request.connection
              ? [resource.reference.address]
              : [],
          )
        : [request.resource],
    );
    const coverageBase = JSON.stringify([
      request.plugin,
      request.connection,
      preset,
      units,
      retries.coverage,
    ]);
    const shown =
      coverage.base === coverageBase &&
      (coverage.state === 'ready' || coverage.state === 'too-many-gaps');
    // A read of the bands that was refused or failed is asked again for the next signal, and when the host is not reading the kind just now it waits for it.
    const coverageUnanswered =
      coverage.base === coverageBase &&
      (coverage.state === 'failed' || (coverage.state === 'loading' && !coverageLane.busy()));
    const coverageKey = startable(
      rereads.coverage,
      coverageLane,
      [coverageBase],
      shown ? 'shown' : coverageUnanswered ? 'failed' : 'nothing',
      follows,
    );
    if (coverageKey !== undefined) {
      coverage = shown
        ? coverage
        : { state: 'loading', bands: coverage.bands, unitsCut: cut, base: coverageBase };
      coverageLane.start(
        coverageKey,
        { target, units, from: range.from, to: range.to },
        (outcome) => {
          if (!outcome.ok) {
            if (!shown && closedForNow(centreKind)) {
              return;
            }

            coverage = shown
              ? coverage
              : { state: 'failed', bands: undefined, unitsCut: cut, base: coverageBase };
          } else {
            const bands = observedBandsOf({
              coverage: outcome.answer,
              range,
              recordStart: parseInstant(access.historyStart),
              kindName,
            });
            coverage =
              bands === undefined && outcome.answer.truncation.truncated
                ? { state: 'too-many-gaps', bands: undefined, unitsCut: cut, base: coverageBase }
                : { state: 'ready', bands, unitsCut: cut, base: coverageBase };
          }

          sync();
          emit();
        },
      );
    }
  };

  /** A selection that is no longer drawn (another read, a filter that left it out) is no selection. */
  const syncSelection = (): void => {
    const now = sceneNow();
    if (
      graph.kind === 'ready' &&
      selection !== undefined &&
      now !== undefined &&
      !(selection.kind === 'node'
        ? now.nodes.some((node) => node.id === selection?.id)
        : now.edges.some((edge) => edge.id === selection?.id))
    ) {
      selection = undefined;
      remember();
    }

    if (ghost !== undefined && !(selection?.kind === 'node' && selection.id === ghost.id)) {
      ghost = undefined;
    }
  };

  const syncDetails = (access: Access): void => {
    const now = sceneNow();
    const picked =
      selection?.kind === 'node' && now !== undefined ? now.byId.get(selection.id) : undefined;
    // A resource that a relationship only names has no state at the time shown: there is nothing to read, and the inspector says so.
    if (
      access.kind !== 'ready' ||
      picked === undefined ||
      picked.unresolved ||
      graph.kind !== 'ready' ||
      request.compare !== undefined
    ) {
      detailsLane.stop();
      details = undefined;
      detailsBase = '';
      return;
    }

    const at = graph.data.at;
    // What is said of the resource is read again when the host says the history changed, while the page shows now, and what was said stays until it is: a resource that changed is not known by the graph, which holds none of what is recorded of it.
    const base = JSON.stringify([
      picked.resource.pluginID,
      picked.resource.route.connection,
      picked.id,
      at ?? null,
      picked.state,
      retries.details,
    ]);
    const shown = details?.kind === 'ready' && detailsBase === base;
    const asking = detailsAsk && detailsBase === base;
    detailsAsk = false;
    const key = startable(
      rereads.details,
      detailsLane,
      [base],
      shown
        ? 'shown'
        : detailsBase === base &&
            (details?.kind === 'failed' || (details?.kind === 'loading' && !detailsLane.busy()))
          ? 'failed'
          : 'nothing',
      told && at === undefined,
      false,
      asking,
    );
    if (key === undefined) {
      return;
    }

    detailsBase = base;
    const point = at === undefined ? undefined : parseInstant(at);
    // The versions of a resource are the history of the connection that holds it, which is not this page's when a link brought it from another.
    const target = {
      pluginID: picked.resource.pluginID,
      route: { connection: picked.resource.route.connection },
      reference: picked.resource.reference,
    };
    if (!shown) {
      details = { kind: 'loading' };
    }

    // Only the read at the selected instant is about that object. A different object can hold the address now.
    const newest =
      picked.state === 'live'
        ? undefined
        : { target: { ...target, reference: { address: target.reference.address } }, limit: 1 };
    detailsLane.start(
      key,
      {
        at: { target, ...(point === undefined ? {} : { to: instantOf(point + 1n) }), limit: 1 },
        newest,
        foreign: !ownsResource(picked.resource),
      },
      (outcome) => {
        if (
          !outcome.ok &&
          ownsResource(picked.resource) &&
          !shown &&
          closedForNow(kindStateOf(access, picked.resource.reference.address))
        ) {
          return;
        }

        if (
          !outcome.ok &&
          !ownsResource(picked.resource) &&
          invalidatesHistoryAccess(outcome.error)
        ) {
          letGoOfForeign();
        } else if (!outcome.ok) {
          details = shown ? details : { kind: 'failed' };
        } else {
          const [versions, newest] = outcome.answer;
          detailsVersion = JSON.stringify(versions.versions[0] ?? null);
          details = detailsOf(
            at,
            versions.versions,
            newest?.versions[0],
            [versions, newest].some((read) => read?.truncation.causes.includes('scan') === true),
          );
        }

        sync();
        emit();
      },
    );
  };

  const syncFinder = (access: Access): void => {
    const type = finderOf(access).type;
    if (type === undefined) {
      findLane.stop();
      finderResults = { kind: 'idle' };
      finderBase = '';
      finderHeld = '';
      finderCursor = '';
      finderRound = { pages: 0, gained: 0 };
      finderAuto = false;
      return;
    }

    // The history reads a kind only while the host records it. A kind that is starting, was interrupted, stopped or is listed in part is refused, which says no more than what the host records of the connection says: the finder asks nothing of it and fails at nothing, and
    // asks when the host says that it records the kind.
    const state = kindStateOf(access, { type });
    if (state !== 'recording') {
      findLane.stop();
      if (state === undefined) {
        finderResults = { kind: 'idle' };
      } else if (finderResults.kind !== 'waiting' || finderResults.state !== state) {
        finderResults = { kind: 'waiting', state };
      }

      finderBase = '';
      finderHeld = '';
      finderCursor = '';
      finderRound = { pages: 0, gained: 0 };
      finderAuto = false;
      return;
    }

    // The finder is drawn beside the graph and beside the History view. In the Query view the list of what is recorded is drawn in its place, and while two times are compared the changes between them are: nothing is read for a list that is not drawn, and what it holds is read again when it is.
    if (request.view === 'query' || request.compare !== undefined) {
      findLane.stop();
      return;
    }

    // The list is of one search: the connection, the kind, the start of the name, whether the removed resources are in it and the time. Another search starts the list again; the next page of the same one is added to it.
    // The one switch of the removed resources says what is drawn and what is found.
    const removed = ui.showRemoved;
    const base = JSON.stringify([
      request.plugin,
      request.connection,
      type,
      finderQuery,
      request.at ?? null,
      removed,
    ]);
    if (base !== finderBase) {
      finderBase = base;
      finderCursor = '';
      finderRound = { pages: 0, gained: 0 };
      finderAuto = false;
    }

    // What the list holds is the read of this search, of the page last asked for and of the retries. That read is asked for again when the host says the history changed or the person went to the finder, and the page shows now: a list of a time in the past does not change with it. A search that was refused or failed, or whose
    // next page was, is asked again for the next signal. A page that is not held (another search, the next page) is asked for as it is.
    const parts = [base, finderCursor, retries.finder];
    const held = JSON.stringify(parts);
    const holds =
      finderResults.kind === 'ready' && finderResults.more.kind !== 'failed' && finderHeld === held;
    const failed =
      finderResults.kind === 'failed' ||
      (finderResults.kind === 'ready' && finderResults.more.kind === 'failed');
    const asking = finderAsk && holds && request.at === undefined && !findLane.busy();
    finderAsk = false;
    const key = startable(
      rereads.find,
      findLane,
      parts,
      holds ? 'shown' : failed ? 'failed' : 'nothing',
      told && request.at === undefined,
      false,
      asking,
    );
    if (key === undefined) {
      return;
    }

    // A read again is the search from its first match, in one read as long as the list is (at most what one read holds), whatever pages the person had read: what is drawn stays until it answers, and its next page is the one that answer gives.
    const again = holds;
    const listed = finderResults.kind === 'ready' ? finderResults.found.length : 0;
    const before =
      !again && finderCursor !== '' && finderResults.kind === 'ready' ? finderResults : undefined;
    if (!again) {
      finderResults =
        before === undefined
          ? { kind: 'loading' }
          : {
              ...before,
              more: finderAuto
                ? { kind: 'looking', pages: finderRound.pages }
                : { kind: 'reading' },
            };
    }

    const asked = {
      target: { pluginID: request.plugin, route: { connection: request.connection } },
      type,
      prefix: finderQuery,
      attributes: [NAME_FACT],
      at: request.at ?? '',
      limit: again ? Math.min(FIND_READ, Math.max(FIND_PAGE, listed)) : FIND_PAGE,
      cursor: again ? '' : finderCursor,
      includeRemoved: removed,
    };
    findLane.start(key, asked, (outcome) => {
      finderAuto = false;
      if (outcome.ok) {
        const page = outcome.answer;
        const found = [...(before?.found ?? []), ...foundOf(page)];
        const scanCut = page.truncation.causes.includes('scan');
        finderNext = page.next;
        finderHeld = held;
        finderRound = again
          ? { pages: 1, gained: found.length }
          : { pages: finderRound.pages + 1, gained: finderRound.gained + page.matches.length };
        const more = moreOf(page.next, found.length);
        // A page that the history's bound on its work ended holds few matches or none, and has a next: the finder reads the next page by itself, up to a few, so that nobody presses a button for each one; then it stops and says so. A read again is one read, and says that it was cut.
        const goOn =
          !again &&
          more.kind === 'available' &&
          scanCut &&
          finderRound.gained < FIND_PAGE &&
          finderRound.pages < FIND_ROUND_PAGES;
        finderResults = {
          kind: 'ready',
          found,
          more: goOn ? { kind: 'looking', pages: finderRound.pages } : more,
          coverage: page.coverage,
          scanCut,
          pages: finderRound.pages,
        };
        if (goOn) {
          finderCursor = page.next;
          finderAuto = true;
        }
      } else if (!again) {
        const problem = problemOf(outcome.error);
        finderResults =
          before === undefined
            ? { kind: 'failed', problem }
            : { ...before, more: { kind: 'failed', problem } };
      }

      // A read again that fails leaves the list: the next signal asks again. A signal that came while this read ran is one more read, which `sync` starts.
      sync();
      emit();
    });
  };

  /** When the resource the graph is centred on was removed, when the graph says it no longer exists: the graph says only that it is gone, and the end of the newest version of the resource says when. */
  const syncGone = (access: Access): void => {
    const drawn = sceneNow();
    const centre = drawn === undefined ? undefined : drawn.byId.get(drawn.centreId);
    if (
      access.kind !== 'ready' ||
      graph.kind !== 'ready' ||
      centre === undefined ||
      centre.unresolved ||
      centre.state === 'live'
    ) {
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

    // What was refused or failed is asked again for the next signal, and when the host is not reading the kind just now it waits for it.
    const key = startable(
      rereads.gone,
      goneLane,
      [request.plugin, request.connection, centre.id, retries.details],
      gone.kind === 'failed' || (gone.kind === 'loading' && !goneLane.busy())
        ? 'failed'
        : 'nothing',
      told,
    );
    if (key === undefined) {
      return;
    }

    gone = { kind: 'loading' };
    goneLane.start(
      key,
      {
        target: {
          pluginID: request.plugin,
          route: { connection: request.connection },
          reference: { address: centre.resource.reference.address },
        },
        limit: 1,
      },
      (outcome) => {
        if (!outcome.ok && closedForNow(kindStateOf(access, centre.resource.reference.address))) {
          return;
        }

        gone = outcome.ok
          ? { kind: 'ready', gone: goneOf(outcome.answer.versions[0]) }
          : { kind: 'failed' };
        emit();
      },
    );
  };

  /** The versions of the resource the History view is about, a page at a time, and the stretches in which its kind was not observed, which the list draws in place among them. Nothing is read while another view is shown. */
  const syncHistory = (access: Access): void => {
    const subject =
      request.view === 'history' && access.kind === 'ready' ? request.resource : undefined;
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

    const base = JSON.stringify([request.plugin, request.connection, subjectKey(request)]);
    if (base !== historyBase) {
      historyBase = base;
      historyCursor = '';
      historyNext = '';
      historySelected = undefined;
      versions = { kind: 'idle' };
      gaps = { kind: 'idle' };
    }

    const target = { pluginID: request.plugin, route: { connection: request.connection } };
    const kindState = kindStateOf(access, subject);
    // The list is read again from its first page when the host says the history changed, and joined to what is held; a page of it is read when the person asks for one. A list that was refused or failed, or whose next page was, is asked again for the next signal, and when the
    // host is not reading the kind just now it waits for it.
    const times = rereads.history.times;
    const drawn: Drawn =
      versions.kind === 'ready' && versions.more.kind !== 'failed'
        ? 'shown'
        : versions.kind === 'failed' ||
            versions.kind === 'absent' ||
            (versions.kind === 'ready' && versions.more.kind === 'failed') ||
            (versions.kind === 'loading' && !historyLane.busy())
          ? 'failed'
          : 'nothing';
    const versionsKey = startable(
      rereads.history,
      historyLane,
      [base, historyCursor, retries.history, kindState ?? ''],
      drawn,
      told,
    );
    if (versionsKey !== undefined) {
      const again = drawn === 'shown' && rereads.history.times !== times;
      const before =
        !again && historyCursor !== '' && versions.kind === 'ready' ? versions : undefined;
      if (!again) {
        versions =
          before === undefined ? { kind: 'loading' } : { ...before, more: { kind: 'reading' } };
      }

      historyLane.start(
        versionsKey,
        {
          target: { ...target, reference: { address: subject } },
          limit: HISTORY_PAGE,
          cursor: again ? '' : historyCursor,
        },
        (outcome) => {
          if (again) {
            // A read again that fails leaves the list: the next signal asks again.
            if (outcome.ok && versions.kind === 'ready') {
              const whole = historyCursor === '';
              const page = outcome.answer;
              const joined = joinVersions(versions.versions, page.versions, whole, GRAPH_KIT);
              const more: VersionsMore = whole
                ? page.next === ''
                  ? { kind: 'end' }
                  : { kind: 'available' }
                : versions.more;
              const scanCut = versions.scanCut || page.truncation.causes.includes('scan');
              if (whole) {
                historyNext = page.next;
              }

              if (
                joined !== versions.versions ||
                more.kind !== versions.more.kind ||
                scanCut !== versions.scanCut
              ) {
                versions = { kind: 'ready', versions: joined, more, scanCut };
              }
            }
          } else if (outcome.ok) {
            const page = outcome.answer;
            historyNext = page.next;
            versions = {
              kind: 'ready',
              versions: [...(before?.versions ?? []), ...page.versions],
              more: page.next === '' ? { kind: 'end' } : { kind: 'available' },
              scanCut: (before?.scanCut ?? false) || page.truncation.causes.includes('scan'),
            };
          } else {
            const problem = problemOf(outcome.error);
            if (before === undefined && closedForNow(kindState)) {
              // The host is not reading the kind just now: nothing of that is drawn as a failure, and the list is read again when it is.
              return;
            }

            versions =
              before === undefined
                ? absentOr(problem, kindState)
                : { ...before, more: { kind: 'failed', problem } };
          }

          sync();
          emit();
        },
      );
    }

    // The gaps are read again when the host says what it records changed, which is when a kind stops or starts to be observed, and the last ones stay until they are. Gaps that were refused or failed are asked again for the next signal, and when the host is not reading the kind
    // just now they wait for it.
    const gapsKey = startable(
      rereads.gaps,
      gapsLane,
      [base, retries.gaps, epoch],
      gaps.kind === 'failed' || (gaps.kind === 'loading' && !gapsLane.busy())
        ? 'failed'
        : 'nothing',
      told,
    );
    if (gapsKey !== undefined && !(gaps.kind === 'ready' && !told)) {
      const shownGaps = gaps.kind === 'ready';
      if (!shownGaps) {
        gaps = { kind: 'loading' };
      }

      gapsLane.start(
        gapsKey,
        { target, units: coverageUnitsOf([subject]).units, from: '', to: '' },
        (outcome) => {
          if (!outcome.ok && !shownGaps && closedForNow(kindState)) {
            return;
          }

          gaps = outcome.ok
            ? {
                kind: 'ready',
                spans: gapSpansOf(outcome.answer),
                cut: outcome.answer.truncation.truncated,
              }
            : shownGaps
              ? gaps
              : { kind: 'failed' };
          emit();
        },
      );
    }
  };

  const clearActions = (next = IDLE_ACTIONS): void => {
    actionsLane.stop();
    actions = next;
    actionsBase = '';
    actionsNext = '';
    actionsRequested = undefined;
  };

  /** The action history follows the incarnation, not a version's lifetime or the graph's time. A removal can precede the finish of an action linked to the resource. */
  const syncActions = (access: Access): void => {
    const address = request.resource;
    const entry = selectedEntryOf(rowsNow(access));
    const incarnation =
      entry === undefined
        ? undefined
        : (entry.kind === 'removal' ? entry.last : entry.version).incarnation;
    if (address === undefined || incarnation === undefined || incarnation === '') {
      clearActions(incarnation === '' ? UNAVAILABLE_ACTIONS : IDLE_ACTIONS);
      return;
    }

    const base = JSON.stringify([historyBase, incarnation]);
    const recordingChanged = base === actionsBase && actionsEpoch !== epoch;
    if (base !== actionsBase || recordingChanged) {
      // A recording signal can change what the connection may read. Drop its pages and cursors, even while browsing older runs.
      // A completed empty list can stay visible until the new answer: it holds no runs from that recording epoch.
      clearActions(
        recordingChanged && actions.kind === 'ready' && actions.runs.length === 0
          ? actions
          : IDLE_ACTIONS,
      );
      actionsBase = base;
      actionsEpoch = epoch;
    } else if (actionsLane.busy()) {
      return;
    }

    const wanted = actionsRequested;
    const before = actions.kind === 'ready' ? actions : undefined;
    const unfinished = actions.kind === 'idle' || actions.kind === 'loading';
    // While reading older pages, ordinary data signals leave the list and its cursor in place. Only an explicit refresh replaces that list.
    if (
      wanted === undefined &&
      !unfinished &&
      !recordingChanged &&
      (!told || actionsSeen === signals || before?.browsing === true)
    ) {
      return;
    }

    const append = wanted === 'next';
    actionsRequested = undefined;
    if (append) {
      if (before !== undefined && before.more !== 'reading') {
        actions = { ...before, more: 'reading' };
      }
    } else {
      actionsSeen = signals;
      actions =
        before === undefined
          ? { kind: 'loading' }
          : {
              ...before,
              more: before.more === 'reading' ? 'available' : before.more,
              refresh: 'reading',
            };
    }

    actionsLane.start(
      base,
      {
        target: {
          pluginID: request.plugin,
          route: { connection: request.connection },
          reference: { address, incarnation },
        },
        limit: ACTION_RUNS_PAGE,
        cursor: append ? actionsNext : '',
      },
      (outcome) => {
        if (outcome.ok) {
          const { runs, next } = outcome.answer;
          if (next === '') {
            actionsRequested = undefined;
          }

          actionsNext = next;
          actions = {
            kind: 'ready',
            runs: append && before !== undefined ? [...before.runs, ...runs] : runs,
            more: next === '' ? 'end' : 'available',
            browsing: append,
            refresh: append ? (before?.refresh ?? 'idle') : 'idle',
          };
        } else if (before !== undefined && !invalidatesHistoryAccess(outcome.error)) {
          actions = append
            ? { ...before, more: 'failed' }
            : {
                ...before,
                more: before.more === 'reading' ? 'available' : before.more,
                refresh: 'failed',
              };
        } else {
          // A refusal may mean the earlier pages are no longer readable. Do not show them or disclose the refusal's details.
          actionsRequested = undefined;
          actionsNext = '';
          actions = { kind: 'failed' };
        }

        sync();
        emit();
      },
    );
  };

  const queueActionPage = (before: Extract<ActionsView, { readonly kind: 'ready' }>): void => {
    actionsRequested = 'next';
    actions = { ...before, more: 'reading' };
    sync();
    emit();
  };

  const refreshActions = (): void => {
    actionsLane.stop();
    actionsRequested = 'refresh';
    sync();
    emit();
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
      // The page follows the connection it now shows, as it does when the person chooses it: nothing else tells the host that this window reads it.
      follow();
      writeRoute(paramsOf(request), 'replace');
    }
  };

  let attached = 0;
  /** The connection the page has had its turn with. */
  let tried = '';
  /**
   * A stopped connection is started once, when the page first sees it listed, as a plugin's pages start theirs: a tab restored from a session, or moved to a window of its own, has nobody else to ask. Nobody pressed, so it is the plain start, which signs nothing in
   * and ends no disconnect (`startUnasked`). One a person disconnected (`held`) is theirs to start, and so is one that stops later, or whose start failed.
   */
  const startOnce = (view: ConnectionsView): void => {
    const current = view.kind === 'ready' ? view.current : undefined;
    if (current === undefined || tried === connectionKey(request)) {
      return;
    }

    tried = connectionKey(request);
    if (current.stopped && current.recorded && recorded.getSnapshot().on) {
      void start('startUnasked');
    }
  };

  /**
   * The host's store starts it as every other window part does (one start for overlapping calls, the list read again; for a press, the sign-in the plugin asks for too), and says how it came to: the list the page reads. Asked again once it is over, whatever came
   * of it.
   */
  const start = async (how: 'connect' | 'startUnasked'): Promise<void> => {
    if (connections === undefined || request.connection === '') {
      return;
    }

    await connections[how](request.plugin, request.connection);
    retries.access += 1;
    sync();
    emit();
  };

  /** The access the last sync found could read the history. */
  let readable = false;
  /** The connection of the page was connected and recorded the last time the connections were seen. */
  let reached = false;

  function sync(): void {
    if (attached === 0) {
      return;
    }

    adopt(setupFor());
    const view = setupFor();
    // A connection that is lost takes what was read with it at once, not when the host says so: it may be back before it does, under the same key.
    // The connection that is no longer in a list that is read is lost too, and so is the window's switch of recording being turned off, which `recorded` does not say.
    if (view.kind === 'ready') {
      const current = view.current;
      const now =
        current !== undefined && current.connected && current.recorded && recorded.getSnapshot().on;
      if (reached && !now) {
        lostAccess();
      }

      reached = now;
    }

    syncInfo(view);
    const access = accessOf(view);
    // An access that is lost takes what was read with it, though what comes back is the same connection and the history was not cleared.
    if (readable && access.kind !== 'ready') {
      lostAccess();
    }

    readable = access.kind === 'ready';
    syncKinds(access);
    syncGraph(access);
    if (graph.kind !== 'ready' && graph.kind !== 'loading') {
      projection.receive(undefined);
    }

    syncSelection();
    syncAxis(access);
    syncDetails(access);
    syncGone(access);
    syncHistory(access);
    syncActions(access);
    syncCompareDetail(access);
    syncFinder(access);
    syncCatalog(access);
    follow();
    // Last: the store says `connecting` at once, which syncs again.
    startOnce(view);
  }

  /**
   * Forgets what was read for a connection when the page is about another, or when its history was cleared (`clearing`): nothing of one connection is drawn in another, and nothing of a history is drawn once it was deleted. What the person typed in the finder and what
   * they selected are theirs, not the history's, so a clearing keeps them: the finder asks again with the name that is typed, and the selection stays while the graph is read again and is let go of, as for any graph, if the graph it reads does not hold it.
   */
  function resetConnection(clearing = false): void {
    for (const lane of lanes) {
      // The answer that says the history was cleared is the one the page holds: the lane that read it is not ended, so that the access is not read again at once.
      if (!clearing || lane !== infoLane) {
        lane.stop();
      }
    }

    if (!clearing) {
      findRest?.();
      findRest = undefined;
    }

    info = { kind: 'idle' };
    clearedSeen = undefined;
    kindNames = new Map();
    kindName = namesOf(kindNames);
    graph = { kind: 'idle' };
    graphBase = '';
    baseSettled = '';
    rebindFeed = false;
    graphOwed = false;
    made = invalidations;
    denied.info.clear();
    denied.feed.clear();
    denied.graph.clear();
    feedHeld = undefined;
    forgetAuthorities();
    withheld = false;
    unbound = false;
    resolvedAgain = false;
    unaddressed = false;
    recoveryFrom = '';
    detailsFeed = undefined;
    heardState.graph = undefined;
    projection.receive(undefined);
    recordedStatusRead = false;
    coverage = IDLE_COVERAGE;
    changes = IDLE_CHANGES;
    ghost = undefined;
    detailsBase = '';
    compareDetailBase = '';
    quieten();
    details = undefined;
    gone = { kind: 'idle' };
    finderResults = { kind: 'idle' };
    if (!clearing) {
      finderText = '';
      finderQuery = '';
    }

    finderBase = '';
    finderHeld = '';
    finderCursor = '';
    finderNext = '';
    versions = { kind: 'idle' };
    gaps = { kind: 'idle' };
    historyBase = '';
    historyCursor = '';
    historyNext = '';
    historySelected = undefined;
    clearActions();
    compareView = { kind: 'off' };
    compareBase = '';
    compareDetail = { kind: 'idle' };
    finderRound = { pages: 0, gained: 0 };
    finderAuto = false;
    if (!clearing) {
      selection = undefined;
    }

    turningOn = { busy: false, failed: false };
    statementSent = undefined;
    paired = undefined;
    statementRan = false;
    statementView = { kind: 'idle' };
    statementAgain = false;
    forgetAnswers();
    catalog = { kind: 'idle' };
    joins = [];
    carriers = [];
    joinsRead = 'idle';
    joinsCut = false;
    carriersRead = 'idle';
    labelKeysAsked = false;
    schemaHeld = undefined;
    kindProvider = '';
    kindsFailed = false;
  }

  // ---- The host's word ----
  /**
   * Whether anything the page shows is read again for the host's word that the history changed: what is shown now (the graph, its axis and details, the catalog of the Query view), a comparison that ends now, and the versions the History view lists. A page that shows a time
   * in the past asks only to be told what the host records of the connection, which is also how it learns that it is not live.
   */
  const followsData = (): boolean =>
    request.view === 'history' ||
    (request.view === 'query'
      ? request.at === undefined
      : request.at === undefined || request.compare === 'live');

  /**
   * What the page asks the host to keep it told of, for as long as it is attached: what the host records of its connection, and, for a page that reads the history of it, what it shows. A graph that shows now is bound as its neighbourhood, with the history of the resource the
   * inspector is on. A comparison that ends now follows the changes around its resource from the instant it was read as of. Every other view, and a graph that cannot be read, follows the changes of the connection, which tell it that it is to read again. A page that is not
   * attached follows nothing.
   */
  const followsNow = (): Follows => {
    if (attached === 0 || request.connection === '') {
      return NO_FOLLOWS;
    }

    const info: InfoBinding = {
      source: 'graph',
      read: 'info',
      request: { pluginID: request.plugin, route: { connection: request.connection } },
    };
    if (!followsData()) {
      return { ...NO_FOLLOWS, info };
    }

    const connectionFeed: FeedBinding = {
      source: 'graph',
      read: 'changes',
      request: {
        connections: [{ pluginID: request.plugin, connection: request.connection }],
        from: followedFrom,
        limit: 1,
      },
    };
    const access = accessOf(setupFor());
    if (showsNow(access)) {
      // The graph is bound once `syncGraph` has taken it for the one that is shown, so that no binding is made of a page that is still moving.
      const bound = !unbound && graphBase === liveBase(access);
      // The view of a graph the host withholds is over: what the connection tells is when it is bound again. So is an address that has no authority. A read that failed is the host's to make again.
      const graphNow = bound ? boundGraph(access) : undefined;
      unaddressed &&= graphNow === undefined;
      recoveryFrom = withheld || unaddressed ? recoveryFrom || instantFromMillis(clock.now()) : '';
      const recovery: FeedBinding | undefined =
        recoveryFrom === ''
          ? undefined
          : { ...connectionFeed, request: { ...connectionFeed.request, from: recoveryFrom } };
      return { info, feed: recovery, graph: graphNow, details: boundDetails() };
    }

    const subject = request.resource;
    // A comparison that ends now is followed by the changes around its resource, in the mode and to the depth it was read with. A page that moves to another resource lets go of it in the same step, so the feed is never bound from the instant that another was read as of.
    if (
      request.view === 'explore' &&
      subject !== undefined &&
      request.compare === 'live' &&
      graph.kind === 'ready' &&
      baseSettled !== ''
    ) {
      const depth = depthOf(access);
      const feedFrom = (from: string): FeedBinding => ({
        source: 'graph',
        read: 'changes',
        request: {
          target: {
            pluginID: request.plugin,
            route: { connection: request.connection },
            reference: { address: subject },
          },
          up: depth,
          down: depth,
          relationships: [],
          from,
          limit: FEED_PAGE,
          ...linksAsked(),
        },
      });
      const held = followed.feed;
      // The feed stays bound through the reads that answer it, from the instant it began.
      const kept =
        !rebindFeed && held !== undefined && 'target' in held.request
          ? feedFrom(held.request.from ?? baseSettled)
          : undefined;
      return {
        ...NO_FOLLOWS,
        info,
        feed:
          kept !== undefined && bindingKey(kept) === bindingKey(held)
            ? kept
            : feedFrom(baseSettled),
      };
    }

    return { ...NO_FOLLOWS, info, feed: connectionFeed };
  };

  const boundGraph = (access: Access): NeighbourhoodBinding | undefined => {
    const asked = neighbourhoodRequest(access);
    const reference = asked?.target.reference;
    const address =
      reference === undefined
        ? undefined
        : currentAddress(request.plugin, request.connection, reference.address);
    if (asked === undefined || address === undefined) {
      return undefined;
    }

    // The same facts asked in another order are the same read: the binding that is held is kept.
    const held = followed.graph?.request.attributes ?? [];
    const attributes =
      held.length === projection.attributes.length &&
      projection.attributes.every((name) => held.includes(name))
        ? held
        : projection.attributes;
    return {
      source: 'graph',
      read: 'neighbourhood',
      request: {
        ...asked,
        target: { ...asked.target, reference: { address } },
        ...(attributes.length === 0 ? {} : { attributes }),
      },
    };
  };

  /** The history of the resource the inspector is on: a change of it is what reads what is said of it again. */
  const boundDetails = (): VersionsBinding | undefined => {
    const now = sceneNow();
    const picked =
      selection?.kind === 'node' && now !== undefined ? now.byId.get(selection.id) : undefined;
    if (picked === undefined || picked.unresolved || graph.kind !== 'ready') {
      return undefined;
    }

    const { pluginID, route, reference } = picked.resource;
    const address = currentAddress(pluginID, route.connection, reference.address);
    return address === undefined
      ? undefined
      : {
          source: 'graph',
          read: 'history',
          request: { target: { pluginID, route, reference: { address } }, limit: 1 },
        };
  };

  /** Whether the host keeps current what a binding answers: it answered, and it follows what the answer depends on. A hidden window is not told, and nobody sees it not told. */
  const keptCurrent = (state: DataState | undefined): boolean =>
    state?.phase === 'ready' && state.freshness !== 'stale';

  /** Whether the host withholds what a binding answers: the page lost its access to what it follows, or what it follows is gone. */
  const withholds = (state: DataState): boolean =>
    state.phase === 'denied' || state.phase === 'not-found';

  /**
   * Whether the host begins to withhold `subject`, the thing that a binding follows and not the binding: the feed of one resource and the feed of its connection, which the page follows while it reads the first again, are two subjects, and what the second answers says nothing of the first.
   * A binding that is bound again says that it is loading before it says anything else: that is no recovery. An episode ends when the host answers its subject with anything else.
   */
  const episodeBegins = (held: Set<string>, subject: string, state: DataState): boolean => {
    const withheld = withholds(state);
    const begins = withheld && !held.has(subject);
    if (withheld) {
      held.add(subject);
    } else if (state.phase !== 'loading' && state.phase !== 'idle') {
      held.delete(subject);
    }

    return begins;
  };

  /**
   * What the host withholds of what the page follows is no longer the page's to show: every graph that was drawn of it (the one that shows now, the one of a time in the past, and the two of a comparison) is let go of, the reads that are in flight are ended, and the graph is read again,
   * which the host refuses or answers as it says now. Whether anything was let go of.
   *
   * A denial is one EPISODE: from the first time the host withholds a binding until it answers that binding otherwise. The page is let go of once for it. The feed is bound again when the graph has been read, and the host that goes on withholding it says so again: that is the same
   * episode, and nothing more is let go of or read for it.
   */
  const letGoOfGraph = (ofConnection = false, rebind = true): boolean => {
    const drawn =
      graph.kind === 'ready' ||
      compareView.kind === 'ready' ||
      changes.state !== 'idle' ||
      coverage.state !== 'idle' ||
      gone.kind !== 'idle' ||
      versions.kind !== 'idle' ||
      statementView.kind !== 'idle' ||
      tabs.some(({ parked }) => parked !== undefined) ||
      details !== undefined ||
      (ofConnection && finderResults.kind !== 'idle');
    if (!drawn && !graphLane.busy() && !compareLane.busy()) {
      return false;
    }

    // Everything that draws the data of the graph that was lost goes in this one step: the History view's versions, the axis, the statement's result and what the page knew of the resource that went. The views are read again by the syncs that follow, from nothing.
    for (const lane of [
      graphLane,
      compareLane,
      changesLane,
      coverageLane,
      goneLane,
      historyLane,
      gapsLane,
      detailsLane,
      compareDetailLane,
      statementLane,
    ]) {
      lane.stop();
    }

    graph = graph.kind === 'idle' ? graph : { kind: 'loading' };
    compareView = compareView.kind === 'off' ? compareView : { kind: 'loading' };
    ghost = undefined;
    graphBase = '';
    compareBase = '';
    coverage = IDLE_COVERAGE;
    changes = IDLE_CHANGES;
    gone = { kind: 'idle' };
    versions = { kind: 'idle' };
    gaps = { kind: 'idle' };
    historyBase = '';
    historyCursor = '';
    historyNext = '';
    historySelected = undefined;
    details = undefined;
    detailsBase = '';
    compareDetail = { kind: 'idle' };
    compareDetailBase = '';
    statementView = { kind: 'idle' };
    statementSent = undefined;
    statementRan = false;
    forgetAnswers();
    if (ofConnection) {
      // What the host withholds of the connection includes the names of what it holds: the finder's list is of them.
      findLane.stop();
      finderResults = { kind: 'idle' };
      finderBase = '';
      finderCursor = '';
      finderNext = '';
    }

    retries.graph += 1;
    invalidations += 1;
    // A graph that is bound is read again by being bound again: the host tells a view only an answer that differs.
    unbound ||= rebind && followed.graph !== undefined;
    return true;
  };

  /** Whether the page is told of changes: what the binding that carries what the page shows says, and true when it follows nothing. */
  const retell = (): void => {
    // Until the graph binding speaks, what the other bindings say stands.
    const carried =
      heardState.graph !== undefined && !withheld
        ? heardState.graph
        : followed.feed === undefined
          ? heardState.info
          : heardState.feed;
    told =
      (followed.info === undefined &&
        followed.feed === undefined &&
        followed.graph === undefined) ||
      keptCurrent(carried);
  };

  const bindingKey = (binding: unknown): string | undefined =>
    binding === undefined ? undefined : JSON.stringify(binding);

  /** Asks the host to follow what the page needs followed now, and lets go of what it no longer needs. What was heard of a binding that is let go of is forgotten. */
  const follow = (): void => {
    const next = followsNow();
    const infoChanged = bindingKey(next.info) !== bindingKey(followed.info);
    const feedChanged = bindingKey(next.feed) !== bindingKey(followed.feed);
    const graphChanged = bindingKey(next.graph) !== bindingKey(followed.graph);
    const detailsChanged = bindingKey(next.details) !== bindingKey(followed.details);
    if (!infoChanged && !feedChanged && !graphChanged && !detailsChanged) {
      return;
    }

    if (graphChanged) {
      graphHeard = undefined;
    }

    if (graphChanged && next.graph !== undefined) {
      projection.started();
      graphAsked = {
        liveStatus: projection.currentStatus,
        recordedStatus: projection.recordedStatus,
        at: clock.tick(),
      };
    } else if (graphChanged) {
      // What a binding that is made again for other facts has not yet said keeps what the last said; one that is let go of says nothing.
      heardState.graph = undefined;
    }

    if (detailsChanged) {
      detailsFeed = undefined;
    }

    if (infoChanged) {
      heardState.info = undefined;
      recordingHeard = undefined;
    }

    if (feedChanged) {
      heardState.feed = undefined;
      feedHeld = undefined;
      rebindFeed = false;
    }

    followed = next;
    retell();
  };

  /** What the host says of what it records of the connection: when it says another, the access, the bands of the axis and the gaps of the versions are asked again. What it says first is what it records now, and nothing changed. */
  const hearInfo = (binding: InfoBinding | undefined, heard: Heard<GraphHistoryInfo>): void => {
    if (binding === undefined || bindingKey(binding) !== bindingKey(followed.info)) {
      return;
    }

    const was = told;
    heardState.info = heard.state;
    const starts = episodeBegins(denied.info, 'info', heard.state);
    if (withholds(heard.state)) {
      const letGo = starts && letGoOfGraph(true);
      recordingHeard = undefined;
      retell();
      follow();
      if (letGo || told !== was) {
        sync();
        emit();
      }

      return;
    }

    const { data } = heard;
    // What it records, and not how much: the size of the history moves with every change, and is no word of what the host records. What the host's record says of the connection (the questions about older details, how far their removal has gone) is no word of what it records either, and
    // moves with every step of a removal: nothing of the graph depends on it.
    const stamp =
      data === undefined
        ? undefined
        : JSON.stringify([
            data.available,
            data.reason,
            recordingStampOf(data.recording),
            data.promptness,
          ]);
    let changed = false;
    if (stamp !== undefined) {
      if (recordingHeard !== undefined && recordingHeard !== stamp) {
        // What the host records of the connection is what decides what it can say of the graph: a kind that began to record, a history that was cleared.
        retries.access += 1;
        epoch += 1;
        signals += 1;
        graphOwed = true;
        invalidations += 1;
        changed = true;
        forgetFailedLookups();
        // A graph the host withheld may be readable by what it records now. A binding that has not been heard is the one that was made for it.
        unbound ||= followed.graph !== undefined && withheld && heardState.graph !== undefined;
      }

      recordingHeard = stamp;
    }

    retell();
    if (changed || told !== was) {
      sync();
      emit();
    }
  };

  /**
   * What the host says of the changes of what the page follows with a feed. A change that is told is a signal for every part of the page that follows the history. The feed is read again from its start when the host says that what the page holds may be stale (a reset, a gap,
   * more changes than it keeps), and a comparison that ends now is read again once. So it is when the host has not kept the page told and keeps it again: what came meanwhile is not known.
   */
  const hearFeed = (binding: FeedBinding | undefined, heard: Heard<GraphFeed<'changes'>>): void => {
    if (binding === undefined || bindingKey(binding) !== bindingKey(followed.feed)) {
      return;
    }

    const key = bindingKey(binding) ?? '';
    feedHeld =
      feedHeld?.key === key
        ? feedHeld
        : { key, ready: false, first: undefined, counted: 0, live: undefined };
    const held = feedHeld;
    const was = told;
    const live = keptCurrent(heard.state);
    // A binding waits for its first page after every settled read. That wait is no loss of coverage: retiring the status for it would blank the marks on every loading to ready change.
    const starting =
      held.live === undefined &&
      heard.data === undefined &&
      (heard.state.phase === 'loading' || heard.state.phase === 'idle');
    const retired = !starting && !live && retireStatus();
    // The page that was told before and is not now, and is told again, has missed what came between. The first time the host answers is no such time, and neither is a binding that was loading before it answered.
    let again = held.ready && held.live === false && live;
    held.live = live;
    heardState.feed = heard.state;
    const starts = episodeBegins(
      denied.feed,
      JSON.stringify({ ...binding.request, from: undefined, limit: undefined }),
      heard.state,
    );
    if (withholds(heard.state)) {
      const letGo = starts && letGoOfGraph();
      follow();
      retell();
      if (letGo || told !== was) {
        sync();
        emit();
      }

      return;
    }

    let news = false;
    const { data } = heard;
    if (data !== undefined) {
      if (held.ready && (data.first !== held.first || data.deltas.length < held.counted)) {
        again = true;
        // The host keeps so many deltas and then reads the first page again from the instant the feed began (the list of deltas is shorter than the one that was counted), which it scans from further back each time: the read that answers is the point to bind the feed again, from the instant that read is complete up to.
        rebindFeed ||= data.deltas.length < held.counted;
        held.counted = 0;
      }

      // An answer that is cut (the first page holds only some of the changes since the instant) is the host's word that it will tell no more of what came after it: the weak links are told so, as a first page that is read again and no delta. The feed is bound again from the instant of the read that answers, or it would never move past that page.
      rebindFeed ||= data.first.truncation.truncated || (data.first.next ?? '') !== '';
      // The first page of a feed that ends a comparison now is checked against what the comparison read: a change in it that the read does not hold is one to read again.
      const comparing =
        request.compare === 'live' &&
        !held.ready &&
        readsAgain([data.first], parseInstant(baseSettled));
      // A change that came before the first answer of the feed that recovers a graph is in its first page and in no delta.
      const missed =
        !held.ready &&
        recoveryFrom !== '' &&
        binding.request.from === recoveryFrom &&
        data.first.nodes.length + data.first.edges.length > 0;
      held.first = data.first;
      held.ready = true;
      news = data.deltas.length > held.counted || comparing || missed;
      held.counted = data.deltas.length;
    }

    if (again) {
      graphOwed = true;
      invalidations += 1;
    }

    if (news || again) {
      signals += 1;
      // What the host records of the connection that could not be read is asked again for any change that is told.
      if (info.kind === 'failed' && !infoLane.busy()) {
        retries.access += 1;
      }

      forgetFailedLookups();
      // The view of a graph the host withholds is over: it is made again for what was told. A binding that has not been heard is that new one, and letting go of it in the same commit as the last would leave the page's binding as it was, which binds nothing.
      unbound ||= followed.graph !== undefined && withheld && heardState.graph !== undefined;
    }

    retell();
    if (news || again || retired || told !== was) {
      sync();
      emit();
    }
  };

  const problemOfState = (state: DataState): Problem => ({
    kind:
      state.phase === 'denied' ? 'forbidden' : state.phase === 'not-found' ? 'not-found' : 'other',
    title: '',
    detail: line(state.error?.message ?? '', 300),
    requestId: state.error?.traceId === undefined ? undefined : line(state.error.traceId, 80),
  });

  /** What the host answers for the graph that shows now, which is the graph, and what it says of it. */
  const hearGraph: GraphModel['hearGraph'] = (binding, heard) => {
    if (binding === undefined) {
      // The page let go of the binding that was to be made again.
      if (unbound && followed.graph === undefined) {
        unbound = false;
        follow();
        sync();
        emit();
      }

      return;
    }

    if (bindingKey(binding) !== bindingKey(followed.graph)) {
      return;
    }

    graphRefresh = heard.refresh;
    const { data, state } = heard;
    // A binding that was just made has nothing to say: what is drawn, and whether the page is told, stay as they were.
    if (
      (data === undefined && (state.phase === 'loading' || state.phase === 'idle')) ||
      (graphHeard?.data === data && graphHeard?.state === state)
    ) {
      return;
    }

    graphHeard = { data, state };

    const was = told;
    // Whether what is drawn was known to be the graph now.
    const answered = heardState.graph?.phase === 'ready';
    heardState.graph = state;
    const retired = !keptCurrent(state) && retireStatus();
    const access = accessOf(setupFor());
    const starts = episodeBegins(denied.graph, graphBase, state);
    const settle = (changed: boolean): void => {
      retell();
      if (changed || told !== was) {
        sync();
        emit();
      }
    };

    if (withholds(state)) {
      if (!starts && graph.kind !== 'loading') {
        settle(retired);
        return;
      }

      // A denial ends the view; a subject that is gone leaves it open for the host to read again.
      withheld = state.phase === 'denied';
      // A subject that was never drawn and is not there takes nothing with it.
      if (withheld || graph.kind === 'ready') {
        letGoOfGraph(false, false);
      }

      graphBase = liveBase(access);
      const kind = kindStateOf(access, request.resource);
      graph =
        state.phase === 'not-found' && closedForNow(kind)
          ? { kind: 'loading' }
          : absentOr(problemOfState(state), kind);
      settle(true);
      return;
    }

    // The authority the address was bound with has passed: its plugin is asked for the current one, once until an answer comes. A new one that is refused too is a lookup that failed.
    if (state.error?.code === 'RESET_REQUIRED' && deps.authority !== undefined) {
      if (!resolvedAgain) {
        resolvedAgain = true;
        forgetAuthorities();
      } else {
        authorities.set(
          authorityKey(request.plugin, request.connection, request.resource?.type ?? ''),
          { problem: problemOfState(state) },
        );
        unaddressed = true;
      }

      follow();
      settle(true);
      return;
    }

    if (state.phase !== 'ready' || data === undefined) {
      if (state.phase === 'loading' || state.phase === 'idle') {
        settle(retired);
        return;
      }

      const problem = problemOfState(state);
      if (graph.kind === 'ready') {
        graph = { ...graph, stale: problem };
      } else if (!closedForNow(kindStateOf(access, request.resource))) {
        graph = absentOr(problem, kindStateOf(access, request.resource));
      }

      settle(true);
      return;
    }

    resolvedAgain = false;
    withheld = false;
    const held = graph.kind === 'ready' ? graph : undefined;
    // An answer that says what the last said keeps the last: nothing that is drawn is made again for it.
    const same = held !== undefined && sameNeighbourhood(held.data.read, data);
    // A new answer is the host's word of a change, which a live graph hears from nothing else: a lookup that failed for another kind, the inspected resource's, is made again.
    if (!same) {
      forgetFailedLookups();
    }

    // Status is drawn only of an answer the host keeps current.
    const current = keptCurrent(state);
    const liveStatus = current && graphAsked.liveStatus;
    const recordedStatus = current && graphAsked.recordedStatus;
    if (
      same &&
      held.stale === undefined &&
      held.data.liveStatus === liveStatus &&
      recordedStatusRead === recordedStatus
    ) {
      graphSeen = signals;
      graphAnswered = signals;
      settle(retired || !answered);
      return;
    }

    const before = held === undefined ? undefined : sceneNow();
    const read = same ? held.data.read : data;
    const settled = same ? held.data.settled : (data.settled ?? '');
    recordedStatusRead = recordedStatus;
    graph = {
      kind: 'ready',
      data: {
        read,
        at: undefined,
        liveStatus,
        readMs: Math.max(0, Math.round(clock.tick() - graphAsked.at)),
        readAt: instantFromMillis(clock.now()),
        settled,
      },
      stale: undefined,
    };
    projection.receive(read);
    if (held !== undefined && !same) {
      // Another answer is a change for every part of the page that follows the history.
      signals += 1;
    }

    graphSeen = signals;
    graphAnswered = signals;
    if (!same) {
      nowMs = millisOf(settled) ?? clock.now();
    }

    keepSelected(before);
    if (request.resource !== undefined && data.nodes.length > 0) {
      shared.centred(connectionKey(request), request.resource);
    }

    settle(true);
  };

  /** A change of the history of the resource the inspector is on: what is said of it is read again. */
  const hearDetails: GraphModel['hearDetails'] = (binding, { data, state }) => {
    const key = bindingKey(binding);
    if (
      key === undefined ||
      key !== bindingKey(followed.details) ||
      (data === undefined && !withholds(state))
    ) {
      return;
    }

    const last = detailsFeed?.key === key ? detailsFeed : undefined;
    let changed: boolean;
    if (data === undefined) {
      changed = last !== undefined;
      detailsFeed = undefined;
    } else {
      // The first page a binding gives is compared with what is drawn, so that binding it reads nothing that is held; after it, a delta or a first page read again is a change.
      changed =
        last === undefined
          ? details?.kind === 'ready' &&
            JSON.stringify(data.first.versions[0] ?? null) !== detailsVersion
          : data.first !== last.first || data.deltas.length !== last.count;
      detailsFeed = { key, first: data.first, count: data.deltas.length };
    }

    if (changed) {
      detailsAsk = true;
      sync();
      emit();
    }
  };

  /** Makes `next` what the page shows, and tells the route when the person did it. */
  const move = (next: GraphRequest, how: 'replace' | 'push' | undefined): void => {
    if (sameRequest(next, request)) {
      return;
    }

    if (connectionKey(next) !== connectionKey(request)) {
      resetConnection();
    } else if (subjectKey(next) !== subjectKey(request)) {
      projection.receive(undefined);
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

  const toggled = (list: readonly string[], item: string): readonly string[] =>
    list.includes(item) ? list.filter((held) => held !== item) : [...list, item];

  const statementRequest = ({ rows, within: _within, ...input }: Sent): GraphStatementRequest => ({
    target: { pluginID: request.plugin, route: { connection: request.connection } },
    ...input,
    maxRows: rows,
  });

  /**
   * Sends a statement and delivers what came of it. A read `again` is the shown answer read with another page size: the view stays that answer until the new one comes, so that the table keeps where it is; any other read says that it is running. The host is asked for the
   * rows of `sent`, whatever the person has chosen since.
   */
  const send = (sent: Sent, again: boolean, other?: StatementAnswer): void => {
    statementSent = sent;
    // Keep the originating table available even when the plan is refused, fails or is cancelled.
    paired = sent.explain ? other : undefined;
    statementRan = !sent.explain || paired !== undefined;
    statementRuns += 1;
    statementAgain = again;
    if (!again) {
      if (sent.explain) {
        planId = statementRuns;
      } else {
        tableId = statementRuns;
      }

      statementView = { kind: 'running' };
    }

    const started = clock.tick();
    statementLane.start(String(statementRuns), statementRequest(sent), (outcome) => {
      statementAgain = false;
      if (outcome.ok) {
        rememberBudget(outcome.answer);
        statementView = answerOf(
          outcome.answer,
          sent,
          Math.max(0, Math.round(clock.tick() - started)),
        );
        if (statementView.kind === 'ready') {
          paired = other;
        }
      } else {
        const now = accessOf(setupFor());
        statementView = failureOf(
          problemOf(outcome.error),
          sent,
          now.kind === 'ready' ? now.historyStart : '',
        );
        // A refusal of access, or a history that is closed, is said of everything the page drew of it: only the failure is left. A time before the history starts is no such thing.
        if (invalidatesHistoryAccess(outcome.error) && statementView.kind !== 'before-start') {
          forgetAnswers();
        }
      }

      emit();
    });
    emit();
  };

  /** Reads the shown answer again for the page size now chosen, over the text and the time it was read with, and not over what the editor holds now. Nothing when no answer is shown. */
  const readAgain = (): void => {
    if (statementView.kind !== 'ready' || statementSent === undefined) {
      return;
    }

    send({ ...statementSent, rows: pageRows() }, true);
  };

  /** A check takes the same target, text, bounds, time and bindings as a run. */
  const prepare = (requestPlan: boolean, pinned?: { readonly part: Range | undefined }) => {
    const whole = normalised(statementText);
    if (request.view !== 'query' || whole.trim() === '' || accessOf(setupFor()).kind !== 'ready') {
      return undefined;
    }

    // What is run is the selection, or the statement at the caret when the text holds more than one, and else all of it. A selection of space is nothing to run.
    const part = pinned === undefined ? partNow() : pinned.part;
    if (part !== undefined && part.start === part.end) {
      return undefined;
    }

    const text = part === undefined ? whole : normalised(statementText.slice(part.start, part.end));
    const within: Within | undefined =
      part === undefined
        ? undefined
        : { text: whole, start: normalised(statementText.slice(0, part.start)).length };
    const bytes = new TextEncoder().encode(text).length;
    const bindings =
      bytes <= STATEMENT_BYTES
        ? bindingsOf(text, drafts, part === undefined ? parameters : parametersOf(text))
        : undefined;
    const explain = requestPlan || explainOf(text);
    const sent: Sent = {
      text,
      at: statementAt(),
      rows: pageRows(),
      explain,
      ...(within === undefined ? {} : { within }),
      ...(bindings?.ok && bindings.params !== undefined ? { params: bindings.params } : {}),
    };
    return { sent, whole, bytes, bindings };
  };

  /** The part of the text that the check in flight is of, which is where what it finds is drawn. */
  let checkedWithin: Within | undefined;
  let checkedSent: Sent | undefined;
  /** The part of the text that the check was last asked for: the caret moving into another statement asks for it again. */
  let checkedPart = '';
  function scheduleCheck(): void {
    checked = undefined;
    checkedPart = partKey();
    checkingAt = statementAt();
    check?.schedule(
      () => {
        const draft = prepare(true);
        if (!draft?.bindings?.ok) {
          return undefined;
        }

        // An answer that is shown is of one part of the text: another part is not checked for it.
        const current =
          statementSent?.at === draft.sent.at &&
          !edited(draft.whole) &&
          statementSent.text === draft.sent.text &&
          statementSent.within?.start === draft.sent.within?.start;
        if (
          current &&
          (statementView.kind === 'ready' ||
            statementView.kind === 'refused' ||
            statementView.kind === 'running')
        ) {
          return undefined;
        }

        checkedWithin = draft.sent.within;
        checkedSent = draft.sent;
        return statementRequest(draft.sent);
      },
      (diagnostic) => {
        checked =
          diagnostic === null
            ? null
            : refusalOf(diagnostic, statementText, undefined, checkedWithin);
        emit();
      },
      (error) => {
        // A check says what a run would: access that is gone is gone for everything drawn of it, and a time before the history starts is no such thing.
        if (checkedSent !== undefined && invalidatesHistoryAccess(error)) {
          const now = accessOf(setupFor());
          if (
            failureOf(problemOf(error), checkedSent, now.kind === 'ready' ? now.historyStart : '')
              .kind !== 'before-start'
          ) {
            lostAccess();
            emit();
          }
        }
      },
    );
  }

  const draftChanged = (): void => {
    scheduleCheck();
    rememberSoon();
    emit();
  };

  /** The part that the last run sent, found in the text as it is now: while the text is the one that ran, running again is running that, whatever the caret says now. None once the text was edited. */
  const sentPart = (): { readonly part: Range | undefined } | undefined => {
    if (
      statementSent === undefined ||
      normalised(statementText) !== (statementSent.within?.text ?? statementSent.text)
    ) {
      return undefined;
    }

    const { within, text } = statementSent;
    return {
      part:
        within === undefined
          ? undefined
          : {
              start: rawOffset(statementText, within.start),
              end: rawOffset(statementText, within.start + text.length),
            },
    };
  };

  const submit = (requestPlan: boolean, pinned?: { readonly part: Range | undefined }): void => {
    const draft = prepare(requestPlan, pinned);
    if (draft === undefined) {
      return;
    }

    stopChecking();
    const { sent, whole, bytes, bindings } = draft;
    const { text, explain } = sent;
    const other =
      statementView.kind === 'ready' &&
      !statementAgain &&
      !edited(whole) &&
      statementSent?.text === text &&
      statementSent.at === sent.at &&
      statementSent.rows === sent.rows
        ? statementSent.explain === explain
          ? paired
          : statementView
        : undefined;
    sentDrafts = drafts;
    rememberNow();
    if (bindings?.ok) {
      // A run is what is listed again; a plan is not, and neither is what was never sent.
      if (!requestPlan) {
        shared.statements.ran(text);
      }

      send(sent, false, other);
      return;
    }

    statementLane.stop();
    statementAgain = false;
    statementSent = sent;
    statementRan = false;
    paired = undefined;
    statementView =
      bindings === undefined
        ? {
            kind: 'failed',
            problem: {
              kind: 'other',
              title: STATEMENT.tooLong.title,
              detail: STATEMENT.tooLong.detail(Math.ceil(bytes / 1024)),
              requestId: undefined,
            },
          }
        : refusalOf(bindings.diagnostic, text, bindings.parameter, sent.within);
    emit();
  };

  // ---- Statement tabs ----

  /** A tab with nothing in it, under an id that no tab of the Graph tab has. */
  const freshTab = (): StatementTab => {
    let serial = tabs.reduce((most, { id }) => Math.max(most, Number(id) || 0), 0) + 1;
    while (tabs.some(({ id }) => id === String(serial))) {
      serial += 1;
    }

    return {
      id: String(serial),
      text: '',
      params: {},
      caret: { start: 0, end: 0 },
      parked: undefined,
    };
  };

  /** The open tab is left: what is in the editor goes into its record, with its answer, and a run that is in flight is ended. */
  const leaveTab = (): void => {
    statementLane.stop();
    statementAgain = false;
    if (statementView.kind === 'running') {
      statementView = { kind: 'cancelled' };
    }

    stopChecking();
    const tab = tabs.find(({ id }) => id === activeTab);
    if (tab !== undefined) {
      tab.text = statementText;
      tab.params = drafts;
      tab.caret = caret;
      tab.parked =
        statementSent === undefined && statementView.kind === 'idle'
          ? undefined
          : {
              sent: statementSent,
              view: statementView,
              paired,
              ran: statementRan,
              tableId,
              planId,
              sentDrafts,
            };
    }
  };

  /** A tab is opened: the editor holds its text and drafts, and the page its answer, as the tab left them. */
  const enterTab = (tab: StatementTab): void => {
    activeTab = tab.id;
    statementText = tab.text;
    drafts = tab.params;
    parameters = parametersOf(normalised(statementText));
    const held = tab.parked;
    statementSent = held?.sent;
    statementView = held?.view ?? { kind: 'idle' };
    paired = held?.paired;
    statementRan = held?.ran ?? false;
    tableId = held?.tableId ?? 0;
    planId = held?.planId ?? 0;
    sentDrafts = held?.sentDrafts ?? drafts;
    tab.parked = undefined;
    caret = tab.caret;
    checked = undefined;
    scheduleCheck();
    rememberNow();
    sync();
    emit();
  };

  /** Everything the tabs that are not open hold of what their statements read. */
  function forgetParked(): void {
    for (const tab of tabs) {
      tab.parked = undefined;
    }
  }

  /** Every answer the page holds of a statement, apart from the one that is shown: the other tabs', and the table that a plan is of. What is shown says what happened to it. */
  function forgetAnswers(): void {
    paired = undefined;
    forgetParked();
  }

  /** What the page held of its statements was read with an access that is gone: nothing of it is drawn again, and no read that is in flight says anything when it answers. */
  const lostAccess = (): void => {
    statementLane.stop();
    stopChecking();
    statementAgain = false;
    statementSent = undefined;
    statementRan = false;
    statementView = { kind: 'idle' };
    forgetAnswers();
  };

  /** The text in the editor is another. What a refusal pointed at no longer describes it, and the drafts of names that are not in it any more go. */
  const setText = (text: string): void => {
    if (text === statementText) {
      return;
    }

    statementText = text;
    const next = parametersOf(normalised(text));
    if (
      parameters.length !== 0 &&
      (parameters.length !== next.length ||
        parameters.some(({ name }, index) => name !== next[index]?.name))
    ) {
      const active = new Set(next.map(({ name }) => name));
      drafts = Object.fromEntries(Object.entries(drafts).filter(([name]) => active.has(name)));
    }

    parameters = next;
    draftChanged();
  };

  const openTab = (): boolean => {
    if (tabs.length >= MOST_TABS) {
      return false;
    }

    leaveTab();
    const tab = freshTab();
    tabs.push(tab);
    enterTab(tab);
    return true;
  };

  return {
    getSnapshot: () => {
      cached ??= build();
      return cached;
    },
    hearInfo,
    hearFeed,
    hearGraph,
    hearDetails,
    openFinder: () => {
      finderAsk = true;
      sync();
      emit();
    },
    subscribe: (listener) => addListener(listeners, listener),
    attach: () => {
      attached += 1;
      followedFrom = instantFromMillis(clock.now());
      if (attached === 1 && deps.graphVisuals !== undefined) {
        // The window's packs may have changed while the tab held no subscriptions.
        projection.attach();
        scene = undefined;
      }

      follow();
      const stops = [
        shared.statements.subscribe(emit),
        ...(connections === undefined
          ? []
          : [
              connections.subscribe(() => {
                sync();
                emit();
              }),
            ]),
        recorded.subscribe(() => {
          sync();
          emit();
        }),
      ];
      // What changed while the page was away is not known: what it draws is read again once the host tells it, and at once when it does already.
      signals += 1;
      sync();
      emit();
      return () => {
        attached -= 1;
        if (attached === 0) {
          projection.detach(graphLane.busy() || compareLane.busy());
          unbound = false;
        }

        follow();
        for (const stop of stops) {
          stop();
        }

        for (const lane of lanes) {
          lane.stop();
        }

        actionsRequested = undefined;
        if (
          actions.kind === 'ready' &&
          (actions.more === 'reading' || actions.refresh === 'reading')
        ) {
          actions = {
            ...actions,
            more: actions.more === 'reading' ? 'available' : actions.more,
            refresh: actions.refresh === 'reading' ? 'idle' : actions.refresh,
          };
        }

        quieten();
        stopExplaining();

        // A statement that was running is ended with the page, and says so when the page comes back.
        if (statementView.kind === 'running') {
          statementView = { kind: 'cancelled' };
        }

        // A statement that was read again keeps the answer it had: the read is ended with the page.
        statementAgain = false;

        rememberNow();
        findRest?.();
        findRest = undefined;
        // What the page follows is none now: whoever binds it lets go.
        emit();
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
      const next: GraphRequest = {
        plugin,
        connection: key,
        resource: undefined,
        at: undefined,
        depth: undefined,
        compare: undefined,
        view: request.view,
      };
      // A tab never changes its connection: the graph of another one opens as a tab of its own, and this page stays with what it shows.
      if (writeRoute(paramsOf(next), 'push')) {
        move(next, undefined);
      }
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
    setLinks: (links) => {
      if (links !== ui.links) {
        press((held) => ({ ...held, links }));
      }
    },
    setProjection: projection.choose,
    setLiveStatus: projection.setLiveStatus,
    setQueryProjection: (next) => {
      if (next !== queryProjection) {
        queryProjection = next;
        remember();
        emit();
      }
    },
    hearValues: (next) => {
      const held = next.size === 0 ? NO_VALUES : next;
      if (held !== values) {
        values = held;
        emit();
      }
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
      // A resource that a link brought from another connection or plugin is not one of this page's history: the page is about its own connection.
      const held =
        next === 'history' && selection?.kind === 'node' && drawn !== undefined
          ? drawn.byId.get(selection.id)
          : undefined;
      const picked =
        held !== undefined &&
        held.resource.pluginID === request.plugin &&
        held.resource.route.connection === request.connection
          ? held.resource.reference.address
          : undefined;
      if (picked !== undefined) {
        selection = undefined;
      }

      // A statement reads as of one time: leaving a comparison for it keeps the later end, as turning the comparison off does.
      const single =
        next === 'query' && request.compare !== undefined
          ? { at: request.compare === 'live' ? undefined : request.compare, compare: undefined }
          : {};
      move(
        {
          ...request,
          view: next,
          ...(picked === undefined ? {} : { resource: picked }),
          ...single,
        },
        'push',
      );
    },
    selectVersion: (id) => {
      historySelected = id ?? null;
      sync();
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
    loadMoreActionRuns: () => {
      if (actions.kind === 'ready' && actions.more === 'available') {
        queueActionPage(actions);
      }
    },
    refreshActionRuns: () => {
      if (actions.kind === 'ready' && actions.browsing && actions.refresh !== 'reading') {
        refreshActions();
      }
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
        const earliest =
          access.kind === 'ready' &&
          (parseInstant(range) ?? 0n) < (parseInstant(access.historyStart) ?? 0n)
            ? access.historyStart
            : range;
        const earlier =
          later === 'live' || (parseInstant(earliest) ?? 0n) < (parseInstant(later) ?? 0n)
            ? earliest
            : justBefore(later);
        move({ ...request, at: earlier, compare: later }, 'push');
      } else {
        move(
          {
            ...request,
            at: request.compare === 'live' ? undefined : request.compare,
            compare: undefined,
          },
          'push',
        );
      }
    },
    setWindow: (from, to) => {
      nowMs = clock.now();
      // A later end at or after now is the live end: the comparison then follows it.
      move(
        {
          ...request,
          at: from,
          compare: (parseInstant(to) ?? 0n) >= (parseInstant(instantNow()) ?? 0n) ? 'live' : to,
        },
        'replace',
      );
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
        const found = [...drawn.edgeById.values()].find(
          (edge) =>
            edge.edge.type === target.type &&
            edge.source === target.source &&
            edge.target === target.target,
        );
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
    setDetails: (details) => {
      press((held) =>
        request.view === 'history' ? { ...held, historyDetails: details } : { ...held, details },
      );
    },
    setAxisHidden: (hidden) => {
      press((held) => ({ ...held, axisHidden: hidden }));
    },
    setZone: (zone) => {
      press((held) => ({ ...held, zone }));
    },
    setPreset: (preset) => {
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

      // The person asked for more: a new round of pages begins.
      finderRound = { pages: 0, gained: 0 };
      finderCursor = finderNext;
      sync();
      emit();
    },
    attachChecks: (create) => {
      check = create(timers, (asked) => history.statement(asked));
      return () => {
        stopChecking();
        check = undefined;
      };
    },
    attachParts: (part) => {
      cutter = part;
      return () => {
        cutter = undefined;
      };
    },
    setStatement: setText,
    setStatementSelection: (selection) => {
      caret = selection;
      // A caret that goes to another statement is at another part: what is checked and what the toolbar says of the time are of that one.
      if (partKey() !== checkedPart) {
        scheduleCheck();
        emit();
      }
    },
    openStatementTab: () => {
      openTab();
    },
    selectStatementTab: (id) => {
      const tab = tabs.find((held) => held.id === id);
      if (tab === undefined || id === activeTab) {
        return;
      }

      leaveTab();
      enterTab(tab);
    },
    closeStatementTab: (id) => {
      const index = tabs.findIndex((held) => held.id === id);
      if (index < 0) {
        return;
      }

      if (id !== activeTab) {
        tabs.splice(index, 1);
        remember();
        emit();
        return;
      }

      leaveTab();
      tabs.splice(index, 1);
      if (tabs.length === 0) {
        tabs.push(freshTab());
      }

      const [next] = tabs.slice(Math.min(index, tabs.length - 1));
      if (next !== undefined) {
        enterTab(next);
      }
    },
    openRecent: (text, where) => {
      if (where === 'new' && !openTab()) {
        return;
      }

      setText(text);
    },
    clearRecent: shared.statements.clear,
    setStatementParam: (name, json) => {
      if (draftOf(drafts, name) === json) {
        return;
      }

      drafts = { ...drafts, [name]: json };
      draftChanged();
    },
    setStatementAt: (at) => {
      press((held) => ({ ...held, statementAt: at }));
    },
    runStatement: () => {
      submit(false);
    },
    explainStatement: () => {
      submit(true);
    },
    retryStatement: () => {
      if (statementSent?.explain && paired !== undefined && statementView.kind !== 'before-start') {
        send(statementSent, false, paired);
      } else {
        submit(statementSent?.explain === true, sentPart());
      }
    },
    readResultNeighbours: history.neighbourhood,
    showStatementResult: (explain, view = 'table') => {
      if (statementSent === undefined || statementView.kind === 'running') {
        return;
      }

      if (statementSent.explain !== explain) {
        if (paired === undefined) {
          if (explain && !statementAgain && statementView.kind === 'ready') {
            send({ ...statementSent, explain }, false, statementView);
          }

          return;
        }

        [statementView, paired] = [
          paired,
          statementView.kind === 'ready' ? statementView : undefined,
        ];
        statementSent = { ...statementSent, explain };
      }

      if (!explain && ui.resultView !== view) {
        ui = { ...ui, resultView: view };
        remember();
      }

      emit();
    },
    setStatementRows: (rows) => {
      if (
        (statementLimit !== undefined && rows > statementLimit) ||
        rows === pageRows() ||
        !STATEMENT_SIZES.some((size) => size === rows)
      ) {
        return;
      }

      press((held) => ({ ...held, statementRows: rows }));
      readAgain();
    },
    loadMoreRows: () => {
      const more = moreRowsOf(statementView, statementSent, statementLimit);
      if (more?.kind !== 'available' || statementAgain) {
        return;
      }

      press((held) => ({ ...held, statementRows: more.rows }));
      readAgain();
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
      if (what === 'actions') {
        if (actions.kind === 'ready' && actions.more === 'failed') {
          queueActionPage(actions);
        } else if (
          !actionsLane.busy() &&
          (actions.kind === 'failed' || (actions.kind === 'ready' && actions.refresh === 'failed'))
        ) {
          refreshActions();
        }

        return;
      }

      if (what === 'graph' && showsNow(accessOf(setupFor()))) {
        if (withheld) {
          unbound ||= followed.graph !== undefined;
        } else if (followed.graph !== undefined) {
          graphRefresh?.().catch(() => undefined);
        }

        // The person asks: the address is given its authority anew.
        forgetAuthorities();
        resolvedAgain = false;
      }

      retries[what] += 1;
      sync();
      emit();
    },
    connect: async () => start('connect'),
    turnOn: async () => {
      if (request.connection === '' || turningOn.busy || !recorded.getSnapshot().on) {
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
