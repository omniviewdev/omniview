import type { GraphPageChangesRequest } from '../ui/graphHost';
import type { QueryScope, TypeActionTarget, Value } from '../resource/v2/domain';
import type {
  GraphChanges,
  GraphChangesReadRequest,
  GraphCoverageRequest,
  GraphCoverageResult,
  GraphDiffRequest,
  GraphExplainRequest,
  GraphExplanation,
  GraphFindRequest,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphHistoryRequest,
  GraphHistoryResult,
  GraphLinked,
  GraphLinkedRequest,
  GraphMatches,
  GraphNeighbourhood,
  GraphNeighbourhoodRequest,
  GraphPath,
  GraphPathRequest,
  GraphWatchDelta,
} from '../resource/v2/graph-history';
import type { AccessRoute, ResourceReference } from '../resource/v2/reference';

/** The version of the binding format: the value of the `binding` member of every binding. */
export const BINDING_VERSION = 'omniview.binding/v1';

/**
 * A collection of resources of one type of one connection. The host resolves the plugin's target itself, so the binding names neither a provider nor an authority. A dimension that `scope` leaves out means any
 * value of it; `representation` left out asks for the plugin's catalog default; `updates` left out is `ifSupported`, which follows the source when the plugin can and reads one snapshot when it cannot.
 * `first` defaults to `none`: the rows come with the snapshot. `page` asks for the first staged rows of that same snapshot, in arrival order, without another provider read. The reader can receive one page of up to
 * 256 records and one batch of bytes after projection. Its state is `loading` with `partial` coverage and `truncated: 'limit'` if the page was cut. A page carries no display names, facts or visuals. The committed
 * snapshot replaces it whole. A reader that joins a ready upstream or whose snapshot finishes before the page arrives receives only the snapshot. This choice does not change which upstream the binding shares.
 */
export interface ResourcesBinding {
  readonly source: 'resources';
  readonly plugin: string;
  readonly connection: string;
  readonly type: string;
  readonly scope?: QueryScope;
  readonly representation?: string;
  readonly updates?: 'ifSupported' | 'none';
}

/**
 * One resource, named by its route and its reference. A reference that names an incarnation reads that one: another object at the same address answers `replaced`, and an address that holds nothing answers
 * `not-found`. When the type declares the dimension that selects its ID, the host reads that one record from the plugin (a point read). Otherwise it reads the collection that holds
 * the object, and serves it from a list of that collection that the window already holds when one does.
 */
export interface ObjectBinding {
  readonly source: 'object';
  readonly plugin: string;
  readonly subject: { readonly route: AccessRoute; readonly reference: ResourceReference };
  readonly representation?: string;
  /**
   * What the type must be for the host to read, as the host's own catalog says at every open. `'pointNotSensitive'`: the object is read by its ID alone, and the type declares no sensitive history. The host refuses a type that reads through its
   * collection and a sensitive one (`UNSUPPORTED`), and ends a view whose type stops being either.
   */
  readonly require?: 'pointNotSensitive';
}

/**
 * One resource of the plugin's own, named by the handle of a linked row that the plugin's view was given ([ObjectBinding] otherwise). The host opens the handle for the plugin and window it was given to and reads the object it names as an
 * object binding does; a handle that is not theirs answers `not-found`.
 */
export interface HandleBinding {
  readonly source: 'object';
  readonly plugin: string;
  readonly handle: string;
  readonly representation?: string;
  /** As [ObjectBinding.require]. */
  readonly require?: ObjectBinding['require'];
}

/** What a read action runs on: a route and a reference for an instance action, a route and a type target for a type action, a route for a connection action and nothing for a plugin action. */
export interface ReadActionTarget {
  readonly route?: AccessRoute;
  readonly reference?: ResourceReference;
  readonly typeTarget?: TypeActionTarget;
}

