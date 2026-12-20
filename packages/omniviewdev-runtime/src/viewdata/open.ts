import type { HostSourceViewRequest } from '../resource/v2/host';
import { BINDING_VERSION, type Binding, type BindingProjection } from './binding';
import type { OpenRequest } from './client';
import type { ViewOpen } from './store';

/**
 * The `resources` binding that a resolved target and its update mode say, as the text the host reads (`omniview.binding/v1`). The binding names a plugin, a connection and a type, and no provider or
 * authority: the host resolves the target itself when it opens the view, so the binding is never stale against the catalog of its route.
 */
export function resourcesBindingText(pluginID: string, { target, updates }: HostSourceViewRequest): string {
  return JSON.stringify({
    binding: BINDING_VERSION, source: 'resources', plugin: pluginID,
    connection: target.route?.connection, type: target.type, scope: target.scope, representation: target.representation, updates,
  });
}

/**
 * What a window asks the host to open for a target it holds: the binding that the target says, the label of its records, and the provider and authority of the target. The binding names neither provider nor authority, and
 * the host resolves the target again when it opens the view, so the open carries them: the host refuses it (`RESET_REQUIRED`) when its own resolution is of another, and every open does, a reopen after a reconnect included.
 */
export function resourcesOpenRequest(pluginID: string, request: HostSourceViewRequest): OpenRequest {
  const { targetId, target } = request;
  return { binding: resourcesBindingText(pluginID, request), targetId, expectedProvider: target.provider, expectedAuthority: target.authority };
}

/**
 * What the store is asked to open for a binding. A reader of a binding holds no resolved target, so it gives the host no label for its records and no provider and authority to check the host's resolution against:
 * the host resolves the target itself, and answers the one it resolved (`ViewDataOpened.target`). The version of the format is written last, so that a value that came from elsewhere cannot name another.
 */
export function bindingOpenOf(binding: Binding, projection?: BindingProjection): ViewOpen {
  const text = JSON.stringify({ ...binding, binding: BINDING_VERSION });
  const request: OpenRequest = projection === undefined ? { binding: text } : { binding: text, projection: JSON.stringify(projection) };
  switch (binding.source) {
    case 'resources':
    case 'schema':
      return { request, pluginID: binding.plugin, resourceType: binding.type, connection: binding.connection };
    case 'object':
      return { request, pluginID: binding.plugin, resourceType: binding.subject.reference.address.type, connection: binding.subject.route.connection };
    case 'read':
      return { request, pluginID: binding.plugin, resourceType: binding.target.reference?.address.type ?? binding.target.typeTarget?.type ?? '', connection: binding.target.route?.connection, readAction: true };
  }
}
