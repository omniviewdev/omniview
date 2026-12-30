import type { TabsStore } from '../../../shell';
import type { IconName } from '@omniviewdev/kit';
import { vi, type Mock } from 'vitest';
import type { ShellAccent } from '@omniviewdev/runtime/ui/pages/v1';
import type { ConnectionsApi } from '../connections';
import type {
  ActionResult,
  ConnectionActions,
  ConnectionsStore,
  HostConnections,
} from '../../../shell/connections/contracts';
import type { ConnectionState, HostConnection } from '../../../shell/connections/types';
import type { ConnectionsState } from '../../../shell/connections/types';
import type { PluginSource } from '../../loader/pluginSource';
import type { Cards } from '../../../shell/organization/contracts';
import { cardCalls } from '../organization/cardTesting';
import { folderActions } from '../organization/folderTesting';
import type { OrganizationStore } from '../../../shell/organization/contracts';
import type {
  OrganizationState,
  SaidFolder,
  SaidHome,
  SaidRow,
} from '../../../shell/organization/types';
import type { PluginEntry } from '../../loader/pluginStore';
import { addListener, tellAll } from '../../../listen';

// Test support only: nothing in the host imports this file. The window's stores as the tests of Home (`homePage.test.tsx`, `NoTabs.test.tsx`) need them: the plugins and the connections it reads, and the actions it calls, with no runtime and no host.

/** A plugin that is ready: what the rail lists it by, and the colour and glyph its tile wears on Home. */
export function readyEntry(
  id: string,
  name: string,
  over: { readonly order?: number; readonly icon?: IconName; readonly accent?: ShellAccent } = {},
): PluginEntry {
  return {
    id,
    name,
    phase: 'ready',
    contribution: {
      plugin: { name, accent: over.accent },
      rail: { icon: over.icon ?? 'layers', order: over.order },
      sidebar: { label: name, title: name, nodes: [] },
      pages: {},
      home: 'items',
    },
  };
}

export type FakePlugins = PluginSource & { readonly set: (next: readonly PluginEntry[]) => void };

/** A plugin store that says so when its list is replaced. */
export function pluginSource(initial: readonly PluginEntry[]): FakePlugins {
  let entries = initial;
  const listeners = new Set<() => void>();
  return {
    getSnapshot: () => entries,
    subscribe: (listener) => addListener(listeners, listener),
    set: (next) => {
      entries = next;
      tellAll(listeners);
    },
  };
}

/** One connection as the host's store lists it. */
export const connection = (
  plugin: string,
  key: string,
  name: string,
  state: ConnectionState = 'connected',
  over: Partial<
    Pick<
      HostConnection,
      | 'detail'
      | 'reason'
      | 'code'
      | 'labels'
      | 'busy'
      | 'face'
      | 'loggingIn'
      | 'sourceName'
      | 'moved'
      | 'since'
      | 'failure'
      | 'held'
      | 'unanswered'
    >
  > = {},
): HostConnection => ({ plugin, key, name, state, reason: undefined, ...over });

export type FakeStore = ConnectionsStore & {
  /** The state is replaced: a list is read, a read failed. */
  readonly set: (next: Partial<ConnectionsState>) => void;
  readonly refresh: Mock<ConnectionsStore['refresh']>;
};

/** A connection store that has read the given connections; `loaded: false` for one that has not read yet. */
export function connectionStore(
  connections: readonly HostConnection[],
  over: Partial<Pick<ConnectionsState, 'loaded' | 'failed' | 'reading'>> = {},
): FakeStore {
  let state: ConnectionsState = {
    loaded: true,
    read: new Set(connections.map(({ plugin }) => plugin)),
    failed: false,
    connections,
    ...over,
  };
  const listeners = new Set<() => void>();
  return {
    getSnapshot: () => state,
    relabel: () => undefined,
    subscribe: (listener) => addListener(listeners, listener),
    set: (next) => {
      state = { ...state, ...next };
      tellAll(listeners);
    },
    refresh: vi.fn<ConnectionsStore['refresh']>(async () => Promise.resolve()),
    changed: vi.fn<ConnectionsStore['changed']>(async () => Promise.resolve()),
    connect: vi.fn(async () => Promise.resolve({ status: 'connected' as const })),
    startUnasked: vi.fn(async () => Promise.resolve({ status: 'connected' as const })),
    startOver: vi.fn(async () => Promise.resolve({ status: 'connected' as const })),
    cancel: vi.fn(async () => Promise.resolve()),
    moves: () => undefined,
    onMoves: () => undefined,
    hold: vi.fn<ConnectionsStore['hold']>(() => ({
      ok: false,
      reason: 'This test does not hold connections.',
    })),
    reload: vi.fn<ConnectionsStore['reload']>(async () => Promise.resolve()),
    attach: vi.fn(() => () => undefined),
  };
}

