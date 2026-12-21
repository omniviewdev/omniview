import type { AccessRoute, ActionDescriptor, ResourceRecord, ResourceReference, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';

export const BUILTIN_DELETE_ACTION = 'omniview/resource.delete.v1';

export type ActionTargetV1 = {
  readonly pluginID: string;
  readonly route: AccessRoute;
  readonly reference?: ResourceReference;
  readonly typeTarget?: TypeActionTarget;
  /** Evidence for this reference only. Never carried by a projected action. */
  readonly record?: ResourceRecord;
};

export type ActionRefV1 = {
  readonly action: string;
  readonly target: ActionTargetV1;
};

export type ActionItemV1 = {
  readonly ref: ActionRefV1;
  readonly descriptor: ActionDescriptor;
  /** Negotiated separately from the pinned descriptor. Unknown until the provider answers. */
  readonly previewSupported?: boolean;
  readonly disabledReason?: string;
  /** Scalar input from this item's matching displayed record, never from the draft. */
  readonly expectedSourceRevision?: string;
};

export function canPreview(item: ActionItemV1): boolean {
  return item.descriptor.preview === 'dryRun' && item.previewSupported !== false;
}
