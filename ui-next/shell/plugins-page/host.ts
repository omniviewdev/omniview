import { DevServerManager, PluginManager } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';
import type { QueryClient } from '@tanstack/react-query';
import * as RegistryService from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/marketplaceregistryservice';
import { INVENTORY_KEY } from '../../plugins/host/useInstalledPlugins';
import { isNativeWindow } from '../core/native';
import { readRegistryDirectory, type ConfiguredRegistry } from '../registryDirectory';
import { channelOf, isPortableTheme, type Marketplace, type ReleaseHistory } from './core/catalog';
import type { PluginActions } from './core/model';
import type { InventoryEntry } from './core/types';
import type { DevelopmentClient } from './Development';
import type { PluginsPageDeps } from './PluginsPage';

// The Plugins page over the real host (the runtime's bound `PluginManager` and `Events`). Everything the page does to the host goes through these functions, so a test or a probe gives the page others (`PluginsPageDeps`).

/** The host's inventory: every plugin it holds, in no order (a Go map). */
const read = async (): Promise<readonly InventoryEntry[]> => (await PluginManager.ListPlugins()) ?? [];

const actions: PluginActions = {
  reload: async (id) => PluginManager.ReloadPlugin(id),
  setEnabled: async (id, enabled) => PluginManager.SetPluginEnabled(id, enabled),
  uninstall: async (id) => PluginManager.UninstallPlugin(id),
};

async function readBound<T>(call: Promise<T> & { cancel: () => Promise<unknown> }, signal: AbortSignal): Promise<T> {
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

async function readReleaseHistory(call: Promise<ReleaseHistory> & { cancel: () => Promise<unknown> }, signal: AbortSignal): Promise<ReleaseHistory> {
  const history = await readBound(call, signal);
  return { ...history, versions: history.versions ?? [] };
}

const marketplace: Marketplace = {
  catalog: async () => (await PluginManager.ListAvailablePlugins()) ?? [],
  releases: async (id, channel, page, signal) => {
    signal.throwIfAborted();
    return readReleaseHistory(PluginManager.GetMarketplaceReleaseHistory(id, channel, page), signal);
  },
  channels: async (id) => {
    const { channels } = await PluginManager.GetPluginReleaseState(id);
    return (channels ?? []).filter(({ status }) => status === 'active').map(({ channel }) => channel);
  },
  readme: async (id) => PluginManager.GetPluginReadme(id),
  reviews: async (id, page) => (await PluginManager.GetPluginReviews(id, page)) ?? [],
  themePresentation: async (id, release, signal) => {
    signal.throwIfAborted();
    return readBound(RegistryService.GetMarketplaceThemePresentation(release.registry_source, id, release.version, release.artifact_checksum), signal);
  },
  themeImage: async (id, release, family, variant, signal) => {
    signal.throwIfAborted();
    return readBound(RegistryService.GetMarketplaceThemeImage(release.registry_source, id, release.version,
      release.artifact_checksum, family, variant.id, variant.preview_sha256), signal);
  },
  install: async (id, release, explicitChannel, previous) => PluginManager.InstallMarketplaceRelease(id, {
    version: release.version,
    channel: channelOf(release),
    registrySource: release.registry_source,
    artifactChecksum: release.artifact_checksum,
    dataOnlyTheme: isPortableTheme(release.capabilities),
    pinChannel: explicitChannel,
    previousVersion: previous?.version ?? null,
    previousChannel: previous?.channel ?? '',
    previousRevision: previous?.revision ?? '',
  }),
};

function marketplaceFor(registry: ConfiguredRegistry): Marketplace {
  if (registry.builtin) {
    return { ...marketplace, registry };
  }

  const { source } = registry;
  return {
    ...marketplace,
    registry,
    catalog: async () => (await RegistryService.ListRegistryPlugins(source)) ?? [],
    releases: async (id, channel, page, signal) => {
      signal.throwIfAborted();
      return readReleaseHistory(RegistryService.GetRegistryReleaseHistory(source, id, channel, page), signal);
    },
    channels: async (id) => (await RegistryService.ListRegistryChannels(source, id)) ?? [],
    readme: async (id) => RegistryService.GetRegistryReadme(source, id),
    reviews: async (id, page) => (await RegistryService.GetRegistryReviews(source, id, page)) ?? [],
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
    return { managed: String(state.mode) === 'managed', rebuildable: String(state.goStatus) !== 'n/a', path: state.devPath, build: state.buildStatus, lastBuild: state.lastBuildTime };
  },
  output: async (id) => ((await DevServerManager.GetDevServerLogs(id, 200)) ?? [])
    .map(({ source, message }) => `[${source}] ${message.slice(0, 2_000)}`),
  rebuild: async (id) => DevServerManager.RebuildPlugin(id),
};

export const productionDeps: PluginsPageDeps = {
  read, actions, events: Events, seed, marketplace, development,
  registries: { list: readRegistryDirectory, client: marketplaceFor },
  readInstalledReadme: async (id, revision) => PluginManager.GetInstalledPluginReadme(id, revision),
  local: isNativeWindow() ? {
    pick: async (kind) => PluginManager.PickNewLocalPlugin(kind === 'folder'),
    install: async (token) => PluginManager.InstallNewLocalPlugin(token),
  } : undefined,
};
