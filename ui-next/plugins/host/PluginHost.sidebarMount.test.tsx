import { MenuHost } from '@omniviewdev/kit';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import {
  act,
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { use, useContext, useMemo, useState, useSyncExternalStore } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  STATE_VERSION,
  type ExtensionViewRoute,
  type PersistedTab,
  type Route,
  type TabRoute,
  type TabsStore,
} from '../../shell/core/tabs';
import { installPopover, teardown } from '../../shell/notices/testing';
import { loadExtensionBody } from './extensions/extensionRoleLoader';
import { installDialog } from '../../shell/palette/testing';
import { openSession, SESSION_VERSION, type LoadedSession } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import type {
  ContributionV1,
  CustomPageV1,
  DetailPageV1,
  SidebarContextV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../testing';
import {
  ExtensionAuthority,
  type ExtensionBinding,
  type ExtensionSource,
} from './extensions/extensionAuthority';
import { ExtensionAuthorityContext } from './extensions/extensionAuthorityContext';
import { ExtensionMenuNavigationContext } from './extensions/extensionMenuNavigation';
import type { ShellOrigin } from './panel/resourceShells';
import { ServesGate } from './extensions/ServesGate';
import { connectionComing, useSidebarMount } from './pages/sidebarMount';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
// The list of all tabs is a lazy chunk of the strip's: its load is not counted against a wait below.
import '../../shell/tabs/AllTabs';
import { TabCard } from '../../shell/tabs/TabCard';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE, parseRoute } from './pages/route';
import type { WindowService } from './window/windows';
import { lentLoaded } from '../../../packages/omniviewdev-runtime/src/viewdata/lentReader';
import { failedState } from '../../../packages/omniviewdev-runtime/src/viewdata/state';

// Only the native role read is replaced. Admission, System.register linking, host page rendering and tab history are real.
const readRole = vi.hoisted(() => vi.fn());
vi.mock('@omniviewdev/runtime/api', async (load) => {
  const api = await load<typeof RuntimeApi>();
  return { ...api, PluginManager: { ...api.PluginManager, ReadExtensionAsset: readRole } };
});
// The real followers read the catalog of a connection: what it says, that it cannot be read, and that the connection is closed are the test's to choose.
const catalog = vi.hoisted(() => ({
  types: [] as string[],
  unread: [] as string[],
  fails: false,
  held: undefined as Promise<void> | undefined,
  closed: false,
  revision: 1,
  reads: 0,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/client', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  Catalog: async () => {
    catalog.reads++;
    await catalog.held;
    if (catalog.fails) {
      throw new Error('the catalog is out of reach');
    }

    return {
      provider: 'acme',
      revision: String(catalog.revision),
      coverage: { kind: 'complete' },
      types: catalog.types.map((type) => ({ type })),
      unread: catalog.unread,
    };
  },
}));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness',
  () => ({
    useConnectionReadiness: () => ({ phase: catalog.closed ? 'disconnected' : 'connected' }),
  }),
);
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionGeneration', () => ({
  useConnectionGeneration: () => 1,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionQueryGuard', () => ({
  useConnectionQueryGuard: () => (_key: unknown, _signal: unknown, read: () => unknown) => read(),
}));
const moduleText = `System.register(['react/jsx-runtime'],function(ex){var jsx;return {setters:[function(m){jsx=m.jsx;}],execute:function(){
  ex('manager',function Manager(props){return jsx('p',{children:'Manager Body '+JSON.stringify(props)});});
  ex('audit',function Audit(){return jsx('p',{children:'Audit Body'});});
}};});`;
// The module of the contributor with a conditional entry: exactly the names its manifest declares.
const capableModule = `System.register(['react/jsx-runtime'],function(ex){var jsx;return {setters:[function(m){jsx=m.jsx;}],execute:function(){
  ex('manager',function Manager(props){return jsx('p',{children:'Manager Body '+JSON.stringify(props)});});
  ex('capable',function Capable(props){return jsx('p',{children:'Capable Body '+JSON.stringify(props)});});
}};});`;
const owner = 'inventory';
const peer = 'peer-tools';
const point = 'sidebar-pages';
const target = `${owner}/${point}`;
const protocol = { protocol: 'inventory/sidebar-view@1', kind: 'view', fields: {} };
const menuPoint = {
  id: 'actions',
  label: 'Resource actions',
  protocol: 'inventory/actions@1',
  kind: 'menu',
  placement: 'context-menu',
  fields: {},
  contract: { package: '@unit/points', version: '1.0.0', export: 'actions' },
};
const pointRow = {
  ...protocol,
  id: point,
  placement: 'sidebar',
  label: 'Extensions',
  contract: { package: '@unit/points', version: '1.0.0', export: 'sidebarPages' },
};
type Offer = { readonly id: string; readonly label: string };
const offers: readonly Offer[] = [
  { id: 'manager', label: 'Tool Manager' },
  { id: 'audit', label: 'Audit' },
];
const ownerSource: ExtensionSource = {
  id: owner,
  generation: 'owner-generation',
  ordinaryReady: true,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: owner,
    points: [pointRow],
    offers: [],
    bindings: [],
  }),
};
function peerWith(roles: readonly Offer[]): ExtensionSource {
  return {
    id: peer,
    generation: 'peer-generation',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: peer,
      points: [],
      offers: roles.map((o) => ({ ...protocol, ...o, requests: [] })),
      bindings: roles.map((o) => ({ offer: o.id, target })),
    }),
  };
}

const peerSource = peerWith(offers);
// A sidebar point that publishes a list of the connection's capabilities: the one entry that tests it is listed only where the owner's list includes its value.
const capable = {
  protocol: 'inventory/capable-view@1',
  kind: 'view',
  fields: { capabilities: 'list' },
  optional: ['capabilities'],
};
const capableOwner: ExtensionSource = {
  ...ownerSource,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: owner,
    points: [{ ...pointRow, ...capable }],
    offers: [],
    bindings: [],
  }),
};
const capablePeer: ExtensionSource = {
  ...peerSource,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: peer,
    points: [],
    offers: [
      { ...capable, id: 'manager', label: 'Tool Manager', requests: [] },
      { ...capable, id: 'capable', label: 'Capable tool', requests: ['capabilities'] },
    ],
    bindings: [
      { offer: 'manager', target },
      { offer: 'capable', target, when: [{ field: 'capabilities', includes: 'audit' }] },
    ],
  }),
};
// A contributor whose `manager` entry is listed only where the connection serves cogs, beside one whose entry tests a fact of the owner.
const servingPeer: ExtensionSource = {
  ...capablePeer,
  manifest: JSON.stringify({
    ...(JSON.parse(capablePeer.manifest) as Record<string, unknown>),
    bindings: [
      { offer: 'manager', target, when: [{ serves: [{ provider: 'acme', type: 'acme:cogs/*' }] }] },
      { offer: 'capable', target, when: [{ field: 'capabilities', includes: 'audit' }] },
    ],
  }),
};
const view = (id = 'manager', connection: string | null = 'west'): ExtensionViewRoute => ({
  kind: 'extension-view',
  plugin: owner,
  point,
  offer: `${peer}/${id}`,
  ...(connection === null ? {} : { connection }),
});
const list: Route = { plugin: owner, contribution: 'deployments', params: { connection: 'west' } };
const detail: Route = {
  plugin: owner,
  contribution: 'deployment',
  params: { connection: 'west', name: 'gateway-sample' },
};
const standalone: Route = {
  plugin: peer,
  contribution: 'manager',
  params: { connection: 'foreign' },
};
const managerBody = 'Manager Body {"input":{},"graph":{}}';
const custom = (title: string, scope: 'plugin' | 'connection' = 'connection'): CustomPageV1 => ({
  kind: 'custom',
  title,
  scope,
  icon: 'box',
  Body: () => <p>{title} standalone</p>,
});
const deployment: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/deployments',
  definition: {
    kind: 'Deployment',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    list: { page: 'deployments', label: 'Deployments' },
    tabs: [
      { id: 'overview', label: 'Overview' },
      { id: 'notes', label: 'Notes' },
    ],
  },
  usePage: () => ({
    scope: [{ role: 'connection', label: 'Connection', icon: 'server', text: 'West cluster' }],
    source: {
      state: { kind: 'ready' },
      refreshing: false,
      refresh: async () => undefined,
      view: {
        tabs: {
          overview: { kind: 'overview', sections: [] },
          notes: { kind: 'custom', content: 'Owner notes' },
        },
      },
    },
  }),
};
const nodes = [
  {
    id: 'workloads',
    label: 'Workloads',
    icon: 'layers',
    expanded: true,
    children: [{ id: 'deployments', label: 'Deployments', icon: 'box' }],
  },
] as const;
const contribution = acme({
  plugin: { name: 'Inventory' },
  home: 'deployments',
  pages: { deployments: acme().pages.widgets, deployment, manager: custom('Owner manager') },
  sidebar: {
    label: 'Inventory navigation',
    title: 'Resources',
    outlet: point,
    nodes,
    useNodes: () => nodes,
  },
});
const peerEntry: PluginEntry = {
  id: peer,
  name: 'Peer Tools',
  phase: 'ready',
  contribution: acme({
    plugin: { name: 'Peer Tools' },
    home: 'manager',
    pages: { manager: custom('Independent manager') },
    sidebar: {
      label: 'Peer Tools navigation',
      title: 'Peer Tools',
      nodes: [{ id: 'manager', icon: 'box', label: 'Independent manager' }],
    },
  }),
};
const saved = (id: string, entries: TabRoute[]): PersistedTab => ({
  id,
  route: entries.at(-1)!,
  pinned: false,
  preview: false,
  history: { entries, index: entries.length - 1 },
});
const navigation = (name: 'Back' | 'Forward') =>
  within(screen.getByRole('group', { name: 'Navigation' })).getByRole('button', { name });
const item = (name: string) => screen.getByRole('treeitem', { name });
/** The header of a contributor's tree, which starts closed. */
const head = (name: string) => screen.getByRole('button', { name });
/** Opens a contributor's tree, as a person does, where it is closed. */
async function open(name: string): Promise<void> {
  const button = await screen.findByRole('button', { name });
  if (button.getAttribute('aria-expanded') !== 'true') {
    fireEvent.click(button);
  }
}

const shells: readonly never[] = [];
const noShells = { getSnapshot: () => shells, subscribe: () => () => undefined };

beforeAll(async () => {
  installDialog();
  installPopover();
  await import('./extensions/ServesFollowers');
});
afterAll(() => {
  teardown();
});
beforeEach(() => {
  Object.assign(catalog, {
    types: ['acme:cogs/Cog'],
    unread: [],
    fails: false,
    held: undefined,
    closed: false,
    revision: 1,
    reads: 0,
  });
  readRole
    .mockReset()
    .mockReturnValue(Object.assign(Promise.resolve(moduleText), { cancel: async () => undefined }));
});
afterEach(cleanup);

