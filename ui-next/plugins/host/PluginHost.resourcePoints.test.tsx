import { MenuHost } from '@omniviewdev/kit';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { PluginManager } from '@omniviewdev/runtime/api';
import type * as Wails from '@wailsio/runtime';
import type { ExtensionEdge, ExtensionOffer } from '@omniviewdev/runtime/internal/extensions-v2';
import type {
  DetailPageV1,
  DetailSource,
  DetailTabContent,
  ListPageV1,
  ListPageViewV1,
  OverviewPageV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useCallback, useMemo, useSyncExternalStore } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { useNotices, type NoticesStore } from '../../shell';
import { memoryBindings } from '../../shell/chords/testing';
import { provideKeymapBindings } from '../../shell/chords/windowBindings';
import { STATE_VERSION, type TabsStore } from '../../shell/core/tabs';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import * as resourceService from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper';
import { ConnectionStatusCode } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
import { resetConnectionReadinessForTests } from '../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import {
  ColumnLayoutsContext,
  createColumnLayouts,
  type ColumnLayouts,
} from '../../page/columnLayout';
import { fakeBackend } from '../../page/columnLayout/testing';
import { acme } from '../testing';
import { ExtensionAuthority, type ExtensionSource } from './extensions/extensionAuthority';
import { ExtensionAuthorityContext } from './extensions/extensionAuthorityContext';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { ServesGate } from './extensions/ServesGate';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import sent from '../../../backend/pkg/actions/testdata/command/window.json?raw';
import { NO_ROUTE } from './pages/route';
import { addressKey } from '../../../packages/omniviewdev-runtime/src/resource/v2/addressKey';
import { CollectionRootSource } from '../../../packages/omniviewdev-runtime/src/resource/v2/extensionRoot';

// The host's own points of a resource, on pages and rows of a plugin that does nothing for them: no scope key, no outlet. The contributors own no type. What a contributor is told of the resource is the host's
// reading of it, which the fixture answers as the host's Go does, and never what the page's record says.

const host = vi.hoisted(() => ({
  /** What the host holds, by address key. */
  held: new Map<string, unknown>(),
  asks: [] as unknown[][],
  released: [] as unknown[][],
  told: new Set<(event: { data: unknown }) => void>(),
  confirm: vi.fn(),
  /** What runs a backend action on a resource, and what the provider answers of the person's right to it. */
  run: vi.fn(),
  access: vi.fn(),
  /** What the host answers of each label test. */
  label: 'yes',
  /** The backend actions of the plugin of the page. */
  actions: [] as unknown[],
  /** While it is set, what the host answers waits for it. */
  gate: undefined as Promise<void> | undefined,
  /** While it is set, every ask of the host fails. */
  failing: false,
  /** Whether the window's connection answers, and who is told when that changes. */
  phase: 'connected',
  /** Whether the connection's server stopped answering while the connection stays connected. */
  silent: false,
  phases: new Set<() => void>(),
}));
vi.mock('@wailsio/runtime', async (original) => {
  const actual = await original<typeof Wails>();
  return {
    ...actual,
    Events: {
      ...actual.Events,
      On: (name: string, listener: (event: { data: unknown }) => void) => {
        if (name !== 'resource/shown/changed') {
          return () => undefined;
        }

        host.told.add(listener);
        return () => {
          host.told.delete(listener);
        };
      },
    },
  };
});
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/shown', () => ({
  askShown: async (...args: unknown[]) => {
    host.asks.push(args);
    await host.gate;
    if (host.failing) {
      throw new Error('discovery failed');
    }

    const [, , key, , tests, names] = args as [
      string,
      string,
      string,
      number,
      ReadonlyArray<{ readonly label: string }>,
      readonly string[],
    ];
    // As the host does: of the facts that the object has, the ones the ask names.
    const held = host.held.get(key) as
      | { readonly facts?: Readonly<Record<string, unknown>> }
      | undefined;
    const resource = held?.facts
      ? {
          ...held,
          facts: Object.fromEntries(
            Object.entries(held.facts).filter(([name]) => names.includes(name)),
          ),
        }
      : held;
    // A label that starts with `no-` is one the resource does not have.
    return {
      labels: tests.map(({ label }) => (label.startsWith('no-') ? 'no' : host.label)),
      resource: resource ?? null,
    };
  },
  releaseShown: async (...args: unknown[]) => {
    host.released.push(args);
  },
}));
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/client', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  Catalog: async () => ({
    provider: 'acme',
    revision: '1',
    coverage: { kind: 'complete' },
    types: [{ type: 'items', facts: [{ name: 'phase', kind: 'string' }] }],
  }),
}));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness',
  async () => {
    const { useSyncExternalStore } = await import('react');
    const subscribe = (notify: () => void) => {
      host.phases.add(notify);
      return () => {
        host.phases.delete(notify);
      };
    };

    return {
      useConnectionReadiness: () => ({ phase: useSyncExternalStore(subscribe, () => host.phase) }),
    };
  },
);
vi.mock('./detail/serverAway', () => ({
  awayOf: () => ({
    now: () => (host.silent ? 'The source is unavailable.' : undefined),
    subscribe: (changed: () => void) => {
      host.phases.add(changed);
      return () => {
        host.phases.delete(changed);
      };
    },
  }),
}));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionGeneration', () => ({
  useConnectionGeneration: () => 1,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionQueryGuard', () => ({
  useConnectionQueryGuard: () => (_key: unknown, _signal: unknown, read: () => unknown) => read(),
}));
vi.mock('../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  GetActions: async () => host.actions,
  GetHostActions: async () => ({ revision: 0, actions: [] }),
  confirmExtensionCommand: host.confirm,
  startResourceAction: host.run,
  accessActions: host.access,
}));

const views = `System.register(['react/jsx-runtime'],function(ex){var jsx;return {setters:[function(m){jsx=m.jsx;}],execute:function(){
  ex('face',function Face(p){return jsx('p',{children:'Face '+JSON.stringify(p.input)});});
}};});`;
const features = `System.register([],function(ex){return {execute:function(){
  ex('tell',function(p){return {text:'About '+p.name+' '+p.id};});
  ex('purge',function(){return Promise.resolve({ok:true,message:'Purged'});});
}};});`;

const readAsset = vi.fn();
function assetRead(text: string): PromiseLike<string> & { cancel(): Promise<void> } {
  return Object.assign(Promise.resolve(text), { cancel: async () => undefined });
}

const ITEMS = [{ provider: 'acme', type: 'items' }];
function contributor(
  id: string,
  offers: readonly ExtensionOffer[],
  bindings: readonly ExtensionEdge[],
): ExtensionSource {
  return {
    id,
    generation: `${id}-life`,
    ordinaryReady: false,
    manifest: JSON.stringify({ schemaVersion: 2, id, points: [], offers, bindings }),
  };
}

const cogs = contributor(
  'cogs',
  [
    {
      id: 'face',
      label: 'Cog face',
      kind: 'view',
      protocol: 'host/resource-tab@1',
      requests: ['connection', 'id', 'name', 'plugin', 'scope', 'type', 'version'],
    },
    {
      id: 'tell',
      label: 'Describe cog',
      kind: 'menu',
      protocol: 'host/resource-item@1',
      requests: ['id', 'name'],
      action: { kind: 'info' },
    },
    {
      id: 'open',
      label: 'Show cog face',
      kind: 'menu',
      protocol: 'host/resource-item@1',
      requests: [],
      action: { kind: 'openView', point: 'host/resource-tab', offer: 'face' },
    },
    {
      id: 'purge',
      label: 'Purge cog',
      kind: 'menu',
      protocol: 'host/resource-item@1',
      requests: ['name', 'type'],
      action: { kind: 'command', confirm: { title: 'Purge?', body: 'It goes.', verb: 'Purge' } },
    },
  ],
  [
    { target: 'host/resource-tab', offer: 'face', when: [{ type: ITEMS }, { label: 'app' }] },
    { target: 'host/resource-item', offer: 'tell', when: [{ serves: ITEMS }] },
    { target: 'host/resource-item', offer: 'open' },
    { target: 'host/resource-item', offer: 'purge', when: [{ type: ITEMS }] },
  ],
);
const bolts = contributor(
  'bolts',
  [
    { id: 'face', label: 'Bolt face', kind: 'view', protocol: 'host/resource-tab@1', requests: [] },
    {
      id: 'tell',
      label: 'Describe bolt',
      kind: 'menu',
      protocol: 'host/resource-item@1',
      requests: ['id', 'name'],
      action: { kind: 'info' },
    },
  ],
  [
    { target: 'host/resource-tab', offer: 'face' },
    { target: 'host/resource-item', offer: 'tell' },
  ],
);
const tags = contributor(
  'tags',
  [
    {
      id: 'tagged',
      label: 'Tagged cog',
      kind: 'menu',
      protocol: 'host/resource-item@1',
      requests: ['id', 'name'],
      action: { kind: 'info' },
    },
    {
      id: 'wipe',
      label: 'Wipe cog',
      kind: 'menu',
      protocol: 'host/resource-item@1',
      requests: [],
      action: {
        kind: 'command',
        confirm: { title: 'Wipe?', body: 'All goes.', verb: 'Wipe', destructive: true },
      },
    },
  ],
  [
    { target: 'host/resource-item', offer: 'tagged', when: [{ label: 'app' }] },
    { target: 'host/resource-item', offer: 'wipe' },
  ],
);
const owner: ExtensionSource = {
  id: 'owner',
  generation: 'owner-life',
  ordinaryReady: true,
  manifest: JSON.stringify({ schemaVersion: 2, id: 'owner', points: [], offers: [], bindings: [] }),
};
/** The owner with a sidebar others put a tool in, and a plugin whose menu item of any resource opens its own tool there. */
const sidebarOwner: ExtensionSource = {
  ...owner,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: 'owner',
    offers: [],
    bindings: [],
    points: [
      {
        id: 'tools',
        label: 'Tools',
        kind: 'view',
        placement: 'sidebar',
        protocol: 'owner/tools@1',
        fields: {},
        contract: { package: '@unit/points', version: '1.0.0', export: 'tools' },
      },
    ],
  }),
};
const spanners = contributor(
  'spanners',
  [
    {
      id: 'tool',
      label: 'Spanner tool',
      kind: 'view',
      protocol: 'owner/tools@1',
      fields: {},
      requests: [],
    },
    {
      id: 'open-tool',
      label: 'Open spanners',
      kind: 'menu',
      protocol: 'host/resource-item@1',
      requests: [],
      action: { kind: 'openView', point: 'owner/tools', offer: 'tool' },
    },
  ],
  [
    { target: 'owner/tools', offer: 'tool' },
    { target: 'host/resource-item', offer: 'open-tool' },
  ],
);
const toolViews = `System.register(['react/jsx-runtime'],function(ex){var jsx;return {setters:[function(m){jsx=m.jsx;}],execute:function(){
  ex('tool',function Tool(){return jsx('p',{children:'Tool body'});});
}};});`;

const NO_LANE: readonly never[] = [];
const NO_SHELLS: readonly never[] = [];
type Row = { readonly key: string; readonly name: string };
function recordOf(
  name: string,
  {
    connection = 'west',
    incarnation = `uid-${name}`,
  }: { readonly connection?: string; readonly incarnation?: string } = {},
): HostRecord {
  return {
    key: name,
    addressKey: `key-${name}`,
    targetId: 'items',
    route: { connection },
    // What the page says of the object is not what a contributor is told.
    displayName: `Page words for ${name}`,
    record: {
      reference: {
        address: { provider: 'acme', authority: 'saved', type: 'items', scope: [], id: name },
        ...(incarnation === '' ? {} : { incarnation }),
      },
      body: {},
      representation: { id: 'v1', revision: '1' },
      coverage: { kind: 'complete', paths: [] },
    },
  };
}

function hold(name: string, called = `Held ${name}`): void {
  host.held.set(`key-${name}`, {
    reference: {
      address: { provider: 'acme', authority: 'saved', type: 'items', scope: [], id: name },
      incarnation: `uid-${name}`,
    },
    name: called,
    scope: [],
    version: 'v1',
  });
}

const changed = () => {
  act(() => {
    for (const listener of host.told) {
      listener({ data: { pluginId: '', connectionId: '', key: '' } });
    }
  });
};

const ROWS: readonly Row[] = Array.from({ length: 100 }, (_, at) => ({
  key: `r${String(at)}`,
  name: `row-${String(at)}`,
}));

type Mounted = {
  /** The record of a row's own page comes when this is called, and not with the page. */ readonly late?: boolean;
  readonly recordOfRow?: (name: string) => HostRecord;
  /** Is sent the record of the page on screen, as the host is. */ readonly shared?: (
    record: string,
  ) => void;
  /** The window's store of chosen columns and row buttons; a list without one offers neither. */ readonly layouts?: ColumnLayouts;
};
/** The Overview of the fixture's owner as typed content, which cards of others follow: its one section says `Owner facts`. */
const OWNED: DetailTabContent = {
  kind: 'overview',
  sections: [
    {
      id: 'facts',
      kind: 'kv',
      title: 'Owner facts',
      rows: [{ label: 'Type', cell: { kind: 'text', text: 'Wheel' } }],
    },
  ],
};

/** What a test does with a page once its record has gone silent and answered again. */
type AnsweredAgain = {
  readonly say: Awaited<ReturnType<typeof mount>>['say'];
  readonly authority: ExtensionAuthority;
  readonly disconnect: () => void;
  readonly answers: (next: HostRecord) => Promise<void>;
};

async function mount(
  kind: 'detail' | 'list' | 'summary',
  contributors: readonly ExtensionSource[] = [cogs, bolts],
  {
    late = false,
    recordOfRow = recordOf,
    overview = false,
    others = [],
    shared,
    layouts,
    owned = owner,
  }: Mounted & {
    readonly overview?: boolean;
    readonly others?: readonly PluginEntry[];
    readonly owned?: ExtensionSource;
  } = {},
) {
  const authority = new ExtensionAuthority();
  const sidebar = contributors.includes(spanners);
  await authority.replaceSources([...contributors, sidebar ? sidebarOwner : owned]);
  let record: HostRecord | undefined = recordOf('first');
  const listeners = new Set<() => void>();
  const subscribe = (notify: () => void) => {
    listeners.add(notify);
    return () => {
      listeners.delete(notify);
    };
  };

  const show = (next: HostRecord | undefined) => {
    act(() => {
      record = next;
      for (const notify of listeners) {
        notify();
      }
    });
  };

  // What the page says of its source, and whether its view has a `record` at all: a page leaves it out while it reads again. `record` is a function of the test's own in place of the fixture's.
  let page: {
    readonly state: DetailSource['state'];
    readonly refreshing: boolean;
    readonly recorded: boolean;
    readonly record?: () => HostRecord | undefined;
  } = { state: { kind: 'ready' }, refreshing: false, recorded: true };
  const say = (next: Partial<typeof page>) => {
    act(() => {
      page = { ...page, ...next };
      for (const notify of listeners) {
        notify();
      }
    });
  };

  let arrived = !late;
  const arrive = () => {
    act(() => {
      arrived = true;
      for (const notify of listeners) {
        notify();
      }
    });
  };

  let rows: readonly Row[] = ROWS;
  let listState: ReturnType<ListPageV1<Row>['usePage']>['source']['state'] = { kind: 'ready' };
  const sayList = (next: typeof listState) => {
    act(() => {
      listState = next;
      for (const notify of listeners) {
        notify();
      }
    });
  };

  const leave = (name: string) => {
    act(() => {
      rows = rows.filter((row) => row.name !== name);
      for (const notify of listeners) {
        notify();
      }
    });
  };

  let readiness = 'CONNECTED';
  /** How often the window has read its connections. */
  let reads = 0;
  const statuses = new Set<() => void>();
  const connectionIs = (next: string) => {
    act(() => {
      readiness = next;
      host.phase = next === 'CONNECTED' ? 'connected' : 'disconnected';
      for (const notify of [...statuses, ...host.phases]) {
        notify();
      }
    });
  };

  const disconnect = () => {
    connectionIs('DISCONNECTED');
  };

  const reconnect = () => {
    connectionIs('CONNECTED');
  };

  let notices!: NoticesStore;
  const detail: DetailPageV1 = {
    kind: 'detail',
    resourceType: 'type:acme/items',
    definition: {
      kind: 'Item',
      tile: { icon: 'box' },
      identity: { name: 'name' },
      list: { page: 'items', label: 'Items' },
      tabs: [{ id: 'main', label: 'Overview' }],
    },
    usePage: ({ route }) => {
      notices = useNotices().store;
      const shown = useSyncExternalStore(subscribe, () => record);
      const name = route.params.name ?? '';
      const here = useSyncExternalStore(subscribe, () => arrived);
      const recordNow = useCallback(
        () => (name === 'first' ? shown : here ? recordOf(name) : undefined),
        [name, shown, here],
      );
      const said = useSyncExternalStore(subscribe, () => page);
      const source = useMemo<DetailSource>(
        () => ({
          state: said.state,
          refreshing: said.refreshing,
          refresh: async () => undefined,
          view: {
            tabs: { main: overview ? OWNED : { kind: 'custom', content: 'Owner overview' } },
          },
        }),
        [said],
      );
      return {
        scope: NO_LANE,
        source,
        ...(said.recorded ? { record: said.record ?? recordNow } : {}),
      };
    },
  };
  const list: ListPageV1<Row> = {
    kind: 'list',
    definition: {
      title: 'Items',
      nouns: { one: 'Item', other: 'Items' },
      lines: 1,
      getRowKey: (row) => row.key,
      searchText: (row) => row.name,
      columns: [
        {
          id: 'name',
          header: 'Name',
          fit: 'id',
          text: (row) => row.name,
          cell: (row) => <button type="button">{row.name}</button>,
        },
      ],
      rowDetail: (row) => ({ page: 'item', params: { name: row.name } }),
    },
    usePage: (): ListPageViewV1<Row> => {
      notices = useNotices().store;
      const listed = useSyncExternalStore(subscribe, () => rows);
      const state = useSyncExternalStore(subscribe, () => listState);
      const source = useMemo(
        () => ({
          state,
          rows: listed,
          complete: true,
          refreshing: false,
          refresh: async () => undefined,
        }),
        [state, listed],
      );
      return {
        frame: { tab: { title: 'Items', icon: 'box' }, path: ['Owner', 'Items'] },
        source,
        record: (row) => recordOfRow(row.name),
        typeTarget: { provider: 'acme', authority: 'saved', type: 'items', scope: [] },
      };
    },
  };
  // The page of a connection: it names no object.
  const summary: OverviewPageV1 = {
    kind: 'overview',
    definition: {
      title: 'Summary',
      tile: { icon: 'box' },
      tabs: [{ id: 'main', label: 'Overview' }],
    },
    usePage: () => ({
      source: {
        state: { kind: 'ready' },
        refreshing: false,
        refresh: async () => undefined,
        view: { tabs: { main: OWNED } },
      },
    }),
  };
  const nodes = [{ id: 'items', label: 'Items', icon: 'box' }] as const;
  const contribution = acme({
    pages: { ...acme().pages, item: detail, items: list, summary },
    home: 'items',
    ...(sidebar
      ? {
          sidebar: {
            label: 'Owner navigation',
            title: 'Owner',
            outlet: 'tools',
            nodes,
            useNodes: () => nodes,
          },
        }
      : {}),
  });
  const plugins = pluginSource([
    { id: 'owner', phase: 'ready', name: 'Owner', contribution, generation: owner.generation },
    ...others,
  ]);
  const here =
    kind === 'detail'
      ? { plugin: 'owner', contribution: 'item', params: { name: 'first', connection: 'west' } }
      : {
          plugin: 'owner',
          contribution: kind === 'list' ? 'items' : 'summary',
          params: { connection: 'west' },
        };
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: STATE_VERSION,
      active: 'T',
      tabs: [
        {
          id: 'T',
          pinned: false,
          preview: false,
          route: here,
          history: { entries: [here], index: 0 },
        },
      ],
    },
  });
  const session = openSession(memoryStorage(text).storage, text);
  let tabs!: TabsStore;
  // As the window's screen has them: what placements ask of connections is read beside the pages.
  const pageSharing: PluginHostProps['pageSharing'] =
    shared === undefined
      ? undefined
      : {
          host: {
            wants: async () => 'page',
            publish: async (_document, sent) => {
              shared(sent);
            },
            onWants: () => () => undefined,
          },
          server: {
            read: async () => ({ contextUnanswered: false, running: true }),
            setContextSharing: async () => undefined,
            onChanged: () => () => undefined,
          },
        };
  render(
    <ColumnLayoutsContext.Provider value={layouts}>
      <QueryClientProvider client={new QueryClient()}>
        <ServesGate authority={authority} />
        <MenuHost>
          <ExtensionAuthorityContext.Provider value={authority}>
            <PluginHost
              plugins={plugins}
              inventory="ready"
              link={NO_ROUTE}
              onRetry={vi.fn()}
              onRetryInventory={vi.fn()}
              pageSharing={pageSharing}
              terminals={{
                shells: { getSnapshot: () => NO_SHELLS, subscribe: () => () => undefined },
              }}
              session={{
                ...session,
                attach: (parts) => {
                  tabs = parts.tabs as TabsStore;
                  return session.attach(parts);
                },
              }}
              connections={{
                ...unusedVerbs,
                states: async () => {
                  reads += 1;
                  return { owner: [{ connection: { id: 'west', name: 'west' }, readiness }] };
                },
                start: async () => ({ status: 'CONNECTED' }),
                onSync: () => () => undefined,
                onStatus: (notify) => {
                  statuses.add(notify);
                  return () => {
                    statuses.delete(notify);
                  };
                },
              }}
            />
          </ExtensionAuthorityContext.Provider>
        </MenuHost>
      </QueryClientProvider>
    </ColumnLayoutsContext.Provider>,
  );
  await (kind === 'list'
    ? screen.findByRole('button', { name: 'row-0' })
    : screen.findByText(kind === 'detail' && !overview ? 'Owner overview' : 'Owner facts'));
  // The rows have the menu that opens on them once the code of the host's points is there.
  if (kind === 'list' && contributors.length > 0) {
    await waitFor(() => {
      expect(document.querySelector('[data-extension-slot~="host/resource-item"]')).not.toBeNull();
    });
  }

  return {
    authority,
    plugins,
    tabs,
    connectionReads: () => reads,
    show,
    say,
    arrive,
    leave,
    disconnect,
    reconnect,
    sayList,
    notices: () => notices,
  };
}

