import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { use, useState } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  ContributionV1,
  CustomPageV1,
  PaneContextV1,
  SidebarNodeV1,
  SidebarPaneV1,
  TreeV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { createPanelStore } from '../../shell';
import { installPopover, teardown } from '../../shell/notices/testing';
import { ColumnLayoutsContext, createColumnLayouts } from '../../page/columnLayout';
import { fakeBackend } from '../../page/columnLayout/testing';
import { acme } from '../testing';
import type { ConnectionsApi } from './connections/api';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import type { HostRoute } from './pages/route';

// A plugin with more trees in its sidebar (`SidebarV1.panes`), through the window: an invented plugin whose second tree is its orders, on a page of a connection and on its landing, which is read in none.

// jsdom has no modal dialog: stand-ins that open and close the element, as the attribute does.
const modal = HTMLDialogElement.prototype as unknown as {
  showModal?: () => void;
  close?: () => void;
};
modal.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

modal.close ??= function close(this: HTMLDialogElement) {
  this.removeAttribute('open');
};

/** The host's list of shells, which is not what these tests are about: none, and no question to a host that is not there. */
const NONE: readonly never[] = [];
const NO_SHELLS = { subscribe: () => () => undefined, getSnapshot: () => NONE };

const told: { nodes: PaneContextV1[]; header: PaneContextV1[] } = { nodes: [], header: [] };
const counted = vi.fn();
let answers: {
  nodes: (context: PaneContextV1) => readonly SidebarNodeV1[] | TreeV1 | undefined;
  header: SidebarPaneV1['useHeader'];
};

const landing: CustomPageV1 = {
  kind: 'custom',
  scope: 'plugin',
  title: 'Acme home',
  icon: 'house',
  Body: () => <h1>Acme home</h1>,
};
const all: CustomPageV1 = { ...landing, title: 'All orders', Body: () => <h1>All orders</h1> };

const ORDERS: readonly SidebarNodeV1[] = [
  {
    id: 'here',
    label: 'Here',
    icon: 'layers',
    expanded: true,
    children: [
      { id: 'gizmos', label: 'Gizmos', icon: 'box', page: 'gadgets', params: { kind: 'gizmo' } },
    ],
  },
  {
    id: 'everywhere',
    label: 'Everywhere',
    icon: 'layers',
    expanded: true,
    children: [{ id: 'all', label: 'All orders', icon: 'box' }],
  },
];

const orders: SidebarPaneV1 = {
  id: 'orders',
  title: 'Orders',
  icon: 'list',
  nodes: ORDERS,
  useTree: (context) => {
    told.nodes.push(context);
    const answer = answers.nodes(context);
    return answer === undefined
      ? { state: 'loading' }
      : 'state' in answer
        ? answer
        : { state: 'ready', nodes: answer };
  },
  useHeader: (context) => {
    told.header.push(context);
    return answers.header?.(context);
  },
};

const notes: SidebarPaneV1 = {
  id: 'notes',
  title: 'Notes',
  icon: 'file-text',
  nodes: [{ id: 'note', label: 'A note', icon: 'box', page: 'gadgets' }],
  size: 40,
  collapsed: true,
};

const plugin = (
  panes: readonly SidebarPaneV1[] | undefined,
  over: Partial<ContributionV1> = {},
): PluginEntry => ({
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme({
    pages: { ...acme().pages, landing, all },
    landing: 'landing',
    sidebar: {
      ...acme().sidebar,
      panes,
      useNodes: ({ route }) =>
        route.page === 'landing' || route.page === 'all'
          ? [{ id: 'places', label: 'Places', icon: 'box', page: 'landing' }]
          : undefined,
    },
    ...over,
  }),
});

const connections: ConnectionsApi = {
  check: async () => Promise.resolve({ status: 'CONNECTED' }),
  stop: async () => Promise.resolve(undefined),
  remove: async () => Promise.resolve(),
  rename: async () => Promise.resolve(),
  load: async () => Promise.resolve([]),
  accept: async () => undefined,
  states: async () =>
    Promise.resolve({
      acme: [
        { connection: { id: 'north', name: 'north' }, readiness: 'CONNECTED' },
        { connection: { id: 'south', name: 'south' }, readiness: 'CONNECTED' },
      ],
    }),
  start: async () => Promise.resolve({ status: 'CONNECTED' }),
  onStatus: () => () => undefined,
  onSync: () => () => undefined,
};

function mount(
  entry = plugin([orders, notes]),
  link: HostRoute = { plugin: 'acme', page: 'widgets', connection: 'north', params: {} },
  kept?: unknown,
) {
  const panel = createPanelStore();
  let entries = [entry];
  const listeners = new Set<() => void>();
  const backend = fakeBackend(kept);
  const layouts = createColumnLayouts({ backend, lifecycle: { onHide: () => () => undefined } });
  layouts.activate();
  backend.answer();
  render(
    <ColumnLayoutsContext.Provider value={layouts}>
      <MenuHost>
        <PluginHost
          plugins={{
            getSnapshot: () => entries,
            subscribe: (listener) => {
              listeners.add(listener);
              return () => {
                listeners.delete(listener);
              };
            },
          }}
          inventory="ready"
          link={link}
          onRetry={vi.fn()}
          onRetryInventory={vi.fn()}
          panel={panel}
          connections={connections}
          terminals={{ shells: NO_SHELLS }}
        />
      </MenuHost>
    </ColumnLayoutsContext.Provider>,
  );
  const load = (next: PluginEntry) => {
    act(() => {
      entries = [next];
      for (const listener of listeners) {
        listener();
      }
    });
  };

  return { panel, backend, layouts, load, user: userEvent.setup() };
}

