import { DevServerManager, PluginManager, ResourceClient } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';
import type { QueryClient } from '@tanstack/react-query';
import * as RegistryService from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/registryservice';
import { windowViewFiles } from './viewFiles';
import { isNativeWindow } from '../core/native';
import { readRegistryDirectory, type ConfiguredRegistry } from '../registryDirectory';
import type { SharedClient } from './sharedRegistry';
import {
  channelOf,
  isPortableTheme,
  type RegistryClient,
  type ReleaseHistory,
} from './core/catalog';
import type { PluginActions } from './core/model';
import type { InventoryEntry } from './core/types';
import type { DevelopmentClient } from './Development';
import type { PluginsPageDeps } from './PluginsPage';

// The Plugins page over the real host (the runtime's bound `PluginManager` and `Events`). Everything the page does to the host goes through these functions, so a test or a probe gives the page others (`PluginsPageDeps`).

/** The query of the host's inventory, which the window reads too (`useInstalledPlugins`). */
export const INVENTORY_KEY = ['plugins'] as const;

/** The host's inventory: every plugin it holds, in no order (a Go map). */
const read = async (): Promise<readonly InventoryEntry[]> =>
  (await PluginManager.ListPlugins()) ?? [];

const actions: PluginActions = {
  reload: async (id) => PluginManager.ReloadPlugin(id),
  setEnabled: async (id, enabled) => PluginManager.SetPluginEnabled(id, enabled),
  uninstall: async (id) => PluginManager.UninstallPlugin(id),
  resolve: async (id, restore) => PluginManager.ResolveInterruptedInstall(id, restore),
};

async function readBound<T>(
  call: Promise<T> & { cancel: () => Promise<unknown> },
  signal: AbortSignal,
): Promise<T> {
  const cancel = () => {
    void call.cancel().catch(() => undefined);
  };

  signal.addEventListener('abort', cancel, { once: true });
  try {
    return await call;
  } finally {
    signal.removeEventListener('abort', cancel);
  }
}

async function readReleaseHistory(
  call: Promise<ReleaseHistory> & { cancel: () => Promise<unknown> },
  signal: AbortSignal,
): Promise<ReleaseHistory> {
  const history = await readBound(call, signal);
  return { ...history, versions: history.versions ?? [] };
}

/** The built-in registry's client; a configured registry's client is made from it by `registryClientFor`. */
const primary: RegistryClient = {
  catalog: async () => (await PluginManager.ListAvailablePlugins()) ?? [],
  releases: async (id, channel, page, signal) => {
    signal.throwIfAborted();
    return readReleaseHistory(
      PluginManager.GetBuiltinRegistryReleaseHistory(id, channel, page),
      signal,
    );
  },
  channels: async (id) => {
    const { channels } = await PluginManager.GetPluginReleaseState(id);
    return (channels ?? [])
      .filter(({ status }) => status === 'active')
      .map(({ channel }) => channel);
  },
  readme: async (id) => PluginManager.GetPluginReadme(id),
  reviews: async (id, page) => (await PluginManager.GetPluginReviews(id, page)) ?? [],
  themePresentation: async (id, release, signal) => {
    signal.throwIfAborted();
    return readBound(
      RegistryService.GetRegistryThemePresentation(
        release.registry_source,
        id,
        release.version,
        release.artifact_checksum,
      ),
      signal,
    );
  },
  themeImage: async (id, release, family, variant, signal) => {
    signal.throwIfAborted();
    return readBound(
      RegistryService.GetRegistryThemeImage(
        release.registry_source,
        id,
        release.version,
        release.artifact_checksum,
        family,
        variant.id,
        variant.preview_sha256,
      ),
      signal,
    );
  },
  install: async (id, release, explicitChannel, previous) =>
    PluginManager.InstallRegistryRelease(id, {
      version: release.version,
      channel: channelOf(release),
      registrySource: release.registry_source,
      artifactChecksum: release.artifact_checksum,
      requireDataOnly: isPortableTheme(release.capabilities),
      pinChannel: explicitChannel,
      previousVersion: previous?.version ?? null,
      previousChannel: previous?.channel ?? '',
      previousRevision: previous?.revision ?? '',
    }),
};