const tabNames = () =>
  screen
    .getAllByRole('tab')
    .filter((tab) => tab.closest('[data-page-slot]') !== null)
    .map((tab) => tab.textContent);
// Without the host's own Copy, which every row's menu has (`page/ListPage.rowActions.test.tsx`).
const menuNames = () =>
  within(screen.getByRole('menu'))
    .getAllByRole('menuitem')
    .map((item) => item.getAttribute('aria-label'))
    .filter((label) => label !== 'Copy');
// The page's own: a sidebar with a tree of another plugin heads the owner's with a menu of its own.
const openHeader = async () =>
  userEvent.click(await screen.findByRole('button', { name: /^More actions for (?!Owner)/ }));
const rowOf = (name: string) => screen.getByRole('button', { name }).closest('tr')!;
const openRow = (name: string) =>
  fireEvent.contextMenu(rowOf(name), { button: 2, clientX: 40, clientY: 60 });
const told = (store: NoticesStore) =>
  store.selectors.recent().map((record) => [record.source, record.text]);

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

beforeAll(async () => {
  installDialog();
  installPopover();
  await Promise.all([
    import('./extensions/ServesFollowers'),
    import('./extensions/openLinked'),
    import('./extensions/LinkedFollower'),
  ]);
});
afterAll(() => {
  teardown();
});
beforeEach(async () => {
  provideKeymapBindings(window, (await memoryBindings()).bindings);
  host.held.clear();
  host.failing = false;
  host.phase = 'connected';
  host.silent = false;
  hold('first', 'Wheel');
  for (const row of ROWS) {
    hold(row.name);
  }

  host.asks.length = 0;
  host.released.length = 0;
  host.confirm.mockReset();
  host.run
    .mockReset()
    .mockReturnValue(
      Object.assign(new Promise<never>(() => undefined), { cancel: async () => undefined }),
    );
  host.access.mockReset().mockImplementation(async () => []);
  host.label = 'yes';
  host.actions = [];
  host.gate = undefined;
  // As the binding answers: a promise that can be cancelled.
  panelCode.clear();
  readAsset
    .mockReset()
    .mockImplementation((id: string, _generation, role) =>
      assetRead(
        role === 'features'
          ? (cardCode.get(id) ?? features)
          : (panelCode.get(id) ?? (id === 'spanners' ? toolViews : views)),
      ),
    );
  vi.spyOn(PluginManager, 'ReadExtensionAsset').mockImplementation(readAsset);
});
afterEach(() => {
  provideKeymapBindings(window, undefined);
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("the host's points on the page of a resource", () => {
  it("puts the tabs and items of plugins that own no type on a page that gives no scope key, in one order whatever the install order, from the host's reading", async () => {
    await mount('detail');
    await screen.findByRole('tab', { name: 'Cog face' });
    expect(tabNames()).toEqual(['Overview', 'Bolt face', 'Cog face']);
    await userEvent.click(screen.getByRole('tab', { name: 'Cog face' }));
    const face = await screen.findByText(/^Face /);
    expect(JSON.parse(face.textContent.slice(5))).toEqual({
      connection: 'west',
      id: 'first',
      name: 'Wheel',
      plugin: 'owner',
      scope: [],
      type: 'items',
      version: 'v1',
    });
    await openHeader();
    expect(menuNames()).toEqual(['Describe bolt', 'Show cog face', 'Purge cog', 'Describe cog']);
    // An item of the menu opens its plugin's tab on this same page.
    await userEvent.click(screen.getByRole('tab', { name: 'Overview' }));
    await openHeader();
    await userEvent.click(screen.getByRole('menuitem', { name: 'Show cog face' }));
    expect(await screen.findByRole('tab', { name: 'Cog face', selected: true })).toBeTruthy();
    // One call to the host for the page: its reading and its labels.
    expect(host.asks).toHaveLength(1);
    expect(host.asks[0].slice(0, 3)).toEqual(['owner', 'west', 'key-first']);
  });

  it('has no point for a page with no record, a record of another connection or one with no incarnation, and takes it when the record comes', async () => {
    const { show } = await mount('detail');
    await screen.findByRole('tab', { name: 'Cog face' });
    for (const record of [
      recordOf('first', { connection: 'east' }),
      recordOf('first', { incarnation: '' }),
    ]) {
      show(record);
      await waitFor(() => {
        expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
      });
      expect(screen.queryByRole('tab', { name: 'Bolt face' })).toBeNull();
    }

    show(recordOf('first'));
    expect(await screen.findByRole('tab', { name: 'Cog face' })).toBeTruthy();
  });

  async function chosen(tab = 'Cog face', contributors?: readonly ExtensionSource[]) {
    const page = await mount('detail', contributors);
    await userEvent.click(await screen.findByRole('tab', { name: tab }));
    return { ...page, face: await screen.findByText(/^Face /) };
  }

  const stays = (face: HTMLElement, tab = 'Cog face') => {
    expect(screen.getByRole('tab', { name: tab, selected: true })).toBeTruthy();
    // The same element: the view was not mounted again.
    expect(screen.getByText(/^Face /)).toBe(face);
    expect(face.isConnected).toBe(true);
    expect(host.released).toEqual([]);
  };

  it('keeps the chosen tab and its view when the object changes in what the view is not told', async () => {
    const { face } = await chosen('Bolt face');
    hold('first', 'Wheel turned');
    changed();
    await waitFor(() => {
      expect(host.asks).toHaveLength(2);
    });
    await act(async () => undefined);
    stays(face, 'Bolt face');
  });

  it('keeps the chosen tab when the object changes in what the view is told, and tells it what the host reads now', async () => {
    await chosen();
    hold('first', 'Wheel turned');
    changed();
    expect(await screen.findByText(/^Face .*Wheel turned/)).toBeTruthy();
    expect(screen.getByRole('tab', { name: 'Cog face', selected: true })).toBeTruthy();
  });

  it('keeps the chosen tab while the page has nothing current to name: its record answers nothing, or it gives none while it reads again', async () => {
    const { face, show, say } = await chosen();
    show(undefined);
    await act(async () => undefined);
    stays(face);
    show(recordOf('first'));
    await act(async () => undefined);
    stays(face);
    say({ refreshing: true, recorded: false });
    await act(async () => undefined);
    stays(face);
    say({ state: { kind: 'loading' }, refreshing: false });
    await act(async () => undefined);
    stays(face);
  });

  /** The tab is chosen, and the page's record goes silent and then answers for the same object again: one function all the way, whose answer changes under it, as a page's does. */
  async function answeredAgain(tab?: string, contributors?: readonly ExtensionSource[]) {
    const page = await chosen(tab, contributors);
    let answer: HostRecord | undefined;
    const record = () => answer;
    page.say({ record, refreshing: true });
    await act(async () => undefined);
    stays(page.face, tab);
    const answers = async (next: HostRecord) => {
      answer = next;
      // The page is drawn again, and then the host's points are, for the host's next reading of the object.
      page.say({ refreshing: false });
      const asked = host.asks.length;
      changed();
      await waitFor(() => {
        expect(host.asks.length).toBeGreaterThan(asked);
      });
      await act(async () => undefined);
    };

    await answers(recordOf('first'));
    return { ...page, answers };
  }

  it('keeps the chosen tab and its view when the same record function is silent and then answers again for the same object', async () => {
    const { face } = await answeredAgain();
    stays(face);
  });

  it.each([
    [
      'another object is shown',
      async ({ answers }) => answers(recordOf('first', { incarnation: 'uid-other' })),
    ],
    [
      'the object is deleted',
      async ({ say }) => {
        say({ state: { kind: 'not-found', message: 'Gone.' }, recorded: false });
      },
    ],
    [
      'its offer is turned off',
      async ({ authority }) => {
        act(() => {
          authority.setSwitches({ enabled: true, disabled: new Set(['cogs/face']) });
        });
      },
    ],
  ] satisfies Array<[string, (page: AnsweredAgain) => Promise<void>]>)(
    'after that, takes the tab away at once when %s',
    async (_said, happen) => {
      const page = await answeredAgain();
      stays(page.face);
      await happen(page);
      await waitFor(() => {
        expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
      });
    },
  );

  it('after that, takes the tab away at once when the label it is offered for is removed', async () => {
    const tabbed = contributor(
      'pins',
      [
        {
          id: 'face',
          label: 'Pin face',
          kind: 'view',
          protocol: 'host/resource-tab@1',
          requests: [],
        },
      ],
      [{ target: 'host/resource-tab', offer: 'face', when: [{ label: 'app' }] }],
    );
    const { face } = await answeredAgain('Pin face', [tabbed]);
    stays(face, 'Pin face');
    host.label = 'no';
    changed();
    await waitFor(() => {
      expect(screen.queryByRole('tab', { name: 'Pin face' })).toBeNull();
    });
  });

  it.each([
    ['access to it ends', { state: { kind: 'denied', message: 'No.' } }],
    ['it is deleted', { state: { kind: 'not-found', message: 'Gone.' } }],
  ] as const)('takes the tab away at once when the page says that %s', async (_said, state) => {
    const { say } = await chosen();
    say({ ...state, recorded: false });
    await waitFor(() => {
      expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
    });
  });

  it('keeps the chosen tab and its view while the connection is silent, and after it, until the host says no', async () => {
    const { face, say, disconnect, reconnect } = await chosen();
    // What was asked of the host may be let go of meanwhile: the tab and its view are what stays.
    const kept = () => {
      expect(screen.getByRole('tab', { name: 'Cog face', selected: true })).toBeTruthy();
      expect(screen.getByText(/^Face /)).toBe(face);
    };

    // The cluster stops answering: the page cannot read its object again, and then the connection is gone.
    say({ state: { kind: 'failed', message: 'No answer.' } });
    await act(async () => undefined);
    stays(face);
    disconnect();
    await act(async () => undefined);
    kept();
    // It answers again, and the host has not read the object yet: it knows nothing, which is no no.
    host.held.delete('key-first');
    host.label = 'unknown';
    const asked = host.asks.length;
    reconnect();
    say({ state: { kind: 'ready' } });
    await waitFor(() => {
      expect(host.asks.length).toBeGreaterThan(asked);
    });
    await act(async () => undefined);
    kept();
    hold('first');
    host.label = 'no';
    changed();
    await waitFor(() => {
      expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
    });
  });

  it('dims what asks the server while it does not answer, in a menu that is open too, and gives it back', async () => {
    const { disconnect, say } = await chosen();
    const silent = (value: boolean) => {
      act(() => {
        host.silent = value;
        for (const notify of host.phases) {
          notify();
        }
      });
    };

    const disabled = (name: string) =>
      screen.getByRole('menuitem', { name }).getAttribute('aria-disabled');

    await openHeader();
    expect(disabled('Purge cog')).toBeNull();
    silent(true);
    expect(disabled('Purge cog')).toBe('true');
    expect(disabled('Describe cog')).toBeNull();
    silent(false);
    expect(disabled('Purge cog')).toBeNull();
    await userEvent.keyboard('{Escape}');
    say({ state: { kind: 'failed', message: 'No answer.' } });
    disconnect();
    await act(async () => undefined);
    expect(screen.getByRole('button', { name: /^More actions for/ })).toBeTruthy();
  });

  it('keeps the tab while the host holds nothing of the object, and takes it away when the page says that it is gone', async () => {
    const { face, show, say } = await chosen();
    show(undefined);
    // The host holds nothing: of a connection it is reading again that is not known, which is no no.
    host.held.delete('key-first');
    const asked = host.asks.length;
    changed();
    await waitFor(() => {
      expect(host.asks.length).toBeGreaterThan(asked);
    });
    await act(async () => undefined);
    stays(face);
    say({ state: { kind: 'not-found', message: 'Gone.' }, recorded: false });
    await waitFor(() => {
      expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
    });
  });

  it('drops the choice when another object is shown', async () => {
    const { show } = await chosen();
    show(recordOf('first', { incarnation: 'uid-other' }));
    await waitFor(() => {
      expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
    });
    show(recordOf('first'));
    expect(await screen.findByRole('tab', { name: 'Cog face', selected: false })).toBeTruthy();
    expect(screen.getByRole('tab', { name: 'Overview', selected: true })).toBeTruthy();
  });

  it('says the page with its object all the while a new version of it comes: the window sends nothing for it', async () => {
    const sent: string[] = [];
    const { show } = await mount('detail', [], { shared: (record) => sent.push(record) });
    // A record of a live view has an extension root, which its view ends as soon as it has a newer one, before the page draws that one.
    const view = new CollectionRootSource(
      'owner',
      'west',
      'view',
      'items',
      'acme',
      'saved',
      'items',
    );
    const version = (revision: string) => {
      // The host's key of an object is its address's: the tab holds it, and the record of the page names its subject by it.
      const named = recordOf('first');
      const record = { ...named, addressKey: addressKey(named.record.reference.address) ?? '' };
      view.remember(record, revision);
      act(() => {
        view.publish('1', new Map([[record.key, record]]));
      });
      return record;
    };

    show(version('1'));
    await waitFor(() => {
      expect(sent.at(-1)).toContain('uid-first');
    });
    const before = sent.length;
    show(version('2'));
    await act(async () => {
      await Promise.resolve();
    });
    expect(sent.slice(before)).toEqual([]);
  });

  it('takes away a tab that no longer applies', async () => {
    const tabbed = contributor(
      'pins',
      [
        {
          id: 'face',
          label: 'Pin face',
          kind: 'view',
          protocol: 'host/resource-tab@1',
          requests: [],
        },
      ],
      [{ target: 'host/resource-tab', offer: 'face', when: [{ label: 'app' }] }],
    );
    await mount('detail', [tabbed]);
    await userEvent.click(await screen.findByRole('tab', { name: 'Pin face' }));
    host.label = 'no';
    hold('first', 'Wheel');
    changed();
    await waitFor(() => {
      expect(screen.queryByRole('tab', { name: 'Pin face' })).toBeNull();
    });
  });

  it('draws nothing of what the host does not hold, draws it when the host does, and keeps it while the host holds nothing again', async () => {
    host.held.delete('key-first');
    await mount('detail');
    await waitFor(() => {
      expect(host.asks).toHaveLength(1);
    });
    expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
    hold('first', 'Wheel');
    changed();
    expect(await screen.findByRole('tab', { name: 'Cog face' })).toBeTruthy();
    host.held.delete('key-first');
    const asked = host.asks.length;
    changed();
    await waitFor(() => {
      expect(host.asks.length).toBeGreaterThan(asked);
    });
    await act(async () => undefined);
    expect(screen.getByRole('tab', { name: 'Cog face' })).toBeTruthy();
  });

  it("asks nothing and shows nothing more where no plugin offers anything at the host's points", async () => {
    await mount('detail', []);
    await act(async () => undefined);
    expect(tabNames()).toEqual(['Overview']);
    expect(host.asks).toEqual([]);
  });

  it("asks before a command with the host's name for the resource, and names it by its address key", async () => {
    host.confirm.mockResolvedValue(true);
    const { notices } = await mount('detail');
    await screen.findByRole('tab', { name: 'Cog face' });
    await openHeader();
    await userEvent.click(screen.getByRole('menuitem', { name: 'Purge cog' }));
    await waitFor(() => {
      expect(told(notices())).toContainEqual(['cogs', 'Purged']);
    });
    expect(host.confirm).toHaveBeenCalledOnce();
    expect(host.confirm.mock.calls[0]).toEqual([
      'cogs',
      {
        point: 'host/resource-item',
        offer: 'cogs/purge',
        ownerGeneration: expect.any(String),
        contributorGeneration: 'cogs-life',
        input: { name: 'Wheel', type: 'items' },
        target: {
          subject: 'owner',
          scopeKey: 'uid-first',
          connection: 'west',
          label: 'Wheel',
          resource: { plugin: 'owner', key: 'key-first' },
        },
      },
    ]);
    // The same request is what the host's Go is tested to take (`backend/pkg/actions/command_window_test.go`).
    expect({
      ...(host.confirm.mock.calls[0][1] as Record<string, unknown>),
      ownerGeneration: 'build',
    }).toEqual(JSON.parse(sent));
  });
});

describe("the host's points on the rows of a list", () => {
  it("has the plugins' items in a row's menu at the first press: the drawn rows are read with the list", async () => {
    await mount('list');
    await waitFor(() => {
      expect(host.asks.map((ask) => ask[2])).toContain('key-row-3');
    });
    await act(async () => undefined);
    openRow('row-3');
    expect(menuNames()).toEqual(['Describe bolt', 'Show cog face', 'Purge cog', 'Describe cog']);
    // Only the rows the table draws are read, not the list.
    expect(host.asks.length).toBeLessThan(ROWS.length);
  });
  it('holds nothing of the rows of a list that may not be acted on, though its source still gives them', async () => {
    const { sayList } = await mount('list');
    await read('row-3');

    sayList({ kind: 'failed', message: 'Access to Items denied' });

    const keys = (calls: readonly unknown[][]) => [...new Set(calls.map((call) => call[2]))].sort();
    await waitFor(() => {
      expect(keys(host.released)).toEqual(keys(host.asks));
    });
  });

  it.each(['open', 'opened'] as const)(
    "keeps the plugins' items in a row's menu while the list is out of date, what acts dimmed (%s)",
    async (when) => {
      const { sayList } = await mount('list');
      await read('row-3');
      const failed = () => {
        sayList({ kind: 'failed', message: 'Items did not load.' });
      };

      const dimmed = (name: string) =>
        screen.getByRole('menuitem', { name }).getAttribute('aria-disabled') === 'true';
      if (when === 'opened') {
        failed();
        await act(async () => undefined);
      }

      openRow('row-3');
      const live = ['Describe bolt', 'Show cog face', 'Purge cog', 'Describe cog'];
      // A menu says "Reading…" where the host has yet to answer of the row, which was let go with the rows.
      const all = async () =>
        waitFor(() => {
          expect(menuNames()).toEqual(live);
        });
      await all();
      if (when === 'open') {
        failed();
        await act(async () => undefined);
      }

      expect(menuNames()).toEqual(live);
      expect(dimmed('Purge cog')).toBe(true);
      expect(dimmed('Describe cog')).toBe(false);

      sayList({ kind: 'ready' });
      await all();
      expect(dimmed('Purge cog')).toBe(false);
    },
  );

  // A long outage has the connection declared lost, and the list is current again before the window has its word of the connection.
  it.each(['open', 'opened'] as const)(
    "gives back every item of a row's menu after a connection that was lost, none lost on the way (%s)",
    async (when) => {
      const { sayList, disconnect, reconnect, connectionReads } = await mount('list');
      await read('row-3');
      const live = ['Describe bolt', 'Show cog face', 'Purge cog', 'Describe cog'];
      const log: unknown[] = [];
      const look = (at: string) => {
        log.push([
          at,
          screen.queryByRole('menu') === null ? 'NO MENU' : menuNames(),
          screen.queryByRole('menuitem', { name: 'Purge cog' })?.getAttribute('aria-disabled') ??
            'usable',
        ]);
      };

      /** The connection is `told`, once the window has read it. */
      const told = async (tell: () => void) => {
        const before = connectionReads();
        tell();
        await waitFor(() => {
          expect(connectionReads()).toBeGreaterThan(before);
        });
        await act(async () => undefined);
      };

      if (when === 'open') {
        openRow('row-3');
      }

      sayList({ kind: 'failed', message: 'Items did not load.' });
      await told(disconnect);
      if (when === 'opened') {
        openRow('row-3');
      }

      look('lost');
      sayList({ kind: 'ready' });
      await act(async () => undefined);
      look('list current');
      await told(reconnect);
      look('connected');
      // What the window could not make yet, it says it reads; what it had made stays, dimmed; all of it is there once the connection is.
      expect(log).toEqual(
        ['lost', 'list current']
          .map((at) => (when === 'open' ? [at, live, 'true'] : [at, ['Reading…'], 'usable']))
          .concat([['connected', live, 'usable']]),
      );
      expect(menuNames()).toEqual(live);
      expect(
        screen.getByRole('menuitem', { name: 'Purge cog' }).getAttribute('aria-disabled'),
      ).toBeNull();
    },
  );

  it("tells a contributor's item the row it was chosen on", async () => {
    const { notices } = await mount('list');
    await read('row-7');
    expect(host.asks.find((ask) => ask[2] === 'key-row-7')?.slice(0, 3)).toEqual([
      'owner',
      'west',
      'key-row-7',
    ]);
    openRow('row-7');
    await userEvent.click(screen.getByRole('menuitem', { name: 'Describe cog' }));
    await waitFor(() => {
      expect(told(notices())).toContainEqual(['cogs', 'About Held row-7 row-7']);
    });
  });

  it('asks nothing of the rows of a type that nothing offered at a row holds for', async () => {
    const other = contributor(
      'other',
      [
        {
          id: 'tell',
          label: 'Describe other',
          kind: 'menu',
          protocol: 'host/resource-item@1',
          requests: [],
          action: { kind: 'info' },
        },
      ],
      [
        {
          target: 'host/resource-item',
          offer: 'tell',
          when: [{ type: [{ provider: 'acme', type: 'others' }] }],
        },
      ],
    );
    const { leave } = await mount('list', [other]);
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      // A row the table draws anew is what would be read next.
      leave('row-0');
      await act(async () => vi.advanceTimersByTimeAsync(1000));
      expect(host.asks).toEqual([]);
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps a row whose read failed apart from one the host holds nothing of: its menu reads it again', async () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    host.failing = true;
    await mount('list');
    // Asked, and once more: then the row is left as not read.
    await waitFor(() => {
      expect(host.asks.filter((ask) => ask[2] === 'key-row-3')).toHaveLength(2);
    });
    await act(async () => undefined);
    host.failing = false;
    openRow('row-3');
    expect(menuNames()).toEqual(['Reading\u2026']);
    await waitFor(() => {
      expect(menuNames()).toEqual(['Describe bolt', 'Show cog face', 'Purge cog', 'Describe cog']);
    });
    expect(logged).toHaveBeenCalledWith(
      'Failed to ask the labels of a resource',
      expect.any(Error),
    );
    logged.mockRestore();
  });

  it('says that a row could not be read where the read its menu asks for fails too', async () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    host.failing = true;
    await mount('list');
    await waitFor(() => {
      expect(host.asks.filter((ask) => ask[2] === 'key-row-3')).toHaveLength(2);
    });
    await act(async () => undefined);
    openRow('row-3');
    await waitFor(() => {
      expect(menuNames()).toEqual(['Could not be read']);
    });
    expect(
      screen.getByRole('menuitem', { name: 'Could not be read' }).getAttribute('aria-disabled'),
    ).toBe('true');
    expect(host.asks.filter((ask) => ask[2] === 'key-row-3').length).toBeGreaterThan(2);
    expect(logged).toHaveBeenCalledWith(
      'Failed to ask the labels of a resource',
      expect.any(Error),
    );
    logged.mockRestore();
  });

  it('keeps the open menu while the host holds nothing of the row, and takes it with another object at its key', async () => {
    await mount('list');
    await read('row-2');
    openRow('row-2');
    expect(menuNames()).toContain('Describe cog');
    const held = host.held.get('key-row-2') as { readonly reference: Record<string, unknown> };
    host.held.delete('key-row-2');
    const asked = host.asks.length;
    changed();
    await waitFor(() => {
      expect(host.asks.length).toBeGreaterThan(asked);
    });
    await act(async () => undefined);
    expect(menuNames()).toContain('Describe cog');
    host.held.set('key-row-2', {
      ...held,
      reference: { ...held.reference, incarnation: 'uid-other' },
    });
    changed();
    await waitFor(() => {
      expect(screen.queryByRole('menu')).toBeNull();
    });
  });

  it("opens a row's own page with the contributor's tab selected", async () => {
    const { tabs } = await mount('list');
    await read('row-5');
    openRow('row-5');
    await userEvent.click(screen.getByRole('menuitem', { name: 'Show cog face' }));
    expect(await screen.findByRole('tab', { name: 'Cog face', selected: true })).toBeTruthy();
    expect(tabs.getSnapshot().tabs.T.location.route).toMatchObject({
      contribution: 'item',
      params: { name: 'row-5' },
    });
    expect(await screen.findByText(/"id":"row-5"/)).toBeTruthy();
  });
});

/** Waits until the host has been asked about a row the table draws, and its answer is in. */
const read = async (name: string) => {
  await waitFor(() => {
    expect(host.asks.map((ask) => ask[2])).toContain(`key-${name}`);
  });
  await act(async () => undefined);
};

const item = (name: string) => screen.getByRole('menuitem', { name });

describe('an item that opens a tab, on a page that is not yet complete', () => {
  it('selects the tab when the record of the page comes after the page, and says nothing before', async () => {
    const { arrive, notices } = await mount('list', [cogs, bolts], { late: true });
    await read('row-5');
    openRow('row-5');
    await userEvent.click(item('Show cog face'));
    await screen.findByText('Owner overview');
    await act(async () => undefined);
    expect(told(notices())).toEqual([]);
    arrive();
    expect(await screen.findByRole('tab', { name: 'Cog face', selected: true })).toBeTruthy();
    expect(told(notices())).toEqual([]);
  });

  it('selects the tab when the host answers of the record after the page is drawn, and says nothing before', async () => {
    const { arrive, notices } = await mount('list', [cogs, bolts], { late: true });
    await read('row-5');
    openRow('row-5');
    await userEvent.click(item('Show cog face'));
    await screen.findByText('Owner overview');
    // The list and its row are gone: the page asks anew when its record comes, and the answer waits.
    const { promise, resolve } = Promise.withResolvers<void>();
    host.gate = promise;
    host.asks.length = 0;
    arrive();
    await waitFor(() => {
      expect(host.asks.map((ask) => ask[2])).toContain('key-row-5');
    });
    expect(told(notices())).toEqual([]);
    await act(async () => {
      resolve();
    });
    expect(await screen.findByRole('tab', { name: 'Cog face', selected: true })).toBeTruthy();
    expect(told(notices())).toEqual([]);
  });
});

/** What the host answers from now on waits until what this answers is called. */
const holdAnswers = () => {
  const { promise, resolve } = Promise.withResolvers<void>();
  host.gate = promise;
  return async () =>
    act(async () => {
      resolve();
    });
};

const ACTIONS = [
  {
    id: 'restart',
    label: 'Restart',
    description: '',
    icon: '',
    streaming: false,
    scope: 'instance',
    effect: 'write',
  },
  {
    id: 'drain',
    label: 'Drain',
    description: '',
    icon: '',
    streaming: false,
    scope: 'instance',
    effect: 'destructive',
  },
];
/** The same, offered only to who the provider says may. */
const GUARDED = [
  { ...ACTIONS[0], availability: { provider: { operation: 'restart', resource: 'items' } } },
];

describe('a tab from another plugin', () => {
  it("shows whose it is by the plugin's mark, the image it declares also where it has no page; the page's own tabs have none", async () => {
    await mount('detail', [cogs, { ...bolts, mark: { image: '/assets/bolts/icon.svg' } }], {
      others: [
        {
          id: 'cogs',
          phase: 'ready',
          name: 'Cog Works',
          contribution: acme({ rail: { label: 'Cog Works', icon: 'server' } }),
          generation: 'cogs-life',
        },
      ],
    });
    const mark = (name: string) =>
      screen.getByRole('tab', { name }).querySelector('[data-ov-size="16"]');
    await screen.findByRole('tab', { name: 'Bolt face' });
    expect(mark('Bolt face')?.querySelector('img')?.getAttribute('src')).toBe(
      '/assets/bolts/icon.svg',
    );
    // Cog Works is listed in the rail: its mark is the rail's.
    expect(mark('Cog face')?.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('server');
    expect(
      screen.getByRole('tab', { name: 'Overview' }).querySelector('[data-ov-size]'),
    ).toBeNull();
  });

  it("says whose it is, by the name the window has for the plugin, in its tip and its description; the page's own tabs say nothing", async () => {
    await mount('detail', [cogs, bolts], {
      others: [
        {
          id: 'cogs',
          phase: 'ready',
          name: 'Cog Works',
          contribution: acme({ plugin: { ...acme().plugin, name: 'Signed as another' } }),
          generation: 'cogs-life',
        },
      ],
    });
    const tab = await screen.findByRole('tab', { name: 'Cog face' });
    expect([tab.getAttribute('data-ov-tip'), tab.getAttribute('aria-description')]).toEqual([
      'From Cog Works',
      'From Cog Works',
    ]);
    expect(screen.getByRole('tab', { name: 'Bolt face' }).getAttribute('aria-description')).toBe(
      'From bolts',
    );
    const own = screen.getByRole('tab', { name: 'Overview' });
    expect([own.getAttribute('data-ov-tip'), own.getAttribute('aria-description')]).toEqual([
      null,
      null,
    ]);
  });
});

describe('a row menu that opens before the host has answered', () => {
  it("has one row that says it is reading, and then the plugins' items in the same menu with the focus where it was", async () => {
    host.actions = ACTIONS;
    const answer = holdAnswers();
    await mount('list');
    openRow('row-3');
    expect(menuNames()).toEqual(['Restart', 'Reading…']);
    expect(item('Reading…').getAttribute('aria-disabled')).toBe('true');
    const menu = screen.getByRole('menu');
    act(() => {
      item('Restart').focus();
    });
    await answer();
    await waitFor(() => {
      expect(menuNames()).toEqual([
        'Restart',
        'Describe bolt',
        'Show cog face',
        'Purge cog',
        'Describe cog',
        'Drain',
      ]);
    });
    expect(screen.getByRole('menu')).toBe(menu);
    expect(document.activeElement).toBe(item('Restart'));
  });

  it('asks of the row when it opens, and its items are told that row', async () => {
    const answer = holdAnswers();
    const { notices } = await mount('list');
    openRow('row-7');
    expect(menuNames()).toEqual(['Reading…']);
    await waitFor(() => {
      expect(host.asks.map((ask) => ask[2])).toContain('key-row-7');
    });
    await answer();
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Describe cog' }));
    await waitFor(() => {
      expect(told(notices())).toContainEqual(['cogs', 'About Held row-7 row-7']);
    });
  });

  it("leaves a menu of that row with the list's own Copy alone when the host holds nothing of it", async () => {
    host.held.delete('key-row-2');
    const answer = holdAnswers();
    await mount('list');
    openRow('row-2');
    expect(menuNames()).toEqual(['Reading…']);
    await answer();
    await waitFor(() => {
      expect(menuNames()).toEqual([]);
    });
  });

  it('dims what asks the server in the menu of a row while it does not answer', async () => {
    await mount('list');
    await read('row-2');
    host.silent = true;
    openRow('row-2');
    expect(screen.getByRole('menuitem', { name: 'Purge cog' }).getAttribute('aria-disabled')).toBe(
      'true',
    );
    expect(
      screen.getByRole('menuitem', { name: 'Describe cog' }).getAttribute('aria-disabled'),
    ).toBeNull();
  });

  it('takes the row away and keeps the menu when there is nothing to add', async () => {
    host.actions = ACTIONS;
    host.held.delete('key-row-2');
    const answer = holdAnswers();
    await mount('list');
    openRow('row-2');
    expect(menuNames()).toEqual(['Restart', 'Reading…']);
    await answer();
    await waitFor(() => {
      expect(menuNames()).toEqual(['Restart', 'Drain']);
    });
  });
});

describe('a row menu that the host is slow or unable to fill', () => {
  it('has all of the page’s own at once, and asks nothing, for a row that nothing offered could hold for', async () => {
    host.actions = ACTIONS;
    const elsewhere = contributor(
      'wheels',
      [
        {
          id: 'spin',
          label: 'Spin wheel',
          kind: 'menu',
          protocol: 'host/resource-item@1',
          requests: [],
          action: { kind: 'info' },
        },
      ],
      [
        {
          target: 'host/resource-item',
          offer: 'spin',
          when: [{ type: [{ provider: 'acme', type: 'wheels' }] }],
        },
      ],
    );
    await mount('list', [elsewhere]);
    const asked = host.asks.length;
    openRow('row-3');
    expect(menuNames()).toEqual(['Restart', 'Drain']);
    expect(host.asks).toHaveLength(asked);
  });

  it('keeps the keyboard on an item where it was on the row that says it is reading', async () => {
    host.actions = ACTIONS;
    const answer = holdAnswers();
    await mount('list');
    openRow('row-3');
    await userEvent.keyboard('{End}');
    act(() => {
      item('Reading…').focus();
    });
    await answer();
    await waitFor(() => {
      expect(menuNames().at(-1)).toBe('Drain');
    });
    // What stood at its place or after it and destroys nothing: never "Drain", which a key pressed now would choose.
    await waitFor(() => {
      expect(document.activeElement).toBe(item('Describe bolt'));
    });
  });

  it('gives the keyboard no destructive item where the answer does not come', async () => {
    host.actions = ACTIONS;
    holdAnswers();
    await mount('list');
    vi.useFakeTimers({ shouldAdvanceTime: true });
    openRow('row-3');
    act(() => {
      item('Reading…').focus();
    });
    await act(async () => {
      vi.advanceTimersByTime(1100);
    });
    vi.useRealTimers();
    await waitFor(() => {
      expect(
        document.activeElement?.getAttribute('aria-label') ??
          document.activeElement?.outerHTML.slice(0, 80),
      ).toBe('Restart');
    });
  });

  it('gives what destroys after a second without an answer, and takes a later answer into the next opening only', async () => {
    host.actions = ACTIONS;
    const answer = holdAnswers();
    await mount('list');
    vi.useFakeTimers({ shouldAdvanceTime: true });
    openRow('row-3');
    expect(menuNames()).toEqual(['Restart', 'Reading…']);
    await act(async () => {
      vi.advanceTimersByTime(1100);
    });
    expect(menuNames()).toEqual(['Restart', 'Drain']);
    vi.useRealTimers();
    await answer();
    expect(menuNames()).toEqual(['Restart', 'Drain']);
  });

  it('has the contributed items where they will stand from the first opening, before what destroys, which comes with them', async () => {
    host.actions = ACTIONS;
    const answer = holdAnswers();
    await mount('list');
    openRow('row-3');
    expect(menuNames()).toEqual(['Restart', 'Reading…']);
    await answer();
    await waitFor(() => {
      expect(menuNames().at(-1)).toBe('Drain');
    });
    const first = menuNames();
    expect(first.length).toBeGreaterThan(2);
    await userEvent.keyboard('{Escape}');
    openRow('row-3');
    expect(menuNames()).toEqual(first);
  });

  it("draws what comes to a menu that opened upward above the owner's actions, so that those do not move", async () => {
    host.actions = ACTIONS;
    const answer = holdAnswers();
    await mount('list');
    vi.spyOn(document.documentElement, 'clientWidth', 'get').mockReturnValue(800);
    vi.spyOn(document.documentElement, 'clientHeight', 'get').mockReturnValue(600);
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function measure(
      this: Element,
    ) {
      return this.getAttribute('role') === 'menu'
        ? new DOMRect(0, 0, 200, 24 * this.querySelectorAll('[role="menuitem"]').length)
        : new DOMRect(0, 0, 200, 24);
    });
    fireEvent.contextMenu(rowOf('row-3'), { button: 2, clientX: 40, clientY: 590 });
    expect(menuNames()).toEqual(['Reading…', 'Restart', 'Drain']);
    await answer();
    await waitFor(() => {
      expect(menuNames()).toEqual([
        'Describe bolt',
        'Show cog face',
        'Purge cog',
        'Describe cog',
        'Restart',
        'Drain',
      ]);
    });
  });

  it("shows every plugin's items when one plugin asks more label tests of a row than the host takes, and leaves out those past the limit", async () => {
    // Sixteen items of four tests each, for labels the resource does not have, so that none shows; then one of four more, and one that asks nothing.
    const four = (offer: string) =>
      ['a', 'b', 'c', 'd'].map((label) => ({ label: `${offer}-${label}` }));
    const tested = Array.from({ length: 16 }, (_, at) => `item-${String(at)}`);
    const crowd = contributor(
      'crowd',
      [...tested, 'zz-beyond', 'bare'].map((id) => ({
        id,
        label: `Crowd ${id}`,
        kind: 'menu',
        protocol: 'host/resource-item@1',
        requests: [],
        action: { kind: 'info' },
      })),
      [
        ...tested.map((offer) => ({
          target: 'host/resource-item',
          offer,
          when: four(`no-${offer}`),
        })),
        { target: 'host/resource-item', offer: 'zz-beyond', when: four('beyond') },
        { target: 'host/resource-item', offer: 'bare' },
      ],
    );
    await mount('list', [cogs, bolts, crowd]);
    await read('row-2');
    openRow('row-2');
    await waitFor(() => {
      expect(menuNames()).toEqual(expect.arrayContaining(['Describe bolt', 'Describe cog']));
    });
    expect(menuNames()).not.toContain('Reading…');
    expect(menuNames().filter((name) => name?.startsWith('Crowd'))).toEqual(['Crowd bare']);
  });

  it.each([
    ["keeps the owner's actions", ACTIONS, ['Restart', 'Drain']],
    ['leaves only Copy in a menu that has nothing else', [], []],
  ])(
    'stops reading when the host does not answer: it %s, and a late answer adds nothing',
    async (_what, actions, left) => {
      host.actions = actions;
      const answer = holdAnswers();
      await mount('list');
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
      const shown = () => (screen.queryByRole('menu') ? menuNames() : null);
      openRow('row-3');
      expect(shown()).toContain('Reading…');
      await act(async () => {
        await vi.advanceTimersByTimeAsync(10_000);
      });
      expect(shown()).toEqual(left);
      await answer();
      expect(shown()).toEqual(left);
    },
  );
});

describe("an item of the host's menu that opens its own plugin's view in the sidebar", () => {
  it.each([
    [
      'the header of the page of a resource',
      'detail',
      async () => {
        await openHeader();
      },
    ],
    [
      'the menu of a row',
      'list',
      async () => {
        await read('row-1');
        openRow('row-1');
      },
    ],
  ] as const)(
    'is offered in %s, where the window has that sidebar, and opens it',
    async (_where, kind, open) => {
      await mount(kind, [spanners]);
      await act(async () => undefined);
      await open();
      await userEvent.click(await screen.findByRole('menuitem', { name: 'Open spanners' }));
      expect(await screen.findByText('Tool body')).toBeVisible();
    },
  );
});

describe("a view in the sidebar of the page's plugin that throws as it is left", () => {
  it.each(['left', 'turned off'] as const)(
    "takes nothing of the window when it is %s, and is its own plugin's failure",
    async (how) => {
      panelCode.set(
        'spanners',
        `System.register(['react/jsx-runtime','react'],function(ex){var jsx,R;return {setters:[function(m){jsx=m.jsx;},function(m){R=m;}],execute:function(){ex('tool',${PANELS.leaves});}};});`,
      );
      const { authority, tabs } = await mount('detail', [spanners]);
      vi.spyOn(console, 'error').mockImplementation(() => undefined);
      await act(async () => undefined);
      await openHeader();
      await userEvent.click(await screen.findByRole('menuitem', { name: 'Open spanners' }));
      expect(await screen.findByText('Leaving')).toBeVisible();
      act(() => {
        if (how === 'left') {
          tabs.back('T');
        } else {
          authority.setSwitches({ enabled: true, disabled: new Set(['spanners/tool']) });
        }
      });
      // What was turned off has no record left to be failed: the window standing is all there is.
      if (how === 'turned off') {
        expect((await screen.findAllByText('View unavailable'))[0]).toBeVisible();
        return;
      }

      expect(await screen.findByText('Owner overview')).toBeVisible();
      await waitFor(() => {
        expect(
          [...authority.diagnostics.getSnapshot().records]
            .filter(([, record]) => record.failure !== undefined)
            .map(([key]) => key.includes('spanners')),
        ).toEqual([true]);
      });
    },
  );
});

describe("a row menu of the host's points", () => {
  it("puts the plugins' items after the actions of the owner and before its destructive ones", async () => {
    host.actions = [
      {
        id: 'restart',
        label: 'Restart',
        description: '',
        icon: '',
        streaming: false,
        scope: 'instance',
        effect: 'write',
      },
      {
        id: 'drain',
        label: 'Drain',
        description: '',
        icon: '',
        streaming: false,
        scope: 'instance',
        effect: 'destructive',
      },
    ];
    await mount('list');
    await read('row-1');
    openRow('row-1');
    await waitFor(() => {
      expect(menuNames()).toEqual([
        'Restart',
        'Describe bolt',
        'Show cog face',
        'Purge cog',
        'Describe cog',
        'Drain',
      ]);
    });
  });

  it("draws a command that destroys as the owner's own are drawn", async () => {
    await mount('list', [cogs, tags]);
    await read('row-1');
    openRow('row-1');
    expect(item('Wipe cog').hasAttribute('data-ov-destructive')).toBe(true);
    expect(item('Purge cog').hasAttribute('data-ov-destructive')).toBe(false);
  });

  it("stays open when a label goes, with that plugin's item off in its place", async () => {
    await mount('list', [cogs, tags]);
    await read('row-1');
    openRow('row-1');
    const before = menuNames();
    expect(before).toContain('Tagged cog');
    host.label = 'no';
    changed();
    await waitFor(() => {
      expect(item('Tagged cog').getAttribute('aria-disabled')).toBe('true');
    });
    expect(menuNames()).toEqual(before);
    expect(item('Describe cog').getAttribute('aria-disabled')).toBeNull();
    host.label = 'yes';
    changed();
    await waitFor(() => {
      expect(item('Tagged cog').getAttribute('aria-disabled')).toBeNull();
    });
  });

  it('asks nothing of a row of another connection', async () => {
    await mount('list', [cogs, bolts], {
      recordOfRow: (name) => recordOf(name, name === 'row-1' ? { connection: 'east' } : {}),
    });
    await read('row-2');
    expect(host.asks.map((ask) => ask[2])).not.toContain('key-row-1');
  });

  it('has no item for a row whose key another object stands at', async () => {
    host.held.set('key-row-1', {
      reference: {
        address: { provider: 'acme', authority: 'saved', type: 'items', scope: [], id: 'row-1' },
        incarnation: 'uid-other',
      },
      name: 'Another',
      scope: [],
    });
    await mount('list');
    await read('row-1');
    openRow('row-1');
    expect(screen.queryByRole('menuitem', { name: 'Describe cog' })).toBeNull();
  });

  it('lets go of a row the table draws no more', async () => {
    const { leave } = await mount('list');
    await read('row-1');
    expect(host.released).toEqual([]);
    leave('row-1');
    await waitFor(() => {
      expect(host.released.map((release) => release[2])).toEqual(['key-row-1']);
    });
  });

  it('reads the rows a scroll brings, and lets go of those it passes', async () => {
    await mount('list');
    await read('row-1');
    const region = rowOf('row-1').closest<HTMLElement>('[role="region"]')!;
    act(() => {
      region.scrollTop = 2000;
      fireEvent.scroll(region);
    });
    await read('row-80');
    expect(host.released.map((release) => release[2])).toContain('key-row-1');
    openRow('row-80');
    expect(menuNames()).toContain('Describe cog');
  });

  it('ends with its row, and with it the question of a command chosen there', async () => {
    const cancel = vi.fn(async () => undefined);
    host.confirm.mockReturnValue(Object.assign(new Promise<boolean>(() => undefined), { cancel }));
    const { leave } = await mount('list');
    await read('row-1');
    openRow('row-1');
    await userEvent.click(item('Purge cog'));
    await waitFor(() => {
      expect(host.confirm).toHaveBeenCalledOnce();
    });
    expect(cancel).not.toHaveBeenCalled();
    leave('row-1');
    await waitFor(() => {
      expect(cancel).toHaveBeenCalledOnce();
    });
  });
});

describe("the page's menu of the host's points", () => {
  it("stays open when a label goes, with that plugin's item off in its place", async () => {
    await mount('detail', [cogs, tags]);
    await openHeader();
    await screen.findByRole('menuitem', { name: 'Tagged cog' });
    const before = menuNames();
    host.label = 'no';
    changed();
    await waitFor(() => {
      expect(item('Tagged cog').getAttribute('aria-disabled')).toBe('true');
    });
    expect(menuNames()).toEqual(before);
  });
});

describe("what the page of a resource draws of an object that is not the record's", () => {
  it('draws nothing where the host holds another incarnation at the key', async () => {
    host.held.set('key-first', {
      reference: {
        address: { provider: 'acme', authority: 'saved', type: 'items', scope: [], id: 'first' },
        incarnation: 'uid-other',
      },
      name: 'Another',
      scope: [],
    });
    await mount('detail');
    await waitFor(() => {
      expect(host.asks).toHaveLength(1);
    });
    await act(async () => undefined);
    expect(screen.queryByRole('tab', { name: 'Cog face' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^More actions for/ })).toBeNull();
  });
});

describe('a command whose question cannot be asked', () => {
  it('is said to the person, and one that is declined is not', async () => {
    const { notices } = await mount('detail');
    await screen.findByRole('tab', { name: 'Cog face' });
    host.confirm.mockResolvedValueOnce(false);
    await openHeader();
    await userEvent.click(item('Purge cog'));
    await waitFor(() => {
      expect(host.confirm).toHaveBeenCalledOnce();
    });
    await act(async () => undefined);
    expect(told(notices())).toEqual([]);
    host.confirm.mockRejectedValueOnce(new Error('refused'));
    await openHeader();
    await userEvent.click(item('Purge cog'));
    await waitFor(() => {
      expect(told(notices())).toEqual([['cogs', 'This was not confirmed, so it did not run.']]);
    });
  });
});

// Cards of others in the Overview of a resource, at the host's point `resource-section`: after everything of the page's own.

/** What a card's code does, by the offer's id. */
const CARDS: Readonly<Record<string, string>> = {
  card: "function(p){return {label:'Held',value:String(p.name)};}",
  slow: 'function(){return new Promise(function(){});}',
  stall: 'function(){return new Promise(function(){});}',
  broken: "function(){throw new Error('Not today');}",
  counted:
    "function(){globalThis.__cardAsks=(globalThis.__cardAsks||0)+1;return {label:'Asked',value:String(globalThis.__cardAsks)};}",
};
/** The features of each plugin of cards: a module exports its own offers and no other. */
const cardCode = new Map<string, string>();

/** A plugin of one card or more at the host's point, each named `<Plugin> card` where it has one. */
function carded(
  id: string,
  cards: ReadonlyArray<{
    readonly label?: string;
    readonly run?: keyof typeof CARDS;
    readonly when?: ExtensionEdge['when'];
  }> = [{}],
): ExtensionSource {
  const offers = cards.map(({ run = 'card' }) => run);
  cardCode.set(
    id,
    `System.register([],function(ex){return {execute:function(){${offers.map((run) => `ex('${run}',${CARDS[run]});`).join('')}}};});`,
  );
  return contributor(
    id,
    cards.map((card, at) => ({
      id: offers[at],
      label: card.label ?? `${id} card`,
      kind: 'section',
      protocol: 'host/resource-section@1',
      requests: ['name'],
    })),
    cards.map((card, at) => ({
      target: 'host/resource-section',
      offer: offers[at],
      ...(card.when === undefined ? {} : { when: card.when }),
    })),
  );
}

/** The headings of the Overview, in the order a person reads them. */
const headings = () =>
  [...document.querySelectorAll('[data-detail-part="overview"] [data-ov-part="heading"]')].map(
    (heading) => heading.textContent,
  );
const cardOf = (title: string) =>
  screen
    .getByRole('heading', { name: title })
    .closest<HTMLElement>('[data-ov-part="section-card"]')!;
const shownCards = async (...titles: readonly string[]) => {
  await waitFor(() => {
    expect(headings()).toEqual(['Owner facts', ...titles]);
  });
};

describe("the host's cards in the Overview of a resource", () => {
  it('asks a card again when the person presses Refresh', async () => {
    vi.stubGlobal('__cardAsks', 0);
    await mount('detail', [carded('gears', [{ run: 'counted' }])], { overview: true });
    await shownCards('gears card');
    await waitFor(() => {
      expect(cardOf('gears card')).toHaveTextContent('Asked1');
    });
    await userEvent.click(screen.getByRole('button', { name: /^Refresh / }));
    await waitFor(() => {
      expect(cardOf('gears card')).toHaveTextContent('Asked2');
    });
  });

  it('asks a card again when a window that was hidden is seen, with no demand meanwhile', async () => {
    vi.stubGlobal('__cardAsks', 0);
    const { authority } = await mount('detail', [carded('gears', [{ run: 'counted' }])], {
      overview: true,
    });
    await shownCards('gears card');
    await waitFor(() => {
      expect(cardOf('gears card')).toHaveTextContent('Asked1');
    });
    const ended = vi.spyOn(authority, 'endDemand');
    const see = (hidden: boolean) => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
    };

    try {
      see(true);
      expect(ended).toHaveBeenCalled();
      see(false);
      await waitFor(() => {
        expect(cardOf('gears card')).toHaveTextContent('Asked2');
      });
    } finally {
      Reflect.deleteProperty(document, 'hidden');
    }
  });

  it("draws a card after the page's own on a page whose owner places no outlet, with the plugin's name and the host's reading", async () => {
    await mount('detail', [carded('gears')], { overview: true });
    await shownCards('gears card');
    await waitFor(() => {
      expect(cardOf('gears card')).toHaveTextContent('HeldWheel');
    });
    expect(cardOf('gears card').querySelector('[data-ov-part="meta"]')).toHaveTextContent('gears');
  });

  it('holds each of type, label and serves alone and together, draws nothing while one is not known, keeps a drawn card, and adds a late one after the others', async () => {
    host.label = 'unknown';
    const { authority } = await mount(
      'detail',
      [
        carded('a-tag', [{ when: [{ label: 'app' }] }]),
        carded('b-type', [{ when: [{ type: ITEMS }] }]),
        carded('c-serves', [{ when: [{ serves: ITEMS }] }]),
        carded('d-all', [{ when: [{ type: ITEMS }, { label: 'app' }, { serves: ITEMS }] }]),
      ],
      { overview: true },
    );
    await shownCards('b-type card', 'c-serves card');
    const read = cardOf('b-type card');
    host.label = 'yes';
    changed();
    // What the person reads stays where it is: the late cards come after, though the host's order puts them before.
    await shownCards('b-type card', 'c-serves card', 'a-tag card', 'd-all card');
    expect(cardOf('b-type card')).toBe(read);
    host.label = 'unknown';
    changed();
    await act(async () => {
      await Promise.resolve();
    });
    expect(headings()).toEqual([
      'Owner facts',
      'b-type card',
      'c-serves card',
      'a-tag card',
      'd-all card',
    ]);
    host.label = 'no';
    changed();
    await shownCards('b-type card', 'c-serves card');
    expect(authority.catalogue().waiting).toEqual([]);
  });

  it.each([
    ['as installed', false],
    ['the other way round', true],
  ])(
    'draws the same six cards in the same order %s, two of one plugin, and says the rest are over the limit',
    async (_case, reversed) => {
      const plugins = [
        carded('p1', [
          { label: 'p1 first' },
          { run: 'slow', label: 'p1 second' },
          { run: 'broken', label: 'p1 third' },
        ]),
        ...['p2', 'p3', 'p4', 'p5', 'p6'].map((id) => carded(id)),
      ];
      const { authority } = await mount('detail', reversed ? [...plugins].reverse() : plugins, {
        overview: true,
      });
      // p1 has two places: `broken` is its third in the order of the offers' ids.
      await shownCards('p1 third', 'p1 first', 'p2 card', 'p3 card', 'p4 card', 'p5 card');
      const states = new Map(
        authority
          .catalogue()
          .points.find(({ point }) => point === 'host/resource-section')!
          .entries.map((entry) => [entry.offer, entry.state]),
      );
      expect([states.get('p1/slow'), states.get('p6/card'), states.get('p5/card')]).toEqual([
        'over',
        'over',
        'active',
      ]);
    },
  );

  it('draws the value of each card when another never answers or fails', async () => {
    await mount(
      'detail',
      [carded('a', [{ run: 'slow' }]), carded('b', [{ run: 'broken' }]), carded('c')],
      { overview: true },
    );
    await shownCards('a card', 'b card', 'c card');
    await waitFor(() => {
      expect(cardOf('c card')).toHaveTextContent('HeldWheel');
      expect(cardOf('b card')).toHaveTextContent('Information unavailable.');
    });
    expect(within(cardOf('b card')).getByRole('button', { name: 'Retry' })).toBeVisible();
    expect(within(cardOf('a card')).getByRole('group', { name: 'a card, a' })).toHaveAttribute(
      'aria-busy',
      'true',
    );
    expect(screen.getByText('Owner facts')).toBeVisible();
  });

  it('leaves a card on screen while it applies: on a full page one that comes to apply later waits, whatever its order, and the Extensions page says why', async () => {
    host.label = 'unknown';
    // Its id comes first, and so its place in the host's order.
    const { authority } = await mount(
      'detail',
      [
        carded('a-tag', [{ when: [{ label: 'app' }] }]),
        ...['p1', 'p2', 'p3', 'p4', 'p5', 'p6'].map((id) => carded(id)),
      ],
      { overview: true },
    );
    const six = ['p1 card', 'p2 card', 'p3 card', 'p4 card', 'p5 card', 'p6 card'];
    await shownCards(...six);
    host.label = 'yes';
    const asked = host.asks.length;
    changed();
    await waitFor(() => {
      expect(host.asks.length).toBeGreaterThan(asked);
    });
    await act(async () => {
      await Promise.resolve();
    });
    expect(headings()).toEqual(['Owner facts', ...six]);
    const entry = authority
      .catalogue()
      .points.find(({ point }) => point === 'host/resource-section')!
      .entries.find(({ offer }) => offer === 'a-tag/card');
    expect(entry?.when).toContain(
      'a page shows at most 6 cards, 2 of one plugin, and keeps those on screen',
    );
    // A card that goes makes room, after the others.
    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set(['p3/card']) });
    });
    await shownCards('p1 card', 'p2 card', 'p4 card', 'p5 card', 'p6 card', 'a-tag card');
  });

  it('keeps the focus on a card after a Retry by keyboard', async () => {
    await mount('detail', [carded('b', [{ run: 'broken' }])], { overview: true });
    const retry = await screen.findByRole('button', { name: 'Retry' });
    retry.focus();
    await userEvent.keyboard('{Enter}');
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Retry' })).not.toBe(retry);
    });
    expect(cardOf('b card').contains(document.activeElement)).toBe(true);
  });

  it('tells a card that reads links that there is nothing to read them from, where the window reads no graph', async () => {
    const offer: ExtensionOffer = {
      id: 'claim',
      label: 'Claim',
      kind: 'section',
      protocol: 'host/resource-section@1',
      requests: [],
      linked: { of: 'owner', kinds: ['widgets'] },
    };
    cardCode.set(
      'nuts',
      "System.register([],function(ex){return {execute:function(){ex('claim',function(p,linked){return {label:'Links',value:linked.state};});}};});",
    );
    await mount(
      'detail',
      [contributor('nuts', [offer], [{ target: 'host/resource-section', offer: 'claim' }])],
      { overview: true },
    );
    await shownCards('Claim');
    await waitFor(() => {
      expect(cardOf('Claim')).toHaveTextContent('Linksunavailable');
    });
  });

  it('shows the value of each of six cards of a page', async () => {
    await mount(
      'detail',
      ['p1', 'p2', 'p3', 'p4', 'p5', 'p6'].map((id) => carded(id)),
      { overview: true },
    );
    await shownCards('p1 card', 'p2 card', 'p3 card', 'p4 card', 'p5 card', 'p6 card');
    await waitFor(() => {
      expect(
        ['p1', 'p2', 'p3', 'p4', 'p5', 'p6'].map((id) =>
          cardOf(`${id} card`).textContent?.includes('HeldWheel'),
        ),
      ).toEqual([true, true, true, true, true, true]);
    });
  });

  it("draws the value of another plugin's card while both cards of one plugin never answer", async () => {
    await mount(
      'detail',
      [
        carded('a', [
          { run: 'slow', label: 'a one' },
          { run: 'stall', label: 'a two' },
        ]),
        carded('c'),
      ],
      { overview: true },
    );
    await shownCards('a one', 'a two', 'c card');
    await waitFor(() => {
      expect(cardOf('c card')).toHaveTextContent('HeldWheel');
    });
  });

  it('says on a card the name the inventory gives its plugin, made plain, and never the one its code gives', async () => {
    const coded = acme();
    await mount('detail', [carded('gears')], {
      overview: true,
      others: [
        {
          id: 'gears',
          phase: 'ready',
          name: 'Gears\u202e  Inc',
          generation: 'gears-life',
          contribution: { ...coded, plugin: { ...coded.plugin, name: 'Omniview' } },
        },
      ],
    });
    await shownCards('gears card');
    expect(cardOf('gears card').querySelector('[data-ov-part="meta"]')).toHaveTextContent(
      'Gears Inc',
    );
    await waitFor(() => {
      expect(
        within(cardOf('gears card')).getByRole('group', { name: 'gears card, Gears Inc' }),
      ).toHaveTextContent('HeldWheel');
    });
  });

  it('has no card on the page of a connection, which names no resource', async () => {
    await mount('summary', [carded('gears'), cogs], { overview: true });
    await act(async () => {
      await Promise.resolve();
    });
    expect(headings()).toEqual(['Owner facts']);
    expect(host.asks).toEqual([]);
  });
});

