import type { AccessRoute, ResourceReference, ScopeEntry } from '../resource/v2/domain';
import type { GraphActionRunsResult, GraphHistoryInstant, GraphHistoryNodeState, GraphHistoryReason, GraphHistoryRecording, GraphWatchRunChange } from '../resource/v2/graph-history';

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
  /** The recorded facts to return on each node, at most 16 names. Empty asks for none. */
  readonly attributes?: readonly string[] | undefined;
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

// ---- The answers of the history handle ----
//
// The types below are what a plugin's pages have named since the handle was made (`GraphHistory…`). They are the shapes of the hub's model that the host's own code reads as `Graph…` (`../resource/v2/graph-history`), written a second time, because a plugin's name for
// an answer is part of its contract and moving it is the contract's change: `ctx.graph` (G8) has the hub's own names, and this file goes with `ctx.history`. Until then each is the same shape as its `Graph…` counterpart, which `src/graph/model.test.ts` checks, so that
// the host hands the answers of its reads to the handle as they are.

/** What a call is about: a plugin, one of its connections and, for a call about one resource, the resource. */
export type GraphHistoryTarget = {
  readonly pluginID: string;
  readonly route: AccessRoute;
  readonly reference?: ResourceReference;
};

/** What a window is told of a resource that a link reaches and that the caller may not read: the plugin and the type, and nothing else. No name, no address, no value of a key, no count. */
export type GraphHistoryStub = { readonly plugin: string; readonly type: string };

/** The resources a rule would have linked and the read left out, because one reference joins at most 8 holders: counted once each, and only among the resources the caller may read. */
export type GraphHistoryLinkCut = { readonly rule: string; readonly count: number };

/** How much the host's live key index knows of one type of one connection: `cold`, no list has landed, so its links are not known yet, which is not that it has none; `listing`; `indexed`; `failed`, the last list failed and what is held is the last seen. */
export type GraphHistoryIndexState = 'cold' | 'listing' | 'indexed' | 'failed';

/** A type of a connection whose keys the live index does not know as of now: cold, being listed, failed, listed in part, or polled and so current only as of `listedAt`. Told for the types and connections the caller may read, and for no other. */
export type GraphHistoryIndexing = {
  readonly plugin: string;
  readonly connection: string;
  readonly type: string;
  readonly state: GraphHistoryIndexState;
  /** The type has no source of updates: it is current as of `listedAt` and no later, until it is listed again. */
  readonly polled?: boolean;
  /** The type is polled and was last listed longer ago than the host lets a read trust it. */
  readonly stale?: boolean;
  /** When the last list that ended was made, left out while none has. */
  readonly listedAt?: GraphHistoryInstant;
  /** How many resources were left out for want of room, when the caller's share can be verified. */
  readonly dropped?: number;
};

/** Values of a kind that the host left out of the keys of a connection's resources: `unresolved`, `notText`, `tooLong`, `overCap`, `withheld` (a sensitive kind and no key to hash it with) or `unread`. It carries no part of a value. */
export type GraphHistoryKeysLeft = { readonly plugin: string; readonly connection: string; readonly kind: string; readonly reason: string; readonly count: number };

/** References of a rule that match no holder the caller may read. A reference is counted, never named. */
export type GraphHistoryDangling = { readonly kind: string; readonly rule: string; readonly count: number };

/** A type the caller may read that the history does not record: a read of another instant than now left its live ends out. It names no resource. */
export type GraphHistoryLeftOut = { readonly plugin: string; readonly connection: string; readonly type: string };

/** The recorded facts of a resource that a read named: a JSON object, holding only those names. */
export type GraphHistoryFacts = Readonly<Record<string, unknown>>;

/**
 * A number the history counted. `n` is exact unless `atLeast` is set: then a bound stopped the count and there are `n` or more. There is no other word for a number the history did not reach, and never "about". An answer that holds a count
 * that a bound stopped names the bound in its `truncation` (`scan`), and a resource the caller may not read is never counted, so it never decides which of the two a count is.
 */
export type GraphHistoryCount = { readonly n: number; readonly atLeast: boolean };