function registryClientFor(registry: ConfiguredRegistry): RegistryClient {
  if (registry.builtin) {
    return { ...primary, registry };
  }

  const { source } = registry;
  return {
    ...primary,
    registry,
    catalog: async () => (await RegistryService.ListRegistryPlugins(source)) ?? [],
    releases: async (id, channel, page, signal) => {
      signal.throwIfAborted();
      return readReleaseHistory(
        RegistryService.GetRegistryReleaseHistory(source, id, channel, page),
        signal,
      );
    },
    channels: async (id) => (await RegistryService.ListRegistryChannels(source, id)) ?? [],
    readme: async (id) => RegistryService.GetRegistryReadme(source, id),
    reviews: async (id, page) => (await RegistryService.GetRegistryReviews(source, id, page)) ?? [],
  };
}

function sharedClientFor(registry: ConfiguredRegistry): SharedClient {
  const client = registryClientFor(registry);
  return {
    ...client,
    themePresentation: undefined,
    themeImage: undefined,
    releases: async (...request) => ({ ...(await client.releases(...request)), prereleases: true }),
    listing: async () => {
      const { plugins, signInRequired } = await RegistryService.ListSharedPlugins(registry.source);
      return {
        plugins: (plugins ?? []).map((plugin) => ({ ...plugin, shared: true })),
        signInRequired,
      };
    },
  };
}

/** The inventory the window already holds (`useInstalledPlugins` reads it into the one query client), so the page's first frame has its list. */
function seed(queryClient: QueryClient): readonly InventoryEntry[] | undefined {
  const held = queryClient.getQueryData<readonly InventoryEntry[]>(INVENTORY_KEY);
  return Array.isArray(held) ? held : undefined;
}

const development: DevelopmentClient = {
  state: async (id) => {
    const state = await DevServerManager.GetDevServerState(id);
    return {
      managed: String(state.mode) === 'managed',
      rebuildable: String(state.goStatus) !== 'n/a',
      path: state.devPath,
      build: state.buildStatus,
      lastBuild: state.lastBuildTime,
    };
  },
  output: async (id) =>
    ((await DevServerManager.GetDevServerLogs(id, 200)) ?? []).map(
      ({ source, message }) => `[${source}] ${message.slice(0, 2_000)}`,
    ),
  rebuild: async (id) => DevServerManager.RebuildPlugin(id),
};

export const productionDeps: PluginsPageDeps = {
  read,
  actions,
  events: Events,
  seed,
  registry: primary,
  development,
  viewFiles: windowViewFiles,
  ends: async (id) => ResourceClient.ConnectionAlsoEnds(id, ''),
  kept: {
    read: async () => (await PluginManager.ListKeptPluginFiles()) ?? [],
    remove: async (id) => PluginManager.DeleteKeptPluginFiles(id),
  },
  registries: { list: readRegistryDirectory, client: registryClientFor },
  shared: {
    client: sharedClientFor,
    start: RegistryService.StartSharedSignIn,
    cancel: RegistryService.CancelSharedSignIn,
    signOut: RegistryService.SignOutShared,
  },
  readInstalledReadme: async (id, revision) => PluginManager.GetInstalledPluginReadme(id, revision),
  local: isNativeWindow()
    ? {
        installFile: async () => {
          const meta = await PluginManager.InstallFromPathPrompt();
          return meta === null
            ? null
            : { id: meta.id, name: meta.name || meta.id, version: meta.version };
        },
        pickFolder: async () => PluginManager.PickNewLocalPlugin(),
        linkFolder: async (token) => PluginManager.InstallNewLocalPlugin(token),
      }
    : undefined,
};
