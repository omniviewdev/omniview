import { skipToken, useQuery } from '@tanstack/react-query';
import * as RegistryService from '../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/registryservice';
import type { RegistryList as RegistryDirectory } from '../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/models';

export type { Registry as ConfiguredRegistry, RegistryList as RegistryDirectory } from '../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/models';

export const REGISTRY_DIRECTORY_KEY = ['registry-directory'] as const;
export const REGISTRIES_CHANGED = 'plugin/registries_changed';
export const DEFAULT_REGISTRY_ID = 'registry';
export const REGISTRY_SETTINGS_TARGET = '/settings?category=extensions';

export const readRegistryDirectory = RegistryService.ListRegistries;

export function useRegistryDirectory(read: (() => Promise<RegistryDirectory>) | undefined) {
  return useQuery({
    queryKey: REGISTRY_DIRECTORY_KEY, queryFn: read === undefined ? skipToken : async () => read(),
    staleTime: 5 * 60_000, retry: false, refetchOnWindowFocus: false, networkMode: 'always',
  });
}