const pane = (name: string) => screen.getByRole('region', { name });
const entryOf = (name: string, entry: string) =>
  within(within(pane(name)).getByRole('tree')).getByRole('treeitem', {
    name: new RegExp(`^${entry}`),
  });
const selected = () =>
  screen
    .queryAllByRole('treeitem', { selected: true })
    .map((item) => item.getAttribute('data-ov-id'));

const search = async (user: ReturnType<typeof userEvent.setup>, words: string) => {
  await user.click(screen.getByRole('button', { name: /^Search/ }));
  await user.keyboard(words);
  return waitFor(() =>
    screen
      .getAllByRole('option')
      .map((option) => option.getAttribute('aria-label') ?? option.textContent),
  );
};

beforeAll(installPopover);
afterAll(teardown);
beforeEach(() => {
  told.nodes = [];
  told.header = [];
  answers = { nodes: () => undefined, header: () => undefined };
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  counted.mockClear();
});

describe('a plugin with more trees in its sidebar', () => {
  it('draws the skeletons at the sizes the plugin gives, and opens an entry of any of them; the page on screen has one current entry in all', async () => {
    const { user } = mount();
    expect(within(pane('Notes')).queryByRole('tree')).toBeNull();
    expect(selected()).toEqual(['widgets']);
    await user.click(entryOf('Orders', 'Gizmos'));
    await waitFor(() => {
      expect(selected()).toEqual(['gizmos']);
    });

    // The page of the entry, with other parameters than it opens, is the main tree's own entry again.
    await user.click(entryOf('Acme', 'Gadgets'));
    await waitFor(() => {
      expect(selected()).toEqual(['gadgets']);
    });
  });

  it('is a sidebar of one tree without panes', () => {
    mount(plugin(undefined));
    expect(screen.queryByRole('region', { name: 'Acme' })).toBeNull();
    expect(
      screen.getByRole('navigation', { name: 'Acme navigation' }).getAttribute('data-shell-region'),
    ).toBe('sidebar');
  });

  it('keeps the pane, its open groups and its size where the tree above it is the navigator of a page with no connection', async () => {
    answers.nodes = ({ route }) => (route.connection === undefined ? ORDERS.slice(1) : undefined);
    const { user, panel } = mount();
    await user.click(entryOf('Orders', 'Everywhere'));
    await user.click(entryOf('Orders', 'Everywhere'));
    fireEvent.click(within(pane('Orders')).getByRole('button', { name: 'Orders' }));
    fireEvent.click(within(pane('Orders')).getByRole('button', { name: 'Orders' }));
    panel.setPanes(
      'acme',
      [
        { id: 'main', weight: 100 },
        { id: 'orders', weight: 80 },
      ],
      { orders: { weight: 50, collapsed: false } },
    );
    await user.click(entryOf('Orders', 'All orders'));
    expect(await screen.findByRole('heading', { name: 'All orders' })).toBeInTheDocument();
    expect(entryOf('Acme', 'Places')).toBeInTheDocument();
    expect(selected()).toEqual(['all']);
    expect(within(pane('Orders')).queryByRole('treeitem', { name: /^Here/ })).toBeNull();
    expect(entryOf('Orders', 'Everywhere')).toHaveAttribute('aria-expanded', 'true');
    expect(panel.getSnapshot().sidebar.panes).toEqual({
      'acme/orders': { weight: 50, collapsed: false },
    });
    // No hook answers for the notes there, and a skeleton is of a connection's pages.
    expect(screen.queryByRole('region', { name: 'Notes' })).toBeNull();
  });

  it("says why a pane has no tree, in the window's words, and keeps the pane", async () => {
    const bare = { ...orders, nodes: undefined };
    const cases: ReadonlyArray<readonly [TreeV1, string]> = [
      [{ state: 'loading' }, 'Loading…'],
      [{ state: 'ready', nodes: [] }, 'Nothing here.'],
      [
        { state: 'ready', nodes: [{ id: 'gone', label: 'Gone', icon: 'box', page: 'nowhere' }] },
        'Nothing here.',
      ],
      [{ state: 'unavailable', reason: 'no-access' }, 'You have no access to this.'],
      [{ state: 'unavailable', reason: 'not-running' }, 'The plugin is not running.'],
      [{ state: 'unavailable', reason: 'failed' }, 'This could not be read.'],
    ];
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    for (const [answer, words] of cases) {
      answers.nodes = () => answer;
      mount(plugin([bare]));
      expect(within(pane('Orders')).getByRole('status')).toHaveTextContent(words);
      expect(within(pane('Orders')).queryByRole('tree')).toBeNull();
      cleanup();
    }

    expect(warn.mock.calls).toEqual([
      ['[plugins] acme sidebar pane orders: the sidebar entry "gone" opens no page "nowhere"'],
    ]);
  });

  it('draws two trees that have an id in common, and a press opens what the entry of its own tree says', async () => {
    answers.nodes = () => [
      {
        id: 'widgets',
        label: 'Not widgets',
        icon: 'box',
        page: 'gadgets',
        params: { kind: 'gizmo' },
      },
    ];
    const { user } = mount(plugin([orders]));
    expect(entryOf('Acme', 'Widgets')).toHaveAttribute('aria-selected', 'true');
    await user.click(entryOf('Orders', 'Not widgets'));
    await waitFor(() => {
      expect(entryOf('Orders', 'Not widgets')).toHaveAttribute('aria-selected', 'true');
    });
    expect(selected()).toHaveLength(1);
    await user.click(entryOf('Acme', 'Widgets'));
    await waitFor(() => {
      expect(entryOf('Acme', 'Widgets')).toHaveAttribute('aria-selected', 'true');
    });
  });

  it("runs a pane's tree hook while the pane is open and never while it is closed, and its header hook always", async () => {
    const { user } = mount(plugin([{ ...orders, collapsed: true }]));
    expect(told.nodes).toEqual([]);
    expect(told.header.at(-1)).toMatchObject({ pane: 'orders', open: [] });
    await user.click(within(pane('Orders')).getByRole('button', { name: 'Orders' }));
    await waitFor(() => {
      expect(told.nodes.at(-1)).toMatchObject({ pane: 'orders', open: ['everywhere', 'here'] });
    });
    await user.click(within(pane('Orders')).getByRole('button', { name: 'Orders' }));
    const calls = told.nodes.length;
    await user.click(entryOf('Acme', 'Gadgets'));
    await waitFor(() => {
      expect(selected()).toEqual(['gadgets']);
    });
    expect(told.nodes).toHaveLength(calls);
    expect(told.header.at(-1)?.route.page).toBe('gadgets');
  });

  it("runs the hook of a collapsed sidebar's pane while its flyout is open, and draws what it answers there", async () => {
    answers.nodes = () => [{ id: 'live', label: 'Live order', icon: 'box', page: 'gadgets' }];
    const { user, panel } = mount(plugin([{ ...orders, nodes: undefined }]));
    act(() => {
      panel.toggleSidebar();
    });
    told.nodes = [];
    screen.getByRole('button', { name: 'Orders' }).focus();
    await user.keyboard('{ArrowRight}');
    expect(await screen.findByRole('menuitemradio', { name: 'Live order' })).toBeInTheDocument();
    expect(told.nodes.length).toBeGreaterThan(0);
    await user.keyboard('{Escape}');
    told.nodes = [];
    act(() => {
      panel.setPanes('acme', [{ id: 'main', weight: 100 }], {
        main: { weight: 70, collapsed: false },
      });
    });
    expect(told.nodes).toEqual([]);
  });

  it('draws the first sixteen panes of a plugin that has more, refuses it nothing, and tells its author once', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    mount(
      plugin(
        Array.from({ length: 20 }, (_, at) => ({
          ...notes,
          id: `Notes of ${String(at)}`,
          title: `Notes ${String(at)}`,
        })),
      ),
    );
    expect(screen.getAllByRole('region', { name: /^Notes/ })).toHaveLength(16);
    expect(warn.mock.calls).toEqual([
      ['[plugins] acme sidebar: it has more than 16 panes, and the window draws the first 16'],
    ]);
  });

  it('draws the first thousand entries of a tree that has more, and says how many are not shown', () => {
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    answers.nodes = () =>
      Array.from({ length: 1005 }, (_, at) => ({
        id: `o${String(at)}`,
        label: `Order ${String(at)}`,
        icon: 'box' as const,
        page: 'gadgets',
        params: { order: String(at) },
      }));
    mount(plugin([orders]));
    expect(within(pane('Orders')).getByRole('status')).toHaveTextContent(
      '5 more entries are not shown.',
    );
    expect(entryOf('Orders', 'Order 0')).toHaveAttribute('aria-setsize', '1000');
  });

  it('keeps a pane its skeleton when its hook throws, says so with a Retry, and leaves the other trees what they were', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    answers.nodes = () => {
      throw new Error('orders boom');
    };

    answers.header = () => ({
      status: { role: 'error', label: '2 failed' },
      actions: [{ id: 'count', label: 'Count', icon: 'refresh', onSelect: counted }],
    });
    const { user } = mount();
    expect(entryOf('Orders', 'Gizmos')).toBeInTheDocument();
    expect(within(pane('Orders')).getByRole('status')).toHaveTextContent(
      'Orders could not be shown.',
    );
    expect(entryOf('Acme', 'Widgets')).toBeInTheDocument();
    expect(within(pane('Orders')).getByRole('button', { name: 'Count' })).toBeInTheDocument();
    expect(
      vi
        .mocked(console.error)
        .mock.calls.flat()
        .some((said) => String(said).includes('orders boom')),
    ).toBe(true);
    answers.nodes = () => [{ id: 'live', label: 'Live order', icon: 'box', page: 'gadgets' }];
    await user.click(within(pane('Orders')).getByRole('button', { name: 'Retry' }));
    expect(entryOf('Orders', 'Live order')).toBeInTheDocument();
    expect(within(pane('Orders')).queryByRole('status')).toBeNull();
  });
});

