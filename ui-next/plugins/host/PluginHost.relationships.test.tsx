import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import type { ContextV1, DetailPageV1, DetailView } from '@omniviewdev/runtime/ui/pages/v1';
import { openResource } from '@omniviewdev/runtime/api';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type { ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import {
  createActivityFeed,
  type ActivityFeed,
  type ActivityRecordLike,
} from '../../shell/panel/activity';
import { task } from '../../shell/panel/operations/testing';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { neighbourhood, node } from '../../graph/testing';
import { installDialog } from '../../shell/palette/testing';
import { recordedState } from '../../shell/settings/model/testing';
import { acme } from '../testing';
import type { GraphSource } from './relationships/graphHost';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { createSourceDouble, link } from './relationships/testing';
import type { HostRoute } from './pages/route';

// The Relationships section through the host, against an invented plugin (Acme) whose detail page reports the reference of the object it shows and contributes no extension strip: the host draws the section in the Overview all the same, binds the
// neighbourhood once for the plugin, the connection and the object, and asks the host to read it again when the page's Refresh is asked. The binding is a double that says what the test says: what the host does for a binding is the host's.

const hub = vi.hoisted((): { use: undefined | ((binding: unknown) => unknown) } => ({
  use: undefined,
}));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => {
  const original = await importOriginal<typeof RuntimeApi>();
  return {
    ...original,
    // The host's own hook is the double, whether the binding is made yet or not: a hook that was one implementation for a render and another for the next would not keep its order.
    useGraphBinding: (binding: unknown) =>
      hub.use !== undefined
        ? hub.use(binding)
        : original.useGraphBinding(binding as Parameters<typeof original.useGraphBinding>[0]),
  };
});

const REFERENCE: ResourceReference = {
  address: {
    provider: 'acme',
    authority: 'saved',
    type: 'sprockets',
    scope: [{ dimension: 'bay', value: 'east' }],
    id: 'alpha',
  },
};

const view: DetailView = {
  state: { role: 'running', label: 'Running' },
  facts: [{ text: 'Sprocket' }],
  tabs: {
    overview: {
      kind: 'overview',
      sections: [
        {
          id: 'details',
          kind: 'kv',
          title: 'Details',
          rows: [{ label: 'Bay', cell: { kind: 'text', text: 'east' } }],
        },
      ],
    },
  },
};

/** What the page reports of the object it shows: `reference` is what the host reads the neighbourhood of. */
const pageOf = (
  reference: ResourceReference | undefined,
  shown: DetailView = view,
): DetailPageV1 => ({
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
      view: shown,
      refreshing: false,
      refresh: async () => undefined,
    },
    ...(reference === undefined ? {} : { resourceReference: reference }),
  }),
});

const plugins = (reference: ResourceReference | undefined, shown?: DetailView) => {
  const entries: readonly PluginEntry[] = [
    {
      id: 'acme',
      name: 'Acme plugin',
      phase: 'ready',
      contribution: acme({ pages: { ...acme().pages, sprocket: pageOf(reference, shown) } }),
    },
  ];
  return { getSnapshot: () => entries, subscribe: () => () => undefined };
};

/** A detail page of the plugin that shows a gadget. The plugin's own mapping of an address to its page (`palette.resourceTarget`) gives it for a gadget, and none for any other kind. */
const gadgetPage: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/gadgets',
  definition: {
    kind: 'Gadget',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: (context: ContextV1) => ({
    scope: [{ label: 'Connection', icon: 'server', text: context.route.connection ?? 'none' }],
    source: { state: { kind: 'ready' }, view, refreshing: false, refresh: async () => undefined },
  }),
};

