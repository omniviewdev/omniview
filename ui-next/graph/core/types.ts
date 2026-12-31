import type {
  CodeEditorMarker,
  RangePresetValue,
  TimeBand,
  TimeBucket,
  TimeSpan,
} from '@omniviewdev/kit';
import type {
  GraphActionRun,
  GraphActionRunsResult,
  GraphCatalogResult,
  GraphCatalogRequest,
  GraphChanges,
  GraphChangesRequest,
  GraphCoverage,
  GraphCoverageRequest,
  GraphCoverageResult,
  GraphDiagnostic,
  GraphExplainRequest,
  GraphExplanation,
  GraphFindRequest,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphLinkMode,
  GraphMatches,
  GraphNeighbourhood,
  GraphNeighbourhoodRequest,
  GraphHistoryNodeState,
  GraphHistoryRecording,
  GraphActionRunsRequest,
  GraphHistoryRequest,
  GraphStatementRequest,
  GraphStatementResult,
  GraphHistoryTypeState,
  GraphVersion,
  GraphHistoryResult,
  ResourceAddress,
} from '@omniviewdev/runtime/models';
import type {
  GraphBinding,
  RecordedWhen,
  VersionDetail,
  VersionRows,
} from '@omniviewdev/runtime/api';
import type { DataState, GraphLens } from '@omniviewdev/runtime/ui/v2';
import type { Carrier } from './carriers';
import type { ChangeRows, CompareData } from './compare';
import type { Details, Gone } from './inspector';
import type { Join } from './joins';
import type { Cancellable } from './lane';
import type { Drafts, Parameter } from './parameters';
import type { Problem } from './problem';
import type { Sent, StatementAnswer, StatementView } from './statement';
import type { ZoneMode } from './time';

// The vocabulary of the Graph page's model: what it asks of the host (ports), and what it tells the view (the snapshot). Everything here is plain data or a function; the model that makes the snapshots is `model.ts`.

// ---- What the model asks of the host ----

/** The reads of the graph history, as the runtime's `GraphQueryClient` offers them: each answers a promise that can be cancelled. */
export type HistoryPort = {
  readonly info: (request: GraphHistoryInfoRequest) => Cancellable<GraphHistoryInfo>;
  readonly neighbourhood: (request: GraphNeighbourhoodRequest) => Cancellable<GraphNeighbourhood>;
  readonly changes: (request: GraphChangesRequest) => Cancellable<GraphChanges>;
  readonly coverage: (request: GraphCoverageRequest) => Cancellable<GraphCoverageResult>;
  readonly history: (request: GraphHistoryRequest) => Cancellable<GraphHistoryResult>;
  /** The terminal action runs for one recorded resource incarnation. */
  readonly actionRuns: (request: GraphActionRunsRequest) => Cancellable<GraphActionRunsResult>;
  /** The resources of one kind whose names begin with a prefix, as of a time (now when none is given), a page at a time. */
  readonly find: (request: GraphFindRequest) => Cancellable<GraphMatches>;
  /** One read-only statement, run over what the connection records. */
  readonly statement: (request: GraphStatementRequest) => Cancellable<GraphStatementResult>;
  /** What the history of the connection holds: its kinds, relationships and label keys, with how many of each. */
  readonly catalog: (request: GraphCatalogRequest) => Cancellable<GraphCatalogResult>;
  /** Whether two resources of the connection are related, and by what: asked of the two ends of a relationship by a card that says why they are linked. The resources it names carry the authority that the read of the picture gave them, so no other is resolved for them. */
  readonly explain?: (request: GraphExplainRequest) => Cancellable<GraphExplanation>;
};

/**
 * A resource a find matched: its address, the host's key for it (what the window's visual store is keyed by) and how it stands now compared with the time that was read: `live` when it still exists. `removed`: it did not exist at the time that
 * was read and had existed before (a find that asked for the removed resources): when its last state ended, as far as the history knows (`after`: the start of the gap it ended in, when the host noticed it only after a gap).
 */
export type Found = {
  readonly address: ResourceAddress;
  /** What a person calls it, where its plugin says so (`NAME_FACT`). */
  readonly name?: string | undefined;
  readonly addressKey: string;
  readonly state: GraphHistoryNodeState;
  readonly removed: RecordedWhen | undefined;
};

/** What the page asks of a connection's plugin besides the history: the names of its kinds, from its catalog, by the type token the history names them with, and the provider that serves them (what the address of a resource names). */
export type Kinds = { readonly provider: string; readonly names: ReadonlyMap<string, string> };

export type KindsPort = (plugin: string, connection: string) => Cancellable<Kinds>;