type Options = {
  owner?: ContributionV1;
  documents?: readonly PersistedTab[];
  active?: string | null;
  link?: PluginHostProps['link'];
  roles?: readonly Offer[];
  routeLess?: boolean;
  noConnections?: boolean;
  windows?: WindowService;
  peerPending?: boolean;
  west?: 'CONNECTED' | 'DISCONNECTED' | 'PENDING' | 'FAILED';
  refused?: number;
  held?: true;
  menu?: 'sidebar' | 'detail-tab';
  capable?: boolean;
  contributor?: ExtensionSource;
  others?: readonly ExtensionSource[];
  owned?: ExtensionSource;
  item?: true;
  mark?: ExtensionSource['mark'];
  why?: string;
  login?: true;
};
async function workspace(options: Options = {}) {
  const authority = new ExtensionAuthority();
  const roles = options.roles ?? offers;
  const contributor = { ...peerWith(roles), ...(options.mark ? { mark: options.mark } : {}) };
  const menuTarget = `${owner}/${menuPoint.id}`;
  if (options.menu) {
    const menu = {
      id: 'open-admin',
      label: 'Open administration',
      protocol: menuPoint.protocol,
      kind: 'menu',
      fields: {},
      requests: [],
      action: { kind: 'openView', point: target, offer: 'manager' },
    };
    const manifest = {
      schemaVersion: 2,
      id: peer,
      points: [],
      offers: [...roles.map((role) => ({ ...protocol, ...role, requests: [] })), menu],
      bindings: [
        ...roles.map((role) => ({ offer: role.id, target })),
        { offer: menu.id, target: menuTarget },
      ],
    };
    await authority.replaceSources([
      {
        ...ownerSource,
        manifest: JSON.stringify({
          schemaVersion: 2,
          id: owner,
          points: [{ ...pointRow, placement: options.menu }, menuPoint],
          offers: [],
          bindings: [],
        }),
      },
      { ...contributor, manifest: JSON.stringify(manifest) },
    ]);
  } else if (options.item) {
    // An item of the status bar that opens the contributor's `manager` view, which is bound to the owner's sidebar point.
    const item = {
      id: 'show-manager',
      label: 'Show manager',
      protocol: 'host/status-item@1',
      kind: 'item',
      requests: [],
      action: { kind: 'openView', point: target, offer: 'manager' },
    };
    const manifest = {
      schemaVersion: 2,
      id: peer,
      points: [],
      offers: [...roles.map((role) => ({ ...protocol, ...role, requests: [] })), item],
      bindings: [
        ...roles.map((role) => ({ offer: role.id, target })),
        { offer: item.id, target: 'host/status-bar' },
      ],
    };
    await authority.replaceSources([
      ownerSource,
      { ...contributor, manifest: JSON.stringify(manifest) },
    ]);
  } else if (options.capable) {
    readRole.mockReturnValue(
      Object.assign(Promise.resolve(capableModule), { cancel: async () => undefined }),
    );
    await authority.replaceSources([capableOwner, options.contributor ?? capablePeer]);
  } else {
    await authority.replaceSources([
      options.owned ?? ownerSource,
      ...(options.peerPending ? [] : [contributor]),
      ...(options.others ?? []),
    ]);
  }

  const entry: PluginEntry = {
    id: owner,
    name: 'Inventory',
    generation: ownerSource.generation,
    phase: 'ready',
    contribution: options.owner ?? contribution,
  };
  const peers = options.routeLess ? [] : [peerEntry];
  const plugins = pluginSource([entry, ...peers]);
  const setOwner = (next: PluginEntry | undefined) => {
    act(() => {
      plugins.set(next ? [next, ...peers] : peers);
    });
  };

  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: STATE_VERSION,
      active: options.active === undefined ? 'T' : options.active,
      tabs: options.documents ?? [
        saved('T', [list, detail]),
        saved('peer', [standalone]),
        saved('matching', [view()]),
      ],
    },
  });
  const session = openSession(memoryStorage(text).storage, text);
  let tabs!: TabsStore;
  const capture: LoadedSession = {
    ...session,
    attach: (parts) => {
      tabs = parts.tabs as TabsStore;
      return session.attach(parts);
    },
  };
  const connected = (id: string, name: string) => ({
    connection: { id, name },
    readiness: 'CONNECTED',
  });
  const start = vi.fn(async () => ({ status: 'CONNECTED' }));
  const props: PluginHostProps = {
    plugins,
    session: capture,
    inventory: 'ready',
    link: options.link ?? NO_ROUTE,
    windows: options.windows,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: noShells },
    connections: {
      ...unusedVerbs,
      states: async () => ({
        [owner]: options.noConnections
          ? []
          : [
              {
                ...connected('west', 'West cluster'),
                readiness: options.west ?? 'CONNECTED',
                ...(options.held ? { held: true } : {}),
                ...(options.refused === undefined
                  ? {}
                  : {
                      readinessError: {
                        status: options.refused,
                        code:
                          options.refused === 401
                            ? 'UNAUTHORIZED'
                            : options.refused === 409
                              ? 'CONFLICT'
                              : 'UNAVAILABLE',
                        ...(options.why === undefined ? {} : { detail: options.why }),
                      },
                    }),
                ...(options.login ? { pending: 'login' } : {}),
              },
              connected('east', 'East cluster'),
            ],
        [peer]: [connected('foreign', 'Other account')],
      }),
      start,
      onSync: () => () => undefined,
      onStatus: () => () => undefined,
    },
  };
  const client = new QueryClient();
  // As the window's screen has them: what placements ask of connections is read beside the pages.
  const host = (link: PluginHostProps['link']) => (
    <QueryClientProvider client={client}>
      <ServesGate authority={authority} />
      <ExtensionAuthorityContext.Provider value={authority}>
        <PluginHost {...props} link={link} />
      </ExtensionAuthorityContext.Provider>
    </QueryClientProvider>
  );
  const page = render(host(props.link), { wrapper: MenuHost });
  await act(async () => Promise.resolve());
  const expand = async () => {
    await open(peer);
    return screen.findByRole('treeitem', { name: 'Tool Manager' });
  };

  /** The connection serves something else: the catalog is read again. */
  const serves = async (types: string[]) => {
    catalog.types = types;
    catalog.revision++;
    await act(async () => client.invalidateQueries());
  };

  return {
    authority,
    tabs,
    start,
    expand,
    page,
    entry,
    setOwner,
    serves,
    hash: (hash: string) => {
      page.rerender(host(parseRoute(hash)));
    },
  };
}