/** Which way a walk went to reach what a count holds: `down` followed the relationship in the sense it reads in, `up` against it. */
export type GraphHistoryCountDirection = 'down' | 'up';

/** The resources of one type that a walk reached by one relationship, in one direction: each resource is counted once, by the last step of the shortest walk to it, and down wins a tie with up. */
export type GraphHistoryRelationshipCount = {
  readonly relationship: string;
  readonly sense: GraphHistorySense;
  readonly direction: GraphHistoryCountDirection;
  /** The resource type of the far end. */
  readonly type: string;
  readonly count: GraphHistoryCount;
};

/** The resources that a count reached that hold one value of a fact. `value` is the JSON as it was recorded, not rewritten, and is absent from the entry that counts the resources that hold no such fact. */
export type GraphHistoryAttributeCount = { readonly value?: unknown; readonly count: GraphHistoryCount };

/** The first hop around a resource, counted and never listed. It counts the relationships that resources declare, and no link that keys make. */
export type GraphHistoryCounts = {
  readonly total?: GraphHistoryCount;
  readonly reason?: GraphHistoryCountReason;
  /** `total` partitioned by relationship, direction and far type. */
  readonly byRelationship: readonly GraphHistoryRelationshipCount[];
  /** `total` partitioned by the value of the fact that `countBy` named. Left out when none was named. */
  readonly byAttribute?: readonly GraphHistoryAttributeCount[];
};

/** The types a find counts: from one to 64, each once. */
export type GraphHistoryFindCount = { readonly types: readonly string[] };

/** A type is pending, refused or never recorded. A whole-population count outside the caller's admission is `notCounted`. */
export type GraphHistoryCountReason = 'pending' | 'refused' | 'neverRecorded' | 'notCounted';

/**
 * How many resources of one type one connection reads, in the scope a find asked for. A type that the connection cannot list is not counted as zero: its row names the `reason` and holds no `count`. Two connections to one cluster share what they
 * read, and it is counted once, in the row of the first of them in the order the call named them.
 */
export type GraphHistoryCountRow = {
  readonly plugin: string;
  readonly connection: string;
  readonly type: string;
  readonly count?: GraphHistoryCount;
  readonly reason?: GraphHistoryCountReason;
};

/**
 * The resources of one type whose names begin with a prefix, as of an instant.
 *
 * It finds the resources that exist at the instant: one that was removed before it, or began after it, is not found, unless `includeRemoved` asks for the
 * removed resources too. Each match says whether it still exists now. The read is of one type of the connection, in one scope or in every scope the caller may read.
 */
export type GraphHistoryFindRequest = {
  /** The connection. A resource is not allowed. */
  readonly target: GraphHistoryTarget;
  /** The resource type token. Required unless the request names `labels`, a `key` or a `name`: then it narrows the read to one type, and without it the read is of every type the caller may read. */
  readonly type?: string;
  /** The identity dimensions of the resources, as their addresses have them. Empty means every scope of the type that the caller may read. */
  readonly scope?: readonly ScopeEntry[];
  /** What a name begins with, byte for byte: no wildcard and no folding of case. Empty lists the type. At most 512 bytes. */
  readonly prefix?: string;
  /** Empty means now. */
  readonly at?: GraphHistoryInstant;
  /** At most 250. The host's default applies when it is zero. */
  readonly limit?: number;
  /** The `next` of the page before. */
  readonly cursor?: string;
  /**
   * Also find the resources that were removed before the instant, each as its last state: see `GraphHistoryMatch`. The read then has to consider every resource of the scope that was
   * ever recorded, so a find of a whole type, or with a short prefix, may meet the bound on its work often: its page is then short, or empty, and has a `next`. Follow `next` until
   * it is empty, and never take an empty page for the end of the list.
   */
  readonly includeRemoved?: boolean;
  /** Matches the resources that have exactly this name, the identifier of the resource inside its type and scope, and no other. At most 512 bytes. */
  readonly name?: string;
  /**
   * Matches the resources that carry every one of these labels with the value given, at most 16 of them, among the labels whose values the history holds: a label that the host withholds is not found by its value. A request that names labels, a key or a
   * name matches every filter it names, in every type and every environment the caller may read, in one read, in order of type, scope and name.
   */
  readonly labels?: Readonly<Record<string, string>>;
  /** Matches resources that hold this key or refer to it under the given relationship. The host normalizes the value and hashes it for sensitive kinds. */
  readonly key?: GraphHistoryFindKey;
  /**
   * Matches the resources that hold the value a person typed (an ARN, a DNS name, an address), read as every kind of key that accepts it: the host asks for the holders of each candidate across the connections that bear keys that the caller may read,
   * and merges them, each once. A resource of a connection that the caller may not read is absent, as one that does not exist is. A text that no kind accepts finds nothing. It is one page, at most `limit` matches, that says when more were cut
   * (`truncation`), and it has no `cursor`. It is not combined with `key`, and it follows no links for a caller that is not a window of the host.
   */
  readonly identifier?: string;
  /** The recorded facts to return on each match, at most 16 names. Empty asks for none. */
  readonly attributes?: readonly string[];
  /**
   * Count the resources of some types instead of listing them: one row for each connection and type that the caller may read, in the scope this request names (every scope the caller may read when it names none) and as of `at`. The request
   * then names the connection, a scope and an instant, and nothing else. The answer holds `counts` and no `matches`.
   */
  readonly count?: GraphHistoryFindCount;
};

