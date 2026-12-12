import { skipToken, useQuery } from '@tanstack/react-query';
import * as RegistryService from '../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/marketplaceregistryservice';
import type { MarketplaceRegistryList as RegistryDirectory } from '../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/models';

export type { MarketplaceRegistry as ConfiguredRegistry, MarketplaceRegistryList as RegistryDirectory } from '../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/models';

export const REGISTRY_DIRECTORY_KEY = ['marketplace-registry-directory'] as const;
export const REGISTRIES_CHANGED = 'plugin/registries_changed';
export const DEFAULT_REGISTRY_ID = 'marketplace';
export const REGISTRY_SETTINGS_TARGET = '/settings?category=extensions';

export const readRegistryDirectory = RegistryService.ListRegistries;

export function useRegistryDirectory(read: (() => Promise<RegistryDirectory>) | undefined) {
  return useQuery({
    queryKey: REGISTRY_DIRECTORY_KEY, queryFn: read === undefined ? skipToken : async () => read(),
    staleTime: 5 * 60_000, retry: false, refetchOnWindowFocus: false, networkMode: 'always',
  });
}
