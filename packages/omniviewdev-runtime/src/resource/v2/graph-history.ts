import type { ActionOrigin } from '../../action/types';
import type { AccessRoute, ResourceReference, ScopeEntry } from './domain';

// The hub's model as the host's pages read it: what the host's graph history answers (how the resources of a connection, and the relationships between them, changed over time) and what a window asks it. It is written as plain data, as `src/graph/read.ts` is:
// a window holds an answer as decoded JSON, not as the classes that `bindings/…/graphquery` generates, so that an enum is its string, a list is never changed by the reader and a member the hub leaves out is absent. A window never imports a generated class.
// `src/graph/model.test.ts` fails to compile when what the generated classes hold is not what these types say, so that a change of the hub's model is made here and in its readers, and not found by a person. Every request member whose zero value
// means "the default" is optional.
//
// The names: a type of the hub's model is its own name with `Graph` before it (`Node` is `GraphNode`), `GraphWatch…` is the watch's, and `GraphHistory…` is what the history says of itself: what it records and how much it holds, and what a person chose of
// older details and of clearing it. Two types of the hub's model keep a `GraphHistory…` name for a reason: `GraphHistoryNodeState` (the kit's canvas has a `GraphNodeState` of its own, and a file that draws what it reads takes both) and `GraphHistoryInstant`
// (a time, as the history writes it). A plugin's pages have these names too (`ctx.graph`, `src/ui/graphHost.ts`).

/**
 * A point in time as the host sends it: the number of microseconds since 1970-01-01T00:00:00Z in decimal, as a string.
 * A JavaScript number cannot hold every such count, so none is sent as one. The empty string means "not set": in a
 * request it takes the field's default (now, or no bound). Read it with `BigInt(instant) / 1000n` for milliseconds.
 */
export type GraphHistoryInstant = string;

/** Why the history cannot be served. A window chooses its words from this set, never from text. */
export type GraphHistoryReason = 'off' | 'file' | GraphHistoryBuildReason;

/** This build of the host does not include a graph history. */
export type GraphHistoryBuildReason = 'notInBuild';

export type GraphHistoryUsage = {
  readonly fileBytes: number;
  readonly logBytes: number;
  readonly usedBytes: number;
  readonly freeBytes: number;
  readonly historyStart: GraphHistoryInstant;
};

/**
 * How much the history holds of the environments that a connection reads, and how much it may hold of them: what the history measures of each, added up. The person's size limit is the cap of every environment, so a connection that reads one environment may hold that limit and one that reads two may hold
 * twice it. It is told only to the person's own window, and is zero in every other answer, in an answer about no connection and for a connection that reaches nothing.
 */
export type GraphHistorySize = {
  /** What the history holds of the connection's environments, by its own measure of the recorded graph (not of a file). It falls when history expires. */
  readonly usedBytes: number;
  /** The most those environments may hold together; zero when one of them has no cap. */
  readonly capBytes: number;
  /** True when what is left of an environment is live state that its cap never deletes, and it is still over the cap. */
  readonly overCap: boolean;
};

export type GraphHistorySetting = { readonly name: string; readonly value: string };

/** What a window learns before it asks for any history. */
export type GraphHistoryInfo = {
  /** True when the history can serve the connection that was asked about, or the history as a whole when none was. */
  readonly available: boolean;
  /** Why it cannot, when it cannot. */
  readonly reason?: GraphHistoryReason;
  readonly version?: string;
  readonly usage: GraphHistoryUsage;
  /** How much the history holds of the connection that was asked about, against the most it may hold. Zero for any caller but the person's own window. */
  readonly size: GraphHistorySize;
  /** The earliest instant any recorded history reaches back to, empty when nothing is recorded. */
  readonly historyStart: GraphHistoryInstant;
  readonly settings: readonly GraphHistorySetting[];
  /** How many steps around a resource a graph view shows to begin with: the person's setting, from 1 to 5. Zero when the history is not available. */
  readonly neighbourhoodDepth: number;
  /** What the host records of the connection the request names, when recording is on for it. */
  readonly recording?: GraphHistoryRecording;
  /** How soon the history commits what the host reports: the level the person chose, as the history says it runs with it. Empty when the history does not say, which a window takes for one that cannot follow changes as they happen. */
  readonly promptness?: GraphHistoryPromptness;
  /** Every connection the request asked for that was not read, the one it names included, each with why. Empty when every one was read, and for a request that names none, which reads no connection. */
  readonly skipped: readonly GraphSkipped[];
};

/** How soon the history writes what the host reports: `live` as it changes, the default, or `economy`, holding changes and writing the last state of what changed, which is smaller and later. One setting for every connection. */
export type GraphHistoryPromptness = 'live' | 'economy' | '';

/** What the host does with one type of a connection: it follows it, or it says why not. */
export type GraphHistoryTypeState =
  | 'recording'
  | 'starting'
  | 'interrupted'
  | 'stopped'
  | 'noEnvironment'
  | 'overLimit'
  | 'unsupportedScope'
  | 'incomplete';

export type GraphHistoryRecordedType = {
  readonly type: string;
  readonly state: GraphHistoryTypeState;
  /** True when what is recorded of the type can never be complete: its members are listed scope by scope as they are met, so a scope never listed is a gap that cannot be ruled out. It is recorded, but nothing says that nothing else existed. */
  readonly partial: boolean;
  /** What the host records of the labels and the facts of the type's resources. Absent for a type the host does not follow. */
  readonly details?: GraphHistoryDetails;
  /**
   * What stands of the details the host recorded of the type before its plugin declared it sensitive: they are still in the history, and readable there, until the person has chosen to remove them and the host has. Absent when the host has
   * nothing to say of any. A page that shows the versions of a type whose `details` is `sensitive` can tell from it that older versions may still hold labels and facts.
   */
  readonly olderDetails?: GraphHistoryOlderDetails;
};

/**
 * What stands of the details that the host recorded of a type before its plugin declared the type sensitive. The history keeps them until the host is asked to remove them, and the host asks the person first: nothing is removed before the
 * person has been told and has chosen.
 *
 * - `awaiting`: they are still in the history and can be read, and nobody has said what to do with them.
 * - `removing`: the person chose to remove them and the host is removing them, a few versions at a time. `removed` says how many versions have lost their details so far, and `failure` why the removal stopped, when it did.
 * - `removed`: they were removed: no version of the type that began before `before` holds a label or a recorded fact any more. Their bytes may stay in the history's files until it is compacted, which `compacted` says.
 * - `kept`: the person chose to keep them: they stay readable in the history, and the person may still choose to remove them.
 */
export type GraphHistoryOlderDetailsState = 'awaiting' | 'removing' | 'removed' | 'kept';

/** Why the removal of older details stopped, in words that a window chooses its sentence from. The host goes on again later, and a failure that passes is no longer said. */
export type GraphHistoryRemovalFailure = 'unavailable' | 'limit' | 'timedOut' | 'failed';

/**
 * The older details of one type of one connection: the details the host recorded of it before its plugin declared it sensitive. The history cannot say whether a version ever held details, so this is the host's own record: what it knows of how it recorded
 * the type, and what the person decided. The details are in one history, which a person's connections may share: the question, the choice and the removal are about the history, and `also` names the other connections they are for.
 */
export type GraphHistoryOlderDetails = {
  /** The resource type token. */
  readonly type: string;
  /** What the plugin calls the type, as the host last saw it, and the token when it has no name. */
  readonly name: string;
  readonly state: GraphHistoryOlderDetailsState;
  /** How the host recorded the details of the type until its plugin declared it sensitive: `recorded` or `undeclared`. Absent when the host cannot say, because the history was written before it kept a record of that: the history may then hold details of the type, or none. */
  readonly recorded?: GraphHistoryDetails;
  /** The instant from which the host records no details of the type, empty when it cannot say. What it recorded before is what this is about. */
  readonly stopped: GraphHistoryInstant;
  /** The instant the person chose: to keep the details, or to remove them. Empty while the state is `awaiting`. */
  readonly decided: GraphHistoryInstant;
  /** The instant a removal removes the details recorded before: the versions that began before it. The history names it at the removal's first step, and the host fixes it earlier when details were recorded again, so that a removal never reaches them. Empty until it is fixed. */
  readonly before: GraphHistoryInstant;
  /** The number of versions that have lost their details to a removal, so far or in all. A removal that finds none to remove says zero. */
  readonly removed: number;
  /** The instant a removal ended. Empty until the state is `removed`. */
  readonly finished: GraphHistoryInstant;
  /** Why a removal that is not finished stopped. Absent when it did not. */
  readonly failure?: GraphHistoryRemovalFailure;
  /** True when the history was compacted after the removal ended, so that the removed details are gone from its files too. Until then they may remain there, in pages that the history reuses. */
  readonly compacted: boolean;
  /** The other connections that the question, the choice and the removal are for: connections to the same history, whose details of the type are the same details. Empty when this connection is the only one. */
  readonly also: readonly GraphHistoryCoveredConnection[];
  /** True when the history this is about is the one the connection used before: the connection now reaches another, and what stands here stands in the old one. */
  readonly previous: boolean;
};

/** A connection that a question about older details is also for. */
export type GraphHistoryCoveredConnection = {
  readonly pluginID: string;
  readonly connection: string;
};

/** The types of one connection that the host has something to say of: older details to decide about, to remove, removed, or kept. A connection with none is not listed. */
export type GraphHistoryConnectionOlderDetails = {
  readonly pluginID: string;
  readonly connection: string;
  /** Sorted by the types' tokens. */
  readonly types: readonly GraphHistoryOlderDetails[];
};

