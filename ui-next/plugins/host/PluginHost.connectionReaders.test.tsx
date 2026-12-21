import { act, cleanup, render, waitFor } from '@testing-library/react';
import { Profiler } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { CustomPageV1, DetailPageV1, ScopeDimensionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { TabsStore } from '../../shell';
import type { TabRoute } from '../../shell/core/tabs';
import { acme, startedOn } from '../testing';
import type { ConnectionsApi, StateRecord } from './connections/api';
import { pluginSource, unusedVerbs } from './homeTesting';
import { HOME_ROUTE } from './hostPages';
import * as palette from './palette';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import type { ObservedRankingContext } from './resourceSearch';
import { NO_ROUTE } from './route';
import { createScopeValues, loadScopes } from './scopes';
import { zones } from './scopes/testing';

// The search's ranking context through the real window: the plugin, the connection and the one scope of the page on screen, which each search sends to the host. It is a reader of the page on screen and of the connection it is read in, so each state of the
// window below is one the connection rules answer differently in: a route that names a connection or none, a list of one or two, a list not read yet, a connection removed or renamed, a page of no connection, a detail page whose identity names its scope,
// a page of the host, a tab in the background, a plugin that is not ready, no tab. The plugin is invented (Acme).

const racks: ScopeDimensionV1 = { dimension: 'rack', label: 'Racks', icon: 'layers', words: { all: 'All racks', other: 'racks', search: 'Search racks', empty: 'No racks' } };
const Body: CustomPageV1['Body'] = () => null;
const detail = (facets: readonly string[]): DetailPageV1 => ({
  kind: 'detail',
  definition: { kind: 'Widget', tile: { icon: 'box' }, identity: { name: 'name', facets: [...facets] }, tabs: [{ id: 'overview', label: 'Overview' }] },
  usePage: () => ({ source: { state: { kind: 'loading' }, view: undefined, refreshing: false, refresh: async () => undefined } }),
});
const contribution = acme({ scopes: [zones, racks], pages: { ...acme().pages, widget: detail(['zone']), pair: detail(['zone', 'rack']), lobby: { kind: 'custom', scope: 'plugin', title: 'Lobby', icon: 'box', Body } } });
const acmeEntry: PluginEntry = { id: 'acme', name: 'Acme', phase: 'ready', generation: 'first', contribution };
const NONE: readonly never[] = [];
const NO_SHELLS = { subscribe: () => () => undefined, getSnapshot: () => NONE };

/** The host's connections as the window reads them: connected rows of the given keys, named as given. `pending`: the first read never answers. */
function listing(first: ReadonlyArray<readonly [string, string]>, pending = false) {
  let current = first;
  let answered = 0;
  const heard = new Set<() => void>();
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => {
      if (pending) {
        return new Promise<never>(() => undefined);
      }

      answered += 1;
      return { acme: current.map(([id, name]): StateRecord => ({ connection: { id, name }, readiness: 'CONNECTED' })) };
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

/**
 * The window. `unnamed: 'link'` opens it at the Widgets list by a link that names no connection (the window opens it while the plugin has one connection), and `unnamed: 'session'` restores a tab there (a restored tab is not completed): the ways a route that names
 * none comes to be.
 */
async function mount(connections: ConnectionsApi, { onRender, unnamed }: { readonly onRender?: () => void; readonly unnamed?: 'link' | 'session' } = {}) {
  const saved = await loadScopes({ read: async () => undefined, write: async () => undefined });
  const plugins = pluginSource([acmeEntry]);
  const create = vi.spyOn(palette, 'createHostPalette');
  const props: PluginHostProps = {
    plugins, inventory: 'ready', link: unnamed === 'link' ? { plugin: 'acme', page: 'widgets', connection: undefined, params: {} } : NO_ROUTE, session: unnamed === 'session' ? startedOn([acmeEntry]) : undefined, onRetry: vi.fn(), onRetryInventory: vi.fn(), terminals: { shells: NO_SHELLS }, connections,
    scopes: { saved, values: createScopeValues(async () => []) },
    resourceSearch: { search: async () => ({ hits: [], limited: false, nameWordCount: 0 }), resolve: async () => undefined, changed: () => () => undefined },
  };
  const host = <PluginHost {...props} />;
  render(onRender === undefined ? host : <Profiler id="window" onRender={onRender}>{host}</Profiler>);
  const deps = create.mock.calls[0]?.[0];
  const read = deps?.resources?.context.read;
  if (deps === undefined || read === undefined) {
    throw new Error('The window made no palette with a ranking context.');
  }

  const tabs: TabsStore = deps.tabs;
  const open = (route: TabRoute): string => {
    act(() => {
      tabs.open({ route }, { how: 'new' });
    });
    return tabs.getSnapshot().active ?? '';
  };

  return { tabs, plugins, selection: saved.store, read, open };
}

const page = (contribution: string, params: Record<string, string> = {}): TabRoute => ({ plugin: 'acme', contribution, params });
const ranked = (connectionID: string, more: Partial<ObservedRankingContext> = {}): ObservedRankingContext => ({ pluginID: 'acme', connectionID, ...more });

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the ranking context of the page on screen', () => {
  it('is the connection the page is read in while the list says it is connected, and the one scope it is read in', async () => {
    const connections = listing([['north', 'North']]);
    const { tabs, plugins, selection, read, open } = await mount(connections.api, { unnamed: 'link' });
    // A route that names none is read in the plugin's only connection.
    await waitFor(() => {
      expect(tabs.getSnapshot().tabs[tabs.getSnapshot().active ?? '']?.location.route).toEqual(page('widgets'));
    });
    await waitFor(() => {
      expect(read()).toEqual(ranked('north'));
    });
    // With two connections nothing says which.
    await connections.change([['north', 'North'], ['south', 'South']]);
    expect(read()).toBeUndefined();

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

    // A detail page whose identity names one dimension is read in the object's own scope; one that names two is read in none, and never in the window's choice.
    open(page('widget', { connection: 'north', name: 'turbine', zone: 'outer' }));
    expect(read()).toEqual(ranked('north', { scopeDimension: 'zone', scopeValue: 'outer' }));
    open(page('pair', { connection: 'north', name: 'turbine', zone: 'outer', rack: 'r1' }));
    expect(read()).toEqual(ranked('north'));

    // A page of the host.
    open(HOME_ROUTE);
    expect(read()).toBeUndefined();

    // The tab on screen decides, never one in the background: the first tab is shown again.
    act(() => {
      tabs.activate(first);
    });
    expect(read()).toEqual(ranked('north', { scopeDimension: 'zone', scopeValue: 'inner' }));
    // A connection renamed is the same connection; one removed is not ranked by.
    await connections.change([['north', 'Northern'], ['south', 'South']]);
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
    const { tabs, read, open } = await mount(listing([], true).api, { unnamed: 'session' });
    await waitFor(() => {
      expect(tabs.getSnapshot().tabs[tabs.getSnapshot().active ?? '']?.location.route).toEqual(page('widgets'));
    });
    expect(read()).toBeUndefined();
    open(page('widgets', { connection: 'north' }));
    expect(read()).toEqual(ranked('north'));
  });

  it('is the same object while the page on screen and what it is read in are the same', async () => {
    const connections = listing([['north', 'North'], ['south', 'South']]);
    const { read, open } = await mount(connections.api);
    open(page('widgets', { connection: 'north' }));
    await waitFor(() => {
      expect(read()).toEqual(ranked('north'));
    });
    const held = read();
    expect(read()).toBe(held);
    // A change of the list that changes nothing of the page's connection.
    await connections.change([['north', 'North'], ['south', 'Southern']]);
    expect(read()).toBe(held);
  });
});

// The window reads the connection of the page on screen from the window's facts of it; it draws no more often for it than it did when it worked the connection out itself.
describe('the window, as a reader of the connection of the page on screen', () => {
  it('draws as often as it did for a change of tab', async () => {
    const connections = listing([['north', 'North'], ['south', 'South']]);
    let commits = 0;
    const { tabs, read, open } = await mount(connections.api, { onRender: () => {
      commits += 1;
    } });
    const first = open(page('widgets', { connection: 'north' }));
    open(page('widgets', { connection: 'south' }));
    await waitFor(() => {
      expect(read()).toEqual(ranked('south'));
    });

    commits = 0;
    act(() => {
      tabs.activate(first);
    });
    const switched = commits;
    expect(switched).toBe(3);
  });
});
