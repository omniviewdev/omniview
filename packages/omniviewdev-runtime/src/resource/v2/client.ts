import { Call, Events, type CancellablePromise } from '@wailsio/runtime';
import { decodeActionCatalog, decodeActionDescriptor } from '../../action/catalogJSON';
import { invokeAction, runAction } from '../../action/service';
import type { ActionEvent } from '../../action/types';
import { projectActivityPresentation } from '../../activity/proposals';
import type {
  AccessRoute,
  Catalog as CatalogResult,
  CatalogRequest,
  GetRequest,
  HostActionRequest,
  MutationRequest,
  Record,
  SchemaBinding,
  SchemaDocument,
  SchemaDocumentRequest,
  SchemaRequest,
  Value,
} from './domain';
import type {
  FeatureSet,
  RelationshipDescriptor,
  ResolvedRelationship,
  ResourceDefinition,
  ResourceEvent,
  ResourceGroup,
  ResourceHealth,
} from './ancillary';
import type {
  EditorSchemaResult,
  SchemaFieldsRequest,
  SchemaFieldsResult,
  TargetEditorSchemaRequest,
  TargetEditorSchemaResult,
} from './schema';
import type { CompletionRequest, CompletionResponse } from './authoring';
import type { QuerySpec } from './query';
import { ErrorTypes, type AppError } from '../../errors/types';
import { onEventsReconnect } from '../../eventsReconnect';
import type {
  ConnectionProfile,
  ConnectionProfileCredentials,
  ConnectionProfileResult,
  FiniteQueryResult,
  HostConnectionState,
  HostEnumerateRequest,
  HostGetRequest,
  HostNativeQueryRequest,
  HostRecord,
  HostSourcePage,
  HostSourceStates,
  HostSourceViewOpened,
  HostSourceViewRequest,
  ResolvedResourceReference,
  ResolvedResourceTarget,
  ResolveReferenceRequest,
  ResolveTargetRequest,
} from './host';
import type { Connection } from '../../bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
import { encodeActionRequestJSON, encodeRequestJSON } from './requestJSON';
import { observeFrontendOperation } from '../../telemetry/frontendSpans';
import type { FrontendSpanAttributes } from '../../telemetry/frontendSpanSchema';
import type { ConnectionMetadataEnvelope } from '../../connection/metadata';
import type { ActivityPresentation } from '../../activity/types';
import { visualStore } from '../../visuals/host';

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper';
function invoke<T>(method: string, ...args: unknown[]): CancellablePromise<T> {
  return Call.ByName(`${service}.${method}`, ...args);
}

function observeResourceCall<T>(
  operation: 'get' | 'enumerate' | 'native_query' | 'mutate' | 'action' | 'stream_action',
  pluginID: string,
  call: CancellablePromise<T>,
  resourceType?: string,
): CancellablePromise<T> {
  const attrs: FrontendSpanAttributes = { operation, plugin_id: pluginID };
  if (resourceType) attrs.resource_type = resourceType;
  return observeFrontendOperation('frontend.resource.call', attrs, call);
}
function actionResourceType(request: HostActionRequest): string | undefined {
  return request.reference?.address.type ?? request.typeTarget?.type;
}

export const Features = (pluginID: string) => invoke<FeatureSet>('Features', pluginID);
export const GetConnectionMetadata = (pluginID: string, connectionID: string) =>
  invoke<ConnectionMetadataEnvelope>('GetConnectionMetadata', pluginID, connectionID);
export const RefreshConnectionMetadata = (pluginID: string, connectionID: string) =>
  invoke<ConnectionMetadataEnvelope>('RefreshConnectionMetadata', pluginID, connectionID);
export const Catalog = (pluginID: string, request: CatalogRequest) =>
  invoke<CatalogResult>('Catalog', pluginID, request);
// A read's records hand their visuals to the window's store before its caller sees them; the cancellable promise itself is what is returned.
const admitRecord = (record: HostRecord) => {
  visualStore.admit(record.addressKey, record.visuals);
};
const admitPage = (page: HostSourcePage) => {
  for (const record of page.records) visualStore.admit(record.addressKey, record.visuals);
};
const ignore = () => undefined;
export const Get = (pluginID: string, request: HostGetRequest) => {
  const call = invoke<HostRecord>('Get', pluginID, request);
  call.then(admitRecord, ignore);
  return observeResourceCall('get', pluginID, call, request.request.reference.address.type);
};
export const Enumerate = (pluginID: string, request: HostEnumerateRequest) => {
  const call = invoke<HostSourcePage>('Enumerate', pluginID, request);
  call.then(admitPage, ignore);
  return observeResourceCall('enumerate', pluginID, call, request.request.target.type);
};
export const NativeQuery = (pluginID: string, request: HostNativeQueryRequest) => {
  const call = invoke<HostSourcePage>('NativeQuery', pluginID, encodeRequestJSON(request, [pluginID]));
  call.then(admitPage, ignore);
  return observeResourceCall('native_query', pluginID, call, request.request.target.type);
};
export const QueryOnce = (pluginID: string, request: QuerySpec) =>
  invoke<FiniteQueryResult>('QueryOnce', pluginID, encodeRequestJSON(request, [pluginID]));
