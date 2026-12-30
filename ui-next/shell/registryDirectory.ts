import { skipToken, useQuery } from '@tanstack/react-query';
import * as RegistryService from '../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/registryservice';
import type { RegistryList as RegistryDirectory } from '../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/models';

export type {
  Registry as ConfiguredRegistry,
  RegistryList as RegistryDirectory,
  SharedRegistry,
  SharedSignIn,
} from '../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/models';

export const REGISTRY_DIRECTORY_KEY = ['registry-directory'] as const;
export const REGISTRIES_CHANGED = 'plugin/registries_changed';
export const DEFAULT_REGISTRY_ID = 'registry';
/** The registry of plugins shared with the person (`sharedRegistryID` in `backend/pkg/plugin/shared_registry.go`). */
export const SHARED_REGISTRY_ID = 'shared';
export const REGISTRY_SETTINGS_TARGET = '/settings?category=extensions';
/** The category of the host's settings that says where the registry is, which key signs what it lists and which channels it offers (`registry_url`, `registry_public_key`, `show_feature_channels`: `syncRegistryURL` in `backend/pkg/plugin/manager.go`). A commit that wrote to it is what makes the window's registry reads stale; a commit to another category is none of their business. */
export const REGISTRY_SETTINGS_CATEGORY = 'developer';

export const readRegistryDirectory = RegistryService.ListRegistries;

export function useRegistryDirectory(read: (() => Promise<RegistryDirectory>) | undefined) {
  return useQuery({
    queryKey: REGISTRY_DIRECTORY_KEY,
    queryFn: read === undefined ? skipToken : async () => read(),
    staleTime: 5 * 60_000,
    retry: false,
    refetchOnWindowFocus: false,
    networkMode: 'always',
  });
}