/** A key a find looks for: its kind, its value before normalization or hashing and, for a reference, its relationship (at most 512 bytes of kind and relationship together, with no slash in the relationship). */
export type GraphHistoryFindKey = { readonly kind: string; readonly value: string; readonly relationship?: string };

/** A population of a connection: the resources of one type in one scope. */
export type GraphHistoryUnit = {
  readonly type: string;
  /** The identity dimensions of the resources, as their addresses have them. Empty means every scope of the type. */
  readonly scope?: readonly ScopeEntry[];
};

/**
 * A recorded resource, named the way the host names every resource, with the current authority of its connection.
 *
 * `addressKey` is the host's canonical key of the resource's address, the value a live record of the same resource carries as `HostRecord.addressKey`: draw the
 * visual the host assigns to this very resource with `resourceVisualKey(addressKey)`, and compare resources by it, and never build one. The host computes it for a
 * resource that no longer exists as for one that does. It holds no visual for a resource that is gone, so the visual store answers the default of its type for
 * the key, and a view that opens the resource live may find nothing: decide from the `state` of the answer that gave the resource.
 */
export type GraphHistoryResource = {
  readonly pluginID: string;
  readonly route: AccessRoute;
  readonly reference: ResourceReference;
  readonly addressKey: string;
};

/** A population: the resources of one type in one scope. */
export type GraphHistoryPopulation = { readonly type: string; readonly scope: string };

/** Which bound cut an answer. */
export type GraphHistoryCause = 'depth' | 'nodes' | 'edges' | 'fanOut' | 'rows' | 'scan';

export type GraphHistoryTruncation = { readonly truncated: boolean; readonly causes: readonly GraphHistoryCause[] };

/** Why a read did not read a connection it reached for: the host does not have it open, it is not being read just now (ask again), nothing is recorded of it, the caller may not read it, or the read had reached its caps. */
export type GraphHistorySkipReason = 'notConnected' | 'notObserved' | 'neverRecorded' | 'notPermitted' | 'capped';

/** A connection a read did not read, and why. An answer that names one is not the whole of what the caller may read. */
export type GraphHistorySkipped = { readonly plugin: string; readonly connection: string; readonly reason: GraphHistorySkipReason };

/**
 * How far to trust an answer. Unknown is never drawn as unchanged: a population that was not observed is named here,
 * and a read that reaches before the history starts says so instead of failing.
 */