/** The plugin with the page of a gadget, and the page of the sprocket that reports `reference`; and another plugin that has a page of a gadget of its own. */
const pluginsWithGadgets = (reference: ResourceReference) => {
  const resourceTarget: NonNullable<
    NonNullable<PluginEntry & { phase: 'ready' }>['contribution']['palette']
  >['resourceTarget'] = ({ type, id }) =>
    type === 'gadgets' ? { page: 'gadget', params: { name: id } } : undefined;
  const contribution = acme({
    pages: { ...acme().pages, sprocket: pageOf(reference), gadget: gadgetPage },
    palette: { resourceTarget },
  });
  const elsewhere = acme({
    pages: { ...acme().pages, gadget: gadgetPage },
    palette: { resourceTarget },
  });
  const entries: readonly PluginEntry[] = [
    { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution },
    { id: 'other', name: 'Other plugin', phase: 'ready', contribution: elsewhere },
  ];
  return { getSnapshot: () => entries, subscribe: () => () => undefined };
};

const noShells = Object.freeze([]);

/** The page, its lazily read section and the reads behind it each take turns, and a first render of the host is slow on a busy machine: what is waited for is an event, with room. */
const LONG = { timeout: 8000 };
const deep = (connection: string): HostRoute => ({
  plugin: 'acme',
  page: 'sprocket',
  connection,
  params: { name: 'alpha', bay: 'east' },
});

/** The window's graph sources over a binding that says `around` of a neighbourhood, and keeps what it was asked. The setting records no connection: the section reads all the same. */
function sourceOf(around: GraphNeighbourhood) {
  const { source: sources, asked, double } = createSourceDouble(around);
  hub.use = double.use as (binding: unknown) => unknown;
  const source: GraphSource = {
    ...sources,
    recorded: {
      getSnapshot: () => RECORDED,
      subscribe: () => () => undefined,
      markNoticed: async () => undefined,
    },
    offered: () => true,
  };
  return { source, asked, double };
}

/** The setting records no connection, and answers the one state each time it is read, as a store does. */
const RECORDED = recordedState([]);

const ALPHA = node('sprockets', 'alpha', 0, 'live', [['bay', 'east']]);
const TWO = neighbourhood(
  [ALPHA, node('gadgets', 'g', 1), node('gadgets', 'h', 1)],
  [
    link(0, 1, 'uses', { origin: 'live', from: '' }),
    link(0, 2, 'uses', { origin: 'live', from: '' }),
  ],
);

function mount(
  entries: PluginHostProps['plugins'],
  graph: GraphSource | undefined,
  route: HostRoute = deep('north'),
  activity?: ActivityFeed,
) {
  const props: PluginHostProps = {
    plugins: entries,
    inventory: 'ready',
    link: route,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
    ...(graph === undefined ? {} : { graph }),
    ...(activity === undefined ? {} : { activity }),
  };
  return { ...render(<PluginHost {...props} />), user: userEvent.setup() };
}

beforeEach(() => {
  installDialog();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.location.hash = '';
});

