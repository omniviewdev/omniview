import { Call, type CancellablePromise } from '@wailsio/runtime';
import type {
  GraphActionRunsResult,
  GraphHistoryCatalog,
  GraphHistoryCatalogRequest,
  GraphHistoryChanges,
  GraphHistoryChangesRequest,
  GraphHistoryClearRequest,
  GraphHistoryCompactionCost,
  GraphHistoryConnectionClear,
  GraphHistoryConnectionOlderDetails,
  GraphHistoryCoverageRequest,
  GraphHistoryCoverageResult,
  GraphHistoryFindRequest,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphHistoryMatches,
  GraphHistoryNeighbourhood,
  GraphHistoryNeighbourhoodRequest,
  GraphHistoryOlderDetailsDecision,
  GraphHistoryRecordLoss,
  GraphHistoryRequest,
  GraphHistoryStatementRequest,
  GraphHistoryStatementResult,
  GraphHistorySubscribeRequest,
  GraphHistoryTarget,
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
/** Gives the space of deleted history back to the disk. It holds recording off for as long as it takes and needs up to twice the size of the history free, so it is called only when a person asks. */
export function Compact(): CancellablePromise<void> {
  return Call.ByName(`${service}.Compact`);
}
/** What stands of the details the host recorded of each type before its plugin declared it sensitive, for every connection it has something to say of: some await a person's choice, some are being removed, some were removed and some were kept. */
export function ListOlderDetails(): CancellablePromise<GraphHistoryConnectionOlderDetails[]> {
  return Call.ByName(`${service}.ListOlderDetails`);
}
/** A person's choice to remove the details recorded of some types of a connection before their plugins declared them sensitive. The types are the ones the person was told about. The host removes them a few versions at a time and goes on after a restart. Answers what stands of the connection after the choice. */
export function RemoveOlderDetails(request: GraphHistoryOlderDetailsDecision): CancellablePromise<GraphHistoryConnectionOlderDetails> {
  return Call.ByName(`${service}.RemoveOlderDetails`, request);
}
/** A person's choice to keep the details recorded of some types of a connection before their plugins declared them sensitive: they stay readable in the history. It also stops a removal that is under way. Answers what stands of the connection after the choice. */
export function KeepOlderDetails(request: GraphHistoryOlderDetailsDecision): CancellablePromise<GraphHistoryConnectionOlderDetails> {
  return Call.ByName(`${service}.KeepOlderDetails`, request);
}
/** What compacting the history asks of the disk: the size of its file, the free space compacting may need (up to twice that) and the free space of the disk that holds it, when the host can read it. Compacts nothing. */
export function CompactionCost(): CancellablePromise<GraphHistoryCompactionCost> {
  return Call.ByName(`${service}.CompactionCost`);
}
/** What stands of the history each connection the host knows a history of recorded into, whether its recording is on or off, and which other connections have the same one: it is being cleared, was cleared, or neither. Reads the host's own record. */
export function ListClearable(): CancellablePromise<GraphHistoryConnectionClear[]> {
  return Call.ByName(`${service}.ListClearable`);
}
/** A person's choice to clear the history a connection recorded into: everything recorded in it is deleted for good, and so is the host's record of the older details of it. The request names the other connections that were shown as having the history, and nothing is deleted if they are not exactly those that have it now. The host deletes a few rows at a time and goes on after a restart; the answer says that it has begun. Answers what stands of the connection after the choice. */
export function ClearHistory(request: GraphHistoryClearRequest): CancellablePromise<GraphHistoryConnectionClear> {
  return Call.ByName(`${service}.ClearHistory`, request);
}
/** A person's retry of a clearing that stopped: the host goes on with it now and not at its next look. It chooses nothing and claims no history, so what the connection came to since, or never had chosen, is not touched. Rejects when the connection has no clearing under way. Answers what stands of the connection. */
export function RetryClearing(target: GraphHistoryTarget): CancellablePromise<GraphHistoryConnectionClear> {
  return Call.ByName(`${service}.RetryClearing`, target);
}
/** A person's choice to stop a clearing that cannot go on: it has failed several looks in a row, or its last look found the history unavailable. It deletes nothing: the history stays closed until the host has told it to abandon the clearing, and is then open again as it is, partly cleared. Rejects when the clearing is going on, or when there is none. Answers what stands of the connection after the choice. */
export function StopClearing(target: GraphHistoryTarget): CancellablePromise<GraphHistoryConnectionClear> {
  return Call.ByName(`${service}.StopClearing`, target);
}
/** Whether the host lost its record of choices and clearings, and when it found that out. Reads the host's own record. */
export function RecordLoss(): CancellablePromise<GraphHistoryRecordLoss> {
  return Call.ByName(`${service}.RecordLoss`);
}
/** Asks to be told, through the host's `resource/graph-history/changed` event, when something a window that shows the history of a connection reads again changed. Answers the identifier to give to `Unsubscribe`. Nothing is recorded differently for it. Most callers use `graphHistoryChanges`, which shares one interest and one listener among the pages of a window. */
export function Subscribe(request: GraphHistorySubscribeRequest): CancellablePromise<string> {
  return Call.ByName(`${service}.Subscribe`, request);
}
/** Lets go of an interest the window took. An identifier that is none, or another window's, is no error and has no effect. */
export function Unsubscribe(id: string): CancellablePromise<void> {
  return Call.ByName(`${service}.Unsubscribe`, id);
}
