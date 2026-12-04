import { DevServerManager, PluginManager } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';
import type { QueryClient } from '@tanstack/react-query';
import { INVENTORY_KEY } from '../../plugins/host/useInstalledPlugins';
import { isNativeWindow } from '../core/native';
import { channelOf, type Marketplace } from './core/catalog';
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

const marketplace: Marketplace = {
  catalog: async () => (await PluginManager.ListAvailablePlugins()) ?? [],
  releases: async (id, channel, page, signal) => {
    signal.throwIfAborted();
    const call = PluginManager.GetMarketplaceReleaseHistory(id, channel, page);
    const cancel = () => {
      void call.cancel().catch(() => undefined);
    };

    signal.addEventListener('abort', cancel, { once: true });
    try {
      const history = await call;
      return { ...history, versions: history.versions ?? [] };
    } finally {
      signal.removeEventListener('abort', cancel);
    }
  },
  channels: async (id) => {
    const { channels } = await PluginManager.GetPluginReleaseState(id);
    return (channels ?? []).filter(({ status }) => status === 'active').map(({ channel }) => channel);
  },
  readme: async (id) => PluginManager.GetPluginReadme(id),
  reviews: async (id, page) => (await PluginManager.GetPluginReviews(id, page)) ?? [],
  install: async (id, release, explicitChannel, previous) => PluginManager.InstallMarketplaceRelease(id, {
    version: release.version,
    channel: channelOf(release),
    registrySource: release.registry_source,
    artifactChecksum: release.artifact_checksum,
    pinChannel: explicitChannel,
    previousVersion: previous?.version ?? null,
    previousChannel: previous?.channel ?? '',
    previousRevision: previous?.revision ?? '',
  }),
};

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
  readInstalledReadme: async (id, revision) => PluginManager.GetInstalledPluginReadme(id, revision),
  local: isNativeWindow() ? {
    pick: async (kind) => PluginManager.PickNewLocalPlugin(kind === 'folder'),
    install: async (token) => PluginManager.InstallNewLocalPlugin(token),
  } : undefined,
};