/** One question a person was told about: a type and the instant from which the host records no details of it, as the person was shown them. */
export type GraphHistoryOlderDetailsQuestion = {
  readonly type: string;
  /** The `stopped` of the older details the person was shown. A choice is refused when the question has changed since, so that it is never applied to a question the person did not see. */
  readonly stopped: GraphHistoryInstant;
};

/** What a person chooses for the older details of some types of one connection: the questions are the ones the person was told about, and a type that is not among them is not decided, whatever its state is by then. */
export type GraphHistoryOlderDetailsDecision = {
  /** The connection. A connection is required, and a resource is not allowed. */
  readonly target: GraphTarget;
  /** The questions the choice is for: at least one. */
  readonly types: readonly GraphHistoryOlderDetailsQuestion[];
};

/**
 * What compacting the history asks of the disk, for a window to say before a person starts one: compacting rewrites the history's files, holds recording off for as long as it takes, and needs free disk of up to twice the size of the history's file.
 * `usage.freeBytes` of the history's own report is space inside the file that the history reuses, and is not the free space of the disk, which this says.
 */
export type GraphHistoryCompactionCost = {
  /** The size of the history's main file. */
  readonly fileBytes: number;
  /** The free space compacting may need: up to twice `fileBytes`. */
  readonly neededBytes: number;
  /** The space still free on the disk that holds the history. It says nothing while `freeKnown` is false. */
  readonly freeBytes: number;
  /** False when the host could not read the free space of the disk, which it then does not guess. */
  readonly freeKnown: boolean;
};

/**
 * What stands of the clearing of the history a connection recorded into. A person chooses to clear a history, which deletes everything recorded in it for good, and the host does it a few rows at a time.
 *
 * - `idle`: the history is not being cleared and nothing that was cleared waits for a compaction.
 * - `clearing`: the person chose to clear it and the host is clearing it. Nothing is read from the history and no connection records into it until the host has finished, and then each connection that records it lists its resources again. `removed` says how many rows have been deleted so far, and `failure` why the clearing stopped, when it did.
 * - `cleared`: the host cleared it. What it recorded since is what the history holds. The bytes of what was deleted may stay in the files of the history until it is compacted, which `compacted` says.
 * - `stopped`: the person stopped a clearing that could not go on, and the host opened the history again as it was: what the clearing had deleted stays deleted, what it had not is there and is read. `removed` says how many rows were deleted. The bytes of what was deleted may stay in the files until the history is compacted, which `compacted` says.
 */
export type GraphHistoryClearState = 'idle' | 'clearing' | 'cleared' | 'stopped';

/** What the host says of the history one connection recorded into, for a window to offer to clear it and to say how far a clearing has gone. The host keeps which histories a connection recorded into whether its recording is on or off, so a person who turned recording off can still delete what was recorded. A connection the host knows no history of is not listed. */
export type GraphHistoryConnectionClear = {
  readonly pluginID: string;
  readonly connection: string;
  readonly state: GraphHistoryClearState;
  /** True when the host knows a history the connection recorded into, which is what a choice to clear is about. False for a connection that is listed for the history it was cleared of and recorded nothing since. */
  readonly clearable: boolean;
  /** How many histories a choice to clear from this connection clears: every one the host knows it recorded into, which is one but for a connection whose types are in other environments. A window says how many when it is more than one. Zero for a connection that is listed for the history it was cleared of and recorded nothing since. */
  readonly histories: number;
  /** The other connections that have the same history, whether they record now or not, and whose recorded history is cleared with this one's. A window names every one in the question it asks. Empty when this connection is the only one. */
  readonly also: readonly GraphHistoryCoveredConnection[];
  /** The number of rows deleted of the history so far, or in all when the host has finished. */
  readonly removed: number;
  /** True when the history has answered a step of the clearing, so that it may have deleted rows whatever `removed` says: a step may answer that it deleted none and that more is left, and the count of a step between two is not saved before the next step is. A clearing that has not begun has deleted nothing, and stopping it leaves the history as it was. */
  readonly begun: boolean;
  /** The instant the host finished clearing the history. Empty until the state is `cleared`. */
  readonly finished: GraphHistoryInstant;
  /** Why a clearing that is not finished stopped. Absent when it did not. */
  readonly failure?: GraphHistoryRemovalFailure;
  /** True when a person may stop the clearing: it has failed several looks in a row, or its last look found the history unavailable, and nobody chose to stop it yet. Stopping opens the history again as it is, partly cleared. */
  readonly stoppable: boolean;
  /** True when a person chose to stop the clearing and the history has not been told yet: it is told at the first look the history can answer. A window draws it as a delivery under way and offers no second stop. */
  readonly stopping: boolean;
  /** True when the history was compacted after the clearing ended, so that what was deleted is gone from its files too. */
  readonly compacted: boolean;
  /** True when a person removed the connection and the host keeps a history it recorded into: its plugin no longer lists it, and a window lists it as removed, under `name`, until that history is cleared and no other connection has it. A window that lists the connection itself, because it was added again, draws it as listed. */
  readonly gone: boolean;
  /** What the connection was called when it was removed. Empty for a connection that was not, and for one the host knew no name of. */
  readonly name: string;
};

/** A person's choice to clear the history a connection recorded into. `also` names the other connections that were shown as sharing it: every one that has it, and no other, or the host refuses the choice and deletes nothing. */
export type GraphHistoryClearRequest = {
  /** The connection. A connection is required, and a resource is not allowed. */
  readonly target: GraphTarget;
  readonly also: readonly GraphHistoryCoveredConnection[];
};

/** Whether the host lost its record of the choices a person made about older details and of the clearings that were under way: it found the file unreadable, moved it aside and began another. It cannot know which clearing was under way, and does not hold histories closed on the chance, so a history that was being cleared is read as it was left. */
export type GraphHistoryRecordLoss = {
  /** The instant the host found the record unreadable and began a new one. Empty when it never did. */
  readonly unreadable: GraphHistoryInstant;
};

/**
 * What the host records of the labels and the facts of the resources of a type it follows, beyond what it records of every type: identity, incarnation,
 * revision and relationships. The plugin of the type decides it, and the host applies what the plugin declares from the next observation on.
 *
 * - `recorded`: the labels as the plugin declares them recordable, some of them by their key alone (see `GraphVersion.withheldLabels`), and the facts
 *   the plugin declares. A change of a fact it tracks makes a version. A fact it declares as last known is recorded with the version that another change
 *   makes: while the host goes on observing the type a change of such facts alone makes no version, and the first listing after it starts observing the type
 *   again (after a restart, a reconnect, recording turned off and on, or a change of the plugin's catalog) may make one for a resource whose last-known facts
 *   moved meanwhile.
 * - `undeclared`: the plugin does not declare which facts of the type to track, as a plugin built on an older SDK does not. Every fact is kept as last
 *   known (as above), so while the host goes on observing the type only a change of labels or of relationships makes a version, and the first listing after it
 *   starts observing the type again may make one for a change of facts alone.
 * - `sensitive`: the plugin declares the type sensitive. Its identity, incarnation, revision and relationships are recorded, and no label and no fact.
 */
export type GraphHistoryDetails = 'recorded' | 'undeclared' | 'sensitive';

/** What the host records of one connection whose recording is on, and what it leaves out. */
export type GraphHistoryRecording = {
  /** False while the connection is not connected: nothing is observed then. */
  readonly connected: boolean;
  /** True when the history has named the environment of the connection, which every read needs. */
  readonly environment: boolean;
  /** The instant the person chose to clear the history this connection records into, while it is being cleared and after; empty when none was chosen. A window that drew what it read from the history before this instant draws it no more: the history holds what was recorded since. While the history is being cleared `environment` is false. */
  readonly cleared?: GraphHistoryInstant;
  /** True while a person's choice to clear the history this connection records into is waiting or being done and the connection has no other history to read: `environment` is false then, and no kind of the connection is recorded, until the host has finished. Say it in place of "starting": the history is not starting, it is being cleared, and records again when it has been. A connection with another history that is not being cleared says `environment`, not this, and is read from that one. */
  readonly clearing?: boolean;
  readonly types: readonly GraphHistoryRecordedType[];
  /** The relationship types the plugin declares of which the host records no edge: selectors, and ones the plugin resolves itself. */
  readonly unrecordedRelationships: readonly string[];
};

/** What a call is about: a plugin, one of its connections and, for a call about one resource, the resource. */
export type GraphTarget = {
  readonly pluginID: string;
  readonly route: AccessRoute;
  readonly reference?: ResourceReference;
};

/**
 * A request that names no plugin and no connection asks about the history as a whole: leave `route` out. A route is decoded as a route of the host, which has a connection, so `{ connection: '' }` is refused as an invalid request before the
 * call is made; a request that names a plugin names its connection too.
 */
export type GraphHistoryInfoRequest = { readonly pluginID: string; readonly route?: AccessRoute };

/** Versions of one resource, newest first. */
export type GraphHistoryRequest = {
  readonly target: GraphTarget;
  readonly from?: GraphHistoryInstant;
  readonly to?: GraphHistoryInstant;
  /** The recorded facts to keep in each version, at most 16 names: a version holds those it has and no other. Empty keeps every recorded fact. A count takes none. */
  readonly attributes?: readonly string[];
  /** Count the versions of the window instead of listing them: exact up to 50,000, and at least that many past it. A count has no page, no limit and no cursor. */
  readonly count?: boolean;
  /** At most 1000 versions. The host's default applies when it is zero. */
  readonly limit?: number;
  readonly cursor?: string;
};

