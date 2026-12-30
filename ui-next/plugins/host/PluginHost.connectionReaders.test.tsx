import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { Profiler } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import type {
  ContextV1,
  CustomPageV1,
  DetailPageV1,
  ListPageViewV1,
  ScopeDimensionV1,
  ShellScopeFace,
} from '@omniviewdev/runtime/ui/pages/v1';
import type { TabsStore } from '../../shell';
import type { TabRoute } from '../../shell/core/tabs';
import { acme, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
import * as hostActions from './actions/host';
import type { ConnectionsApi, StateRecord } from './connections/api';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { HOME_ROUTE } from '../../shell/hostPages';
import * as palette from './palette/palette';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import type { ObservedRankingContext } from './palette/resourceSearch';
import { NO_ROUTE } from './pages/route';
import { createScopeValues, loadScopes } from './scopes';
import { zones } from './scopes/testing';

// The readers of the connection of the page on screen, through the real window: the search's ranking context (the plugin, the connection and the one scope the search sends), the window's scope control (drawn for the connection the page is read in) and the
// action host (the connection it leases and runs actions in). Each state of the window below is one the connection rules answer differently in: a route that names a connection or none, a list of one or two, a list not read yet or failed, a connection
// removed or renamed, a page of no connection, a detail page whose identity names its scope, an extension view, a page of the host, a plugin whose id is the host's, a tab in the background, a tab whose navigation is held, a plugin that is not ready,
// no tab. The plugin is invented (Acme).

const nativeActions = vi.hoisted(() => ({
  GetActions: vi.fn(),
  Features: vi.fn(async () => ({ traits: [] })),
  GetHostActions: async () => ({ revision: 0, actions: [] }),
  callHostAction: vi.fn(
    async (_call: { readonly pluginID: string; readonly request: unknown }) => ({ kind: 'null' }),
  ),
  withHostActionConnectionReady: async (
    _plugin: string,
    _route: unknown,
    dispatch: () => Promise<unknown>,
  ) => dispatch(),
  watchHostActionReadiness: () => () => undefined,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  ...nativeActions,
}));

// jsdom has no modal dialog: a stand-in that opens the element, as the attribute does (the action's result is shown in one).
const dialog = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
dialog.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

/** The one action of each connection: a read, listed in the connection's own catalog. */
const check: ActionDescriptor = {
  id: 'check',
  label: 'Check',
  description: '',
  icon: '',
  scope: 'connection',
  streaming: false,
  effect: 'read',
};

const racks: ScopeDimensionV1 = {
  dimension: 'rack',
  label: 'Racks',
  icon: 'layers',
  words: { all: 'All racks', other: 'racks', search: 'Search racks', empty: 'No racks' },
};
const Body: CustomPageV1['Body'] = () => null;
const detail = (facets: readonly string[]): DetailPageV1 => ({
  kind: 'detail',
  resourceType: 'type:acme/widgets',
  definition: {
    kind: 'Widget',
    tile: { icon: 'box' },
    identity: { name: 'name', facets: [...facets] },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: () => ({
    source: {
      state: { kind: 'loading' },
      view: undefined,
      refreshing: false,
      refresh: async () => undefined,
    },
  }),
});
/** The lane a list publishes: its connection, and the face of the zone dimension, which the window draws as its control for the connection the page is read in. */
const laneOf = (context: ContextV1): readonly ShellScopeFace[] => [
  {
    label: 'Connection',
    icon: 'server',
    text: context.route.connection ?? 'none',
    role: 'connection',
  },
  { label: 'Zones', icon: 'layers', text: 'plugin says all', dimension: 'zone' },
];
const listOf = (title: string, ready: boolean) =>
  widgetPage(title, (context): ListPageViewV1<Widget> => ({
    frame: { tab: { title, icon: 'box' }, path: ['Acme', title], scope: laneOf(context) },
    source: ready
      ? {
          state: { kind: 'ready' },
          rows: WIDGETS,
          complete: true,
          refreshing: false,
          refresh: async () => undefined,
        }
      : {
          state: { kind: 'loading' },
          rows: [],
          complete: false,
          refreshing: false,
          refresh: async () => undefined,
        },
  }));
const contribution = acme({
  scopes: [zones, racks],
  pages: {
    ...acme().pages,
    widgets: listOf('Widgets', true),
    slow: listOf('Slow', false),
    widget: detail(['zone']),
    pair: detail(['zone', 'rack']),
    lobby: { kind: 'custom', scope: 'plugin', title: 'Lobby', icon: 'box', Body },
  },
});
const entryOf = (id: string): PluginEntry => ({
  id,
  name: id === 'acme' ? 'Acme' : id,
  phase: 'ready',
  generation: 'first',
  contribution,
});
const acmeEntry = entryOf('acme');
const NONE: readonly never[] = [];
const NO_SHELLS = { subscribe: () => () => undefined, getSnapshot: () => NONE };

/** The host's connections of `plugin` as the window reads them: connected rows of the given keys, named as given. `pending`: the first read never answers. `failing`: every read fails. */
function listing(
  first: ReadonlyArray<readonly [string, string]>,
  mode: 'answers' | 'pending' | 'failing' = 'answers',
  plugin = 'acme',
) {
  let current = first;
  let answered = 0;
  const heard = new Set<() => void>();
  const api: ConnectionsApi = {
    ...unusedVerbs,
    accept: async () => undefined,
    states: async () => {
      if (mode === 'pending') {
        return new Promise<never>(() => undefined);
      }

      answered += 1;
      if (mode === 'failing') {
        throw new Error('the host cannot list its connections');
      }

      return {
        [plugin]: current.map(([id, name]): StateRecord => ({
          connection: { id, name },
          readiness: 'CONNECTED',
        })),
      };
    },
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: (_plugin, listener) => {
      heard.add(listener);
      return () => {
        heard.delete(listener);
      };
    },
  };
  return {
    api,
    answered: () => answered,
    /** The list is another: the window is told, reads it again, and is drawn for what it read. */
    change: async (next: ReadonlyArray<readonly [string, string]>) => {
      current = next;
      const before = answered;
      act(() => {
        for (const listener of [...heard]) {
          listener();
        }
      });
      await waitFor(() => {
        expect(answered).toBeGreaterThan(before);
      });
      await act(async () => {
        await Promise.resolve();
      });
    },
  };
}

type MountOptions = {
  readonly onRender?: () => void;
  /** `link` opens the window at the Widgets list by a link that names no connection (the window opens it while the plugin has one connection); `session` restores a tab there (a restored tab is not completed). */
  readonly unnamed?: 'link' | 'session';
  /** The id of the plugin. */
  readonly plugin?: string;
};

async function mount(
  connections: ConnectionsApi,
  { onRender, unnamed, plugin = 'acme' }: MountOptions = {},
) {
  const saved = await loadScopes({ read: async () => undefined, write: async () => undefined });
  const entry = entryOf(plugin);
  const plugins = pluginSource([entry]);
  const create = vi.spyOn(palette, 'createHostPalette');
  let actions: hostActions.WindowActionHost | undefined;
  const made = hostActions.createActionHost;
  vi.spyOn(hostActions, 'createActionHost').mockImplementation((deps) => {
    actions = made(deps);
    return actions;
  });
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link:
      unnamed === 'link'
        ? { plugin, page: 'widgets', connection: undefined, params: {} }
        : NO_ROUTE,
    session: unnamed === 'session' ? startedOn([entry]) : undefined,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: NO_SHELLS },
    connections,
    scopes: { saved, values: createScopeValues(async () => []) },
    resourceSearch: {
      search: async () => ({ hits: [], limited: false, nameWordCount: 0 }),
      resolve: async () => undefined,
      changed: () => () => undefined,
    },
  };
  const host = <PluginHost {...props} />;
  render(
    <QueryClientProvider client={new QueryClient()}>
      {onRender === undefined ? (
        host
      ) : (
        <Profiler id="window" onRender={onRender}>
          {host}
        </Profiler>
      )}
    </QueryClientProvider>,
  );
  const deps = create.mock.calls[0]?.[0];
  const read = deps?.resources?.context.read;
  if (deps === undefined || read === undefined || actions === undefined) {
    throw new Error('The window made no palette with a ranking context, or no action host.');
  }

  const tabs: TabsStore = deps.tabs;
  const open = (route: TabRoute): string => {
    act(() => {
      tabs.open({ route }, { how: 'new' });
    });
    return tabs.getSnapshot().active ?? '';
  };

  const held = actions;
  /** The connections the action host lists the connection's action for: the foreground's lease. */
  const leased = (): readonly string[] =>
    held
      .active()
      .filter((item) => item.ref.action === 'check')
      .map((item) => item.ref.target.route.connection);
  return { tabs, plugins, selection: saved.store, read, open, actions: held, leased };
}