describe('the owner-hosted sidebar location', () => {
  it.each([true, false])(
    'opens only the terminal’s ordinary resource locator; matching incarnation: %s',
    async (matching) => {
      let origin: ShellOrigin;
      function TerminalAction() {
        const menu = useContext(ExtensionMenuNavigationContext);
        const authority = useContext(ExtensionAuthorityContext);
        return (
          <button
            onClick={() => {
              const binding = authority?.point(`${owner}/actions`)[0];
              if (binding) {
                menu?.openDetail(binding, origin, () => true);
              }
            }}
          >
            Open resource tab
          </button>
        );
      }

      const shell: CustomPageV1 = { ...custom('Console'), Body: TerminalAction };
      const object: DetailPageV1 = {
        ...deployment,
        usePage: () => ({
          source: {
            state: { kind: 'ready' },
            refreshing: false,
            refresh: async () => undefined,
            view: {
              extensionScopeKey: matching ? 'original-uid' : 'replacement-uid',
              tabOutlet: { point, context: {} },
              tabs: { overview: { kind: 'overview', sections: [] } },
            },
          },
        }),
      };
      const start: Route = {
        plugin: owner,
        contribution: 'console',
        params: { connection: 'west' },
      };
      const { tabs, entry } = await workspace({
        menu: 'detail-tab',
        routeLess: true,
        owner: {
          ...contribution,
          pages: { ...contribution.pages, console: shell, deployment: object },
        },
        documents: [saved('T', [start])],
      });
      origin = {
        entry,
        connection: 'west',
        extensionScopeKey: 'original-uid',
        route: {
          page: 'deployment',
          params: { name: 'gateway-sample', containerID: 'private-container' },
        },
        current: () => true,
        verify: async () => true,
        onRetire: () => () => undefined,
      };
      fireEvent.click(await screen.findByRole('button', { name: 'Open resource tab' }));
      await screen.findByRole('tab', { name: 'Tool Manager' });
      expect(tabs.getSnapshot().tabs.T?.history.entries).toEqual([start, detail]);
      if (matching) {
        await screen.findByText(managerBody);
      } else {
        expect(readRole).not.toHaveBeenCalled();
      }

      fireEvent.click(navigation('Back'));
      await screen.findByRole('button', { name: 'Open resource tab' });
      fireEvent.click(navigation('Forward'));
      expect(await screen.findByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
    },
  );

  it('applies the terminal’s choice to the showing of the page it opened: Back before the page is ready and Forward after it select no tab', async () => {
    let origin: ShellOrigin;
    let loaded = false;
    const waiting = new Set<() => void>();
    const subscribe = (fn: () => void) => {
      waiting.add(fn);
      return () => {
        waiting.delete(fn);
      };
    };

    function TerminalAction() {
      const menu = useContext(ExtensionMenuNavigationContext);
      const authority = useContext(ExtensionAuthorityContext);
      return (
        <button
          onClick={() => {
            const binding = authority?.point(`${owner}/actions`)[0];
            if (binding) {
              menu?.openDetail(binding, origin, () => true);
            }
          }}
        >
          Open resource tab
        </button>
      );
    }

    function useObject() {
      const here = useSyncExternalStore(subscribe, () => loaded);
      return {
        source: here
          ? {
              state: { kind: 'ready' as const },
              refreshing: false,
              refresh: async () => undefined,
              view: {
                extensionScopeKey: 'original-uid',
                tabOutlet: { point, context: {} },
                tabs: { overview: { kind: 'overview' as const, sections: [] } },
              },
            }
          : {
              state: { kind: 'loading' as const },
              view: undefined,
              refreshing: false,
              refresh: async () => undefined,
            },
      };
    }

    const shell: CustomPageV1 = { ...custom('Console'), Body: TerminalAction };
    const object: DetailPageV1 = { ...deployment, usePage: useObject };
    const start: Route = { plugin: owner, contribution: 'console', params: { connection: 'west' } };
    const { tabs, entry } = await workspace({
      menu: 'detail-tab',
      routeLess: true,
      owner: {
        ...contribution,
        pages: { ...contribution.pages, console: shell, deployment: object },
      },
      documents: [saved('T', [start])],
    });
    origin = {
      entry,
      connection: 'west',
      extensionScopeKey: 'original-uid',
      route: { page: 'deployment', params: { name: 'gateway-sample' } },
      current: () => true,
      verify: async () => true,
      onRetire: () => () => undefined,
    };
    fireEvent.click(await screen.findByRole('button', { name: 'Open resource tab' }));
    await waitFor(() => {
      expect(tabs.getSnapshot().tabs.T?.history.entries).toEqual([start, detail]);
    });
    fireEvent.click(navigation('Back'));
    await screen.findByRole('button', { name: 'Open resource tab' });
    act(() => {
      loaded = true;
      for (const fn of waiting) {
        fn();
      }
    });
    fireEvent.click(navigation('Forward'));
    expect(await screen.findByRole('tab', { name: 'Tool Manager', selected: false })).toBeVisible();
    expect(readRole).not.toHaveBeenCalled();
  });

  it.each([true, false])(
    'selects the tab of the page already on screen from the terminal only for the incarnation of the resource the session was opened for; matching incarnation: %s',
    async (matching) => {
      let origin: ShellOrigin;
      function TerminalAction() {
        const menu = useContext(ExtensionMenuNavigationContext);
        const authority = useContext(ExtensionAuthorityContext);
        return (
          <button
            onClick={() => {
              const binding = authority?.point(`${owner}/actions`)[0];
              if (binding) {
                menu?.openDetail(binding, origin, () => true);
              }
            }}
          >
            Open resource tab
          </button>
        );
      }

      const shown: DetailPageV1 = {
        ...deployment,
        usePage: () => ({
          source: {
            state: { kind: 'ready' },
            refreshing: false,
            refresh: async () => undefined,
            view: {
              extensionScopeKey: 'live-uid',
              tabOutlet: { point, context: {} },
              tabs: {
                overview: { kind: 'custom', content: <TerminalAction /> },
                notes: { kind: 'custom', content: 'Owner notes' },
              },
            },
          },
        }),
      };
      const { tabs, entry } = await workspace({
        menu: 'detail-tab',
        routeLess: true,
        owner: { ...contribution, pages: { ...contribution.pages, deployment: shown } },
      });
      origin = {
        entry,
        connection: 'west',
        extensionScopeKey: matching ? 'live-uid' : 'old-uid',
        route: { page: 'deployment', params: { name: 'gateway-sample' } },
        current: () => true,
        verify: async () => true,
        onRetire: () => () => undefined,
      };
      const before = tabs.getSnapshot().tabs.T.history;
      fireEvent.click(await screen.findByRole('button', { name: 'Open resource tab' }));
      if (matching) {
        await screen.findByText(managerBody);
        expect(screen.getByRole('tab', { name: 'Tool Manager', selected: true })).toBeVisible();
      } else {
        expect(screen.getByRole('tab', { name: 'Tool Manager', selected: false })).toBeVisible();
        expect(readRole).not.toHaveBeenCalled();
      }

      expect(tabs.getSnapshot().tabs.T.history).toBe(before);
    },
  );

  it('pushes in the resource tab, Back restores its exact subtab/scroll, Forward remounts; neither sibling moves', async () => {
    const useNodes = vi.fn((_context: SidebarContextV1) => nodes);
    const { tabs, expand } = await workspace({
      owner: { ...contribution, sidebar: { ...contribution.sidebar, useNodes } },
    });
    const before = tabs.getSnapshot();
    const tree = screen.getByRole('tree', { name: 'Inventory navigation' });
    const rail = screen.getByRole('button', { name: 'Inventory' });
    expect(screen.getByRole('heading', { name: 'gateway-sample' })).toBeVisible();
    expect(item('Deployments')).toHaveAttribute('aria-selected', 'true');
    fireEvent.click(screen.getByRole('tab', { name: 'Notes' }));
    // jsdom lays nothing out: give every element room to scroll, so that a kept offset can be put back.
    const room = vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(1000);
    const client = vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(100);
    const region = document.querySelector<HTMLElement>('[data-ov-part="view-frame-body"]')!;
    region.scrollTop = 174;
    fireEvent.scroll(region);
    expect(tabs.getSnapshot().tabs.T.history.entries).toEqual([list, detail]);
    const leaf = await expand();
    const ownerContext = useNodes.mock.lastCall![0];
    expect(ownerContext).toMatchObject({
      route: { page: 'deployment', connection: 'west', params: { name: 'gateway-sample' } },
      open: ['workloads'],
    });
    expect(readRole).not.toHaveBeenCalled();
    fireEvent.click(leaf);
    const firstBody = await screen.findByText(managerBody);
    expect(firstBody).toBeVisible();
    expect(readRole).toHaveBeenCalledWith(peer, peerSource.generation, 'views');
    expect(tree).toBe(screen.getByRole('tree', { name: 'Inventory navigation' }));
    expect(useNodes.mock.lastCall![0]).toBe(ownerContext);
    expect(rail).toHaveAttribute('aria-current', 'true');
    expect(leaf).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('button', { name: 'Connection: West cluster' })).toBeVisible();
    expect(tabs.getSnapshot().tabs.T.face.path.map((c) => c.label)).toEqual([
      'Inventory',
      'West cluster',
      peer,
      'Tool Manager',
    ]);
    expect(tabs.getSnapshot()).toMatchObject({
      active: 'T',
      order: before.order,
      tabs: { T: { history: { index: 2, entries: [list, detail, view()] } } },
    });
    fireEvent.click(navigation('Back'));
    expect(screen.getByRole('heading', { name: 'gateway-sample' })).toBeVisible();
    expect(item('Deployments')).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tab', { name: 'Notes' })).toHaveAttribute('aria-selected', 'true');
    expect(document.querySelector<HTMLElement>('[data-ov-part="view-frame-body"]')!.scrollTop).toBe(
      174,
    );
    room.mockRestore();
    client.mockRestore();
    expect(tabs.getSnapshot().tabs.T.history.index).toBe(1);
    fireEvent.click(navigation('Forward'));
    expect(await screen.findByText(managerBody)).not.toBe(firstBody);
    expect(item('Tool Manager')).toHaveAttribute('aria-selected', 'true');
    expect(tabs.getSnapshot().active).toBe('T');
    expect(tabs.getSnapshot().tabs.peer.history).toBe(before.tabs.peer.history);
    expect(tabs.getSnapshot().tabs.matching.history).toBe(before.tabs.matching.history);
    fireEvent.click(item('Tool Manager'), { altKey: true });
    expect(tabs.getSnapshot().tabs.T.history.entries).toHaveLength(3);
    fireEvent.click(navigation('Back'));
    fireEvent.click(item('Audit'));
    expect(await screen.findByText('Audit Body')).toBeVisible();
    expect(tabs.getSnapshot().tabs.T.history.entries).toEqual([list, detail, view('audit')]);
    expect(tabs.canForward('T')).toBe(false);
  });

  it('is of the page on screen: from a peer document the rail leads back to the owner’s, and a view opens there; the peer page and matching mount are not smart-open destinations', async () => {
    const { tabs, expand } = await workspace();
    act(() => {
      tabs.activate('peer');
    });
    expect(screen.getByText('Independent manager standalone')).toBeVisible();
    expect(screen.queryByRole('navigation', { name: 'Inventory navigation' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Inventory' }));
    const leaf = await expand();
    act(() => {
      leaf.focus();
    });
    await userEvent.setup().keyboard('{Enter}');
    expect(await screen.findByText(managerBody)).toBeVisible();
    expect(tabs.getSnapshot()).toMatchObject({
      active: 'T',
      order: ['T', 'peer', 'matching'],
      tabs: {
        peer: { history: { entries: [standalone] } },
        T: { history: { entries: [list, detail, view()], index: 2 } },
      },
    });
  });

  it('maps explicit tab/window gestures once; background and refused windows do not consume the source', async () => {
    const { tabs, expand } = await workspace({ documents: [saved('T', [list, detail])] });
    const leaf = await expand();
    const before = tabs.getSnapshot().tabs.T;
    fireEvent.click(leaf, { shiftKey: true });
    expect(tabs.getSnapshot().order).toEqual(['T']);
    expect(await screen.findByText('A new window opens in the desktop app.')).toBeVisible();
    fireEvent.click(leaf, { ctrlKey: true });
    fireEvent(leaf, new MouseEvent('auxclick', { button: 1, bubbles: true, cancelable: true }));
    const background = tabs.getSnapshot();
    expect(background.order).toHaveLength(3);
    expect(background.active).toBe('T');
    for (const tab of Object.values(background.tabs).filter((tab) => tab.id !== 'T')) {
      expect(tab.history).toEqual({ entries: [view()], index: 0 });
    }

    expect(item('Deployments')).toHaveAttribute('aria-selected', 'true');
    expect(readRole).not.toHaveBeenCalled();
    fireEvent.click(leaf, { ctrlKey: true, shiftKey: true });
    expect(await screen.findByText(managerBody)).toBeVisible();
    expect(tabs.getSnapshot().order).toHaveLength(4);
    expect(tabs.getSnapshot().active).not.toBe('T');
    expect(tabs.getSnapshot().tabs.T.history).toBe(before.history);
  });

  it('sends only the locator to a new desktop window without claiming a sibling tab or starting its Body here', async () => {
    const open = vi.fn<WindowService['open']>(async () => 'other');
    const unused = async () => {
      throw new Error('Unexpected native operation');
    };

    const windows: WindowService = {
      name: async () => 'main',
      unsaved: async () => undefined,
      confirmDiscard: async () => false,
      list: async () => [{ name: 'main', kind: 'workspace' }],
      open,
      on: () => () => undefined,
      viewport: async () => undefined,
      close: unused,
      focus: unused,
      place: unused,
      beginDrag: unused,
      moveDrag: unused,
      endDrag: unused,
      cancelDrag: unused,
      respondDrop: unused,
      emit: unused,
    };
    const { tabs, expand } = await workspace({ windows });
    const before = tabs.getSnapshot();
    fireEvent.click(await expand(), { shiftKey: true });
    expect(open).toHaveBeenCalledTimes(1);
    const session = JSON.parse(open.mock.calls[0][0]) as {
      tabs: { active: string; tabs: unknown[] };
    };
    expect(session.tabs.tabs).toEqual([{ id: session.tabs.active, route: view() }]);
    expect(tabs.getSnapshot().active).toBe('T');
    expect(tabs.getSnapshot().order).toBe(before.order);
    expect(tabs.getSnapshot().tabs.T.history).toBe(before.tabs.T.history);
    expect(readRole).not.toHaveBeenCalled();
  });

  it('never commits a cancelled press, a stale tab confirmation, or a binding replaced by a source reload during confirmation', async () => {
    const { tabs, expand, authority } = await workspace();
    const leaf = await expand();
    act(() => {
      tabs.setUnsaved('T', true);
    });
    const before = tabs.getSnapshot().tabs.T.history;
    fireEvent.click(leaf);
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(tabs.getSnapshot().tabs.T.history).toBe(before);
    fireEvent.click(leaf);
    act(() => {
      tabs.activate('peer');
      tabs.activate('T');
    });
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(tabs.getSnapshot().tabs.T.history).toBe(before);
    fireEvent.click(await expand());
    act(() => {
      tabs.activate('peer');
    });
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(tabs.getSnapshot().active).toBe('peer');
    expect(tabs.getSnapshot().tabs.T.history).toBe(before);
    act(() => {
      tabs.activate('T');
    });
    fireEvent.click(await expand());
    await act(async () =>
      authority.replaceSources([ownerSource, { ...peerSource, generation: 'peer-reloaded' }]),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(tabs.getSnapshot().tabs.T.history).toBe(before);
    expect(readRole).not.toHaveBeenCalled();
    fireEvent.click(item('Tool Manager'));
    fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(await screen.findByText(managerBody)).toBeVisible();
  });

  it('retains the location on withdrawal: Back works, a withdrawn Forward target never executes, and a source that returns to the view on screen draws it again', async () => {
    const { tabs, expand, authority } = await workspace();
    const extra = peerWith([{ id: 'extra', label: 'Extra' }]);
    const extraPeer: ExtensionSource = {
      ...extra,
      id: 'peer-extra',
      manifest: JSON.stringify({
        ...(JSON.parse(extra.manifest) as Record<string, unknown>),
        id: 'peer-extra',
      }),
    };
    await act(async () => authority.replaceSources([ownerSource, peerSource, extraPeer]));
    const demand = vi.spyOn(authority, 'beginDemand');
    fireEvent.click(await expand());
    const body = await screen.findByText(managerBody);
    const started = demand.mock.calls.length;
    act(() => {
      authority.retireSource(extraPeer.id);
    });
    expect(screen.getByText(managerBody)).toBe(body);
    expect(item('Tool Manager')).toHaveAttribute('aria-selected', 'true');
    expect(demand).toHaveBeenCalledTimes(started);
    const history = tabs.getSnapshot().tabs.T.history;
    act(() => {
      authority.retireSource(peer);
    });
    expect(screen.queryByText(managerBody)).toBeNull();
    expect(screen.queryByRole('treeitem', { name: 'Tool Manager' })).toBeNull();
    expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(tabs.getSnapshot().tabs.T.history).toBe(history);
    fireEvent.click(navigation('Back'));
    readRole.mockClear();
    fireEvent.click(navigation('Forward'));
    expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(readRole).not.toHaveBeenCalled();
    fireEvent.click(navigation('Back'));
    await act(async () => authority.replaceSources([ownerSource, peerSource]));
    fireEvent.click(navigation('Forward'));
    expect(await screen.findByText(managerBody)).toBeVisible();
    act(() => {
      authority.retireSource(peer);
    });
    expect(screen.queryByText(managerBody)).toBeNull();
    await act(async () => authority.replaceSources([ownerSource, peerSource]));
    expect(await screen.findByText(managerBody)).toBeVisible();
    expect(tabs.getSnapshot().tabs.T.history.entries).toEqual([list, detail, view()]);
  });

  it('takes the owner\u2019s group of leaves and the view mounted from one of them away when a person turns the extensions off, keeps the location, and lists the group again, without the offer still off, when they turn them on', async () => {
    const { tabs, expand, authority } = await workspace();
    fireEvent.click(await expand());
    await screen.findByText(managerBody);
    const history = tabs.getSnapshot().tabs.T.history;
    act(() => {
      authority.setSwitches({ enabled: false, disabled: new Set() });
    });
    expect(screen.queryByText(managerBody)).toBeNull();
    expect(screen.queryByRole('treeitem', { name: 'Extensions' })).toBeNull();
    expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(tabs.getSnapshot().tabs.T.history).toBe(history);
    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set([`${peer}/audit`]) });
    });
    fireEvent.click(await expand());
    expect(await screen.findByText(managerBody)).toBeVisible();
    expect(screen.queryByRole('treeitem', { name: 'Audit' })).toBeNull();
    expect(tabs.getSnapshot().tabs.T.history.entries).toEqual([list, detail, view()]);
  });

  it('keeps a withdrawn owner’s document and uses the ordinary unavailable-owner page, never the peer’s frame', async () => {
    const { tabs, expand, authority, entry, setOwner } = await workspace();
    fireEvent.click(await expand());
    await screen.findByText(managerBody);
    const history = tabs.getSnapshot().tabs.T.history;
    act(() => {
      authority.retireSource(owner);
    });
    setOwner(undefined);
    expect(screen.getByText('This plugin is not installed, or is turned off.')).toBeVisible();
    expect(screen.queryByRole('tree', { name: 'Peer Tools navigation' })).toBeNull();
    expect(screen.queryByText(managerBody)).toBeNull();
    expect(tabs.getSnapshot().tabs.T.history).toBe(history);
    await act(async () => authority.replaceSources([ownerSource, peerSource]));
    setOwner(entry);
    expect(screen.queryByText(managerBody)).toBeNull();
    fireEvent.click(await expand());
    expect(await screen.findByText(managerBody)).toBeVisible();
  });

  it('draws a contributor’s own mark on its entries and their tabs, and keeps the glyph for one that has no picture', async () => {
    const image = `/_/plugins/${peer}/icon?v=1`;
    // The faces do not fit, so that the list of all tabs has its button (jsdom lays nothing out).
    const wide = vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(900);
    const narrow = vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(300);
    // Two tabs: a strip of one has no list.
    const marked = await workspace({
      mark: { image },
      documents: [saved('T', [view()]), saved('other', [list])],
    });
    await marked.expand();
    // Whose the entries are is said by the head of their tree, its name and its mark: a mark is no proof of who made it.
    expect(head(peer).querySelector('img')).toHaveAttribute('src', image);
    expect(item('Deployments').querySelector('img')).toBeNull();
    expect(screen.getByRole('tab', { name: /^Tool Manager/ }).querySelector('img')).toHaveAttribute(
      'src',
      image,
    );
    expect(screen.getByRole('tab', { name: /^Tool Manager/ })).toHaveAttribute(
      'aria-description',
      `From ${peer}`,
    );
    // And where the tab is said at more length: its card, and its row in the list of all tabs.
    const card = render(<TabCard store={marked.tabs} id="T" />);
    expect(card.container).toHaveTextContent(`From ${peer}`);
    card.unmount();
    fireEvent.click(await screen.findByRole('button', { name: 'All tabs' }));
    const row = await screen.findByLabelText(/^Tool Manager/, { selector: '[data-tab-row]' });
    expect(row).toHaveAttribute('aria-description', `From ${peer}`);
    wide.mockRestore();
    narrow.mockRestore();
    marked.page.unmount();
    await (await workspace({ documents: [saved('T', [view()])] })).expand();
    expect(head(peer).querySelector('img')).toBeNull();
    expect(head(peer).querySelector('[data-ov-glyph="box"]')).not.toBeNull();
    expect(screen.getByRole('tab', { name: /^Tool Manager/ }).querySelector('img')).toBeNull();
  });

  it('preserves owner rows, limits a contributor to eight offers in ASCII ID order, distinguishes equal labels and reserves nested owner IDs', async () => {
    const roles = Array.from({ length: 18 }, (_, i) => ({
      id: `row${String(i).padStart(2, '0')}`,
      label: i < 2 ? 'Twin' : `Item ${i}`,
    })).reverse();
    const group = `~view/${target}`;
    const collision = (id: string) => ({
      ...contribution,
      sidebar: {
        ...contribution.sidebar,
        nodes: [
          {
            id: 'reserved',
            label: 'Reserved',
            icon: 'layers' as const,
            children: [{ id, label: 'Owner link', icon: 'box' as const, page: 'deployments' }],
          },
        ],
        useNodes: () => nodes,
      },
    });
    const { page } = await workspace({ roles, owner: collision(`${group}/${peer}/row07`) });
    await open(peer);
    const visible = screen.getAllByRole('treeitem').map((el) => el.textContent);
    expect(visible).toEqual([
      'Workloads',
      'Deployments',
      ...roles
        .toReversed()
        .slice(0, 8)
        .filter((o) => o.id !== 'row07')
        .map((o) => (o.label === 'Twin' ? `Twin (${peer}/${o.id})` : o.label)),
    ]);
    expect(item(`Twin (${peer}/row00)`)).toHaveAccessibleName(`Twin (${peer}/row00)`);
    page.unmount();
    await workspace({ roles, owner: collision(group) });
    expect(item('Deployments')).toBeVisible();
    expect(screen.queryByRole('button', { name: peer })).toBeNull();
    expect(readRole).not.toHaveBeenCalled();
  });

  it('opens the view in the owner connection that is chosen, or shows its matching sibling, and leaves this tab', async () => {
    const { tabs, expand } = await workspace();
    const sheet = document.createElement('style');
    sheet.textContent = '[popover] { display: block !important; }';
    document.head.append(sheet);
    try {
      fireEvent.click(await expand());
      const west = await screen.findByText(managerBody);
      fireEvent.click(screen.getByRole('button', { name: 'Connection: West cluster' }));
      fireEvent.click(await screen.findByRole('option', { name: /East cluster/ }));
      const shown = () => tabs.getSnapshot().tabs[tabs.getSnapshot().active ?? ''];
      await waitFor(() => {
        expect(shown()?.history.entries).toEqual([view('manager', 'east')]);
      });
      expect(tabs.getSnapshot().tabs.T.history.entries).toEqual([list, detail, view()]);
      expect(west).not.toBeVisible();
      const east = tabs.getSnapshot().active ?? '';
      fireEvent.click(screen.getByRole('button', { name: 'Connection: East cluster' }));
      fireEvent.click(await screen.findByRole('option', { name: /West cluster/ }));
      await waitFor(() => {
        expect(tabs.getSnapshot().active).toBe('T');
      });
      expect(tabs.getSnapshot().tabs[east]?.location.route).toEqual(view('manager', 'east'));
    } finally {
      sheet.remove();
    }
  });

  it('restores a locator without trusting its presentation; a tab behind another keeps what its view drew, out of sight, and no demand', async () => {
    const forged = {
      ...saved('T', [list, view()]),
      key: 'peer:manager',
      face: {
        title: 'Forged face',
        path: [],
        facets: [],
        pluginName: 'Spoof',
        icon: 'box',
        scope: undefined,
        singleton: true,
        identity: 'key' as const,
      },
    };
    const { tabs, authority } = await workspace({
      active: 'peer',
      peerPending: true,
      documents: [forged, saved('peer', [standalone])],
    });
    expect(tabs.getSnapshot().tabs.T.face.title).toBe('View unavailable');
    expect(readRole).not.toHaveBeenCalled();
    act(() => {
      tabs.activate('T');
    });
    expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(screen.queryByText('Forged face')).toBeNull();
    expect(readRole).not.toHaveBeenCalled();
    await act(async () => authority.replaceSources([ownerSource, peerSource]));
    const body = await screen.findByText(managerBody);
    const began = vi.spyOn(authority, 'beginDemand');
    const ended = vi.spyOn(authority, 'endDemand');
    act(() => {
      tabs.activate('peer');
    });
    expect(ended).toHaveBeenCalled();
    expect(began).not.toHaveBeenCalled();
    expect(body.isConnected).toBe(true);
    expect(body).not.toBeVisible();
    expect(tabs.getSnapshot().tabs.T.history.entries).toEqual([list, view()]);
    act(() => {
      tabs.activate('T');
    });
    await waitFor(() => expect(body).toBeVisible());
    expect(screen.getByText(managerBody)).toBe(body);
    expect(began).toHaveBeenCalledOnce();
    expect(readRole).toHaveBeenCalledOnce();
  });

  it('says of a saved view that its connection is not listed any more, and opens it in the one a person chooses', async () => {
    const { tabs } = await workspace({ documents: [saved('T', [list, view('manager', 'gone')])] });
    expect(await screen.findByText('Choose a connection')).toBeVisible();
    expect(screen.getByText('This connection is not in the list any more.')).toBeVisible();
    expect(readRole).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Choose connection' }));
    fireEvent.click(await screen.findByRole('option', { name: /East cluster/ }));
    expect(await screen.findByText(managerBody)).toBeVisible();
    const { active, tabs: open } = tabs.getSnapshot();
    expect(open[active ?? '']?.location.route).toEqual(view('manager', 'east'));
    expect(open.T.location.route).toEqual(view('manager', 'gone'));
  });

  it('consumes a mounted hash once, never guesses an omitted scoped connection, and never falls through a malformed hash', async () => {
    const { tabs, hash, start } = await workspace({
      routeLess: true,
      documents: [saved('T', [list, detail])],
    });
    const valid = '#~view/1/inventory/sidebar-pages/peer-tools/manager?connection=west';
    hash(valid);
    expect(await screen.findByText(managerBody)).toBeVisible();
    fireEvent.click(navigation('Back'));
    hash(valid);
    expect(tabs.getSnapshot().tabs.T.location.route).toEqual(detail);
    hash(`${valid}&connection=east`);
    expect(tabs.getSnapshot().tabs.T.location.route).toEqual(detail);
    readRole.mockClear();
    hash(valid.split('?')[0]);
    expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
    const shown = tabs.getSnapshot().active ?? '';
    expect(tabs.getSnapshot().tabs[shown]?.location.route).toEqual(view('manager', null));
    expect(tabs.getSnapshot().tabs.T.location.route).toEqual(detail);
    expect(start).not.toHaveBeenCalled();
    expect(readRole).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: 'Peer Tools' })).toBeNull();
  });

  it('permits an explicitly unscoped workspace, not a scoped owner’s connection-picker landing', async () => {
    const unscoped = acme({
      ...contribution,
      home: 'help',
      pages: { help: custom('Help', 'plugin') },
      sidebar: { label: 'Guide', title: 'Guide', nodes: [], outlet: point },
    });
    const { tabs, expand, page } = await workspace({
      routeLess: true,
      noConnections: true,
      documents: [saved('T', [{ plugin: owner, contribution: 'help', params: {} }])],
      owner: unscoped,
    });
    fireEvent.click(await expand());
    expect(await screen.findByText(managerBody)).toBeVisible();
    expect(Object.values(tabs.getSnapshot().tabs).map((tab) => tab.history.entries)).toEqual([
      [{ plugin: owner, contribution: 'help', params: {} }, view('manager', null)],
    ]);
    page.unmount();
    readRole.mockClear();
    const mixed = {
      ...contribution,
      pages: { ...contribution.pages, picker: custom('Choose cluster', 'plugin') },
      landing: 'picker',
    };
    await workspace({
      routeLess: true,
      owner: mixed,
      documents: [saved('T', [{ plugin: owner, contribution: 'picker', params: {} }])],
    });
    expect(screen.getByText('Choose cluster standalone')).toBeVisible();
    expect(screen.queryByRole('button', { name: peer })).toBeNull();
    expect(readRole).not.toHaveBeenCalled();
  });
});

