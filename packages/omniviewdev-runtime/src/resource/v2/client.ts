import { Call, Events, type CancellablePromise } from '@wailsio/runtime';
import { invokeAction } from '../../action/service';
import type { ActionEvent } from '../../action/types';
import { projectActivityPresentation } from '../../activity/proposals';
import type {
  AccessRoute,
  Catalog as CatalogResult,
  CatalogRequest,
  Value,
  WriteOnlyValues,
} from './domain';
import type { FeatureSet } from './ancillary';
import { ErrorTypes, type AppError } from '../../errors/types';
import { onEventsReconnect } from '../../eventsReconnect';
import type { HostConnectionState, ResolvedResourceTarget, ResolveTargetRequest } from './host';
import type { ConnectionStatus } from '../../bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
import { encodeRequestJSON } from './requestJSON';
import type { ConnectionMetadataEnvelope } from '../../connection/metadata';
import type { ActivityPresentation } from '../../activity/types';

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
interface WindowCatalog {
  catalog: CatalogResult;
  writeOnly?: { readonly [type: string]: WriteOnlyValues };
}
const withWriteOnly = ({ catalog, writeOnly }: WindowCatalog): CatalogResult =>
  !writeOnly
    ? catalog
    : {
        ...catalog,
        types: catalog.types.map((type) =>
          Object.hasOwn(writeOnly, type.type) ? { ...type, writeOnly: writeOnly[type.type] } : type,
        ),
      };
/** The plugin's catalog as the host admits it, each type with what the host found of its write-only values. */
export const Catalog = (pluginID: string, request: CatalogRequest) =>
  invoke<WindowCatalog>('Catalog', pluginID, request).then(withWriteOnly);
/** The same catalog with no type but one, for a window that holds the others. */
export const CatalogType = (pluginID: string, route: AccessRoute, type: string) =>
  invoke<WindowCatalog>('CatalogType', pluginID, route, type).then(withWriteOnly);
export const ResolveTarget = (pluginID: string, request: ResolveTargetRequest) =>
  invoke<ResolvedResourceTarget>('ResolveTarget', pluginID, request);
/** The running plugins whose first list of connections the host does not have yet. */
export const ReadingConnections = () => invoke<string[] | null>('ReadingConnections');
export const GetAllConnectionStates = () =>
  invoke<{ [pluginID: string]: HostConnectionState[] }>('GetAllConnectionStates');
/** A person's answer to the notice of a moved connection: accepts the move that it named, and no later one. */
export const AcceptConnectionTarget = (pluginID: string, id: string, move: string) =>
  invoke<void>('AcceptConnectionTarget', pluginID, id, move);
/** What else a disconnect of the connection ends, in the host's words, empty where that is nothing. With an empty `id` it is what an uninstall of the plugin ends, on all of its connections, for the dialog that asks about one. */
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
/** A person's Disconnect: the connection is stopped, and started for no one until `ConnectConnection`. With `inUseOnly`, the answer is false, and nothing was asked or done, when no operation runs on it. */
export const DisconnectConnection = (pluginID: string, id: string, inUseOnly: boolean) =>
  invoke<boolean>('DisconnectConnection', pluginID, id, inUseOnly);
export const RemoveConnection = (pluginID: string, id: string) =>
  invoke<void>('RemoveConnection', pluginID, id);
/** Removes a connection that operations run on, once the host has asked about them. False: none run, and nothing was asked or done. */
export const RemoveConnectionInUse = (pluginID: string, id: string) =>
  invoke<boolean>('RemoveConnectionInUse', pluginID, id);
export const RenameConnection = (pluginID: string, id: string, name: string) =>
  invoke<void>('RenameConnection', pluginID, id, name);
/**
 * The values of a record that a page covers until the person asks for one, each as the steps to it from the root of the body: a member name, or an index of a list. The host says them for a type whose schema it has read, and
 * answers `UNAVAILABLE` for one it has not.
 */
export const ConcealedValues = (pluginID: string, route: AccessRoute, type: string, body: Value) =>
  invoke<Concealed>(
    'ConcealedValues',
    pluginID,
    encodeRequestJSON({ route, type, body }, [pluginID]),
  );
/** What a page is told of one record: the values it covers, and the members whose name the type's schema declares. Any other name is a key of a value, which is drawn as it is written. */
export type Concealed = { readonly covered: string[][]; readonly declared: string[][] };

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
export function ListenStreamAction(
  handleID: string,
  receive: (snapshot: ActionSnapshot) => void,
): () => void {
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

  const stopEvents = Events.On(`action/stream/${handleID}`, (event) => {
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
export const CancelStreamAction = (handleID: string) => invokeAction<void>('Cancel', handleID);

export const ScopeValues = (pluginID: string, route: AccessRoute, dimension: string) =>
  invoke<string[]>('ScopeValues', pluginID, route, dimension);
export const WatchScopeValues = (pluginID: string, route: AccessRoute, dimension: string) =>
  invoke<string>('WatchScopeValues', pluginID, route, dimension);
export const CloseScopeValuesWatch = (pluginID: string, watchID: string) =>
  invoke<void>('CloseScopeValuesWatch', pluginID, watchID);

// Connection lifecycle remains independent of the resource domain.
export {
  CheckConnection,
  ListConnections,
  LoadConnections,
  StartConnection,
  StopConnection,
} from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper';
