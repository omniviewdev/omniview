import { typeVisualKey } from '@omniviewdev/runtime/ui/v1';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { DetailPageV1 } from '../contract/v1';
import { acme, startedOn } from '../testing';
import { HOME_ROUTE } from './hostPages';
import { PluginHost, type PluginHostProps } from './PluginHost';
import * as palette from './palette';
import type { PluginEntry } from './pluginStore';
import type { ObservedResourceTransport } from './resourceSearch';
import { NO_ROUTE } from './route';
import { createScopeValues, loadScopes } from './scopes';
import { deferred, zones } from './scopes/testing';

const acmeEntry = { id: 'acme', name: 'Acme', phase: 'ready' as const, contribution: acme() };
const entries: readonly PluginEntry[] = [acmeEntry];
const widgetDetail: DetailPageV1 = {
  kind: 'detail',
  definition: {
    kind: 'Widget',
    tile: { icon: 'box', type: typeVisualKey('catalog', 'catalog::v1::Widget') },
    identity: { name: 'serial', facets: ['area'] },
    list: { page: 'widgets', label: 'Widgets' },
    tabs: [{ id: 'specifications', label: 'Specifications' }],
  },
  usePage: ({ route }) => ({
    source: {
      state: { kind: 'ready' }, refreshing: false, refresh: async () => undefined,
      view: { tabs: { specifications: { kind: 'custom', content: `Specifications from ${route.connection ?? ''}` } } },
    },
  }),
};
const nativeEntry = { ...acmeEntry, contribution: acme({ pages: { ...acmeEntry.contribution.pages, 'widget-inspector': widgetDetail } }) };

type SearchHit = {
  readonly handle: string; readonly name: string; readonly tier: string; readonly scopeValue: string;
  readonly pluginID: string; readonly connectionID: string; readonly resourceKey: string; readonly id: string; readonly addressKey: string;
  readonly kindLabel?: string | undefined;
};
const hit = (handle: string, name: string, tier = 'exact', id = `object-${name}`): SearchHit => ({
  handle, name, tier, scopeValue: 'east', pluginID: 'acme', connectionID: 'north', resourceKey: 'catalog::v1::Widget', id,
  addressKey: JSON.stringify(['omniview.address.v1', 'catalog', 'north', 'catalog::v1::Widget', [['area', 'east']], id]),
});
const resolution = (item: SearchHit) => ({
  ...item, route: { connection: item.connectionID }, reference: {
    address: { provider: 'catalog', authority: 'north', type: item.resourceKey, scope: [{ dimension: 'area', value: item.scopeValue }], id: item.id },
    incarnation: 'incarnation-1',
  },
});
const searchAnswer = (hits: readonly SearchHit[], limited = false) => ({ hits, limited, nameWordCount: 1 });
const dialog = HTMLDialogElement.prototype;
const nativeShowModal = Object.getOwnPropertyDescriptor(dialog, 'showModal');
beforeAll(() => {
  if (nativeShowModal === undefined) {
    Object.defineProperty(dialog, 'showModal', { configurable: true, value: function showModal(this: HTMLDialogElement) {
      this.setAttribute('open', '');
    } });
  }
});
afterAll(() => {
  if (nativeShowModal === undefined) {
    Reflect.deleteProperty(dialog, 'showModal');
  }
});

function mount(transport: ObservedResourceTransport, started = false, installed = entries, scopes?: PluginHostProps['scopes'], windows?: PluginHostProps['windows']) {
  const create = vi.spyOn(palette, 'createHostPalette');
  const plugins = { getSnapshot: () => installed, subscribe: () => () => undefined };
  render(<PluginHost plugins={plugins} inventory="ready" link={NO_ROUTE} onRetry={() => undefined} onRetryInventory={() => undefined}
    resourceSearch={transport} session={started ? startedOn(installed) : undefined} scopes={scopes} windows={windows} />);
  const captured = create.mock.results[0]?.value as palette.HostPalette | undefined;
  const deps = create.mock.calls[0]?.[0];
  if (captured === undefined || deps === undefined) {
    throw new Error('The host did not create its palette.');
  }

  return { tabs: deps.tabs, store: captured.store };
}