const NEVER = new Promise<never>(() => undefined);
const waits = (): never => use(NEVER);
const wrong = (label: unknown, id = 'wrong'): SidebarNodeV1 => ({
  id,
  label: label as string,
  icon: 'box',
  page: 'widgets',
});

describe('a hook that waits, or answers what is wrong, costs its own pane and nothing else', () => {
  const live = (more: Partial<ContributionV1['sidebar']>, panes = [orders, notes]): PluginEntry => {
    const entry = plugin(panes);
    return entry.phase === 'ready'
      ? {
          ...entry,
          contribution: {
            ...entry.contribution,
            sidebar: { ...entry.contribution.sidebar, ...more },
          },
        }
      : entry;
  };

  /** The window works: an entry of the main tree opens its page. */
  const works = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.click(entryOf('Acme', 'Gadgets'));
    await waitFor(() => {
      expect(entryOf('Acme', 'Gadgets')).toHaveAttribute('aria-selected', 'true');
    });
  };

  it.each<[string, () => PluginEntry]>([
    ['useHeader', () => live({}, [{ ...orders, useHeader: waits }, notes])],
    ['usePanes', () => live({ usePanes: waits })],
    ['useNodes', () => live({ useNodes: waits })],
    ['useTree', () => live({}, [{ ...orders, useTree: waits }, notes])],
  ])('%s that waits from the start', async (_hook, entry) => {
    const { user } = mount(entry());
    expect(entryOf('Orders', 'Gizmos')).toBeInTheDocument();
    await works(user);
  });

  it('a header that starts to wait while the window is used', async () => {
    answers.header = ({ route }) =>
      route.page === 'gadgets'
        ? waits()
        : { actions: [{ id: 'new', label: 'New', icon: 'plus', onSelect: counted }] };
    const { user } = mount();
    expect(within(pane('Orders')).getByRole('button', { name: 'New' })).toBeInTheDocument();
    await works(user);
    expect(entryOf('Orders', 'Gizmos')).toBeInTheDocument();
  });

  it.each([
    ['an object', { text: 'x' }],
    ['a function', () => 'x'],
    ['nothing', undefined],
  ])(
    'a node whose label is %s, in the main tree or a pane, is left out and said once with the plugin',
    async (_name, label) => {
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
      answers.nodes = () => [
        wrong(label, 'wrong too'),
        { id: 'right', label: 'Right', icon: 'box', page: 'gadgets', params: { a: 'b' } },
      ];
      const { user } = mount(live({ useNodes: () => [wrong(label), ...acme().sidebar.nodes] }));
      expect(entryOf('Orders', 'Right')).toBeInTheDocument();
      await works(user);
      const said = warn.mock.calls
        .map(([line]) => String(line))
        .filter((line) => line.includes('label'));
      expect(said.map((line) => line.split(':')[0])).toEqual(
        expect.arrayContaining(['[plugins] acme sidebar', '[plugins] acme sidebar pane orders']),
      );
      expect(said).toHaveLength(2);
    },
  );

  it('a main tree that is no list keeps its skeleton', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { user } = mount(
      live({ useNodes: () => 'nodes' as unknown as readonly SidebarNodeV1[] }),
    );
    await works(user);
  });

  it("a bad answer that is held back is the pane's own failure too, with a Retry", async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const hook = { set: (_: number): void => undefined };
    const { user } = mount(
      live({}, [
        {
          id: 'busy',
          title: 'Busy',
          icon: 'layers',
          useTree: () => {
            const [count, setCount] = useState(0);
            hook.set = setCount;
            return count < 5
              ? {
                  state: 'ready',
                  nodes: [
                    { id: 'item', label: `Item ${String(count)}`, icon: 'box', page: 'widgets' },
                  ],
                }
              : {
                  state: 'ready',
                  get nodes(): never {
                    throw new Error('late');
                  },
                };
          },
        },
      ]),
    );
    for (let count = 1; count <= 5; count += 1) {
      act(() => {
        hook.set(count);
      });
    }

    await user.click(
      await within(pane('Busy')).findByRole('button', { name: 'Retry' }, { timeout: 3000 }),
    );
    expect(entryOf('Busy', 'Item 0')).toBeInTheDocument();
    await works(user);
  });

  it("a tree is of its connection: another's rows never stand while this one's hook waits, or has not said more than it said there", async () => {
    const row = (label: string, connection: string): SidebarNodeV1 => ({
      id: label,
      label,
      icon: 'box',
      page: 'gadgets',
      connection,
    });
    const { user } = mount(
      live({}, [
        {
          id: 'rows',
          title: 'Rows',
          icon: 'layers',
          useTree: ({ route }) =>
            route.connection === 'north'
              ? { state: 'ready', nodes: [row('North row', 'north'), row('To south', 'south')] }
              : waits(),
        },
        {
          id: 'kept',
          title: 'Kept',
          icon: 'layers',
          useTree: ({ route }) => {
            const [first] = useState(route.connection);
            return { state: 'ready', nodes: [row(`Kept of ${String(first)}`, String(first))] };
          },
        },
      ]),
    );
    expect(entryOf('Kept', 'Kept of north')).toBeInTheDocument();
    expect(entryOf('Rows', 'North row')).toBeInTheDocument();
    await user.click(entryOf('Rows', 'To south'));
    await waitFor(() => {
      expect(screen.queryByText('North row')).toBeNull();
    });
    expect(within(pane('Rows')).getByText('Loading…')).toBeInTheDocument();
    expect(entryOf('Kept', 'Kept of south')).toBeInTheDocument();
  });
});

