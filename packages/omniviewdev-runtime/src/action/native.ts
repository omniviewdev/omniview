import { projectActivityRecord } from '../activity/proposals';
import type { AccessRoute } from '../resource/v2/domain';
import { observeResourceCall } from '../resource/v2/observeCall';
import { encodeActionRequestJSON, encodeActivityRequestJSON, encodeResourceActionRequestJSON } from '../resource/v2/requestJSON';
import { decodeActionCatalog, decodeActionDescriptor } from './catalogJSON';
import type { HostActionRequest, HostStartResourceActionRequest } from './hostTypes';
import { invokeAction, runAction } from './service';

/** An empty type discovers connection actions, or plugin actions if the route is also empty. */
export const GetActions = (pluginID: string, route: AccessRoute, type: string) =>
  invokeAction<string>('List', pluginID, route, type).then(decodeActionCatalog);

export const GetAction = (pluginID: string, route: AccessRoute, type: string, actionID: string) =>
  invokeAction<string>('Get', pluginID, route, type, actionID).then(decodeActionDescriptor);

function encodeAction(pluginID: string, lane: 'unary' | 'stream', request: HostActionRequest, resourceOnly: boolean) {
  const routing = [pluginID, lane];
  if (resourceOnly) return encodeResourceActionRequestJSON(request, routing);
  return {
    encoded: encodeActionRequestJSON(request, routing),
    resourceType: request.reference?.address.type ?? request.typeTarget?.type,
  };
}

export const Action = (pluginID: string, request: HostActionRequest, resourceOnly: boolean, beforeSend?: () => void) => {
  const { encoded, resourceType } = encodeAction(pluginID, 'unary', request, resourceOnly);
  beforeSend?.();
  const call = runAction(pluginID, 'unary', encoded).then(({ value }) => value);
  return observeResourceCall('action', pluginID, call, resourceType);
};

export const StreamAction = (pluginID: string, request: HostActionRequest, resourceOnly = false) => {
  const { encoded, resourceType } = encodeAction(pluginID, 'stream', request, resourceOnly);
  const call = runAction(pluginID, 'stream', encoded).then(({ handle }) => handle);
  return observeResourceCall('stream_action', pluginID, call, resourceType);
};

export const startResourceAction = (request: HostStartResourceActionRequest, resourceOnly = false) => {
  const { pluginID } = request;
  const encoded = encodeActivityRequestJSON(request, [pluginID, 'tracked'], resourceOnly);
  return runAction(pluginID, 'tracked', encoded).then(({ record }) => projectActivityRecord(record));
};