/** The timer the model runs on, so that a test chooses when it fires: one-shot only, since nothing the page reads is read by the clock. It answers the function that cancels it. */
export type Timers = { readonly after: (ms: number, run: () => void) => () => void };

/** What the hub says of a connection, as the page follows it: the answer changes when the host connects it, records it, clears it or records another kind of it. */
export type InfoBinding = Extract<GraphBinding, { readonly read: 'info' }>;

/** The changes of what the page shows, as the host tells them: the first page of the changes, and then each delta of the host's watch, in order. */
export type FeedBinding = Extract<GraphBinding, { readonly read: 'changes' }>;

/** The graph that shows now: the host reads it for the binding, once for a change, and tells an answer that differs. */
export type NeighbourhoodBinding = Extract<GraphBinding, { readonly read: 'neighbourhood' }>;

/** The history of the one resource the inspector is on: a change of it alone is what reads its versions again. */
export type VersionsBinding = Extract<GraphBinding, { readonly read: 'history' }>;

/**
 * What the page asks the host to keep it told of while it is attached. The page binds each of them (`useGraphBinding`) and says what they answer (`GraphModel.hearInfo`, `hearFeed`, `hearGraph`, `hearDetails`): the model holds no watch, no follower and no timer of its own, and a page that is
 * not attached follows nothing.
 */
export type Follows = {
  readonly info: InfoBinding | undefined;
  readonly feed: FeedBinding | undefined;
  readonly graph: NeighbourhoodBinding | undefined;
  readonly details: VersionsBinding | undefined;
};

/** What a binding says: its answer, and the one state it is in. */
export type Heard<Answer> = { readonly data: Answer | undefined; readonly state: DataState };

// ---- What the model tells the view ----

/** One connection of the window, as the page offers it. */
export type Choice = {
  readonly plugin: string;
  readonly key: string;
  readonly name: string;
  readonly connected: boolean;
  /** A start of the connection is running, here or in another window. */
  readonly connecting: boolean;
  /** It is disconnected, and nobody disconnected it: a page opened on it starts it. */
  readonly stopped: boolean;
  /** The last start failed: the host's one line for it, empty when it gave none. Absent when the connection did not fail. */
  readonly failure: string | undefined;
  readonly recorded: boolean;
};

/** What the page knows of the window's connections: the ones it can offer, and the one it is about. */
export type ConnectionsView =
  | { readonly kind: 'loading' }
  | { readonly kind: 'failed' }
  | {
      readonly kind: 'ready';
      readonly choices: readonly Choice[];
      readonly current: Choice | undefined;
      readonly nothingRecorded: boolean;
    };

/** Whether the history can be read for the connection, and why not when it cannot. */
export type Access =
  | { readonly kind: 'loading' }
  /** No connection is named, and the window has several that record and are connected. */
  | { readonly kind: 'choose' }
  /** No connection is named and none can be: either nothing records history, or what does is not connected. */
  | { readonly kind: 'none'; readonly why: 'nothing-recorded' | 'none-connected' | 'unreadable' }
  | { readonly kind: 'failed'; readonly problem: Problem }
  /** Recording is off for the connection (the person has not turned it on), or for the whole history (`whole`: its own switch in Settings is off, and only that switch turns it on). */
  | { readonly kind: 'off'; readonly whole: boolean }
  /** The history cannot be used: its file, or this build. */
  | { readonly kind: 'unavailable'; readonly reason: 'file' | 'notInBuild' }
  | { readonly kind: 'not-connected' }
  /** Recording is on, and the host has not named the connection's environment yet: nothing can be read. `recording` says what it means to record and what it records, which the screen counts. */
  | { readonly kind: 'starting'; readonly recording: GraphHistoryRecording }
  /** Recording is on, and a person chose to clear the history the connection records into: it is closed to every read until the host has finished, which is not what "starting" says. */
  | { readonly kind: 'clearing' }
  /** Recording is on, and the host follows no kind with this connection: each kind it planned is one it will not record, or one the connection's own access does not let it read. Nothing is recorded with the connection, and what other connections to the same system recorded is not read with it, so nothing will be shown until that changes. The kinds are listed with their state. */
  | { readonly kind: 'unrecordable'; readonly recording: GraphHistoryRecording }
  | {
      readonly kind: 'ready';
      readonly recording: GraphHistoryRecording;
      readonly historyStart: string;
      readonly depth: number;
    };