export const Mutate = (pluginID: string, request: MutationRequest) =>
  observeResourceCall(
    'mutate',
    pluginID,
    invoke<Record>('Mutate', pluginID, encodeRequestJSON(request, [pluginID])),
    request.reference.address.type,
  );
export const Action = (pluginID: string, request: HostActionRequest) =>
  observeResourceCall(
    'action',
    pluginID,
    runAction(pluginID, 'unary', encodeActionRequestJSON(request, [pluginID, 'unary']))
      .then(({ value }) => value),
    actionResourceType(request),
  );
export const ResolveTarget = (pluginID: string, request: ResolveTargetRequest) =>
  invoke<ResolvedResourceTarget>('ResolveTarget', pluginID, request);
export const ResolveReference = (pluginID: string, request: ResolveReferenceRequest) =>
  invoke<ResolvedResourceReference>('ResolveReference', pluginID, request);
export const ResolveSchema = (pluginID: string, request: SchemaRequest) =>
  invoke<SchemaBinding>('ResolveSchema', pluginID, request);
export const GetSchemaDocument = (pluginID: string, request: SchemaDocumentRequest) =>
  invoke<SchemaDocument>('GetSchemaDocument', pluginID, request);
export const GetAllConnectionStates = () =>
  invoke<{ [pluginID: string]: HostConnectionState[] }>('GetAllConnectionStates');
export const ListConnectionProfiles = (pluginID: string) =>
  invoke<ConnectionProfile[]>('ListConnectionProfiles', pluginID);
export const SaveConnectionProfile = (
  pluginID: string,
  connection: Connection,
  credentials?: ConnectionProfileCredentials,
) =>
  invoke<ConnectionProfileResult>(
    'SaveConnectionProfile',
    pluginID,
    encodeRequestJSON(connection, [pluginID]),
    credentials ?? null,
  );
export const ImportConnectionProfile = (pluginID: string, id: string) =>
  invoke<ConnectionProfileResult>('ImportConnectionProfile', pluginID, id);
export const ResetConnectionProfile = (pluginID: string, id: string) =>
  invoke<ConnectionProfileResult>('ResetConnectionProfile', pluginID, id);
export const RemoveConnection = (pluginID: string, id: string) =>
  invoke<void>('RemoveConnection', pluginID, id);
export const RenameConnection = (pluginID: string, id: string, name: string) =>
  invoke<void>('RenameConnection', pluginID, id, name);
export const GetResourceGroups = (pluginID: string, route: AccessRoute) =>
  invoke<ResourceGroup[]>('GetResourceGroups', pluginID, route);
export const GetResourceDefinition = (pluginID: string, route: AccessRoute, type: string) =>
  invoke<ResourceDefinition>('GetResourceDefinition', pluginID, route, type);
export const GetSchemaFields = (pluginID: string, request: SchemaFieldsRequest) =>
  invoke<SchemaFieldsResult>('GetSchemaFields', pluginID, request);
export const CompletePredicate = (pluginID: string, request: CompletionRequest) =>
  invoke<CompletionResponse>('CompletePredicate', pluginID, request);
export const ResolveEditorSchema = (pluginID: string, request: SchemaRequest) =>
  invoke<EditorSchemaResult>('ResolveEditorSchema', pluginID, request);
export const ResolveTargetEditorSchema = (pluginID: string, request: TargetEditorSchemaRequest) =>
  invoke<TargetEditorSchemaResult>('ResolveTargetEditorSchema', pluginID, request);
export const GetRelationships = (pluginID: string, route: AccessRoute, type: string) =>
  invoke<RelationshipDescriptor[]>('GetRelationships', pluginID, route, type);
export const ResolveRelationships = (pluginID: string, request: GetRequest) =>
  invoke<ResolvedRelationship[]>('ResolveRelationships', pluginID, request);
export const GetHealth = (pluginID: string, request: GetRequest, body: Value) =>
  invoke<ResourceHealth | null>(
    'GetHealth',
    pluginID,
    encodeRequestJSON({ request, body }, [pluginID]),
  );
export const GetResourceEvents = (pluginID: string, request: GetRequest, limit: number) =>
  invoke<ResourceEvent[]>('GetResourceEvents', pluginID, request, limit);
/** An empty type discovers connection actions, or plugin actions if the route is also empty. */
export const GetActions = (pluginID: string, route: AccessRoute, type: string) =>
  invokeAction<string>('List', pluginID, route, type).then(decodeActionCatalog);
export const GetAction = (pluginID: string, route: AccessRoute, type: string, actionID: string) =>
  invokeAction<string>('Get', pluginID, route, type, actionID).then(decodeActionDescriptor);