describe("what a view of the sidebar reads of the page's plugin", () => {
  const reading = `System.register(['react/jsx-runtime','@omniviewdev/runtime/ui/v2'],function(ex){var jsx,rt;return {setters:[function(m){jsx=m.jsx;},function(m){rt=m;}],execute:function(){
    function Reads(){return jsx('p',{children:'Read is '+rt.useObjects({owner:'inventory',provider:'inventory',type:'acme:cogs/Cog'}).state.phase});}
    ex('manager',Reads); ex('audit',Reads);
  }};});`;
  const asked = async (connection: string | null, owned: ContributionV1 = contribution) => {
    await import('../../../packages/omniviewdev-runtime/src/viewdata/lent');
    const select = vi
      .spyOn(lentLoaded, 'select')
      .mockReturnValue({ refused: failedState('UNSUPPORTED') });
    readRole.mockReturnValue(
      Object.assign(Promise.resolve(reading), { cancel: async () => undefined }),
    );
    await workspace({
      routeLess: true,
      noConnections: connection === null,
      owner: owned,
      documents: [saved('T', [view('manager', connection)])],
    });
    await screen.findByText('Read is failed');
    const readers = select.mock.calls.map(([, reader]) => ({
      contributor: reader.contributor,
      page: reader.page === undefined ? undefined : (JSON.parse(reader.page) as unknown),
    }));
    select.mockRestore();
    return readers.at(-1);
  };

  it('is of the connection that the tab is in, and of no resource', async () => {
    expect(await asked('east')).toEqual({
      contributor: peer,
      page: { plugin: owner, connection: 'east' },
    });
  });

  it('is of nothing where the workspace has no connection', async () => {
    const unscoped = acme({
      ...contribution,
      home: 'help',
      pages: { help: custom('Help', 'plugin') },
      sidebar: { label: 'Guide', title: 'Guide', nodes: [], outlet: point },
    });
    expect(await asked(null, unscoped)).toEqual({ contributor: peer, page: undefined });
  });
});

