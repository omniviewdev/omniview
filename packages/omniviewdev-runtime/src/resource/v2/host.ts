import type { AccessRoute, Count, EnumerateRequest, GetRequest, NativeQueryRequest, QueryScope, ReadTarget, Record as ResourceRecord, Representation, ResourceReference, ScopeEntry, SourcePage, Value } from './domain';
import type { SourceContinuity, SourceCoverage, SourceMode, SourceSessionState } from '../../types/source';
import type { Connection } from '../../bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
import type { AppError } from '../../errors/types';
import type { ProjectedValue } from './query-lease';
import type { HostRecordVisuals } from '../../visuals/types';
import type { DataState } from '../../viewdata/state';
import type { CountsAnswer, ProblemsAnswer } from '../../viewdata/binding';
import type { SchemaAnswer } from './schema';
import type { PlainBody } from './value';

/** One derived fact of a record, as the host tells it: the plain value a type can declare a fact as (a string, a list of strings, a map of strings, a boolean or a number). */
export type HostFactValue = string | readonly string[] | Readonly<Record<string, string>> | boolean | number;

/**
 * A record as the host tells it: the body is the JSON it is. JSON has one kind of number and no timestamps, so what it does not say of the body is in `bodyKinds`, which most records do not have: `exactBody`
 * and `exactAt` read the two together, for what compares, edits or sends a value.
 */
export type PlainRecord = Omit<ResourceRecord, 'body'> & PlainBody;

/** Keys come from the host. Neither routes nor display fields mint identity. */
export interface HostRecord {
  key: string;
  addressKey: string;
  /** The label of the target the record is keyed by. A view tells it once, and the store gives it to each record it holds. */
  targetId: string;
  record: PlainRecord;
  /** The RFC 6901 pointers of the values of the body that the host left out because they may be secret, for a reader whose projection asked (`conceal`). */
  covered?: readonly string[];
  /** Of a row another plugin lent a view: where a link of the view goes to open it (`<Link to={row.target}>`, `<ResourceRef target={row.target}>`). It names no connection. */
  target?: { readonly linked: string };
  /** The route the record was read through. A view tells it once, and the store gives it to each record it holds. */
  route: AccessRoute;
  /** The record's non-default visuals, resolved by the host. The runtime hands them to the window's store; read them with `useVisual` or the kit's `ResourceGlyph`. */
  visuals?: HostRecordVisuals;
  /**
   * What the plugin called the object. Empty or absent when it gave no name. A reader that takes whole records is told it; a reader that names `fields` is told it when its projection names `displayName`.
   */
  displayName?: string;
  /** The derived facts of the object that the reader's projection names and the object's type declares, and no others: a reader whose projection names none is told none. */
  facts?: Readonly<Record<string, HostFactValue>>;
}
/**
 * A record as the host tells it in the events of a view: a `HostRecord` without the route and the target label, which every record of a view shares and the view tells once (`ViewDataOpened`, and the event that
 * ends a snapshot). The binding store gives each record the two before a page reads it, so a page never meets this shape.
 */
export type ViewDataRecord = Omit<HostRecord, 'route' | 'targetId'> & { projectedFrom?: string };
export interface HostSourcePage { records: readonly HostRecord[]; sourcePage: Omit<SourcePage, 'records'> }
export interface FiniteQueryResult {
  rows: readonly {
    key: string;
    targetId: string;
    reference: ResourceReference;
    representation: Representation;
    schemaRevision: string;
    sourceRevision?: string;
    values: Readonly<{ [projectionId: string]: ProjectedValue }>;
  }[];
  count: { kind: 'exact'; value: string };
  /** More matches exist; this finite window has no continuation. */
  truncated: boolean;
  source: {
    epoch: string;
    attempt: string;
    revision: string;
    coverage: 'complete';
    consistency: 'pointInTime';
    continuity: 'notApplicable';
    limitations: readonly string[];
    observedAt: string;
  };
}
/** Client cache overlay; sourcePage remains immutable native acquisition metadata. */
export interface ResourceView extends HostSourcePage {
  view?: {
    continuity: SourceContinuity;
    coverage?: SourceCoverage;
    count: Count;
    viewGeneration: string;
    /** Accepted healthy snapshot boundary for these records, including subsequent contiguous changes. Absent for retained replays. */
    readonly readableGeneration?: string;
  };
}
/** What `openSourceView` is asked to open: a resolved target and how it is read. The host is sent the binding that this says (`resourcesBindingText`), and the label of the target for the records. */
export interface HostSourceViewRequest { targetId: string; target: ReadTarget; updates: 'none' | 'ifSupported' }
/**
 * What opening a view returns. `pullCursor` is private to the one that opened the view: it is the right to read the view's events from a page of a browser, which the host cannot address, and it is never part of
 * an event. The binding store keeps it; nothing else should hold it. `target` is the target the host resolved for the binding: a reader that holds a target compares it with its own before it reads a row of the view.
 */