describe('the focus in a pane whose answer changes', () => {
  const hook = { set: (_: TreeV1): void => undefined };
  const rows = (...ids: readonly string[]): TreeV1 => ({
    state: 'ready',
    nodes: ids.map((id) => ({ id, label: id, icon: 'box', page: 'gadgets', params: { id } })),
  });
  const fail: { on: boolean } = { on: false };
  const shelf: SidebarPaneV1 = {
    id: 'shelf',
    title: 'Shelf',
    icon: 'layers',
    useTree: () => {
      const [tree, set] = useState(() => rows('one', 'two', 'three'));
      hook.set = set;
      if (fail.on) {
        throw new Error('tree boom');
      }

      return tree;
    },
  };
  const answer = (tree: TreeV1) => {
    act(() => {
      hook.set(tree);
    });
  };

  afterEach(() => {
    fail.on = false;
  });

  it('goes to the row next to one that left, then to the words, then to the tree again', () => {
    mount(plugin([shelf]));
    act(() => {
      entryOf('Shelf', 'two').focus();
    });
    answer(rows('one', 'three'));
    expect(document.activeElement).toBe(entryOf('Shelf', 'three'));
    answer(rows('one'));
    expect(document.activeElement).toBe(entryOf('Shelf', 'one'));
    answer(rows());
    expect(document.activeElement).toHaveTextContent('Nothing here.');
  });

  it('stays in the pane after Retry, whether it works or fails again', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    fail.on = true;
    const { user } = mount(plugin([shelf]));
    within(pane('Shelf')).getByRole('button', { name: 'Retry' }).focus();
    await user.keyboard('{Enter}');
    expect(pane('Shelf')).toContainElement(document.activeElement as HTMLElement);
    fail.on = false;
    within(pane('Shelf')).getByRole('button', { name: 'Retry' }).focus();
    await user.keyboard('{Enter}');
    expect(document.activeElement).toBe(entryOf('Shelf', 'one'));
  });

  it('goes to the pane when the command that has it leaves the header', () => {
    const header = { set: (_: boolean): void => undefined };
    mount(
      plugin([
        {
          ...shelf,
          useHeader: () => {
            const [on, set] = useState(true);
            header.set = set;
            return {
              actions: on ? [{ id: 'new', label: 'New', icon: 'plus', onSelect: counted }] : [],
            };
          },
        },
      ]),
    );
    act(() => {
      within(pane('Shelf')).getByRole('button', { name: 'New' }).focus();
      header.set(false);
    });
    expect(pane('Shelf')).toContainElement(document.activeElement as HTMLElement);
  });
});