describe('a view of a tab that another took the place of', () => {
  it('has the keyboard again where the person left it, also over the focus that the page takes as its tab comes', async () => {
    readRole.mockReturnValue(
      Object.assign(
        Promise.resolve(`System.register(['react/jsx-runtime'],function(ex){var jsx;return{
      setters:[function(m){jsx=m.jsx;}],execute:function(){ex({manager:Search,audit:Search});function Search(){return jsx('input',{'aria-label':'Search'});}}
    };});`),
        { cancel: async () => undefined },
      ),
    );
    const { tabs } = await workspace({
      documents: [saved('T', [list, view()]), saved('peer', [standalone])],
    });
    const search = await screen.findByRole('textbox', { name: 'Search' });
    // The person presses the other tab, which takes the focus before the tab is chosen, or a command moves there with the focus still in the view.
    for (const press of [true, false]) {
      act(() => {
        search.focus();
      });
      const other = screen.getByRole('tab', {
        name: /Independent manager|Manager|peer/i,
        selected: false,
      });
      act(() => {
        if (press) {
          other.focus();
        }

        tabs.activate('peer');
      });
      await act(async () => Promise.resolve());
      // On screen and typed into in the commit that shows the tab, with no wait: a frame drawn then has it.
      act(() => {
        tabs.activate('T');
      });
      expect(search).toBeVisible();
      expect(document.activeElement, press ? 'a press' : 'a command').toBe(search);
    }
  });

  it('comes back as it was, with its owner’s facts and what its connection serves, each time, and for a plugin that did not go meanwhile', async () => {
    const { tabs, authority } = await workspace({
      capable: true,
      contributor: servingPeer,
      documents: [saved('T', [list, view()]), saved('peer', [standalone])],
    });
    const body = await screen.findByText(managerBody);
    const show = async (tab: string) => {
      act(() => {
        tabs.activate(tab);
      });
      await act(async () => Promise.resolve());
    };

    for (const turn of [1, 2]) {
      await show('peer');
      expect(body, `away ${turn}`).not.toBeVisible();
      await show('T');
      await waitFor(() => expect(body, `back ${turn}`).toBeVisible());
      expect(screen.getByText(managerBody)).toBe(body);
    }

    await show('peer');
    await act(async () => authority.replaceSources([capableOwner]));
    await show('T');
    expect(await screen.findByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(body.isConnected).toBe(false);
  });
});

describe('a conditional leaf of the sidebar point', () => {
  const eastList: Route = { ...list, params: { connection: 'east' } };
  const eastDetail: Route = { ...detail, params: { connection: 'east', name: 'gateway-sample' } };
  const withFacts = (
    useOutletContext: NonNullable<ContributionV1['sidebar']['useOutletContext']> | undefined,
  ): ContributionV1 => ({
    ...contribution,
    sidebar: { ...contribution.sidebar, useOutletContext },
  });
  const inWest = ({ route }: SidebarContextV1) => ({
    capabilities: route.connection === 'west' ? ['logs', 'audit'] : ['logs'],
  });
  const group = async () => {
    await open(peer);
    return head(peer);
  };
  // What the owner knows of the connection, in a store the test changes and a hook reads as a plugin's own reads one: a new object on every render, which an owner is not asked to avoid and which alone must withdraw nothing. `undefined` is not known yet.

  const store: { capabilities: string[] | undefined; listeners: Set<() => void> } = {
    capabilities: ['audit'],
    listeners: new Set(),
  };
  const subscribe = (notify: () => void) => {
    store.listeners.add(notify);
    return () => store.listeners.delete(notify);
  };

  const change = (next: string[] | undefined) => {
    store.capabilities = next;
    act(() => {
      for (const listener of store.listeners) {
        listener();
      }
    });
  };

  function useStored() {
    const capabilities = useSyncExternalStore(subscribe, () => store.capabilities);
    return capabilities === undefined ? undefined : { capabilities };
  }

  // The owner's tree, which it can answer again: the label is all that changes.
  const tree = { label: 'Workloads', listeners: new Set<() => void>() };
  const subscribeTree = (notify: () => void) => {
    tree.listeners.add(notify);
    return () => tree.listeners.delete(notify);
  };

  function useTree() {
    const label = useSyncExternalStore(subscribeTree, () => tree.label);
    return useMemo(() => [{ ...nodes[0], label }], [label]);
  }

  beforeEach(() => {
    store.capabilities = ['audit'];
    store.listeners.clear();
    tree.label = 'Workloads';
    tree.listeners.clear();
  });

  it('is listed only where the owner’s list includes its value, its Body is told the list, and a navigation does not draw the group away', async () => {
    const useOutletContext = vi.fn(inWest);
    const { page } = await workspace({
      capable: true,
      owner: withFacts(useOutletContext),
      documents: [saved('T', [list, detail])],
    });
    const extensions = await group();
    const leaf = item('Capable tool');
    expect(item('Tool Manager')).toBeVisible();
    fireEvent.click(leaf);
    expect(
      await screen.findByText(
        'Capable Body {"input":{"capabilities":["logs","audit"]},"graph":{}}',
      ),
    ).toBeVisible();
    // The visit that began released the rail's lease and took another: the group and its entries are the nodes that were drawn, not drawn again.
    expect(head(peer)).toBe(extensions);
    expect(item('Capable tool')).toBe(leaf);
    // The hook is told what the sidebar's own hook is: the page the tab came from, in the connection.
    expect(
      useOutletContext.mock.calls.map(([context]) => [
        context.plugin,
        context.route.page,
        context.route.connection,
      ]),
    ).toContainEqual([owner, 'deployment', 'west']);
    page.unmount();
    await workspace({
      capable: true,
      owner: withFacts(vi.fn(inWest)),
      documents: [saved('T', [eastList, eastDetail])],
    });
    await group();
    expect(item('Tool Manager')).toBeVisible();
    expect(screen.queryByRole('treeitem', { name: 'Capable tool' })).toBeNull();
  });

  it('keeps its view while the list is not known or still matches, withdraws it when the list stops matching, and tests a restored locator again', async () => {
    const { page } = await workspace({
      capable: true,
      owner: withFacts(useStored),
      documents: [saved('T', [list, detail])],
    });
    await group();
    fireEvent.click(item('Capable tool'));
    await screen.findByText(/Capable Body/);
    change(undefined); // Not known yet is not false: what is known stays.
    expect(screen.getByText(/Capable Body/)).toBeVisible();
    expect(item('Capable tool')).toBeVisible();
    change(['audit', 'logs']); // A list that still includes the value: the view is told it, in place.
    expect(
      await screen.findByText(
        'Capable Body {"input":{"capabilities":["audit","logs"]},"graph":{}}',
      ),
    ).toBeVisible();
    change(['logs']);
    expect(screen.queryByText(/Capable Body/)).toBeNull();
    expect(screen.queryByRole('treeitem', { name: 'Capable tool' })).toBeNull();
    expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
    page.unmount();
    // A saved locator is not trusted: while the list does not include its value the ordinary unavailable page stands and no code is read.
    readRole.mockClear();
    await workspace({
      capable: true,
      owner: withFacts(useStored),
      documents: [saved('T', [list, view('capable')])],
    });
    expect(screen.getByText('View unavailable', { selector: 'strong' })).toBeVisible();
    expect(readRole).not.toHaveBeenCalled();
    change(['audit']);
    expect(await screen.findByText(/Capable Body/)).toBeVisible();
  });

  it('says a restored view is loading, not unavailable, until the owner’s hook first answers', async () => {
    store.capabilities = undefined;
    await workspace({
      capable: true,
      owner: withFacts(useStored),
      documents: [saved('T', [list, view('capable')])],
    });
    expect(screen.queryByText('View unavailable', { selector: 'strong' })).toBeNull();
    expect(document.querySelector('[aria-busy="true"]')).not.toBeNull();
    expect(readRole).not.toHaveBeenCalled();
    change(['audit']);
    expect(await screen.findByText(/Capable Body/)).toBeVisible();
  });

  it.each([
    ['gives no facts', undefined],
    ['answers nothing', () => undefined],
    [
      'throws',
      () => {
        throw new Error('no facts');
      },
    ],
  ])(
    'lists the leaf with no condition and not the one with a condition when the owner %s',
    async (_name, useOutletContext) => {
      const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
      try {
        await workspace({
          capable: true,
          owner: withFacts(useOutletContext),
          documents: [saved('T', [list, detail])],
        });
        await group();
        expect(item('Tool Manager')).toBeVisible();
        expect(screen.queryByRole('treeitem', { name: 'Capable tool' })).toBeNull();
      } finally {
        error.mockRestore();
      }
    },
  );

  it('contains a hook that suspends: the window stays usable, and the entry is listed once the hook answers', async () => {
    const { promise: gate, resolve: release } = Promise.withResolvers<void>();

    const useSuspended = () => {
      use(gate);
      return { capabilities: ['audit'] };
    };

    await workspace({
      capable: true,
      owner: withFacts(useSuspended),
      documents: [saved('T', [list, detail])],
    });
    await group();
    expect(item('Tool Manager')).toBeVisible();
    expect(screen.queryByRole('treeitem', { name: 'Capable tool' })).toBeNull();
    fireEvent.click(item('Tool Manager'));
    expect(await screen.findByText(managerBody)).toBeVisible();
    await act(async () => {
      release();
    });

    expect(await screen.findByRole('treeitem', { name: 'Capable tool' })).toBeVisible();
  });

  it('contains a hook that throws, drops what it said, and asks it again at the next visit', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    try {
      let failing = false;
      const useFlaky = () => {
        const facts = useStored();
        if (failing) {
          throw new Error('no facts');
        }

        return facts;
      };

      await workspace({
        capable: true,
        owner: withFacts(useFlaky),
        documents: [saved('T', [list, detail])],
      });
      await group();
      expect(item('Capable tool')).toBeVisible();
      failing = true;
      change(['audit']);
      expect(screen.queryByRole('treeitem', { name: 'Capable tool' })).toBeNull();
      expect(item('Tool Manager')).toBeVisible();
      failing = false;
      fireEvent.click(item('Tool Manager'));
      expect(await screen.findByRole('treeitem', { name: 'Capable tool' })).toBeVisible();
    } finally {
      error.mockRestore();
    }
  });

  it('starts the hook of a reloaded owner afresh, whatever the hooks it calls', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    try {
      const useMore = () => {
        const facts = useStored();
        useState(0);
        return facts;
      };

      const { authority, entry, setOwner } = await workspace({
        capable: true,
        owner: withFacts(useStored),
        documents: [saved('T', [list, detail])],
      });
      await group();
      expect(item('Capable tool')).toBeVisible();
      await act(async () =>
        authority.replaceSources([{ ...capableOwner, generation: 'reloaded' }, capablePeer]),
      );
      setOwner({ ...entry, generation: 'reloaded', contribution: withFacts(useMore) });
      expect(await screen.findByRole('treeitem', { name: 'Capable tool' })).toBeVisible();
    } finally {
      error.mockRestore();
    }
  });

  it('names the entry of a restored tab even when it is declared after the sixteenth', async () => {
    const ids = Array.from({ length: 17 }, (_, i) => `row${String(i).padStart(2, '0')}`);
    const many: ExtensionSource = {
      ...capablePeer,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id: peer,
        points: [],
        offers: ids.map((id) => ({
          ...capable,
          id,
          label: `Item ${id.slice(3)}`,
          requests: ['capabilities'],
        })),
        bindings: ids.map((id, i) => ({
          offer: id,
          target,
          when: [{ field: 'capabilities', includes: i === 16 ? 'audit' : 'never' }],
        })),
      }),
    };
    const { tabs } = await workspace({
      capable: true,
      contributor: many,
      owner: withFacts(useStored),
      documents: [saved('T', [list, view('row16')])],
    });
    await waitFor(() => {
      expect(tabs.getSnapshot().tabs.T.face.title).toBe(`Item 16 · ${peer}`);
    });
  });

  it('ends the mount of a view whose entry the owner stopped listing by changing its facts in place', async () => {
    const live = { capabilities: ['audit'] };
    const { authority } = await workspace({
      capable: true,
      documents: [saved('T', [list, detail])],
      owner: {
        ...contribution,
        sidebar: { ...contribution.sidebar, useNodes: useTree, useOutletContext: () => live },
      },
    });
    const ended = vi.spyOn(authority, 'endPlacement');
    await group();
    fireEvent.click(item('Capable tool'));
    await screen.findByText(/Capable Body/);
    ended.mockClear();
    // The owner changes the object it handed over and says nothing; then its tree is answered again.
    live.capabilities = ['logs'];
    tree.label = 'Workloads, again';
    act(() => {
      for (const listener of tree.listeners) {
        listener();
      }
    });

    expect(ended).toHaveBeenCalled();
    expect(screen.queryByText(/Capable Body/)).toBeNull();
  });

  // What the bars' item controller asks of the window for an item that opens a view, asked of the real navigation of the window: the sidebar that is mounted is the owner's, for the connection of the tab, and nothing else is a place to open it.
  describe('an item of a bar that opens a view', () => {
    let answers: Record<string, boolean | undefined> = {};
    let first: ExtensionBinding | undefined;
    /** What the bars' controller asks of the window, from a page that has its navigation and the authority as the window gives them. */
    function Probe() {
      const menu = useContext(ExtensionMenuNavigationContext);
      const authority = useContext(ExtensionAuthorityContext);
      first ??= authority?.point('host/status-bar')[0];
      return (
        <>
          <button
            onClick={() => {
              const bound = authority?.point('host/status-bar')[0];
              for (const connection of ['west', 'east', undefined]) {
                answers[String(connection)] =
                  bound === undefined ? undefined : menu?.canOpenSidebar(bound, connection);
              }

              answers.first = first === undefined ? undefined : menu?.canOpenSidebar(first, 'west');
            }}
          >
            Ask
          </button>
          <button
            onClick={() => {
              const bound = authority?.point('host/status-bar')[0];
              answers.opened =
                bound === undefined ? undefined : menu?.openSidebar(bound, 'west', () => true);
            }}
          >
            Open
          </button>
        </>
      );
    }

    const start: Route = { plugin: owner, contribution: 'console', params: { connection: 'west' } };
    const asked = async () => {
      const probe: CustomPageV1 = { ...custom('Console'), Body: Probe };
      const world = await workspace({
        item: true,
        routeLess: true,
        owner: { ...contribution, pages: { ...contribution.pages, console: probe } },
        documents: [saved('T', [start])],
      });
      await screen.findByRole('button', { name: peer });
      return world;
    };

    beforeEach(() => {
      first = undefined;
      answers = {};
    });

    // The window's own answer, which the item controller asks for the connection of the tab on screen: the sidebar that is mounted is the owner's, for one connection, and nothing else is a place to open the view.
    it("opens the view it names in the sidebar that is mounted, for the tab's connection and no other, and reads no code of the view to say whether it can", async () => {
      const { tabs } = await asked();
      fireEvent.click(await screen.findByRole('button', { name: 'Ask' }));
      expect(answers).toMatchObject({ west: true, east: false, undefined: false, first: true });
      expect(readRole).not.toHaveBeenCalled();
      fireEvent.click(screen.getByRole('button', { name: 'Open' }));
      expect(answers.opened).toBe(true);
      await screen.findByText(managerBody);
      expect(tabs.getSnapshot().tabs.T?.history.entries).toEqual([start, view()]);
    });

    it('refuses an item the window has since replaced: the contributor loaded again is another binding', async () => {
      const { authority } = await asked();
      fireEvent.click(await screen.findByRole('button', { name: 'Ask' }));
      expect(answers.first).toBe(true);
      const item = {
        id: 'show-manager',
        label: 'Show manager',
        protocol: 'host/status-item@1',
        kind: 'item',
        requests: [],
        action: { kind: 'openView', point: target, offer: 'manager' },
      };
      const manifest = {
        schemaVersion: 2,
        id: peer,
        points: [],
        offers: [...offers.map((role) => ({ ...protocol, ...role, requests: [] })), item],
        bindings: [
          ...offers.map((role) => ({ offer: role.id, target })),
          { offer: item.id, target: 'host/status-bar' },
        ],
      };
      await act(async () =>
        authority.replaceSources([
          ownerSource,
          { ...peerWith(offers), generation: 'peer-reloaded', manifest: JSON.stringify(manifest) },
        ]),
      );
      fireEvent.click(screen.getByRole('button', { name: 'Ask' }));
      expect(answers.first).toBe(false);
    });
  });

  it('never loads a Body for a sidebar entry that reads links', async () => {
    type Loader = Parameters<typeof loadExtensionBody>;
    const asks = (declaration: Record<string, unknown>) => ({
      placement: 'sidebar',
      declaration: { kind: 'view', id: 'capable', ...declaration },
      fields: [],
      offer: `${peer}/capable`,
      point: target,
      ownerGeneration: 'owner-generation',
      contributorGeneration: 'peer-generation',
      viewExports: Object.freeze(['capable']),
      featureExports: Object.freeze([]),
    });
    const authority = { current: () => true, point: () => [] } as unknown as Loader[0];
    for (const binding of [asks({ linked: { kinds: ['widgets'] } })]) {
      const demand = { binding, signal: new AbortController().signal } as unknown as Loader[1];
      await expect(loadExtensionBody(authority, demand, 'sidebar')).rejects.toThrow();
    }

    expect(readRole).not.toHaveBeenCalled();
  });
});

