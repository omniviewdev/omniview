import type { ResourceReference, ScopeEntry } from '../resource/v2/domain';
import type { GraphActionRunsResult, GraphHistoryChanges, GraphHistoryCoverageResult, GraphHistoryInstant, GraphHistoryMatches, GraphHistoryNeighbourhood, GraphHistoryReason, GraphHistoryRecording, GraphHistoryUnit, GraphHistoryVersions } from '../resource/v2/graph-history';

// What a plugin's pages are given to read how the resources of one of its connections, and the relationships between them, changed over time: the types of the history handle (`ContextV1.history`, `ui-next/plugins/contract/v1.ts`). The
// handle is the host's, made for ONE plugin and ONE of its connections, and it is the only way a plugin reaches the history: no request has a member that names a plugin or a connection, so a read is about the plugin's own connection and no
// other, whatever a request carries. It reads and never writes: what is recorded, and when, is the host's.
//
// Instants are strings, in decimal microseconds since 1970-01-01T00:00:00Z (`GraphHistoryInstant`), because a JavaScript number cannot hold every such count. The answers are the host's own (`GraphHistory…`): each says how far to trust it
// (which populations were not observed, whether it reaches before the history starts, which bound cut it), and a plugin draws that and never an empty list in its place.

/** How a read is ended: abort the signal and the read is cancelled, its promise rejects as a cancellation (`isCancelledError`) and the host stops the work. */
export type HistoryReadOptionsV1 = { readonly signal?: AbortSignal | undefined };

/** What the host says of the history of the connection the handle is for, before any read is asked. */
export type HistoryInfoV1 = {
  /** True when the history can serve the connection now. Otherwise `reason` says why, and nothing else of the answer is meaningful. */
  readonly available: boolean;
  readonly reason?: GraphHistoryReason | undefined;
  /** The earliest instant the history answers for this connection, empty when nothing is recorded of it yet. */
  readonly historyStart: GraphHistoryInstant;
  /** How many steps around a resource a view shows to begin with: the person's setting, from 1 to 5. Zero when the history is not available. */
  readonly neighbourhoodDepth: number;
  /** What the host records of the connection, kind by kind, and what it leaves out. Absent when the history is not available. */
  readonly recording?: GraphHistoryRecording | undefined;
};

/** The versions of one resource, newest first. At most 500 to a page: the host's default applies when `limit` is left out. */
export type HistoryVersionsRequestV1 = {
  readonly reference: ResourceReference;
  readonly from?: GraphHistoryInstant | undefined;
  readonly to?: GraphHistoryInstant | undefined;
  readonly limit?: number | undefined;
  /** The `next` of the page before. */
  readonly cursor?: string | undefined;
};

/** The resources around one resource at one instant (now when `at` is left out): `up` and `down` follow the relationships in their own sense, at most 5 each; at most 250 resources come back, the first being the resource that was asked about. */
export type HistoryNeighbourhoodRequestV1 = {
  readonly reference: ResourceReference;
  readonly at?: GraphHistoryInstant | undefined;
  readonly up?: number | undefined;
  readonly down?: number | undefined;
  /** At most 64 relationship types. Empty means all. */
  readonly relationships?: readonly string[] | undefined;
  readonly maxNodes?: number | undefined;
};

/** What changed among one resource and its neighbours in a window, a page at a time, as a neighbourhood follows them. */
export type HistoryChangesRequestV1 = {
  readonly reference: ResourceReference;
  readonly up?: number | undefined;
  readonly down?: number | undefined;
  readonly relationships?: readonly string[] | undefined;
  readonly from?: GraphHistoryInstant | undefined;
  readonly to?: GraphHistoryInstant | undefined;
  readonly limit?: number | undefined;
  readonly cursor?: string | undefined;
};

/** Since when, and when not, populations of the connection were observed: exactly the `units` named (at most 256), or, with none, what is observed now. */
export type HistoryCoverageRequestV1 = {
  readonly units?: readonly GraphHistoryUnit[] | undefined;
  /** Limits discovery to one resource type. Refused together with `units`. */
  readonly type?: string | undefined;
  readonly from?: GraphHistoryInstant | undefined;
  readonly to?: GraphHistoryInstant | undefined;
};

/** The resources of one type whose names begin with a prefix, as of an instant, a page at a time. */
export type HistoryFindRequestV1 = {
  readonly type: string;
  /** The identity dimensions of the resources. Empty means every scope of the type that the person may read. */
  readonly scope?: readonly ScopeEntry[] | undefined;
  /** Byte for byte: no wildcard and no folding of case. Empty lists the type. At most 512 bytes. */
  readonly prefix?: string | undefined;
  readonly at?: GraphHistoryInstant | undefined;
  readonly limit?: number | undefined;
  readonly cursor?: string | undefined;
  /** Also find the resources that were removed before the instant. See `GraphHistoryFindRequest.includeRemoved`. */
  readonly includeRemoved?: boolean | undefined;
};