/**
 * The answer of one read action: its output, as the tagged resource value that every action output is. The host runs the action once when the first reader of the binding attaches, and again only when something the
 * action follows changes (the action's own `follows` and `minIntervalMs`), when a reader asks for a refresh (`refresh`, at most once in 5 s), or never: it runs nothing on a timer, and shares one run with every reader of
 * the binding in the person's windows; an action that follows types runs once for each window that holds it, and the views of one window share that run.
 * A failed run retains the last answer, except that `not-found` clears it. Loss of access also clears the answer. Extension views cannot open these bindings.
 * The host refuses non-read, streaming and confirmation actions (`UNSUPPORTED`, naming `action`). `params` is the action's input, and the null value when left out.
 */
export interface ReadBinding {
  readonly source: 'read';
  readonly plugin: string;
  /** The id of the action. */
  readonly action: string;
  readonly target: ReadActionTarget;
  readonly params?: Value;
}

/**
 * The schema of a type of a connection, or of one field of it. The host reads the type's default representation, as a list does, and resolves the schema through the resource catalog once for every reader of the
 * binding, and again when the plugin's catalog changes revision. With no `path` the answer is the document of the whole type; with a `path`, an RFC 6901 pointer into the body of a record of the type, it is the field that the
 * pointer names and the fields one tier below it. A list never opens one: a panel opens a schema binding when it needs a schema, as an editor does when it opens.
 */
export interface SchemaBinding {
  readonly source: 'schema';
  readonly plugin: string;
  readonly connection: string;
  readonly type: string;
  readonly path?: string;
}

/**
 * How many resources a connection has of each of some types, in one binding. `scope` selects by the dimensions that say where a resource lives (its namespace): it narrows the types that have the dimension, and a type that does not
 * have it is counted whole. The host counts what it holds and tells the answer again when that changes, within a quarter of a second. It opens no stream for a count: a type that nobody holds is asked of the plugin once.
 */
export interface CountsBinding {
  readonly source: 'counts';
  readonly plugin: string;
  readonly connection: string;
  /** At most 256. The rows of the answer are in the order of their names, each once. */
  readonly types: readonly string[];
  readonly scope?: QueryScope;
}

/** The answer of a `counts` binding: one row for each type. */
export interface CountsAnswer {
  readonly rows: readonly TypeCount[];
}

/** How many resources of one type there are, or why nobody can say. A row has a `count` or a `reason`. */
export interface TypeCount {
  readonly type: string;
  readonly count?: number;
  /** The number is the plugin's estimate, or the size of a listing that is not known to be whole. */
  readonly approximate?: boolean;
  /** `loading`: the number follows by itself. `noAccess`: the reader may not list the type. `unavailable`: the connection does not serve the type, or could not count it. */
  readonly reason?: 'loading' | 'noAccess' | 'unavailable';
}

/**
 * The first rows of a search of the Problems list, each problem a row of its own, in the order of the list. With no filter it holds every problem, those that a person snoozed or suppressed and the notes among
 * them, which the Problems tool leaves out until they are searched for: ask `-is:snoozed -is:suppressed -is:note` for what the tool lists unsearched. Under a plugin's page or document the rows are those about that plugin and no other,
 * and the runtime writes the plugin into the binding. The rows hold no evidence. The answer is told again when the list changes, at most four times a second, and not
 * because time passed: a `since:` or `until:` of a filter is worked out when the list changes. Where `state.coverage` is `partial`, the answer does not say all there is.
 *
 * The plugin of the binding is an attribution, not a proof, as for a graph binding.
 */
export interface ProblemsBinding {
  readonly source: 'problems';
  readonly plugin?: string;
  /** A search in the grammar of the Problems tool (`severity:>=warning is:open`). Left out, it asks for all. */
  readonly filter?: string;
  /** The most rows, 1 to 500; 50 when left out. */
  readonly limit?: number;
}

/** The answer of a `problems` binding. */
export interface ProblemsAnswer {
  /** Those that are confirmed first, then those that are not (`stale`, `unknown`). */
  readonly rows: readonly ProblemRow[];
  /** How many confirmed problems the search matches, and how many that are not confirmed, listed or not. */
  readonly total: number;
  readonly unsure: number;
  /** How many problems the list had no room for. */
  readonly leftOut?: number;
  /** How many connections are not read: not connected, their checks off, or not seen since a time. It counts all of them, or all of the plugin's under its page, whatever the filter narrows to. Above zero, an empty list does not mean that nothing is wrong. */
  readonly unread?: number;
  /** The checks have not yet said all they first find: an empty list does not mean that nothing is wrong. */
  readonly checking?: boolean;
}

