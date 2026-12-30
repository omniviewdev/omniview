import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useEffect } from 'react';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { createPanelStore, type PanelStore } from './core/panel';
import { installPopover, teardown } from './notices/testing';
import { staticPanel } from './panel/testing';
import type { ShellRegistration, ShellSidebar, ShellSidebarPane } from './registration';
import { Shell } from './Shell';
import { staticTabs, STATIC_RAIL } from './testing';

// A sidebar with more trees than one (`ShellSidebar.panes`). Plugin-agnostic: an invented plugin with its items and, under them, its orders. What a drag of the edge does is the kit's `PaneStack` test, and is seen in both engines by
// `shell-probe.mjs`.

const orders = { add: vi.fn(), late: vi.fn(), count: vi.fn() };
const sidebar: ShellSidebar = {
  label: 'Acme items',
  title: 'Items',
  nodes: [
    { id: 'home', label: 'Home', icon: 'house' },
    {
      id: 'group',
      label: 'Group',
      icon: 'layers',
      children: [{ id: 'widgets', label: 'Widgets', icon: 'box', count: 89 }],
    },
  ],
  panes: [
    {
      id: 'orders',
      title: 'Orders',
      icon: 'list',
      weight: 80,
      status: { role: 'error', label: '2 failed' },
      nodes: [
        { id: 'open', label: 'Open', icon: 'box' },
        {
          id: 'more',
          label: 'More orders',
          icon: 'layers',
          expanded: true,
          children: [
            { id: 'late', label: 'Late', icon: 'clock' },
            { id: 'more-open', label: 'More open', icon: 'box' },
          ],
        },
      ],
      current: 'late',
      actions: [
        { id: 'add', label: 'Add order', icon: 'plus', onSelect: orders.add },
        {
          id: 'late',
          label: 'Show late',
          icon: 'clock',
          disabledReason: 'None is late',
          onSelect: orders.late,
        },
        { id: 'count', label: 'Count again', icon: 'refresh', onSelect: orders.count },
      ],
    },
    {
      id: 'extra',
      title: 'Extra',
      icon: 'box',
      weight: 60,
      collapsed: true,
      nodes: [{ id: 'one', label: 'One', icon: 'box' }],
    },
  ],
};

beforeAll(installPopover);
afterAll(teardown);
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

function setup(change: Partial<ShellSidebar> = {}, store: PanelStore = createPanelStore()) {
  const onChoose = vi.fn();
  const onSidebarOpen =
    vi.fn<(owner: string | undefined, open: readonly string[], pane?: string) => void>();
  const tabs = staticTabs([{ title: 'Late', icon: 'box', path: ['Acme', 'Late'] }]);
  const draw = (next: Partial<ShellSidebar>) => {
    const registration: ShellRegistration = {
      plugin: { name: 'Acme' },
      rail: STATIC_RAIL,
      sidebar: { ...sidebar, ...next },
    };
    return (
      <MenuHost>
        <Shell
          registration={registration}
          tabs={tabs}
          renderPage={() => null}
          empty={null}
          onChoose={onChoose}
          onSidebarOpen={onSidebarOpen}
          panel={staticPanel({ store })}
        />
      </MenuHost>
    );
  };

  const view = render(draw(change));
  const pane = (name: string) => screen.getByRole('region', { name });
  return {
    store,
    onChoose,
    /** The open groups of a pane as the host was last told them. */
    told: (id?: string) => onSidebarOpen.mock.calls.findLast((call) => call[2] === id)?.[1],
    redraw: (next: Partial<ShellSidebar>) => {
      view.rerender(draw(next));
    },
    pane,
    title: (name: string) =>
      within(pane(name)).getByRole('button', {
        name,
        expanded: within(pane(name)).queryByRole('tree') !== null,
      }),
    kept: () => store.getSnapshot().sidebar.panes,
  };
}

/** jsdom keeps no scroll offset: each element keeps what is written to it. */
const stubScroll = () => {
  const offsets = new WeakMap<Element, number>();
  Object.defineProperty(HTMLElement.prototype, 'scrollTop', {
    configurable: true,
    get(this: Element) {
      return offsets.get(this) ?? 0;
    },
    set(this: Element, value: number) {
      offsets.set(this, value);
    },
  });
  return { restore: () => Reflect.deleteProperty(HTMLElement.prototype, 'scrollTop') };
};