/** What was read of the neighbourhood, and when. */
export type GraphData = {
  readonly read: GraphNeighbourhood;
  /** This answer includes a current status projection. Never infer it from facts on a retained or historical read. */
  readonly liveStatus?: boolean;
  /** The instant it was read as of, or `undefined` for now. */
  readonly at: string | undefined;
  /** How long the host took, in milliseconds. */
  readonly readMs: number;
  /** When it was read: an instant. */
  readonly readAt: string;
  /** The instant the host says the answer is complete up to, or empty when it says none: what a graph that follows now is as of. */
  readonly settled: string;
};

export type GraphView =
  /** Nothing is asked: no resource is chosen, or the history cannot be read. */
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  /** `stale`: the last read again failed, and what is drawn is the read before it. A read again that is in flight draws nothing of itself: what is drawn is the last read until the next comes. */
  | { readonly kind: 'ready'; readonly data: GraphData; readonly stale: Problem | undefined }
  | { readonly kind: 'failed'; readonly problem: Problem }
  /** The host has no history of this resource, or none at this time. */
  | { readonly kind: 'absent'; readonly problem: Problem };

/** The axis's data: the range it shows, and what was read for it. Each of coverage and changes is its own read and has its own state. */
export type AxisView = {
  readonly range: TimeSpan;
  readonly bucketMinutes: number;
  /** `undefined`: coverage is not known (not read yet, or could not be read), and the strip says so. */
  readonly bands: readonly TimeBand[] | undefined;
  readonly coverage: 'idle' | 'loading' | 'ready' | 'failed' | 'too-many-gaps';
  /** Populations were left out of the coverage read: the units in view are more than one read names. */
  readonly unitsCut: boolean;
  readonly density: readonly TimeBucket[] | undefined;
  readonly changes: 'idle' | 'loading' | 'ready' | 'failed';
  /** More changes exist in the range than the read looked through: the bars and the steps cover the earlier part. */
  readonly changesCut: boolean;
  /** The read of the changes named the bound on its work (`scan`): a change that carries no gap mark may still have been found after a gap, so the bars may place some changes later than they happened. */
  readonly changesScanCut: boolean;
  readonly changeTimes: readonly bigint[];
  /** The presets that show something the others do not, by the age of the history. */
  readonly presets: readonly RangePresetValue[];
  /** The preset in force: the person's choice where it is offered, else all of the history. */
  readonly preset: RangePresetValue;
};

export type Selection = { readonly kind: 'node' | 'edge'; readonly id: string } | undefined;

export type FinderType = { readonly id: string; readonly label: string; readonly partial: boolean };

/** What is left of the list the finder reads a page at a time. */
export type FinderMore =
  /** The history has no more matches. */
  | { readonly kind: 'end' }
  /** It has more, and the next page can be asked for. */
  | { readonly kind: 'available' }
  /** It has more, the last page was cut by the bound on the history's work and held few matches or none, and the finder asks for the next page by itself: it has read `pages` pages for this search so far. */
  | { readonly kind: 'looking'; readonly pages: number }
  | { readonly kind: 'reading' }
  | { readonly kind: 'failed'; readonly problem: Problem }
  /** It has more, and the list holds as many matches as it lists at most: the person narrows the name. */
  | { readonly kind: 'limit' };

/**
 * What the finder has read: the matches of the pages so far, in the order the history gives them (by scope, then name), what the last page said of how far to trust them, whether the bound on its work ended it (`scanCut`: it may hold fewer matches than there
 * are, or none) and how many pages it has read since the person last asked for the search or for more of it (`pages`). `waiting`: the host is not reading the kind just now (`state` is what it says it does with it, which is not recording), so nothing is asked and
 * nothing failed: the finder asks when the host says it records the kind.
 */
export type FinderResults =
  | { readonly kind: 'idle' }
  | { readonly kind: 'waiting'; readonly state: GraphHistoryTypeState }
  | { readonly kind: 'loading' }
  | {
      readonly kind: 'ready';
      readonly found: readonly Found[];
      readonly more: FinderMore;
      readonly coverage: GraphCoverage;
      readonly scanCut: boolean;
      readonly pages: number;
    }
  | { readonly kind: 'failed'; readonly problem: Problem };

export type FinderView = {
  /** The types the history records and the finder can look through. */
  readonly types: readonly FinderType[];
  readonly type: string | undefined;
  readonly text: string;
  readonly results: FinderResults;
};

/** What is known of when the resource the graph is centred on was removed, when the graph says it no longer exists: read apart from the graph, which says only that it is gone. `ready` with no `gone`: the history holds no end for it (its name holds another object now). */
export type GoneView =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  | { readonly kind: 'ready'; readonly gone: Gone | undefined }
  | { readonly kind: 'failed' };