it('keeps the header’s menu of an object’s page open while the host reads newer facts of the object', async () => {
  hold('first');
  await mount('detail');
  await openHeader();
  const menu = screen.getByRole('menu');
  const item = within(menu).getByRole('menuitem', { name: 'Describe cog' });
  act(() => {
    item.focus();
  });
  const names = menuNames();
  for (let version = 2; version < 6; version++) {
    const asked = host.asks.length;
    hold('first', `Held first ${String(version)}`);
    changed();
    await waitFor(() => {
      expect(host.asks.length).toBeGreaterThan(asked);
    });
    await act(async () => undefined);
  }

  expect(screen.getByRole('menu')).toBe(menu);
  expect(document.activeElement).toBe(item);
  expect(menuNames()).toEqual(names);
});

describe('a backend action added as a row button', () => {
  beforeEach(() => {
    vi.spyOn(resourceService, 'CheckConnection').mockResolvedValue({
      status: ConnectionStatusCode.ConnectionStatusConnected,
      connection: null,
      error: '',
      details: '',
    });
  });
  afterEach(() => {
    resetConnectionReadinessForTests();
  });

  /** The list, with the action added in the Columns command as a person adds it. */
  async function added(
    label: string,
    {
      contributors = [cogs, bolts],
      ...options
    }: Mounted & {
      readonly contributors?: readonly ExtensionSource[];
      readonly others?: readonly PluginEntry[];
    } = {},
  ) {
    const backend = fakeBackend();
    const layouts = createColumnLayouts({
      backend,
      lifecycle: { onHide: () => () => undefined },
      report: vi.fn(),
    });
    layouts.activate();
    backend.answer();
    const screenOf = await mount('list', contributors, { ...options, layouts });
    await userEvent.click(await screen.findByRole('button', { name: 'Columns' }));
    await userEvent.click(await screen.findByRole('checkbox', { name: label }));
    await userEvent.keyboard('{Escape}');
    return screenOf;
  }

  const press = async (name: string) =>
    userEvent.click(await screen.findByRole('button', { name }));
  const ran = () => host.run.mock.calls.map((call) => JSON.stringify(call));

  it('runs on the object of its row and on no other', async () => {
    host.actions = ACTIONS;
    await added('Restart');

    await press('Restart for row-2');

    await waitFor(() => {
      expect(host.run).toHaveBeenCalledOnce();
    });
    expect(ran()[0]).toContain('"incarnation":"uid-row-2"');
    expect(ran()[0]).toContain('"restart"');
  });

  /** Presses the button of a row while the provider is asked, chooses the action in the menu at it once it is allowed, and gives the row's object the incarnation asked for. */
  async function chooseOnceAllowed(replacedBy?: string) {
    host.actions = GUARDED;
    let incarnation = 'uid-row-2';
    const answered = Promise.withResolvers<unknown>();
    host.access.mockReturnValue(answered.promise);
    await added('Restart', {
      recordOfRow: (name) => recordOf(name, name === 'row-2' ? { incarnation } : {}),
    });
    await press('Restart for row-2');
    const chosen = await screen.findByRole('menuitem', { name: 'Restart' });
    incarnation = replacedBy ?? incarnation;
    await act(async () => {
      answered.resolve([{ action: 'restart', state: 'allowed' }]);
    });
    await userEvent.click(chosen);
    await act(async () => undefined);
  }

  it('runs from the menu at the button once the provider allowed it', async () => {
    await chooseOnceAllowed();

    await waitFor(() => {
      expect(host.run).toHaveBeenCalledOnce();
    });
    expect(ran()[0]).toContain('"incarnation":"uid-row-2"');
  });

  it('does not run on an object that took the place of the one the menu at the button was opened for', async () => {
    await chooseOnceAllowed('uid-other');

    expect(ran().filter((call) => call.includes('uid-other'))).toEqual([]);
  });

  it("runs a guarded action chosen in the row's context menu", async () => {
    host.actions = GUARDED;
    host.access.mockImplementation(async () => [{ action: 'restart', state: 'allowed' }]);
    await mount('list');
    openRow('row-2');
    await waitFor(() => {
      expect(item('Restart').getAttribute('aria-disabled')).toBeNull();
    });

    await userEvent.click(item('Restart'));

    await waitFor(() => {
      expect(host.run).toHaveBeenCalledOnce();
    });
    expect(screen.queryByRole('dialog', { name: /failed/ })).toBeNull();
  });

  it('keeps a form of such an action alive while its object gets new versions, and runs on the newest', async () => {
    host.actions = [
      {
        ...GUARDED[0],
        paramsSchema: {
          type: 'object',
          additionalProperties: false,
          properties: { reason: { type: 'string', title: 'Reason' } },
        },
      },
    ];
    const later = Promise.withResolvers<unknown>();
    const allowed = [{ action: 'restart', state: 'allowed' }];
    host.access.mockImplementation(async () => allowed);
    let sourceRevision = '1';
    const { leave } = await mount('list', [cogs, bolts], {
      recordOfRow: (name) => {
        const held = recordOf(name);
        return {
          ...held,
          record: { ...held.record, sourceRevision: name === 'row-2' ? sourceRevision : '1' },
        };
      },
    });
    openRow('row-2');
    await waitFor(() => {
      expect(item('Restart').getAttribute('aria-disabled')).toBeNull();
    });
    await userEvent.click(item('Restart'));
    const form = await screen.findByRole('dialog');

    // The object changes twice under the open form, and the provider is slow to answer of the last version.
    sourceRevision = '2';
    leave('row-30');
    await act(async () => undefined);
    host.access.mockReturnValue(later.promise);
    sourceRevision = '3';
    leave('row-31');
    await act(async () => undefined);
    await userEvent.type(within(form).getByRole('textbox'), 'late');
    await userEvent.click(within(form).getByRole('button', { name: /^Restart/ }));
    // Held for the answer, and nothing against the action is said meanwhile.
    expect([
      host.run.mock.calls.length,
      form.textContent?.includes('no longer'),
      form.textContent?.includes('Waiting for the resource to be read again.'),
    ]).toEqual([0, false, true]);
    await act(async () => {
      later.resolve(allowed);
    });

    await waitFor(() => {
      expect(host.run).toHaveBeenCalledOnce();
    });
    expect(host.access.mock.calls.length).toBeGreaterThanOrEqual(3);
    expect(screen.queryByText(/no longer/)).toBeNull();
  });

  it('says at the button why it does not run where the provider refuses the person', async () => {
    host.actions = GUARDED;
    host.access.mockImplementation(async () => [
      { action: 'restart', state: 'denied', reason: 'No such right.' },
    ]);
    await added('Restart');

    await press('Restart for row-2');

    const refused = await screen.findByRole('menuitem', { name: 'Restart' });
    await waitFor(() => {
      expect(refused.getAttribute('aria-disabled')).toBe('true');
    });
    expect(refused.getAttribute('aria-description')).toContain('No such right.');
    await userEvent.click(refused);
    expect(host.run).not.toHaveBeenCalled();
  });

  it("offers another plugin's item, says it is reading at a row the host has not read, and runs it from there", async () => {
    const answer = holdAnswers();
    const { notices } = await added('Describe cog · cogs');

    await press('Describe cog · cogs for row-7');

    expect(menuNames()).toEqual(['Reading…']);
    await answer();
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Describe cog' }));
    await waitFor(() => {
      expect(told(notices())).toContainEqual(['cogs', 'About Held row-7 row-7']);
    });
  });

  it("runs another plugin's item at once on a row the host has read", async () => {
    const { notices } = await added('Describe cog · cogs');
    await read('row-3');

    await press('Describe cog · cogs for row-3');

    expect(screen.queryByRole('menu')).toBeNull();
    await waitFor(() => {
      expect(told(notices())).toContainEqual(['cogs', 'About Held row-3 row-3']);
    });
  });

  it("says whose another plugin's item is, in the picker and at the button, where it is named like one of the list's own, and marks one that destroys", async () => {
    const anvil = contributor(
      'anvil',
      [
        {
          id: 'restart',
          label: 'Restart',
          kind: 'menu',
          protocol: 'host/resource-item@1',
          requests: [],
          action: {
            kind: 'command',
            confirm: { title: 'Restart?', body: 'All goes.', verb: 'Restart', destructive: true },
          },
        },
      ],
      [{ target: 'host/resource-item', offer: 'restart' }],
    );
    host.actions = ACTIONS;
    const theirs = 'Restart (anvil/restart) · Anvil Works';
    await added('Restart', {
      contributors: [anvil],
      others: [
        {
          id: 'anvil',
          phase: 'ready',
          name: 'Anvil Works',
          contribution: acme({ plugin: { ...acme().plugin, name: 'Anvil Works' } }),
          generation: 'anvil-life',
        },
      ],
    });

    await userEvent.click(screen.getByRole('button', { name: 'Columns' }));
    await userEvent.click(
      within(screen.getByRole('group', { name: 'Anvil Works' })).getByRole('checkbox', {
        name: theirs,
      }),
    );
    await userEvent.keyboard('{Escape}');

    const button = await screen.findByRole('button', { name: `${theirs} for row-2` });
    expect([
      button.getAttribute('data-ov-destructive'),
      screen.getByRole('button', { name: 'Restart for row-2' }).getAttribute('data-ov-destructive'),
    ]).toEqual(['', null]);
  });

  it("marks another plugin's backend action as destroying once its catalog says so", async () => {
    const anvil = contributor(
      'anvil',
      [
        {
          id: 'wipe',
          label: 'Wipe all',
          kind: 'menu',
          protocol: 'host/resource-item@1',
          requests: [],
          action: { kind: 'action', id: 'wipe' },
        },
      ],
      [{ target: 'host/resource-item', offer: 'wipe' }],
    );
    host.actions = [{ ...ACTIONS[1], id: 'wipe', label: 'Wipe', scope: 'plugin' }];
    await added('Wipe all · anvil', { contributors: [anvil] });

    const button = await screen.findByRole('button', { name: 'Wipe all · anvil for row-2' });
    await waitFor(() => {
      expect(button.getAttribute('data-ov-destructive')).toBe('');
    });
  });
});

