import { vi, type Mock } from 'vitest';
import type { PluginEntry } from '../../../plugins/loader/pluginStore';
import type { PluginSource } from '../../../plugins/host/context/contributions';
import { fakeEvents, type FakeEvents } from '../../../plugins/testing';
import type { CatalogPlugin, RegistryClient, Release } from './catalog';
import type { ActionFailure, PluginActions, PluginsModelDeps } from './model';
import type { InventoryEntry } from './types';

// Test support for the page's model: an invented inventory, the window's plugin store as a table a test sets, and the host's actions as spies. Nothing but tests imports this.

/** An inventory entry of an invented plugin, as the host sends it. */
export function inventoryEntry(
  id: string,
  patch: Partial<Omit<InventoryEntry, 'metadata'>> & {
    readonly metadata?: Partial<InventoryEntry['metadata']>;
  } = {},
): InventoryEntry {
  const { metadata, ...rest } = patch;
  return {
    id,
    origin: 'external',
    enabled: true,
    phase: 'Running',
    devMode: false,
    releaseChannel: '',
    revision: `fixture-${id}`,
    declarationsKnown: metadata?.capabilities !== null,
    metadata: {
      name: id.charAt(0).toUpperCase() + id.slice(1),
      version: '1.0.0',
      description: `The ${id} plugin.`,
      category: 'Fixture',
      license: 'Apache-2.0',
      author: { name: 'Fixture Labs' },
      repository: '',
      website: '',
      tags: [],
      capabilities: ['resource'],
      ...metadata,
    },
    ...rest,
  };
}

export function catalogEntry(id: string, patch: Partial<CatalogPlugin> = {}): CatalogPlugin {
  return {
    id,
    name: id.charAt(0).toUpperCase() + id.slice(1),
    description: '',
    category: 'Fixture',
    tags: [],
    license: 'Apache-2.0',
    official: false,
    publisher_name: 'Fixture Labs',
    repository: '',
    url: '',
    download_count: 0,
    average_rating: 0,
    review_count: 0,
    latest_version: '2.0.0',
    latest_release_at: '2026-11-01T00:00:00Z',
    ...patch,
  };
}

export function publishedRelease(version: string, patch: Partial<Release> = {}): Release {
  return {
    version,
    channel: '',
    changelog: '',
    min_ide_version: '',
    max_ide_version: '',
    capabilities: [],
    published_at: '2026-11-01T00:00:00Z',
    compatible: true,
    compatibility_reason: '',
    artifact_size: 1024,
    artifact_checksum: 'a'.repeat(64),
    platform_available: true,
    registry_source: 'fixture-registry',
    ...patch,
  };
}

export function registryFixture(patch: Partial<RegistryClient> = {}): RegistryClient {
  return {
    catalog: async () => [],
    releases: async () => ({ versions: [], effectiveChannel: 'stable' }),
    channels: async () => [],
    readme: async () => '',
    reviews: async () => [],
    install: async () => {
      throw new Error('No fixture package was configured');
    },
    ...patch,
  };
}

export type FakeEntries = PluginSource & {
  readonly set: (entries: readonly PluginEntry[]) => void;
  readonly listeners: () => number;
};

/** The window's plugin store as a table: the entries it holds now, and the listeners on it. */
export function fakeEntries(initial: readonly PluginEntry[] = []): FakeEntries {
  let entries = initial;
  const listeners = new Set<() => void>();
  return {
    getSnapshot: () => entries,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    set: (next) => {
      entries = next;
      for (const listener of [...listeners]) {
        listener();
      }
    },
    listeners: () => listeners.size,
  };
}

export type Harness = {
  readonly deps: PluginsModelDeps;
  readonly events: FakeEvents;
  readonly entries: FakeEntries;
  readonly actions: { readonly [K in keyof PluginActions]: Mock<PluginActions[K]> };
  readonly read: Mock<() => Promise<readonly InventoryEntry[]>>;
  readonly retry: Mock<(id: string) => void>;
  readonly fail: Mock<(failure: ActionFailure) => void>;
  /** What the host would list now: the next read answers it. */
  readonly list: { current: readonly InventoryEntry[] };
};

/** A model's dependencies over invented plugins: the list the next read answers, spies for every call the model makes, and the events as a table. */
export function harness(
  plugins: readonly InventoryEntry[],
  overrides: Partial<PluginsModelDeps> = {},
): Harness {
  const events = fakeEvents();
  const entries = fakeEntries();
  const list = { current: plugins };
  const read = vi.fn<() => Promise<readonly InventoryEntry[]>>(async () => list.current);
  const retry = vi.fn<(id: string) => void>();
  const fail = vi.fn<(failure: ActionFailure) => void>();
  const actions = {
    reload: vi.fn<PluginActions['reload']>(async () => undefined),
    setEnabled: vi.fn<PluginActions['setEnabled']>(async () => undefined),
    uninstall: vi.fn<PluginActions['uninstall']>(async () => undefined),
    resolve: vi.fn<PluginActions['resolve']>(async () => undefined),
  };
  return {
    deps: { read, entries, events: events.source, actions, retry, fail, ...overrides },
    events,
    entries,
    actions,
    read,
    retry,
    fail,
    list,
  };
}

/** Lets what a promise settled run: the model's reads and calls answer on microtasks. */
export async function settle(): Promise<void> {
  for (let turn = 0; turn < 8; turn += 1) {
    await Promise.resolve();
  }
}