type Named = readonly [plugin: string, key: string];
type SaidFolderOf = Omit<SaidFolder, 'rows'> & { readonly of?: readonly Named[] };

/** What the host says of these connections, all of them listed: the blocks by plugin and key, and what is said of a row. */
export function saidOf(
  connections: readonly HostConnection[],
  blocks: Partial<
    Pick<SaidHome, 'asks' | 'by' | 'headings' | 'keepers' | 'offers' | 'look' | 'unread' | 'last'>
  > & {
    /** The headings that are closed. */
    readonly closed?: readonly string[];
    readonly favourites?: readonly Named[];
    readonly recents?: readonly Named[];
    readonly folders?: readonly SaidFolderOf[];
    readonly rows?: Readonly<Record<string, Partial<SaidRow>>>;
  } = {},
): SaidHome {
  const rows = connections.map(({ plugin, key, name }): SaidRow => ({
    plugin,
    key,
    name,
    place: 'listed',
    ...blocks.rows?.[`${plugin}/${key}`],
  }));
  const at = (named: readonly Named[] = []): number[] =>
    named
      .map(([plugin, key]) => rows.findIndex((row) => row.plugin === plugin && row.key === key))
      .filter((index) => index >= 0);
  const plugins = [...new Set(rows.map((row) => row.plugin))].sort();
  const closed = (heading: string) => ({ closed: blocks.closed?.includes(heading) === true });
  const folders = (blocks.folders ?? []).map(({ of, ...folder }) => ({
    ...folder,
    ...closed(`folder:${folder.key}`),
    rows: at(of),
  }));
  return {
    rows,
    asks: blocks.asks ?? [],
    favourites: { rows: at(blocks.favourites), ...closed('favorites') },
    folders,
    loose: {
      rows: rows.flatMap((_, index) =>
        folders.some((folder) => folder.rows.includes(index)) ? [] : [index],
      ),
      ...closed('loose'),
    },
    headings: blocks.headings ?? [],
    offers: blocks.offers ?? ['environment'],
    by: blocks.by ?? (folders.length > 0 ? 'folder' : rows.length > 6 ? 'app' : 'none'),
    look: blocks.look,
    recents: { rows: at(blocks.recents) },
    apps: plugins.map((plugin) => ({
      plugin,
      name: plugin,
      ...closed(`app:${plugin}`),
      rows: rows.flatMap((row, index) => (row.plugin === plugin ? [index] : [])),
      last: blocks.recents?.find(([of]) => of === plugin)?.[1],
    })),
    unread: blocks.unread ?? [],
    keepers: blocks.keepers,
    last: blocks.last,
  };
}

export type FakeOrganization = OrganizationStore & {
  readonly say: (home: SaidHome | undefined, phase?: OrganizationState['phase']) => void;
  readonly opened: Mock<OrganizationStore['opened']>;
  readonly confirm: Mock<OrganizationStore['confirm']>;
  readonly putAway: Mock<OrganizationStore['putAway']>;
  readonly setLook: Mock<OrganizationStore['setLook']>;
  readonly retry: Mock<OrganizationStore['retry']>;
} & ReturnType<typeof cardCalls>;