export type GraphHistoryCoverage = {
  readonly partial: boolean;
  readonly unobserved: readonly GraphHistoryPopulation[];
  /** How many populations were not observed, when more than `unobserved` lists. */
  readonly unobservedTotal: number;
  /**
   * The earliest instant from which the history answers for what the read depends on. For one environment it is the start of its history. A read that reaches before the first
   * observation of a population its answer depends on (`firstObserved`) names the latest of the start of the environment and of those first observations: the first instant from which
   * every population it depends on has a history. Set whenever it is known, and always when `beforeHistoryStart` is.
   */
  readonly historyStart: GraphHistoryInstant;
  /**
   * True when the read reaches before `historyStart`, so that the answer covers only the part from it on. A find that asks for the removed resources reaches back without a bound:
   * it is true of it whenever the retention has deleted history, whether or not a removed resource was left out.
   */
  readonly beforeHistoryStart: boolean;
  /** Every connection the read asked for that was not read, each with why. Empty when every one was read. */
  readonly skipped: readonly GraphHistorySkipped[];
  /**
   * The types of the connection that can hold the relationships a neighbourhood asked for into its resource, and that the connection is not reading, each with why: what such a type holds of the resource is missing from the answer, and nothing else in
   * it says so. Left out by every read but a neighbourhood, and by a neighbourhood that has none.
   */
  readonly unread?: readonly GraphHistoryUnread[];
  /** The types of the connections the caller may read whose keys the live index does not know as of now, each with when it was listed: a link such a type would make is missing from a read that follows links. Left out when there is none. */
  readonly indexing?: readonly GraphHistoryIndexing[];
  /** How many there were before the cap on `indexing`, left out when they all are listed. */
  readonly indexingTotal?: number;
  /** Omissions attributable to resources the caller may read. Unverified connection totals are withheld. */
  readonly keysLeft?: readonly GraphHistoryKeysLeft[];
  /** The references of the resources of a neighbourhood that match no holder the caller may read, by rule. Left out when there is none. */
  readonly dangling?: readonly GraphHistoryDangling[];
  /** The types the caller may read that the history does not record, whose links a read of another instant than now left out. Left out when there is none. */
  readonly left?: readonly GraphHistoryLeftOut[];
};

/** Why a type that can hold a relationship is not read: `pending`, it is not read yet or not just now, and asking again may help; `refused`, the plugin refused to list it for the connection, and asking again does not. */
export type GraphHistoryUnreadReason = 'pending' | 'refused';

/** A type of a connection that can hold a relationship into the resource of a neighbourhood and is not read, and why. It names no scope: a type that is not read is not read in any. */
export type GraphHistoryUnread = { readonly connection: string; readonly type: string; readonly reason: GraphHistoryUnreadReason };

/**
 * One resource of a neighbourhood. `unresolved` asks whether the history holds a state of the resource at the instant that was read, and `state` how its name stands now. These are all
 * the answers that go together:
 *
 * - `unresolved` false, `state` `live`: it existed at the instant, and exists now as the same object.
 * - `unresolved` false, `state` `historical`: it existed at the instant, and its name now holds another object.
 * - `unresolved` false, `state` `removed`: it existed at the instant, and has been removed since.
 * - `unresolved` true, `state` `live`: a relationship names it at the instant, the history holds no state of it then, and something of that name exists now.
 * - `unresolved` true, `state` `removed`: a relationship names it at the instant, the history holds no state of it then, and nothing of that name exists now.
 *
 * An unresolved node that is `historical` does not exist: there is no earlier state for the name to differ from.
 */
export type GraphHistoryNode = {
  readonly resource: GraphHistoryResource;
  /** Edges from the root, followed in the sense of their relationships: negative for the nodes reached by `up`, positive for the ones reached by `down`. */
  readonly depth: number;
  readonly state: GraphHistoryNodeState;
  /**
   * True when the history holds no state of the resource at the instant that was read, and the resource is in the answer only because a relationship names it: it was never listed, or not yet
   * listed then. Draw it as a resource that a relationship refers to and the history has not recorded, and offer no history of it at that instant.
   */
  readonly unresolved: boolean;
  /** Set on a node that stands for a resource that a link reaches and the caller may not read: the plugin and the type, and nothing else. Its `resource` holds the plugin alone, and the node stands for no resource of the caller's. */
  readonly stub?: GraphHistoryStub;
  /**
   * The facts the request named, from the state that was read. A missing fact is absent, never null. A resource holding none of the facts has an empty object. Left out when the request named none.
   */
  readonly attributes?: GraphHistoryFacts;
};