const input = () => screen.getByRole('combobox');
const enter = () => fireEvent.keyDown(input(), { key: 'Enter' });
const options = () => within(screen.getByRole('listbox', { name: 'Results' })).queryAllByRole('option');
const advance = async (ms: number) => act(async () => {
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

it('draws only the connection and optional scope as separate resource metadata', async () => {
  const scoped = { ...hit('scoped', 'valve', 'exact', 'valve'), kindLabel: 'Control assembly' };
  const unscoped = { ...hit('unscoped', 'valve-global', 'prefix'), scopeValue: ' ', connectionID: 'west' };
  mount({ search: async () => searchAnswer([scoped, unscoped]), resolve: async () => undefined });
  show();
  query('valve');
  await advance(40);

  const scopedRow = screen.getByRole('option', { name: 'Resource: valve, north, east' });
  expect(within(scopedRow).getByText('north')).toBeVisible();
  expect(within(scopedRow).getByText('east')).toBeVisible();
  expect(scopedRow).toHaveTextContent(/^valve north east$/);
  expect(screen.getByRole('option', { name: 'Resource: valve-global, west' })).toHaveTextContent(/^valve-global west$/);
});

describe('observed resources through the host palette', () => {
  const band = () => screen.getByRole('dialog').querySelector('[data-palette-part="band"]');

  it('keeps the status band empty through successive observed searches, even at the local search limit', async () => {
    const search = vi.fn<ObservedResourceTransport['search']>(async (text) => searchAnswer([hit(text, text)], text === 'pum'));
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

  it('shows progress for a delayed observed search and keeps a real failure retryable', async () => {
    const late = deferred<unknown>();
    const search = vi.fn<ObservedResourceTransport['search']>(async () => searchAnswer([hit('pump', 'pump')]))
      .mockImplementationOnce(async () => late.promise);
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    mount({ search, resolve: async () => undefined });
    show();
    query('pump');

    await advance(999);
    expect(search).toHaveBeenCalledOnce();
    expect(band()).toBeEmptyDOMElement();
    await advance(101);
    expect(band()).toHaveTextContent(/^Searching…$/);

    await act(async () => {
      late.reject(new Error('Search transport failed'));
    });
    expect(band()).toHaveTextContent('Resources: Unavailable');
    expect(band()).not.toHaveTextContent('Searching…');
    fireEvent.click(screen.getByRole('button', { name: 'Retry Omniview · Resources' }));
    await advance(0);
    expect(screen.getByRole('option', { name: /^Resource: pump,/ })).toBeVisible();
    expect(band()).toBeEmptyDOMElement();
  });

  it('queries the local host before the remote debounce and ranks actual name matches', async () => {
    const search = vi.fn(async (text: string) => searchAnswer([
      text === 'widge' ? hit('exact', 'widge') : hit('near', 'wigdet', 'typo'),
    ]));
    mount({ search, resolve: async () => undefined }, true);
    show();
    await advance(40);
    expect(search).not.toHaveBeenCalled();

    query('widget');
    await advance(40);
    expect(search).toHaveBeenCalledOnce();
    // Widgets is a real prefix hit in the open tab. The engine's typo is usable but cannot jump above it.
    expect(options()[0]).toHaveAccessibleName(/^Tab: Widgets/);
    expect(screen.getByRole('option', { name: /^Resource: wigdet,/ })).not.toHaveAttribute('aria-disabled', 'true');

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
  ] as const)('preselects the strongest visible match for %s against %s', async (text, name, tier, nameWordCount, winner) => {
    mount({
      search: async () => ({ ...searchAnswer([hit('named', name, tier)]), nameWordCount }),
      resolve: async () => undefined,
    }, true);
    show();
    query(text);
    await advance(40);

    const first = options()[0];
    expect(first).toHaveAccessibleName(winner);
    expect(first).toHaveAttribute('aria-selected', 'true');
  });

  it('interleaves resource and IDE matches, then opens the first resource on Enter', async () => {
    const exact = hit('exact-widget', 'widget');
    const substring = hit('substring-widget', 'mywidgetsvc', 'substring');
    mount({
      search: async () => searchAnswer([exact, substring]),
      resolve: async (handle) => handle === exact.handle ? resolution(exact) : undefined,
    }, true, [nativeEntry]);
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
    const search = vi.fn<ObservedResourceTransport['search']>(async () => searchAnswer([]));
    const { store } = mount({ search, resolve: async () => undefined });
    const chip = { plugin: 'acme', icon: '', noun: 'scope' };
    act(() => {
      store.open({ scope: [
        { ...chip, kind: 'plugin', id: 'acme', label: 'Acme' },
        { ...chip, kind: 'scope', id: 'north : East', label: 'North' },
        { ...chip, kind: 'type', id: 'catalog::v1::Widget', label: 'Widgets' },
      ] });
    });
    query('scope:east widget');
    await advance(40);
    expect(search).toHaveBeenCalledWith('scope:east widget', expect.any(Number), { pluginID: 'acme', connectionID: 'north : East', resourceKey: 'catalog::v1::Widget' }, expect.any(AbortSignal));
    fireEvent.click(screen.getByRole('tab', { name: 'Commands' }));
    await advance(1500);
    expect(search).toHaveBeenCalledOnce();
  });

  it('drops hard filters on Search everywhere but keeps the active connection and its single scope', async () => {
    const saved = await loadScopes({ read: async () => undefined, write: async () => undefined });
    const contribution = acme({ scopes: [zones] });
    const search = vi.fn<ObservedResourceTransport['search']>(async () => searchAnswer([]));
    const { tabs } = mount({ search, resolve: async () => undefined }, false, [{ ...acmeEntry, contribution }], {
      saved, values: createScopeValues(async () => []),
    });
    act(() => {
      saved.store.set('acme', 'north', zones, ['inner']);
      tabs.open({ route: { plugin: 'acme', contribution: 'widgets', params: { connection: 'north' } } }, { how: 'new' });
    });
    show();
    query('pump');
    await advance(40);
    const rankingContext = { pluginID: 'acme', connectionID: 'north', scopeDimension: 'zone', scopeValue: 'inner' };
    expect(search.mock.lastCall?.[2]).toEqual({ pluginID: 'acme', connectionID: 'north', rankingContext });
    fireEvent.click(screen.getByRole('option', { name: /^Search everywhere/ }));
    await advance(40);
    expect(search.mock.lastCall?.[2]).toEqual({ rankingContext });

    act(() => {
      saved.store.set('acme', 'north', zones, ['inner', 'outer']);
    });
    await advance(40);
    expect(search.mock.lastCall?.[2]).toEqual({ rankingContext: { pluginID: 'acme', connectionID: 'north' } });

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
          definition: { kind: 'Widget', tile: { icon: 'box' }, identity: { name: 'name', facets: ['zone'] }, tabs: [{ id: 'overview', label: 'Overview' }] },
          usePage: () => ({ source: { state: { kind: 'loading' }, view: undefined, refreshing: false, refresh: async () => undefined } }),
        },
      },
    });
    const search = vi.fn<ObservedResourceTransport['search']>(async () => searchAnswer([]));
    const { tabs } = mount({ search, resolve: async () => undefined }, false, [{ ...acmeEntry, contribution }], {
      saved, values: createScopeValues(async () => []),
    });
    act(() => {
      tabs.open({ route: { plugin: 'acme', contribution: 'widget', params: { connection: 'north', name: 'turbine', zone: 'outer' } } }, { how: 'new' });
    });
    show();
    query('pump');
    await advance(40);
    expect(search.mock.lastCall?.[2].rankingContext).toEqual({ pluginID: 'acme', connectionID: 'north', scopeDimension: 'zone', scopeValue: 'outer' });
  });

  it('supersedes an in-flight resource search as the active tab changes, without re-asking plugin providers', async () => {
    const late = deferred<unknown>();
    const remote = vi.fn(async () => []);
    const contribution = acme({ palette: { providers: { elsewhere: { kind: 'search', section: 'Remote', search: remote } } } });
    const search = vi.fn<ObservedResourceTransport['search']>(async (_query, _limit, filters) =>
      filters.rankingContext?.connectionID === 'north' ? late.promise : searchAnswer([]));
    const { tabs, store } = mount({ search, resolve: async () => undefined }, false, [{ ...acmeEntry, contribution }]);
    const open = (connection: string) => {
      act(() => {
        tabs.open({ route: { plugin: 'acme', contribution: 'widgets', params: { connection } } }, { how: 'new' });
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
    expect(search.mock.lastCall?.[2]).toEqual({ rankingContext: { pluginID: 'acme', connectionID: 'south' } });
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
    const { tabs } = mount({ search: async text => searchAnswer(text === 'pump' ? [found] : []), resolve }, false, [nativeEntry]);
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
    const { tabs } = mount({
      search: async () => searchAnswer([item]),
      resolve: async () => late.promise,
    }, true, [nativeEntry]);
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

  it.each([false, true])('does not hand Enter to a refreshed replacement (explicit selection: %s)', async (explicit) => {
    let item = hit('original', 'pump');
    const search = vi.fn(async () => searchAnswer([item]));
    const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => undefined);
    const remote = vi.fn(async () => []);
    const contribution = acme({ palette: { providers: { elsewhere: { kind: 'search', section: 'Remote', search: remote } } } });
    const { tabs } = mount({ search, resolve }, false, [{ id: 'acme', name: 'Acme', phase: 'ready', contribution }]);
    show();
    query('pump');
    await advance(40);
    expect(remote).not.toHaveBeenCalled();
    if (explicit) {
      fireEvent.keyDown(input(), { key: 'ArrowDown' });
    }

    await advance(150);
    expect(remote).toHaveBeenCalledOnce();
    item = hit('replacement', 'pump');
    await advance(1100);
    expect(search).toHaveBeenCalledTimes(2);
    expect(remote).toHaveBeenCalledOnce();
    const row = screen.getByRole('option', { name: /^Resource: pump,/ });
    expect(row).not.toHaveAttribute('aria-selected', 'true');
    enter();
    expect(resolve).not.toHaveBeenCalled();
    expect(tabs.getSnapshot().order).toEqual([]);
    fireEvent.keyDown(input(), { key: 'Escape' });
    const calls = search.mock.calls.length;
    await advance(2000);
    expect(search).toHaveBeenCalledTimes(calls);
  });

  it('opens the registered native detail only after the host verifies the selected resource', async () => {
    const item = hit('opaque-pick', 'Readable valve', 'exact', 'valve-42');
    const verified = { ...resolution(item), scopeValue: 'Display area' };
    let answer: unknown;
    const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => answer);
    const { tabs } = mount({ search: async () => searchAnswer([item]), resolve }, false, [nativeEntry]);
    show();
    query('Readable valve');
    await advance(40);

    enter();
    await advance(0);
    expect(input()).toHaveValue('Readable valve');
    expect(tabs.getSnapshot().order).toEqual([]);

    answer = { ...verified, reference: { ...verified.reference, incarnation: undefined } };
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
      { plugin: 'acme', contribution: 'widget-inspector', params: { area: 'east', connection: 'north', serial: 'valve-42' } },
    ]);
  });

  it('keeps the result in the palette when the plugin only offers its list', async () => {
    const item = hit('opaque-pick', 'valve');
    const { tabs } = mount({ search: async () => searchAnswer([item]), resolve: async () => resolution(item) });
    show();
    query('valve');
    await advance(40);
    enter();
    await advance(0);

    expect(input()).toHaveValue('valve');
    expect(document.querySelector('[data-palette-part="foot"]')).toHaveTextContent('No detail page is available for this resource.');
    expect(tabs.getSnapshot().order).toEqual([]);
  });

  it('sends only the verified native route to a new window and keeps the origin on cancellation or launch failure', async () => {
    const item = hit('opaque-pick', 'valve');
    const late = deferred<unknown>();
    const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => resolution(item)).mockImplementationOnce(async () => late.promise);
    const failed = new Error('Could not launch');
    const open = vi.fn<NonNullable<PluginHostProps['windows']>['open']>().mockRejectedValue(failed);
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const unused = async () => {
      throw new Error('Unexpected native operation');
    };

    const { tabs } = mount({ search: async () => searchAnswer([item]), resolve }, true, [nativeEntry], undefined, {
      name: async () => 'main', list: async () => [{ name: 'main', kind: 'workspace' }], open, on: () => () => undefined,
      viewport: async () => undefined, close: unused, focus: unused, place: unused, beginDrag: unused, moveDrag: unused, endDrag: unused, cancelDrag: unused, respondDrop: unused, emit: unused,
    });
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
    const session = JSON.parse(open.mock.calls[0]?.[0] ?? '') as { tabs: { active: string; tabs: unknown[] } };
    expect(session.tabs.tabs).toEqual([{
      id: session.tabs.active,
      route: { plugin: 'acme', contribution: 'widget-inspector', params: { area: 'east', connection: 'north', serial: 'object-valve' } },
    }]);
    expect(warn).toHaveBeenCalledWith('[window] the window could not be opened', failed);
    expect(tabs.getSnapshot()).toBe(before);
  });

  it('reverifies the resource before discarding a draft and navigating', async () => {
    const item = hit('opaque-pick', 'valve');
    let available = true;
    const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => available ? resolution(item) : undefined);
    const { tabs } = mount({ search: async () => searchAnswer([item]), resolve }, false, [nativeEntry]);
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

    available = false;
    fireEvent.click(within(screen.getByRole('dialog', { name: 'Discard unsaved changes?' })).getByRole('button', { name: 'Discard' }));
    await advance(0);
    expect(resolve).toHaveBeenCalledTimes(2);
    const after = tabs.getSnapshot();
    expect(after.tabs[after.active ?? '']).toMatchObject({ location: { route: list }, flags: { unsaved: true } });
  });
});
