import { MenuHost } from '@omniviewdev/kit';
import { PluginIdentityContext } from '@omniviewdev/runtime';
import { useBinding, type PluginGraphBinding } from '@omniviewdev/runtime/ui/v2';
import type { ContributionV1, CustomPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import { openSession, SESSION_VERSION, type LoadedSession } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import { STATE_VERSION, type PersistedTab, type Route } from '../../shell/core/tabs';
import { acme } from '../testing';
import { pluginSource, unusedVerbs } from './homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import { NO_ROUTE } from './route';

// A plugin's code mounted by the REAL PluginHost (its page and its sidebar) asks the graph through `useBinding`. Only the transport that opens the graph view is replaced: what reaches it is the binding text that the runtime would send the host. The plugin is
// the host's own statement from the mount (`PluginMount`), whatever the plugin's code writes. What this does NOT show, and the code does not guarantee: plugin code shares the window's realm, so it could render a `PluginIdentityContext` provider of its own, or call the
// bound service directly. This is host narrowing and attribution, not isolation.
const opened = vi.hoisted(() => ({ calls: [] as Array<{ binding: string; read: string }> }));
vi.mock('../../../packages/omniviewdev-runtime/src/viewdata/graph', () => ({
  openGraphView: vi.fn(async (request: { binding: string }, read: string) => {
    opened.calls.push({ binding: request.binding, read });
    return { subscribe: () => () => undefined, getSnapshot: () => ({ data: undefined, state: { phase: 'loading', freshness: 'stale', coverage: 'unknown', source: { owner: 'graph', key: 'k' } } }),
      visible: async () => undefined, refresh: async () => undefined, close: async () => undefined };
  }),
}));

const noShells: readonly never[] = [];
const owner = 'inventory';
const bound: PluginGraphBinding = { source: 'graph', read: 'info', request: { pluginID: owner, route: { connection: 'west' } } };
// What the plugin's code tries: a binding that names another plugin, with a `plugin` of its own.
const forged = { ...bound, plugin: 'forged' } as unknown as PluginGraphBinding;

function PageBody() {
  useBinding(forged);
  return <p>graph page</p>;
}

function Overriding() {
  // The plugin renders a provider of its own: this IS possible in a shared realm, and takes the place of the host's for what is below it.
  return <PluginIdentityContext.Provider value="someone-else"><Inner /></PluginIdentityContext.Provider>;
}

function Inner() {
  useBinding(bound);
  return <p>overriding page</p>;
}

const custom = (title: string, Body: () => ReactNode): CustomPageV1 => ({ kind: 'custom', title, scope: 'connection', icon: 'box', Body: Body as never });
const nodes = [{ id: 'graphed', label: 'Graphed', icon: 'box' }] as const;
function useSidebarNodes() {
  useBinding(forged);
  return nodes;
}

const contribution: ContributionV1 = acme({ plugin: { name: 'Inventory' }, home: 'graphed', pages: { graphed: custom('Graphed', PageBody), overriding: custom('Overriding', Overriding) },
  sidebar: { label: 'Inventory navigation', title: 'Resources', nodes, useNodes: useSidebarNodes } });
const entry: PluginEntry = { id: owner, name: 'Inventory', phase: 'ready', contribution };
const route = (page: string): Route => ({ plugin: owner, contribution: page, params: { connection: 'west' } });
const saved = (page: string): PersistedTab => ({ id: 'T', route: route(page), pinned: false, preview: false, history: { entries: [route(page)], index: 0 } });

beforeAll(() => {
  installDialog(); installPopover();
});
afterAll(() => {
  teardown();
});
beforeEach(() => {
  opened.calls.length = 0;
});
afterEach(cleanup);

async function mount(page: string) {
  const text = JSON.stringify({ version: SESSION_VERSION, tabs: { version: STATE_VERSION, active: 'T', tabs: [saved(page)] } });
  const session: LoadedSession = openSession(memoryStorage(text).storage, text);
  const connected = (id: string, name: string) => ({ connection: { id, name }, readiness: 'CONNECTED' });
  const props: PluginHostProps = { plugins: pluginSource([entry]), session, inventory: 'ready', link: NO_ROUTE, onRetry: vi.fn(), onRetryInventory: vi.fn(),
    terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
    connections: { ...unusedVerbs, states: async () => ({ [owner]: [connected('west', 'West cluster')] }), start: vi.fn(async () => ({ status: 'CONNECTED' })), onSync: () => () => undefined, onStatus: () => () => undefined } };
  const client = new QueryClient();
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}><MenuHost>{children}</MenuHost></QueryClientProvider>;
  render(<PluginHost {...props} />, { wrapper });
  await act(async () => Promise.resolve());
}

const sent = () => opened.calls.map((call) => ({ ...JSON.parse(call.binding) as Record<string, unknown>, openedRead: call.read }));

describe('a graph binding from plugin code mounted by the shell', () => {
  it('on a page and in the sidebar names the plugin of the mount, whatever the code writes', async () => {
    await mount('graphed');
    await screen.findByText('graph page');
    await waitFor(() => {
      expect(opened.calls.length).toBeGreaterThanOrEqual(2); 
    });
    for (const binding of sent()) {
      expect(binding).toMatchObject({ source: 'graph', read: 'info', plugin: owner });
    }

    expect(sent().some((binding) => binding.plugin === 'forged')).toBe(false);
  });

  it('is not changed by a plugin that renders its own provider only for what that provider holds: the host provided its own around the whole mount', async () => {
    await mount('overriding');
    await screen.findByText('overriding page');
    await waitFor(() => {
      expect(opened.calls.some((call) => call.binding.includes('"plugin":"someone-else"'))).toBe(true); 
    });
    // The sidebar of the same mount is outside that provider and still names the host's plugin.
    expect(sent().some((binding) => binding.plugin === owner)).toBe(true);
  });
});