// Panels of others on the page of a resource, at the host's point `resource-panel`: closed headings after the cards, which a person opens.

/** What a panel's view does, by the offer's id. */
const PANELS = {
  shows: "function(p){return jsx('p',{children:'Panel of '+p.input.name});}",
  more: "function(p){return jsx('p',{children:'More of '+p.input.name});}",
  broken: "function(){throw new Error('Not today');}",
  stalls: 'function(){throw new Promise(function(){});}',
  blank: 'function(){return null;}',
  fourth: 'function(){return null;}',
  where: "function(p){return jsx('p',{children:'In '+p.input.connection});}",
  focuses: "function(){return jsx('input',{autoFocus:true,'aria-label':'Search pools'});}",
  alsoLeaves:
    "function(){R.useEffect(function(){return function(){throw new Error('On the way out too');};},[]);return jsx('p',{children:'Leaving'});}",
  typed: "function(){return jsx('input',{'aria-label':'Note'});}",
  counted: "function(){globalThis.panelDrawn();return jsx('p',{children:'Counted'});}",
  leaves:
    "function(){R.useEffect(function(){return function(){throw new Error('On the way out');};},[]);return jsx('p',{children:'Leaving'});}",
} as const;
const panelCode = new Map<string, string>();

/** A plugin of panels, each named `<Plugin> <offer>`, on the pages of items. */
function paneled(
  id: string,
  offers: ReadonlyArray<keyof typeof PANELS> = ['shows'],
  when: ExtensionEdge['when'] = [{ type: ITEMS }],
): ExtensionSource {
  panelCode.set(
    id,
    `System.register(['react/jsx-runtime','react'],function(ex){var jsx,R;return {setters:[function(m){jsx=m.jsx;},function(m){R=m;}],execute:function(){${offers.map((offer) => `ex('${offer}',${PANELS[offer]});`).join('')}}};});`,
  );
  return contributor(
    id,
    offers.map((offer) => ({
      id: offer,
      label: `${id} ${offer}`,
      kind: 'view',
      protocol: 'host/resource-panel@1',
      requests: ['name'],
      size: 'small',
    })),
    offers.map((offer) => ({ target: 'host/resource-panel', offer, when })),
  );
}

