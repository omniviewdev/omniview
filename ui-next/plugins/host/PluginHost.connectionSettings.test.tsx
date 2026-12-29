import type * as api from '@omniviewdev/runtime/api';
import { act, cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore } from '../../shell';
import type {
  ContextV1,
  CustomPageContextV1,
  CustomPageV1,
  DetailPageV1,
  DetailSource,
  OverviewPageV1,
  ShellScopeFace,
  SidebarContextV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../testing';
import type { ConnectionsApi, StateRecord } from './connections/api';
import { unusedVerbs } from './home/homeTesting';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import type { HostRoute } from './pages/route';

// The settings of a plugin's connections (LH5) through the real host, with two plugins: the handle a page is given is bound to its own plugin, and only a detail page and a custom page have it, never an overview or the sidebar.

const service = vi.hoisted(() => ({
  GetConnectionSettings: vi.fn(),
  CommitConnectionSettings: vi.fn(),
  ResetConnectionSettings: vi.fn(),
}));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof api>()),
  SettingsService: service,
}));

type Told = {
  readonly plugin: string;
  readonly page: string;
  readonly context: ContextV1 | CustomPageContextV1;
};
const told: Told[] = [];
const sidebars: SidebarContextV1[] = [];

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  told.length = 0;
  sidebars.length = 0;
});

const connected = (id: string): StateRecord => ({
  connection: { id, name: id },
  readiness: 'CONNECTED',
});
const connections: ConnectionsApi = {
  ...unusedVerbs,
  states: async () => Promise.resolve({ acme: [connected('north')], beta: [connected('east')] }),
  start: async () => Promise.resolve({ status: 'CONNECTED' }),
  onStatus: () => () => undefined,
  onSync: () => () => undefined,
};
const loading = (): DetailSource => ({
  refreshing: false,
  refresh: async () => undefined,
  state: { kind: 'loading' },
  view: undefined,
});
const lane = (context: ContextV1): readonly ShellScopeFace[] => [
  { label: 'Connection', icon: 'server', text: context.route.connection ?? 'none' },
];
const detail = (plugin: string): DetailPageV1 => ({
  kind: 'detail',
  resourceType: 'type:acme/sprockets',
  definition: {
    kind: 'Sprocket',
    tile: { icon: 'box' },
    identity: { name: 'name', facets: [] },
    list: { page: 'widgets', label: 'Widgets' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: (context) => {
    told.push({ plugin, page: 'detail', context });
    return { scope: lane(context), source: loading() };
  },
});
const overview = (plugin: string): OverviewPageV1 => ({
  kind: 'overview',
  definition: {
    title: 'Overview',
    tile: { icon: 'server' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: (context) => {
    told.push({ plugin, page: 'overview', context });
    return { scope: lane(context), source: loading() };
  },
});
const custom = (plugin: string): CustomPageV1 => ({
  kind: 'custom',
  scope: 'connection',
  title: 'Custom',
  icon: 'settings',
  Body: ({ context }) => {
    told.push({ plugin, page: 'custom', context });
    return <p>custom of {plugin}</p>;
  },
});
const entry = (id: string): PluginEntry => {
  const base = acme();
  const useNodes = (context: SidebarContextV1) => {
    sidebars.push(context);

    return undefined;
  };

  return {
    id,
    name: `${id} plugin`,
    phase: 'ready',
    contribution: acme({
      pages: { ...base.pages, detail: detail(id), overview: overview(id), custom: custom(id) },
      sidebar: { ...base.sidebar, useNodes },
    }),
  };
};

const entries: readonly PluginEntry[] = [entry('acme'), entry('beta')];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
const at = (plugin: string, page: string, connection: string): HostRoute => ({
  plugin,
  page,
  connection,
  params: page === 'detail' ? { name: 'x' } : {},
});
const props = (link: HostRoute) => ({
  plugins,
  inventory: 'ready' as const,
  link,
  onRetry: () => undefined,
  onRetryInventory: () => undefined,
  panel: createPanelStore(),
  connections,
});
const seen = async (plugin: string, page: string) => {
  await act(async () => Promise.resolve());
  await vi.waitFor(() => {
    expect(told.some((each) => each.plugin === plugin && each.page === page)).toBe(true);
  });

  return told.findLast((each) => each.plugin === plugin && each.page === page)?.context;
};

describe("the settings of a plugin's connections, through the host", () => {
  it("gives a detail page a handle bound to its own plugin, which stays its plugin's when the window moves to the other", async () => {
    service.GetConnectionSettings.mockResolvedValue({
      settings: [],
      running: true,
      inSync: true,
      withheld: 0,
    });
    const view = render(<PluginHost {...props(at('acme', 'detail', 'north'))} />);
    const acmeHandle = (await seen('acme', 'detail'))?.settings?.connection;

    expect(await acmeHandle?.read('north')).toMatchObject({ ok: true });
    expect(service.GetConnectionSettings).toHaveBeenLastCalledWith('acme', 'north');
    expect(await acmeHandle?.read('east')).toEqual({ ok: false, reason: 'failed' });

    view.rerender(<PluginHost {...props(at('beta', 'detail', 'east'))} />);
    const betaHandle = (await seen('beta', 'detail'))?.settings?.connection;

    expect(betaHandle).not.toBe(acmeHandle);
    await betaHandle?.read('east');
    expect(service.GetConnectionSettings).toHaveBeenLastCalledWith('beta', 'east');
    expect(await betaHandle?.read('north')).toEqual({ ok: false, reason: 'failed' });
    await acmeHandle?.read('north');
    expect(service.GetConnectionSettings).toHaveBeenLastCalledWith('acme', 'north');
    expect(service.GetConnectionSettings).toHaveBeenCalledTimes(3);
  });

  it('gives a custom page the handle beside `open`, bound to its own plugin', async () => {
    service.GetConnectionSettings.mockResolvedValue({
      settings: [],
      running: true,
      inSync: true,
      withheld: 0,
    });
    render(<PluginHost {...props(at('beta', 'custom', 'east'))} />);
    const settings = (await seen('beta', 'custom'))?.settings;

    expect(Object.keys(settings ?? {}).sort()).toEqual(['connection', 'open', 'pickFolder']);
    await settings?.connection?.read('east');
    expect(service.GetConnectionSettings).toHaveBeenLastCalledWith('beta', 'east');
  });

  it('gives an overview page and the sidebar none', async () => {
    render(<PluginHost {...props(at('acme', 'overview', 'north'))} />);
    const page = await seen('acme', 'overview');
    await vi.waitFor(() => {
      expect(sidebars.length).toBeGreaterThan(0);
    });

    expect(Reflect.has(page ?? {}, 'settings')).toBe(false);
    expect(Reflect.has(sidebars.at(-1) ?? {}, 'settings')).toBe(false);
  });
});