/** One problem. Every text of it is drawn as text. */
export interface ProblemRow {
  readonly id: string;
  /** What says it: `checks`, `connections`, `alerts`, `devtools`, `actions` or a window's source. */
  readonly source: string;
  readonly severity: 'trace' | 'debug' | 'info' | 'warning' | 'error' | 'fatal';
  readonly category?: string;
  readonly class?: string;
  readonly label?: string;
  readonly title: string;
  readonly sourceName?: string;
  readonly targetName?: string;
  readonly connectionName?: string;
  readonly subject: ProblemSubject;
  readonly state: 'open' | 'suppressed' | 'snoozed' | 'resolving';
  /** Not confirmed. */
  readonly stale?: boolean;
  /** It could not be evaluated. */
  readonly unknown?: boolean;
  readonly firstSeen: string;
  readonly lastSeen: string;
  readonly count: number;
}

/** What a problem is about. `reference` and `addressKey` are of a resource. */
export interface ProblemSubject {
  readonly kind?: 'plugin' | 'connection' | 'page' | 'resource';
  readonly plugin?: string;
  readonly connection?: string;
  readonly page?: string;
  readonly reference?: ResourceReference;
  readonly addressKey?: string;
  readonly part?: { readonly kind: string; readonly name: string };
}

/**
 * What a contributed view reads of the plugin whose page it is on (`of`), which lends it the type: the page's own resource (`object` with no `handle`), the resource of a row that the page's links gave the view (`handle`), or the resources of one type in the page's
 * connection (`resources`). A view of the sidebar is on a connection and on no resource: it reads `resources`. It names no connection and no address: they are the page's. The manifest of the contributor requires the type of that plugin, with `get` for an object and `enumerate` for resources, and the plugin exports it. What is told is a copy
 * without what the owner's schema marks write-only, a text that is a copy of an object, the display name and the facts. `useBinding` of a contributor's runtime reads it, and no other.
 *
 * Its state says which of these holds: `loading`; `ready`; `denied` with `error.reason` `not_lent` (not shared with this plugin); `denied` with no reason (the person has no access); `unavailable` with `error.reason` `not_running`; `not-found` or `replaced` (the object is
 * gone); `failed`. What is not `ready` says nothing of the object: a value that was not read is not a value that is absent.
 */
export type LentBinding =
  | { readonly of: string; readonly source: 'object'; readonly handle?: string }
  | {
      readonly of: string;
      readonly source: 'resources';
      readonly type: string;
      readonly scope?: QueryScope;
      readonly updates?: 'ifSupported' | 'none';
    };

/**
 * What a panel reads, as a plain value (`omniview.binding/v1`). It never holds a URL, a script or an expression. The host refuses a field that its source does not define, and a source that no arm
 * reads yet, and says which field; the runtime writes the version of the format itself.
 */
export type Binding =
  | ResourcesBinding
  | ObjectBinding
  | HandleBinding
  | SchemaBinding
  | ReadBinding
  | CountsBinding
  | ProblemsBinding;

/** The reads of the graph hub that a graph binding names, with the hub's own request for each, exactly as the hub defines it. The host's own sections read them all (`useGraphBinding`); a plugin's page reads six (`PluginGraphBinding`). */
export interface GraphRequests {
  readonly neighbourhood: GraphNeighbourhoodRequest;
  readonly linked: GraphLinkedRequest;
  readonly find: GraphFindRequest;
  readonly coverage: GraphCoverageRequest;
  readonly info: GraphHistoryInfoRequest;
  readonly path: GraphPathRequest;
  readonly explain: GraphExplainRequest;
  readonly diff: GraphDiffRequest;
  readonly changes: GraphChangesReadRequest;
  readonly history: GraphHistoryRequest;
}