const viewsRead = () => readAsset.mock.calls.filter((call) => call[2] === 'views').length;
const open = async (title: string, by: string) =>
  userEvent.click(screen.getByRole('button', { name: `Expand ${title}, from ${by}` }));
const bodyOf = (title: string) => cardOf(title).querySelector<HTMLElement>('[data-ov-part="body"]');
const stored = () => {
  const backend = fakeBackend();
  const layouts = createColumnLayouts({
    backend,
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  layouts.activate();
  backend.answer();
  return layouts;
};

describe("the host's panels on the page of a resource", () => {
  it("draws closed headings after the cards, with no code of the plugin and nothing read, and opens a panel with the host's reading", async () => {
    await mount('detail', [paneled('pools'), carded('gears')], { overview: true });
    await shownCards('gears card', 'pools shows');
    expect(viewsRead()).toBe(0);
    expect(bodyOf('pools shows')).toBeNull();
    await open('pools shows', 'pools');
    await waitFor(() => {
      expect(bodyOf('pools shows')).toHaveTextContent('Panel of Wheel');
    });
    expect(bodyOf('pools shows')).toHaveAttribute('data-ov-rows');
    expect(bodyOf('pools shows')!.style.getPropertyValue('--_rows')).toBe('5');
  });

  it('keeps several open panels of several plugins beside a tab of another, none ending another', async () => {
    await mount('detail', [paneled('pools', ['shows', 'more']), paneled('costs'), cogs], {
      overview: true,
    });
    await shownCards('costs shows', 'pools more', 'pools shows');
    await open('costs shows', 'costs');
    await open('pools more', 'pools');
    await open('pools shows', 'pools');
    await waitFor(() => {
      expect(
        [bodyOf('costs shows'), bodyOf('pools more'), bodyOf('pools shows')].map(
          (body) => body?.querySelector('p')?.textContent,
        ),
      ).toEqual(['Panel of Wheel', 'More of Wheel', 'Panel of Wheel']);
    });
    // An item of the header's menu that opens a view replaces the tab on screen, and the panels are there when the person comes back.
    await openHeader();
    await userEvent.click(item('Show cog face'));
    await screen.findByText(/^Face /);
    await userEvent.click(screen.getByRole('tab', { name: 'Overview' }));
    await waitFor(() => {
      expect(
        [bodyOf('costs shows'), bodyOf('pools more'), bodyOf('pools shows')].map(
          (body) => body?.querySelector('p')?.textContent,
        ),
      ).toEqual(['Panel of Wheel', 'More of Wheel', 'Panel of Wheel']);
    });
  });

  it('keeps a panel open for the type: on the next object, and after a restart', async () => {
    const layouts = stored();
    const page = await mount('detail', [paneled('pools')], { overview: true, layouts });
    await shownCards('pools shows');
    await open('pools shows', 'pools');
    hold('next', 'Axle');
    page.show(recordOf('next'));
    await waitFor(() => {
      expect(bodyOf('pools shows')).toHaveTextContent('Panel of Axle');
    });
    expect(bodyOf('pools shows')).not.toHaveTextContent('Wheel');
    cleanup();
    await mount('detail', [paneled('pools')], { overview: true, layouts });
    await waitFor(() => {
      expect(bodyOf('pools shows')).toHaveTextContent('Panel of Wheel');
    });
  });

  it('holds the rows of a panel that throws, hangs or draws nothing, says so in its frame alone, and offers Retry', async () => {
    await mount(
      'detail',
      [paneled('a', ['broken']), paneled('b', ['stalls']), paneled('c', ['blank'])],
      { overview: true },
    );
    await shownCards('a broken', 'b stalls', 'c blank');
    vi.useFakeTimers({ shouldAdvanceTime: true });
    await open('a broken', 'a');
    await open('b stalls', 'b');
    await open('c blank', 'c');
    await waitFor(() => {
      expect(bodyOf('a broken')).toHaveTextContent('a did not load');
    });
    expect(bodyOf('b stalls')).not.toHaveTextContent('did not load');
    await act(async () => vi.advanceTimersByTimeAsync(5_000));
    await waitFor(() => {
      expect(bodyOf('b stalls')).toHaveTextContent('b did not load');
    });
    expect(within(bodyOf('b stalls')!).getByRole('button', { name: 'Retry' })).toBeVisible();
    // What draws nothing is said to be not known by a mark that the stylesheet shows after 5 s, and hides once the view draws.
    expect(bodyOf('c blank')!.querySelector('[data-ov-rows] *, *')).not.toBeNull();
    expect(within(bodyOf('c blank')!).getByLabelText(/not known/i)).toBeInTheDocument();
    for (const title of ['a broken', 'b stalls', 'c blank']) {
      expect(bodyOf(title)!.style.getPropertyValue('--_rows')).toBe('5');
    }
  });

  it("hides a panel from its heading for the type, and brings it back from the page's own menu", async () => {
    const layouts = stored();
    await mount('detail', [paneled('pools', ['shows', 'more'])], { overview: true, layouts });
    await shownCards('pools more', 'pools shows');
    await userEvent.click(screen.getByRole('button', { name: 'More for pools more' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Hide' }));
    await shownCards('pools shows');
    await openHeader();
    await userEvent.click(screen.getByRole('menuitem', { name: 'Panels' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: 'pools more' }));
    // It was here before in this visit: it comes back at the end.
    await shownCards('pools shows', 'pools more');
  });

  it('keeps an open panel and what it drew while the window is hidden, with no demand, and draws it under a new one when it is seen', async () => {
    const { authority } = await mount('detail', [paneled('pools')], {
      overview: true,
      layouts: stored(),
    });
    await shownCards('pools shows');
    await open('pools shows', 'pools');
    const body = await screen.findByText(/Panel of Wheel/);
    const began = vi.spyOn(authority, 'beginDemand');
    const ended = vi.spyOn(authority, 'endDemand');
    const see = (hidden: boolean) => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
    };

    try {
      see(true);
      expect(ended).toHaveBeenCalled();
      expect(began).not.toHaveBeenCalled();
      expect(body.isConnected).toBe(true);
      expect(body).not.toBeVisible();
      see(false);
      await vi.waitFor(() => expect(body).toBeVisible());
      expect(screen.getByText(/Panel of Wheel/)).toBe(body);
    } finally {
      Reflect.deleteProperty(document, 'hidden');
    }
  });

  it('draws three panels of one plugin and no more', async () => {
    await mount('detail', [paneled('pools', ['blank', 'broken', 'fourth', 'more'])], {
      overview: true,
    });
    await shownCards('pools blank', 'pools broken', 'pools fourth');
  });

  it("lists in the page's menu a panel that the limit leaves out, and draws it as soon as one is hidden", async () => {
    const three = ['shows', 'more', 'blank'] as const;
    await mount('detail', [paneled('a', three), paneled('b', three), paneled('c', three)], {
      overview: true,
      layouts: stored(),
    });
    const drawnPanels = () => screen.queryAllByRole('button', { name: /^Expand / }).length;
    await waitFor(() => {
      expect(drawnPanels()).toBe(8);
    });
    expect(screen.queryByRole('heading', { name: 'c shows' })).toBeNull();
    await openHeader();
    await userEvent.click(screen.getByRole('menuitem', { name: 'Panels' }));
    expect(await screen.findByRole('menuitem', { name: 'c shows' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    await userEvent.keyboard('{Escape}{Escape}');
    await userEvent.click(screen.getByRole('button', { name: 'More for a blank' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Hide' }));
    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'c shows' })).toBeVisible();
    });
    expect(drawnPanels()).toBe(8);
  });

  it("draws a plugin's panel directly after its card, and the panels of a plugin with no card after all cards", async () => {
    const [card, panel] = [carded('gears'), paneled('gears')].map(
      (source) => JSON.parse(source.manifest) as { offers: unknown[]; bindings: unknown[] },
    );
    const both = {
      ...carded('gears'),
      manifest: JSON.stringify({
        ...card,
        offers: [...card.offers, ...panel.offers],
        bindings: [...card.bindings, ...panel.bindings],
      }),
    };
    await mount('detail', [paneled('cogs2'), both, carded('wheels')], { overview: true });
    await shownCards('gears card', 'gears shows', 'wheels card', 'cogs2 shows');
  });

  it("says a title that is the plugin's name once", async () => {
    const pools = paneled('pools');
    await mount(
      'detail',
      [{ ...pools, manifest: pools.manifest.replace('"label":"pools shows"', '"label":"Pools"') }],
      { overview: true },
    );
    await shownCards('Pools');
    expect(screen.getByRole('button', { name: 'Expand Pools' })).toBeVisible();
    expect(cardOf('Pools')).toHaveTextContent(/^Pools$/);
  });

  it('draws closed a panel whose last start never finished, until the person opens it', async () => {
    const layouts = stored();
    await mount('detail', [paneled('pools')], { overview: true, layouts });
    await shownCards('pools shows');
    await open('pools shows', 'pools');
    await waitFor(() => {
      expect(bodyOf('pools shows')).toHaveTextContent('Panel of Wheel');
    });
    cleanup();
    window.localStorage.setItem('ov.panel.starting:pools/shows', '1');
    readAsset.mockClear();
    await mount('detail', [paneled('pools')], { overview: true, layouts });
    await shownCards('pools shows');
    expect(screen.getByRole('button', { name: 'Expand pools shows, from pools' })).toBeVisible();
    expect(viewsRead()).toBe(0);
    await open('pools shows', 'pools');
    await waitFor(() => {
      expect(bodyOf('pools shows')).toHaveTextContent('Panel of Wheel');
    });
  });

  it('lets no panel that the page opens with take the focus', async () => {
    const layouts = stored();
    await mount('detail', [paneled('pools', ['focuses'])], { overview: true, layouts });
    await shownCards('pools focuses');
    await open('pools focuses', 'pools');
    await screen.findByRole('textbox', { name: 'Search pools' });
    cleanup();
    await mount('detail', [paneled('pools', ['focuses'])], { overview: true, layouts });
    const input = await screen.findByRole('textbox', { name: 'Search pools' });
    act(() => {
      input.focus();
    });
    expect(input).not.toHaveFocus();
    // Drawn and a second past: focus that is set with no press and no key, as a screen reader sets it, stays.
    await act(async () => new Promise((done) => setTimeout(done, 1_100)));
    act(() => {
      input.focus();
    });
    expect(input).toHaveFocus();
    act(() => {
      input.blur();
    });
    await userEvent.click(input);
    expect(input).toHaveFocus();
  });

  it('starts no other panel anew when one that throws as it leaves is hidden, and two that throw stay on the page', async () => {
    const { authority } = await mount(
      'detail',
      [paneled('pools', ['leaves', 'alsoLeaves']), paneled('costs', ['typed'])],
      { overview: true, layouts: stored() },
    );
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    await shownCards('costs typed', 'pools alsoLeaves', 'pools leaves');
    await open('costs typed', 'costs');
    await open('pools leaves', 'pools');
    await open('pools alsoLeaves', 'pools');
    await userEvent.type(await screen.findByRole('textbox', { name: 'Note' }), 'kept words');
    await waitFor(() => {
      expect(screen.getAllByText('Leaving')).toHaveLength(2);
    });
    await userEvent.click(screen.getByRole('button', { name: 'More for pools leaves' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Hide' }));
    await shownCards('costs typed', 'pools alsoLeaves');
    expect(screen.getByRole('textbox', { name: 'Note' })).toHaveValue('kept words');
    expect(screen.getByText('Leaving')).toBeVisible();
    await userEvent.click(screen.getByRole('button', { name: 'More for pools alsoLeaves' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Hide' }));
    await shownCards('costs typed');
    expect(screen.getByRole('textbox', { name: 'Note' })).toHaveValue('kept words');
    // Each failure is told of the plugin whose panel threw, and nothing of the one that stands.
    await waitFor(() => {
      expect(
        [...authority.diagnostics.getSnapshot().records]
          .filter(([, record]) => record.failure !== undefined)
          .map(([key]) => key.includes('pools')),
      ).toEqual([true, true]);
    });
  });

  it('draws no other panel again for one that is hidden and throws nothing', async () => {
    const drawn = vi.fn();
    vi.stubGlobal('panelDrawn', drawn);
    await mount('detail', [paneled('costs', ['counted']), paneled('pools', ['shows'])], {
      overview: true,
      layouts: stored(),
    });
    await shownCards('costs counted', 'pools shows');
    await open('costs counted', 'costs');
    await screen.findByText('Counted');
    await act(async () => new Promise((done) => setTimeout(done, 50)));
    const before = drawn.mock.calls.length;
    await userEvent.click(screen.getByRole('button', { name: 'More for pools shows' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Hide' }));
    await shownCards('costs counted');
    await act(async () => new Promise((done) => setTimeout(done, 50)));
    expect(drawn.mock.calls.length).toBe(before);
    vi.unstubAllGlobals();
  });

  it('gives a plugin with a card and a panel one frame: the card as it is, the panel a part under its facts, one menu', async () => {
    const [card, panel] = [carded('gears'), paneled('gears')].map(
      (source) => JSON.parse(source.manifest) as { offers: unknown[]; bindings: unknown[] },
    );
    const both = {
      ...carded('gears'),
      manifest: JSON.stringify({
        ...card,
        offers: [...card.offers, ...panel.offers],
        bindings: [...card.bindings, ...panel.bindings],
      }),
    };
    await mount('detail', [both], { overview: true, layouts: stored() });
    await shownCards('gears card', 'gears shows');
    const frame = cardOf('gears card');
    expect(
      document.querySelectorAll('[data-detail-part="overview"] [data-ov-part="section-card"]'),
    ).toHaveLength(2);
    expect(within(frame).getByRole('heading', { name: 'gears shows', level: 3 })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'More for gears shows' })).toBeNull();
    await waitFor(() => {
      expect(frame).toHaveTextContent('Held');
    });
    const facts = within(frame).getByRole('group', { name: /gears card/ });
    const read = readAsset.mock.calls.filter((call) => call[2] !== 'views').length;
    await open('gears shows', 'gears');
    await waitFor(() => {
      expect(frame).toHaveTextContent('Panel of Wheel');
    });
    // The facts stay as they stood: the card is neither drawn anew nor asked again for the part that opens under it.
    expect(within(frame).getByRole('group', { name: /gears card/ })).toBe(facts);
    expect(readAsset.mock.calls.filter((call) => call[2] !== 'views')).toHaveLength(read);
    await userEvent.click(within(frame).getByRole('button', { name: 'More for gears' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Hide gears shows' }));
    await shownCards('gears card');
    expect(within(frame).getByRole('group', { name: /gears card/ })).toBe(facts);
    expect(within(frame).queryByRole('button', { name: 'More for gears' })).toBeNull();
  });

  it('leaves what stands as it stands: a card that goes leaves its heading, and one that comes later has its own frame below', async () => {
    const [card, panel] = [carded('gears'), paneled('gears', ['typed'])];
    const parsed = [card, panel].map(
      (source) => JSON.parse(source.manifest) as { offers: unknown[]; bindings: unknown[] },
    );
    const both = {
      ...card,
      manifest: JSON.stringify({
        ...parsed[0],
        offers: [...parsed[0].offers, ...parsed[1].offers],
        bindings: [...parsed[0].bindings, ...parsed[1].bindings],
      }),
    };
    const { authority } = await mount('detail', [both], { overview: true, layouts: stored() });
    await shownCards('gears card', 'gears typed');
    await open('gears typed', 'gears');
    await userEvent.type(await screen.findByRole('textbox', { name: 'Note' }), 'kept words');
    const note = screen.getByRole('textbox', { name: 'Note' });
    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set(['gears/card']) });
    });
    await waitFor(() => {
      expect(cardOf('gears card')).toHaveTextContent('Not available');
    });
    expect(screen.getByRole('textbox', { name: 'Note' })).toBe(note);
    expect(note).toHaveValue('kept words');
    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set() });
    });
    await waitFor(() => {
      expect(cardOf('gears card')).not.toHaveTextContent('Not available');
    });
    expect(screen.getByRole('textbox', { name: 'Note' })).toBe(note);

    // A card that was not there as the panel was drawn does not take the panel into its frame.
    cleanup();
    const late = await mount('detail', [both], { overview: true });
    act(() => {
      late.authority.setSwitches({ enabled: true, disabled: new Set(['gears/card']) });
    });
    await shownCards('gears typed');
  });

  it('gives one frame also where the panel holds by a label that the host answers later than the type', async () => {
    const [card, panel] = [
      carded('gears'),
      paneled('gears', ['shows'], [{ type: ITEMS }, { label: 'app' }]),
    ].map((source) => JSON.parse(source.manifest) as { offers: unknown[]; bindings: unknown[] });
    const both = {
      ...carded('gears'),
      manifest: JSON.stringify({
        ...card,
        offers: [...card.offers, ...panel.offers],
        bindings: [...card.bindings, ...panel.bindings],
      }),
    };
    await mount('detail', [both], { overview: true });
    await shownCards('gears card', 'gears shows');
    expect(
      within(cardOf('gears card')).getByRole('heading', { name: 'gears shows', level: 3 }),
    ).toBeVisible();
  });

  it("places what comes later after all that stands, so that no other plugin's frame moves", async () => {
    const [card, panel] = [carded('gears'), paneled('gears')].map(
      (source) => JSON.parse(source.manifest) as { offers: unknown[]; bindings: unknown[] },
    );
    const both = {
      ...carded('gears'),
      manifest: JSON.stringify({
        ...card,
        offers: [...card.offers, ...panel.offers],
        bindings: [...card.bindings, ...panel.bindings],
      }),
    };
    const again = await mount('detail', [both, paneled('pools')], { overview: true });
    act(() => {
      again.authority.setSwitches({ enabled: true, disabled: new Set(['gears/card']) });
    });
    await shownCards('gears shows', 'pools shows');
    await act(async () => new Promise((done) => setTimeout(done, 50)));
    act(() => {
      again.authority.setSwitches({ enabled: true, disabled: new Set() });
    });
    await shownCards('gears shows', 'pools shows', 'gears card');
  });

  it('shows an open panel of a plugin that is starting as loading, and says so of one that is turned off', async () => {
    const { authority } = await mount('detail', [paneled('pools')], { overview: true });
    await shownCards('pools shows');
    await open('pools shows', 'pools');
    await waitFor(() => {
      expect(bodyOf('pools shows')).toHaveTextContent('Panel of Wheel');
    });
    // The window lists it as on, and it has published nothing yet.
    await act(async () => {
      authority.setListed(['pools', 'owner']);
      await authority.replaceSources([owner]);
    });
    expect(bodyOf('pools shows')!.querySelector('[aria-busy="true"]')).not.toBeNull();
    expect(bodyOf('pools shows')).not.toHaveTextContent('This plugin');
    act(() => {
      authority.setListed(['owner']);
    });
    await waitFor(() => {
      expect(bodyOf('pools shows')).toHaveTextContent(
        'This plugin is not installed, or is turned off.',
      );
    });
  });

  it('keeps the heading of a plugin that is turned off while its panel is open, and nothing of it runs', async () => {
    const { authority } = await mount('detail', [paneled('pools')], { overview: true });
    await shownCards('pools shows');
    await open('pools shows', 'pools');
    await waitFor(() => {
      expect(bodyOf('pools shows')).toHaveTextContent('Panel of Wheel');
    });
    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set(['pools/shows']) });
    });
    await waitFor(() => {
      expect(bodyOf('pools shows')).not.toHaveTextContent('Panel of');
    });
    expect(headings()).toEqual(['Owner facts', 'pools shows']);
    expect(bodyOf('pools shows')!.style.getPropertyValue('--_rows')).toBe('5');
  });

  it('keeps an open panel while its condition is not known or says no, until the page is left', async () => {
    host.label = 'yes';
    const { authority } = await mount(
      'detail',
      [paneled('pools', ['shows'], [{ type: ITEMS }, { label: 'app' }])],
      { overview: true },
    );
    await shownCards('pools shows');
    await open('pools shows', 'pools');
    for (const answer of ['unknown', 'no']) {
      host.label = answer;
      changed();
      await act(async () => undefined);
      expect(headings()).toEqual(['Owner facts', 'pools shows']);
      expect(bodyOf('pools shows')!.style.getPropertyValue('--_rows')).toBe('5');
    }

    expect(authority.catalogue().waiting).toEqual([]);
  });

  it("keeps the owner's page when a panel throws as it is taken away: on close, on the next object and when the plugin is turned off", async () => {
    const { authority, show } = await mount('detail', [paneled('pools', ['leaves'])], {
      overview: true,
      layouts: stored(),
    });
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const drawn = async () => {
      await waitFor(() => {
        expect(bodyOf('pools leaves')).toHaveTextContent('Leaving');
      });
    };

    await shownCards('pools leaves');
    await open('pools leaves', 'pools');
    await drawn();
    await userEvent.click(
      screen.getByRole('button', { name: 'Collapse pools leaves, from pools' }),
    );
    await shownCards('pools leaves');
    expect(screen.getByText('Owner facts')).toBeVisible();
    // Said of the plugin whose code threw, and not of the page's.
    await waitFor(() => {
      expect(
        [...authority.diagnostics.getSnapshot().records]
          .filter(([, record]) => record.failure !== undefined)
          .map(([key]) => key.includes('pools')),
      ).toEqual([true]);
    });
    await open('pools leaves', 'pools');
    await drawn();
    hold('next', 'Axle');
    show(recordOf('next'));
    await drawn();
    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set(['pools/leaves']) });
    });
    await waitFor(() => {
      expect(bodyOf('pools leaves')).not.toHaveTextContent('Leaving');
    });
    expect(screen.getByText('Owner facts')).toBeVisible();
    expect(screen.queryByText(/failed to display|couldn.t show/i)).toBeNull();
  });
});