describe('a sidebar entry that asks what its connection serves', () => {
  const unavailable = () => screen.queryByText('View unavailable', { selector: 'strong' });
  const serving = async (options: Options = {}) =>
    workspace({
      capable: true,
      contributor: servingPeer,
      documents: [saved('T', [list, view()])],
      ...options,
    });
  const busy = () => document.querySelector('[aria-busy="true"]');
  /** A sentence of the notice, which is said aloud. */
  const told = async (sentence: string) =>
    waitFor(() => {
      expect(
        screen
          .getAllByRole('status')
          .map((status) => status.textContent)
          .join(' '),
      ).toContain(sentence);
    });
  /** A catalog that answers when the test says. */
  const holding = () => {
    const { promise, resolve } = Promise.withResolvers<void>();
    catalog.held = promise;
    return async () => {
      catalog.held = undefined;
      await act(async () => {
        resolve();
      });
    };
  };

  it('opens a saved view as loading, then as itself, and says that the connection does not serve it', async () => {
    const answer = holding();
    const { serves } = await serving();
    expect(unavailable()).toBeNull();
    expect(busy()).not.toBeNull();
    expect(screen.getByRole('status', { name: 'Loading Tool Manager' })).toBe(busy());
    expect(screen.queryByText(/Tool Manager loaded/)).toBeNull();
    expect(readRole).not.toHaveBeenCalled();

    await answer();
    expect(await screen.findByText(managerBody)).toBeVisible();

    await serves(['acme:widgets/Widget']);
    await told('West cluster does not serve this.');
    expect(screen.queryByText(managerBody)).toBeNull();
  });

  it('comes back by itself when the connection serves it again', async () => {
    const { serves } = await serving();
    expect(await screen.findByText(managerBody)).toBeVisible();
    await serves(['acme:widgets/Widget']);
    await told('West cluster does not serve this.');
    await serves(['acme:cogs/Cog']);
    expect(await screen.findByText(managerBody)).toBeVisible();
    expect(unavailable()).toBeNull();
  });

  it('says that the catalog of a saved view’s connection cannot be read, and reads it again on Retry', async () => {
    catalog.fails = true;
    await serving();
    await told("Couldn't read what West cluster serves.");
    expect(busy()).toBeNull();
    catalog.fails = false;
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText(managerBody)).toBeVisible();
  });

  it('says that what a saved view asks could not be read where the catalog came without it, and reads it again on Retry', async () => {
    Object.assign(catalog, { types: ['acme:widgets/Widget'], unread: ['acme:cogs/*'] });
    await serving();
    await told("Couldn't read what West cluster serves.");
    expect(busy()).toBeNull();
    Object.assign(catalog, { types: ['acme:cogs/Cog'], unread: [], revision: 2 });
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText(managerBody)).toBeVisible();
  });

  it('offers Connect where a saved view’s connection is not connected, as the owner’s pages do, and draws the view by itself once it is up', async () => {
    catalog.closed = true;
    // What the host says of the connection, which is read again after the start.
    const options: Options = {
      capable: true,
      contributor: servingPeer,
      documents: [saved('T', [list, view()])],
      west: 'DISCONNECTED',
    };
    const { start, tabs } = await workspace(options);
    const connect = await screen.findByRole('button', { name: 'Connect' });
    expect(screen.getByText('Disconnected')).toBeVisible();
    expect(seen()).toBe(false);
    expect(tabs.getSnapshot().tabs.T?.face.title).toBe(`Tool Manager · ${peer}`);
    expect(start).not.toHaveBeenCalled();
    expect(catalog.reads).toBe(0);
    expect(readRole).not.toHaveBeenCalled();

    // Nothing of the way there says that the view is not available.
    let said = false;
    const watch = new MutationObserver(() => {
      said ||= seen();
    });
    watch.observe(document.body, {
      childList: true,
      subtree: true,
      characterData: true,
      attributes: true,
    });
    Object.assign(catalog, { closed: false });
    Object.assign(options, { west: 'CONNECTED' });
    await userEvent.click(connect);
    expect(await screen.findByText(managerBody)).toBeVisible();
    watch.disconnect();
    expect(said).toBe(false);
    expect(start).toHaveBeenCalledTimes(1);
  });

  /** Whether "View unavailable" can be seen: the view waits where it cannot, so that what was typed in it stays. */
  const shown = (element: Element) =>
    element.closest('[hidden], [style*="display: none"]') === null;
  const seen = () =>
    [...document.querySelectorAll('strong')].some(
      (title) => title.textContent === 'View unavailable' && shown(title),
    );

  /** The saved view of a connection that is not connected, at its Connect. */
  const closed = async () => {
    catalog.closed = true;
    const made = await serving({ west: 'DISCONNECTED' });
    await screen.findByRole('button', { name: 'Connect' });
    return made;
  };

  it('says that a start that hangs is under way, and offers Cancel, as the owner’s pages do', async () => {
    const { start } = await closed();
    start.mockImplementation(async () => new Promise<never>(() => undefined));
    await userEvent.click(screen.getByRole('button', { name: 'Connect' }));

    expect(await screen.findByRole('button', { name: 'Cancel' }, { timeout: 4000 })).toBeVisible();
    expect(screen.getByText('Connecting')).toBeVisible();
    expect(seen()).toBe(false);
  }, 10_000);

  it.each([
    ['Sign in', 401],
    ['Start over', 409],
  ] as const)(
    'offers %s where the login asks for it, as the owner’s pages do',
    async (label, refused) => {
      catalog.closed = true;
      await serving({ west: 'FAILED', refused });

      expect(await screen.findByRole('button', { name: label })).toBeVisible();
      expect(screen.queryByRole('button', { name: 'Connect' })).toBeNull();
      expect(seen()).toBe(false);
    },
  );

  it('says Disconnected and why, with Connect, where the start of a connection failed that the host does not hold', async () => {
    catalog.closed = true;
    await serving({ west: 'FAILED', refused: 503, why: 'The server did not answer.' });

    expect(await screen.findByRole('button', { name: 'Connect' })).toBeVisible();
    expect(screen.getByText('Disconnected')).toBeVisible();
    expect(screen.getAllByText('The server did not answer.')).toHaveLength(1);
    expect(seen()).toBe(false);
  });

  it.each(['PENDING', 'FAILED'] as const)(
    'says that a start waits for a login, and offers Start over, where the connection reads %s',
    async (west) => {
      catalog.closed = true;
      await serving({
        west,
        login: true,
        ...(west === 'FAILED' ? { refused: 503, why: 'The server did not answer.' } : {}),
      });

      expect(await screen.findByRole('button', { name: 'Start over' })).toBeVisible();
      expect(screen.getByText('Logging in')).toBeVisible();
      expect(screen.queryByRole('button', { name: 'Connect' })).toBeNull();
      expect(seen()).toBe(false);
    },
  );

  it.each(['turned off', 'not loaded'] as const)(
    'says that the owner’s interface is %s in place of Connect, also of a connection a person disconnected',
    async (how) => {
      catalog.closed = true;
      const { setOwner, entry } = await serving({ west: 'DISCONNECTED', held: true });
      await screen.findByRole('button', { name: 'Connect' });
      setOwner(
        how === 'turned off'
          ? undefined
          : ({
              id: entry.id,
              name: entry.name,
              generation: entry.generation,
              phase: 'failed',
              failure: { kind: 'bundle', message: 'Its interface did not load.' },
            } as unknown as PluginEntry),
      );

      expect(
        await screen.findByText(
          how === 'turned off' ? /not installed, or is turned off/ : 'Its interface did not load.',
        ),
      ).toBeVisible();
      expect(screen.queryByRole('button', { name: 'Connect' })).toBeNull();
    },
  );

  // Contributor × owner × connection: what stands in the view's place. A plugin on its way is loading, never a failure; one that is off says so and offers no Connect.
  const states = (['starting', 'off', 'ready'] as const).flatMap((contributor) =>
    (['loading', 'off', 'ready'] as const).flatMap((of) =>
      (['DISCONNECTED', 'CONNECTED'] as const).map((west) => ({ contributor, of, west })),
    ),
  );
  it.each(states)(
    'a contributor $contributor, an owner $of, a connection $west',
    async ({ contributor, of, west }) => {
      const { authority, setOwner, entry } = await serving({ west });
      if (contributor !== 'ready') {
        await act(async () => authority.replaceSources([capableOwner]));
        act(() => {
          if (contributor === 'starting') {
            authority.setNotRunning([
              { id: peer, name: 'Peer', sentence: 'Not running.', state: 'starting' },
            ]);
          } else {
            authority.setListed([owner]);
          }
        });
      }

      if (of !== 'ready') {
        setOwner(
          of === 'off'
            ? undefined
            : { id: entry.id, name: entry.name, generation: entry.generation, phase: 'loading' },
        );
      }

      const connect = () => screen.queryByRole('button', { name: 'Connect' });
      await waitFor(() => {
        if (of === 'off') {
          expect(screen.getAllByText(/not installed, or is turned off/).filter(shown)).toHaveLength(
            1,
          );
          expect(connect()).toBeNull();
        } else if (of === 'loading') {
          expect(connect()).toBeNull();
          expect(seen()).toBe(false);
        } else if (contributor === 'off') {
          expect(connect()).toBeNull();
          expect(seen()).toBe(true);
          expect(
            screen
              .getAllByRole('status')
              .map((status) => status.textContent)
              .join(' '),
          ).toContain('This plugin is not installed, or is turned off.');
        } else if (west === 'DISCONNECTED') {
          expect(connect()).toBeVisible();
          expect(seen()).toBe(false);
        } else if (contributor === 'ready') {
          expect(screen.getByText(managerBody)).toBeVisible();
        } else {
          expect(busy()).not.toBeNull();
          expect(seen()).toBe(false);
        }
      });
    },
  );

  it('draws an open view again by itself once its contributor is back', async () => {
    const { authority } = await serving();
    expect(await screen.findByText(managerBody)).toBeVisible();
    await act(async () => authority.replaceSources([capableOwner]));
    act(() => {
      authority.setNotRunning([
        { id: peer, name: 'Peer', sentence: 'Not running.', state: 'starting' },
      ]);
    });
    await waitFor(() => {
      expect(busy()).not.toBeNull();
    });
    expect(seen()).toBe(false);

    act(() => {
      authority.setNotRunning([]);
    });
    await act(async () => authority.replaceSources([capableOwner, servingPeer]));
    expect(await screen.findByText(managerBody)).toBeVisible();
  });

  /** The contributor is replaced by another build, as the host does it: for a while its list has none of it. */
  const update = async (authority: ExtensionAuthority, generation: string, dev = false) => {
    act(() => {
      authority.setUpdating(peer, true);
      authority.retireSource(peer);
      authority.setListed([owner]);
    });
    expect(busy()).not.toBeNull();
    expect(seen()).toBe(false);
    await act(async () =>
      authority.replaceSources([capableOwner, { ...capablePeer, generation, dev }]),
    );
    act(() => {
      authority.setUpdating(peer, false);
    });
  };

  it('shows what an open view drew until the new build of an update has drawn', async () => {
    const { authority } = await serving();
    const body = await screen.findByText(managerBody);
    act(() => {
      authority.setUpdating(peer, true);
      authority.retireSource(peer);
      authority.setListed([owner]);
    });
    expect(screen.getByText(body.textContent, { selector: '[data-still] *' })).toBeTruthy();
    await act(async () =>
      authority.replaceSources([capableOwner, { ...capablePeer, generation: 'peer-updated' }]),
    );
    act(() => {
      authority.setUpdating(peer, false);
    });
    await waitFor(() => {
      expect(document.querySelector('[data-still]')).toBeNull();
    });
    expect(screen.getByText(managerBody)).toBeVisible();
  });

  it('holds the place over an update, says nothing of the view being gone, and draws the new build by itself', async () => {
    const { authority } = await serving();
    expect(await screen.findByText(managerBody)).toBeVisible();
    await update(authority, 'peer-updated');
    expect(await screen.findByText(managerBody)).toBeVisible();
  });

  it('lists the same rows of the sidebar in every frame of an update', async () => {
    const { authority } = await serving();
    expect(await screen.findByText(managerBody)).toBeVisible();
    const read = () =>
      screen
        .queryAllByRole('treeitem')
        .map((row) => row.textContent)
        .join('|');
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
    await update(authority, 'peer-updated');
    expect(await screen.findByText(managerBody)).toBeVisible();
    observer.disconnect();
    expect([...frames]).toHaveLength(1);
  });

  /** A build of the contributor whose view throws while it draws, and the next read answers it. */
  const failing = () => {
    readRole.mockReturnValueOnce(
      Object.assign(
        Promise.resolve(
          capableModule.replace(
            "ex('manager',function Manager(props){",
            "ex('manager',function Manager(props){throw new Error('broken build');",
          ),
        ),
        { cancel: async () => undefined },
      ),
    );
  };

  it('runs no other build by itself where the view\u2019s own code failed, until a person presses Retry, or saves a linked plugin', async () => {
    const { authority } = await serving();
    expect(await screen.findByText(managerBody)).toBeVisible();
    failing();
    await update(authority, 'peer-broken');
    expect(await screen.findByText('View unavailable')).toBeVisible();
    readRole.mockClear();
    await update(authority, 'peer-again');
    expect(await screen.findByText(/Retry runs it with the plugin as it is now/)).toBeVisible();
    expect(readRole).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByText(managerBody)).toBeVisible();

    // A linked plugin's build is a person's save: it runs without a Retry.
    failing();
    await update(authority, 'peer-broken-again');
    expect(await screen.findByText('View unavailable')).toBeVisible();
    await update(authority, 'peer-saved', true);
    expect(await screen.findByText(managerBody)).toBeVisible();
  });

  it('does not hold a view whose file the host refused, as it does once a newer build has arrived: none of its code ran', async () => {
    const { authority } = await serving();
    expect(await screen.findByText(managerBody)).toBeVisible();
    const refused = Object.assign(Promise.reject(new Error('extension unavailable')), {
      cancel: async () => undefined,
    });
    refused.catch(() => undefined);
    readRole.mockReturnValueOnce(refused);
    await update(authority, 'peer-overtaken');
    expect(await screen.findByText('View unavailable')).toBeVisible();
    await update(authority, 'peer-newest');
    expect(await screen.findByText(managerBody)).toBeVisible();
  });

  it('stops waiting, with the window open, once the contributor turns out to run and publish nothing', async () => {
    const { authority } = await serving();
    expect(await screen.findByText(managerBody)).toBeVisible();
    await act(async () => authority.replaceSources([capableOwner]));
    act(() => {
      authority.setListed([owner, peer]);
    });
    await waitFor(() => {
      expect(busy()).not.toBeNull();
    });

    // The same list of installed plugins: only which of them publish nothing is another.
    act(() => {
      authority.setListed([owner, peer], [peer]);
    });
    await waitFor(() => {
      expect(seen()).toBe(true);
    });
    expect(busy()).toBeNull();
  });

  it('says that the connection does not serve it while the owner’s hook never answers', async () => {
    catalog.types = ['acme:widgets/Widget'];
    await serving({
      owner: {
        ...contribution,
        sidebar: { ...contribution.sidebar, useOutletContext: () => undefined },
      },
    });
    await told('West cluster does not serve this.');
  });

  it('keeps a saved view loading under its own name while its connection is being started', async () => {
    const { tabs } = await serving({ west: 'PENDING' });
    expect(unavailable()).toBeNull();
    expect(document.querySelector('[aria-busy="true"]')).not.toBeNull();
    expect(tabs.getSnapshot().tabs.T?.face.title).toBe(`Tool Manager · ${peer}`);
  });

  it('lists it while the owner’s hook has not answered, and not the entry that tests a fact', async () => {
    await serving({
      owner: {
        ...contribution,
        sidebar: { ...contribution.sidebar, useOutletContext: () => undefined },
      },
      documents: [saved('T', [list, detail])],
    });
    await open(peer);
    expect(item('Tool Manager')).toBeVisible();
    expect(screen.queryByRole('treeitem', { name: 'Capable tool' })).toBeNull();
  });
});

