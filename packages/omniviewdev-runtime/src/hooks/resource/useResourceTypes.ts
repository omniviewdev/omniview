import type { AccessRoute } from '../../resource/v2/domain';
import { useResolvedPluginId } from '../useResolvedPluginId';
import { useResourceCatalog } from './useResourceCatalog';

/**
 * Resource types a route advertises, for a screen that presents or depends on the catalog.
 *
 * The catalog is shared by every observer of the route. It is fetched once per connection
 * generation and stays fresh until a resolved target reports another catalog revision or
 * something invalidates it, so opening pages reads no catalog. A stale or failed catalog is
 * refreshed when a screen using this hook mounts or the window regains focus, even though the
 * app's QueryClient disables focus refetching. Use `useResourceType` for
 * consumers that mount per virtualized row: they never start a refresh by mounting.
 *
 * Catalogs are scoped to the connection's readiness generation, so a restarted or replaced
 * connection never serves its previous target's catalog.
 */
export const useResourceTypes = ({ pluginID: explicitPluginID, route, enabled = true }: { pluginID?: string; route: AccessRoute; enabled?: boolean }) => {
  const pluginID = useResolvedPluginId(explicitPluginID);
  const resourceTypes = useResourceCatalog({ pluginID, route, enabled, refresh: 'whenStale', select: (catalog) => catalog.types });
  return { resourceTypes };
};