describe('a tree that answers without pause', () => {
  it('is drawn anew four times in a second, and the last answer always arrives', async () => {
    const hook = { set: (_: number): void => undefined };
    const drawn: string[] = [];
    mount(
      plugin([
        {
          id: 'busy',
          title: 'Busy',
          icon: 'layers',
          useTree: () => {
            const [count, setCount] = useState(0);
            hook.set = setCount;
            return {
              state: 'ready',
              nodes: [
                {
                  id: 'item',
                  label: `Item ${String(count)}`,
                  icon: 'box',
                  page: 'widgets',
                  params: {},
                },
              ],
            };
          },
        },
      ]),
    );
    for (let count = 1; count <= 20; count += 1) {
      act(() => {
        hook.set(count);
      });
      drawn.push(within(pane('Busy')).getByRole('treeitem').textContent);
    }

    expect(new Set(drawn).size).toBeLessThanOrEqual(4);
    expect(drawn).not.toContain('Item 20');
    expect(await screen.findByText('Item 20', undefined, { timeout: 3000 })).toBeInTheDocument();
  });
});

describe('a live entry that opens an object', () => {
  const thing: CustomPageV1 = {
    kind: 'custom',
    scope: 'connection',
    title: 'Gizmo',
    icon: 'box',
    definition: {
      kind: 'Gizmo',
      tile: { icon: 'box', tone: 'blue' },
      identity: { name: 'name', facets: ['bay'] },
      list: { page: 'gadgets', label: 'Gadgets' },
    },
    Body: ({ context }) => (
      <>
        <h1>{`Gizmo ${context.route.params.name ?? ''}`}</h1>
        <p role="status" aria-label="Connection of the gizmo">
          {context.route.connection ?? 'none'}
        </p>
      </>
    ),
  };
  const one = (id: string, params: Readonly<Record<string, string>>): SidebarNodeV1 => ({
    id,
    label: `Gizmo ${id}`,
    icon: 'box',
    page: 'gizmo',
    params,
  });
  const withThing = () =>
    plugin([orders], { pages: { ...acme().pages, landing, all, gizmo: thing } });

  it("opens it and is its current entry; an object with no entry of its own has its list's", async () => {
    // A group that closes is told to the hook, which answers again.
    answers.nodes = () => [
      {
        id: 'some',
        label: 'Some',
        icon: 'layers',
        expanded: true,
        children: [one('a', { name: 'a', bay: 'x' })],
      },
    ];
    const { user } = mount(withThing());
    await user.click(entryOf('Orders', 'Gizmo a'));
    expect(await screen.findByRole('heading', { name: 'Gizmo a' })).toBeInTheDocument();
    expect(selected()).toEqual(['a']);
    answers.nodes = () => [one('b', { name: 'b', bay: 'x' })];
    await user.click(entryOf('Orders', 'Some'));
    await waitFor(() => {
      expect(selected()).toEqual(['gadgets']);
    });
  });

  const connectionOnScreen = () =>
    screen.getByRole('status', { name: 'Connection of the gizmo' }).textContent;

  it('opens in the connection it names, from a page that is read in none and from a page of another', async () => {
    answers.nodes = () => [
      { ...one('a', { name: 'a', bay: 'x' }), connection: 'south' },
      ORDERS[1],
    ];
    const { user } = mount(withThing());
    await user.click(entryOf('Orders', 'Gizmo a'));
    await waitFor(() => {
      expect(connectionOnScreen()).toBe('south');
    });
    expect(selected()).toEqual(['a']);
    await user.click(entryOf('Orders', 'All orders'));
    await screen.findByRole('heading', { name: 'All orders' });
    await user.click(entryOf('Orders', 'Gizmo a'));
    await waitFor(() => {
      expect(connectionOnScreen()).toBe('south');
    });
  });

  it('is left out on a page that is read in no connection when it names none, and the author is told', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    answers.nodes = () => [one('a', { name: 'a', bay: 'x' }), ORDERS[1]];
    const { user } = mount(withThing());
    expect(entryOf('Orders', 'Gizmo a')).toBeInTheDocument();
    await user.click(entryOf('Orders', 'All orders'));
    await screen.findByRole('heading', { name: 'All orders' });
    expect(within(pane('Orders')).queryByRole('treeitem', { name: /Gizmo a/ })).toBeNull();
    expect(warn.mock.calls).toEqual([
      [
        '[plugins] acme sidebar pane orders: the sidebar entry "a" opens a custom page of one object and names no connection for it: its tree is read in none',
      ],
    ]);
  });

  it('is current whatever else the page holds in its route, and only in the connection it names', async () => {
    answers.nodes = () => [
      { ...one('elsewhere', { name: 'a', bay: 'x' }), connection: 'south' },
      one('a', { name: 'a', bay: 'x' }),
    ];
    mount(withThing(), {
      plugin: 'acme',
      page: 'gizmo',
      connection: 'north',
      params: { name: 'a', bay: 'x', tab: 'logs' },
    });
    await waitFor(() => {
      expect(selected()).toEqual(['a']);
    });
  });

  it('that a main tree lists is no row of the palette', async () => {
    const entry = withThing();
    const { user } = mount(
      entry.phase === 'ready'
        ? {
            ...entry,
            contribution: {
              ...entry.contribution,
              sidebar: {
                ...entry.contribution.sidebar,
                useNodes: () => [
                  ...entry.contribution.sidebar.nodes,
                  one('main', { name: 'main', bay: 'x' }),
                ],
              },
            },
          }
        : entry,
    );
    expect(entryOf('Acme', 'Gizmo main')).toBeInTheDocument();
    expect((await search(user, 'gizmo')).join('\n')).not.toContain('Gizmo main');
  });

  it("that does not name the whole object is left out, and the plugin's author is told once", async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    let turn = 0;
    answers.nodes = () => {
      turn += 1;
      return [
        one('a', { name: 'a' }),
        { id: 'open', label: `Open ${String(turn)}`, icon: 'box', page: 'gadgets' },
      ];
    };

    const { user } = mount(withThing());
    await user.click(within(pane('Orders')).getByRole('button', { name: 'Orders' }));
    await user.click(within(pane('Orders')).getByRole('button', { name: 'Orders' }));
    expect(within(pane('Orders')).queryByRole('treeitem', { name: /Gizmo a/ })).toBeNull();
    expect(warn.mock.calls).toEqual([
      [
        '[plugins] acme sidebar pane orders: the sidebar entry "a" opens a custom page of one object, which needs an object: its params have no "bay"',
      ],
    ]);
  });
});

