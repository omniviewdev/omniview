import type { ActionCancellation, ActionEffect, ActionOrigin, ActionOutcome, ActionScope } from '../action/types';
import type { AccessRoute, ActionRequest, ResourceReference, TypeActionTarget, Value } from '../resource/v2/domain';

export type ActivitySeverity = 'info' | 'success' | 'warning' | 'error';
export type ActivityProgress =
  | { kind: 'indeterminate'; message?: string }
  | { kind: 'units'; current: string; total: string; unit: string }
  | { kind: 'steps'; current: string; total: string; label: string };
export type ActivityMetric = {
  id: string;
  label: string;
  value: string;
  unit?: string;
  tone?: ActivitySeverity;
};
export type ResourceNavigationIntent = {
  pluginID: string;
  targetId: string;
  route: AccessRoute;
  reference: ResourceReference;
  representation: string;
};
type ProposalOf<Request> = Request extends ActionRequest ? Omit<Request, 'expectedDescriptor' | 'operationId'> : never;
export type ResourceActionProposal = ProposalOf<ActionRequest>;
export type ResourceActionIntent = { pluginID: string; request: ResourceActionProposal };
export type ActivityAction =
  | { id: string; kind: 'navigate-resource'; label: string; target: ResourceNavigationIntent }
  | { id: string; kind: 'resource-action'; label: string; intent: ResourceActionIntent }
  | { id: string; kind: 'cancel-task'; label: string; taskId: string };
export type ActivityPresentation = {
  title: string;
  message?: string;
  details?: string;
  progress?: ActivityProgress;
  metrics?: ActivityMetric[];
  actions?: ActivityAction[];
};
export type ActivitySource = {
  pluginID?: string;
  connectionID?: string;
  resource?: ResourceNavigationIntent;
};
export type TaskState = 'starting' | 'running' | 'paused' | ActionOutcome;

/** Attribution supplied by the host, never by activity producers. Only the host's own window receives a session or grant label. */
export type ActivityActor =
  | { readonly kind: 'you' }
  | { readonly kind: 'agent'; readonly sessionLabel?: string | undefined }
  | { readonly kind: 'automation'; readonly sessionLabel?: string | undefined };