/** A relationship between two nodes of a neighbourhood, as it was recorded or, for a connection that has no recorded history, as the connection shows it now. `source` and `target` index `nodes`. */
export type GraphHistoryEdge = {
  readonly source: number;
  readonly target: number;
  readonly type: string;
  readonly label: string;
  readonly from: GraphHistoryInstant;
  readonly to: GraphHistoryInstant;
  /** The sense the relationship was stored in. An edge of the `inverse` sense is returned with its ends swapped, so that every edge reads from `source` to `target`; one of the `symmetric` sense keeps the order it was stored in. The host always sets it: it is optional here because the type predates it. */
  readonly sense?: GraphHistorySense;
  /** Where the edge came from. `live`: the history holds nothing of the connection, a walk of it read the edge as it is now, and `from` and `to` are empty. The host always sets it: it is optional here because the type predates it. */
  readonly origin?: GraphHistoryOrigin;
  /** What joined the two ends of an edge that keys made. Set only for the `keys` origin. */
  readonly via?: GraphHistoryVia;
  /** True on an edge that a rule of holders made between two resources that disagree on another exclusive key: neither is hidden. Left out of every other edge. */
  readonly conflict?: boolean;
  /** Facts recorded with this relationship. The connection-bound history handle withholds them, even when the request names node facts. */
  readonly attributes?: GraphHistoryFacts;
};

/** The resources around one resource and the edges between them. The first node is the resource that was asked about. */
export type GraphHistoryNeighbourhood = {
  readonly nodes: readonly GraphHistoryNode[];
  readonly edges: readonly GraphHistoryEdge[];
  /** The resources a rule would have linked that the read left out, by rule: one reference joins at most 8 holders. Left out when none was. */
  readonly linkCuts?: readonly GraphHistoryLinkCut[];
  /** The first hop around the resource, counted, when the request asked for it and the resource has a state at the instant read. A count that a bound stopped is named in `truncation`. Left out of the answer of a connection that has no recorded history. */
  readonly counts?: GraphHistoryCounts;
  readonly coverage: GraphHistoryCoverage;
  readonly truncation: GraphHistoryTruncation;
  /**
   * The instant this answer is complete up to, for the populations the caller may read: a read of an instant at or before it is final, and a window that keeps reading on the host's signal stops when what it shows is not later than the
   * `settled` of what it holds. It is not the clock: how far behind the clock it is says how long the history holds changes. Empty when the history cannot say, and then a window claims nothing of how complete the answer is. It belongs to one answer: never carry it to a read of another list.
   */
  readonly settled?: GraphHistoryInstant;
};

/**
 * One resource of a find: one that exists at the instant that was read, as it was then or, when the find asked for the removed resources (`includeRemoved`), one that did not exist
 * then and had existed before it, as its last state.
 *
 * `removed` asks whether the resource existed at the instant that was read, and `state` how its name stands now, compared with the state that was returned of it. These are all the
 * answers that go together:
 *
 * - `removed` false, `state` `live`: it existed at the instant, and exists now as the same object.
 * - `removed` false, `state` `historical`: it existed at the instant, and its name now holds another object.
 * - `removed` false, `state` `removed`: it existed at the instant, and has been removed since.
 * - `removed` true, `state` `removed`: it did not exist at the instant, its last state having ended, and does not exist now.
 * - `removed` true, `state` `live`: it did not exist at the instant, its last state having ended, and is back now as the same object.
 * - `removed` true, `state` `historical`: it did not exist at the instant, its last state having ended, and its name now holds another object.
 *
 * A find of the state now, with no instant, returns the first and the fourth of these only. A window never offers a live link to a resource that is gone.
 */