describe('the connection of a view that the window has yet to hear of', () => {
  const route = view();
  const known = (loaded: boolean, failed: boolean, row?: { state: string; busy?: string }) =>
    ({
      loaded,
      read: new Set(loaded ? [owner] : []),
      failed,
      connections: row ? [{ plugin: owner, key: 'west', name: 'West cluster', ...row }] : [],
    }) as unknown as Parameters<typeof connectionComing>[1];

  it.each([
    ['the list is on its way', known(false, false), true],
    ['the list could not be read', known(false, true), false],
    ['it is being started', known(true, false, { state: 'connecting' }), true],
    ['it is being checked', known(true, false, { state: 'connected', busy: 'checking' }), true],
    ['it is connected', known(true, false, { state: 'connected' }), false],
    ['it is closed', known(true, false, { state: 'disconnected' }), false],
    ['the list has no such connection', known(true, false), false],
    ['the window has no list', undefined, false],
  ])('when %s: %#', (_what, list, coming) => {
    expect(connectionComing(route, list)).toBe(coming);
  });
});

describe('the trees of other plugins in the owner’s sidebar', () => {
  // A plugin whose manifest declares one page at the point.
  const alone: ExtensionSource = {
    id: 'alpha-tools',
    generation: 'alpha-generation',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'alpha-tools',
      points: [],
      offers: [{ ...protocol, id: 'manager', label: 'Probe', requests: [] }],
      bindings: [{ offer: 'manager', target }],
    }),
  };
  const own: ExtensionSource = {
    ...ownerSource,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: owner,
      points: [pointRow],
      offers: [{ ...protocol, id: 'own', label: 'Own view', requests: [] }],
      bindings: [{ offer: 'own', target }],
    }),
  };
  const paned = {
    ...contribution,
    sidebar: {
      ...contribution.sidebar,
      panes: [
        {
          id: 'releases',
          title: 'Releases',
          icon: 'file-text' as const,
          nodes: [{ id: 'release', label: 'A release', icon: 'box' as const, page: 'deployments' }],
        },
      ],
    },
  };
  const before = (a: Element, b: Element) =>
    (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;

  it('gives each a tree of its own, closed, in the order of their names, between the owner’s entries and its other trees', async () => {
    await workspace({ owner: paned, others: [alone], documents: [saved('T', [list])] });
    const single = await screen.findByRole('button', { name: 'alpha-tools' });
    const releases = head('Releases');
    expect(before(item('Deployments'), single)).toBe(true);
    expect(before(single, head(peer))).toBe(true);
    expect(before(head(peer), releases)).toBe(true);
    expect(head(peer)).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('treeitem', { name: 'Tool Manager' })).toBeNull();
    // Nothing of another plugin stands in the owner's tree, and there is no group for what it does not hold itself.
    expect(screen.queryByRole('treeitem', { name: 'Extensions' })).toBeNull();
  });

  it('keeps the owner’s own entries in its own tree', async () => {
    await workspace({ owned: own, documents: [saved('T', [list])] });
    await screen.findByRole('button', { name: peer });
    fireEvent.click(item('Extensions'));
    expect(item('Own view')).toBeVisible();
    expect(screen.queryByRole('treeitem', { name: 'Tool Manager' })).toBeNull();
  });

  it('shows a plugin with one page as one row, which opens it and titles the tab with the page and whose it is', async () => {
    const { tabs } = await workspace({ others: [alone], documents: [saved('T', [list])] });
    // The module of a plugin with one view: exactly the name its manifest declares.
    readRole.mockReturnValue(
      Object.assign(
        Promise.resolve(`System.register(['react/jsx-runtime'],function(ex){var jsx;return {setters:[function(m){jsx=m.jsx;}],execute:function(){
      ex('manager',function Probe(){return jsx('p',{children:'Probe Body'});});
    }};});`),
        { cancel: async () => undefined },
      ),
    );
    const row = await screen.findByRole('button', { name: 'alpha-tools' });
    expect(row).not.toHaveAttribute('aria-expanded');
    fireEvent.click(row);
    expect(await screen.findByText('Probe Body')).toBeVisible();
    expect(tabs.getSnapshot().tabs.T?.face.title).toBe('Probe · alpha-tools');
    expect(row).toHaveAttribute('aria-current', 'page');
  });

  it('names no group that the person does not see where a page of one fails', async () => {
    await workspace({ others: [alone], documents: [saved('T', [list])] });
    // The module exports more than the manifest of this plugin declares, so it is refused.
    fireEvent.click(await screen.findByRole('button', { name: 'alpha-tools' }));
    expect(
      await screen.findByText(
        'alpha-tools › Probe failed in inventory: Its views module is not valid.',
        { exact: false },
      ),
    ).toBeVisible();
  });

  it('opens the tree whose page is on screen', async () => {
    await workspace({ documents: [saved('T', [list, view()])] });
    expect(
      await screen.findByRole('treeitem', { name: 'Tool Manager', selected: true }),
    ).toBeVisible();
    expect(head(peer)).toHaveAttribute('aria-expanded', 'true');
  });

  it('puts a plugin that comes after the sidebar was drawn at the very end, so that nothing moves', async () => {
    const { authority } = await workspace({
      peerPending: true,
      owner: paned,
      others: [alone],
      documents: [saved('T', [list])],
    });
    const single = await screen.findByRole('button', { name: 'alpha-tools' });
    await act(async () => authority.replaceSources([ownerSource, alone, peerSource]));
    const late = await screen.findByRole('button', { name: peer });
    expect(before(single, head('Releases'))).toBe(true);
    expect(before(head('Releases'), late)).toBe(true);
  });

  it('tells apart by its ID a plugin that is called what another, the owner or one of its trees is called', async () => {
    const named = (id: string, name: string): ExtensionSource => ({
      id,
      name,
      generation: `${id}-generation`,
      ordinaryReady: false,
      manifest: JSON.stringify({
        schemaVersion: 2,
        id,
        points: [],
        offers: [{ ...protocol, id: 'manager', label: 'Probe', requests: [] }],
        bindings: [{ offer: 'manager', target }],
      }),
    });
    const { tabs } = await workspace({
      owner: paned,
      roles: [],
      others: [
        named('one', 'Twin'),
        named('two', 'Twin'),
        named('three', 'Inventory'),
        named('four', 'Releases'),
        named('five', 'Solo'),
      ],
      documents: [saved('T', [list])],
    });
    const note = async (row: string) => screen.findByRole('region', { name: row });
    expect(await note('Twin one')).toBeVisible();
    expect(await note('Twin two')).toBeVisible();
    expect(await note('Inventory three')).toBeVisible();
    expect(await note('Releases four')).toBeVisible();
    expect(await note('Solo')).toBeVisible();
    fireEvent.click(within(await note('Twin two')).getByRole('button', { name: 'Twin' }));
    await waitFor(() => {
      expect(tabs.getSnapshot().tabs.T?.face.title).toBe('Probe · Twin (two)');
    });
  });

  it('keeps the name, the mark and the note of a tree in every frame while its plugin is updated', async () => {
    const image = '/_/plugins/zz-tools/icon?v=1';
    // Its name sorts first and its ID last: a tree that fell back to its ID would move.
    const made = (id: string, name: string, generation = 'first'): ExtensionSource => ({
      id,
      name,
      generation,
      ordinaryReady: false,
      ...(id === 'zz-tools' ? { mark: { image } } : {}),
      manifest: JSON.stringify({
        schemaVersion: 2,
        id,
        points: [],
        offers: [{ ...protocol, id: 'manager', label: 'Probe', requests: [] }],
        bindings: [{ offer: 'manager', target }],
      }),
    });
    const others = [made('zz-tools', 'Aaa Tools'), made('mm', 'Twin'), made('nn', 'Twin')];
    const { authority } = await workspace({ roles: [], others, documents: [saved('T', [list])] });
    await screen.findByRole('region', { name: 'Twin nn' });
    const read = () =>
      [...document.querySelectorAll('[data-ov-part="pane"]')]
        .map(
          (pane) =>
            `${
              pane
                .getAttribute('aria-labelledby')
                ?.split(' ')
                .map((id) => document.getElementById(id)?.textContent)
                .join(' ') ?? ''
            } ${pane.querySelector('h2 img')?.getAttribute('src') ?? ''}`,
        )
        .join('|');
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
    for (const id of ['zz-tools', 'mm']) {
      act(() => {
        authority.setUpdating(id, true);
        authority.retireSource(id);
        authority.setListed([owner]);
      });
      await act(async () =>
        authority.replaceSources([
          ownerSource,
          peerWith([]),
          ...others.map((one) => (one.id === id ? made(one.id, one.name!, 'second') : one)),
        ]),
      );
      act(() => {
        authority.setUpdating(id, false);
      });
    }

    observer.disconnect();
    expect([...frames]).toEqual([expect.stringContaining(`Aaa Tools ${image}`)]);
  });

  it('remembers no stack for a sidebar that has no connection: the next plugin’s is not drawn as one', async () => {
    const authority = new ExtensionAuthority();
    await authority.replaceSources([ownerSource, peerSource]);
    const entry = (id: string): PluginEntry => ({
      id,
      name: id,
      generation: 'owner-generation',
      phase: 'ready',
      contribution,
    });
    const visit = {};
    const { result, rerender } = renderHook(
      ({ shown }) => useSidebarMount(authority, shown, undefined, undefined, undefined, visit),
      { initialProps: { shown: entry(owner) } },
    );
    expect(result.current.trees.stacked).toBe(true);
    rerender({ shown: entry('other') });
    expect(result.current.trees.stacked).toBe(false);
  });
});