/**
 * The runs of the actions that touched resources of the populations of a connection, oldest first, in the order the history recorded them, a page at a time: `target` names the connection and no resource, and `units` narrow the read
 * to some types in some scopes (none reads every population of the connection that the caller may read). The window is the one of a read of changes: after `from` and up to `to`, by the instant of the recording; an empty `to` is
 * fixed by the first page. A unit the caller may not read answers as one that has no run.
 */
export type GraphPopulationRunsRequest = {
  readonly target: GraphTarget;
  readonly units?: readonly GraphUnit[];
  readonly from?: GraphHistoryInstant;
  readonly to?: GraphHistoryInstant;
  /** At most 200 runs. The host's default applies when it is zero. */
  readonly limit?: number;
  readonly cursor?: string;
  /** Require keyed run names and omit private details, even in a host window. */
  readonly trimRuns?: boolean;
};

/** Action runs for one exact resource incarnation, newest first, or populations of a connection, oldest first. Only the population form accepts units. */
export type GraphActionRunsRequest =
  | (GraphHistoryRequest & { readonly trimRuns?: boolean })
  | GraphPopulationRunsRequest;

/** One terminal action run, described in relation to the requested incarnation or the resources it touched in the requested populations. */
export type GraphActionRun = {
  /** Names a row, never a key to look up a record. Only a full host-window answer uses the Activity ID. A trimmed answer uses a keyed name stable across reads. */
  readonly runID: string;
  readonly actionID: string;
  readonly actorKind: 'person' | 'agent' | 'automation';
  /** An eight-character session or grant label, empty for a person or in a trimmed view. */
  readonly sessionLabel: string;
  /** Only the full view includes the evidence hash. A rollback names an independently admitted run only. In a trimmed view ofRun is a keyed name, like runID. */
  readonly origin?: ActionOrigin & { readonly evidenceHash?: string };
  readonly started: GraphHistoryInstant;
  readonly finished: GraphHistoryInstant;
  readonly outcome: 'succeeded' | 'failed' | 'cancelled' | 'denied' | 'unknown' | 'skipped';
  /** Empty in a run of a read of populations, which says it of each of its `links`. */
  readonly role: 'target' | 'affected' | '';
  /** The disposition of an affected resource. Empty for a target. */
  readonly disposition: '' | 'accepted' | 'uncertain';
  readonly incomplete: boolean;
  /** The resources of the populations asked about that the run touched, at most 32. Told only in a run of a read of populations. */
  readonly links?: readonly GraphWatchRunLink[];
};

/** A page of action runs. Continue with `next` until it is empty, even after a short or empty page. */
export type GraphActionRunsResult = {
  readonly runs: GraphActionRun[];
  readonly next: string;
  /** True when runID and ofRun are keyed names, not Activity identifiers. */
  readonly trimmed?: boolean;
  /** The instant the answer to a read of populations is complete up to: a window that follows the runs reads on from it. Empty for the runs of one resource, and when the history cannot say. */
  readonly settled?: GraphHistoryInstant;
  /** Set when the read cut a run's links or stopped scanning before the page was full. */
  readonly truncation?: GraphTruncation;
  /** The connections the read reached for and did not read, each with why. Empty when every one was read. */
  readonly skipped: readonly GraphSkipped[];
};

/** The resources around one resource, at one instant. */
export type GraphNeighbourhoodRequest = {
  readonly target: GraphTarget;
  /** Empty means now. */
  readonly at?: GraphHistoryInstant;
  /**
   * How far to follow the edges around the resource, at most 5 each. Each edge is followed in the sense of its
   * relationship, which reads from one resource to another whichever end the history stores it on: `down` follows it
   * from the resource it reads from to the one it reads to, and `up` the other way. From a pod, `up` reaches the
   * resources that own it and `down` the node it runs on; from a deployment, `down` reaches the pods it owns.
   */
  readonly up?: number;
  readonly down?: number;
  /** At most 64 relationships. Empty means all. */
  readonly relationships?: readonly string[];
  /** The recorded facts to return on each node, at most 16 names. Empty asks for none. */
  readonly attributes?: readonly string[];
  /** Also count the first hop around the resource, whatever depth the walk reaches and however many nodes it holds: see `GraphCounts`. */
  readonly counts?: boolean;
  /** Also count the first hop by the value of this recorded fact. Needs `counts`. */
  readonly countBy?: string;
  /** At most 250, the root included. */
  readonly maxNodes?: number;
  /** Which links that keys make the walk crosses, besides the edges that resources declare: the strong ones when it is left out, none for `off`, and the weak ones as well for `all`. A person turns `all` on. */
  readonly links?: GraphLinkMode;
};

/** Which of the links that keys make a read that follows links crosses: `strong`, the identity that one thing holds (the default); `off`, none; `all`, the weak ones as well, which are evidence and not proof and are marked "probably". */
export type GraphLinkMode = 'strong' | 'off' | 'all';

/** What a window is told of a resource that a link reaches and that the caller may not read: the plugin and the type, and nothing else. No name, no address, no value of a key, no count. */
export type GraphStub = { readonly plugin: string; readonly type: string };

/** The resources a rule would have linked and the read left out, because one reference joins at most 8 holders: counted once each, and only among the resources the caller may read. */
export type GraphLinkCut = { readonly rule: string; readonly count: number };

/** How much the host's live key index knows of one type of one connection: `cold`, no list has landed, so its links are not known yet, which is not that it has none; `listing`; `indexed`; `failed`, the last list failed and what is held is the last seen. */
export type GraphIndexState = 'cold' | 'listing' | 'indexed' | 'failed';

