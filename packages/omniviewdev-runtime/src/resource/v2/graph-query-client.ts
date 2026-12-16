import { Call, type CancellablePromise } from '@wailsio/runtime';
import type {
  GraphActionRunsResult,
  GraphCatalogResult,
  GraphCatalogRequest,
  GraphActionRunsRequest,
  GraphChanges,
  GraphChangesReadRequest,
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
  GraphLinked,
  GraphLinkedRequest,
  GraphMatches,
  GraphNeighbourhood,
  GraphNeighbourhoodRequest,
  GraphPath,
  GraphPathRequest,
  GraphHistoryRequest,
  GraphStatementRequest,
  GraphStatementResult,
  GraphHistoryResult,
  GraphWatch,
  GraphWatchDelta,
  GraphWatchRequest,
} from './graph-history';

// The graph history of the host: what a connection's resources and relationships were, and when they changed. Every call
// is admitted by the host as a read of the caller's own connections, and every resource it returns is admitted again.
// A failure is the host's own error, read with `parseAppError`; `UNAVAILABLE` says the history is not in this build or
// cannot be opened, and `Info` says which before any read is asked. What a person does to the history (clearing it, removing
// older details, compacting it) is `GraphHistoryAdminClient`'s.

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphQueryService';

/** Whether the history can be served, for a connection or as a whole. Ask before any read. */
export function Info(request: GraphHistoryInfoRequest): CancellablePromise<GraphHistoryInfo> {
  return Call.ByName(`${service}.Info`, request);
}
/** The versions of one resource, newest first. */
export function History(request: GraphHistoryRequest): CancellablePromise<GraphHistoryResult> {
  return Call.ByName(`${service}.History`, request);
}
/** Terminal action runs linked to one exact resource incarnation, newest first, or those that touched resources of the populations of a connection, oldest first. */
export function actionRuns(request: GraphActionRunsRequest): CancellablePromise<GraphActionRunsResult> {
  return Call.ByName(`${service}.ActionRuns`, request);
}
/** The resources around one resource at an instant. */
export function Neighbourhood(request: GraphNeighbourhoodRequest): CancellablePromise<GraphNeighbourhood> {
  return Call.ByName(`${service}.Neighbourhood`, request);
}
/**
 * The resources linked to each of up to 50 resources of one connection, one relationship away, in one read: the list of a column or the rows of an extension. A request that names one resource as its target and no roots reads that resource.
 * Each root is answered alone: one the caller may not read, or that was never recorded, is answered as not found.
 */
export function Linked(request: GraphLinkedRequest): CancellablePromise<GraphLinked> {
  return Call.ByName(`${service}.Linked`, request);
}
/** How many resources depend on one resource, in all and by type, through the relationships of the host's table of dependents: a count, never a list. */
export function Dependents(request: GraphDependentsRequest): CancellablePromise<GraphDependents> {
  return Call.ByName(`${service}.Dependents`, request);
}
/**
 * The resources of one type whose names begin with a prefix, or that carry labels, hold a key or have a name, as of an instant, a page at a time. A request that names labels, a key or a name needs no type and reads every type the caller may read.
 * Cancel the call to stop the read.
 */
export function Find(request: GraphFindRequest): CancellablePromise<GraphMatches> {
  return Call.ByName(`${service}.Find`, request);
}
/** The shortest chain of relationships between two resources of one connection, as of an instant. */
export function Path(request: GraphPathRequest): CancellablePromise<GraphPath> {
  return Call.ByName(`${service}.Path`, request);
}
/** Whether two resources of one connection are related, how, and why not when they are not. */
export function Explain(request: GraphExplainRequest): CancellablePromise<GraphExplanation> {
  return Call.ByName(`${service}.Explain`, request);
}
/** What differs between the state of one resource and its neighbours at one instant and their state at a later one: the net of the changes between them. */
export function Diff(request: GraphDiffRequest): CancellablePromise<GraphChanges> {
  return Call.ByName(`${service}.Diff`, request);
}
/** What changed in a window, among one resource and its neighbours or in the populations of some connections, optionally with action runs. */
export function Changes(request: GraphChangesReadRequest): CancellablePromise<GraphChanges> {
  return Call.ByName(`${service}.Changes`, request);
}
/** Since when, and when not, the populations of a connection were observed. */
export function Coverage(request: GraphCoverageRequest): CancellablePromise<GraphCoverageResult> {
  return Call.ByName(`${service}.Coverage`, request);
}
/** One read-only statement over what the caller may read. */
export function Statement(request: GraphStatementRequest): CancellablePromise<GraphStatementResult> {
  return Call.ByName(`${service}.Statement`, request);
}
/** The types, relationships and label keys the history of a connection holds. */
export function Catalog(request: GraphCatalogRequest): CancellablePromise<GraphCatalogResult> {
  return Call.ByName(`${service}.Catalog`, request);
}
/**
 * Asks to be told, through the host's `resource/graph-watch/changed` event, when something the window reads of what it names changed: the populations of some connections, or the neighbourhood of one resource, and, for the state part, when what the host
 * says of the recording and the record of a connection (or of every connection) changed. Answers the token of the watch and where it begins. The event carries nothing of what changed: read it with `WatchNext`. A window holds a bounded number of watches, and
 * the earliest of its other page loads' are let go to make room, each told by an event of its own. Most callers use `graphHistoryFollower`, which shares one watch and one listener among the pages of a window.
 */
export function Watch(request: GraphWatchRequest): CancellablePromise<GraphWatch> {
  return Call.ByName(`${service}.Watch`, request);
}
/**
 * What changed in what a watch follows after a cursor, in the reach of the window at the moment of the call: at most one page, and the cursor to read from next. An empty cursor reads from where the watch was taken. It never waits: read when the
 * host's event says that the watch has something. A token that names no watch, and one that another window holds, are refused alike.
 */
export function WatchNext(token: string, cursor: string): CancellablePromise<GraphWatchDelta> {
  return Call.ByName(`${service}.WatchNext`, token, cursor);
}
/** Lets go of a watch. A token that is none, or another window's, is no error and has no effect. */
export function Unwatch(token: string): CancellablePromise<void> {
  return Call.ByName(`${service}.Unwatch`, token);
}