describe('what a view says its tab shows (`useViewTitle`)', () => {
  // A view whose words a person moves by a press, as a view that has places of its own does.
  const titled = `System.register(['react/jsx-runtime','react','@omniviewdev/runtime/ui/v2'],function(ex){var jsx,jsxs,React,runtime;return {setters:[function(m){jsx=m.jsx;jsxs=m.jsxs;},function(m){React=m;},function(m){runtime=m;}],execute:function(){
    var west={plugin:'inventory',connection:'west',reference:{address:{provider:'acme',type:'acme:deployments',id:'gateway',scope:[]}}};
    ex('manager',function Manager(){
      var held=React.useState(undefined);
      runtime.useViewTitle(held[0]);
      var press=function(label,title){return jsx('button',{onClick:function(){held[1](title);},children:label},label);};
      return jsxs('div',{children:[press('words',{words:'  Spot\\n nodes '}),press('object',{resource:west}),press('elsewhere',{resource:Object.assign({},west,{connection:'east'})}),press('theirs',{resource:Object.assign({},west,{plugin:'peer-tools'})}),press('sentence',{resource:Object.assign({},west,{reference:{address:Object.assign({},west.reference.address,{id:'Sign in again'})}})}),press('long',{words:'x'.repeat(500)}),press('none',null),press('nonsense',{words:7})]});
    });
    ex('audit',function Audit(){return jsx('p',{children:'Audit Body'});});
  }};});`;
  // A view that says nothing of its own at home, and has a part with a title of its own.
  const parted = `System.register(['react/jsx-runtime','react','@omniviewdev/runtime/ui/v2'],function(ex){var jsx,jsxs,React,runtime;return {setters:[function(m){jsx=m.jsx;jsxs=m.jsxs;},function(m){React=m;},function(m){runtime=m;}],execute:function(){
    function Part(){runtime.useViewTitle({words:'Part'});return jsx('p',{children:'the part'});}
    ex('manager',function Manager(){
      var held=React.useState(false);
      runtime.useViewTitle(null);
      return jsxs('div',{children:[jsx('button',{onClick:function(){held[1](true);},children:'open'}),jsx('button',{onClick:function(){held[1](false);},children:'close'}),held[0]?jsx(Part,{}):null]});
    });
    ex('audit',function Audit(){return jsx('p',{children:'Audit Body'});});
  }};});`;
  const mapped = {
    ...contribution,
    palette: {
      resourceTarget: (address: { id: string }) => ({
        page: 'deployment',
        params: { name: address.id },
      }),
    },
  };
  const title = (tabs: TabsStore) => tabs.getSnapshot().tabs.T?.face.title;

  it('titles the tab with an object and its kind, or with words before whose view it is, and takes neither a kind nor whose from the view', async () => {
    readRole.mockReturnValue(
      Object.assign(Promise.resolve(titled), { cancel: async () => undefined }),
    );
    const { tabs } = await workspace({ owner: mapped, documents: [saved('T', [list, view()])] });
    const press = async (name: string) => {
      fireEvent.click(await screen.findByRole('button', { name }));
      // The window passes a view's words on no more often than every quarter of a second.
      await act(async () => new Promise((resolve) => setTimeout(resolve, 300)));
    };

    await press('words');
    expect(title(tabs)).toBe(`Spot nodes · ${peer}`);
    // The path says the place as before.
    expect(tabs.getSnapshot().tabs.T.face.path.map((c) => c.label)).toEqual([
      'Inventory',
      'West cluster',
      peer,
      'Tool Manager',
    ]);
    await press('object');
    expect(title(tabs)).toBe('gateway · Deployment');
    await press('elsewhere');
    expect(title(tabs)).toBe('gateway · Deployment');
    await press('theirs');
    expect(title(tabs)).toBe('gateway · Deployment');
    await press('sentence');
    expect(title(tabs)).toBe(`Sign in again · Deployment · ${peer}`);
    await press('object');
    await press('nonsense');
    expect(title(tabs)).toBe('gateway · Deployment');
    await press('long');
    expect(title(tabs)).toBe(`${'x'.repeat(79)}… · ${peer}`);
    await press('none');
    expect(title(tabs)).toBe(`Tool Manager · ${peer}`);
  });

  it('keeps the title while nobody sees the view, whose parts seem to go then, and hears it again as it is seen', async () => {
    readRole.mockReturnValue(
      Object.assign(Promise.resolve(titled), { cancel: async () => undefined }),
    );
    const { tabs } = await workspace({
      owner: mapped,
      documents: [saved('T', [list, view()]), saved('peer', [standalone])],
    });
    const settle = async () => act(async () => new Promise((resolve) => setTimeout(resolve, 300)));
    const press = async (name: string) => {
      fireEvent.click(await screen.findByRole('button', { name }));
      await settle();
    };

    const see = async (hidden: boolean) => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
      act(() => {
        document.dispatchEvent(new Event('visibilitychange'));
      });
      await settle();
    };

    await press('words');

    try {
      await see(true);
      expect(title(tabs)).toBe(`Spot nodes · ${peer}`);
      await see(false);
      expect(title(tabs)).toBe(`Spot nodes · ${peer}`);
    } finally {
      Reflect.deleteProperty(document, 'hidden');
    }

    act(() => {
      tabs.activate('peer');
    });
    await settle();
    expect(title(tabs)).toBe(`Spot nodes · ${peer}`);
    act(() => {
      tabs.activate('T');
    });
    await settle();
    expect(title(tabs)).toBe(`Spot nodes · ${peer}`);
    // The view that came back still says what it shows.
    await press('object');
    expect(title(tabs)).toBe('gateway · Deployment');
  });

  it('says it again before the view is drawn when the window opens again, and nothing of it on the next page', async () => {
    readRole.mockReturnValue(
      Object.assign(Promise.resolve(titled), { cancel: async () => undefined }),
    );
    const kept: PersistedTab = { ...saved('T', [list, view()]), said: { name: '\u202eSpot\n' } };
    const { tabs } = await workspace({ documents: [kept] });
    await screen.findByRole('button', { name: 'words' });
    expect(title(tabs)).toBe(`Spot · ${peer}`);
    act(() => {
      tabs.back('T');
    });
    expect(title(tabs)).not.toContain('Spot');
  });

  it('keeps the title while a build in development is replaced in place, with no “starting” between', async () => {
    const always = `System.register(['react/jsx-runtime','@omniviewdev/runtime/ui/v2'],function(ex){var jsx,runtime;return {setters:[function(m){jsx=m.jsx;},function(m){runtime=m;}],execute:function(){
      ex('manager',function Manager(){runtime.useViewTitle({words:'Spot'});return jsx('p',{children:'Spot Body'});});
      ex('audit',function Audit(){return jsx('p',{children:'Audit Body'});});
    }};});`;
    readRole.mockReturnValue(
      Object.assign(Promise.resolve(always), { cancel: async () => undefined }),
    );
    const { tabs, authority } = await workspace({ documents: [saved('T', [list, view()])] });
    await screen.findByText('Spot Body');
    await waitFor(() => {
      expect(title(tabs)).toBe(`Spot · ${peer}`);
    });
    const titles = new Set<string>();
    const stop = tabs.subscribe(() => {
      titles.add(title(tabs) ?? '');
    });
    // The new build is slow to be read, as it is from the disk: the view is away with nothing that says so.
    readRole.mockReturnValue(
      Object.assign(
        new Promise((resolve) => {
          setTimeout(() => {
            resolve(always);
          }, 200);
        }),
        { cancel: async () => undefined },
      ),
    );
    await act(async () =>
      authority.replaceSources([
        ownerSource,
        { ...peerSource, generation: 'saved-again', dev: true },
      ]),
    );
    await act(async () => new Promise((resolve) => setTimeout(resolve, 600)));
    stop();
    await screen.findByText('Spot Body');
    expect([...titles].filter((one) => one !== `Spot · ${peer}`)).toEqual([]);
  });

  it('gives up what a part of the view said when the part goes, and what was said before the view was drawn when nothing in it calls', async () => {
    readRole.mockReturnValue(
      Object.assign(Promise.resolve(parted), { cancel: async () => undefined }),
    );
    const { tabs, authority } = await workspace({ documents: [saved('T', [list, view()])] });
    const press = async (name: string) => {
      fireEvent.click(await screen.findByRole('button', { name }));
      await act(async () => new Promise((resolve) => setTimeout(resolve, 300)));
    };

    await press('open');
    expect(title(tabs)).toBe(`Part · ${peer}`);
    await press('close');
    expect(title(tabs)).toBe(`Tool Manager · ${peer}`);
    await press('open');
    // An update that starts at a home where nothing calls.
    readRole.mockReturnValue(
      Object.assign(Promise.resolve(moduleText), { cancel: async () => undefined }),
    );
    act(() => {
      authority.setUpdating(peer, true);
      authority.retireSource(peer);
      authority.setListed([owner]);
    });
    await act(async () => new Promise((resolve) => setTimeout(resolve, 300)));
    expect(title(tabs)).toBe(`Part · ${peer}`);
    await act(async () =>
      authority.replaceSources([ownerSource, { ...peerSource, generation: 'peer-updated' }]),
    );
    act(() => {
      authority.setUpdating(peer, false);
    });
    await screen.findByText(managerBody);
    await waitFor(() => {
      expect(title(tabs)).toBe(`Tool Manager · ${peer}`);
    });
  });

  it('keeps its title and mark while its plugin is updated, and gives them up where the plugin does not come back', async () => {
    const { tabs, authority } = await workspace({
      mark: { image: '/_/plugins/peer-tools/icon?v=1' },
      documents: [saved('T', [list, view()])],
    });
    await screen.findByText(managerBody);
    const face = tabs.getSnapshot().tabs.T.face;
    act(() => {
      authority.setUpdating(peer, true);
      authority.retireSource(peer);
      authority.setListed([owner]);
    });
    await act(async () => Promise.resolve());
    expect(tabs.getSnapshot().tabs.T.face).toBe(face);
    act(() => {
      authority.setUpdating(peer, false);
    });
    await waitFor(() => {
      expect(title(tabs)).toBe('View unavailable');
    });
  });
});
