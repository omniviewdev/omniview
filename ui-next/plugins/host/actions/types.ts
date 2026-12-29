import type {
  AccessRoute,
  ActionDescriptor,
  HostRecord,
  ResourceRecord,
  ResourceReference,
  TypeActionTarget,
} from '@omniviewdev/runtime/ui/v2';

import type { PartV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';

/** The plugin id the host's own entries are listed under, and the prefix of their action ids: every id that begins with it is the host's (the Go `ident.HostPlugin`). */
export const HOST_PLUGIN = 'omniview';

/** Whether a person is offered an action, in every menu, button, palette, batch and shortcut: not a hidden one, nor one for agents alone, nor a read that asks first. The one place that says so. */
export function isOfferedToPeople({
  hidden,
  presentation,
  effect,
  confirmation,
}: ActionDescriptor): boolean {
  return !(
    hidden === true ||
    presentation?.agentOnly === true ||
    (effect === 'read' && confirmation !== undefined)
  );
}

/** Whether menus and commands list a catalog's action: one that a person is offered, and neither one the host runs under its own name nor one a plugin's own view presents. */
export function isListedAction(descriptor: ActionDescriptor): boolean {
  return (
    !isHostActionID(descriptor.id) &&
    descriptor.effect !== 'open-ui' &&
    isOfferedToPeople(descriptor)
  );
}

/** Whether an action id is of the host's own form. A plugin's catalog never holds one, and no plugin lane runs one. */
export function isHostActionID(id: string): boolean {
  return id.startsWith(`${HOST_PLUGIN}/`);
}

/** The event that says the host's list changed. It carries no data: the window reads the list again. */
export const HOST_CATALOG_CHANGED = 'action/host-catalog/changed';

/** Names the entry of the host catalog that the delete flow reads. It declares nothing: the descriptor is the one `Service.ListHost` answers, and a catalog without it offers no delete. */
export const HOST_DELETE_ENTRY = 'omniview/resource.delete.v1';

/**
 * What an action is run on: the Go `actions.Target`. A graph result's resource, a signals subject and a finding's subject are one of these
 * without a conversion (`targetOfSubject`). A target with no `reference` and no `typeTarget` is a connection.
 */
export type ActionTargetV1 = {
  readonly pluginID: string;
  readonly route: AccessRoute;
  /** The plugin whose connection `route` names, where it is not `pluginID`: the catalog is then of the actions that run on it by a grant. No item carries it. */
  readonly owner?: string;
  readonly reference?: ResourceReference;
  /** Narrows what is meant for the person who reads it: one part of a resource that has no address of its own (the Go `resourcev2.Part`). The plugin is not sent it and no run records it. */
  readonly part?: PartV1;
  readonly typeTarget?: TypeActionTarget;
  /** Evidence for this reference only. Never carried by a projected action. */
  readonly record?: ResourceRecord;
  /** The record's values that the host left out because they may be secret (`HostRecord.covered`): the body holds `null` there, which says nothing of the object. */
  readonly covered?: HostRecord['covered'];
};

export type ActionRefV1 = { readonly action: string; readonly target: ActionTargetV1 };

export type ActionItemV1 = {
  readonly ref: ActionRefV1;
  readonly descriptor: ActionDescriptor;
  /** Negotiated separately from the pinned descriptor. Unknown until the provider answers. */
  readonly previewSupported?: boolean;
  readonly disabledReason?: string;
  /** Scalar input from this item's matching displayed record, never from the draft. */
  readonly expectedSourceRevision?: string;
  /** Only for a reference without an incarnation: what differs between two readings of the object, so that a new one is seen. */
  readonly unpinnedVersion?: string | symbol;
};

export function canPreview(item: ActionItemV1): boolean {
  return item.descriptor.preview === 'dryRun' && item.previewSupported !== false;
}