describe('panes that are known only at run time', () => {
  const asked: string[] = [];
  function useShelf({ pane: id }: PaneContextV1): TreeV1 {
    asked.push(id);
    return {
      state: 'ready',
      nodes: [
        { id: 'item', label: `Item of ${id}`, icon: 'box', page: 'gadgets', params: { shelf: id } },
      ],
    };
  }

  const shelf = (id: string): SidebarPaneV1 => ({
    id,
    title: id,
    icon: 'layers',
    useTree: useShelf,
  });
  const found = { current: undefined as readonly SidebarPaneV1[] | undefined };
  const live = (more: Partial<ContributionV1['sidebar']> = {}): PluginEntry => {
    const entry = plugin(undefined);
    return entry.phase === 'ready'
      ? {
          ...entry,
          contribution: {
            ...entry.contribution,
            sidebar: { ...entry.contribution.sidebar, usePanes: () => found.current, ...more },
          },
        }
      : entry;
  };

  const titles = () =>
    screen
      .getAllByRole('region')
      .map((region) => within(region).queryAllByRole('heading', { level: 2 })[0]?.textContent)
      .filter((text) => text !== undefined);

  it('stand after the static ones, each asked by its own id with one hook, and a pane keeps its state while it is away', async () => {
    found.current = undefined;
    const { user, panel } = mount(live({ panes: [notes] }));
    expect(titles()).toEqual(['Acme', 'Notes']);
    found.current = [shelf('North / 1'), shelf('South "2"')];
    await user.click(entryOf('Acme', 'Gadgets'));
    await waitFor(() => {
      expect(titles()).toEqual(['Acme', 'Notes', 'North / 1', 'South "2"']);
    });
    await user.click(entryOf('South "2"', 'Item of South "2"'));
    await waitFor(() => {
      expect(entryOf('South "2"', 'Item of South "2"')).toHaveAttribute('aria-selected', 'true');
    });
    expect(entryOf('North / 1', 'Item of North / 1')).toHaveAttribute('aria-selected', 'false');
    await user.click(within(pane('North / 1')).getByRole('button', { name: 'North / 1' }));
    found.current = [shelf('South "2"')];
    await user.click(entryOf('Acme', 'Widgets'));
    await waitFor(() => {
      expect(titles()).toEqual(['Acme', 'Notes', 'South "2"']);
    });
    // Not known is not none.
    found.current = undefined;
    await user.click(entryOf('Acme', 'Gadgets'));
    expect(titles()).toEqual(['Acme', 'Notes', 'South "2"']);
    found.current = [shelf('North / 1'), shelf('South "2"')];
    asked.length = 0;
    await user.click(entryOf('Acme', 'Widgets'));
    await waitFor(() => {
      expect(titles()).toEqual(['Acme', 'Notes', 'North / 1', 'South "2"']);
    });
    expect(within(pane('North / 1')).queryByRole('tree')).toBeNull();
    expect(asked).not.toContain('North / 1');
    expect(panel.getSnapshot().sidebar.panes).toEqual({ 'acme/North / 1': { collapsed: true } });
  });

  it('run the hooks of the plugin that is loaded, also under an id the plugin had before', async () => {
    found.current = [shelf('north')];
    const { load } = mount(live());
    expect(await screen.findByText('Item of north')).toBeInTheDocument();
    found.current = [
      {
        ...shelf('north'),
        useTree: function useNewer() {
          return {
            state: 'ready',
            nodes: [
              { id: 'item', label: useState('Newer')[0], icon: 'box', page: 'gadgets', params: {} },
            ],
          };
        },
      },
    ];
    load(live());
    expect(await screen.findByText('Newer')).toBeInTheDocument();
  });

  it('cost the static ones and the main tree nothing when the hook throws', () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    mount(
      live({
        panes: [notes],
        usePanes: () => {
          throw new Error('panes boom');
        },
      }),
    );
    expect(titles()).toEqual(['Acme', 'Notes']);
    expect(entryOf('Acme', 'Widgets')).toBeInTheDocument();
  });
});

