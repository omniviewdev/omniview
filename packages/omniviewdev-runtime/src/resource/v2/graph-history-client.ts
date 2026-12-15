import { Call, type CancellablePromise } from '@wailsio/runtime';
import type {
  GraphActionRunsResult,
  GraphHistoryCatalog,
  GraphHistoryCatalogRequest,
  GraphHistoryChanges,
  GraphHistoryChangesRequest,
  GraphHistoryCoverageRequest,
  GraphHistoryCoverageResult,
  GraphHistoryFindRequest,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphHistoryMatches,
  GraphHistoryNeighbourhood,
  GraphHistoryNeighbourhoodRequest,
  GraphHistoryRequest,
  GraphHistoryStatementRequest,
  GraphHistoryStatementResult,
  GraphHistorySubscribeRequest,
  GraphHistoryVersions,
} from './graph-history';

// The graph history of the host: what a connection's resources and relationships were, and when they changed. Every call
// is admitted by the host as a read of the caller's own connections, and every resource it returns is admitted again.
// A failure is the host's own error, read with `parseAppError`; `UNAVAILABLE` says the history is not in this build or
// cannot be opened, and `Info` says which before any read is asked. What a person does to the history (clearing it, removing
// older details, compacting it) is `GraphHistoryAdminClient`'s.

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphHistoryService';

/** Whether the history can be served, for a connection or as a whole. Ask before any read. */
export function Info(request: GraphHistoryInfoRequest): CancellablePromise<GraphHistoryInfo> {
  return Call.ByName(`${service}.Info`, request);
}
/** The versions of one resource, newest first. */
export function History(request: GraphHistoryRequest): CancellablePromise<GraphHistoryVersions> {
  return Call.ByName(`${service}.History`, request);
}
/** Terminal action runs linked to one exact resource incarnation, newest first. */
export function actionRuns(request: GraphHistoryRequest): CancellablePromise<GraphActionRunsResult> {
  return Call.ByName(`${service}.ActionRuns`, request);
}
/** The resources around one resource at an instant. */
export function Neighbourhood(request: GraphHistoryNeighbourhoodRequest): CancellablePromise<GraphHistoryNeighbourhood> {
  return Call.ByName(`${service}.Neighbourhood`, request);
}
/** The resources of one type whose names begin with a prefix, as of an instant, a page at a time. Cancel the call to stop the read. */
export function Find(request: GraphHistoryFindRequest): CancellablePromise<GraphHistoryMatches> {
  return Call.ByName(`${service}.Find`, request);
}
/** What changed in a window, for a connection. */
export function Changes(request: GraphHistoryChangesRequest): CancellablePromise<GraphHistoryChanges> {
  return Call.ByName(`${service}.Changes`, request);
}
/** Since when, and when not, the populations of a connection were observed. */
export function Coverage(request: GraphHistoryCoverageRequest): CancellablePromise<GraphHistoryCoverageResult> {
  return Call.ByName(`${service}.Coverage`, request);
}
/** One read-only statement over what the caller may read. */
export function Statement(request: GraphHistoryStatementRequest): CancellablePromise<GraphHistoryStatementResult> {
  return Call.ByName(`${service}.Statement`, request);
}
/** The types, relationships and label keys the history of a connection holds. */
export function Catalog(request: GraphHistoryCatalogRequest): CancellablePromise<GraphHistoryCatalog> {
  return Call.ByName(`${service}.Catalog`, request);
}
/** Asks to be told, through the host's `resource/graph-history/changed` event, when something a window that shows the history of a connection reads again changed. Answers the identifier to give to `Unsubscribe`. Nothing is recorded differently for it. Most callers use `graphHistoryChanges`, which shares one interest and one listener among the pages of a window. */
export function Subscribe(request: GraphHistorySubscribeRequest): CancellablePromise<string> {
  return Call.ByName(`${service}.Subscribe`, request);
}
/** Lets go of an interest the window took. An identifier that is none, or another window's, is no error and has no effect. */
export function Unsubscribe(id: string): CancellablePromise<void> {
  return Call.ByName(`${service}.Unsubscribe`, id);
}