export type GraphHistoryMatch = {
  readonly resource: GraphHistoryResource;
  readonly state: GraphHistoryNodeState;
  /** True when the resource did not exist at the instant that was read. Only a find that asked for the removed resources has such a match. */
  readonly removed: boolean;
  /** When the last state of a removed resource ended, as the host noticed it: at or before the instant that was read. Empty when `removed` is false. */
  readonly removedAt: GraphHistoryInstant;
  /** As `GraphHistoryNodeChange.atGap` says of a change: the resource was removed after `removedGap` and no later than `removedAt`. Empty when the host saw the removal, and when `removed` is false. */
  readonly removedGap: GraphHistoryInstant;
  /** The recorded facts that the request named, as the matching state held them. Left out when the request named none. */
  readonly attributes?: GraphHistoryFacts;
};

/**
 * A page of the resources a find matched, in ascending order of scope and then name, byte for byte. `next` is the cursor of the next page, empty on the last. A
 * page may hold fewer matches than its limit, or none, and still have a `next`, when the bound on the work of the read ended it (`truncation` names `scan`): an
 * empty page is not the end of the list. A find that asked for the removed resources of a history that the retention has trimmed has `coverage.beforeHistoryStart`: the resources
 * that were removed before `coverage.historyStart` are not found, whether or not there were any.
 */
export type GraphHistoryMatches = {
  readonly matches: readonly GraphHistoryMatch[];
  /** One row for each connection and type that a find that counts was asked for, in the order of the connections and then of the types. Left out of every other answer. */
  readonly counts?: readonly GraphHistoryCountRow[];
  readonly next: string;
  readonly coverage: GraphHistoryCoverage;
  readonly truncation: GraphHistoryTruncation;
  /**
   * The instant this answer is complete up to, for the populations the caller may read: a read of an instant at or before it is final, and a window that keeps reading on the host's signal stops when what it shows is not later than the
   * `settled` of what it holds. It is not the clock: how far behind the clock it is says how long the history holds changes. Empty when the history cannot say, and then a window claims nothing of how complete the answer is. It belongs to one answer: never carry it to a read of another list.
   */
  readonly settled?: GraphHistoryInstant;
};

export type GraphHistoryChangeKind = 'added' | 'removed' | 'modified';

export type GraphHistoryNodeChange = {
  readonly kind: GraphHistoryChangeKind;
  /** When the host noticed the change. */
  readonly at: GraphHistoryInstant;
  /**
   * The start of the gap in which the change lies, empty when the host saw it as it happened. The host noticed the change only at the first complete listing after
   * a period in which the resource's population was not observed (the application was closed, the connection was lost, recording was turned off): it happened
   * after `atGap`, the last instant the population was observed before that period, and no later than `at`. Draw `at` as the latest the change can have happened,
   * and not as the time it did. Empty also for the first listing of a population, which ends no gap. When `truncation` names `scan`, a change with none may still
   * have been found after a gap.
   */
  readonly atGap: GraphHistoryInstant;
  readonly resource: GraphHistoryResource;
  /**
   * How far the resource is from the resource the read is about, as `GraphHistoryNode.depth` says it of a node: negative for a resource that `up` reaches, positive for one that `down` reaches, zero for the resource itself, and for every change of a feed (a watch's
   * delta), which has no root. A resource that the two walks of a window both reach is at the nearer of its two distances. The host always sets it: it is optional here because the type predates it.
   */
  readonly depth?: number;
};

export type GraphHistoryEdgeChange = {
  readonly kind: GraphHistoryChangeKind;
  readonly at: GraphHistoryInstant;
  /** As `GraphHistoryNodeChange.atGap`, for the resource that holds the relationship in the history: `source` or `target`, according to the sense of the relationship. */
  readonly atGap: GraphHistoryInstant;
  readonly source: GraphHistoryResource;
  readonly target: GraphHistoryResource;
  readonly type: string;
  readonly label: string;
  /** The sense the relationship was stored in, as `GraphHistoryEdge.sense`: an edge of the `inverse` sense is returned with its ends swapped. The host always sets it: it is optional here because the type predates it. */
  readonly sense?: GraphHistorySense;
  /** Where the change came from: `stored`, a resource declared the relationship, or `keys`, a link that keys made, which a read that follows links returns with the edges that resources declare. The host always sets it: it is optional here because the type predates it. */
  readonly origin?: GraphHistoryOrigin;
  /** What joined the two ends of a link that keys made, and never a value that a window may not be told. Set only for the `keys` origin. */
  readonly via?: GraphHistoryVia;
  /** The distance of the nearer of the two ends, as `GraphHistoryNodeChange.depth` says it of a resource, with the sign of that end. The host always sets it: it is optional here because the type predates it. */
  readonly depth?: number;
};

