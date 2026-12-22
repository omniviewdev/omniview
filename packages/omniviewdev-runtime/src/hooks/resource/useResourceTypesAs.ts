import type { AccessRoute } from '../../resource/v2/domain';
import { useResourceCatalog } from './useResourceCatalog';

/**
 * `useResourceTypes` of one plugin, whatever its caller names and wherever it renders: what the window hands the code of
 * a plugin, as `useBindingAs` is. The host's own: no entry of the runtime exports it.
 */
export const useResourceTypesAs = (pluginID: string, { route, enabled = true }: { route: AccessRoute; enabled?: boolean }) => {
  const resourceTypes = useResourceCatalog({ pluginID, route, enabled, refresh: 'whenStale', select: (catalog) => catalog.types });
  return { resourceTypes };
};