const f6 = (shiftKey = false) => {
  fireEvent.keyDown(document.activeElement ?? document.body, { key: 'F6', shiftKey });
};

const region = () =>
  document.activeElement?.closest('[data-shell-region]')?.getAttribute('data-shell-region');

describe('a sidebar with more trees', () => {
  it('draws each tree in a pane with its own title, one entry selected in all of them, and the toggle in the first header', () => {
    const { pane, title } = setup();
    expect(within(pane('Items')).getByRole('tree', { name: 'Acme items' })).toBeTruthy();
    expect(within(pane('Orders')).getByRole('tree', { name: 'Orders' })).toBeTruthy();
    expect(within(pane('Extra')).queryByRole('tree')).toBeNull();
    expect(title('Orders').closest('h2')).not.toBeNull();
    expect(
      screen
        .getAllByRole('treeitem', { selected: true })
        .map((item) => item.getAttribute('data-ov-id')),
    ).toEqual(['late']);
    expect(within(pane('Items')).getByRole('button', { name: 'Collapse sidebar' })).toBeTruthy();
    expect(within(pane('Orders')).queryByRole('button', { name: 'Collapse sidebar' })).toBeNull();
  });

  it('is the one tree it always was without panes', () => {
    setup({ panes: undefined });
    expect(screen.queryByRole('region', { name: 'Items' })).toBeNull();
    expect(
      screen.getByRole('navigation', { name: 'Acme items' }).getAttribute('data-shell-region'),
    ).toBe('sidebar');
  });

  it('keeps a closed pane by its plugin and id, and says there what needs a person and that it holds the page', async () => {
    const user = userEvent.setup();
    const { pane, title, kept } = setup();
    expect(within(pane('Orders')).queryByText('2 failed')).toBeNull();
    await user.click(title('Orders'));
    expect(kept()).toEqual({ 'acme/orders': { collapsed: true } });
    expect(within(pane('Orders')).getByText('2 failed')).toBeTruthy();
    expect(title('Orders')).toHaveAttribute('aria-current', 'true');
    await user.click(title('Orders'));
    await user.click(title('Extra'));
    expect(kept()).toEqual({ 'acme/extra': { collapsed: false } });
  });

  it('tells the open groups of each tree, and none of one that is closed', async () => {
    const user = userEvent.setup();
    const { title, told } = setup({ open: ['group'] });
    expect(told()).toEqual(['group']);
    expect(told('orders')).toEqual(['more']);
    await user.click(title('Orders'));
    expect(told('orders')).toEqual([]);
    expect(told()).toEqual(['group']);
  });

  it('keeps a pane as it is while the tree above it becomes another, and draws it alone where that has nothing', async () => {
    const user = userEvent.setup();
    const { redraw, pane } = setup();
    await user.click(within(pane('Orders')).getByRole('treeitem', { name: 'More orders' }));
    const tree = within(pane('Orders')).getByRole('tree');
    redraw({
      title: 'Places',
      label: 'Acme places',
      nodes: [{ id: 'north', label: 'North', icon: 'box' }],
    });
    expect(within(pane('Orders')).getByRole('tree')).toBe(tree);
    expect(within(tree).getByRole('treeitem', { name: 'More orders' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    redraw({ nodes: [] });
    expect(screen.queryByRole('region', { name: 'Items' })).toBeNull();
    expect(within(pane('Orders')).getByRole('button', { name: 'Collapse sidebar' })).toBeTruthy();
    expect(within(pane('Orders')).getByRole('treeitem', { name: 'More orders' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
  });

  it('keeps the main tree and its focus when the last pane goes and comes back', () => {
    const { redraw, pane } = setup();
    const tree = within(pane('Items')).getByRole('tree');
    act(() => {
      within(tree).getByRole('treeitem', { name: 'Home' }).focus();
    });
    const row = document.activeElement;
    redraw({ panes: [] });
    expect(screen.getByRole('tree', { name: 'Acme items' })).toBe(tree);
    expect(document.activeElement).toBe(row);
    redraw({});
    expect(document.activeElement).toBe(row);
  });

  it('gives the focus of a pane that goes to the first tree, and leaves a focus elsewhere alone', () => {
    const { redraw, title } = setup();
    act(() => {
      title('Orders').focus();
    });
    redraw({ panes: sidebar.panes!.slice(1) });
    expect(region()).toBe('sidebar');
    expect(document.activeElement).toHaveAttribute('role', 'treeitem');
    redraw({});
    const tab = screen.getByRole('tab', { name: 'Late' });
    act(() => {
      tab.focus();
    });
    redraw({ panes: [] });
    expect(document.activeElement).toBe(tab);
  });

  it('brings the entry of the page on screen into sight when it changes, and after its pane was sized', () => {
    const offsets = stubScroll();
    const { redraw, store, pane } = setup();
    const tree = () => within(pane('Orders')).getByRole('tree');
    // jsdom lays nothing out, so a row in sight is one the tree has scrolled to.
    const late = tree().scrollTop;
    expect(late).toBeGreaterThan(0);
    redraw({ panes: [{ ...sidebar.panes![0], current: 'more-open' }] });
    expect(tree().scrollTop).toBeGreaterThan(late);
    tree().scrollTop = 0;
    act(() => {
      store.setPanes(
        'acme',
        [
          { id: 'main', weight: 100 },
          { id: 'orders', weight: 80 },
        ],
        { orders: { weight: 30, collapsed: false } },
      );
    });
    expect(tree().scrollTop).toBeGreaterThan(late);
    offsets.restore();
  });

  it('gives each tree its own scroll back when a drag that collapsed the sidebar comes back', () => {
    const offsets = stubScroll();
    let queue: FrameRequestCallback[] = [];
    vi.stubGlobal('requestAnimationFrame', (run: FrameRequestCallback) => queue.push(run));
    vi.stubGlobal('cancelAnimationFrame', vi.fn());
    try {
      // No entry is current, so that no tree scrolls to one.
      const { pane } = setup({ panes: [{ ...sidebar.panes![0], current: undefined }] });
      const tree = (name: string) => within(pane(name)).getByRole('tree');
      tree('Items').scrollTop = 48;
      tree('Orders').scrollTop = 96;
      const edge = screen.getByRole('separator', { name: 'Resize sidebar' });
      const pointer = (type: string, clientX: number) => {
        const event = new MouseEvent(type, { bubbles: true, cancelable: true, button: 0, clientX });
        Object.defineProperties(event, { pointerId: { value: 1 }, isPrimary: { value: true } });
        fireEvent(edge, event);
        act(() => {
          const due = queue;
          queue = [];
          for (const run of due) {
            run(0);
          }
        });
      };

      pointer('pointerdown', 244);
      pointer('pointermove', 100);
      expect(screen.queryByRole('region', { name: 'Orders' })).toBeNull();
      pointer('pointermove', 244);
      expect([tree('Items').scrollTop, tree('Orders').scrollTop]).toEqual([48, 96]);
    } finally {
      vi.unstubAllGlobals();
      offsets.restore();
    }
  });

  it('chooses an entry of any tree', async () => {
    const user = userEvent.setup();
    const { onChoose, pane } = setup();
    await user.click(within(pane('Orders')).getByRole('treeitem', { name: 'Open' }));
    expect(onChoose).toHaveBeenLastCalledWith(
      'open',
      expect.objectContaining({ type: 'click' }),
      'orders',
    );
    await user.click(within(pane('Items')).getByRole('treeitem', { name: 'Home' }));
    expect(onChoose).toHaveBeenLastCalledWith('home', expect.objectContaining({ type: 'click' }));
  });

  it("F6 visits each pane: an open one's tree, a closed one's title", () => {
    setup();
    const seen: Array<string | null | undefined> = [];
    act(() => {
      screen.getByRole('button', { name: 'Collapse sidebar' }).focus();
    });
    for (let at = 0; at < 3; at++) {
      f6();
      seen.push(
        region(),
        document.activeElement?.getAttribute('role') ?? document.activeElement?.textContent,
      );
    }

    expect(seen.slice(0, 4)).toEqual(['sidebar:orders', 'treeitem', 'sidebar:extra', 'Extra']);
    expect(seen[4]).toBe('island');
    f6(true);
    f6(true);
    expect(region()).toBe('sidebar:orders');
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(region()).toBe('island');
  });
});

describe('a pane whose tree is asked for', () => {
  const alive = vi.fn<(on: boolean) => void>();
  const Source = () => {
    useEffect(() => {
      alive(true);
      return () => {
        alive(false);
      };
    }, []);
    return null;
  };

  const asked = (over: Partial<ShellSidebarPane> = {}): Partial<ShellSidebar> => ({
    panes: [
      {
        ...sidebar.panes![0],
        note: 'from Beta',
        nodes: [],
        current: undefined,
        status: undefined,
        source: <Source />,
        say: { text: 'Loading…', busy: true },
        ...over,
      },
    ],
  });

  it('is there with no nodes, says whose it is, and has its source mounted while it is open and only then', async () => {
    const user = userEvent.setup();
    setup(asked({ collapsed: true }));
    const region = screen.getByRole('region', { name: 'Orders from Beta' });
    expect(alive).not.toHaveBeenCalled();
    await user.click(within(region).getByRole('button', { name: 'Orders' }));
    expect(alive.mock.calls).toEqual([[true]]);
    expect(within(region).getByRole('status')).toHaveTextContent('Loading…');
    expect(within(region).queryByRole('tree')).toBeNull();
    await user.click(within(region).getByRole('button', { name: 'Orders' }));
    expect(alive.mock.calls).toEqual([[true], [false]]);
  });

  it('has its source mounted in the collapsed sidebar while its flyout is open', async () => {
    const user = userEvent.setup();
    const store = createPanelStore();
    store.toggleSidebar();
    const { redraw } = setup(asked(), store);
    expect(alive).not.toHaveBeenCalled();
    screen.getByRole('button', { name: 'Orders, from Beta' }).focus();
    await user.keyboard('{ArrowRight}');
    expect(alive.mock.calls).toEqual([[true]]);
    expect(
      within(screen.getByRole('menu', { name: 'Orders' })).getByRole('menuitem', {
        name: 'Loading…',
      }),
    ).toHaveAttribute('aria-disabled', 'true');
    redraw(asked({ nodes: [{ id: 'open', label: 'Open', icon: 'box' }], say: undefined }));
    expect(await screen.findByRole('menuitemradio', { name: 'Open' })).toBeInTheDocument();
    await user.keyboard('{Escape}');
    expect(alive.mock.calls).toEqual([[true], [false]]);
  });

  it('says after five seconds that it is still loading, and has a Retry when the window gives one', () => {
    vi.useFakeTimers();
    try {
      const again = vi.fn();
      const { redraw } = setup(asked());
      act(() => {
        vi.advanceTimersByTime(5000);
      });
      expect(screen.getByText('Still loading')).toBeTruthy();
      redraw(asked({ say: { text: 'Orders could not be shown.', onRetry: again } }));
      expect(screen.getByText('Orders could not be shown.')).toBeTruthy();
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
      expect(again).toHaveBeenCalledOnce();
    } finally {
      vi.useRealTimers();
    }
  });

  it('takes the focus on its words, and gives it to the tree that comes in their place', () => {
    const { redraw, title } = setup({ ...asked(), title: 'Items' });
    act(() => {
      screen.getByText('Loading…').parentElement?.focus();
    });
    expect(region()).toBe('sidebar:orders');
    redraw(
      asked({
        nodes: [{ id: 'open', label: 'Open', icon: 'box' }],
        say: undefined,
        note: undefined,
      }),
    );
    expect(document.activeElement).toBe(screen.getByRole('treeitem', { name: 'Open' }));
    // A focus that was not on the words stays where it is.
    act(() => {
      title('Orders').focus();
    });
    redraw(asked({ note: undefined }));
    redraw(
      asked({
        nodes: [{ id: 'open', label: 'Open', icon: 'box' }],
        say: undefined,
        note: undefined,
      }),
    );
    expect(document.activeElement).toBe(title('Orders'));
  });
});

describe('a closed tree that shows the page on screen', () => {
  const panes: ShellSidebar['panes'] = [
    {
      id: 'extra',
      title: 'Extra',
      icon: 'box',
      weight: 60,
      collapsed: true,
      revealed: true,
      current: 'one',
      nodes: [{ id: 'one', label: 'One', icon: 'box' }],
    },
  ];

  it('opens once, and stays closed where the person closed it, also when the sidebar is drawn anew', () => {
    const store = createPanelStore();
    const first = setup({ panes }, store);
    expect(first.title('Extra')).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(first.title('Extra'));
    expect(first.title('Extra')).toHaveAttribute('aria-expanded', 'false');
    cleanup();
    const again = setup({ panes }, store);
    expect(again.title('Extra')).toHaveAttribute('aria-expanded', 'false');
  });
});

describe('the header of a pane', () => {
  it("has its first two commands as buttons, and the others and the window's own in More", async () => {
    const user = userEvent.setup();
    const { pane, store, kept } = setup();
    store.setPanes(
      'acme',
      [
        { id: 'main', weight: 100 },
        { id: 'orders', weight: 80 },
      ],
      { main: { weight: 120, collapsed: false }, orders: { weight: 60, collapsed: false } },
    );
    await user.click(within(pane('Orders')).getByRole('button', { name: 'Add order' }));
    expect(orders.add).toHaveBeenCalledWith(expect.objectContaining({ type: 'click' }));
    await user.click(within(pane('Orders')).getByRole('button', { name: 'Show late' }));
    expect(orders.late).not.toHaveBeenCalled();

    const more = async () =>
      user.click(within(pane('Orders')).getByRole('button', { name: 'More actions for Orders' }));
    await more();
    const menu = screen.getByRole('menu', { name: 'Orders' });
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((item) => item.textContent),
    ).toEqual(['Count again', 'Collapse all groups', 'Reset pane sizes']);
    await user.click(within(menu).getByRole('menuitem', { name: 'Count again' }));
    expect(orders.count).toHaveBeenCalledOnce();

    await more();
    await user.click(screen.getByRole('menuitem', { name: 'Collapse all groups' }));
    expect(within(pane('Orders')).getByRole('treeitem', { name: 'More orders' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );

    await more();
    await user.click(screen.getByRole('menuitem', { name: 'Reset pane sizes' }));
    expect(kept()).toBeUndefined();
  });
});

describe('the collapsed sidebar with more trees', () => {
  const collapsed = () => {
    const store = createPanelStore();
    store.toggleSidebar();
    return setup({}, store);
  };

  it("has one item for each pane after the main tree's own, the one that holds the page marked", () => {
    collapsed();
    const group = screen.getByRole('group', { name: 'Acme items' });
    expect(
      within(group)
        .getAllByRole('button')
        .map((item) => [item.getAttribute('aria-label'), item.getAttribute('aria-current')]),
    ).toEqual([
      ['Home', null],
      ['Group', null],
      ['Orders', 'true'],
      ['Extra', null],
    ]);
  });

  it("says there what a closed pane would say, on the item's mark and in its tip", () => {
    collapsed();
    const item = screen.getByRole('button', { name: 'Orders' });
    expect(item.querySelector('[data-ov-role="error"]')).not.toBeNull();
    expect(item.getAttribute('data-ov-tip')).toBe('Orders\n2 failed');
    expect(screen.getByRole('button', { name: 'Extra' }).getAttribute('data-ov-tip')).toBe('Extra');
  });

  it("opens a pane's tree in a flyout, its groups as submenus, and tells them as that pane's", async () => {
    const user = userEvent.setup();
    const { told, onChoose } = collapsed();
    screen.getByRole('button', { name: 'Orders' }).focus();
    await user.keyboard('{ArrowRight}');
    const menu = screen.getByRole('menu', { name: 'Orders' });
    expect(told('orders')).toEqual(['more']);
    expect(within(menu).getByRole('menuitem', { name: /More orders/ })).toBeTruthy();
    await user.click(within(menu).getByRole('menuitemradio', { name: 'Open' }));
    expect(onChoose).toHaveBeenCalledWith('open', undefined, 'orders');
    expect(told('orders')).toEqual([]);
  });
});
