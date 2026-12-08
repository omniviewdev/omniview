import { Call, type CancellablePromise } from '@wailsio/runtime';
import type {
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
  GraphHistoryVersions,
} from './graph-history';

// The graph history of the host: what a connection's resources and relationships were, and when they changed. Every call
// is admitted by the host as a read of the caller's own connections, and every resource it returns is admitted again.
// A failure is the host's own error, read with `parseAppError`; `UNAVAILABLE` says the history is not in this build or
// cannot be opened, and `Info` says which before any read is asked.

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphHistoryService';

/** Whether the history can be served, for a connection or as a whole. Ask before any read. */
export function Info(request: GraphHistoryInfoRequest): CancellablePromise<GraphHistoryInfo> {
  return Call.ByName(`${service}.Info`, request);
}
/** The versions of one resource, newest first. */
export function History(request: GraphHistoryRequest): CancellablePromise<GraphHistoryVersions> {
  return Call.ByName(`${service}.History`, request);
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
/** Gives the space of deleted history back to the disk. It holds recording off for as long as it takes and needs up to twice the size of the history free, so it is called only when a person asks. */
export function Compact(): CancellablePromise<void> {
  return Call.ByName(`${service}.Compact`);
}
