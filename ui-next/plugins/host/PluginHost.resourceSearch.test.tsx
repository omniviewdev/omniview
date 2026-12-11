import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { acme, startedOn } from '../testing';
import { HOME_ROUTE } from './hostPages';
import { PluginHost } from './PluginHost';
import * as palette from './palette';
import type { PluginEntry } from './pluginStore';
import type { ObservedResourceTransport } from './resourceSearch';
import { NO_ROUTE } from './route';
import { deferred } from './scopes/testing';

const entries: readonly PluginEntry[] = [{ id: 'acme', name: 'Acme', phase: 'ready', contribution: acme() }];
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

function mount(transport: ObservedResourceTransport, started = false, installed = entries) {
  const create = vi.spyOn(palette, 'createHostPalette');
  const plugins = { getSnapshot: () => installed, subscribe: () => () => undefined };
  render(<PluginHost plugins={plugins} inventory="ready" link={NO_ROUTE} onRetry={() => undefined} onRetryInventory={() => undefined}
    resourceSearch={transport} session={started ? startedOn(installed) : undefined} />);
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

describe('observed resources through the host palette', () => {
  it('queries the local host before the remote debounce, ranks actual name matches and speaks incomplete coverage', async () => {
    const search = vi.fn(async (text: string) => searchAnswer([
      text === 'widge' ? hit('exact', 'widge') : hit('near', 'wigdet', 'typo'),
    ], true));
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
    expect(screen.getByText('Resources: Observed results limited')).toBeVisible();

    query('widge');
    await advance(40);
    expect(options()[0]).toHaveAccessibleName(/^Resource: widge,/);
    query('wigdte');
    await advance(40);
    expect(options()[0]).toHaveAccessibleName(/^Resource: wigdet,/);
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

  it('holds out-of-date rows inert, aborts an entered result on new input and ignores its late resolution', async () => {
    const found = hit('first', 'pump');
    const late = deferred<unknown>();
    const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => late.promise);
    const { tabs } = mount({ search: async text => searchAnswer(text === 'pump' ? [found] : []), resolve });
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

  it('does not open a resolved identity after the originating tab changes', async () => {
    const item = hit('pump', 'pump');
    const late = deferred<unknown>();
    const { tabs } = mount({
      search: async () => searchAnswer([item]),
      resolve: async () => late.promise,
    }, true);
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

  it.each([
    ['Control assembly', 'Control assembly'],
    [undefined, 'catalog::v1::Widget'],
    [' ', 'catalog::v1::Widget'],
  ])('shows catalog kind presentation %j or the intact native type', async (kindLabel, kind) => {
    const item = { ...hit('opaque-pick', 'valve'), kindLabel };
    mount({ search: async () => searchAnswer([item]), resolve: async () => resolution(item) });
    show();
    query('valve');
    await advance(40);
    expect(screen.getByRole('option', { name: /^Resource: valve,/ })).toHaveTextContent(kind);

    enter();
    await advance(0);
    expect(screen.getByRole('heading', { name: 'valve' })).toBeVisible();
    expect(screen.getByText(kind, { exact: true })).toBeVisible();
  });

  it('resolves the chosen identity, refuses a retired row, then opens only a read-only, transient identity page', async () => {
    const item = hit('opaque-pick', 'object-valve', 'exact', 'object-valve');
    let allowed = false;
    const resolve = vi.fn<ObservedResourceTransport['resolve']>(async () => allowed ? resolution(item) : undefined);
    const { tabs, store } = mount({ search: async () => searchAnswer([item]), resolve });
    show();
    query('object-valve');
    await advance(40);
    enter();
    await advance(0);
    expect(input()).toHaveValue('object-valve');
    expect(tabs.getSnapshot().order).toEqual([]);

    allowed = true;
    enter();
    await advance(0);
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'object-valve' })).toBeVisible();
    expect(screen.getByText('Resource identifier')).toBeVisible();
    expect(screen.getByText('Scope')).toBeVisible();
    expect(screen.getByText('east')).toBeVisible();
    expect(screen.getByText('Read-only identity. Verified when opened.')).toBeVisible();
    expect(JSON.stringify(tabs.serialise())).not.toContain('opaque-pick');
    expect(JSON.stringify(tabs.serialise())).not.toContain('object-valve');
    expect(JSON.stringify(store.serialise())).not.toContain('observed-resource');

    await advance(1100);
    expect(resolve).toHaveBeenCalledTimes(2);
  });
});