export interface ActionPin {
  id: string;
  label: string;
  streaming?: boolean;
  effect: ActionEffect;
  scope: ActionScope;
  digest: string;
}
export type ActivityRunState = 'waiting' | 'running' | 'blocked' | 'done' | 'failed' | 'unknown' | 'skipped';
export type ActivityPhase = {
  id: string;
  title: string;
  state: ActivityRunState;
  reason?: string;
  started?: string;
  ended?: string;
  /** When the work gives up on what the phase waits for. */
  until?: string;
};
export type ActivityGroup = {
  id: string;
  /** The id of its phase. */
  phase?: string;
  title: string;
  kind?: string;
  state: ActivityRunState;
  reason?: string;
  message?: string;
  done?: number;
  failed?: number;
  /** Absent when it is not known. */
  total?: number;
  /** Items of what the run replaces that are still there. */
  old?: number;
  resource?: ResourceReference;
};
export type ActivityItem = {
  id: string;
  group?: string;
  title: string;
  state: ActivityRunState;
  /** It is of what the run replaces. */
  old?: boolean;
  reason?: string;
  message?: string;
  resource?: ResourceReference;
};
/** How a run stands now. A newer one replaces it whole; `morePhases`, `moreGroups` and `moreItems` count what was left out. */
export type ActivityRun = {
  phases?: ActivityPhase[];
  groups?: ActivityGroup[];
  items?: ActivityItem[];
  morePhases?: number;
  moreGroups?: number;
  moreItems?: number;
  /** The last lines of the producer's log, for this window only: never store, log or send them. */
  log?: string[];
};
/** Says in a record that there is a run to read with `activityClient.readRun`; `revision` changes with every new one. */
export type ActivityRunSummary = {
  revision: number;
  phase?: string;
  /** What failed so far. */
  failed?: number;
  /** A part of it waits for something that does not come by itself. */
  blocked?: boolean;
  /** A part of it is held up and may go on by itself. */
  stalled?: boolean;
  /** A part of it got no answer. */
  unknown?: boolean;
};
export type ActivityRunDetail = { revision: number; run?: ActivityRun };
export type ActivityRecord = {
  id: string;
  revision: number;
  source: ActivitySource;
  kind: 'task' | 'alert' | 'message';
  severity: ActivitySeverity;
  createdAt: string;
  updatedAt: string;
  observedAt?: string;
  finishedAt?: string;
  parentId?: string;
  presentation: ActivityPresentation;
  readonly actor?: ActivityActor;
  readonly origin?: ActionOrigin;
  action?: ActionPin;
  readonly retryRootId?: string;
  readonly attempt?: number;
  readonly retryEligible?: boolean;
  readonly retrySuperseded?: boolean;
  readonly typeTarget?: TypeActionTarget;
  readonly batchSize?: number;
  readonly batchChild?: boolean;
  readonly batchSkipped?: boolean;
  /** The run never began: nobody answered its question in time. */
  readonly unanswered?: boolean;
  /** The run never began: the person who started it said no to its question. */
  readonly declined?: boolean;
  /** A person stopped watching it, and its work goes on. Its state is `cancelled`. */
  readonly unfollowed?: boolean;
  /** The person's stop is not known to have reached the plugin: the host gives it again while the run lives. */
  readonly stopPending?: boolean;
  /** The provider answered that it did not make the write, before anything of the run was reported. */
  readonly refused?: boolean;
  readonly run?: ActivityRunSummary;
  /** The run waits for the answer to its question. */
  readonly asking?: boolean;
  /** When that question was answered, RFC 3339: the work began then. */
  readonly answeredAt?: string;
  /** How often a message was told, where that is more than once. */
  readonly count?: number;
  /** When it was told last, RFC 3339, where that is more than once. */
  readonly repeatedAt?: string;
  /** Where a message comes from. What a page says has no source, for a page proves none. */
  readonly via?: 'host' | 'process' | 'page';
  /** The plugin that the page of a message says it is of. */
  readonly page?: string;
  data?: Value;
  task?: {
    state: TaskState;
    cancellation: 'unsupported' | 'available' | 'requested' | 'acknowledged';
    cancelEffect?: ActionCancellation;
    unknownReason?: string;
  };
  alert?: {
    key: string;
    state: 'firing' | 'resolved' | 'unknown';
    occurrences: number;
    acknowledgedAt?: string;
    snoozedUntil?: string;
  };
  visibility: { collapsed: boolean; toastDismissed: boolean; read: boolean };
};
export type ActivitySnapshot = { revision: number; records: ActivityRecord[] };
export type ActivityChange = { revision: number; records?: ActivityRecord[]; removedIds?: string[] };
export type ActivitySubscription = { id: string; snapshot: ActivitySnapshot };
export type ActivityObservationError = { id: string; pluginID: string; message: string };
export type ActivitySpec = {
  presentation: ActivityPresentation;
  source?: ActivitySource;
  severity?: ActivitySeverity;
  parentId?: string;
};
export type BeginTaskRequest = ActivitySpec;
export type ReportTaskRequest = {
  id: string;
  presentation: ActivityPresentation;
  state?: 'running' | 'paused';
  observedAt?: string;
};
export type FinishTaskRequest = {
  id: string;
  state: 'succeeded' | 'failed' | 'cancelled' | 'unknown';
  presentation?: ActivityPresentation;
};
export type AlertRequest = ActivitySpec & { key: string; observedAt: string };
export type ResolveAlertRequest = { key: string; observedAt: string };
export type SetPresentationRequest = {
  id: string;
  collapsed?: boolean;
  toastDismissed?: boolean;
  read?: boolean;
  snoozedUntil?: string;
  acknowledged?: boolean;
};
export type StartResourceActionRequest = {
  pluginID: string;
  request: ActionRequest;
  presentation: ActivityPresentation;
};
export type ActivityFilter = 'all' | 'active' | 'attention';
/** Callbacks are trusted, same-session UI behavior. They never cross the host bridge. */
export type DiagnosticAction = { label: string; onClick: () => void | Promise<void> };
export type NotificationOptions = {
  title: string;
  severity: ActivitySeverity;
  details?: string;
  actions?: Array<ActivityAction | DiagnosticAction>;
};
