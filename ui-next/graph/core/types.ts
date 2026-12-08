import type { RangePresetValue, TimeBand, TimeBucket, TimeSpan } from '@omniviewdev/kit';
import type {
  GraphHistoryChanges,
  GraphHistoryChangesRequest,
  GraphHistoryCoverage,
  GraphHistoryCoverageRequest,
  GraphHistoryCoverageResult,
  GraphHistoryFindRequest,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphHistoryMatches,
  GraphHistoryNeighbourhood,
  GraphHistoryNeighbourhoodRequest,
  GraphHistoryNodeState,
  GraphHistoryRecording,
  GraphHistoryRequest,
  GraphHistoryVersions,
  ResourceAddress,
} from '@omniviewdev/runtime/models';
import type { Details } from './inspector';
import type { Cancellable } from './lane';
import type { Problem } from './problem';
import type { ZoneMode } from './time';

// The vocabulary of the Graph page's model: what it asks of the host (ports), and what it tells the view (the snapshot). Everything here is plain data or a function; the model that makes the snapshots is `model.ts`.

// ---- What the model asks of the host ----

/** The reads of the graph history, as the runtime's `GraphHistoryClient` offers them: each answers a promise that can be cancelled. */
export type HistoryPort = {
  readonly info: (request: GraphHistoryInfoRequest) => Cancellable<GraphHistoryInfo>;
  readonly neighbourhood: (request: GraphHistoryNeighbourhoodRequest) => Cancellable<GraphHistoryNeighbourhood>;
  readonly changes: (request: GraphHistoryChangesRequest) => Cancellable<GraphHistoryChanges>;
  readonly coverage: (request: GraphHistoryCoverageRequest) => Cancellable<GraphHistoryCoverageResult>;
  readonly history: (request: GraphHistoryRequest) => Cancellable<GraphHistoryVersions>;
  /** The resources of one kind whose names begin with a prefix, as of a time (now when none is given), a page at a time. */
  readonly find: (request: GraphHistoryFindRequest) => Cancellable<GraphHistoryMatches>;
};

/** A resource a find matched: its address, the host's key for it (what the window's visual store is keyed by) and how it stands now compared with the time that was read: `live` when it still exists. */
export type Found = { readonly address: ResourceAddress; readonly addressKey: string; readonly state: GraphHistoryNodeState };

/** What the page asks of a connection's plugin besides the history: the names of its kinds, from its catalog, by the type token the history names them with. */
export type KindsPort = (plugin: string, connection: string) => Cancellable<ReadonlyMap<string, string>>;

/** Timers the model runs on, so that a test chooses when they fire. Each answers the function that cancels it. */
export type Timers = {
  readonly every: (ms: number, run: () => void) => () => void;
  readonly after: (ms: number, run: () => void) => () => void;
};

// ---- What the model tells the view ----

/** One connection of the window, as the page offers it. */
export type Choice = { readonly plugin: string; readonly key: string; readonly name: string; readonly connected: boolean; readonly recorded: boolean };

/** What the page knows of the window's connections: the ones it can offer, and the one it is about. */
export type ConnectionsView =
  | { readonly kind: 'loading' }
  | { readonly kind: 'failed' }
  | { readonly kind: 'ready'; readonly choices: readonly Choice[]; readonly current: Choice | undefined; readonly recordedCount: number };

/** Whether the history can be read for the connection, and why not when it cannot. */
export type Access =
  | { readonly kind: 'loading' }
  /** No connection is named, and the window has several that record and are connected. */
  | { readonly kind: 'choose' }
  /** No connection is named and none can be: either nothing records history, or what does is not connected. */
  | { readonly kind: 'none'; readonly why: 'nothing-recorded' | 'none-connected' | 'unreadable' }
  | { readonly kind: 'failed'; readonly problem: Problem }
  /** Recording is off for the connection: the person has not turned it on. */
  | { readonly kind: 'off' }
  /** The history cannot be used: its file, or this build. */
  | { readonly kind: 'unavailable'; readonly reason: 'file' | 'notInBuild' }
  | { readonly kind: 'not-connected' }
  /** Recording is on, and the host has not named the connection's environment yet: nothing can be read. */
  | { readonly kind: 'starting' }
  /** Recording is on, the host has not named the connection's environment, and every kind it planned is one it will not record: no environment will ever be named, and nothing will be recorded until that changes. The kinds are listed with the reason. */
  | { readonly kind: 'unrecordable'; readonly recording: GraphHistoryRecording }
  | { readonly kind: 'ready'; readonly recording: GraphHistoryRecording; readonly historyStart: string; readonly depth: number };

/** What was read of the neighbourhood, and when. */
export type GraphData = {
  readonly read: GraphHistoryNeighbourhood;
  /** The instant it was read as of, or `undefined` for now. */
  readonly at: string | undefined;
  /** How long the host took, in milliseconds. */
  readonly readMs: number;
  /** When it was read: an instant. */
  readonly readAt: string;
};

export type GraphView =
  /** Nothing is asked: no resource is chosen, or the history cannot be read. */
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  /** `refreshing`: it is being read again (following live), and what is drawn is the last read. `stale`: the last re-read failed, and what is drawn is the read before it. */
  | { readonly kind: 'ready'; readonly data: GraphData; readonly refreshing: boolean; readonly stale: Problem | undefined }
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
  | { readonly kind: 'reading' }
  | { readonly kind: 'failed'; readonly problem: Problem }
  /** It has more, and the list holds as many matches as it lists at most: the person narrows the name. */
  | { readonly kind: 'limit' };

/** What the finder has read: the matches of the pages so far, in the order the history gives them (by scope, then name), what the last page said of how far to trust them, and whether the bound on its work ended it (`scanCut`: it may hold fewer matches than there are, or none). */
export type FinderResults =
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  | { readonly kind: 'ready'; readonly found: readonly Found[]; readonly more: FinderMore; readonly coverage: GraphHistoryCoverage; readonly scanCut: boolean }
  | { readonly kind: 'failed'; readonly problem: Problem };

export type FinderView = {
  /** The types the history records and the finder can look through. */
  readonly types: readonly FinderType[];
  readonly type: string | undefined;
  readonly text: string;
  readonly results: FinderResults;
};

/** What the person chose that is the page's and not the route's: it lives in the tab's memory. */
export type UiState = {
  readonly view: 'graph' | 'list';
  readonly hiddenKinds: readonly string[];
  readonly hiddenRelationships: readonly string[];
  readonly showRemoved: boolean;
  readonly axisHidden: boolean;
  readonly zone: ZoneMode;
  readonly preset: RangePresetValue;
  readonly finderType: string | undefined;
};

export type InspectorView = { readonly selection: Selection; readonly details: Details | undefined };
