import type { HostSourceViewRequest } from '../resource/v2/host';
import type { OpenRequest } from './client';

/** The version of the binding format: the value of the `binding` member of every binding. */
export const BINDING_VERSION = 'omniview.binding/v1';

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