describe('the views of a sidebar', () => {
  const titles = () =>
    [...document.querySelectorAll('[data-ov-part="pane"] h2')].map(
      (heading) => heading.textContent,
    );
  const arranged = (...trees: ReadonlyArray<{ readonly id: string; readonly hidden?: true }>) => ({
    version: 1,
    sidebars: { acme: { trees } },
  });

  it('are drawn as the person arranged them: the order, the main tree in it, and without the hidden, whose hooks do not run', () => {
    mount(
      plugin([orders, notes]),
      undefined,
      arranged({ id: 'notes' }, { id: 'main' }, { id: 'orders', hidden: true }),
    );
    expect(titles()).toEqual(['Notes', 'Acme']);
    expect(
      within(pane('Notes')).getByRole('button', { name: 'Collapse sidebar' }),
    ).toBeInTheDocument();
    expect(told).toEqual({ nodes: [], header: [] });
  });

  it('are moved by Alt with Up and Down on a title, hidden and shown in the list, and kept with an id that is not there now', async () => {
    const { user, backend, layouts } = mount(
      plugin([orders, notes]),
      undefined,
      arranged({ id: 'main' }, { id: 'gone', hidden: true }, { id: 'orders' }, { id: 'notes' }),
    );
    act(() => {
      within(pane('Notes')).getByRole('button', { name: 'Notes' }).focus();
    });
    await user.keyboard('{Alt>}{ArrowUp}{/Alt}');
    expect(titles()).toEqual(['Acme', 'Notes', 'Orders']);
    expect(within(pane('Notes')).getByRole('button', { name: 'Notes' })).toHaveFocus();
    await user.click(
      within(pane('Orders')).getByRole('button', { name: 'More actions for Orders' }),
    );
    await user.click(screen.getByRole('menuitem', { name: 'Choose views…' }));
    const list = await screen.findByRole('dialog', { name: 'Sidebar views' });
    expect(within(list).queryByText('gone')).toBeNull();
    const box = () => within(list).getByRole('checkbox', { name: /Orders/ });
    expect(within(list).getAllByRole('checkbox')).toHaveLength(2);
    await user.click(box());
    expect(titles()).toEqual(['Acme', 'Notes']);
    act(() => {
      layouts.of('acme').flush();
    });
    await waitFor(() => {
      expect(backend.host().value).toMatchObject(
        arranged(
          { id: 'main' },
          { id: 'gone', hidden: true },
          { id: 'notes' },
          { id: 'orders', hidden: true },
        ),
      );
    });
    await user.click(box());
    expect(titles()).toEqual(['Acme', 'Notes', 'Orders']);
  });

  it('are opened from the palette too, also when the person hid every pane but the main one', async () => {
    const { user } = mount(
      plugin([orders]),
      undefined,
      arranged({ id: 'main' }, { id: 'orders', hidden: true }),
    );
    expect(titles()).toEqual(['Acme']);
    await search(user, 'choose sidebar views');
    await user.keyboard('{Enter}');
    expect(await screen.findByRole('dialog', { name: 'Sidebar views' })).toBeInTheDocument();
  });
});