const page = (
  contribution: string,
  params: Record<string, string> = {},
  plugin = 'acme',
): TabRoute => ({ plugin, contribution, params });
const ranked = (
  connectionID: string,
  more: Partial<ObservedRankingContext> = {},
  pluginID = 'acme',
): ObservedRankingContext => ({ pluginID, connectionID, ...more });
/** The control the window draws for the zone dimension, by what it says: the choice made in the connection it is drawn for. */
const zoneControl = (value: string) => screen.queryByRole('button', { name: `Zones: ${value}` });

beforeEach(() => {
  nativeActions.GetActions.mockReset().mockImplementation(
    async (_plugin: string, route: { readonly connection: string }, type: string) =>
      type === '' && route.connection !== '' ? [check] : [],
  );
  nativeActions.callHostAction.mockClear();
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the ranking context of the page on screen', () => {
  it('is the connection the page is read in while the list says it is connected, and the one scope it is read in', async () => {
    const connections = listing([['north', 'North']]);
    const { tabs, plugins, selection, read, open } = await mount(connections.api, {
      unnamed: 'link',
    });
    // A route that names none is given the plugin's only connection.
    await waitFor(() => {
      expect(tabs.getSnapshot().tabs[tabs.getSnapshot().active ?? '']?.location.route).toEqual(
        page('widgets', { connection: 'north' }),
      );
    });
    await waitFor(() => {
      expect(read()).toEqual(ranked('north'));
    });
    // A detail route that names none is read in it too, and in the object's own scope.
    open(page('widget', { name: 'turbine', zone: 'outer' }));
    expect(read()).toEqual(ranked('north', { scopeDimension: 'zone', scopeValue: 'outer' }));
    // The tab stays in it when there are two.
    await connections.change([
      ['north', 'North'],
      ['south', 'South'],
    ]);
    expect(read()).toEqual(ranked('north', { scopeDimension: 'zone', scopeValue: 'outer' }));

    const first = open(page('widgets', { connection: 'north' }));
    expect(read()).toEqual(ranked('north'));
    // A page read in no connection.
    open(page('lobby'));
    expect(read()).toBeUndefined();
    // A connection the list does not have.
    open(page('widgets', { connection: 'west' }));
    expect(read()).toBeUndefined();

    // The window's choice of scope, when it is one value of one dimension.
    act(() => {
      selection.set('acme', 'north', zones, ['inner']);
    });
    open(page('widgets', { connection: 'north' }));
    expect(read()).toEqual(ranked('north', { scopeDimension: 'zone', scopeValue: 'inner' }));
    act(() => {
      selection.set('acme', 'north', zones, ['inner', 'outer']);
    });
    expect(read()).toEqual(ranked('north'));
    act(() => {
      selection.set('acme', 'north', zones, ['inner']);
    });

    // A detail page whose identity names one dimension is read in the object's own scope; one that names two is ranked by none, and never by the window's choice.
    open(page('widget', { connection: 'north', name: 'turbine', zone: 'outer' }));
    expect(read()).toEqual(ranked('north', { scopeDimension: 'zone', scopeValue: 'outer' }));
    open(page('pair', { connection: 'north', name: 'turbine', zone: 'outer', rack: 'r1' }));
    expect(read()).toEqual(ranked('north'));

    // An extension view is ranked by the connection its route names and the list proves, and by none when it names none.
    open({
      kind: 'extension-view',
      plugin: 'acme',
      point: 'sidebar',
      offer: 'peer/manager',
      connection: 'south',
    });
    expect(read()).toEqual(ranked('south'));
    open({ kind: 'extension-view', plugin: 'acme', point: 'sidebar', offer: 'peer/manager' });
    expect(read()).toBeUndefined();

    // A page of the host.
    open(HOME_ROUTE);
    expect(read()).toBeUndefined();

    // The tab on screen decides, never one in the background: the first tab is shown again.
    act(() => {
      tabs.activate(first);
    });
    expect(read()).toEqual(ranked('north', { scopeDimension: 'zone', scopeValue: 'inner' }));
    // A connection renamed is the same connection; one removed is not ranked by.
    await connections.change([
      ['north', 'Northern'],
      ['south', 'South'],
    ]);
    expect(read()).toEqual(ranked('north', { scopeDimension: 'zone', scopeValue: 'inner' }));
    await connections.change([['south', 'South']]);
    expect(read()).toBeUndefined();
    await connections.change([['north', 'North']]);
    expect(read()).toBeDefined();

    // A plugin that is not ready.
    act(() => {
      plugins.set([{ id: 'acme', name: 'Acme', phase: 'loading' }]);
    });
    expect(read()).toBeUndefined();
    act(() => {
      plugins.set([acmeEntry]);
    });
    expect(read()).toBeDefined();

    // No tab on screen.
    act(() => {
      for (const id of [...tabs.getSnapshot().order]) {
        tabs.close(id);
      }
    });
    expect(tabs.getSnapshot().active).toBeNull();
    expect(read()).toBeUndefined();
  });

  it('is the connection the route names while the list is not read yet, and none for a route that names none', async () => {
    const { tabs, read, open } = await mount(listing([], 'pending').api, { unnamed: 'session' });
    await waitFor(() => {
      expect(tabs.getSnapshot().tabs[tabs.getSnapshot().active ?? '']?.location.route).toEqual(
        page('widgets'),
      );
    });
    expect(read()).toBeUndefined();
    open(page('widgets', { connection: 'north' }));
    expect(read()).toEqual(ranked('north'));
  });

  it('is none while the list could not be read: a failed list proves no connection', async () => {
    const connections = listing([['north', 'North']], 'failing');
    const { read, open } = await mount(connections.api);
    await waitFor(() => {
      expect(connections.answered()).toBeGreaterThan(0);
    });
    await act(async () => {
      await Promise.resolve();
    });
    open(page('widgets', { connection: 'north' }));
    expect(read()).toBeUndefined();
  });

  it('is the page the tab moved to while the page it left is held on screen', async () => {
    const { tabs, read, open } = await mount(
      listing([
        ['north', 'North'],
        ['south', 'South'],
      ]).api,
    );
    const tab = open(page('widgets', { connection: 'north' }));
    await waitFor(() => {
      expect(read()).toEqual(ranked('north'));
    });
    act(() => {
      tabs.navigate(tab, { route: page('slow', { connection: 'north' }) });
    });
    expect(document.querySelector('[data-holding]')).not.toBeNull();
    expect(read()).toEqual(ranked('north'));
  });

  it("is the plugin's on a page of a plugin whose id is the host's, at a page the host has not registered", async () => {
    const { tabs, read, open } = await mount(listing([['north', 'North']], 'answers', 'host').api, {
      plugin: 'host',
    });
    open(page('widgets', { connection: 'north' }, 'host'));
    expect(tabs.getSnapshot().tabs[tabs.getSnapshot().active ?? '']?.location.route).toEqual(
      page('widgets', { connection: 'north' }, 'host'),
    );
    await waitFor(() => {
      expect(read()).toEqual(ranked('north', {}, 'host'));
    });
  });

  it('is the same object while the page on screen and what it is read in are the same', async () => {
    const connections = listing([
      ['north', 'North'],
      ['south', 'South'],
    ]);
    const { read, open } = await mount(connections.api);
    open(page('widgets', { connection: 'north' }));
    await waitFor(() => {
      expect(read()).toEqual(ranked('north'));
    });
    const held = read();
    expect(read()).toBe(held);
    // A change of the list that changes nothing of the page's connection.
    await connections.change([
      ['north', 'North'],
      ['south', 'Southern'],
    ]);
    expect(read()).toBe(held);
  });
});

