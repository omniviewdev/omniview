import type * as api from '@omniviewdev/runtime/api';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ContextV1, CustomPageContextV1, DetailPageV1, SidebarContextV1 } from '../contract/v1';
import { acme, answering, widgetPage, WIDGETS } from '../testing';
import type { ConnectionsApi, StateRecord } from './connections/api';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import type { HostRoute } from './route';

// The settings of a plugin's connections (LH5) through the host: which pages are given `context.settings.connection`, and whose plugin it is bound to. The accessor itself is tested where it is (`connectionSettings.test.ts`).

const service = vi.hoisted(() => ({ GetConnectionSettings: vi.fn(), CommitConnectionSettings: vi.fn(), ResetConnectionSettings: vi.fn() }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({ ...(await importOriginal<typeof api>()), SettingsService: service }));

const seen: { custom?: CustomPageContextV1; detail?: ContextV1; list?: ContextV1; sidebar?: SidebarContextV1 } = {};

function Probe({ context }: { readonly context: CustomPageContextV1 }) {
  seen.custom = context;
  return <h1>Probe</h1>;
}

const detail: DetailPageV1 = {
  kind: 'detail',
  definition: { kind: 'Sprocket', tile: { icon: 'box' }, identity: { name: 'name', facets: [] }, list: { page: 'widgets', label: 'Widgets' }, tabs: [{ id: 'overview', label: 'Overview' }] },
  usePage: (context) => {
    seen.detail = context;
    return { scope: [{ label: 'Connection', icon: 'server', text: 'north' }], source: { state: { kind: 'loading' }, view: undefined, refreshing: false, refresh: async () => undefined } };
  },
};

const plugin = (id: string): PluginEntry => ({
  id,
  name: `${id} plugin`,
  phase: 'ready',
  contribution: acme({
    pages: {
      widgets: widgetPage('Widgets', (context) => {
        seen.list = context;
        return answering(WIDGETS)(context);
      }),
      probe: { kind: 'custom', scope: 'plugin', title: 'Probe', icon: 'house', Body: Probe },
      sprocket: detail,
    },
    sidebar: { label: 'Navigation', title: id, nodes: [{ id: 'widgets', label: 'Widgets', icon: 'box' }], useNodes: (context) => {
      seen.sidebar = context;
      return undefined;
    } },
  }),
});

const record = (id: string): StateRecord => ({ connection: { id, name: id }, readiness: 'CONNECTED' });
const connections: ConnectionsApi = {
  check: vi.fn(async () => Promise.resolve({ status: 'CONNECTED' })),
  stop: vi.fn(async () => Promise.resolve(undefined)),
  remove: vi.fn(async () => Promise.resolve()),
  rename: vi.fn(async () => Promise.resolve()),
  load: vi.fn(async () => Promise.resolve([])),
  states: vi.fn(async () => Promise.resolve({ acme: [record('north-1')], other: [record('east-3')] })),
  start: vi.fn(async () => Promise.resolve({ status: 'CONNECTED' })),
  onStatus: () => () => undefined,
  onSync: () => () => undefined,
};

const entries = [plugin('acme'), plugin('other')];

function mount(link: HostRoute) {
  const props: PluginHostProps = { plugins: { getSnapshot: () => entries, subscribe: () => () => undefined }, inventory: 'ready', link, onRetry: vi.fn(), onRetryInventory: vi.fn(), connections };
  render(<PluginHost {...props} />);
}

const page = (name: string, connection?: string): HostRoute => ({ plugin: name, page: connection === undefined ? 'probe' : 'sprocket', connection, params: connection === undefined ? {} : { name: 'a' } });

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  service.GetConnectionSettings.mockResolvedValue({ settings: [], running: true, inSync: true, withheld: 0 });
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  vi.restoreAllMocks();
  for (const key of Object.keys(seen)) {
    Reflect.deleteProperty(seen, key);
  }
});

describe('the settings of a plugin\'s connections, given to its own pages', () => {
  it('gives a custom page `settings.connection` beside `settings.open`, bound to its plugin and to the connections that plugin lists', async () => {
    mount(page('acme'));
    await screen.findByRole('heading', { name: 'Probe' });
    const settings = seen.custom?.settings;

    expect(typeof settings?.open).toBe('function');
    await waitFor(async () => {
      expect(await settings?.connection?.read('north-1')).toMatchObject({ ok: true });
    });
    expect(service.GetConnectionSettings).toHaveBeenLastCalledWith('acme', 'north-1');
    service.GetConnectionSettings.mockClear();
    expect(await settings?.connection?.read('east-3')).toEqual({ ok: false, reason: 'failed' });
    expect(service.GetConnectionSettings).not.toHaveBeenCalled();
  });

  it('gives a detail page the same, with no `open`, bound to its own plugin whichever plugin has the connection the person has chosen', async () => {
    mount(page('other', 'east-3'));
    await waitFor(() => {
      expect(seen.detail?.settings?.connection).toBeDefined();
    });
    const settings = seen.detail?.settings;

    expect('open' in (settings ?? {})).toBe(false);
    await waitFor(async () => {
      expect(await settings?.connection?.read('east-3')).toMatchObject({ ok: true });
    });
    expect(service.GetConnectionSettings).toHaveBeenLastCalledWith('other', 'east-3');
    expect(await settings?.connection?.read('north-1')).toEqual({ ok: false, reason: 'failed' });
    expect(service.GetConnectionSettings).toHaveBeenCalledTimes(1);
  });

  it('gives neither a list page nor the sidebar anything of it', async () => {
    mount({ plugin: 'acme', page: 'widgets', connection: 'north-1', params: {} });
    await waitFor(() => {
      expect(seen.list).toBeDefined();
      expect(seen.sidebar).toBeDefined();
    });

    expect(seen.list?.settings).toBeUndefined();
    expect(seen.sidebar?.settings).toBeUndefined();
  });
});

