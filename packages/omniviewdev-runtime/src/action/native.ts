import { Events } from '@wailsio/runtime';
import type { AccessRoute, ActionRequest, ResourceReference } from '../resource/v2/domain';
import { observeResourceCall } from '../resource/v2/observeCall';
import { encodeActionEnvelopeJSON, encodeActionRequestJSON, encodeRequestJSON, encodeResourceActionRequestJSON } from '../resource/v2/requestJSON';
import { decodeActionCatalog, decodeActionDescriptor } from './catalogJSON';
import type { Approval, ChosenObject, HostActionRequest } from './hostTypes';
import { invokeAction, runAction } from './service';

export const GetActions = (pluginID: string, route: AccessRoute, type: string) =>
  invokeAction<string>('List', pluginID, route, type).then(decodeActionCatalog);

export const GetAction = (pluginID: string, route: AccessRoute, type: string, actionID: string) =>
  invokeAction<string>('Get', pluginID, route, type, actionID).then(decodeActionDescriptor);

function encodeAction(pluginID: string, lane: 'unary' | 'stream' | 'read' | 'run' | 'front', request: HostActionRequest, resourceOnly: boolean) {
  const routing = [pluginID, lane];
  if (resourceOnly) return encodeResourceActionRequestJSON(request, routing);
  return {
    encoded: encodeActionRequestJSON(request, routing),
    resourceType: request.reference?.address.type ?? request.typeTarget?.type,
  };
}

/**
 * One action, and what the host answers: its value, and for a page's run that goes on after the answer the id of its record. `lane` is the host lane it goes through: `unary` is a window's own run; `read` is a page's quiet read (the host runs only an action that reads); and `run` is
 * a page's run (the host asks in its own window and records it as a window's run, and bounds the runs in flight); `front` is the run of the page in front, whose question the window draws. The page lanes take a resource target, or none and no connection for an action of the plugin itself.
 */
export type ActionLane = 'unary' | 'read' | 'run' | 'front';

export const AnsweredAction = (pluginID: string, request: HostActionRequest, resourceOnly: boolean, beforeSend?: () => void, lane: ActionLane = 'unary', chosen?: ChosenObject, approval?: Approval) => {
  // A window's run with a chosen object has a lane of its own: the request and the object beside it.
  const { encoded, resourceType }: { encoded: string; resourceType?: string | undefined } = !chosen ? encodeAction(pluginID, lane, request, resourceOnly)
    : { encoded: encodeActionEnvelopeJSON({ request, ...{ chosen } }, [pluginID, 'chosen']) };
  beforeSend?.();
  return observeResourceCall('action', pluginID, runAction(pluginID, chosen ? 'chosen' : lane, encoded, approval), resourceType);
};

/** What a run on chosen objects takes: the owner's connection, the action as it was offered with its input, and what was chosen. */
export type PlannedActionRequest = Pick<ActionRequest, 'route' | 'action' | 'input' | 'expectedDescriptor'> & { readonly chosen: readonly ResourceReference[] };

/**
 * The run of an action that accepts chosen objects. The host has the plugin plan it, asks in its own window and writes; this call carries no yes. `StopPlan` with the same `token`, a UUID, stops it: this call is then still answered,
 * with what was written. Cancelling this call also withdraws what was not yet written, and hears nothing of the rest.
 */
export const PlanAction = (pluginID: string, request: PlannedActionRequest, token: string) =>
  observeResourceCall('action', pluginID, runAction(pluginID, 'plan', encodeActionRequestJSON({ ...request, token } as unknown as HostActionRequest, [pluginID, 'plan'])), request.chosen[0]?.address.type);

/** What stands in the chosen objects for the fields of such an action's form, in the shape of a form state (`SchemaProperty.path`). It runs nothing, and no code of the plugin that declares the action. */
export const PlannedForm = (pluginID: string, request: PlannedActionRequest) =>
  observeResourceCall('action', pluginID, runAction(pluginID, 'plan-form', encodeActionRequestJSON(request as unknown as HostActionRequest, [pluginID, 'plan-form'])), request.chosen[0]?.address.type);

/** Told each write of the run of `PlanAction` that `token` names as it begins, counted from 1; both numbers are zero where the person is asked again, about what is left. */
export const onPlanProgress = (token: string, told: (writing: number, of: number) => void) => Events.On('action/plan-progress', ({ data }) => {
  const said = data as { readonly token: string; readonly writing: number; readonly of: number } | undefined;
  if (said?.token === token) told(said.writing, said.of);
});

/** Stops the run of `PlanAction` that `token` names. What it wrote is said in that call's own answer. */
export const StopPlan = (pluginID: string, token: string) => runAction(pluginID, 'plan-stop', encodeRequestJSON({ token }, [pluginID, 'plan-stop']));

/** One finite action of the window, and its value. */
export const Action = (pluginID: string, request: HostActionRequest, resourceOnly: boolean) =>
  AnsweredAction(pluginID, request, resourceOnly).then(({ value }) => value);

export const StreamAction = (pluginID: string, request: HostActionRequest, resourceOnly = false, approval?: Approval) => {
  const { encoded, resourceType } = encodeAction(pluginID, 'stream', request, resourceOnly);
  const call = runAction(pluginID, 'stream', encoded, approval).then(({ handle }) => handle);
  return observeResourceCall('stream_action', pluginID, call, resourceType);
};