export const StreamAction = (pluginID: string, request: HostActionRequest) =>
  observeResourceCall(
    'stream_action',
    pluginID,
    runAction(pluginID, 'stream', encodeActionRequestJSON(request, [pluginID, 'stream']))
      .then(({ handle }) => handle),
    actionResourceType(request),
  );
export interface ActionSnapshot {
  sequence: number;
  event: ActionEvent<Value, AppError, ActivityPresentation>;
  terminal: boolean;
}
function projectActionSnapshot(snapshot: ActionSnapshot): ActionSnapshot {
  const { event } = snapshot;
  if (!event.activity) return snapshot;
  const activity = projectActivityPresentation(event.activity);
  return activity === event.activity ? snapshot : { ...snapshot, event: { ...event, activity } };
}
export const AttachStreamAction = (handleID: string) =>
  invokeAction<ActionSnapshot>('Attach', handleID).then(projectActionSnapshot);
// A terminal snapshot is retained for 30 seconds. Reconcile during that window
// even if the host retires observation or a notification is dropped.
const actionReconcileIntervalMs = 10_000;

/** Listen before the caller's first attach. Events only invalidate the owner-bound snapshot. */
export function ListenStreamAction(handleID: string, receive: (snapshot: ActionSnapshot) => void): () => void {
  let closed = false;
  let pending: CancellablePromise<ActionSnapshot> | undefined;
  let refresh = false;
  let sequence = 0;

  function pull(): void {
    if (closed) {
      return;
    }

    if (pending) {
      refresh = true;
      return;
    }

    void read();
  }

  async function read(): Promise<void> {
    let snapshot: ActionSnapshot;
    try {
      pending = AttachStreamAction(handleID);
      snapshot = await pending;
    } catch {
      if (closed) {
        return;
      }

      snapshot = {
        sequence: sequence + 1,
        terminal: true,
        event: {
          type: 'unknown',
          error: {
            type: ErrorTypes.RESOURCE_PARTIAL,
            title: 'Action outcome unknown',
            status: 422,
            detail: 'The host can no longer observe the action outcome.',
            code: 'ACTIVITY_OBSERVATION_LOST',
            recovery: 'none',
          },
        },
      };
    } finally {
      pending = undefined;
    }

    if (closed) {
      return;
    }

    const again = refresh;
    refresh = false;
    try {
      if (snapshot.sequence > sequence) {
        sequence = snapshot.sequence;
        if (snapshot.terminal) {
          stop();
        }

        receive(snapshot);
      }
    } finally {
      if (again && pending === undefined) {
        pull();
      }
    }
  }

  const stopEvents = Events.On(`action/stream/${handleID}`, event => {
    if (event.sender === undefined || event.sender === '') {
      pull();
    }
  });
  const stopReconnect = onEventsReconnect(pull);
  const timer = setInterval(pull, actionReconcileIntervalMs);

  function stop(): void {
    if (closed) {
      return;
    }

    closed = true;
    clearInterval(timer);
    stopEvents();
    stopReconnect();
    if (pending) {
      void Promise.resolve(pending.cancel()).catch(() => undefined);
      pending = undefined;
    }
  }

  return stop;
}
export const CancelStreamAction = (handleID: string) =>
  invokeAction<void>('Cancel', handleID);

export const OpenSourceView = (pluginID: string, request: HostSourceViewRequest) =>
  invoke<HostSourceViewOpened>('OpenSourceView', pluginID, request);
export const SyncSourceView = (pluginID: string, viewID: string) =>
  invoke<void>('SyncSourceView', pluginID, viewID);
export const RefreshSourceView = (pluginID: string, viewID: string) =>
  invoke<void>('RefreshSourceView', pluginID, viewID);
export const CloseSourceView = (pluginID: string, viewID: string) =>
  invoke<void>('CloseSourceView', pluginID, viewID);
export const GetSourceStates = (pluginID: string, route: AccessRoute) =>
  invoke<HostSourceStates>('GetSourceStates', pluginID, route);
export const RetryConnectionSources = (pluginID: string, route: AccessRoute) =>
  invoke<void>('RetryConnectionSources', pluginID, route);
export const ScopeValues = (pluginID: string, route: AccessRoute, dimension: string) =>
  invoke<string[]>('ScopeValues', pluginID, route, dimension);
export const WatchScopeValues = (pluginID: string, route: AccessRoute, dimension: string) =>
  invoke<string>('WatchScopeValues', pluginID, route, dimension);
export const CloseScopeValuesWatch = (pluginID: string, watchID: string) =>
  invoke<void>('CloseScopeValuesWatch', pluginID, watchID);

// Connection lifecycle remains independent of the resource domain.
export {
  CheckConnection,
  GetConnection,
  ListAllConnections,
  ListConnections,
  ListPlugins,
  LoadConnections,
  StartConnection,
  StopConnection,
  HasPlugin,
} from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper';