/** A plugin of panels on the page of a connection of the plugin whose pages these are. */
function spread(
  id: string,
  offers: ReadonlyArray<keyof typeof PANELS> = ['where'],
): ExtensionSource {
  paneled(id, offers);
  return contributor(
    id,
    offers.map((offer) => ({
      id: offer,
      label: `${id} ${offer}`,
      kind: 'view' as const,
      protocol: 'host/connection-panel@1',
      requests: ['connection'],
      size: 'small' as const,
    })),
    offers.map((offer) => ({
      target: 'host/connection-panel',
      offer,
      when: [{ field: 'connection', equals: 'west' }],
    })),
  );
}

describe("the host's panels on the page of a connection", () => {
  it('draws closed headings with no code of the plugin, and tells an opened panel its connection', async () => {
    await mount('summary', [spread('costs')]);
    await shownCards('costs where');
    expect(viewsRead()).toBe(0);
    await open('costs where', 'costs');
    await waitFor(() => {
      expect(bodyOf('costs where')).toHaveTextContent('In west');
    });
  });

  it("keeps a panel open after a restart, and hides it for the page and brings it back from the page's menu", async () => {
    const layouts = stored();
    await mount('summary', [spread('costs')], { layouts });
    await shownCards('costs where');
    await open('costs where', 'costs');
    cleanup();
    await mount('summary', [spread('costs')], { layouts });
    await waitFor(() => {
      expect(bodyOf('costs where')).toHaveTextContent('In west');
    });
    await userEvent.click(screen.getByRole('button', { name: 'More for costs where' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Hide' }));
    await waitFor(() => {
      expect(screen.queryByText('costs where')).not.toBeInTheDocument();
    });
    await openHeader();
    await userEvent.click(screen.getByRole('menuitem', { name: 'Panels' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: 'costs where' }));
    await shownCards('costs where');
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'More for costs where' })).toHaveFocus();
    });
  });

  it('keeps its panels while the connection is silent', async () => {
    const page = await mount('summary', [spread('costs')]);
    await shownCards('costs where');
    page.disconnect();
    await act(async () => new Promise((resolve) => setTimeout(resolve, 600)));
    await shownCards('costs where');
  });

  it('draws no heading of a panel whose condition names another connection', async () => {
    const other = paneled('pools');
    await mount('summary', [
      spread('costs'),
      contributor(
        'far',
        [
          {
            id: 'where',
            label: 'far where',
            kind: 'view',
            protocol: 'host/connection-panel@1',
            requests: ['connection'],
            size: 'small',
          },
        ],
        [
          {
            target: 'host/connection-panel',
            offer: 'where',
            when: [{ field: 'connection', equals: 'elsewhere' }],
          },
        ],
      ),
      other,
    ]);
    await shownCards('costs where');
    expect(screen.queryByText('far where')).not.toBeInTheDocument();
    expect(screen.queryByText('pools shows')).not.toBeInTheDocument();
  });
});

