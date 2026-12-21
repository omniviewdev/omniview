import type { AccessRoute, ActionDescriptor, ResourceRecord, ResourceReference, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';

export const BUILTIN_DELETE_ACTION = 'omniview/resource.delete.v1';

/** One part of a resource that has no address of its own (the Go `resourcev2.Part`). It is for display: no action request carries it. */
export type ActionPartV1 = { readonly kind: string; readonly name: string };

/**
 * What an action is run on: the Go `actions.Target`. A graph result's resource, a signals subject and a finding's subject are one of these
 * without a conversion (`targetOfSubject`). A target with no `reference` and no `typeTarget` is a connection.
 */
export type ActionTargetV1 = {
  readonly pluginID: string;
  readonly route: AccessRoute;
  readonly reference?: ResourceReference;
  /** Narrows what is meant for the person who reads it. The plugin is not sent it and no run records it. */
  readonly part?: ActionPartV1;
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