// The window's control of the zone dimension is drawn for the connection the page on screen is read in: it says the choice made in that connection (North's is `inner`, South's `outer`), and is not drawn where the page is read in none.
describe('the scope control of the page on screen', () => {
  it('is drawn for the connection the route names, and stays when the plugin has another', async () => {
    const connections = listing([['north', 'North']]);
    const { selection, open } = await mount(connections.api, { unnamed: 'link' });
    act(() => {
      selection.set('acme', 'north', zones, ['inner']);
      selection.set('acme', 'south', zones, ['outer']);
    });
    // The plugin's only connection.
    expect(await screen.findByRole('button', { name: 'Zones: inner' })).toBeInTheDocument();
    // The tab stays in it when there are two.
    await connections.change([
      ['north', 'North'],
      ['south', 'South'],
    ]);
    expect(zoneControl('inner')).toBeInTheDocument();
    // The connection the route names.
    open(page('widgets', { connection: 'south' }));
    expect(await screen.findByRole('button', { name: 'Zones: outer' })).toBeInTheDocument();
    expect(zoneControl('inner')).toBeNull();
    // A connection removed: the page is not read in it any more, so there is nothing to choose in it.
    await connections.change([['north', 'North']]);
    expect(zoneControl('outer')).toBeNull();
    // An extension view draws its own lane, with no control.
    open({
      kind: 'extension-view',
      plugin: 'acme',
      point: 'sidebar',
      offer: 'peer/manager',
      connection: 'north',
    });
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: /^Zones:/ })).toBeNull();
    });
  });

  it('is drawn for the connection the route names while the list could not be read', async () => {
    const connections = listing([], 'failing');
    const { selection, open } = await mount(connections.api);
    await waitFor(() => {
      expect(connections.answered()).toBeGreaterThan(0);
    });
    act(() => {
      selection.set('acme', 'north', zones, ['inner']);
    });
    open(page('widgets', { connection: 'north' }));
    expect(await screen.findByRole('button', { name: 'Zones: inner' })).toBeInTheDocument();
  });
});