/** What the hub answers to each read. A feed (`changes` and `history`) answers its first page, and then the deltas of its watch. */
export interface GraphAnswers {
  readonly neighbourhood: GraphNeighbourhood;
  readonly linked: GraphLinked;
  readonly find: GraphMatches;
  readonly coverage: GraphCoverageResult;
  readonly info: GraphHistoryInfo;
  readonly path: GraphPath;
  readonly explain: GraphExplanation;
  readonly diff: GraphChanges;
  readonly changes: GraphChanges;
  readonly history: GraphHistoryResult;
}

export type GraphRead = keyof GraphRequests;
/** The reads that are told as a feed: the first page, then each delta of the hub's watch, in order. */
export type GraphFeedRead = 'changes' | 'history';

/**
 * One read of the graph hub, kept current by a watch of the hub: the verb, and the hub's own request for it. The host reads it again when the hub says that what it depends on changed, and tells the reader only an answer that differs from the last.
 * The host holds one watch for every reader of one binding in a window, and reads the hub as that window does. The runs of an action are not told through a binding. It is no `Binding`: the host's own sections read it, and a plugin's page reads the
 * six reads of `PluginGraphBinding`, in which the runtime writes `plugin`.
 */
export type GraphBinding = {
  readonly [Read in GraphRead]: {
    readonly source: 'graph';
    readonly read: Read;
    readonly request: GraphRequests[Read];
    readonly plugin?: string;
  };
}[GraphRead];

/** The reads of the graph hub that the page of a plugin may bind. */
export type PluginGraphRead =
  | 'neighbourhood'
  | 'find'
  | 'coverage'
  | 'info'
  | 'history'
  | 'changes';

/**
 * One read of the graph hub by the page of a plugin, through `useBinding`: the neighbourhood of a resource, a find (with its count mode), the coverage of a connection, the info of one, or the history or the changes of one resource. It is served only under
 * a plugin's own page, and the runtime writes the plugin of the page into it. The host holds it to the connections of that plugin (any other plugin's name in a target is refused, whether that plugin exists or not), tells it no links between connections,
 * no stubs and no runs, and keeps the upstream of it apart from the window's own and from any other plugin's. `changes` names one resource: the changes of whole connections are not a page's.
 *
 * The plugin of the binding is an attribution, not a proof: a page shares the JavaScript realm of its window and so has the reach of the window until the permissions phase gives pages an identity the host can prove. The narrowing is hygiene and a
 * stable contract, and becomes enforcement then.
 *
 * What follows: `history` and `changes` (feeds: the first page, then each delta the history records, a run of an action included, told as a delta with no run in it) and `info` are followed and their state is `live`. `neighbourhood`, `find` and
 * `coverage` can depend on a live source and are snapshots: their state is not `live`, nothing wakes them, and they are read again when you call `refresh`. To keep one of those current, read it again (`ctx.graph`) when a feed or `info` that you bind moves.
 */
export type PluginGraphBinding = {
  readonly [Read in PluginGraphRead]: {
    readonly source: 'graph';
    readonly read: Read;
    readonly request: Read extends 'changes' ? GraphPageChangesRequest : GraphRequests[Read];
  };
}[PluginGraphRead];

/**
 * What a feed holds: its first page, and each delta of the watch since, in the order the watch told them. A delta can repeat a change that the first page holds: a change is in the page when its instant is not after the page's `settled`. When the host
 * reads the first page again (a reset, or more deltas than it keeps), `first` is the new page and `deltas` starts again.
 */
export interface GraphFeed<Read extends GraphFeedRead = GraphFeedRead> {
  readonly first: GraphAnswers[Read];
  readonly deltas: readonly GraphWatchDelta[];
}

/**
 * What a reader takes of each record that its binding delivers: the fields of the body that it draws, as JSON pointers in which a `*` stands for each element of a list, the facts it draws and whether it draws the display name. It belongs to the reader, and never
 * changes which upstream the binding shares. A reader that names nothing takes whole records. A reader that says `noBody` takes of a body only the `fields` it names, and each record has an empty body when it names none.
 */
export interface BindingProjection {
  readonly fields?: readonly string[];
  readonly noBody?: boolean;
  readonly facts?: readonly string[];
  readonly displayName?: boolean;
  /** The reader is not to be told a value of its `fields` that may be secret: the host leaves it out of the record and names it in the record's `covered`. */
  readonly conceal?: boolean;
}
