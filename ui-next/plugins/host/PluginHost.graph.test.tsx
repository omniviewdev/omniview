import type { Cancellable } from '@omniviewdev/runtime/api';
import type { ContextV1, DetailPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { GraphHostV1, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../../shell/palette/testing';
import { acme } from '../testing';
import type { PageGraphSource } from './relationships/graphHost';
import { registerHostPage } from '../../shell/hostPages';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import type { HostRoute } from './pages/route';

// `ctx.graph` through the host, against an invented plugin (Acme) whose detail page asks of it. What is under test is what the host does: every plugin page has the handle, whatever the window records; a read is made under the plugin of the page
// and with the authority that is current for the resource's kind; and `show` opens the Graph page in a new tab for the page's own plugin and no other.

const reference = (authority: string): ResourceReference => ({
  address: {
    provider: 'acme',
    authority,
    type: 'sprockets',
    scope: [{ dimension: 'bay', value: 'east' }],
    id: 'alpha',
  },
});
const target = (pluginID: string) => ({
  pluginID,
  route: { connection: 'north' },
  reference: reference('saved'),
});

/** What the page does with the handle: a read of the resource, and the two resources it may ask the Graph page to show. */
function Asks({ graph }: { readonly graph: GraphHostV1 }) {
  const [said, setSaid] = useState('');
  return (
    <div>
      <p>{said}</p>
      <button
        type="button"
        onClick={() => {
          graph.history({ target: target('acme') }).then(
            (answer) => {
              setSaid(`versions ${String(answer.versions.length)}`);
            },
            () => undefined,
          );
        }}
      >
        Read
      </button>
      <button
        type="button"
        onClick={() => {
          graph.show({ target: target('acme') });
        }}
      >
        Show in Graph
      </button>
      <button
        type="button"
        onClick={() => {
          const result = graph.show({ target: target('other') });
          setSaid(result.ok ? 'shown' : result.reason);
        }}
      >
        Show another
      </button>
    </div>
  );
}

const sprocketPage: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/sprockets',
  definition: {
    kind: 'Sprocket',
    tile: { icon: 'box' },
    identity: { name: 'name', facets: ['bay'] },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: (context: ContextV1) => ({
    scope: [{ label: 'Connection', icon: 'server', text: context.route.connection ?? 'none' }],
    source: {
      state: { kind: 'ready' },
      view: {
        state: { role: 'running', label: 'Running' },
        facts: [{ text: 'Sprocket' }],
        tabs: {
          overview: {
            kind: 'custom',
            content: context.graph === undefined ? null : <Asks graph={context.graph} />,
          },
        },
      },
      refreshing: false,
      refresh: async () => undefined,
    },
  }),
};

const entries: readonly PluginEntry[] = [
  {
    id: 'acme',
    name: 'Acme plugin',
    phase: 'ready',
    contribution: acme({ pages: { ...acme().pages, sprocket: sprocketPage } }),
  },
];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
const noShells = Object.freeze([]);
const deep: HostRoute = {
  plugin: 'acme',
  page: 'sprocket',
  connection: 'north',
  params: { name: 'alpha', bay: 'east' },
};

const answered = <T,>(value: T): Cancellable<T> =>
  Object.assign(Promise.resolve(value), { cancel: () => undefined });
const never = (): Cancellable<never> =>
  Object.assign(new Promise<never>(() => undefined), { cancel: () => undefined });

function source() {
  const history = vi.fn<PageGraphSource['reads']['history']>(() =>
    answered({
      versions: [],
      next: '',
      coverage: {
        partial: false,
        unobserved: [],
        unobservedTotal: 0,
        historyStart: '',
        beforeHistoryStart: false,
        skipped: [],
      },
      truncation: { truncated: false, causes: [] },
    }),
  );
  const pageGraph: PageGraphSource = {
    reads: {
      info: never,
      neighbourhood: never,
      linked: never,
      history,
      changes: never,
      find: never,
      path: never,
      diff: never,
      explain: never,
      dependents: never,
      coverage: never,
      catalog: never,
      actionRuns: never,
      open: never,
    },
    authority: { resolve: () => answered({ target: { authority: 'current', provider: 'acme' } }) },
  };
  return { pageGraph, history };
}

function mount(over: Partial<PluginHostProps> = {}) {
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: deep,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
    ...over,
  };
  return { ...render(<PluginHost {...props} />), user: userEvent.setup() };
}

beforeEach(() => {
  installDialog();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  // The Graph page of the build is not under test, and draws what it is given: the route it was opened with.
  registerHostPage({
    id: 'graph',
    title: 'Graph',
    icon: 'network',
    singleton: false,
    Page: ({ tabs, tabId }) => {
      const route = tabs.getSnapshot().tabs[tabId]?.location.route;
      return (
        <p data-testid="graph-route">
          {JSON.stringify(route !== undefined && 'params' in route ? route.params : undefined)}
        </p>
      );
    },
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.location.hash = '';
});

describe('the graph handle a page is given', () => {
  it('reads under the plugin of the page, with the authority that is current, in a window that records nothing', async () => {
    const { pageGraph, history } = source();
    const { user } = mount({ pageGraph });
    await user.click(await screen.findByRole('button', { name: 'Read' }));

    expect(await screen.findByText('versions 0')).toBeInTheDocument();
    expect(history.mock.calls).toEqual([
      ['acme', { target: { ...target('acme'), reference: reference('current') } }],
    ]);
  });

  it('opens the Graph page in a new tab for the resource the page named', async () => {
    const { user } = mount({ pageGraph: source().pageGraph });
    await user.click(await screen.findByRole('button', { name: 'Show in Graph' }));

    const route = JSON.parse(
      (await screen.findByTestId('graph-route')).textContent ?? '{}',
    ) as Record<string, string>;
    expect(route).toEqual({
      plugin: 'acme',
      connection: 'north',
      resource: JSON.stringify([
        'omniview.address.v1',
        'acme',
        'saved',
        'sprockets',
        [['bay', 'east']],
        'alpha',
      ]),
    });
  });

  it('shows no resource of another plugin, and says why', async () => {
    const { user } = mount({ pageGraph: source().pageGraph });
    await user.click(await screen.findByRole('button', { name: 'Show another' }));

    expect(
      await screen.findByText('The request does not name a resource of this plugin.'),
    ).toBeInTheDocument();
    expect(screen.queryByTestId('graph-route')).toBeNull();
  });
});
