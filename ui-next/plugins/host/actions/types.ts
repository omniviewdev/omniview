import type { AccessRoute, ActionDescriptor, ResourceRecord, ResourceReference, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';

export const BUILTIN_DELETE_ACTION = '@host/delete';

export interface ActionTargetV1 {
  readonly pluginID: string;
  readonly route: AccessRoute;
  readonly reference?: ResourceReference;
  readonly typeTarget?: TypeActionTarget;
  /** Evidence for this reference only. Never carried by a projected action. */
  readonly record?: ResourceRecord;
}

export interface ActionRefV1 {
  readonly action: string;
  readonly target: ActionTargetV1;
}

export interface ActionItemV1 {
  readonly ref: ActionRefV1;
  readonly descriptor: ActionDescriptor;
  readonly disabledReason?: string;
}