export interface ViewDataOpened {
  viewId: string;
  mode: SourceMode;
  pullCursor: string;
  target: ReadTarget;
  /** The label of the target that the records of the view are keyed by: the reader's own when it gave one, the host's otherwise. Empty for a view that delivers no records. */
  targetId: string;
}
export interface HostSourceStatus {
  state: SourceSessionState;
  mode: SourceMode;
  continuity?: SourceContinuity;
  coverage?: SourceCoverage;
  count: Count;
  error?: { code: string; title: string; message: string; suggestions?: string[] };
  /**
   * The rows of a view that follows its source are not kept current now. The window is over its budget for bytes (4 MiB in a second after a burst of 16 MiB), so the host holds events back and
   * tells them in larger batches further apart, and drops nothing; or the server behind the source does not answer. Only the status a view is told carries it, for the window's own views; the
   * state of a session never does.
   */
  degraded?: boolean;
  /** The mark of the last refresh of the view's reader that this verdict (following, finished, failed) answers. A status told before the host took that refresh carries an earlier mark, or none. */
  answers?: number;
}
export interface HostRecordRemoval { key: string; addressKey: string }
export interface HostSourceViewReset {
  /** `reopen`: the view tells nothing more, and its binding is to be opened again. `revoked`: what the view lent is no longer lent; nothing of what it told is kept, and `state` says why. */
  reason: 'overflow' | 'sourceReset' | 'resync' | 'closed' | 'reopen' | 'revoked';
  message: string;
  /** New opened identity on authority replacement, with the event's route and targetId. */
  provider?: string;
  authority?: string;
  mode?: SourceMode;
}
export interface ViewDataEvent {
  viewId: string;
  viewGeneration: string;
  sequence: string;
  /** A `snapshot` that carries a status holds rows of a source that is still read: some of the list, until the `snapshotEnd` of the same generation. */
  kind: 'snapshot' | 'snapshotEnd' | 'changes' | 'status' | 'reset' | 'schema' | 'counts' | 'problems' | 'answer' | 'delta';
  records?: ViewDataRecord[];
  upserts?: ViewDataRecord[];
  /** The route and the target label that every record of the view shares, told once with the event that ends a snapshot. */
  route?: AccessRoute;
  targetId?: string;
  /** Native member receipts aligned with records or upserts, independent of provider data. */
  memberRevisions?: string[];
  removes?: HostRecordRemoval[];
  status?: HostSourceStatus;
  reset?: HostSourceViewReset;
  /** The one state of the binding the event is of, told with an event that carries a status. The store reads it and a page reads the store's: never the events themselves. */
  state?: DataState;
  /** The answer of a `schema` binding, told whole with an event of the kind `schema` that has one; an event that has none tells the state only. */
  schema?: SchemaAnswer;
  /** The answer of a `counts` binding, told whole with an event of the kind `counts` that has one. */
  counts?: CountsAnswer;
  /** The answer of a `problems` binding, told whole with an event of the kind `problems` that has one. */
  problems?: ProblemsAnswer;
  /** The answer of a `read` binding: the output of its action, told with a snapshot and with each later answer that differs from the one before. */
  read?: { value: Value };
  /** What the graph arm tells: the answer of the read in full (`answer`), or one delta of the watch of a feed (`delta`), as the hub writes it. */
  graph?: ViewDataGraphPayload;
}
/** What the graph arm tells a window. `answer` is the hub's answer, and for a feed its first page; `delta` one delta of the watch of a feed. The hub's cursors (the next page of an answer, where a watch goes on) are told to no page. */
export interface ViewDataGraphPayload { read: string; answer?: unknown; delta?: unknown }
/**
 * What the host tells a window of its views, on the one topic of the window: the events that its views made since it was last told, in the order they were made. A page of a browser is
 * sent the topic with no events, which says that events are held for it; it pulls its own views' events, and the answer carries the next cursor of each view whose events it holds (`cursors`),
 * which the page presents with its next pull once it has told the events. An answer with no events says that none is held.
 */
export interface ViewDataBatch { events?: ViewDataEvent[]; cursors?: Record<string, string> }
export interface HostSourceStates { route: AccessRoute; types: Record<string, HostSourceStatus> }
export interface HostSourceStateEvent { pluginID: string; route: AccessRoute; type: string; status: HostSourceStatus }
/** Native client readiness, not network health. UNKNOWN is not disconnected. */
export type NativeConnectionReadiness = 'UNKNOWN' | 'DISCONNECTED' | 'PENDING' | 'CONNECTED' | 'FAILED';
export interface HostConnectionState {
  connection: Connection;
  readiness: NativeConnectionReadiness;
  readinessError?: AppError;
  resources: { [type: string]: SourceSessionState };
  resourceCounts: { [type: string]: Count };
  totalResources: number;
  syncedCount: number;
  errorCount: number;
  lastSyncTime?: string;
}

export interface ConnectionProfile {
  id: string;
  /** absent is returned only after removing a manual profile without native fallback. */
  source: 'native' | 'manual' | 'override' | 'disabled' | 'review' | 'absent';
  connection?: Connection;
  /** Membership in effective discovery, not whether a native client is connected. */
  active: boolean;
}
export interface ConnectionProfileResult { applied: boolean; profile: ConnectionProfile }
/** Write-only credentials. Omission preserves only unchanged profile identity/configuration; empty string clears. */
export interface ConnectionProfileCredentials {
  username?: string;
  token?: string;
}
export interface HostGetRequest { targetId: string; request: GetRequest }
export interface HostEnumerateRequest { targetId: string; request: EnumerateRequest }
export interface HostNativeQueryRequest { targetId: string; request: NativeQueryRequest }
export interface AuthorityDisclosure { continuity: string; limitations: readonly string[] }
export interface ResolveTargetRequest {
  route: AccessRoute;
  type: string;
  /** Omission requests only the provider's explicit catalog default. */
  representation?: string;
  /** Missing declared dimensions become explicit any within this admitted route. */
  scope?: QueryScope;
}
export interface ResolvedResourceTarget {
  targetId: string;
  target: ReadTarget;
  authority: AuthorityDisclosure;
  catalogRevision: string;
}
export interface ResolveReferenceRequest {
  route: AccessRoute;
  type: string;
  scope: readonly ScopeEntry[];
  id: string;
  incarnation?: string;
  representation?: string;
}
export interface ResolvedResourceReference {
  reference: ResourceReference;
  route: AccessRoute;
  key: string;
  addressKey: string;
  targetId: string;
  representation: string;
  authority: AuthorityDisclosure;
}