describe('the action host, in the real window', () => {
  it('lists and runs an action chosen while a navigation is held against the page on screen, not the page held on screen', async () => {
    const { tabs, actions, leased, open } = await mount(
      listing([
        ['north', 'North'],
        ['south', 'South'],
      ]).api,
    );
    const tab = open(page('widgets', { connection: 'north' }));
    await waitFor(() => {
      expect(leased()).toEqual(['north']);
    });
    act(() => {
      tabs.navigate(tab, { route: page('slow', { connection: 'north' }) });
    });
    // The Widgets page is still on screen, held while Slow loads.
    expect(document.querySelector('[data-holding]')).not.toBeNull();
    await waitFor(() => {
      expect(leased()).toEqual(['north']);
    });
    expect(document.querySelector('[data-holding]')).not.toBeNull();
    const now = actions.active().find((item) => item.ref.action === 'check');
    if (now === undefined) {
      throw new Error("Expected the connection's action of the page on screen");
    }

    await act(async () => {
      await actions.runner.runAction(now);
    });
    expect(nativeActions.callHostAction).toHaveBeenCalledOnce();
    expect(nativeActions.callHostAction.mock.calls[0]?.[0]).toMatchObject({
      pluginID: 'acme',
      request: { route: { connection: 'north' } },
    });
  });

  it("leases the connection of a page of a plugin whose id is the host's, at a page the host has not registered", async () => {
    const { leased, open } = await mount(listing([['north', 'North']], 'answers', 'host').api, {
      plugin: 'host',
    });
    open(page('widgets', { connection: 'north' }, 'host'));
    await waitFor(() => {
      expect(leased()).toEqual(['north']);
    });
  });
});

// The window reads the connection of the page on screen from the window's facts of it; it draws no more often for it than it did when it worked the connection out itself.
describe('the window, as a reader of the connection of the page on screen', () => {
  it('draws as often as it did for a change of tab', async () => {
    const connections = listing([
      ['north', 'North'],
      ['south', 'South'],
    ]);
    let commits = 0;
    const { tabs, read, open } = await mount(connections.api, {
      onRender: () => {
        commits += 1;
      },
    });
    const first = open(page('widgets', { connection: 'north' }));
    open(page('widgets', { connection: 'south' }));
    await waitFor(() => {
      expect(read()).toEqual(ranked('south'));
    });

    commits = 0;
    act(() => {
      tabs.activate(first);
    });
    expect(commits).toBe(3);
  });
});