describe("moving the host's panels", () => {
  const choose = async (of: string, ...items: readonly string[]) => {
    await userEvent.click(screen.getByRole('button', { name: `More for ${of}` }));
    for (const name of items) {
      await userEvent.click(await screen.findByRole('menuitem', { name }));
    }
  };

  it('moves a panel up without starting its view again, keeps the order for the page, and gives the focus back', async () => {
    const layouts = stored();
    await mount('detail', [paneled('a', ['typed']), paneled('b')], { overview: true, layouts });
    await shownCards('a typed', 'b shows');
    await open('a typed', 'a');
    const note = await screen.findByRole('textbox', { name: 'Note' });
    await userEvent.type(note, 'kept');
    await choose('b shows', 'Move up');
    await shownCards('b shows', 'a typed');
    expect(screen.getByRole('textbox', { name: 'Note' })).toHaveValue('kept');
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'More for b shows' })).toHaveFocus();
    });
    cleanup();
    await mount('detail', [paneled('a', ['typed']), paneled('b')], { overview: true, layouts });
    await shownCards('b shows', 'a typed');
  });

  it("moves a plugin's frame as one, and its panels among themselves", async () => {
    const layouts = stored();
    const [card, panel] = [carded('gears'), paneled('gears', ['shows', 'more'])].map(
      (source) => JSON.parse(source.manifest) as { offers: unknown[]; bindings: unknown[] },
    );
    const both = {
      ...carded('gears'),
      manifest: JSON.stringify({
        ...card,
        offers: [...card.offers, ...panel.offers],
        bindings: [...card.bindings, ...panel.bindings],
      }),
    };
    await mount('detail', [both, paneled('pools')], { overview: true, layouts });
    await waitFor(() => {
      expect(
        headings().filter((title) => title === 'gears card' || title === 'pools shows'),
      ).toEqual(['gears card', 'pools shows']);
    });
    const titles = () =>
      [
        ...cardOf('gears card').querySelectorAll(
          '[data-ov-part="section-part"] [data-ov-part="heading"]',
        ),
      ].map((node) => node.textContent);
    expect(titles()).toEqual(['gears more', 'gears shows']);
    await userEvent.click(screen.getByRole('button', { name: 'More for gears' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Move gears shows' }));
    await waitFor(() => {
      expect(screen.getAllByRole('menuitem', { name: 'Move up' })).toHaveLength(2);
    });
    await userEvent.click(screen.getAllByRole('menuitem', { name: 'Move up' })[1]);
    await waitFor(() => {
      expect(titles()).toEqual(['gears shows', 'gears more']);
    });
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'More for gears' })).toHaveFocus();
    });
    await choose('gears', 'Move down');
    await waitFor(() => {
      expect(
        headings().filter((title) => title === 'gears card' || title === 'pools shows'),
      ).toEqual(['pools shows', 'gears card']);
    });
  });

  it('does not move the first up or the last down', async () => {
    await mount('detail', [paneled('a'), paneled('b')], { overview: true, layouts: stored() });
    await shownCards('a shows', 'b shows');
    await userEvent.click(screen.getByRole('button', { name: 'More for a shows' }));
    expect(screen.getByRole('menuitem', { name: 'Move up' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(screen.getByRole('menuitem', { name: 'Move down' })).not.toHaveAttribute(
      'aria-disabled',
    );
  });
});

// Facts of a type: the owner of the page states them once, and an offer at a point of the host names the set, tests its fields and is told them. The host reads the values with the object.
const WHEEL_FACTS = {
  protocol: 'owner/wheel-facts@1',
  types: ITEMS,
  fields: { phase: 'string', turns: 'number' },
} as const;
const publisher = (
  ...facts: ReadonlyArray<{
    readonly protocol: string;
    readonly types: typeof ITEMS;
    readonly fields: Readonly<Record<string, string>>;
  }>
): ExtensionSource => ({
  ...owner,
  name: 'Owner',
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: 'owner',
    points: [],
    offers: [],
    bindings: [],
    ...(facts.length > 0 ? { facts } : {}),
  }),
});
const gauges = contributor(
  'gauges',
  [
    {
      id: 'face',
      label: 'Gauge face',
      kind: 'view',
      protocol: 'host/resource-tab@1',
      facts: WHEEL_FACTS,
      requests: ['name', 'phase'],
    },
    {
      id: 'tell',
      label: 'Describe turns',
      kind: 'menu',
      protocol: 'host/resource-item@1',
      facts: WHEEL_FACTS,
      requests: ['turns'],
      action: { kind: 'info' },
    },
  ],
  [
    { target: 'host/resource-tab', offer: 'face', when: [{ field: 'phase', equals: 'Running' }] },
    { target: 'host/resource-item', offer: 'tell' },
  ],
);
function holdFacts(name: string, facts: Readonly<Record<string, string | number>>): void {
  hold(name);
  host.held.set(`key-${name}`, {
    ...(host.held.get(`key-${name}`) as Record<string, unknown>),
    facts,
  });
}

/** The page of the fixture's owner beside the plugin that publishes its facts, or none of them. */
const mountWithFacts = async (
  kind: 'detail' | 'list',
  published: ExtensionSource = publisher(WHEEL_FACTS),
) => mount(kind, [gauges, bolts], { owned: published });

/** A plugin with all a page of a resource has of another's: two tabs, a card in the Overview and a panel. */
function everywhere(): ExtensionSource {
  const [card, panel, tab] = [carded('gears'), paneled('gears'), bolts].map(
    (source) =>
      JSON.parse(source.manifest) as {
        offers: Array<Record<string, unknown>>;
        bindings: unknown[];
      },
  );
  cardCode.set(
    'gears',
    `System.register([],function(ex){return {execute:function(){ex('card',${CARDS.card});}}});`,
  );
  panelCode.set(
    'gears',
    `System.register(['react/jsx-runtime','react'],function(ex){var jsx,R;return {setters:[function(m){jsx=m.jsx;},function(m){R=m;}],execute:function(){${['shows', 'face', 'other'].map((offer) => `ex('${offer}',${PANELS.shows});`).join('')}}};});`,
  );
  return contributor(
    'gears',
    [
      ...card.offers,
      ...panel.offers,
      { ...tab.offers[0], label: 'Gear face' },
      { ...tab.offers[0], id: 'other', label: 'Gear other' },
    ] as unknown as ExtensionOffer[],
    [
      ...card.bindings,
      ...panel.bindings,
      { target: 'host/resource-tab', offer: 'face' },
      { target: 'host/resource-tab', offer: 'other' },
    ] as ExtensionEdge[],
  );
}

/** What a person can see of the page, after every change to it: the strip, and the words of each card as they are drawn or stand as a picture. */
function watched() {
  const read = () => {
    const tabs = screen
      .queryAllByRole('tab')
      .map((tab) => tab.textContent)
      .join('|');
    // Where a picture lies on a place, the picture is what is seen of it.
    const under = (card: Element) => {
      for (let at: Element | null = card; at; at = at.parentElement) {
        if (at.previousElementSibling?.hasAttribute('data-still')) {
          return true;
        }
      }

      return false;
    };

    const cards = [...document.querySelectorAll('[data-ov-part="section-card"]')]
      .filter((card) => !under(card))
      .map((card) => {
        const seen = card.cloneNode(true) as Element;
        for (const picture of seen.querySelectorAll('[data-still]')) {
          picture.nextElementSibling?.remove();
        }

        return seen.textContent;
      })
      .join(' / ');
    return `${tabs} :: ${cards}`;
  };

  const frames = new Set([read()]);
  const observer = new MutationObserver(() => {
    frames.add(read());
  });
  observer.observe(document.body, {
    subtree: true,
    childList: true,
    characterData: true,
    attributes: true,
  });
  return () => {
    observer.disconnect();
    return [...frames];
  };
}

describe('a reload of the page’s own plugin while the window is hidden', () => {
  it('keeps a tab at the host’s points, and gives it when the window is seen again', async () => {
    const gears = everywhere();
    const { authority, plugins } = await mount('detail', [gears], { overview: true });
    await screen.findByText('Wheel');
    await userEvent.click(await screen.findByRole('tab', { name: 'Gear face' }));
    await waitFor(() => {
      expect(document.querySelector('[aria-busy="true"]')).toBeNull();
    });
    let hidden = true;
    const spy = vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden);
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    const [entry] = plugins.getSnapshot();
    await act(async () => {
      plugins.set([{ id: 'owner', name: 'Owner', phase: 'loading' }]);
      await authority.replaceSources([gears]);
    });
    await act(async () => {
      await authority.replaceSources([gears, { ...owner, generation: 'owner-next' }]);
      plugins.set([{ ...entry, generation: 'owner-next' }]);
    });
    await act(async () => new Promise((resolve) => setTimeout(resolve, 100)));
    hidden = false;
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await waitFor(() => {
      expect(screen.getByRole('tab', { name: 'Gear face', selected: true })).toBeVisible();
    });
    spy.mockRestore();
  });
});

describe('a reload of the page’s own plugin', () => {
  it('keeps the chosen tab of another plugin, and shows no other tab of the strip as chosen on the way', async () => {
    const gears = everywhere();
    const { authority, plugins } = await mount('detail', [gears, bolts], { overview: true });
    await screen.findByText('Wheel');
    await userEvent.click(await screen.findByRole('tab', { name: 'Gear face' }));
    await waitFor(() => {
      expect(document.querySelector('[aria-busy="true"]')).toBeNull();
    });
    const chosen = () =>
      screen
        .queryAllByRole('tab', { selected: true })
        .map((tab) => tab.textContent)
        .join();
    const before = chosen();
    // Where the chosen tab stands: what is before it in its strip.
    const place = () => {
      const strip = screen.queryByRole('tab', { name: 'Gear face' })?.closest('[role="tablist"]');
      const names = [...(strip?.querySelectorAll('[role="tab"]') ?? [])].map(
        (tab) => tab.textContent,
      );
      return strip ? names.slice(0, names.indexOf('Gear face')).join() : undefined;
    };

    const stood = place();
    const places = new Set<string | undefined>();
    const frames = new Set<string>();
    const observer = new MutationObserver(() => {
      frames.add(chosen());
      places.add(place());
    });
    observer.observe(document.body, { subtree: true, childList: true, attributes: true });
    const [entry] = plugins.getSnapshot();
    await act(async () => {
      plugins.set([{ id: 'owner', name: 'Owner', phase: 'loading' }]);
      await authority.replaceSources([gears, bolts]);
    });
    await act(async () => {
      await authority.replaceSources([gears, bolts, { ...owner, generation: 'owner-next' }]);
      plugins.set([{ ...entry, generation: 'owner-next' }]);
    });
    await act(async () => new Promise((resolve) => setTimeout(resolve, 100)));
    observer.disconnect();
    expect(chosen()).toBe(before);
    expect([...places].filter((one) => one !== undefined && one !== stood)).toEqual([]);
    // A frame with the window's tab alone is one with no strip yet.
    expect([...frames].filter((tabs) => tabs.includes(',') && tabs !== before)).toEqual([]);
  });
});