/**
 * An action run in the window of a read of changes: the run as a watch tells it, and `at`, the instant the history recorded it at, in the clock that the changes are stamped with. At one instant the changes of resources come first, then the changes of
 * relationships (those that resources declare, then those that keys make), then the runs by `runID`. A run of a read around one resource tells the resources of its neighbourhood that it touched, as far as the caller may read them, and no others.
 */
export type GraphHistoryChangeRun = GraphWatchRunChange & { readonly at: GraphHistoryInstant };

/**
 * A page of changes in order of time. `next` is the cursor of the next page, empty on the last. A page is a stretch of the order of the window: every entry of `nodes`, `edges` and `runs` of a page comes before every entry of the page
 * after it, by instant and, at one instant, the changes of resources, then the changes of relationships, then the runs. A page of runs alone has no changes to say what they cover, so its `coverage` is that of no changes.
 */
export type GraphHistoryChanges = {
  readonly nodes: readonly GraphHistoryNodeChange[];
  readonly edges: readonly GraphHistoryEdgeChange[];
  /** The runs of actions that touched what the changes are of, when requested. */
  readonly runs?: readonly GraphHistoryChangeRun[];
  /** A cut of the runs or their links, never a cut of the changes. Follow `next` even after an empty scan page. */
  readonly runTruncation?: GraphHistoryTruncation;
  readonly next: string;
  readonly coverage: GraphHistoryCoverage;
  readonly truncation: GraphHistoryTruncation;
  /**
   * The instant this answer is complete up to, for the populations the caller may read: a read of an instant at or before it is final, and a window that keeps reading on the host's signal stops when what it shows is not later than the
   * `settled` of what it holds. It is not the clock: how far behind the clock it is says how long the history holds changes. Empty when the history cannot say, and then a window claims nothing of how complete the answer is. It belongs to one answer: never carry it to a read of another list.
   */
  readonly settled?: GraphHistoryInstant;
};

/** Which way a relationship reads between the two ends of an edge, as the history stored it. An edge of the `inverse` sense is returned with its ends swapped, so that it reads from `source` to `target`. */
export type GraphHistorySense = 'forward' | 'inverse' | 'symmetric';

/** Where an edge came from: `stored`, a resource declared it and the history recorded it; `keys`, keys made it, and `via` says which rule joined which kind of key; or `live`, a walk of a connection the history holds nothing of read it as it is now. */
export type GraphHistoryOrigin = 'stored' | 'keys' | 'live';

/** The second key of a link that a rule of a pair made. `value` is empty for a kind whose values a window is never told. */
export type GraphHistoryViaKey = { readonly kind: string; readonly value: string };

/**
 * What joined the two ends of an edge that keys made: the kind of the key, the rule and how sure it is (`weak` is marked "probably"). `value` is empty for a kind of a sensitive value and for a link the host joined from the live index of a
 * resource it holds no key text of: a digest of a value is held, not the value. `with` is the second key of a link that a rule of a pair made.
 */
export type GraphHistoryVia = {
  readonly kind: string;
  readonly value: string;
  readonly rule: string;
  readonly strength: string;
  readonly with?: GraphHistoryViaKey;
};

/** Why a version of a resource ended. A version that is still current has none. */
export type GraphHistoryEndReason = '' | 'changed' | 'removed' | 'recreated' | 'absent';

