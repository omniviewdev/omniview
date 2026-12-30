import type { ResourceReference } from '../resource/v2/domain';
import type {
  GraphActionRun,
  GraphActionRunsResult,
  GraphCatalogRequest,
  GraphCatalogResult,
  GraphChanges,
  GraphChangesRequest,
  GraphCoverageRequest,
  GraphCoverageResult,
  GraphDependents,
  GraphDependentsRequest,
  GraphDiffRequest,
  GraphExplainRequest,
  GraphExplanation,
  GraphFindRequest,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphHistoryInstant,
  GraphHistoryRequest,
  GraphHistoryResult,
  GraphLinked,
  GraphLinkedRequest,
  GraphMatches,
  GraphNeighbourhood,
  GraphNeighbourhoodRequest,
  GraphPath,
  GraphPathRequest,
  GraphTarget,
} from '../resource/v2/graph-history';

// What a plugin's pages read the graph of their own connections through (`ContextV1.graph`): the host's typed reads of the graph hub, each made once. A request names the connection, and the resource where it is about one, as the hub's own reads do
// (`GraphTarget`), and its `pluginID` is the plugin of the page: the host refuses any other. No link between connections is followed, and what only the person's own window is told is left out. The handle reads and never writes, and has no statement of
// the history's language.
//
// A read is a snapshot. To follow what changes, bind it: `useBinding({ source: 'graph', read: 'history' | 'changes' | 'info', request })` is followed by the host and delivered when it changes, and a page reads again what it shows when its binding moves.

/** How a read is ended: abort the signal and the read is cancelled, its promise rejects as a cancellation (`isCancelledError`) and the host stops the work. */
/**
 * What a page is told of the history of a connection: whether it can be read and why not, since when, how many steps around a resource a view shows to begin with, and what is recorded. The host tells a page no other field, through `ctx.graph` or a
 * binding.
 */
export type GraphPageInfo = Pick<
  GraphHistoryInfo,
  'available' | 'reason' | 'historyStart' | 'neighbourhoodDepth' | 'recording'
>;

/** A target of the graph that names one resource. */
export type GraphResourceTarget = GraphTarget & { readonly reference: ResourceReference };

/** What a page asks of the changes: those around one resource. The changes of whole connections are not a page's. */
export type GraphPageChangesRequest = Omit<GraphChangesRequest, 'target' | 'connections'> & {
  readonly target: GraphResourceTarget;
};

/** What a page asks of the runs of actions: those that touched one resource. */
export type GraphPageActionRunsRequest = Omit<GraphHistoryRequest, 'target'> & {
  readonly target: GraphResourceTarget;
};

/**
 * A run as a page is told it: with the title of its action where the window knows it, or with `removed` where the action is proven to be offered no longer. A run with neither says nothing of its action: show `actionID`.
 */
export type GraphPageActionRun = GraphActionRun & {
  readonly title?: string;
  readonly removed?: true;
};

/** A page of the runs of one resource, as a page is told it. */
export type GraphPageActionRunsResult = Omit<GraphActionRunsResult, 'runs'> & {
  readonly runs: GraphPageActionRun[];
};

/** The resource that the handle of a linked row names, in place of a target: the host opens it for the plugin the row was given to, and answers a handle that is not its own as a resource that is not found. */
export type GraphHandleTargetV1 = { readonly handle: string };

/** A request of the graph in which a target may be named by a handle. */
export type GraphByHandleV1<Request> = {
  readonly [Member in keyof Request]: NonNullable<Request[Member]> extends GraphTarget
    ? Request[Member] | GraphHandleTargetV1
    : Request[Member];
};

/**
 * The resource of the page a view is drawn on, which is another plugin's: the host gives it to the view as `anchor`, without saying which it is. `linked` reads from it what is linked to it of the
 * view's own plugin, and no other read is offered from it.
 */
export type GraphAnchorV1 = { readonly anchor: 'page' };

/** What `linked` is asked: of a resource, of the resource a handle names, or of the page's resource. */
export type GraphLinkedByHandleV1 = {
  readonly [Member in keyof GraphLinkedRequest]: Member extends 'target'
    ? GraphByHandleV1<GraphLinkedRequest>[Member] | GraphAnchorV1
    : GraphByHandleV1<GraphLinkedRequest>[Member];
};