/** What is left of the versions of a resource, which are read a page at a time. */
export type VersionsMore =
  /** The history has no older version. */
  | { readonly kind: 'end' }
  /** It has older versions, and the next page can be asked for. */
  | { readonly kind: 'available' }
  | { readonly kind: 'reading' }
  | { readonly kind: 'failed'; readonly problem: Problem };

/** The versions of the resource the History view is about, newest first, the pages read so far. `scanCut`: a page named the bound on the history's work (`scan`), so a version with no gap mark may still have been found after a gap. */
export type VersionsView =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  | {
      readonly kind: 'ready';
      readonly versions: readonly GraphVersion[];
      readonly more: VersionsMore;
      readonly scanCut: boolean;
    }
  | { readonly kind: 'failed'; readonly problem: Problem }
  /** The host has no history of this resource. */
  | { readonly kind: 'absent'; readonly problem: Problem };

/** The stretches in which the kind of the resource was not observed, as the list of versions draws them. `cut`: the history lists at most so many gaps of a population, and more exist. */
export type GapsView =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  | { readonly kind: 'ready'; readonly spans: readonly TimeSpan[]; readonly cut: boolean }
  | { readonly kind: 'failed' };

/** The action runs of the selected incarnation, independently of the versions. `unavailable`: the selected version has no recorded incarnation. */
export type ActionsView =
  | { readonly kind: 'idle' | 'unavailable' | 'loading' | 'failed' }
  | {
      readonly kind: 'ready';
      readonly runs: readonly GraphActionRun[];
      readonly more: 'end' | 'available' | 'reading' | 'failed';
      /** Older pages are held until an explicit refresh or an invalidation of the read's scope. */
      readonly browsing: boolean;
      readonly refresh: 'idle' | 'reading' | 'failed';
    };

/** The versions, gaps and selected row of the History view, and the action runs of that row's incarnation. */
export type HistoryView = {
  readonly versions: VersionsView;
  readonly gaps: GapsView;
  /** The rows, once the versions are read. */
  readonly list: VersionRows | undefined;
  /** The row the details are of: the person's choice while it is in the list, else the version current at the instant the page shows, else the newest row. */
  readonly selectedId: string | undefined;
  readonly selected: VersionDetail | undefined;
  readonly actions: ActionsView;
};

/** The comparison of the graph at two times, once the route names two: the reads and what they make. */
export type CompareView =
  | { readonly kind: 'off' }
  | { readonly kind: 'loading' }
  | { readonly kind: 'ready'; readonly data: CompareData }
  | { readonly kind: 'failed'; readonly problem: Problem }
  /** The host has no history of the resource at one of the two times. */
  | { readonly kind: 'absent'; readonly problem: Problem };

/** The versions of the selected resource at the two times, for the comparison of them. */
export type CompareDetail =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  | {
      readonly kind: 'ready';
      readonly before: GraphVersion | undefined;
      readonly after: GraphVersion | undefined;
    }
  | { readonly kind: 'failed' };

/**
 * What the comparison is: the reads, the list of the changes they hold with the stretches of the window in which nothing was observed in line among them, the row that stands for what is selected, and the versions of what is selected at the two times.
 * `gaps`: not known (`undefined`) while what was observed in the window is not.
 */
export type CompareState = {
  readonly view: CompareView;
  readonly rows: ChangeRows | undefined;
  readonly gaps: readonly TimeSpan[] | undefined;
  readonly selectedRowId: string | undefined;
  readonly detail: CompareDetail;
};

/**
 * The person's choices of one drawing. Rings keep the structure choices, so that returning to Structure finds them, but use none of them. Without a `lens` a flow uses the types' own defaults. `groupBy`: an empty list means no frames and `undefined` leaves the frames to the lens or the types.
 * `direction` overrides the lens's; `undefined` leaves it to the lens.
 */
export type StructureProjection = {
  readonly layout: 'rings' | 'flow';
  readonly lens: GraphLens | undefined;
  readonly groupBy: GraphLens['groupBy'] | undefined;
  readonly direction: GraphLens['direction'] | undefined;
};

/** The graph of a statement has its own drawing and list, independent of the explorer's. */
export type QueryProjection = StructureProjection & { readonly display?: UiState['display'] };

/** The links the page can ask for, in the order the choice lists them. */
export const LINK_MODES: readonly GraphLinkMode[] = ['off', 'strong', 'all'];