export type GraphHistoryVersion = {
  /** When the host noticed the version begin. */
  readonly from: GraphHistoryInstant;
  /** The start of the gap in which the version began, as `GraphHistoryNodeChange.atGap` says of a change: it began after `fromGap` and no later than `from`. Empty when the host saw it begin. */
  readonly fromGap: GraphHistoryInstant;
  /** Empty while the version is current. */
  readonly to: GraphHistoryInstant;
  /** The start of the gap in which the version ended: it ended after `toGap` and no later than `to`. Empty while the version is current, and when the host saw it end. */
  readonly toGap: GraphHistoryInstant;
  readonly incarnation: string;
  /** The labels of the version whose values the history holds. A label whose value is the empty string is one of them, and no value holds a control character. */
  readonly labels: Readonly<Record<string, string>>;
  /**
   * The keys, in order, of the labels the resource carried in this version and whose values the history does not hold: the plugin declares them secret,
   * personal or volatile, the value looks like a credential, or it holds a control character. Say that the resource has the label and that its value is not
   * recorded, and never that it has none or an empty one. A key is in `labels` or here, never both. Empty when there is none.
   */
  readonly withheldLabels: readonly string[];
  /**
   * The projection the host chose to record: a JSON object, or null for none. Never a body. A fact its plugin declares as last known holds the value it had
   * when the version began. While the host goes on observing the type a change of such facts alone makes no version; the first listing after it starts observing
   * the type again may make one for a resource whose last-known facts moved meanwhile.
   */
  readonly attributes: unknown;
  readonly endReason: GraphHistoryEndReason;
  readonly sourceRevision: string;
  readonly eventTime: GraphHistoryInstant;
  readonly endEventTime: GraphHistoryInstant;
};

/** A page of the versions of one resource, newest first. */
export type GraphHistoryVersions = {
  readonly versions: readonly GraphHistoryVersion[];
  /** How many versions the resource has in the window, for a request that counts: `versions` is then empty. Left out of every other answer. */
  readonly count?: GraphHistoryCount;
  readonly next: string;
  readonly coverage: GraphHistoryCoverage;
  readonly truncation: GraphHistoryTruncation;
  /**
   * The instant this answer is complete up to, for the populations the caller may read: a read of an instant at or before it is final, and a window that keeps reading on the host's signal stops when what it shows is not later than the
   * `settled` of what it holds. It is not the clock: how far behind the clock it is says how long the history holds changes. Empty when the history cannot say, and then a window claims nothing of how complete the answer is. It belongs to one answer: never carry it to a read of another list.
   */
  readonly settled?: GraphHistoryInstant;
};

/** An interval in which a population was not observed, after it was first observed: the time before its first observation is before its history, and is never a gap. */
export type GraphHistoryGap = { readonly from: GraphHistoryInstant; readonly to: GraphHistoryInstant };

export type GraphHistoryPopulationCoverage = {
  readonly population: GraphHistoryPopulation;
  /**
   * The instant the population was first observed: when its first complete listing ended. It is the start of its history. Before it the history holds nothing of the population, and that is not a
   * gap. Set for every population that was ever observed, however long ago, and empty for one that never was: the whole window is a gap then.
   */
  readonly firstObserved: GraphHistoryInstant;
  /** Empty when the population is not observed now. Never before `firstObserved`. */
  readonly observedSince: GraphHistoryInstant;
  /** The gaps of the window, oldest first. None begins before `firstObserved`. */
  readonly gaps: readonly GraphHistoryGap[];
};

export type GraphHistoryCoverageResult = {
  readonly populations: readonly GraphHistoryPopulationCoverage[];
  readonly coverage: GraphHistoryCoverage;
  readonly truncation: GraphHistoryTruncation;
  /**
   * The instant this answer is complete up to, for the populations the caller may read: a read of an instant at or before it is final, and a window that keeps reading on the host's signal stops when what it shows is not later than the
   * `settled` of what it holds. It is not the clock: how far behind the clock it is says how long the history holds changes. Empty when the history cannot say, and then a window claims nothing of how complete the answer is. It belongs to one answer: never carry it to a read of another list.
   */
  readonly settled?: GraphHistoryInstant;
};
