import { afterEach, describe, expect, it, vi } from 'vitest';
import type { CustomPageV1, PageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { createTabsStore } from '../../../shell';
import { createTabContextStore } from '../../../shell/core/context';
import { boot } from '../../../shell/core/panel/testing';
import type { TabRoute } from '../../../shell/core/tabs';
import { acme } from '../../testing';
import type { HostConnection } from '../../../shell/connections/types';
import { createPageContext } from '../context/context';
import { connection, connectionStore, pluginSource } from '../home/homeTesting';
import type { PluginEntry } from '../../loader/pluginStore';
import type * as SidebarMount from '../pages/sidebarMount';
import { sidebarScope } from '../pages/sidebarMount';
import { createActionHost } from './host';

// The connection the action host leases for the page on screen, and so the connection its actions are listed and run in, through the window's real stores: the tabs, the plugins and the connections. Each row is a state of the window; the answer is the
// connection whose lease the foreground holds (`visit` of the page on screen answers only for it), or none. The plugin is invented (Acme, and Tools for a workspace of no connection).

// The rule's own computation, counted: the real function, called through a spy.
vi.mock('../pages/sidebarMount', async (importOriginal) => {
  const real = await importOriginal<typeof SidebarMount>();
  return { ...real, sidebarScope: vi.fn(real.sidebarScope) };
});

const Body: CustomPageV1['Body'] = () => null;
const detail = {
  kind: 'detail',
  definition: {
    kind: 'Widget',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
} as unknown as PageV1;
const ready = (
  id: string,
  contribution = acme({
    pages: {
      ...acme().pages,
      widget: detail,
      lobby: { kind: 'custom', scope: 'plugin', title: 'Lobby', icon: 'box', Body },
    },
  }),
): PluginEntry => ({ id, name: id, phase: 'ready', generation: 'first', contribution });
const acmeEntry = ready('acme');
const tools = ready(
  'tools',
  acme({
    pages: { board: { kind: 'custom', scope: 'plugin', title: 'Board', icon: 'box', Body } },
    home: 'board',
  }),
);
const north = connection('acme', 'north', 'North');
const south = connection('acme', 'south', 'South');
const page = (contribution: string, connectionKey?: string, plugin = 'acme'): TabRoute => ({
  plugin,
  contribution,
  params: connectionKey === undefined ? {} : { connection: connectionKey },
});
const view = (connectionKey?: string): TabRoute => ({
  kind: 'extension-view',
  plugin: 'acme',
  point: 'sidebar',
  offer: 'peer/manager',
  connection: connectionKey,
});

const stops: Array<() => void> = [];
afterEach(() => {
  for (const stop of stops.splice(0).reverse()) {
    stop();
  }
});

type Known = {
  readonly connections: readonly HostConnection[];
  readonly loaded?: boolean;
  readonly failed?: boolean;
};

/** A window as `createHost` makes it: the tabs, the plugins, the connections, and the action host over them, attached. */
function windowOf(entries: readonly PluginEntry[], known: Known) {
  const plugins = pluginSource(entries);
  const connections = connectionStore(known.connections, {
    ...(known.loaded === undefined ? {} : { loaded: known.loaded }),
    ...(known.failed === undefined ? {} : { failed: known.failed }),
  });
  const tabs = createTabsStore({
    contributions: {
      describe: () => undefined,
      describeView: (route) => ({ title: 'View', path: [route.plugin] }),
      availability: () => ({ state: 'available' }),
    },
  });
  // The window's facts of the page on screen come first: the action host reads them, as `createHost` makes them.
  const { facts } = createPageContext({
    tabs,
    plugins,
    connections,
    scopes: undefined,
    parts: createTabContextStore(),
    panel: boot().store,
    actions: () => undefined,
  });
  const actions = createActionHost({ plugins, connections, tabs, facts, load: async () => [] });
  stops.push(actions.attach());
  const open = (route: TabRoute): string => {
    tabs.open({ route }, { how: 'new' });
    return tabs.getSnapshot().active ?? '';
  };

  /** The place of a tab as its page holds it, in the connection `key`: `visit` answers for the page on screen in the connection the foreground leased, and for nothing else. */
  const place = (tabId: string, key: string) => {
    const { location } = tabs.getSnapshot().tabs[tabId];
    const entry = plugins.getSnapshot().find((one) => one.id === location.route.plugin);
    return entry?.phase === 'ready' ? { entry, location, tabId, connection: key } : undefined;
  };

  /** The connection the foreground holds a lease of, for the tab on screen: none for no tab, a page that leases none, or no foreground. */
  const leased = (): string | undefined => {
    const { active } = tabs.getSnapshot();
    return active === null
      ? undefined
      : ['north', 'south', 'west', 'main'].find((key) => {
          const at = place(active, key);
          return at !== undefined && actions.visit(at) !== undefined;
        });
  };

  return { plugins, connections, tabs, actions, open, place, leased };
}

type Row = {
  readonly name: string;
  readonly entries?: readonly PluginEntry[];
  readonly route: TabRoute;
  readonly known: Known;
  readonly leased: string | undefined;
};

const table: readonly Row[] = [
  {
    name: 'a route that names a connection of a list of two',
    route: page('widgets', 'north'),
    known: { connections: [north, south] },
    leased: 'north',
  },
  {
    name: 'a route that names none, with one connection',
    route: page('widgets'),
    known: { connections: [north] },
    leased: 'north',
  },
  {
    name: 'a detail route that names none, with one connection',
    route: page('widget'),
    known: { connections: [north] },
    leased: 'north',
  },
  {
    name: 'a route that names none, with two',
    route: page('widgets'),
    known: { connections: [north, south] },
    leased: undefined,
  },
  {
    name: 'a route that names none, with none',
    route: page('widgets'),
    known: { connections: [] },
    leased: undefined,
  },
  {
    name: 'a route that names a connection that is not listed',
    route: page('widgets', 'west'),
    known: { connections: [north] },
    leased: undefined,
  },
  {
    name: 'a route that names a connection that is not connected',
    route: page('widgets', 'north'),
    known: { connections: [connection('acme', 'north', 'North', 'disconnected')] },
    leased: undefined,
  },
  {
    name: 'a list that is not read yet',
    route: page('widgets', 'north'),
    known: { connections: [], loaded: false },
    leased: undefined,
  },
  {
    name: 'a list whose first read failed',
    route: page('widgets', 'north'),
    known: { connections: [], failed: true },
    leased: undefined,
  },
  {
    name: 'a list that failed after one that worked',
    route: page('widgets', 'north'),
    known: { connections: [north], failed: true },
    leased: undefined,
  },
  {
    name: 'a connection that is busy',
    route: page('widgets', 'north'),
    known: {
      connections: [connection('acme', 'north', 'North', 'connected', { busy: 'checking' })],
    },
    leased: undefined,
  },
  {
    name: 'a page of no connection, with one connection to read it in',
    route: page('lobby'),
    known: { connections: [north] },
    leased: undefined,
  },
  {
    name: 'an unscoped workspace',
    entries: [tools],
    route: page('board', undefined, 'tools'),
    known: { connections: [connection('tools', 'main', 'Main')] },
    leased: undefined,
  },
  {
    name: 'an extension view that names a connection',
    route: view('north'),
    known: { connections: [north, south] },
    leased: 'north',
  },
  {
    name: 'an extension view that names none, with one connection',
    route: view(),
    known: { connections: [north] },
    leased: undefined,
  },
  {
    name: 'a page of a plugin that is not ready',
    entries: [{ id: 'acme', name: 'Acme', phase: 'loading' }],
    route: page('widgets', 'north'),
    known: { connections: [north] },
    leased: undefined,
  },
  {
    name: 'a page of the host that names a connection',
    route: page('graph', 'north', 'host'),
    known: { connections: [north] },
    leased: undefined,
  },
];

describe('the connection the action host leases for the page on screen', () => {
  it.each(table)('is the one the window proves, for $name', ({ entries, route, known, leased }) => {
    const win = windowOf(entries ?? [acmeEntry], known);
    win.open(route);
    expect(
      win.tabs.getSnapshot().tabs[win.tabs.getSnapshot().active ?? '']?.location.route,
    ).toEqual(route);
    expect(win.leased()).toBe(leased);
  });

  it('is none while no tab is on screen', () => {
    const win = windowOf([acmeEntry], { connections: [north] });
    const tab = win.open(page('widgets', 'north'));
    win.tabs.close(tab);
    expect(win.tabs.getSnapshot().active).toBeNull();
    expect(win.leased()).toBeUndefined();
  });

  it("is the tab on screen's, never a tab in the background", () => {
    const win = windowOf([acmeEntry], { connections: [north, south] });
    const behind = win.open(page('widgets', 'north'));
    const front = win.open(page('widgets', 'south'));
    expect(win.leased()).toBe('south');
    const held = win.place(behind, 'north');
    expect(held && win.actions.visit(held)).toBeUndefined();
    win.tabs.activate(behind);
    expect(win.leased()).toBe('north');
    const left = win.place(front, 'south');
    expect(left && win.actions.visit(left)).toBeUndefined();
  });

  it('follows a tab to its new place at once: the page it left (held on screen while the next loads) holds no visit', () => {
    const win = windowOf([acmeEntry], { connections: [north, south] });
    const tab = win.open(page('widgets', 'north'));
    const before = win.place(tab, 'north');
    win.tabs.navigate(tab, { route: page('gadgets', 'south') });
    expect(win.leased()).toBe('south');
    expect(before && win.actions.visit(before)).toBeUndefined();
  });

  it('is let go of when the connection is removed, and kept when it is renamed', () => {
    const win = windowOf([acmeEntry], { connections: [north, south] });
    win.open(page('widgets', 'north'));
    win.connections.set({ connections: [{ ...north, name: 'Northern' }, south] });
    expect(win.leased()).toBe('north');
    win.connections.set({ connections: [south] });
    expect(win.leased()).toBeUndefined();
  });

  it('works the connection of the page on screen out once for each state of the window, however often it is asked, and listens to each store once', () => {
    const win = windowOf([acmeEntry], { connections: [north, south] });
    const counted = { tabs: 0, plugins: 0, connections: 0 };
    for (const name of ['tabs', 'plugins', 'connections'] as const) {
      const store = win[name];
      const subscribe = store.subscribe.bind(store);
      vi.spyOn(store, 'subscribe').mockImplementation((listener: () => void) => {
        counted[name] += 1;
        return subscribe(listener);
      });
    }

    win.open(page('widgets', 'north'));
    vi.mocked(sidebarScope).mockClear();
    for (let asked = 0; asked < 5; asked += 1) {
      expect(win.leased()).toBe('north');
    }

    // A change of the list that leaves the page's connection as it was is one new state: it is worked out once.
    win.connections.set({ connections: [north, { ...south, name: 'Southern' }] });
    for (let asked = 0; asked < 5; asked += 1) {
      expect(win.leased()).toBe('north');
    }

    expect(vi.mocked(sidebarScope)).toHaveBeenCalledTimes(1);
    // The stores were listened to when the host was attached; asking for the page on screen listens to none of them again.
    expect(counted).toEqual({ tabs: 0, plugins: 0, connections: 0 });
  });
});