/** What the person chose that is the page's and not the route's: it lives in the tab's memory. */
export type UiState = {
  /** How the graph is shown: drawn, or as the list that is its text alternative. */
  readonly display: 'graph' | 'list';
  /** Which of the links that keys make the page asks the hub to cross, for every read of the neighbourhood it draws: `strong`, the hub's own default (no mode is named), `off`, or `all`, which adds the weak ones. What is linked, and what the window may read of it, is the hub's. */
  readonly links: GraphLinkMode;
  readonly hiddenKinds: readonly string[];
  readonly hiddenRelationships: readonly string[];
  readonly showRemoved: boolean;
  /** The person's choice about the details pane, when they have made one: History's is apart, since its versions are read there. */
  readonly details: 'open' | 'closed' | undefined;
  readonly historyDetails: 'open' | 'closed' | undefined;
  readonly axisHidden: boolean;
  readonly zone: ZoneMode;
  readonly preset: RangePresetValue;
  readonly finderType: string | undefined;
  /** The time a statement reads as of: the time the page shows (`shown`; now when it shows now), or now (`live`). */
  readonly statementAt: 'shown' | 'live';
  /** How many rows a statement is asked for: the size of the page of its result, one of the steps of `STATEMENT_SIZES`. Load more climbs them, and the person chooses among them. */
  readonly statementRows: number;
  /** No preference until the person chooses a result view. A scalar answer never clears that choice. */
  readonly resultView: 'auto' | 'table' | 'graph';
};

/** What the Query view reads of the history besides the statement: what it holds, with how many of each. */
export type CatalogView =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  /** `stale`: it was read again and that failed, and what is listed is the list read before. */
  | {
      readonly kind: 'ready';
      readonly catalog: GraphCatalogResult;
      readonly stale: Problem | undefined;
    }
  | { readonly kind: 'failed'; readonly problem: Problem };

/** What the Query view is: the statement in the editor, what came of running it, and what the history holds. */
export type QueryState = {
  /** The text in the editor. */
  readonly text: string;
  /** The part of the text a run would send now: the selection, or the statement at the caret when the text holds more than one. None when it is all of the text; an empty range when the selection is space only, which runs nothing. */
  readonly part: { readonly start: number; readonly end: number } | undefined;
  /** Where the caret or the selection is in the text, as of the last time anything else changed: what an editor opened on this tab starts at. */
  readonly caret: { readonly start: number; readonly end: number };
  /** The statement tabs of the Graph tab, in order, each with the text it holds (the open one's is the text in the editor). The same list is answered until a tab opens, closes or its text changes. */
  readonly tabs: ReadonlyArray<{ readonly id: string; readonly text: string }>;
  /** The id of the tab that is open. */
  readonly activeTab: string;
  /** No tab can be opened: the Graph tab holds as many as it may. */
  readonly tabsFull: boolean;
  /** The statements that were run in the window, whichever Graph page ran them, the latest first: only what the person typed and sent, and none of what it read. */
  readonly recent: readonly string[];
  /** Names in the editor and their drafts, kept only in this tab. */
  readonly parameters: readonly Parameter[];
  readonly params: Drafts;
  /** Inputs of the last attempt, including one refused locally. Nothing before the first. */
  readonly sent: Sent | undefined;
  /** The last attempt's inputs have been run, not merely checked or explained. */
  readonly ran: boolean;
  /** The other answer to these inputs is held, including the table behind a failed explanation. */
  readonly paired: StatementAnswer | undefined;
  /** A new run or plan resets its sort; reading another page of it does not. */
  readonly resultId: number;
  readonly view: StatementView;
  /** The first fault in this draft, null after a clean check, absent before a check or refusal. */
  readonly checked: GraphDiagnostic | null | undefined;
  /** Where the refusal points in the text, while the text is the one that was refused: the first edit clears them. */
  readonly markers: readonly CodeEditorMarker[];
  /** The text or a parameter value differs from the last run. */
  readonly changed: boolean;
  /** The person's page size within the caller's budget. The answer shown was asked for the rows in `sent`. */
  readonly rows: number;
  /** The row limit the host last answered for this caller, unknown until the first budget arrives. */
  readonly rowLimit: number | undefined;
  /** The shown answer is being read again with another page size (Load more, or the size chosen): it stays where it is, with its scroll, until the new one comes. */
  readonly again: boolean;
  /** The time a run now reads as of; empty for now. */
  readonly at: string;
  readonly catalog: CatalogView;
  /** How the kinds are joined, which the examples are made from; none until the history says, and when it never does. */
  readonly joins: readonly Join[];
  /** Which kinds carry which label keys, which the example of a label is made from; none until the history says, and when it never does. */
  readonly carriers: readonly Carrier[];
  /** The provider of the connection's kinds, which the address of a resource of an answer names; empty while it is not known. */
  readonly provider: string;
};

export type InspectorView = {
  readonly selection: Selection;
  readonly details: Details | undefined;
};