/** What `show` is asked: the resource, and the instant to show it as of (now when left out). */
export type HistoryShowRequestV1 = { readonly reference: ResourceReference; readonly at?: GraphHistoryInstant | undefined };

/** What showing a resource in the window's Graph page came to: done, or why not, in a sentence a person reads. */
export type HistoryShowResultV1 = { readonly ok: true } | { readonly ok: false; readonly reason: string };

/**
 * What a plugin's pages ask of the window's resource history, for the one connection a page is read in (`ContextV1.history`). The host fills it in, only in a window that has a history AND records this connection, so a plugin that offers a view of the
 * history tests for it and offers none where it is absent (`ctx.history !== undefined`). Every read is made with the authority that is current for the resource's kind, and every resource it returns is one the person may read now.
 *
 * A read rejects with the host's own error (read it with `parseAppError`; `UNAVAILABLE` says the history cannot be served now, `NOT_FOUND` that nothing is recorded for the request) and with a cancellation when its signal is aborted. A resource whose address
 * belongs to another provider than the plugin's is refused as `INVALID_REQUEST` and nothing is read. The answers are the host's, with their coverage and truncation, and are never to be drawn as complete when they say they are not.
 */
export type HistoryHostV1 = {
  /** What the host records of the connection, kind by kind. Ask it before offering a view of a kind. */
  readonly info: (options?: HistoryReadOptionsV1) => Promise<HistoryInfoV1>;
  /** The versions of one resource, newest first. */
  readonly versions: (request: HistoryVersionsRequestV1, options?: HistoryReadOptionsV1) => Promise<GraphHistoryVersions>;
  /** Terminal action runs for the exact `reference.incarnation`, newest first, at most 200 per page. Older hosts may omit this read. */
  readonly actionRuns?: (request: HistoryVersionsRequestV1, options?: HistoryReadOptionsV1) => Promise<GraphActionRunsResult>;
  /** The resources around one resource, and the relationships between them, as of an instant. */
  readonly neighbourhood: (request: HistoryNeighbourhoodRequestV1, options?: HistoryReadOptionsV1) => Promise<GraphHistoryNeighbourhood>;
  /** What changed among one resource and its neighbours in a window. */
  readonly changes: (request: HistoryChangesRequestV1, options?: HistoryReadOptionsV1) => Promise<GraphHistoryChanges>;
  /** Since when, and when not, populations of the connection were observed. */
  readonly coverage: (request: HistoryCoverageRequestV1, options?: HistoryReadOptionsV1) => Promise<GraphHistoryCoverageResult>;
  /** The resources of one type whose names begin with a prefix, as of an instant. */
  readonly find: (request: HistoryFindRequestV1, options?: HistoryReadOptionsV1) => Promise<GraphHistoryMatches>;
  /**
   * Opens the window's Graph page on the resource, in a new tab, in this connection. For a person's action (a press, a menu item), not for an effect. It never throws: a window that cannot open the page answers why not.
   */
  readonly show: (request: HistoryShowRequestV1) => HistoryShowResultV1;
  /**
   * Calls `listener` when the history of the connection changed, so that a page that shows it reads again and on no other cause: it never polls. It is told at most once for each turn of the event loop, with the flags of everything that came
   * meanwhile put together, and never while the document is hidden; when the document is visible again it is told ONCE, with every flag, whether or not something came. Answers the function that stops it, which a page calls when it goes. The host is
   * asked to tell the window while any page listens to this connection, and stops when the last stops. The signal carries nothing of what changed: the page reads again, with its own limits, what the flags name.
   */
  readonly onChange: (listener: (change: HistoryChangeV1) => void) => () => void;
  /**
   * Calls `listener` with whether the page is told of changes of the connection, now and each time that changes: false while the host has not granted the interest of a page that listens (`onChange`) or while the window's events connection is down.
   * A page draws that it is not live from it; a page that was not live reads again when it is told that it is.
   */
  readonly onLive: (listener: (live: boolean) => void) => () => void;
};

/** What changed of the history of the connection a handle is for: what a page that shows it reads again. */
export type HistoryChangeV1 = {
  /** What a read of the history of the connection returns changed: `versions`, `actionRuns`, `neighbourhood`, `changes`, `coverage` and `find` may now answer otherwise. Never set before the page listened. */
  readonly data: boolean;
  /** What `info` says changed: the connection connected or stopped, recording went on or off, a kind began to record or was interrupted, the history was cleared, or the person chose another promptness. */
  readonly recording: boolean;
  /** What the host's record of the person's choices about the history of the connection says changed: the questions about older details, how far their removal has gone, and the clearings. */
  readonly record: boolean;
};
