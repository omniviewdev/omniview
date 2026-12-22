import { useOwnerPluginId } from './boundPlugin';

/**
 * Resolves the pluginID to use for API calls and event subscriptions.
 *
 * Prefers the plugin the render is for (`useOwnerPluginId`: the one the window
 * bound a plugin's code to, else the one of PluginContext). Falls back to an
 * explicit value when there is neither (e.g. host-app code calling a hook directly).
 */
export function useResolvedPluginId(explicit?: string): string {
  const resolved = useOwnerPluginId() ?? explicit;
  if (!resolved) {
    throw new Error(
      'pluginID must be provided either via PluginContext or as an explicit parameter',
    );
  }
  return resolved;
}