/** The window's `AbortSignal`, where the code is compiled with the DOM: a contributor's features are compiled without it, and name these types too. */
export type Signal = typeof globalThis extends {
  readonly AbortSignal: { readonly prototype: infer S };
}
  ? S
  : never;

export type GraphReadOptionsV1 = { readonly signal?: Signal | undefined };

/** What `show` is asked: the resource, and the instant to show it as of (now when left out). */
export type GraphShowRequestV1 = {
  readonly target: GraphTarget;
  readonly at?: GraphHistoryInstant | undefined;
};

/** What showing a resource in the window's Graph page came to: done, or why not, in a sentence a person reads. */
export type GraphShowResultV1 =
  | { readonly ok: true }
  | { readonly ok: false; readonly reason: string };

/**
 * The reads of the graph for a plugin's pages (`ContextV1.graph`). Every page has it: the hub answers every connection, from the history where the connection is recorded and as it is now where it is not, and says what was not recorded. A read rejects
 * with the host's own error (read it with `parseAppError`; `UNAVAILABLE` says the history cannot be served now, `NOT_FOUND` that nothing is recorded for the request) and with a cancellation when its signal is aborted. The answers carry their coverage
 * and truncation, and are never to be drawn as complete when they say they are not.
 */
export type GraphHostV1 = {
  /** Whether the history can serve a connection, and what the host records of it. */
  readonly info: (
    request: GraphByHandleV1<GraphHistoryInfoRequest>,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphPageInfo>;
  /** The resources around one resource, and the relationships between them, as of an instant. */
  readonly neighbourhood: (
    request: GraphByHandleV1<GraphNeighbourhoodRequest>,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphNeighbourhood>;
  /**
   * The resources one declared relationship away from each of up to 50 resources of one connection. A page is told no link that keys make, whatever `links` says, except from the page's resource
   * ([GraphAnchorV1]), where it is told the plugin's own resources that keys link to it, and nothing else.
   */
  readonly linked: (
    request: GraphLinkedByHandleV1,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphLinked>;
  /** The versions of one resource, newest first. */
  readonly history: (
    request: GraphByHandleV1<GraphHistoryRequest>,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphHistoryResult>;
  /** What changed among one resource and its neighbours in a window, a page at a time. No runs. */
  readonly changes: (
    request: GraphByHandleV1<GraphPageChangesRequest>,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphChanges>;
  /** The resources of a connection whose names begin with a prefix, or that carry labels, hold a key or have a name. */
  readonly find: (request: GraphFindRequest, options?: GraphReadOptionsV1) => Promise<GraphMatches>;
  /** The shortest chain of relationships between two resources of one connection. */
  readonly path: (
    request: GraphByHandleV1<GraphPathRequest>,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphPath>;
  /** What differs around a resource between two instants. No runs. */
  readonly diff: (
    request: GraphByHandleV1<GraphDiffRequest>,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphChanges>;
  /** Whether two resources of one connection are related, how, and why not when they are not. */
  readonly explain: (
    request: GraphByHandleV1<GraphExplainRequest>,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphExplanation>;
  /** How many resources depend on one resource, in all and by type. */
  readonly dependents: (
    request: GraphByHandleV1<GraphDependentsRequest>,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphDependents>;
  /** Since when, and when not, populations of a connection were observed. */
  readonly coverage: (
    request: GraphCoverageRequest,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphCoverageResult>;
  /** The types, relationships and label keys the history of a connection holds. */
  readonly catalog: (
    request: GraphByHandleV1<GraphCatalogRequest>,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphCatalogResult>;
  /** The completed action runs of one resource's incarnation, newest first, without the session or the parameters of a run. */
  readonly actionRuns: (
    request: GraphByHandleV1<GraphPageActionRunsRequest>,
    options?: GraphReadOptionsV1,
  ) => Promise<GraphPageActionRunsResult>;
  /** Opens the window's Graph page on a resource, in a new tab. For a person's action (a press, a menu item), not for an effect. It never throws: a window that cannot open the page answers why not. */
  readonly show: (request: GraphShowRequestV1) => GraphShowResultV1;
};