describe('a reload of the page’s own plugin whose tab does not come back', () => {
  const reload = async (
    mounted: Awaited<ReturnType<typeof mount>>,
    sources: readonly ExtensionSource[],
    meanwhile: () => void,
  ) => {
    const { authority, plugins } = mounted;
    const [entry] = plugins.getSnapshot();
    await act(async () => {
      plugins.set([{ id: 'owner', name: 'Owner', phase: 'loading' }]);
      await authority.replaceSources(sources);
    });
    meanwhile();
    await act(async () => {
      await authority.replaceSources([...sources, { ...owner, generation: 'owner-next' }]);
      plugins.set([{ ...entry, generation: 'owner-next' }]);
    });
    await act(async () => new Promise((resolve) => setTimeout(resolve, 200)));
  };

  const choose = async () => {
    const gears = everywhere();
    const mounted = await mount('detail', [gears], { overview: true });
    await screen.findByText('Wheel');
    await userEvent.click(await screen.findByRole('tab', { name: 'Gear face' }));
    await waitFor(() => {
      expect(document.querySelector('[aria-busy="true"]')).toBeNull();
    });
    return { gears, mounted };
  };

  it('shows what the page says where its read fails, and no tab that loads for good', async () => {
    const { gears, mounted } = await choose();
    await reload(mounted, [gears], () => {
      mounted.say({ state: { kind: 'failed', message: 'Refused by the test.' } });
    });
    expect(screen.getByText(/Refused by the test/)).toBeVisible();
  });

  it('gives the page its first tab where the plugin of the chosen one is turned off', async () => {
    const { gears, mounted } = await choose();
    await reload(mounted, [gears], () => {
      mounted.authority.setSwitches({
        enabled: true,
        disabled: new Set(['gears/face', 'gears/other']),
      });
    });
    expect(screen.queryByRole('tab', { name: 'Gear face' })).toBeNull();
    expect(screen.getByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
    expect(document.querySelector('[aria-busy="true"]')).toBeNull();
  });
});

describe('nothing flickers while a contributor is updated', () => {
  it("draws the same tabs and cards, with the same words, in every frame from the update's start to the new build", async () => {
    const gears = everywhere();
    const { authority } = await mount('detail', [gears, bolts], { overview: true });
    await screen.findByText('Wheel');
    await screen.findByRole('button', { name: 'Expand gears shows, from gears' });
    await open('gears shows', 'gears');
    await waitFor(() => {
      expect(bodyOf('gears shows')?.textContent).not.toBe('');
      expect(document.querySelector('[aria-busy="true"]')).toBeNull();
    });
    await act(async () => new Promise((resolve) => setTimeout(resolve, 50)));
    const stop = watched();
    await act(async () => {
      authority.setUpdating('gears', true);
      await authority.replaceSources([bolts, owner]);
    });
    await act(async () => {
      await authority.replaceSources([{ ...gears, generation: 'gears-next' }, bolts, owner]);
      authority.setUpdating('gears', false);
    });
    await waitFor(() => {
      expect(document.querySelector('[data-still]')).toBeNull();
    });
    expect(stop()).toHaveLength(1);
  });

  it("keeps an open panel's picture until the new view has drawn, also while the panel has yet to hear that it is near the screen", async () => {
    // As a browser answers: in a turn of its own, after the panel's box is in the page.
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        readonly unobserve = vi.fn();
        readonly disconnect = vi.fn();
        constructor(
          private readonly tell: (
            entries: ReadonlyArray<{ readonly isIntersecting: boolean }>,
          ) => void,
        ) {}
        observe() {
          setTimeout(() => {
            this.tell([{ isIntersecting: true }]);
          }, 20);
        }
      },
    );
    const gears = everywhere();
    const { authority } = await mount('detail', [gears, bolts], { overview: true });
    await screen.findByText('Wheel');
    await screen.findByRole('button', { name: 'Expand gears shows, from gears' });
    await open('gears shows', 'gears');
    await waitFor(() => {
      expect(bodyOf('gears shows')?.textContent).not.toBe('');
      expect(document.querySelector('[aria-busy="true"]')).toBeNull();
    });
    await act(async () => new Promise((resolve) => setTimeout(resolve, 50)));
    const stop = watched();
    await act(async () => {
      authority.setUpdating('gears', true);
      await authority.replaceSources([bolts, owner]);
    });
    await act(async () => {
      await authority.replaceSources([{ ...gears, generation: 'gears-next' }, bolts, owner]);
      authority.setUpdating('gears', false);
    });
    await waitFor(() => {
      expect(document.querySelector('[data-still]')).toBeNull();
    });
    expect(stop()).toHaveLength(1);
    vi.unstubAllGlobals();
  });

  it('pictures nothing of a plugin that crashed: its places are not drawn as though it ran', async () => {
    const gears = everywhere();
    const { authority } = await mount('detail', [gears, bolts], { overview: true });
    await screen.findByText('Wheel');
    await screen.findByRole('button', { name: 'Expand gears shows, from gears' });
    await act(async () => new Promise((resolve) => setTimeout(resolve, 50)));
    // As the window hears it: the build is taken away, and then that the host starts it again.
    await act(async () => {
      await authority.replaceSources([bolts, owner]);
      authority.setUpdating('gears', 'restarting');
    });
    await waitFor(() => {
      expect(document.querySelector('[data-still]')).toBeNull();
    });
  });

  it('takes the picture away where the plugin is turned off while it is updated', async () => {
    const gears = everywhere();
    const { authority } = await mount('detail', [gears, bolts], { overview: true });
    await screen.findByText('Wheel');
    await screen.findByRole('button', { name: 'Expand gears shows, from gears' });
    await act(async () => new Promise((resolve) => setTimeout(resolve, 50)));
    await act(async () => {
      authority.setUpdating('gears', true);
      await authority.replaceSources([bolts, owner]);
    });
    expect(document.querySelector('[data-still]')).not.toBeNull();
    await act(async () => {
      authority.setNotRunning([
        { id: 'gears', name: 'gears', sentence: 'Turned off.', state: 'off' },
      ]);
      authority.setUpdating('gears', false);
    });
    await waitFor(() => {
      expect(document.querySelector('[data-still]')).toBeNull();
    });
    expect(tabNames()).not.toContain('Gear face');
    expect(
      screen.queryByText('Wheel', { selector: '[data-ov-part="section-card"] *' })?.textContent,
    ).toBe('Wheel');
  });
});

describe("facts of a type at the host's points", () => {
  it('shows a tab while the host reads the value it tests, tells it that value, and takes it away when the host reads another', async () => {
    holdFacts('first', { phase: 'Running', turns: 3 });
    await mountWithFacts('detail');
    await userEvent.click(await screen.findByRole('tab', { name: 'Gauge face' }));
    const face = await screen.findByText(/^Face /);
    expect(JSON.parse(face.textContent.slice(5))).toEqual({ name: 'Held first', phase: 'Running' });
    expect(host.asks.at(-1)![5]).toEqual(['phase', 'turns']);
    holdFacts('first', { phase: 'Failed' });
    changed();
    await waitFor(() => {
      expect(screen.queryByRole('tab', { name: 'Gauge face' })).toBeNull();
    });
  });

  it('draws nothing of an offer whose fact the object does not have, or has as another kind, and does not hold the rest of the page', async () => {
    holdFacts('first', { phase: 7 });
    await mountWithFacts('detail');
    await screen.findByRole('tab', { name: 'Bolt face' });
    expect(tabNames()).toEqual(['Overview', 'Bolt face']);
    await openHeader();
    expect(menuNames()).toEqual(['Describe bolt', 'Describe turns']);
    holdFacts('first', { phase: 'Running' });
    changed();
    await userEvent.keyboard('{Escape}');
    expect(await screen.findByRole('tab', { name: 'Gauge face' })).toBeTruthy();
  });

  it.each([
    [
      'a field and a type more than the set asks',
      publisher({
        protocol: WHEEL_FACTS.protocol,
        types: [...ITEMS, { provider: 'acme', type: 'hubs' }],
        fields: { ...WHEEL_FACTS.fields, spokes: 'number' },
      }),
    ],
    [
      'every type of the provider',
      publisher({ ...WHEEL_FACTS, types: [{ provider: 'acme', type: '*' }] }),
    ],
  ])('keeps an offer where the owner publishes %s', async (_name, published) => {
    holdFacts('first', { phase: 'Running', turns: 3 });
    await mountWithFacts('detail', published);
    expect(await screen.findByRole('tab', { name: 'Gauge face' })).toBeTruthy();
  });

  /** The plugin is updated: it is away while the host reads the object again, for what the others ask, and comes back with the host's answer on its way. */
  async function updated(
    back: ExtensionSource,
    tab: string,
    beforeAnswer: () => void | Promise<void> = () => undefined,
  ) {
    holdFacts('first', { phase: 'Running', turns: 3 });
    const { authority } = await mount('detail', [back, bolts], { owned: publisher(WHEEL_FACTS) });
    await userEvent.click(await screen.findByRole('tab', { name: tab }));
    await screen.findByText(/^Face /);
    await act(async () => {
      authority.setUpdating(back.id, true);
      await authority.replaceSources([bolts, publisher(WHEEL_FACTS)]);
    });
    const asked = host.asks.length;
    changed();
    await waitFor(() => {
      expect(host.asks.length).toBeGreaterThan(asked);
    });
    await act(async () => undefined);
    let answer!: () => void;
    host.gate = new Promise<void>((resolve) => {
      answer = resolve;
    });
    await act(async () => {
      await authority.replaceSources([
        { ...back, generation: `${back.id}-next` },
        bolts,
        publisher(WHEEL_FACTS),
      ]);
      authority.setUpdating(back.id, false);
    });
    await beforeAnswer();
    host.gate = undefined;
    await act(async () => {
      answer();
    });
    return authority;
  }

  it.each([
    ['the only plugin that offers anything at the page', [bolts]],
    ['one of two plugins that do', [bolts, tags]],
  ])(
    'keeps the chosen tab of %s chosen through its update, while the host has yet to answer',
    async (_name, contributors) => {
      const beside = contributors.filter((source) => source !== bolts);
      const { authority } = await mount('detail', contributors);
      await userEvent.click(await screen.findByRole('tab', { name: 'Bolt face' }));
      await screen.findByText(/^Face /);
      await act(async () => {
        authority.setUpdating('bolts', true);
        await authority.replaceSources([...beside, owner]);
      });
      expect(screen.getByRole('tab', { name: 'Bolt face', selected: true })).toBeTruthy();
      let answer!: () => void;
      host.gate = new Promise<void>((resolve) => {
        answer = resolve;
      });
      await act(async () => {
        await authority.replaceSources([{ ...bolts, generation: 'bolts-next' }, ...beside, owner]);
        authority.setUpdating('bolts', false);
      });
      expect(screen.getByRole('tab', { name: 'Bolt face', selected: true })).toBeTruthy();
      host.gate = undefined;
      await act(async () => {
        answer();
      });
      expect(await screen.findByText(/^Face /)).toBeTruthy();
      expect(screen.getByRole('tab', { name: 'Bolt face', selected: true })).toBeTruthy();
    },
  );

  it.each([
    ['a fact', gauges, 'Gauge face'],
    ['a label', cogs, 'Cog face'],
  ])(
    'keeps the chosen tab of an updated plugin chosen until the host has answered of %s that it asks',
    async (_name, back, tab) => {
      await updated(back, tab, () => {
        expect(screen.getByRole('tab', { name: tab, selected: true })).toBeTruthy();
      });
      expect(await screen.findByText(/^Face /)).toBeTruthy();
      expect(screen.getByRole('tab', { name: tab, selected: true })).toBeTruthy();
    },
  );

  it('says at the chosen tab that its fact could not be read, keeps it chosen, and reads it again at Retry', async () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    await updated(gauges, 'Gauge face', () => {
      host.failing = true;
    });
    expect(await screen.findByText('Could not be read')).toBeTruthy();
    expect(screen.getByRole('tab', { name: 'Gauge face', selected: true })).toBeTruthy();
    // The read a person asks for is under way until it answers: the same notice stands, with a busy Retry.
    const retry = () => screen.getByRole('button', { name: 'Retry' });
    const idle = async () => {
      await act(
        async () =>
          new Promise<void>((done) => {
            setTimeout(done, 20);
          }),
      );
      expect(retry().hasAttribute('aria-busy')).toBe(false);
    };

    fireEvent.click(retry());
    await idle();
    // A read that a newer one has overtaken is over too: its answer is ignored, and may never come.
    host.gate = new Promise<void>(() => undefined);
    fireEvent.click(retry());
    await waitFor(() => {
      expect(retry().getAttribute('aria-busy')).toBe('true');
    });
    host.gate = undefined;
    act(() => {
      changed();
    });
    await idle();
    // A read that answers that it holds nothing new is over too, and so is a Retry that had nothing to ask.
    host.failing = false;
    const held = host.held.get('key-first');
    host.held.delete('key-first');
    fireEvent.click(retry());
    await idle();
    host.held.set('key-first', held);
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText(/^Face /)).toBeTruthy();
    expect(screen.queryByText('Could not be read')).toBeNull();
    expect(screen.getByRole('tab', { name: 'Gauge face', selected: true })).toBeTruthy();
    logged.mockRestore();
  });

  it('says that a row is read where its menu opens before the host has answered of a fact', async () => {
    for (const row of ROWS) {
      holdFacts(row.name, { phase: 'Running', turns: 2 });
    }

    const { authority } = await mount('list', [bolts], { owned: publisher(WHEEL_FACTS) });
    await waitFor(() => {
      expect(host.asks.length).toBeGreaterThan(0);
    });
    await act(async () => undefined);
    let answer!: () => void;
    host.gate = new Promise<void>((resolve) => {
      answer = resolve;
    });
    await act(async () => {
      await authority.replaceSources([gauges, bolts, publisher(WHEEL_FACTS)]);
    });
    openRow('row-1');
    await waitFor(() => {
      expect(menuNames()).toContain('Reading\u2026');
    });
    host.gate = undefined;
    await act(async () => {
      answer();
    });
    await waitFor(() => {
      expect(menuNames()).toContain('Describe turns');
    });
  });

  it('says that a row could not be read where the read of a fact it was read without fails', async () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { authority } = await mount('list', [bolts], { owned: publisher(WHEEL_FACTS) });
    await waitFor(() => {
      expect(host.asks.length).toBeGreaterThan(0);
    });
    await act(async () => undefined);
    let answer!: () => void;
    host.gate = new Promise<void>((resolve) => {
      answer = resolve;
    });
    host.failing = true;
    await act(async () => {
      await authority.replaceSources([gauges, bolts, publisher(WHEEL_FACTS)]);
    });
    openRow('row-1');
    await waitFor(() => {
      expect(menuNames()).toContain('Reading\u2026');
    });
    host.gate = undefined;
    await act(async () => {
      answer();
    });
    await waitFor(() => {
      expect(menuNames()).toContain('Could not be read');
    });
    logged.mockRestore();
  });

  it('tells the author of a plugin in development where its set says what the catalog does not', async () => {
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    holdFacts('first', { phase: 'Running' });
    await mountWithFacts('detail', { ...publisher(WHEEL_FACTS), dev: true });
    await waitFor(() => {
      expect(warned).toHaveBeenCalledWith(
        '[extensions] owner: owner/wheel-facts@1: no type of the set declares the fact turns as a number.',
      );
    });
    warned.mockRestore();
  });

  it.each([
    [
      'publishes nothing',
      publisher(),
      'waiting',
      'gauges › Gauge face is waiting for Owner to publish wheel-facts@1.',
    ],
    [
      'publishes later majors',
      publisher(
        { ...WHEEL_FACTS, protocol: 'owner/wheel-facts@10' },
        { ...WHEEL_FACTS, protocol: 'owner/wheel-facts@2' },
      ),
      'refused',
      'gauges › Gauge face was built for owner/wheel-facts@1; Owner now publishes owner/wheel-facts@2 and owner/wheel-facts@10.',
    ],
    [
      'publishes a set without a field that is asked',
      publisher({ ...WHEEL_FACTS, fields: { phase: 'string' } }),
      'refused',
      'gauges › Gauge face asks for the number fact turns that owner/wheel-facts@1 of Owner does not have. Update Owner, or rebuild gauges against its current contract.',
    ],
    [
      'publishes a set of other types',
      publisher({ ...WHEEL_FACTS, types: [{ provider: 'acme', type: 'hubs' }] }),
      'refused',
      'gauges › Gauge face asks for a type that owner/wheel-facts@1 of Owner does not have. Update Owner, or rebuild gauges against its current contract.',
    ],
    [
      'publishes a field as another kind',
      publisher({ ...WHEEL_FACTS, fields: { phase: 'string', turns: 'string' } }),
      'refused',
      'gauges › Gauge face asks for the number fact turns that owner/wheel-facts@1 of Owner does not have. Update Owner, or rebuild gauges against its current contract.',
    ],
  ])(
    'leaves out every offer of a set where the owner %s, and says why',
    async (_name, published, state, sentence) => {
      holdFacts('first', { phase: 'Running', turns: 3 });
      const { authority } = await mountWithFacts('detail', published);
      await screen.findByRole('tab', { name: 'Bolt face' });
      await openHeader();
      expect(menuNames()).toEqual(['Describe bolt']);
      expect(tabNames()).not.toContain('Gauge face');
      const entries = [
        ...authority.catalogue().points.flatMap((point) => point.entries),
        ...authority.catalogue().waiting,
      ];
      expect(entries.find((entry) => entry.offer === 'gauges/face')).toMatchObject({
        state,
        sentence,
      });
    },
  );

  it("has the item of a set in the menu of a row, told the row's own facts", async () => {
    for (const row of ROWS) {
      holdFacts(row.name, { phase: 'Running', turns: 2 });
    }

    await mountWithFacts('list');
    await waitFor(() => {
      expect(host.asks.some((ask) => (ask[5] as string[]).includes('turns'))).toBe(true);
    });
    openRow('row-1');
    await waitFor(() => {
      expect(menuNames()).toContain('Describe turns');
    });
  });
});