/** A host that says what a test has it say. */
export function organizationStore(
  home?: SaidHome,
  phase: OrganizationState['phase'] = 'ready',
): FakeOrganization {
  let state: OrganizationState = { phase, home };
  const listeners = new Set<() => void>();
  return {
    ...cardCalls(),
    getSnapshot: () => state,
    subscribe: (listener) => addListener(listeners, listener),
    attach: () => () => undefined,
    last: (plugin) => state.home?.apps.find((app) => app.plugin === plugin)?.last,
    opened: vi.fn<OrganizationStore['opened']>(async () => Promise.resolve()),
    confirm: vi.fn<OrganizationStore['confirm']>(async () => Promise.resolve()),
    putAway: vi.fn<OrganizationStore['putAway']>(async () => Promise.resolve()),
    setLook: vi.fn<OrganizationStore['setLook']>(async () => Promise.resolve()),
    retry: vi.fn<OrganizationStore['retry']>(),
    say: (next, how = 'ready') => {
      state = { phase: how, home: next };
      tellAll(listeners);
    },
  };
}

export type FakeHost = HostConnections & {
  readonly store: FakeStore;
  readonly organization: FakeOrganization;
  readonly folders: ReturnType<typeof folderActions>;
  readonly cards: Cards & {
    readonly where: Mock<Cards['where']>;
    readonly edit: Mock<Cards['edit']>;
    readonly favourites: Mock<Cards['favourites']>;
  };
  readonly go: Mock<ConnectionActions['go']>;
  readonly removeFromHome: Mock<NonNullable<HostConnections['removeFromHome']>>;
  readonly disconnect: Mock<NonNullable<HostConnections['disconnect']>>;
};

/** What a window that knows these connections hands Home: the store, a host that says nothing is organized and actions that record what they were asked and say they worked. */
export function hostConnections(store: FakeStore): FakeHost {
  const worked = async (): Promise<ActionResult> => Promise.resolve({ ok: true });
  const go = vi.fn<ConnectionActions['go']>(worked);
  const organization = organizationStore();
  return {
    store,
    organization,
    folders: folderActions(),
    cards: {
      getSnapshot: () => undefined,
      subscribe: () => () => undefined,
      where: vi.fn<Cards['where']>((plugin) => {
        const { home } = organization.getSnapshot();
        return home === undefined
          ? undefined
          : home.keepers?.includes(plugin) === true
            ? 'app'
            : 'here';
      }),
      edit: vi.fn<Cards['edit']>(),
      close: vi.fn<Cards['close']>(),
      saved: vi.fn<Cards['saved']>(),
      unsaved: vi.fn(),
      favourites: vi.fn<Cards['favourites']>(async () => Promise.resolve(true)),
    },
    removeFromHome: vi.fn<NonNullable<HostConnections['removeFromHome']>>(),
    disconnect: vi.fn<NonNullable<HostConnections['disconnect']>>(),
    actions: {
      switchTab: vi.fn<ConnectionActions['switchTab']>(worked),
      pending: { of: () => undefined, subscribe: () => () => undefined },
      go,
      goOrSwitch: vi.fn<ConnectionActions['goOrSwitch']>(worked),
    },
    go,
  };
}

/** The calls of the host's connection API that a verb makes, for a test of another part that gives the window an API and never calls them: each one says so if it is. */
export const unusedVerbs: Pick<
  ConnectionsApi,
  'check' | 'stop' | 'accept' | 'remove' | 'rename' | 'load'
> = {
  accept: async () => Promise.reject(new Error('this test does not answer a moved connection')),
  check: async () => Promise.reject(new Error('this test does not check a connection')),
  stop: async () => Promise.reject(new Error('this test does not stop a connection')),
  remove: async () => Promise.reject(new Error('this test does not remove a connection')),
  rename: async () => Promise.reject(new Error('this test does not rename a connection')),
  load: async () => Promise.reject(new Error('this test does not load connections')),
};

/** A window's tabs, as far as a page asks them to keep something. */
export function pageTabs(): TabsStore {
  let kept: unknown;
  return {
    getSnapshot: () => ({}),
    selectors: { tab: () => ({ pageState: kept }) },
    setPageState: (_tab: string, value: unknown) => {
      kept = value;
    },
  } as unknown as TabsStore;
}