/** A type of a connection whose keys the live index does not know as of now: cold, being listed, failed, listed in part, or polled and so current only as of `listedAt`. Told for the types and connections the caller may read, and for no other. */
export type GraphIndexing = {
  readonly plugin: string;
  readonly connection: string;
  readonly type: string;
  readonly state: GraphIndexState;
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
export type GraphKeysLeft = {
  readonly plugin: string;
  readonly connection: string;
  readonly kind: string;
  readonly reason: string;
  readonly count: number;
};

/** References of a rule that match no holder the caller may read. A reference is counted, never named. */
export type GraphDangling = {
  readonly kind: string;
  readonly rule: string;
  readonly count: number;
};

/** A type the caller may read that the history does not record: a read of another instant than now left its live ends out. It names no resource. */
export type GraphLeftOut = {
  readonly plugin: string;
  readonly connection: string;
  readonly type: string;
};

/**
 * The resources of one type whose names begin with a prefix, as of an instant.
 *
 * It finds the resources that exist at the instant: one that was removed before it, or began after it, is not found, unless `includeRemoved` asks for the
 * removed resources too. Each match says whether it still exists now. The read is of one type of the connection, in one scope or in every scope the caller may read.
 */
export type GraphFindRequest = {
  /** The connection. A resource is not allowed. */
  readonly target: GraphTarget;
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
   * Also find the resources that were removed before the instant, each as its last state: see `GraphMatch`. The read then has to consider every resource of the scope that was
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
  readonly key?: GraphFindKey;
  /**
   * Finds holders of a value (an ARN, a DNS name, an address) in every non-sensitive kind that recognizes it.
   * Returns one page of admitted matches. An authenticated host window may also find current live holders on other connections.
   * Accepts a type, scope or prefix, but no name, labels, key, count or cursor.
   */
  readonly identifier?: string;
  /** The recorded facts to return on each match, at most 16 names. Empty asks for none. */
  readonly attributes?: readonly string[];
  /**
   * Count the resources of some types instead of listing them: one row for each connection and type that the caller may read, in the scope this request names (every scope the caller may read when it names none) and as of `at`. The request
   * then names the connection, a scope and an instant, and nothing else. The answer holds `counts` and no `matches`.
   */
  readonly count?: GraphFindCount;
};

/** A key a find looks for: its kind, its value before normalization or hashing and, for a reference, its relationship (at most 512 bytes of kind and relationship together, with no slash in the relationship). */
export type GraphFindKey = {
  readonly kind: string;
  readonly value: string;
  readonly relationship?: string;
};

/** Which way a path may cross the relationships it follows: `down` crosses each in the sense it reads in (a path from an owner reaches what it owns, and one from what is owned does not reach its owner), and `any` crosses either way. */
export type GraphPathDirection = 'down' | 'any';

/**
 * The shortest chain of relationships between two resources, as of an instant: the fewest relationships that lead from one to the other, which the resources declared and, for a window of the host, the links that keys make (`links`). The two
 * resources are read through one connection: they name the same plugin and the same connection, unless the read follows links, when the second may be of another connection that the caller may read.
 */
export type GraphPathRequest = {
  /** The two resources: each names its plugin, its connection and the resource. */
  readonly from: GraphTarget;
  readonly to: GraphTarget;
  /** Required. */
  readonly direction: GraphPathDirection;
  /** Empty means now. */
  readonly at?: GraphHistoryInstant;
  /** At most 6: the host's bound, which applies when it is zero. */
  readonly hops?: number;
  /** At most 64 relationships. Empty means all. */
  readonly relationships?: readonly string[];
  /** Which of the links that keys make the path crosses, besides the relationships that resources declare: the strong ones when it is left out, none for `off`, and the weak ones as well for `all`. Only a window of the host follows them. */
  readonly links?: GraphLinkMode;
};

/**
 * The shortest chain of relationships between two resources, or the news that the search found none. `found` is false when no chain of at most the hops that were asked for exists: it is not shown not to exist unless `truncation` is empty. A path from a resource to itself holds that resource alone. `nodes[i]` and
 * `nodes[i + 1]` are joined by `edges[i]`, which reads from its `source` to its `target` in the sense of its relationship, whichever way the path crossed it. The `depth` of a node is the number of edges crossed to reach it.
 */
export type GraphPath = {
  readonly found: boolean;
  readonly nodes: readonly GraphNode[];
  readonly edges: readonly GraphEdge[];
  readonly coverage: GraphCoverage;
  readonly truncation: GraphTruncation;
  /** The instant this answer is complete up to, when the history can say. See `GraphNeighbourhood.settled`. */
  readonly settled?: GraphHistoryInstant;
};

/** Whether two resources are related, and how: the chain of relationships that joins them, and the origin, the relationship, the sense and the interval of each. */
export type GraphExplainRequest = {
  /** The two resources: each names its plugin, its connection and the resource. They are read through one connection. Neither is the one a relationship reads from: a chain is crossed either way. */
  readonly from: GraphTarget;
  readonly to: GraphTarget;
  /** Empty means now. */
  readonly at?: GraphHistoryInstant;
  /** How many relationships the chain may cross, at most 6. One when it is zero: whether the two are related directly. */
  readonly hops?: number;
  /**
   * Which of the links that keys make the chain crosses, as `GraphPathRequest.links` says it; a read that follows them answers `keys`, and the second resource may be of another connection that the caller may read. The strong ones when it is left out,
   * none for `off`, and the weak ones as well for `all`.
   */
  readonly links?: GraphLinkMode;
};

/**
 * Why two resources are not shown to be related. `outOfReach`: one of the two is not read by the caller or nothing of it was ever recorded, which the answer never tells apart: word it as a resource that was not recorded. `notRecorded`: the history cannot say,
 * because a population that the answer rests on was not observed at the instant, the instant lies before the history of one, or the connection is not reading the type of one just now. `unrelated`: both were recorded and observed, and no chain of
 * the relationships that resources declared joins them within the hops that were asked for; the truncation says when a longer chain may exist.
 */
export type GraphExplainReason = 'outOfReach' | 'notRecorded' | 'unrelated';

/** What an explanation that follows links found of the keys of two resources: `matched`, a rule joined them by a key; `noKey`, the resource at `end` holds no key that a rule joins; `noMatch`, no reference of one holds a value that the other holds; `noRule`, both hold a value of `kind` that no rule joins; `cold`, the index does not know the keys of the type of `end` yet, which is not that it has none. */
export type GraphKeyReasonKind = 'matched' | 'noKey' | 'noMatch' | 'noRule' | 'cold';

/** Which of the two resources of an explanation a reason is about. */
export type GraphKeyEnd = 'from' | 'to';

/** One thing that the keys say of two resources that an explanation follows links between. It names no resource, and holds no value of a kind that the host stores as a hash. */
export type GraphKeyReason = {
  readonly reason: GraphKeyReasonKind;
  /** The resource the reason is about, left out when it is about both. */
  readonly end?: GraphKeyEnd;
  /** The kind of key the reason is about, left out when it is about none. */
  readonly kind?: string;
  /** For a match: the rule that joined the two and how sure it is. */
  readonly rule?: string;
  readonly strength?: string;
  /** For a match of a kind whose values a window may be told: the value that both hold. */
  readonly value?: string;
};

/** Whether two resources are related. When they are, `nodes` and `edges` are the chain, as a path holds it; when they are not, `reason` says why and both lists are empty. */
export type GraphExplanation = {
  readonly related: boolean;
  /** Left out when the two are related. */
  readonly reason?: GraphExplainReason;
  readonly nodes: readonly GraphNode[];
  readonly edges: readonly GraphEdge[];
  /** What the keys of the two resources say, for a read that follows links: the keys that joined the links of the chain and, when the two are not related and the read is of now, why no key links them. Left out for every other read. */
  readonly keys?: readonly GraphKeyReason[];
  readonly coverage: GraphCoverage;
  readonly truncation: GraphTruncation;
  /** The instant this answer is complete up to, when the history can say. Left out when the answer is `outOfReach`. */
  readonly settled?: GraphHistoryInstant;
};

/**
 * What differs between the state of one resource and its neighbours at one instant and their state at a later one: the net of the changes between them, as the entries of `GraphChanges` (it has no page after it, and `next` is empty). A resource is `added`
 * when it exists at the later instant and did not at the earlier, `removed` when it existed at the earlier and does not at the later, and `modified` when it exists at both and differs; a relationship is added or removed by the same measure. What began and ended in
 * between is in no entry, and nor is what changed and changed back. The neighbours are those of the resource at either instant. With `runs`, the answer includes up to 200 action runs, oldest first. `runTruncation` reports cuts separately.
 */
export type GraphDiffRequest = {
  /** The connection and the resource. The resource is required. */
  readonly target: GraphTarget;
  /** How far to follow the edges around the resource, as a neighbourhood follows them. At most 5 each; zero and zero is the resource alone. */
  readonly up?: number;
  readonly down?: number;
  /** At most 64 relationships. Empty means all. */
  readonly relationships?: readonly string[];
  /** The earlier instant. Required, and before `to`. */
  readonly from: GraphHistoryInstant;
  /** The later instant. Empty means now. */
  readonly to?: GraphHistoryInstant;
  /** Which of the links that keys make the diff follows: the strong ones when it is left out, none for `off`, and the weak ones as well for `all`. A link is added or removed as an edge is, and a resource that is live only has no history, so `coverage.left` names the types whose links were left out. */
  readonly links?: GraphLinkMode;
  /** Include runs that touched the resource or an admitted neighbour. Off by default. */
  readonly runs?: boolean;
  /** Require keyed run names and omit private details, even in a host window. */
  readonly trimRuns?: boolean;
};

/**
 * What changed among one resource and its neighbours in a window.
 *
 * The scope is the resource of `target` and the resources around it, followed as a neighbourhood follows them. In time it
 * is the union of the neighbourhood as it was at the start of the window and as it was at its end: a resource that was
 * linked to the target only inside the window, and is no longer linked at its end, is in neither, so its changes may be
 * missing. A view that shows the result says so. No whole type and no whole connection is a scope.
 */
export type GraphChangesRequest = {
  /** The connection and the resource. The resource is required. */
  readonly target: GraphTarget;
  /** How far to follow the edges around the resource, as a neighbourhood follows them: each edge in the sense of its relationship (see `GraphNeighbourhoodRequest`). At most 5 each; zero and zero is the resource alone. */
  readonly up?: number;
  readonly down?: number;
  /** At most 64 relationships. Empty means all. */
  readonly relationships?: readonly string[];
  readonly from?: GraphHistoryInstant;
  readonly to?: GraphHistoryInstant;
  /**
   * Which of the links that keys make the window follows (`strong` when left out, `off`, or `all` for the weak links as well). A link opens and closes in the window as an edge does, and an edge change of the origin `keys` says what made it
   * (`via`: the kind, the rule, its strength and the kind of the second key, never a value). A resource that is live only has no history, so its links are left out of a window, and `coverage.left` names the types that were.
   */
  readonly links?: GraphLinkMode;
  /** Include action runs for the resources of the read. Off by default. */
  readonly runs?: boolean;
  /** Require keyed run names and omit private details, even in a host window. */
  readonly trimRuns?: boolean;
  /** At most 1000 entries, nodes and edges together, and at most 200 runs when requested. */
  readonly limit?: number;
  readonly cursor?: string;
};

/**
 * What changed in the populations that the caller may read of some connections, in a window, as a watch of them names its scope: `connections`, each narrowed to some of its types when it names any, and every connection the caller may
 * read when it names none. It names no resource. When requested, action runs come with the changes, in the same order.
 */
export type GraphPopulationChangesRequest = {
  readonly connections?: readonly GraphWatchConnection[];
  readonly from?: GraphHistoryInstant;
  readonly to?: GraphHistoryInstant;
  /** Include action runs for the resources of the read. Off by default. */
  readonly runs?: boolean;
  /** Require keyed run names and omit private details, even in a host window. */
  readonly trimRuns?: boolean;
  /** At most 1000 entries, nodes and edges together, and at most 200 runs when requested. */
  readonly limit?: number;
  readonly cursor?: string;
};

/** A read of changes: around one resource (`GraphChangesRequest`) or of populations. A request is one of the two. */
export type GraphChangesReadRequest = GraphChangesRequest | GraphPopulationChangesRequest;

/** A population of a connection: the resources of one type in one scope. */
export type GraphUnit = {
  readonly type: string;
  /** The identity dimensions of the resources, as their addresses have them. Empty means every scope of the type. */
  readonly scope?: readonly ScopeEntry[];
};

/**
 * Since when, and when not, populations of a connection were observed.
 *
 * With `units` the answer is about exactly those, and holds an entry for each that was ever observed, however long ago;
 * a unit the caller may not read is not found. Without them it discovers what is observed now: the populations that are
 * being observed or hold a resource that is live, all of them or, with `type`, those of one type. A population that was
 * observed only in the past is found only when it is named.
 */
export type GraphCoverageRequest = {
  readonly target: GraphTarget;
  /** At most 256. Empty asks to discover. */
  readonly units?: readonly GraphUnit[];
  /** Limits discovery to one resource type. Refused together with `units`. */
  readonly type?: string;
  readonly from?: GraphHistoryInstant;
  readonly to?: GraphHistoryInstant;
};

/** One read-only statement, run over what the caller may read. */
export type GraphStatementRequest = {
  readonly target: GraphTarget;
  /** At most 16 KiB. */
  readonly text: string;
  /** A JSON object of at most 16 KiB. */
  readonly params?: unknown;
  /**
   * The instant the statement reads as of, and now when empty. It is a parameter of the request: the host never edits the text of a statement to apply it. A statement whose
   * text says `AS OF` reads as of that instant instead, and one that reads a window has no instant to apply; the answer's meta says which instant it is as of.
   */
  readonly at?: GraphHistoryInstant;
  /**
   * Asks for the plan of the statement instead of its rows, with what the plan may cost and the budget of the caller to set it against. It reads nothing of the history, and is answered whatever the plan costs: a statement
   * that is run is refused (`RESOURCE_LIMIT`) when its plan costs more than the budget allows.
   */
  readonly explain?: boolean;
  /** At most 10000. 1000 when zero. It is part of what the plan costs: a caller whose budget allows fewer rows asks for no more than that. */
  readonly maxRows?: number;
  /** Opt in to strong key links (`strong`) or weak ones too (`all`). Defaults to `off`. A named connection limits the plan and run to that connection. Omit it to cross connections. Only authenticated host windows can opt in, over populations they may read whole. */
  readonly links?: GraphLinkMode;
};

/** What the history of a connection holds; with `type`, also which types can link to that type of it, which needs `target` to name the connection. */
export type GraphCatalogRequest = { readonly target: GraphTarget; readonly type?: string };

/**
 * A recorded resource, named the way the host names every resource, with the current authority of its connection.
 *
 * `addressKey` is the host's canonical key of the resource's address, the value a live record of the same resource carries as `HostRecord.addressKey`: draw the
 * visual the host assigns to this very resource with `resourceVisualKey(addressKey)`, and compare resources by it, and never build one. The host computes it for a
 * resource that no longer exists as for one that does. It holds no visual for a resource that is gone, so the visual store answers the default of its type for
 * the key, and a view that opens the resource live may find nothing: decide from the `state` of the answer that gave the resource.
 *
 * `reference` is present in the resource of every node that has no `stub`. The hub leaves it out of the resource of a stub, which holds the plugin alone, so a reader checks `stub` before it reads a reference: the type does not say it, and `src/graph/model.test.ts`
 * names the difference between this type and the hub's.
 */
export type GraphResource = {
  readonly pluginID: string;
  readonly route: AccessRoute;
  readonly reference: ResourceReference;
  readonly addressKey: string;
  /** What a caller that reads through handles opens the resource with: the host sets it for a plugin, and for the rows of a contribution. */
  readonly handle?: string;
};

/** A population: the resources of one type in one scope. */
export type GraphPopulation = { readonly type: string; readonly scope: string };

/** Which bound cut an answer. */
export type GraphCause = 'depth' | 'nodes' | 'edges' | 'fanOut' | 'rows' | 'scan';

export type GraphTruncation = {
  readonly truncated: boolean;
  readonly causes: readonly GraphCause[];
};

/** Why a read did not read a connection it reached for: the host does not have it open, it is not being read just now (ask again), nothing is recorded of it, the caller may not read it, or the read had reached its caps. */
export type GraphSkipReason =
  | 'notConnected'
  | 'notObserved'
  | 'neverRecorded'
  | 'notPermitted'
  | 'capped';

/** A connection a read did not read, and why. An answer that names one is not the whole of what the caller may read. */
export type GraphSkipped = {
  readonly plugin: string;
  readonly connection: string;
  readonly reason: GraphSkipReason;
};

/**
 * How far to trust an answer. Unknown is never drawn as unchanged: a population that was not observed is named here,
 * and a read that reaches before the history starts says so instead of failing.
 */
export type GraphCoverage = {
  readonly partial: boolean;
  readonly unobserved: readonly GraphPopulation[];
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
  readonly skipped: readonly GraphSkipped[];
  /**
   * The types of the connection that can hold the relationships a neighbourhood asked for into its resource, and that the connection is not reading, each with why: what such a type holds of the resource is missing from the answer, and nothing else in
   * it says so. Left out by every read but a neighbourhood, and by a neighbourhood that has none.
   */
  readonly unread?: readonly GraphUnread[];
  /** The types of the connections the caller may read whose keys the live index does not know as of now, each with when it was listed: a link such a type would make is missing from a read that follows links. Left out when there is none. */
  readonly indexing?: readonly GraphIndexing[];
  /** How many there were before the cap on `indexing`, left out when they all are listed. */
  readonly indexingTotal?: number;
  /** The types of which the host knows every resource of a connection that bears a key, for each connection that holds a resource of the answer with something `unanswered`. A type that is not here is one of which that is not known. */
  readonly listed?: readonly GraphListed[];
  /** Omissions attributable to resources the caller may read. Unverified connection totals are withheld. */
  readonly keysLeft?: readonly GraphKeysLeft[];
  /** The references of the resources of a neighbourhood that match no holder the caller may read, by rule. Left out when there is none. */
  readonly dangling?: readonly GraphDangling[];
  /** The types the caller may read that the history does not record, whose links a read of another instant than now left out. Left out when there is none. */
  readonly left?: readonly GraphLeftOut[];
  /** The person records no resource history, or this build has none, so that the links that keys make are not followed: what a contributor is told it is linked to lacks them, and asking again does not bring them. Left out otherwise. */
  readonly historyOff?: boolean;
};

/** Why a type that can hold a relationship is not read: `pending`, it is not read yet or not just now, and asking again may help; `refused`, the plugin refused to list it for the connection, and asking again does not. */
export type GraphUnreadReason = 'pending' | 'refused';

/** A type of a connection that can hold a relationship into the resource of a neighbourhood and is not read, and why. It names no scope: a type that is not read is not read in any. */
export type GraphUnread = {
  readonly connection: string;
  readonly type: string;
  readonly reason: GraphUnreadReason;
};

/**
 * Whether a resource still exists. A window never offers a live link to a resource that is gone. For a node that is `unresolved` there is no state that was returned, so the name is
 * compared with nothing: `live` when something of that name exists now and `removed` when nothing does, never `historical`.
 */
export type GraphHistoryNodeState = 'live' | 'historical' | 'removed';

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
export type GraphNode = {
  readonly resource: GraphResource;
  /** Edges from the root, followed in the sense of their relationships: negative for the nodes reached by `up`, positive for the ones reached by `down`. */
  readonly depth: number;
  readonly state: GraphHistoryNodeState;
  /**
   * True when the history holds no state of the resource at the instant that was read, and the resource is in the answer only because a relationship names it: it was never listed, or not yet
   * listed then. Draw it as a resource that a relationship refers to and the history has not recorded, and offer no history of it at that instant.
   */
  readonly unresolved: boolean;
  /** Set on a node that stands for a resource that a link reaches and the caller may not read: the plugin and the type, and nothing else. Its `resource` holds the plugin alone, and the node stands for no resource of the caller's. */
  readonly stub?: GraphStub;
  /**
   * The relationships that begin at the resource by a key it refers to, whose every value is held by no resource of any open connection. It names no value. Set only in a read of now that follows links, for a resource whose
   * links the walk follows, and only where that is known.
   */
  readonly unanswered?: readonly string[];
  /**
   * The recorded facts that the request named, as they were recorded in the state that was read: a fact the resource does not hold is absent, never null, and a resource that holds none of them holds an empty object. Left out when the request
   * named none, and from the answer of a connection that has no recorded history, which is walked live.
   */
  readonly attributes?: GraphFacts;
  /**
   * The open findings on the resource: how many, and the highest step of the severity scale among them, with no identity or evidence of any. The host adds it only to an admitted live neighbourhood for the person's own window. Absence says nothing about
   * whether the resource has been checked.
   */
  readonly findings?: GraphFindings | null;
};

/** The types of a connection that were listed whole, in every scope, and lately enough to be trusted, sorted. */
export type GraphListed = {
  readonly plugin: string;
  readonly connection: string;
  readonly types: readonly string[];
};

/** The count of confirmed open findings on a resource and its parts, and the highest effective step of the severity scale among them. */
export type GraphFindings = { readonly count: number; readonly severity: string };

/** A relationship between two nodes of a neighbourhood, as it was recorded or, for a connection that has no recorded history, as the connection shows it now. `source` and `target` index `nodes`. */
export type GraphEdge = {
  readonly source: number;
  readonly target: number;
  readonly type: string;
  readonly label: string;
  readonly from: GraphHistoryInstant;
  readonly to: GraphHistoryInstant;
  /** The sense the relationship was stored in. An edge of the `inverse` sense is returned with its ends swapped, so that every edge reads from `source` to `target`; one of the `symmetric` sense keeps the order it was stored in. The host always sets it: it is optional here because the type predates it. */
  readonly sense?: GraphSense;
  /** Where the edge came from. `live`: the history holds nothing of the connection, a walk of it read the edge as it is now, and `from` and `to` are empty. The host always sets it: it is optional here because the type predates it. */
  readonly origin?: GraphOrigin;
  /** What joined the two ends of an edge that keys made. Set only for the `keys` origin. */
  readonly via?: GraphVia;
  /** True on an edge that a rule of holders made between two resources that disagree on another exclusive key: neither is hidden. Left out of every other edge. */
  readonly conflict?: boolean;
  /**
   * The facts of the edge, as they were recorded with it: at most 8 facts in at most 512 bytes, such as the path a resource is mounted at. Two edges between the same resources that differ in them alone are two edges, and a change of them is an
   * edge that ended and one that began. Left out of an edge that was recorded with none, of an edge that keys made, of the edges of a connection that has no recorded history (they are walked live), and of every edge that a read of changes tells.
   */
  readonly attributes?: GraphFacts;
};

/** The resources around one resource and the edges between them. The first node is the resource that was asked about. */
export type GraphNeighbourhood = {
  readonly nodes: readonly GraphNode[];
  readonly edges: readonly GraphEdge[];
  /** The resources a rule would have linked that the read left out, by rule: one reference joins at most 8 holders. Left out when none was. */
  readonly linkCuts?: readonly GraphLinkCut[];
  /** The first hop around the resource, counted, when the request asked for it and the resource has a state at the instant read. A count that a bound stopped is named in `truncation`. Left out of the answer of a connection that has no recorded history. */
  readonly counts?: GraphCounts;
  readonly coverage: GraphCoverage;
  readonly truncation: GraphTruncation;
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
export type GraphMatch = {
  readonly resource: GraphResource;
  readonly state: GraphHistoryNodeState;
  /** True when the resource did not exist at the instant that was read. Only a find that asked for the removed resources has such a match. */
  readonly removed: boolean;
  /** When the last state of a removed resource ended, as the host noticed it: at or before the instant that was read. Empty when `removed` is false. */
  readonly removedAt: GraphHistoryInstant;
  /** As `GraphNodeChange.atGap` says of a change: the resource was removed after `removedGap` and no later than `removedAt`. Empty when the host saw the removal, and when `removed` is false. */
  readonly removedGap: GraphHistoryInstant;
  /** The recorded facts that the request named, as the matching state held them. Left out when the request named none. */
  readonly attributes?: GraphFacts;
};

/**
 * A page of the resources a find matched, in ascending order of scope and then name, byte for byte. `next` is the cursor of the next page, empty on the last. A
 * page may hold fewer matches than its limit, or none, and still have a `next`, when the bound on the work of the read ended it (`truncation` names `scan`): an
 * empty page is not the end of the list. A find that asked for the removed resources of a history that the retention has trimmed has `coverage.beforeHistoryStart`: the resources
 * that were removed before `coverage.historyStart` are not found, whether or not there were any.
 */
export type GraphMatches = {
  readonly matches: readonly GraphMatch[];
  /** One row for each connection and type that a find that counts was asked for, in the order of the connections and then of the types. Left out of every other answer. */
  readonly counts?: readonly GraphCountRow[];
  readonly next: string;
  readonly coverage: GraphCoverage;
  readonly truncation: GraphTruncation;
  /**
   * The instant this answer is complete up to, for the populations the caller may read: a read of an instant at or before it is final, and a window that keeps reading on the host's signal stops when what it shows is not later than the
   * `settled` of what it holds. It is not the clock: how far behind the clock it is says how long the history holds changes. Empty when the history cannot say, and then a window claims nothing of how complete the answer is. It belongs to one answer: never carry it to a read of another list.
   */
  readonly settled?: GraphHistoryInstant;
};

export type GraphChangeKind = 'added' | 'removed' | 'modified';

export type GraphNodeChange = {
  readonly kind: GraphChangeKind;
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
  readonly resource: GraphResource;
  /**
   * How far the resource is from the resource the read is about, as `GraphNode.depth` says it of a node: negative for a resource that `up` reaches, positive for one that `down` reaches, zero for the resource itself, and for every change of a feed (a watch's
   * delta), which has no root. A resource that the two walks of a window both reach is at the nearer of its two distances. The host always sets it: it is optional here because the type predates it.
   */
  readonly depth?: number;
};

export type GraphEdgeChange = {
  readonly kind: GraphChangeKind;
  readonly at: GraphHistoryInstant;
  /** As `GraphNodeChange.atGap`, for the resource that holds the relationship in the history: `source` or `target`, according to the sense of the relationship. */
  readonly atGap: GraphHistoryInstant;
  readonly source: GraphResource;
  readonly target: GraphResource;
  readonly type: string;
  readonly label: string;
  /** The sense the relationship was stored in, as `GraphEdge.sense`: an edge of the `inverse` sense is returned with its ends swapped. The host always sets it: it is optional here because the type predates it. */
  readonly sense?: GraphSense;
  /** Where the change came from: `stored`, a resource declared the relationship, or `keys`, a link that keys made, which a read that follows links returns with the edges that resources declare. The host always sets it: it is optional here because the type predates it. */
  readonly origin?: GraphOrigin;
  /** What joined the two ends of a link that keys made, and never a value that a window may not be told. Set only for the `keys` origin. */
  readonly via?: GraphVia;
  /** The distance of the nearer of the two ends, as `GraphNodeChange.depth` says it of a resource, with the sign of that end. The host always sets it: it is optional here because the type predates it. */
  readonly depth?: number;
};

/**
 * An action run in the window of a read of changes: the run as a watch tells it, and `at`, the instant the history recorded it at, in the clock that the changes are stamped with. At one instant the changes of resources come first, then the changes of
 * relationships (those that resources declare, then those that keys make), then the runs by `runID`. A run of a read around one resource tells the resources of its neighbourhood that it touched, as far as the caller may read them, and no others.
 */
export type GraphChangeRun = GraphWatchRunChange & { readonly at: GraphHistoryInstant };

/**
 * A page of changes in order of time. `next` is the cursor of the next page, empty on the last. A page is a stretch of the order of the window: every entry of `nodes`, `edges` and `runs` of a page comes before every entry of the page
 * after it, by instant and, at one instant, the changes of resources, then the changes of relationships, then the runs. A page of runs alone has no changes to say what they cover, so its `coverage` is that of no changes.
 */
export type GraphChanges = {
  readonly nodes: readonly GraphNodeChange[];
  readonly edges: readonly GraphEdgeChange[];
  /** The runs of actions that touched what the changes are of, when requested. */
  readonly runs?: readonly GraphChangeRun[];
  /** A cut of the runs or their links, never a cut of the changes. Follow `next` even after an empty scan page. */
  readonly runTruncation?: GraphTruncation;
  readonly next: string;
  readonly coverage: GraphCoverage;
  readonly truncation: GraphTruncation;
  /**
   * The instant this answer is complete up to, for the populations the caller may read: a read of an instant at or before it is final, and a window that keeps reading on the host's signal stops when what it shows is not later than the
   * `settled` of what it holds. It is not the clock: how far behind the clock it is says how long the history holds changes. Empty when the history cannot say, and then a window claims nothing of how complete the answer is. It belongs to one answer: never carry it to a read of another list.
   */
  readonly settled?: GraphHistoryInstant;
};

/** Which way a relationship reads between the two ends of an edge, as the history stored it. An edge of the `inverse` sense is returned with its ends swapped, so that it reads from `source` to `target`. */
export type GraphSense = 'forward' | 'inverse' | 'symmetric';

/** Where an edge came from: `stored`, a resource declared it and the history recorded it; `keys`, keys made it, and `via` says which rule joined which kind of key; or `live`, a walk of a connection the history holds nothing of read it as it is now. */
export type GraphOrigin = 'stored' | 'keys' | 'live';

/** The second key of a link that a rule of a pair made. `value` is empty for a kind whose values a window is never told. */
export type GraphViaKey = { readonly kind: string; readonly value: string };

/**
 * What joined the two ends of an edge that keys made: the kind of the key, the rule and how sure it is (`weak` is marked "probably"). `value` is empty for a kind of a sensitive value and for a link the host joined from the live index of a
 * resource it holds no key text of: a digest of a value is held, not the value. `with` is the second key of a link that a rule of a pair made.
 */
export type GraphVia = {
  readonly kind: string;
  readonly value: string;
  readonly rule: string;
  readonly strength: string;
  readonly with?: GraphViaKey;
};

/** One connection a watch follows, narrowed to some of its resource types when it names any (a watch of the hub). */
export type GraphWatchConnection = {
  readonly pluginID: string;
  readonly connection: string;
  readonly types?: readonly string[];
};

/** The neighbourhood of one resource, as the typed read of changes follows it. */
export type GraphWatchRoot = {
  /** The connection and the resource, which is required. */
  readonly target: GraphTarget;
  /** How far to follow the edges around the resource, in each direction. */
  readonly up?: number;
  readonly down?: number;
  /** Limits the edges followed. Empty follows every relationship. */
  readonly relationships?: readonly string[];
  /** The neighbourhood crosses the links that keys make, so that a change of a key of a resource of another plugin is the opening or the closing of a link. */
  readonly links?: boolean;
};

/**
 * What a watch follows of the graph: the populations that the window may read of some connections, as its reach changes, or, with a `root`, the neighbourhood of one resource within what the window may read of the connections the root and these
 * name. A watch that names no connection and no root follows every connection the window may read.
 */
export type GraphWatchChanges = {
  readonly connections?: readonly GraphWatchConnection[];
  readonly root?: GraphWatchRoot;
};

/** The connection whose recording and record a watch follows. Naming none (both empty) follows every connection the window may read, as the Settings pages do: it never carries data. */
export type GraphWatchState = { readonly pluginID: string; readonly connection: string };

/** A key that a resource began to carry or stopped carrying. The value of the key is not told: a window learns that a resource gained or lost a key of a kind, which is enough to read again. */
export type GraphWatchKeyChange = {
  readonly kind: GraphChangeKind;
  readonly at: GraphHistoryInstant;
  readonly atGap: GraphHistoryInstant;
  readonly resource: GraphResource;
  readonly keyKind: string;
  /** The relationship under which the resource refers to the value of the key, empty when it holds it. */
  readonly relationship: string;
};

/** A change of a relationship, as a watch tells it. */
export type GraphWatchEdgeChange = {
  readonly kind: GraphChangeKind;
  readonly at: GraphHistoryInstant;
  readonly atGap: GraphHistoryInstant;
  readonly source: GraphResource;
  readonly target: GraphResource;
  readonly type: string;
  readonly label: string;
  readonly sense: GraphSense;
  readonly origin: GraphOrigin;
  /** Set only on an edge that keys made. */
  readonly via?: GraphVia;
  /** Zero: a feed has no root. See `GraphNodeChange.depth`. The host always sets it: it is optional here because the type predates it. */
  readonly depth?: number;
};

/** A resource of a watch that an action run touched: `target`, the resource the run was meant for, or `affected`, evidence that the run changed it. */
export type GraphWatchRunLink = {
  readonly resource: GraphResource;
  readonly role: 'target' | 'affected';
  readonly disposition: string;
};

/**
 * An action run that touched resources a watch follows: the second kind of change. What it says of the session that made it is for a person at a window of the host: `sessionLabel` is empty for any other
 * caller.
 */
export type GraphWatchRunChange = {
  readonly runID: string;
  readonly actionID: string;
  readonly actorKind: string;
  readonly sessionLabel: string;
  readonly started: GraphHistoryInstant;
  readonly finished: GraphHistoryInstant;
  readonly outcome: string;
  readonly incomplete: boolean;
  readonly links: readonly GraphWatchRunLink[];
};

/**
 * Why a watcher must read again what it follows and not apply a delta: `reach`, what the window may read of the connections changed; `expired`, history it may hold was deleted, redacted or compacted, or the cursor is from before the history
 * starts; `cleared`, a person cleared the history of an environment the watch reads; `rules`, the rules that join keys changed; `overflow`, more was committed at once than the host can name; `unavailable`, the history became unavailable or came back;
 * `links`, the host's live key index changed what it holds of a connection the watch reads, in keys of a kind that a link the watch follows is joined through, or how far it knows a list, so that links that no history holds opened or closed;
 * `live`, what the host reads beside the history changed and no history holds it: a population that the history does not record, and that the watch names, changed in the source the host keeps open for it, or the open findings of a node that the watch follows changed.
 */
export type GraphWatchResetCause =
  | 'reach'
  | 'expired'
  | 'cleared'
  | 'rules'
  | 'overflow'
  | 'unavailable'
  | 'links'
  | 'live';

/** A reset says that the watcher's picture of what it follows may be stale. The delta holds no changes, and its cursor is where the watch goes on. */
export type GraphWatchReset = {
  readonly cause: GraphWatchResetCause;
  /** The connections the watch reads now: the ones to read again. It never names an environment. */
  readonly connections: readonly { readonly plugin: string; readonly connection: string }[];
};

/** What a watch said of the state of a connection since it was last read: `recording`, what `Info` says of it changed, and `record`, what the host's record says of it changed. */
export type GraphWatchStateFlags = { readonly recording: boolean; readonly record: boolean };

/**
 * What changed in what a watch follows since the cursor a read was given (a read of a watch): at most one page, in the reach of the window at the moment of the read. `cursor` is where to read from next, and `more` says that the window
 * has another page, which the next read returns. A delta that has a `reset` holds no changes.
 */
export type GraphWatchDelta = {
  readonly cursor: string;
  readonly more: boolean;
  readonly settled?: GraphHistoryInstant;
  readonly coverage: GraphCoverage;
  readonly truncation: GraphTruncation;
  readonly nodes: readonly GraphNodeChange[];
  readonly edges: readonly GraphWatchEdgeChange[];
  readonly keys: readonly GraphWatchKeyChange[];
  readonly runs: readonly GraphWatchRunChange[];
  readonly reset?: GraphWatchReset;
  readonly state: GraphWatchStateFlags;
};

/** Why a watch no longer exists: `room`, a newer page load needed room; `retired`, its window was retired; `replaced`, another object now holds its root's address. */
export type GraphWatchEndCause = 'room' | 'retired' | 'replaced';

/**
 * What the host tells a window of a watch, with the `resource/graph-watch/changed` event. It carries no data and never will: no instant, no count, no resource and no population. The window reads the delta with
 * a read of the watch. A flag that is false is left out.
 *
 * A native window is told by its own: the token of the watch and which of its parts have something to read. The page of a browser cannot be addressed, and an event reaches every page: it is told a nudge with nothing in it, no token
 * and no flag, which says only that something a page watches may have changed. Read every watch the page holds with `WatchNext`; a watch that ended answers as an unknown token does.
 */
export type GraphWatchNudge = {
  /** The watch the nudge is for. It is left out in the nudge that reaches every page. */
  readonly token?: string;
  /** The changes part has something to read. */
  readonly data?: boolean;
  /** The state part has something to read: what `Info` says of the connection, or what the host's record says of it. */
  readonly recording?: boolean;
  readonly record?: boolean;
  /** The watch no longer exists, and why. */
  readonly ended?: GraphWatchEndCause;
};

/** Why a version of a resource ended. A version that is still current has none. */
export type GraphEndReason = '' | 'changed' | 'removed' | 'recreated' | 'absent';

export type GraphVersion = {
  /** When the host noticed the version begin. */
  readonly from: GraphHistoryInstant;
  /** The start of the gap in which the version began, as `GraphNodeChange.atGap` says of a change: it began after `fromGap` and no later than `from`. Empty when the host saw it begin. */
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
  readonly endReason: GraphEndReason;
  readonly sourceRevision: string;
  readonly eventTime: GraphHistoryInstant;
  readonly endEventTime: GraphHistoryInstant;
};

/** A page of the versions of one resource, newest first. */
export type GraphHistoryResult = {
  readonly versions: readonly GraphVersion[];
  /** How many versions the resource has in the window, for a request that counts: `versions` is then empty. Left out of every other answer. */
  readonly count?: GraphCount;
  readonly next: string;
  readonly coverage: GraphCoverage;
  readonly truncation: GraphTruncation;
  /**
   * The instant this answer is complete up to, for the populations the caller may read: a read of an instant at or before it is final, and a window that keeps reading on the host's signal stops when what it shows is not later than the
   * `settled` of what it holds. It is not the clock: how far behind the clock it is says how long the history holds changes. Empty when the history cannot say, and then a window claims nothing of how complete the answer is. It belongs to one answer: never carry it to a read of another list.
   */
  readonly settled?: GraphHistoryInstant;
};

/** The recorded facts of a resource that a read named: a JSON object, holding only those names. */
export type GraphFacts = Readonly<Record<string, unknown>>;

/**
 * A number the history counted. `n` is exact unless `atLeast` is set: then a bound stopped the count and there are `n` or more. There is no other word for a number the history did not reach, and never "about". An answer that holds a count
 * that a bound stopped names the bound in its `truncation` (`scan`), and a resource the caller may not read is never counted, so it never decides which of the two a count is.
 */
export type GraphCount = { readonly n: number; readonly atLeast: boolean };

/** Which way a walk went to reach what a count holds: `down` followed the relationship in the sense it reads in, `up` against it. */
export type GraphCountDirection = 'down' | 'up';

/** The resources of one type that a walk reached by one relationship, in one direction: each resource is counted once, by the last step of the shortest walk to it, and down wins a tie with up. */
export type GraphRelationshipCount = {
  readonly relationship: string;
  readonly sense: GraphSense;
  readonly direction: GraphCountDirection;
  /** The resource type of the far end. */
  readonly type: string;
  readonly count: GraphCount;
};

/** The resources that a count reached that hold one value of a fact. `value` is the JSON as it was recorded, not rewritten, and is absent from the entry that counts the resources that hold no such fact. */
export type GraphAttributeCount = { readonly value?: unknown; readonly count: GraphCount };

/** The first hop around a resource, counted and never listed. It counts the relationships that resources declare, and no link that keys make. */
export type GraphCounts = {
  /** How many distinct resources the first hop reaches, the resource itself not counted. */
  readonly total?: GraphCount;
  readonly reason?: GraphCountReason;
  /** `total` partitioned by relationship, direction and far type. */
  readonly byRelationship: readonly GraphRelationshipCount[];
  /** `total` partitioned by the value of the fact that `countBy` named. Left out when none was named. */
  readonly byAttribute?: readonly GraphAttributeCount[];
};

/** The types a find counts: from one to 64, each once. */
export type GraphFindCount = { readonly types: readonly string[] };

/** A type is pending, refused or never recorded. A whole-population count outside the caller's admission is `notCounted`. */
export type GraphCountReason = 'pending' | 'refused' | 'neverRecorded' | 'notCounted';

/**
 * How many resources of one type one connection reads, in the scope a find asked for. A type that the connection cannot list is not counted as zero: its row names the `reason` and holds no `count`. Two connections to one cluster share what they
 * read, and it is counted once, in the row of the first of them in the order the call named them.
 */
export type GraphCountRow = {
  readonly plugin: string;
  readonly connection: string;
  readonly type: string;
  readonly count?: GraphCount;
  readonly reason?: GraphCountReason;
};

/**
 * The resources linked to each of up to 50 resources of one connection, one relationship away in either direction, in one read of the history: the list of a column or the rows of an extension. It follows the relationships that resources
 * declare and, for the host and the person's own window, the links that keys make (see `links`). A read about one resource names it as its `target` and names no `roots`: it answers one entry, and it is the read that the UI of a plugin makes for the resource its page is about.
 */
export type GraphLinkedRequest = {
  /** The connection every root is read through, with no resource, or the one resource that is the root, with no `roots`. */
  readonly target: GraphTarget;
  /** From one to 50 resources when `target` names a connection. A different incarnation at the requested instant has an absent slot. */
  readonly roots?: readonly ResourceReference[];
  /** Empty means now. */
  readonly at?: GraphHistoryInstant;
  /** The resource types of the far ends to list and to count, from one to 64. */
  readonly types: readonly string[];
  /** At most 64 relationships. Empty follows every relationship. */
  readonly relationships?: readonly string[];
  /** The recorded facts to return on each linked resource, at most 16 names. Empty asks for none. */
  readonly attributes?: readonly string[];
  /** How many resources are listed for each root: 10 when it is zero, at most 100. It limits the list and never the count. */
  readonly perRoot?: number;
  /** Which links that keys make the read follows from a root, besides the relationships that resources declare: the strong ones when it is left out, none for `off`, and the weak ones as well for `all`. */
  readonly links?: GraphLinkMode;
};

/** The answer for one root of a linked read. */
export type GraphLinkedRoot = {
  /** True when the root has a state at the instant. An absent or refused root has an exact zero. An unobserved root has a lower bound and partial coverage. */
  readonly found: boolean;
  /** The resources linked to the root that the request's types and relationships select, the first `perRoot` of them, down and then up: `depth` is 1 for a resource the root reads to and -1 for one that reads to the root. */
  readonly nodes: readonly GraphNode[];
  /** `edges[i]` links `nodes[i]` to the root. Its ends are positions: 0 is the root, and i+1 is `nodes[i]`. */
  readonly edges: readonly GraphEdge[];
  /** Includes neighbours past `perRoot`. With member-level admission this is a lower bound from visible neighbours in the first hundred. */
  readonly count: GraphCount;
};

/** The linked resources of each root of the request, in its order. */
export type GraphLinked = {
  readonly roots: readonly GraphLinkedRoot[];
  readonly coverage: GraphCoverage;
  readonly truncation: GraphTruncation;
  readonly settled?: GraphHistoryInstant;
};

/** How many resources depend on one resource: the ones that would be affected if it went away. It counts and never lists. */
export type GraphDependentsRequest = {
  /** The connection and the resource. The resource is required. */
  readonly target: GraphTarget;
  /** Empty means now. */
  readonly at?: GraphHistoryInstant;
  /** How far the walks reach, 1 to 5: 3 when it is zero. */
  readonly depth?: number;
  /**
   * The relationships a dependent reaches the resource through: a resource that reads to the resource through one is a dependent, except for `owns`, which makes the resource a dependent of the one that owns it and is followed the other way.
   * Empty takes the table of the host: `uses`, `runs_on`, `backed_by`, `authenticates_with` and `manages`, and `owns` down.
   */
  readonly relationships?: readonly string[];
};

/** How many resources of one type a count reached. */
export type GraphTypeCount = { readonly type: string; readonly count: GraphCount };

/** How many resources depend on one resource, in all and by type. A resource that depends on it in both ways of the table is counted once for each. */
export type GraphDependents = {
  readonly total?: GraphCount;
  readonly reason?: GraphCountReason;
  readonly byType: readonly GraphTypeCount[];
  readonly coverage: GraphCoverage;
  readonly truncation: GraphTruncation;
  readonly settled?: GraphHistoryInstant;
};

/** An interval in which a population was not observed, after it was first observed: the time before its first observation is before its history, and is never a gap. */
export type GraphGap = { readonly from: GraphHistoryInstant; readonly to: GraphHistoryInstant };

export type GraphPopulationCoverage = {
  readonly population: GraphPopulation;
  /**
   * The instant the population was first observed: when its first complete listing ended. It is the start of its history. Before it the history holds nothing of the population, and that is not a
   * gap. Set for every population that was ever observed, however long ago, and empty for one that never was: the whole window is a gap then.
   */
  readonly firstObserved: GraphHistoryInstant;
  /** Empty when the population is not observed now. Never before `firstObserved`. */
  readonly observedSince: GraphHistoryInstant;
  /** The gaps of the window, oldest first. None begins before `firstObserved`. */
  readonly gaps: readonly GraphGap[];
};

export type GraphCoverageResult = {
  readonly populations: readonly GraphPopulationCoverage[];
  readonly coverage: GraphCoverage;
  readonly truncation: GraphTruncation;
  /**
   * The instant this answer is complete up to, for the populations the caller may read: a read of an instant at or before it is final, and a window that keeps reading on the host's signal stops when what it shows is not later than the
   * `settled` of what it holds. It is not the clock: how far behind the clock it is says how long the history holds changes. Empty when the history cannot say, and then a window claims nothing of how complete the answer is. It belongs to one answer: never carry it to a read of another list.
   */
  readonly settled?: GraphHistoryInstant;
};

/**
 * What is wrong with a statement the host refused, and where. It describes the statement the caller wrote and holds no
 * data of the history, no path and no name internal to the host: a window may show it beside the text. `line` and `column`
 * count from one, `column` in Unicode code points (a JavaScript string counts UTF-16 units, so convert before placing a
 * marker after a character outside the basic plane); zero means not known. `endLine` and `endColumn` are the position just
 * past the place of the fault, counted the same way (zero: the place is its beginning alone). `code` names the kind of fault in
 * a stable token of at most 32 characters, `A` to `Z` and `_`, the language's own word, never translated; empty when none.
 */
export type GraphDiagnostic = {
  readonly message: string;
  readonly line: number;
  readonly column: number;
  readonly code?: string;
  readonly endLine?: number;
  readonly endColumn?: number;
};

/**
 * What the plan of a statement may cost at the most, as the history says it from the text of the statement and the bounds of the request before it reads anything: the same for the answer that explains the statement and for the
 * one that runs it, and a run never exceeds it. It says nothing of how long a statement takes. Zero in the answer to a statement that was refused, which has no plan.
 */
export type GraphStatementCost = {
  /** The most rounds of reads the plan makes, one after another. */
  readonly rounds: number;
  /** The most reads of the history the plan asks for, over all its rounds. */
  readonly operations: number;
  /** The most resources the search for the start of the pattern may return. A statement that names the resource it starts from has one. */
  readonly anchors: number;
  /** The most rows the answer holds: the bound of the request, lowered to the limit of the statement when it says one. */
  readonly rows: number;
};

/**
 * The caller's limit on the cost of a plan. Only the host and the person's own windows are `unbounded`:
 * the history's own ceilings still apply. Otherwise each number is a limit, including zero.
 */
export type GraphStatementBudget = {
  readonly unbounded: boolean;
  readonly rounds: number;
  readonly operations: number;
  readonly anchors: number;
  readonly rows: number;
};

/**
 * The result of a statement: the envelope, or the diagnostic of its refusal, never both. A statement refused without a
 * diagnostic is not a result but the host's error for an invalid request. A window rejects an envelope version it does not
 * know: the version is 3, and the host has read the envelope of the history into the hub's own terms (every node of the graph is
 * a `resource` the host names and has admitted, a relationship reads from its `source` to its `target` in the sense of its type,
 * every instant is the hub's, and a population names its connection). `readEnvelope` of `@omniviewdev/runtime/api` reads it. A node
 * or an edge of the envelope's graph whose time the history noticed only after a gap carries the start of that gap (`fromGap`,
 * `toGap`), as a version's say it.
 */
export type GraphStatementResult =
  | {
      readonly envelopeVersion: number;
      readonly envelope: unknown;
      readonly diagnostic: null;
      /** What the plan of the statement may cost, the same whether it was explained or run. */
      readonly cost?: GraphStatementCost;
      /** The budget of the caller, to set `cost` against: a statement is run only when its plan fits it. */
      readonly budget?: GraphStatementBudget;
      readonly settled?: GraphHistoryInstant;
      readonly skipped: readonly GraphSkipped[];
    }
  | {
      readonly envelopeVersion: 0;
      readonly envelope: null;
      readonly diagnostic: GraphDiagnostic;
      /** Zero: a statement that was refused has no plan to cost. */
      readonly cost?: GraphStatementCost;
      readonly budget?: GraphStatementBudget;
      readonly settled?: GraphHistoryInstant;
      readonly skipped: readonly GraphSkipped[];
    };

export type GraphCatalogEntry = { readonly name: string; readonly count: number };

/** A kind of key that the catalogs of the connections the caller may read declare: how a resource holds a value of it, how sure a link of it is, and whether its values are stored as a hash and never told. It carries no value and no count. */
export type GraphKeyKind = {
  readonly name: string;
  /** `exclusive` when one thing holds a value of the kind, `shared` when many do. */
  readonly cardinality: string;
  /** `strong` when a link of the kind is sure, `weak` when it is evidence a view marks "probably". */
  readonly strength: string;
  readonly sensitive: boolean;
};

/** A type whose resources can link to those of the type asked about. `weak` means only a probable link joins them. `connection` is one the caller reads whose types declare it: where its plugin is asked what it calls the type. */
export type GraphLinkedType = {
  readonly pluginID: string;
  readonly type: string;
  readonly weak: boolean;
  readonly connection: string;
};

/**
 * What can link to a type, from what types declare and the rules that join keys, not from what is linked now. `notKnownYet` means some connection has not said what its types declare: the list may lack some, and may be empty. `unknownType`
 * means the connection has no type of that name. A page of a plugin is told the plugin's own types alone.
 */
export type GraphLinkedTypes = {
  readonly state: 'listed' | 'notKnownYet' | 'unknownType';
  readonly types: readonly GraphLinkedType[];
  readonly truncated: boolean;
};

export type GraphCatalogResult = {
  readonly types: readonly GraphCatalogEntry[];
  readonly relationships: readonly GraphCatalogEntry[];
  readonly labelKeys: readonly GraphCatalogEntry[];
  /** The kinds of key of the connections the caller may read, for a window or the host, sorted by name; a kind that only connections it may not read name is not told. Left out when there is none. */
  readonly keyKinds?: readonly GraphKeyKind[];
  readonly coverage: GraphCoverage;
  readonly truncation: GraphTruncation;
  /**
   * The instant this answer is complete up to, for the populations the caller may read: a read of an instant at or before it is final, and a window that keeps reading on the host's signal stops when what it shows is not later than the
   * `settled` of what it holds. It is not the clock: how far behind the clock it is says how long the history holds changes. Empty when the history cannot say, and then a window claims nothing of how complete the answer is. It belongs to one answer: never carry it to a read of another list.
   */
  readonly settled?: GraphHistoryInstant;
  /** The answer to the request's `type`, for a window or the host. */
  readonly linkedTypes?: GraphLinkedTypes;
};
