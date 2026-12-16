import type { HostSourceViewRequest } from '../resource/v2/host';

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
