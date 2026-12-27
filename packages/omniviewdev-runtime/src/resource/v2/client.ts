import { Call, Events, type CancellablePromise } from '@wailsio/runtime';
import { Action as nativeAction, GetAction as nativeGetAction, GetActions as nativeGetActions, StreamAction as nativeStreamAction } from '../../action/native';
import { invokeAction } from '../../action/service';
import type { ActionEvent } from '../../action/types';
import { projectActivityPresentation } from '../../activity/proposals';
import type {
  AccessRoute,
  ActionRequest,
  Catalog as CatalogResult,
  CatalogRequest,
  WriteOnlyValues,
  GetRequest,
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
  ResolvedResourceReference,
  ResolvedResourceTarget,
  ResolveReferenceRequest,
  ResolveTargetRequest,
} from './host';
import type { Connection, ConnectionStatus } from '../../bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
import { encodeRequestJSON, ResourceActionTargetError } from './requestJSON';
import { observeResourceCall } from './observeCall';
import type { ConnectionMetadataEnvelope } from '../../connection/metadata';
import type { ActivityPresentation } from '../../activity/types';
import { visualStore } from '../../visuals/host';

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper';
function invoke<T>(method: string, ...args: unknown[]): CancellablePromise<T> {
  return Call.ByName(`${service}.${method}`, ...args);
}

export const Features = (pluginID: string) => invoke<FeatureSet>('Features', pluginID);
export const GetConnectionMetadata = (pluginID: string, connectionID: string) =>
  invoke<ConnectionMetadataEnvelope>('GetConnectionMetadata', pluginID, connectionID);
export const RefreshConnectionMetadata = (pluginID: string, connectionID: string) =>
  invoke<ConnectionMetadataEnvelope>('RefreshConnectionMetadata', pluginID, connectionID);
/** A catalog as the host answers a window: what it found of the types' write-only values travels beside them. */
interface WindowCatalog { catalog: CatalogResult; writeOnly?: { readonly [type: string]: WriteOnlyValues } }
const withWriteOnly = ({ catalog, writeOnly }: WindowCatalog): CatalogResult => !writeOnly ? catalog : {
  ...catalog,
  types: catalog.types.map((type) => Object.hasOwn(writeOnly, type.type) ? { ...type, writeOnly: writeOnly[type.type] } : type),
};
/** The plugin's catalog as the host admits it, each type with what the host found of its write-only values. */
export const Catalog = (pluginID: string, request: CatalogRequest) => invoke<WindowCatalog>('Catalog', pluginID, request).then(withWriteOnly);
/** The same catalog with no type but one, for a window that holds the others. */
export const CatalogType = (pluginID: string, route: AccessRoute, type: string) => invoke<WindowCatalog>('CatalogType', pluginID, route, type).then(withWriteOnly);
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
export const Action = (pluginID: string, request: ActionRequest) => nativeAction(pluginID, request, true);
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
/** Stops a connection that operations run on, once the host has asked about them. False: none run, and nothing was asked or done. */
/** A person's answer to the notice of a moved connection: accepts the move that it named, and no later one. */
export const AcceptConnectionTarget = (pluginID: string, id: string, move: string) =>
  invoke<void>('AcceptConnectionTarget', pluginID, id, move);

export const StopConnectionInUse = (pluginID: string, id: string) =>
  invoke<boolean>('StopConnectionInUse', pluginID, id);
/** What else a disconnect of the connection ends, in the host's words, empty where that is nothing. */
export const ConnectionAlsoEnds = (pluginID: string, id: string) =>
  invoke<string>('ConnectionAlsoEnds', pluginID, id);
/** A person's Connect: it ends the hold of their Disconnect, and starts the connection. */
export const ConnectConnection = (pluginID: string, id: string) =>
  invoke<ConnectionStatus>('ConnectConnection', pluginID, id);
/** A person's Cancel of a start: one that runs is ended as `DisconnectConnection` ends it, and the host asks where more ends. One that did not begin is only taken back. */
export const CancelConnection = (pluginID: string, id: string) =>
  invoke<undefined>('CancelConnection', pluginID, id);
/** `ConnectConnection` for a connection whose login is not done: that login ends, and another begins. */
export const StartOverConnection = (pluginID: string, id: string) =>
  invoke<ConnectionStatus>('StartOverConnection', pluginID, id);
/** A person's Disconnect: the connection is stopped, and started for no one until `ConnectConnection`. `inUseOnly` as `StopConnectionInUse`: false, and nothing done, when nothing runs on it. */
export const DisconnectConnection = (pluginID: string, id: string, inUseOnly: boolean) =>
  invoke<boolean>('DisconnectConnection', pluginID, id, inUseOnly);
export const RemoveConnection = (pluginID: string, id: string) =>
  invoke<void>('RemoveConnection', pluginID, id);
/** Removes a connection that operations run on, as `StopConnectionInUse` stops one. */
export const RemoveConnectionInUse = (pluginID: string, id: string) =>
  invoke<boolean>('RemoveConnectionInUse', pluginID, id);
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
export const GetHealth = (pluginID: string, request: GetRequest, body: Value) =>
  invoke<ResourceHealth | null>(
    'GetHealth',
    pluginID,
    encodeRequestJSON({ request, body }, [pluginID]),
  );
/**
 * The values of a record that a page covers until the person asks for one, each as the steps to it from the root of the body: a member name, or an index of a list. The host says them for a type whose schema it has read, and
 * answers `UNAVAILABLE` for one it has not.
 */
export const ConcealedValues = (pluginID: string, route: AccessRoute, type: string, body: Value) =>
  invoke<Concealed>('ConcealedValues', pluginID, encodeRequestJSON({ route, type, body }, [pluginID]));
/** What a page is told of one record: the values it covers, and the members whose name the type's schema declares. Any other name is a key of a value, which is drawn as it is written. */
export type Concealed = { readonly covered: string[][]; readonly declared: string[][] };
export const GetResourceEvents = (pluginID: string, request: GetRequest, limit: number) =>
  invoke<ResourceEvent[]>('GetResourceEvents', pluginID, request, limit);
function captureResourceCatalogRoute({ connection }: AccessRoute, type: string): AccessRoute {
  if (typeof connection !== 'string' || connection === '' || typeof type !== 'string' || type === '') {
    throw new ResourceActionTargetError();
  }
  return { connection };
}

export const GetActions = (pluginID: string, route: AccessRoute, type: string) =>
  nativeGetActions(pluginID, captureResourceCatalogRoute(route, type), type);
export const GetAction = (pluginID: string, route: AccessRoute, type: string, actionID: string) =>
  nativeGetAction(pluginID, captureResourceCatalogRoute(route, type), type, actionID);
export const StreamAction = (pluginID: string, request: ActionRequest) => nativeStreamAction(pluginID, request, true);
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