describe('the Relationships section of a detail page', () => {
  it('is drawn in the Overview for a plugin with no extension strip, read once for the plugin, the connection and the object, with the kinds named by the plugin', async () => {
    const { source, asked } = sourceOf(TWO);
    mount(plugins(REFERENCE), source);

    const section = await waitFor(() => {
      const found = document.querySelector<HTMLElement>(
        '[data-detail-section="host/relationships"]',
      );
      expect(found).not.toBeNull();
      return found!;
    }, LONG);
    const rows = within(within(section).getByRole('list', { name: 'Uses' })).getAllByRole(
      'listitem',
    );
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent('Gadget');
    expect(within(section).getByRole('img', { name: 'Live' })).toBeInTheDocument();
    // After the plugin's own sections.
    expect(
      document.querySelector('[data-detail-section="details"]')?.compareDocumentPosition(section),
    ).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(asked).toHaveLength(1);
    expect(asked[0]).toMatchObject({
      target: {
        pluginID: 'acme',
        route: { connection: 'north' },
        reference: { address: { ...REFERENCE.address, authority: 'current' } },
      },
      up: 1,
      down: 1,
    });
  });

  it("asks the host to read again when the page's Refresh is asked", async () => {
    const { source, double } = sourceOf(TWO);
    const { user } = mount(plugins(REFERENCE), source);
    await screen.findByRole('list', { name: 'Uses' }, LONG);

    await user.click(screen.getByRole('button', { name: 'Refresh alpha' }));
    await waitFor(() => {
      expect(double.refreshed()).toBe(1);
    }, LONG);
  });

  it('opens the page of a related resource, as a link does, when the plugin that serves it has a page that shows it, whichever plugin that is, and says by a mark that no page shows the others', async () => {
    const abroad = node('gadgets', 'z', 1);
    const answerOf = neighbourhood(
      [
        ALPHA,
        node('gadgets', 'g', 1),
        node('sprockets', 'x', 1),
        { ...abroad, resource: { ...abroad.resource, pluginID: 'other' } },
      ],
      [
        link(0, 1, 'uses', { origin: 'live', from: '' }),
        link(0, 2, 'uses', { origin: 'live', from: '' }),
        link(0, 3, 'uses', { origin: 'live', from: '' }),
      ],
    );
    const { source } = sourceOf(answerOf);
    const { user } = mount(pluginsWithGadgets(REFERENCE), source);

    const list = await screen.findByRole('list', { name: 'Uses' }, LONG);
    // A gadget has a page of the plugin and one of another plugin has the page of that plugin; a sprocket is claimed by a detail page that the plugin's mapping does not give, so it has no page, and says so.
    expect(within(list).getAllByRole('listitem')).toHaveLength(3);
    const links = within(list).getAllByRole('link');
    expect(links.map((link) => link.getAttribute('href'))).toEqual([
      '#/acme/gadget?name=g&connection=north',
      '#/other/gadget?name=z&connection=north',
    ]);
    expect(within(list).getAllByRole('img', { name: 'No page' })).toHaveLength(1);
    await user.click(links[1]);

    expect(await screen.findByRole('heading', { level: 1, name: 'z' }, LONG)).toBeInTheDocument();
  });

  it('says the runtime how the window opens a resource while it is drawn, so that `openResource` opens the page that shows it, and says it can not once the window is gone', async () => {
    const { source } = sourceOf(TWO);
    const view = mount(pluginsWithGadgets(REFERENCE), source);
    await screen.findByRole('list', { name: 'Uses' }, LONG);
    const at = (plugin: string, type: string) => ({
      plugin,
      connection: 'north',
      reference: { address: { provider: 'acme', type, scope: [], id: 'z' } },
    });

    expect(openResource(at('acme', 'sprockets'))).toBe('unavailable');
    expect(openResource(at('other', 'gadgets'))).toBe('opened');
    expect(await screen.findByRole('heading', { level: 1, name: 'z' }, LONG)).toBeInTheDocument();

    view.unmount();
    expect(openResource(at('other', 'gadgets'))).toBe('unavailable');
  });

  it('is not drawn when the object has nothing related to it, and nothing is said of a page that reports no object', async () => {
    const empty = sourceOf(neighbourhood([ALPHA]));
    mount(plugins(REFERENCE), empty.source);
    await waitFor(() => {
      expect(empty.asked).toHaveLength(1);
    }, LONG);
    expect(
      await screen.findByRole('heading', { level: 1, name: 'alpha' }, LONG),
    ).toBeInTheDocument();
    expect(document.querySelector('[data-detail-section="host/relationships"]')).toBeNull();
    cleanup();

    const unreported = sourceOf(TWO);
    mount(plugins(undefined), unreported.source);
    expect(
      await screen.findByRole('heading', { level: 1, name: 'alpha' }, LONG),
    ).toBeInTheDocument();
    expect(unreported.asked).toHaveLength(0);
    expect(document.querySelector('[data-detail-section="host/relationships"]')).toBeNull();
  });

  it('is not drawn in a window that has no graph source, and the page is drawn as it was', async () => {
    mount(plugins(REFERENCE), undefined);

    expect(
      await screen.findByRole('heading', { level: 1, name: 'alpha' }, LONG),
    ).toBeInTheDocument();
    expect(document.querySelector('[data-detail-section="host/relationships"]')).toBeNull();
  });
});