describe('the header of a pane', () => {
  it("opens a page as an entry does, runs the plugin's latest function, and says its status while it is closed", async () => {
    let turn = 0;
    answers.header = () => {
      turn += 1;
      const mine = turn;
      return {
        status: { role: 'error', label: '2 failed' },
        actions: [
          { id: 'all', label: 'See all', icon: 'box', page: 'gadgets', params: { kind: 'gizmo' } },
          { id: 'count', label: 'Count', icon: 'refresh', onSelect: () => counted(mine) },
        ],
      };
    };

    const { user } = mount();
    await user.click(within(pane('Orders')).getByRole('button', { name: 'See all' }));
    await waitFor(() => {
      expect(selected()).toEqual(['gizmos']);
    });
    await user.click(within(pane('Orders')).getByRole('button', { name: 'Count' }));
    expect(counted).toHaveBeenCalledExactlyOnceWith(turn);
    expect(screen.queryByText('2 failed')).toBeNull();
    await user.click(within(pane('Orders')).getByRole('button', { name: 'Orders' }));
    expect(within(pane('Orders')).getByText('2 failed')).toBeInTheDocument();
  });
});

describe('a header the window cannot draw', () => {
  it('costs the header its bad commands, and never the window', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const bad = { id: 'bad', label: 'Bad', icon: 'no-such-glyph', onSelect: counted };
    answers.header = () =>
      ({
        actions: [
          bad,
          { ...bad, id: 'reason', icon: 'refresh', label: 'Reason', disabledReason: 4 },
          { ...bad, id: 'good', label: 'Good', icon: 'refresh' },
        ],
      }) as unknown as ReturnType<NonNullable<SidebarPaneV1['useHeader']>>;
    mount();
    expect(within(pane('Orders')).getByRole('button', { name: 'Good' })).toBeInTheDocument();
    expect(within(pane('Orders')).queryByRole('button', { name: 'Bad' })).toBeNull();
    expect(within(pane('Orders')).queryByRole('button', { name: 'Reason' })).toBeNull();
    expect(warn.mock.calls.map(([said]) => String(said).slice(0, 57))).toEqual(
      [
        '[plugins] acme sidebar pane orders: the header action "bad"',
        '[plugins] acme sidebar pane orders: the header action "rea',
      ].map((said) => said.slice(0, 57)),
    );
    expect(entryOf('Acme', 'Widgets')).toBeInTheDocument();
  });
});

describe('the panes in the palette', () => {
  it("lists the entries of every pane's skeleton, by the pane and their groups, and none that only a hook answers", async () => {
    answers.nodes = () => [
      ...ORDERS,
      { id: 'live', label: 'Orders live', icon: 'box', page: 'widgets', params: { live: 'Yes' } },
    ];
    const { user } = mount();
    const rows = (await search(user, 'orders')).join('\n');
    expect(rows).toMatch(/All orders.*Orders › Everywhere/);
    expect(rows).toMatch(/Gizmos.*Orders › Here/);
    expect(rows).not.toContain('Orders live');
  });

  it('goes to a pane, opening it and the sidebar for it, and resets the sizes', async () => {
    const { user, panel } = mount();
    act(() => {
      panel.toggleSidebar();
    });
    await search(user, 'focus notes');
    await user.keyboard('{Enter}');
    await waitFor(() => {
      expect(document.activeElement).toBe(entryOf('Notes', 'A note'));
    });
    expect(panel.getSnapshot().sidebar).toEqual({
      width: null,
      collapsed: false,
      panes: { 'acme/notes': { collapsed: false } },
    });

    act(() => {
      panel.setPanes('acme', [{ id: 'main', weight: 100 }], {
        main: { weight: 70, collapsed: false },
      });
    });
    await search(user, 'reset pane sizes');
    await user.keyboard('{Enter}');
    await waitFor(() => {
      expect(panel.getSnapshot().sidebar.panes).toEqual({ 'acme/notes': { collapsed: false } });
    });
  });
});
