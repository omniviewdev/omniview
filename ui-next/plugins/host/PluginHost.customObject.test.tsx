import { Link } from '@omniviewdev/kit';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import type { CustomPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../testing';
import { unusedVerbs } from './home/homeTesting';
import type { ConnectionsApi } from './connections/api';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import type { HostRoute } from './pages/route';

afterEach(cleanup);

const KEY = 'north-57a082bd74';
const orders: CustomPageV1 = {
  kind: 'custom',
  scope: 'connection',
  title: 'Orders',
  icon: 'box',
  Body: () => <h1>Orders</h1>,
};
const order: CustomPageV1 = {
  kind: 'custom',
  scope: 'connection',
  title: 'Order',
  icon: 'box',
  definition: {
    kind: 'Order',
    tile: { icon: 'box', type: 'type:acme/orders' },
    identity: { name: 'name', facets: ['region'] },
    list: { page: 'orders', label: 'Orders' },
  },
  Body: ({ context }) => (
    <>
      <h1>{context.route.params.name}</h1>
      <input aria-label="Draft" />
      <button
        type="button"
        onClick={() => {
          context.setParams({ ...context.route.params, tab: 'history' }, { history: 'push' });
        }}
      >
        History
      </button>
      <Link to={{ page: 'order', params: { name: 'a', region: 'west' } }}>West</Link>
    </>
  ),
};
const contribution = () => {
  const { sidebar, pages } = acme();
  return acme({
    pages: { ...pages, orders, order },
    sidebar: {
      ...sidebar,
      nodes: [...sidebar.nodes, { id: 'orders', label: 'Orders', icon: 'box' }],
    },
  });
};

it('names the tab, the path and the list of an object, and keeps its Body while the parameters change; the path leads back to the list', async () => {
  const entries: readonly PluginEntry[] = [
    { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: contribution() },
  ];
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  const connections: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: [{ connection: { id: KEY, name: 'north' }, readiness: 'CONNECTED' }],
    }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const route: HostRoute = {
    plugin: 'acme',
    page: 'order',
    connection: KEY,
    params: { name: 'a', region: 'east' },
  };
  render(
    <PluginHost
      plugins={plugins}
      inventory="ready"
      onRetry={() => undefined}
      onRetryInventory={() => undefined}
      connections={connections}
      link={route}
    />,
  );
  await screen.findByRole('heading', { name: 'a' });
  expect(
    screen
      .getAllByRole('tab')
      .map((tab) => tab.textContent)
      .join(),
  ).toContain('a · Order');
  expect(
    within(screen.getByRole('tree')).getByRole('treeitem', { name: /Orders/ }),
  ).toHaveAttribute('aria-selected', 'true');
  expect(screen.getByRole('contentinfo').textContent).toMatch(/Orders.*a/);
  const draft = screen.getByLabelText<HTMLInputElement>('Draft');
  act(() => {
    screen.getByRole('button', { name: 'History' }).click();
  });
  await waitFor(() => {
    expect(screen.getByLabelText('Draft')).toBe(draft);
  });
  expect(
    screen
      .getAllByRole('tab')
      .map((tab) => tab.textContent)
      .join(),
  ).toContain('a · Order');
  act(() => {
    within(screen.getByRole('contentinfo')).getByRole('button', { name: 'Orders' }).click();
  });
  expect(await screen.findByRole('heading', { name: 'Orders' })).toBeInTheDocument();
});