describe('a tab of kind graph', () => {
  const topology: DetailView = {
    ...view,
    name: 'example.test',
    tabs: { overview: { kind: 'graph', down: 4, beside: <p>the notes</p> } },
  };
  const WALK = neighbourhood(
    [ALPHA, node('gadgets', 'www', 1), node('widgets', 'balancer', 2)],
    [link(0, 1, 'owns'), link(1, 2, 'exposes')],
    {
      indexing: ['gadgets', 'queues'].map((type) => ({
        plugin: 'acme',
        connection: 'north',
        type,
        state: 'indexed',
        polled: true,
      })),
    },
  );

  it('draws the object of the page, what it owns and what that exposes, for a page that says only how far', async () => {
    const { source: sources, asked, double } = sourceOf(WALK);
    const readAtList: number[] = [];
    const refreshLinks = vi.fn((request: Parameters<typeof sources.refreshLinks>[0]) => {
      readAtList.push(double.refreshed());
      return sources.refreshLinks(request);
    });
    const { user } = mount(plugins(REFERENCE, topology), { ...sources, refreshLinks });

    const graph = await screen.findByRole('group', { name: /^Graph, 3 resources/ }, LONG);
    for (const name of ['example.test', 'www', 'balancer']) {
      expect(within(graph).getByText(name, { exact: true })).toBeInTheDocument();
    }

    expect(screen.getByText('the notes')).toBeInTheDocument();
    expect(asked).toHaveLength(1);
    expect(asked[0]).toMatchObject({ up: 1, down: 4, links: 'strong' });

    await user.click(screen.getByRole('button', { name: 'Refresh example.test' }));
    await waitFor(() => {
      expect(double.refreshed()).toBeGreaterThan(0);
    }, LONG);
    // The person's Refresh has the connection list again what nothing keeps current.
    expect(refreshLinks).toHaveBeenCalledExactlyOnceWith({
      pluginID: 'acme',
      route: { connection: 'north' },
      types: ['gadgets'],
    });
    expect(readAtList[0], 'the page reads first').toBeGreaterThan(0);
  });

  it('has what a person changed listed again when the action ends, on whatever page the window is', async () => {
    const { source: sources } = sourceOf(WALK);
    const refreshLinks = vi.fn(sources.refreshLinks);
    const { feed, push } = createActivityFeed({
      cancel: async () => undefined,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
    });
    mount(plugins(undefined), { ...sources, refreshLinks }, deep('north'), feed);
    const ran = (state: 'running' | 'succeeded'): ActivityRecordLike => ({
      ...task('edit', {
        state,
        createdAt: new Date(Date.now() + 1000).toISOString(),
        source: {
          pluginID: 'acme',
          connectionID: 'north',
          resource: { route: { connection: 'north' }, reference: REFERENCE },
        },
      }),
      actor: { kind: 'you' },
      action: { id: 'edit', label: 'Edit', scope: 'instance', effect: 'write', digest: '' },
    });
    act(() => {
      push([ran('running')], undefined);
    });
    expect(refreshLinks).not.toHaveBeenCalled();
    act(() => {
      push([ran('succeeded')], undefined);
    });
    expect(refreshLinks).toHaveBeenCalledExactlyOnceWith({
      pluginID: 'acme',
      route: { connection: 'north' },
      types: [REFERENCE.address.type],
      written: true,
    });
  });

  it('says that there is none to draw on a page that names no resource, and in a window that has no graph source', async () => {
    const { source, asked } = sourceOf(WALK);
    mount(plugins(undefined, topology), source);
    expect(await screen.findByText('The graph can’t be drawn here', {}, LONG)).toBeInTheDocument();
    expect(asked).toHaveLength(0);
    cleanup();

    mount(plugins(REFERENCE, topology), undefined);
    expect(await screen.findByText('The graph can’t be drawn here', {}, LONG)).toBeInTheDocument();
  });
});
