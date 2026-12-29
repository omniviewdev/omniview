import type { PageLinkTarget } from '@omniviewdev/kit';
import { typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { CONTRIBUTION_EXPORT_V1 } from '@omniviewdev/runtime/ui/testing';
import type { DetailPageV1, FilterListPageV1, PaletteV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme, answering, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
import { HOME_ROUTE } from '../../shell/hostPages';
import { PluginHost, type PluginHostProps } from './PluginHost';
import * as palette from './palette/palette';
import { PluginStore, type PluginEntry } from '../loader/pluginStore';
import type { ObservedResourceTransport } from './palette/resourceSearch';
import { NO_ROUTE } from './pages/route';
import type { Route } from '../../shell';
import { createScopeValues, loadScopes } from './scopes';
import { deferred, zones } from './scopes/testing';

const acmeEntry = { id: 'acme', name: 'Acme', phase: 'ready' as const, contribution: acme() };
const entries: readonly PluginEntry[] = [acmeEntry];
const widgetDetail: DetailPageV1 = {
  kind: 'detail',
  resourceType: typeVisualKey('catalog', 'catalog::v1::Widget'),
  definition: {
    kind: 'Widget',
    tile: { icon: 'box', type: typeVisualKey('catalog', 'catalog::v1::Widget') },
    identity: { name: 'serial', facets: ['area'] },
    list: { page: 'widgets', label: 'Widgets' },
    tabs: [{ id: 'specifications', label: 'Specifications' }],
  },
  usePage: ({ route }) => ({
    source: {
      state: { kind: 'ready' },
      refreshing: false,
      refresh: async () => undefined,
      view: {
        tabs: {
          specifications: {
            kind: 'custom',
            content: `Specifications from ${route.connection ?? ''}`,
          },
        },
      },
    },
  }),
};
const nativeEntry = {
  ...acmeEntry,
  contribution: acme({
    pages: { ...acmeEntry.contribution.pages, 'widget-inspector': widgetDetail },
    palette: {
      resourceTarget: ({ provider, type, id, scope }) =>
        provider === 'catalog' && type === 'catalog::v1::Widget'
          ? {
              page: 'widget-inspector',
              params: {
                serial: id,
                area: scope.find(({ dimension }) => dimension === 'area')?.value ?? '',
              },
            }
          : undefined,
    },
  }),
};

type SearchHit = {
  readonly handle: string;
  readonly name: string;
  readonly tier: string;
  readonly scopeValue: string;
  readonly pluginID: string;
  readonly connectionID: string;
  readonly resourceKey: string;
  readonly id: string;
  readonly addressKey: string;
  readonly kindLabel?: string | undefined;
};
const hit = (handle: string, name: string, tier = 'exact', id = `object-${name}`): SearchHit => ({
  handle,
  name,
  tier,
  scopeValue: 'east',
  pluginID: 'acme',
  connectionID: 'north',
  resourceKey: 'catalog::v1::Widget',
  id,
  addressKey: JSON.stringify([
    'omniview.address.v1',
    'catalog',
    'north',
    'catalog::v1::Widget',
    [['area', 'east']],
    id,
  ]),
});
const resolution = (item: SearchHit) => ({
  ...item,
  route: { connection: item.connectionID },
  reference: {
    address: {
      provider: 'catalog',
      authority: 'north',
      type: item.resourceKey,
      scope: [{ dimension: 'area', value: item.scopeValue }],
      id: item.id,
    },
    incarnation: 'incarnation-1',
  },
});
const searchAnswer = (hits: readonly SearchHit[], limited = false) => ({
  hits,
  limited,
  nameWordCount: 1,
});
const dialog = HTMLDialogElement.prototype;
const nativeShowModal = Object.getOwnPropertyDescriptor(dialog, 'showModal');
beforeAll(() => {
  if (nativeShowModal === undefined) {
    Object.defineProperty(dialog, 'showModal', {
      configurable: true,
      value: function showModal(this: HTMLDialogElement) {
        this.setAttribute('open', '');
      },
    });
  }
});
afterAll(() => {
  if (nativeShowModal === undefined) {
    Reflect.deleteProperty(dialog, 'showModal');
  }
});

/** The host's event, as a test sends it: every listener that is on hears each `emit`. */
function inventoryEvents() {
  const listeners = new Set<() => void>();
  return {
    changed: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    emit: () => {
      for (const listener of [...listeners]) {
        listener();
      }
    },
    listeners: () => listeners.size,
  };
}

type TestTransport = Omit<ObservedResourceTransport, 'changed'> &
  Partial<Pick<ObservedResourceTransport, 'changed'>>;

function mount(
  transport: TestTransport,
  started = false,
  installed: readonly PluginEntry[] | PluginStore = entries,
  scopes?: PluginHostProps['scopes'],
  windows?: PluginHostProps['windows'],
) {
  const create = vi.spyOn(palette, 'createHostPalette');
  const plugins =
    installed instanceof PluginStore
      ? installed
      : { getSnapshot: () => installed, subscribe: () => () => undefined };
  render(
    <PluginHost
      plugins={plugins}
      inventory="ready"
      link={NO_ROUTE}
      onRetry={() => undefined}
      onRetryInventory={() => undefined}
      resourceSearch={{ changed: () => () => undefined, ...transport }}
      session={started ? startedOn(plugins.getSnapshot()) : undefined}
      scopes={scopes}
      windows={windows}
    />,
  );
  const captured = create.mock.results[0]?.value as palette.HostPalette | undefined;
  const deps = create.mock.calls[0]?.[0];
  if (captured === undefined || deps === undefined) {
    throw new Error('The host did not create its palette.');
  }

  return { tabs: deps.tabs, store: captured.store };
}

const input = () => screen.getByRole('combobox');
const enter = () => fireEvent.keyDown(input(), { key: 'Enter' });
const options = () =>
  within(screen.getByRole('listbox', { name: 'Results' })).queryAllByRole('option');
const advance = async (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });

function query(value: string) {
  fireEvent.change(input(), { target: { value } });
}

function show() {
  fireEvent.click(screen.getByRole('button', { name: /^Search/ }));
}

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

it('distinguishes identical resource names by catalog kind, scope, and connection', async () => {
  const scoped = { ...hit('scoped', 'valve', 'exact', 'valve'), kindLabel: 'Control assembly' };
  const otherKind = {
    ...scoped,
    handle: 'different-kind',
    resourceKey: 'catalog::v1::Relay',
    kindLabel: 'Signal relay',
  };
  const otherScope = { ...scoped, handle: 'different-scope', scopeValue: 'west' };
  const otherConnection = { ...scoped, handle: 'different-connection', connectionID: 'south' };
  const unscoped = {
    ...hit('unscoped', 'valve-global', 'prefix'),
    kindLabel: ' ',
    scopeValue: ' ',
    connectionID: 'west',
  };
  mount({
    search: async () => searchAnswer([scoped, otherKind, otherScope, otherConnection, unscoped]),
    resolve: async () => undefined,
  });
  show();
  query('valve');
  await advance(40);

  const scopedRow = screen.getByRole('option', {
    name: 'Resource: valve, Control assembly, east, north',
  });
  expect(within(scopedRow).getByText('Control assembly')).toBeVisible();
  expect(within(scopedRow).getByText('east')).toBeVisible();
  expect(within(scopedRow).getByText('north')).toBeVisible();
  for (const name of [
    'Signal relay, east, north',
    'Control assembly, west, north',
    'Control assembly, east, south',
  ]) {
    expect(screen.getByRole('option', { name: `Resource: valve, ${name}` })).toBeVisible();
  }

  const unscopedRow = screen.getByRole('option', {
    name: 'Resource: valve-global, catalog::v1::Widget, west',
  });
  expect(within(unscopedRow).getByText('catalog::v1::Widget')).toBeVisible();
});

describe('observed resources through the host palette', () => {
  const band = () => screen.getByRole('dialog').querySelector('[data-palette-part="band"]');

  it('keeps the status band empty through successive observed searches, even at the local search limit', async () => {
    const search = vi.fn<ObservedResourceTransport['search']>(async (text) =>
      searchAnswer([hit(text, text)], text === 'pum'),
    );
    mount({ search, resolve: async () => undefined });
    show();
    expect(band()).toBeEmptyDOMElement();

    for (const text of ['pu', 'pum', 'pump']) {
      query(text);
      expect(band()).toBeEmptyDOMElement();
      await advance(40);
      expect(screen.getByRole('option', { name: new RegExp(`^Resource: ${text},`) })).toBeVisible();
      expect(band()).toBeEmptyDOMElement();
    }
  });

  it('keeps the band quiet for a delayed observed search and keeps a real failure retryable', async () => {
    const late = deferred<unknown>();
    const search = vi
      .fn<ObservedResourceTransport['search']>(async () => searchAnswer([hit('pump', 'pump')]))
      .mockImplementationOnce(async () => late.promise);
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    mount({ search, resolve: async () => undefined });
    show();
    query('pump');

    await advance(999);
    expect(search).toHaveBeenCalledOnce();
    expect(band()).toBeEmptyDOMElement();
    await advance(101);
    expect(band()).toBeEmptyDOMElement();

    await act(async () => {
      late.reject(new Error('Search transport failed'));
    });
    expect(band()).toHaveTextContent('Resources: Unavailable');
    fireEvent.click(screen.getByRole('button', { name: 'Retry Omniview · Resources' }));
    await advance(0);
    expect(screen.getByRole('option', { name: /^Resource: pump,/ })).toBeVisible();
    expect(band()).toBeEmptyDOMElement();
  });

  it('queries the local host before the remote debounce and ranks actual name matches', async () => {
    const search = vi.fn(async (text: string) =>
      searchAnswer([text === 'widge' ? hit('exact', 'widge') : hit('near', 'wigdet', 'typo')]),
    );
    mount({ search, resolve: async () => undefined }, true);
    show();
    await advance(40);
    expect(search).not.toHaveBeenCalled();

    query('widget');
    await advance(40);
    expect(search).toHaveBeenCalledOnce();
    // Widgets is a real prefix hit in the open tab. The engine's typo is usable but cannot jump above it.
    expect(options()[0]).toHaveAccessibleName(/^Tab: Widgets/);
    expect(screen.getByRole('option', { name: /^Resource: wigdet,/ })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );

    query('widge');
    await advance(40);
    expect(options()[0]).toHaveAccessibleName(/^Resource: widge,/);
    query('wigdte');
    await advance(40);
    expect(options()[0]).toHaveAccessibleName(/^Resource: wigdet,/);
  });

  it.each([
    ['widget', 'widget', 'exact', 1, /^Resource: widget,/],
    ['widget', 'widget-proxy', 'prefix', 1, /^Resource: widget-proxy,/],
    ['widget', 'ops-widget-proxy', 'phrase', 1, /^Resource: ops-widget-proxy,/],
    ['widget', 'ops-widgets-proxy', 'tokens', 1, /^Resource: ops-widgets-proxy,/],
    ['widets', 'winets', 'typo', 1, /^Resource: winets,/],
    ['close', 'close-proxy', 'prefix', 1, /^Resource: close-proxy,/],
    ['close tab', 'close tab', 'exact', 2, /^Resource: close tab,/],
    ['close tab', 'close tab worker', 'prefix', 2, /^Command: Close tab(?:,|$)/],
  ] as const)(
    'preselects the strongest visible match for %s against %s',
    async (text, name, tier, nameWordCount, winner) => {
      mount(
        {
          search: async () => ({ ...searchAnswer([hit('named', name, tier)]), nameWordCount }),
          resolve: async () => undefined,
        },
        true,
      );
      show();
      query(text);
      await advance(40);

      const first = options()[0];
      expect(first).toHaveAccessibleName(winner);
      expect(first).toHaveAttribute('aria-selected', 'true');
    },
  );

  it('interleaves resource and IDE matches, then opens the first resource on Enter', async () => {
    const exact = hit('exact-widget', 'widget');
    const substring = hit('substring-widget', 'mywidgetsvc', 'substring');
    mount(
      {
        search: async () => searchAnswer([exact, substring]),
        resolve: async (handle) => (handle === exact.handle ? resolution(exact) : undefined),
      },
      true,
      [nativeEntry],
    );
    show();
    query('widget');
    await advance(40);

    const results = within(screen.getByRole('listbox', { name: 'Results' }));
    const rows = options();
    expect(rows[0]).toHaveAccessibleName(/^Resource: widget,/);
    expect(rows[0]).toHaveAttribute('aria-selected', 'true');
    expect(rows[1]).toHaveAccessibleName(/^Tab: Widgets/);
    const weak = results.getByRole('option', { name: /^Resource: mywidgetsvc,/ });
    expect(rows.indexOf(weak)).toBeGreaterThan(1);
    expect(results.queryAllByRole('group')).toEqual([]);

    enter();
    await advance(0);
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'object-widget' })).toBeVisible();
    expect(screen.getByText('Specifications from north')).toBeVisible();
  });

  it('sends exact chip filters before the cap and never searches from Commands', async () => {
    const events = inventoryEvents();
    const search = vi.fn<ObservedResourceTransport['search']>(async () => searchAnswer([]));
    const { store } = mount({ search, resolve: async () => undefined, changed: events.changed });
    const chip = { plugin: 'acme', icon: '', noun: 'scope' };
    act(() => {
      store.open({
        scope: [
          { ...chip, kind: 'plugin', id: 'acme', label: 'Acme' },
          { ...chip, kind: 'scope', id: 'north : East', label: 'North' },
          { ...chip, kind: 'type', id: 'catalog::v1::Widget', label: 'Widgets' },
        ],
      });
    });
    query('scope:east widget');
    await advance(40);
    expect(search).toHaveBeenCalledWith(
      'scope:east widget',
      expect.any(Number),
      { pluginID: 'acme', connectionID: 'north : East', resourceKey: 'catalog::v1::Widget' },
      expect.any(AbortSignal),
    );
    fireEvent.click(screen.getByRole('tab', { name: 'Commands' }));
    expect(events.listeners()).toBe(0);
    act(() => {
      events.emit();
    });
    await advance(1500);
    expect(search).toHaveBeenCalledOnce();
  });

  it('drops hard filters on Search everywhere but keeps the active connection and its single scope', async () => {
    const saved = await loadScopes({ read: async () => undefined, write: async () => undefined });
    const contribution = acme({ scopes: [zones] });
    const search = vi.fn<ObservedResourceTransport['search']>(async () => searchAnswer([]));
    const { tabs } = mount(
      { search, resolve: async () => undefined },
      false,
      [{ ...acmeEntry, contribution }],
      { saved, values: createScopeValues(async () => []) },
    );
    act(() => {
      saved.store.set('acme', 'north', zones, ['inner']);
      tabs.open(
        { route: { plugin: 'acme', contribution: 'widgets', params: { connection: 'north' } } },
        { how: 'new' },
      );
    });
    show();
    query('pump');
    await advance(40);
    const rankingContext = {
      pluginID: 'acme',
      connectionID: 'north',
      scopeDimension: 'zone',
      scopeValue: 'inner',
    };
    expect(search.mock.lastCall?.[2]).toEqual({
      pluginID: 'acme',
      connectionID: 'north',
      rankingContext,
    });
    fireEvent.click(screen.getByRole('option', { name: /^Search everywhere/ }));
    await advance(40);
    expect(search.mock.lastCall?.[2]).toEqual({ rankingContext });

    act(() => {
      saved.store.set('acme', 'north', zones, ['inner', 'outer']);
    });
    await advance(40);
    expect(search.mock.lastCall?.[2]).toEqual({
      rankingContext: { pluginID: 'acme', connectionID: 'north' },
    });

    act(() => {
      saved.store.set('acme', 'north', zones, []);
    });
    await advance(40);
    expect(search).toHaveBeenCalledTimes(3);
  });

  it('ranks from a declared detail scope facet instead of the connection selection', async () => {
    const saved = await loadScopes({ read: async () => undefined, write: async () => undefined });
    saved.store.set('acme', 'north', zones, ['inner']);
    const contribution = acme({
      scopes: [zones],
      pages: {
        ...acmeEntry.contribution.pages,
        widget: {
          kind: 'detail',
          resourceType: typeVisualKey('catalog', 'catalog::v1::Widget'),
          definition: {
            kind: 'Widget',
            tile: { icon: 'box' },
            identity: { name: 'name', facets: ['zone'] },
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
        },
      },
    });
    const search = vi.fn<ObservedResourceTransport['search']>(async () => searchAnswer([]));
    const { tabs } = mount(
      { search, resolve: async () => undefined },
      false,
      [{ ...acmeEntry, contribution }],
      { saved, values: createScopeValues(async () => []) },
    );
    act(() => {
      tabs.open(
        {
          route: {
            plugin: 'acme',
            contribution: 'widget',
            params: { connection: 'north', name: 'turbine', zone: 'outer' },
          },
        },
        { how: 'new' },
      );
    });
    show();
    query('pump');
    await advance(40);
    expect(search.mock.lastCall?.[2].rankingContext).toEqual({
      pluginID: 'acme',
      connectionID: 'north',
      scopeDimension: 'zone',
      scopeValue: 'outer',
    });
  });

  it('refreshes when the active kind changes on the same connection and drops it on an unbound list', async () => {
    const gadgetType = typeVisualKey('catalog', 'catalog::v1::Gadget');
    const widgetType = typeVisualKey('catalog', 'catalog::v1::Widget');
    const base = widgetPage('Gadgets', answering(WIDGETS, 'Gadgets'));
    const { title, nouns, lines, columns, getRowKey, searchText } = base.definition;
    const gadgets: FilterListPageV1<Widget> = {
      kind: 'filter-list',
      resourceType: gadgetType,
      definition: {
        title,
        nouns,
        lines,
        columns,
        getRowKey,
        searchText,
        filters: {
          fields: [
            {
              id: 'name',
              label: 'Name',
              kind: 'string',
              suggest: 'observed',
              read: (row) => row.name,
            },
          ],
        },
      },
      usePage: (context) => {
        const { frame, source } = base.usePage(context);
        return {
          frame,
          source: {
            ...source,
            filtering: {
              contextKey: 'north',
              access: 'readable',
              received: 'snapshot',
              enumeration: 'exhausted',
            },
          },
        };
      },
    };
    const priorities = { [gadgetType]: 'high', [widgetType]: 'low' } as const;
    const contribution = acme({
      pages: { ...acmeEntry.contribution.pages, gadgets, 'widget-inspector': widgetDetail },
      palette: { resourcePriorities: priorities },
    });
    const late = deferred<unknown>();
    const search = vi
      .fn<ObservedResourceTransport['search']>(async () => searchAnswer([]))
      .mockImplementationOnce(async () => late.promise);
    const { tabs, store } = mount({ search, resolve: async () => undefined }, false, [
      { ...acmeEntry, contribution },
    ]);
    const open = (page: string, params: Record<string, string> = {}) => {
      act(() => {
        tabs.open(
          {
            route: {
              plugin: 'acme',
              contribution: page,
              params: { connection: 'north', ...params },
            },
          },
          { how: 'new' },
        );
      });
    };

    open('gadgets');
    show();
    act(() => {
      store.clearChips();
    });
    query('pump');
    await advance(40);
    const first = search.mock.lastCall;
    const rankingContext = { pluginID: 'acme', connectionID: 'north' };
    const kindHints = { acme: { priorities } };
    expect(first?.[2]).toEqual({
      rankingContext: { ...rankingContext, activeTypeVisualKey: gadgetType },
      kindHints,
    });

    open('widget-inspector', { serial: 'pump', area: 'east' });
    await advance(40);
    expect(first?.[3].aborted).toBe(true);
    expect(search.mock.lastCall?.[2]).toEqual({
      rankingContext: { ...rankingContext, activeTypeVisualKey: widgetType },
      kindHints,
    });
    await act(async () => {
      late.resolve(searchAnswer([hit('late', 'pump')]));
    });
    expect(screen.queryByRole('option', { name: /^Resource: pump,/ })).not.toBeInTheDocument();

    open('widgets');
    await advance(40);
    expect(search.mock.lastCall?.[2]).toEqual({ rankingContext, kindHints });
  });

  it.each([false, true])(
    'keeps invalid metadata neutral (oversized declaration: %s)',
    async (oversized) => {
      const widgetType = typeVisualKey('catalog', 'catalog::v1::Widget');
      const longType = typeVisualKey('catalog', '台'.repeat(350));
      const resourcePriorities = oversized
        ? Object.fromEntries(
            Array.from(
              { length: 65 },
              (_, index) =>
                [typeVisualKey('catalog', `catalog::v1::Type${String(index)}`), 'high'] as const,
            ),
          )
        : {
            [widgetType]: 'high',
            [longType]: 'high',
            widgets: 'high',
            [typeVisualKey('catalog', 'neutral')]: 'normal',
            [typeVisualKey('catalog', 'invalid-band')]: 'urgent',
          };
      const contribution = acme({
        pages: {
          ...acmeEntry.contribution.pages,
          widgets: { ...widgetPage('Widgets', answering(WIDGETS)), resourceType: longType },
        },
        palette: { resourcePriorities: resourcePriorities as PaletteV1['resourcePriorities'] },
      });
      const search = vi.fn<ObservedResourceTransport['search']>(async () => searchAnswer([]));
      const { tabs } = mount({ search, resolve: async () => undefined }, false, [
        { ...acmeEntry, contribution },
      ]);
      act(() => {
        tabs.open(
          { route: { plugin: 'acme', contribution: 'widgets', params: { connection: 'north' } } },
          { how: 'new' },
        );
      });
      show();
      query('pump');
      await advance(40);
      expect(search.mock.lastCall?.[2]).toEqual({
        pluginID: 'acme',
        connectionID: 'north',
        rankingContext: { pluginID: 'acme', connectionID: 'north' },
        ...(oversized ? {} : { kindHints: { acme: { priorities: { [widgetType]: 'high' } } } }),
      });
    },
  );

  it('sends only the requested or active plugin policy, and stays neutral without either plugin', async () => {
    const widgetType = typeVisualKey('catalog', 'catalog::v1::Widget');
    const installed = [
      {
        ...acmeEntry,
        contribution: acme({ palette: { resourcePriorities: { [widgetType]: 'high' } } }),
      },
      {
        ...acmeEntry,
        id: 'other',
        name: 'Other',
        contribution: acme({ palette: { resourcePriorities: { [widgetType]: 'low' } } }),
      },
    ];
    const search = vi.fn<ObservedResourceTransport['search']>(async () => searchAnswer([]));
    const { tabs, store } = mount({ search, resolve: async () => undefined }, false, installed);
    const narrowTo = (plugin: string) => {
      act(() => {
        store.close();
        store.open({
          scope: [{ plugin, kind: 'plugin', id: plugin, label: plugin, icon: '', noun: 'plugin' }],
        });
      });
      query('pump');
    };

    act(() => {
      tabs.open(
        { route: { plugin: 'acme', contribution: 'widgets', params: { connection: 'north' } } },
        { how: 'new' },
      );
    });
    narrowTo('other');
    await advance(40);
    expect(search.mock.lastCall?.[2]).toEqual({
      pluginID: 'other',
      kindHints: { other: { priorities: { [widgetType]: 'low' } } },
    });

    narrowTo('missing');
    await advance(40);
    expect(search.mock.lastCall?.[2]).toEqual({ pluginID: 'missing' });

    act(() => {
      store.clearChips();
    });
    await advance(40);
    expect(search.mock.lastCall?.[2]).toEqual({
      rankingContext: { pluginID: 'acme', connectionID: 'north' },
      kindHints: { acme: { priorities: { [widgetType]: 'high' } } },
    });

    act(() => {
      tabs.open({ route: HOME_ROUTE }, { how: 'new' });
    });
    await advance(40);
    expect(search.mock.lastCall?.[2]).toEqual({});
  });

  it('shows the latest resources after a pending plugin search, without asking the plugin again', async () => {
    const late = deferred<never[]>();
    const remote = vi.fn(async () => late.promise);
    const contribution = acme({
      palette: { providers: { elsewhere: { kind: 'search', section: 'Remote', search: remote } } },
    });
    const events = inventoryEvents();
    const search = vi.fn<ObservedResourceTransport['search']>(async () =>
      searchAnswer([hit('new', 'pump')]),
    );
    search.mockResolvedValueOnce(searchAnswer([]));
    mount({ search, resolve: async () => undefined, changed: events.changed }, false, [
      { ...acmeEntry, contribution },
    ]);
    show();
    query('pump');
    await advance(200);
    expect(remote).toHaveBeenCalledOnce();
    act(() => {
      events.emit();
      events.emit();
    });
    expect(search).toHaveBeenCalledOnce();
    await act(async () => {
      late.resolve([]);
    });
    await advance(200);
    expect(search).toHaveBeenCalledTimes(2);
    expect(remote).toHaveBeenCalledOnce();
    expect(screen.getByRole('option', { name: /^Resource: pump,/ })).toBeVisible();
  });

  it('supersedes an in-flight resource search as the active tab changes, without re-asking plugin providers', async () => {
    const late = deferred<unknown>();
    const remote = vi.fn(async () => []);
    const contribution = acme({
      palette: { providers: { elsewhere: { kind: 'search', section: 'Remote', search: remote } } },
    });
    const search = vi.fn<ObservedResourceTransport['search']>(async (_query, _limit, filters) =>
      filters.rankingContext?.connectionID === 'north' ? late.promise : searchAnswer([]),
    );
    const { tabs, store } = mount({ search, resolve: async () => undefined }, false, [
      { ...acmeEntry, contribution },
    ]);
    const open = (connection: string) => {
      act(() => {
        tabs.open(
          { route: { plugin: 'acme', contribution: 'widgets', params: { connection } } },
          { how: 'new' },
        );
      });
    };

    open('north');
    show();
    act(() => {
      store.clearChips();
    });
    query('pump');
    await advance(200);
    const first = search.mock.lastCall;
    expect(first?.[2]).toEqual({ rankingContext: { pluginID: 'acme', connectionID: 'north' } });
    expect(remote).toHaveBeenCalledOnce();

    open('south');
    await advance(40);
    expect(first?.[3].aborted).toBe(true);
    expect(search.mock.lastCall?.[2]).toEqual({
      rankingContext: { pluginID: 'acme', connectionID: 'south' },
    });
    await act(async () => {
      late.resolve(searchAnswer([hit('old', 'pump')]));
    });
    expect(screen.queryByRole('option', { name: /^Resource: pump,/ })).not.toBeInTheDocument();

    act(() => {
      tabs.open({ route: HOME_ROUTE }, { how: 'new' });
    });
    await advance(200);
    expect(search.mock.lastCall?.[2]).toEqual({});
    expect(remote).toHaveBeenCalledOnce();
  });

  it('holds out-of-date rows inert, aborts an entered result on new input and ignores its late resolution', async () => {
    const found = hit('first', 'pump');
    const late = deferred<unknown>();
    const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => late.promise);
    const { tabs } = mount(
      { search: async (text) => searchAnswer(text === 'pump' ? [found] : []), resolve },
      false,
      [nativeEntry],
    );
    show();
    query('pump');
    await advance(40);
    enter();
    expect(resolve).toHaveBeenCalledOnce();

    query('valve');
    enter();
    expect(resolve).toHaveBeenCalledOnce();
    expect(resolve.mock.calls[0]?.[1].aborted).toBe(true);
    await act(async () => {
      late.resolve(resolution(found));
    });
    await advance(40);
    expect(tabs.getSnapshot().order).toEqual([]);
    expect(input()).toHaveValue('valve');
  });

  it('does not open a resolved resource after the originating tab changes', async () => {
    const item = hit('pump', 'pump');
    const late = deferred<unknown>();
    const { tabs } = mount(
      { search: async () => searchAnswer([item]), resolve: async () => late.promise },
      true,
      [nativeEntry],
    );
    show();
    query('pump');
    await advance(40);
    enter();
    act(() => {
      tabs.open({ route: HOME_ROUTE }, { how: 'new' });
    });
    const afterMove = tabs.getSnapshot().order;
    await act(async () => {
      late.resolve(resolution(item));
    });
    expect(tabs.getSnapshot().order).toEqual(afterMove);
    expect(input()).toHaveValue('pump');
  });

  it.each([false, true])(
    'does not hand Enter to a refreshed replacement (explicit selection: %s)',
    async (explicit) => {
      let item = hit('original', 'pump');
      const search = vi.fn(async () => searchAnswer([item]));
      const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => undefined);
      const remote = vi.fn(async () => []);
      const contribution = acme({
        palette: {
          providers: { elsewhere: { kind: 'search', section: 'Remote', search: remote } },
        },
      });
      const events = inventoryEvents();
      const { tabs } = mount({ search, resolve, changed: events.changed }, false, [
        { id: 'acme', name: 'Acme', phase: 'ready', contribution },
      ]);
      show();
      query('pump');
      await advance(40);
      expect(remote).not.toHaveBeenCalled();
      await advance(150);
      expect(remote).toHaveBeenCalledOnce();
      if (explicit) {
        fireEvent.keyDown(input(), { key: 'ArrowDown' });
      }

      item = hit('replacement', 'pump');
      act(() => {
        events.emit();
      });
      await advance(40);
      expect(search).toHaveBeenCalledTimes(2);
      expect(remote).toHaveBeenCalledOnce();
      const row = screen.getByRole('option', { name: /^Resource: pump,/ });
      expect(row).not.toHaveAttribute('aria-selected', 'true');
      enter();
      expect(resolve).not.toHaveBeenCalled();
      expect(tabs.getSnapshot().order).toEqual([]);
      fireEvent.keyDown(input(), { key: 'Escape' });
      const calls = search.mock.calls.length;
      expect(events.listeners()).toBe(0);
      await advance(2000);
      expect(search).toHaveBeenCalledTimes(calls);
    },
  );

  it.each(['Enter', 'click'])(
    'keeps the exact observed row highlighted from %s through native navigation',
    async (gesture) => {
      const leading = hit('leading', 'valve', 'exact', 'valve-1');
      const other = hit('other', 'valve', 'exact', 'valve-2');
      let hits = [leading, other];
      const selected = gesture === 'Enter' ? leading : other;
      const late = deferred<unknown>();
      const events = inventoryEvents();
      const search = vi.fn<ObservedResourceTransport['search']>(async () => searchAnswer(hits));
      const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => late.promise);
      const { store } = mount({ search, resolve, changed: events.changed }, false, [nativeEntry]);
      show();
      query('valve');
      await advance(40);

      const twins = screen.getAllByRole('option', { name: /^Resource: valve,/ });
      const picked = twins[gesture === 'Enter' ? 0 : 1];
      const alternate = twins[gesture === 'Enter' ? 1 : 0];
      if (picked === undefined || alternate === undefined) {
        throw new Error('Both observed rows must be visible.');
      }

      const activeWhileOpen = new Set<string>();
      const stop = store.subscribe(() => {
        const snapshot = store.getSnapshot();
        if (snapshot.open) {
          activeWhileOpen.add(snapshot.active);
        }
      });

      if (gesture === 'Enter') {
        enter();
      } else {
        fireEvent.pointerDown(picked, { pointerType: 'mouse' });
        fireEvent.click(picked, { detail: 1 });
      }

      expect(picked).toHaveAttribute('data-active', '');
      expect(input()).toHaveAttribute('aria-activedescendant', picked.id);
      expect(picked).toHaveAttribute('aria-selected', 'true');
      expect(picked).toHaveAttribute('aria-disabled', 'true');
      expect(alternate).toHaveAttribute('aria-disabled', 'true');
      fireEvent.pointerMove(alternate, { clientX: 40, clientY: 90, pointerType: 'mouse' });
      fireEvent.keyDown(input(), { key: 'ArrowDown' });
      fireEvent.keyDown(input(), { key: 'Enter', repeat: true });
      enter();
      fireEvent.click(alternate);
      expect(resolve.mock.calls.map(([ref]) => ref)).toEqual([selected.handle]);

      hits = [...hits].reverse();
      act(() => {
        events.emit();
      });
      await advance(40);
      expect(search).toHaveBeenCalledTimes(2);
      expect(picked).toHaveAttribute('data-active', '');
      expect(input()).toHaveAttribute('aria-activedescendant', picked.id);
      expect(alternate).not.toHaveAttribute('data-active');

      await act(async () => {
        late.resolve(resolution(selected));
      });
      stop();
      expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
      expect(screen.getByRole('heading', { name: selected.id })).toBeVisible();
      expect([...activeWhileOpen]).toEqual([picked.getAttribute('data-palette-row')]);
    },
  );

  it('opens the registered native detail only after the host verifies the selected resource', async () => {
    const item = hit('opaque-pick', 'Readable valve', 'exact', 'valve-42');
    const verified = { ...resolution(item), scopeValue: 'Display area' };
    let answer: unknown;
    const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => answer);
    const { tabs } = mount({ search: async () => searchAnswer([item]), resolve }, false, [
      nativeEntry,
    ]);
    show();
    query('Readable valve');
    await advance(40);

    enter();
    await advance(0);
    expect(input()).toHaveValue('Readable valve');
    expect(tabs.getSnapshot().order).toEqual([]);

    answer = { ...verified, reference: { ...verified.reference, incarnation: '' } };
    enter();
    await advance(0);
    expect(tabs.getSnapshot().order).toEqual([]);

    answer = verified;
    enter();
    await advance(0);
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'valve-42' })).toBeVisible();
    expect(screen.getByText('Specifications from north')).toBeVisible();
    act(() => {
      tabs.keep();
    });
    expect(tabs.serialise().tabs.map(({ route }) => route)).toEqual([
      {
        plugin: 'acme',
        contribution: 'widget-inspector',
        params: { area: 'east', connection: 'north', serial: 'valve-42' },
      },
    ]);
  });

  it('opens a resource whose type states no incarnation, once the host has found it at its address', async () => {
    const item = hit('opaque-pick', 'valve', 'exact', 'valve-42');
    const {
      reference: { address },
      ...found
    } = resolution(item);
    mount(
      {
        search: async () => searchAnswer([item]),
        resolve: async () => ({ ...found, reference: { address } }),
      },
      false,
      [nativeEntry],
    );
    show();
    query('valve');
    await advance(40);
    enter();
    await advance(0);
    expect(screen.getByRole('heading', { name: 'valve-42' })).toBeVisible();
  });

  it('opens the host’s page of the object where the owner maps none and no detail page of it claims the type', async () => {
    const item = hit('opaque-pick', 'valve');
    const { tabs } = mount(
      { search: async () => searchAnswer([item]), resolve: async () => resolution(item) },
      false,
      [acmeEntry],
    );
    show();
    query('valve');
    await advance(40);
    enter();
    await advance(0);

    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
    act(() => {
      tabs.keep();
    });
    expect(tabs.serialise().tabs.map(({ route }) => route)).toEqual([
      {
        plugin: 'acme',
        contribution: 'omniview.schema-object',
        params: {
          connection: 'north',
          id: 'object-valve',
          'scope.area': '=east',
          type: 'catalog::v1::Widget',
        },
      },
    ]);
  });

  it('opens an object whose identity has an empty dimension value, and keeps the dimension', async () => {
    const item = {
      ...hit('opaque-pick', 'valve'),
      scopeValue: '',
      addressKey: JSON.stringify([
        'omniview.address.v1',
        'catalog',
        'north',
        'catalog::v1::Widget',
        [['area', '']],
        'object-valve',
      ]),
    };
    const { tabs } = mount(
      { search: async () => searchAnswer([item]), resolve: async () => resolution(item) },
      false,
      [acmeEntry],
    );
    show();
    query('valve');
    await advance(40);
    enter();
    await advance(0);

    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
    act(() => {
      tabs.keep();
    });
    expect(tabs.serialise().tabs.map(({ route }) => route)).toEqual([
      {
        plugin: 'acme',
        contribution: 'omniview.schema-object',
        params: {
          connection: 'north',
          id: 'object-valve',
          'scope.area': '=',
          type: 'catalog::v1::Widget',
        },
      },
    ]);
  });

  it('keeps the result in the palette without an owner mapping for a type that a detail page claims', async () => {
    const entry = {
      ...nativeEntry,
      contribution: { ...nativeEntry.contribution, palette: undefined },
    };
    const item = hit('opaque-pick', 'valve');
    const { tabs } = mount(
      { search: async () => searchAnswer([item]), resolve: async () => resolution(item) },
      false,
      [entry],
    );
    show();
    query('valve');
    await advance(40);
    enter();
    await advance(0);

    expect(input()).toHaveValue('valve');
    expect(document.querySelector('[data-palette-part="foot"]')).toHaveTextContent(
      'No detail page is available for this resource.',
    );
    expect(tabs.getSnapshot().order).toEqual([]);
  });

  it('still opens an older plugin’s own results without inferring a target for an observed result', async () => {
    const item = hit('opaque-pick', 'valve');
    const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => resolution(item));
    const contribution = acme({
      pages: nativeEntry.contribution.pages,
      palette: {
        providers: {
          inspect: {
            kind: 'match',
            section: 'Hardware',
            match: () => [
              {
                id: 'manual',
                label: 'Manual valve detail',
                icon: 'box',
                route: {
                  page: 'widget-inspector',
                  connection: 'south',
                  params: { serial: 'manual-valve', area: 'west' },
                },
              },
            ],
          },
        },
      },
    });
    const { tabs } = mount({ search: async () => searchAnswer([item]), resolve }, false, [
      { ...acmeEntry, contribution },
    ]);
    show();
    query('valve');
    await advance(40);
    fireEvent.click(screen.getByRole('option', { name: /^Resource: valve,/ }));
    await advance(0);
    expect(tabs.getSnapshot().order).toEqual([]);

    fireEvent.click(screen.getByRole('option', { name: /^Page: Manual valve detail/ }));
    await advance(0);
    expect(screen.getByRole('heading', { name: 'manual-valve' })).toBeVisible();
    expect(screen.getByText('Specifications from south')).toBeVisible();
    expect(resolve).toHaveBeenCalledOnce();
  });

  it('opens a connection-scoped custom page with the exact resolved type and scope', async () => {
    const item = hit('catalog-pick', 'Readable valve', 'exact', 'valve-42');
    const entry = {
      ...acmeEntry,
      contribution: acme({
        pages: {
          ...acmeEntry.contribution.pages,
          'catalog-item': {
            kind: 'custom',
            scope: 'connection',
            icon: 'box',
            title: 'Catalog item',
            Body: ({ context: { route } }) => (
              <h2>{`${route.connection}/${route.params.type}/${route.params.area}/${route.params.name}`}</h2>
            ),
          },
        },
        palette: {
          resourceTarget: ({ type, id, scope }) => ({
            page: 'catalog-item',
            params: { type, name: id, area: scope[0]?.value ?? '' },
          }),
        },
      }),
    };
    mount(
      {
        search: async () => searchAnswer([item]),
        resolve: async () => ({
          ...resolution(item),
          kindLabel: 'Another kind',
          scopeValue: 'Display area',
        }),
      },
      false,
      [entry],
    );
    show();
    query('Readable valve');
    await advance(40);
    enter();
    await advance(0);
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
    expect(
      screen.getByRole('heading', { name: 'north/catalog::v1::Widget/east/valve-42' }),
    ).toBeVisible();
  });

  it.each([
    ['unregistered page', { page: 'elsewhere', params: { serial: 'object-valve' } }],
    ['plugin spoof', { page: 'widget-inspector', plugin: 'other' }],
    ['connection spoof', { page: 'widget-inspector', params: { connection: 'south' } }],
    ['malformed params', { page: 'widget-inspector', params: { serial: 42 } }],
    ['list page', { page: 'widgets' }],
  ])('keeps the palette open for a resolver returning a %s', async (_label, target) => {
    const item = hit('catalog-pick', 'valve');
    const owner = {
      ...nativeEntry,
      contribution: acme({
        pages: nativeEntry.contribution.pages,
        palette: { resourceTarget: () => target as PageLinkTarget },
      }),
    };
    const other = { ...nativeEntry, id: 'other' };
    const { tabs } = mount(
      { search: async () => searchAnswer([item]), resolve: async () => resolution(item) },
      false,
      [owner, other],
    );
    show();
    query('valve');
    await advance(40);
    enter();
    await advance(0);
    expect(input()).toHaveValue('valve');
    expect(tabs.getSnapshot().order).toEqual([]);
  });

  it('sends only the verified native route to a new window and keeps the origin on cancellation or launch failure', async () => {
    const item = hit('opaque-pick', 'valve');
    const late = deferred<unknown>();
    const resolve = vi
      .fn<ObservedResourceTransport['resolve']>(async () => resolution(item))
      .mockImplementationOnce(async () => late.promise);
    const failed = new Error('Could not launch');
    const open = vi.fn<NonNullable<PluginHostProps['windows']>['open']>().mockRejectedValue(failed);
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const unused = async () => {
      throw new Error('Unexpected native operation');
    };

    const { tabs } = mount(
      { search: async () => searchAnswer([item]), resolve },
      true,
      [nativeEntry],
      undefined,
      {
        name: async () => 'main',
        list: async () => [{ name: 'main', kind: 'workspace' }],
        open,
        on: () => () => undefined,
        viewport: async () => undefined,
        unsaved: async () => undefined,
        confirmDiscard: async () => false,
        close: unused,
        focus: unused,
        place: unused,
        beginDrag: unused,
        moveDrag: unused,
        endDrag: unused,
        cancelDrag: unused,
        respondDrop: unused,
        emit: unused,
      },
    );
    const before = tabs.getSnapshot();
    show();
    query('valve');
    await advance(40);
    fireEvent.keyDown(input(), { key: 'Enter', shiftKey: true });
    expect(resolve).toHaveBeenCalledOnce();
    fireEvent.keyDown(input(), { key: 'Escape' });
    await act(async () => {
      late.resolve(resolution(item));
    });
    expect(open).not.toHaveBeenCalled();

    show();
    query('valve');
    await advance(40);
    fireEvent.keyDown(input(), { key: 'Enter', shiftKey: true });
    await advance(0);
    expect(open).toHaveBeenCalledOnce();
    const session = JSON.parse(open.mock.calls[0]?.[0] ?? '') as {
      tabs: { active: string; tabs: unknown[] };
    };
    expect(session.tabs.tabs).toEqual([
      {
        id: session.tabs.active,
        route: {
          plugin: 'acme',
          contribution: 'widget-inspector',
          params: { area: 'east', connection: 'north', serial: 'object-valve' },
        },
      },
    ]);
    expect(warn).toHaveBeenCalledWith('[window] the window could not be opened', failed);
    expect(tabs.getSnapshot()).toBe(before);
  });

  it.each([
    ['open', 'icon update'],
    ['discard', 'icon update'],
    ['discard', 'replacement'],
    ['discard', 'unload'],
  ] as const)('fences resource %s across a plugin %s', async (stage, change) => {
    const item = hit('opaque-pick', 'valve');
    const late = deferred<unknown>();
    const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => late.promise);
    const confirm = stage === 'discard';
    const draft: Route = {
      plugin: 'acme',
      contribution: 'widgets',
      params: { connection: item.connectionID },
    };
    if (confirm) {
      resolve.mockResolvedValueOnce(resolution(item));
    }

    const descriptor = { id: 'acme', name: 'Acme', generation: 'first' };
    const contribution = acme({
      pages: nativeEntry.contribution.pages,
      palette: {
        ...nativeEntry.contribution.palette,
        resourcePriorities: { [typeVisualKey('catalog', item.resourceKey)]: 'high' },
      },
    });
    const plugins = new PluginStore({
      importBundle: async () => ({ [CONTRIBUTION_EXPORT_V1]: contribution }),
      clearBundle: () => undefined,
      log: () => undefined,
    });
    await plugins.load(descriptor);
    const { tabs, store } = mount(
      { search: async () => searchAnswer([item]), resolve },
      false,
      plugins,
    );
    act(() => {
      if (confirm) {
        const opened = tabs.open({ route: draft }, { how: 'new' });
        if (opened.status === 'done') {
          tabs.setUnsaved(opened.id, true);
        }
      }

      store.open({
        scope: [
          { plugin: 'acme', kind: 'plugin', id: 'acme', label: 'Acme', noun: 'plugin', icon: '' },
        ],
      });
    });
    query('valve');
    await advance(40);
    fireEvent.keyDown(input(), { key: 'Enter', altKey: confirm });
    if (confirm) {
      await advance(0);
      fireEvent.click(
        within(screen.getByRole('dialog', { name: 'Discard unsaved changes?' })).getByRole(
          'button',
          { name: 'Discard' },
        ),
      );
    }

    expect(resolve).toHaveBeenCalledTimes(confirm ? 2 : 1);
    await act(async () => {
      if (change === 'icon update') {
        await plugins.load({ ...descriptor, iconUrl: '/acme.svg' });
      } else if (change === 'replacement') {
        await plugins.load({ ...descriptor, generation: 'second' });
      } else {
        plugins.unload(descriptor.id, 'uninstalled');
      }

      late.resolve(resolution(item));
    });

    if (change === 'icon update') {
      expect(screen.getByRole('heading', { name: item.id })).toBeVisible();
    } else {
      const after = tabs.getSnapshot();
      expect(after.tabs[after.active ?? '']?.location.route).toEqual(draft);
      expect(screen.queryByRole('heading', { name: item.id })).not.toBeInTheDocument();
    }
  });

  it.each(['unavailable', 'replaced', 'found with an incarnation it did not state'] as const)(
    'keeps the draft when the resource is %s before confirmation',
    async (change) => {
      const item = hit('opaque-pick', 'valve');
      const stated = resolution(item);
      let answer: unknown =
        change === 'found with an incarnation it did not state'
          ? { ...stated, reference: { address: stated.reference.address } }
          : stated;
      const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => answer);
      const { tabs } = mount({ search: async () => searchAnswer([item]), resolve }, false, [
        nativeEntry,
      ]);
      const list = { plugin: 'acme', contribution: 'widgets', params: { connection: 'north' } };
      act(() => {
        const opened = tabs.open({ route: list }, { how: 'new' });
        if (opened.status === 'done') {
          tabs.setUnsaved(opened.id, true);
        }
      });
      show();
      query('valve');
      await advance(40);
      enter();
      await advance(0);

      answer =
        change === 'unavailable'
          ? undefined
          : {
              ...resolution(item),
              reference: { ...resolution(item).reference, incarnation: 'incarnation-2' },
            };
      fireEvent.click(
        within(screen.getByRole('dialog', { name: 'Discard unsaved changes?' })).getByRole(
          'button',
          { name: 'Discard' },
        ),
      );
      await advance(0);
      expect(resolve).toHaveBeenCalledTimes(2);
      const after = tabs.getSnapshot();
      expect(after.tabs[after.active ?? '']).toMatchObject({
        location: { route: list },
        flags: { unsaved: true },
      });
    },
  );
});
