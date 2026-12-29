import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, restorePanel, serialise, type PanelStore } from './core/panel';
import { staticPanel } from './panel/testing';
import { installPopover, teardown } from './notices/testing';
import type { ShellRegistration } from './registration';
import { Shell } from './Shell';
import { staticTabs, STATIC_RAIL } from './testing';

// The sidebar's separator and its collapsed column (UX findings 2026-12). Plugin-agnostic: an invented plugin and tree.
const registration: ShellRegistration = {
  plugin: { name: 'Acme' },
  rail: STATIC_RAIL,
  sidebar: {
    label: 'Acme items',
    title: 'Items',
    nodes: [
      { id: 'home', label: 'Home', icon: 'house' },
      {
        id: 'group',
        label: 'Group',
        icon: 'layers',
        children: [
          { id: 'widgets', label: 'Widgets', icon: 'box', count: 89 },
          { id: 'gadgets', label: 'Gadgets', icon: 'box' },
        ],
      },
    ],
    open: ['group'],
    current: 'widgets',
  },
};

function renderSidebar(
  store: PanelStore = createPanelStore(),
  extra: Partial<Parameters<typeof Shell>[0]> = {},
) {
  const onChoose = vi.fn();
  const tabs = staticTabs([{ title: 'Widgets', icon: 'box', path: ['Acme', 'Widgets'] }]);
  const view = render(
    <MenuHost>
      <Shell
        registration={registration}
        tabs={tabs}
        renderPage={() => null}
        empty={null}
        onChoose={onChoose}
        panel={staticPanel({ store })}
        {...extra}
      />
    </MenuHost>,
  );
  const nav = () => screen.getByRole('navigation', { name: 'Acme items' });
  return {
    ...view,
    store,
    onChoose,
    nav,
    separator: () => screen.getByRole('separator', { name: 'Resize sidebar' }),
  };
}

// jsdom has no Popover API: the flyout is a popover, and `installPopover` is the rule that shows it.
beforeAll(installPopover);
afterAll(teardown);

afterEach(() => {
  cleanup();
});

describe("the sidebar's separator", () => {
  it("is a vertical separator in the tab order that names what it sizes and says its width within the window's limits", () => {
    const { separator, nav } = renderSidebar();
    const handle = separator();
    expect(handle).toHaveAttribute('aria-orientation', 'vertical');
    expect(handle).toHaveAttribute('tabindex', '0');
    expect(handle).toHaveAttribute('aria-controls', nav().id);
    expect(handle).toHaveAttribute('aria-valuenow', '244');
    expect(handle).toHaveAttribute('aria-valuemin', '180');
    expect(handle).toHaveAttribute(
      'aria-valuemax',
      String(Math.max(180, Math.min(480, Math.floor(window.innerWidth * 0.4)))),
    );
  });

  it('sizes the sidebar with the arrows, and a double click puts it back at 244', () => {
    const { separator, store, nav } = renderSidebar();
    fireEvent.keyDown(separator(), { key: 'ArrowLeft' });
    expect(store.getSnapshot().sidebar.width).toBe(228);
    expect(separator()).toHaveAttribute('aria-valuenow', '228');
    expect(nav().style.getPropertyValue('--_size')).toBe('228px');
    fireEvent.doubleClick(separator());
    expect(store.getSnapshot().sidebar.width).toBeNull();
    expect(nav().style.getPropertyValue('--_size')).toBe('');
  });
});

describe('collapsing the sidebar', () => {
  it("the header's toggle collapses it to a column of its top-level nodes, the one holding the page marked, and the column's toggle expands it with the focus kept", async () => {
    const user = userEvent.setup();
    const { nav, store } = renderSidebar();
    await user.click(within(nav()).getByRole('button', { name: 'Collapse sidebar' }));
    expect(store.getSnapshot().sidebar.collapsed).toBe(true);
    expect(nav()).toHaveAttribute('data-collapsed');
    expect(within(nav()).queryByRole('tree')).toBeNull();
    expect(within(nav()).getByRole('button', { name: 'Home' })).not.toHaveAttribute('aria-current');
    const group = within(nav()).getByRole('button', { name: 'Group' });
    expect(group).toHaveAttribute('aria-current', 'true');
    expect(group).toHaveAttribute('aria-haspopup', 'menu');
    expect(group).toHaveAttribute('data-shell-focus');
    const expand = within(nav()).getByRole('button', { name: 'Expand sidebar' });
    expect(document.activeElement).toBe(expand);
    await user.click(expand);
    expect(store.getSnapshot().sidebar.collapsed).toBe(false);
    expect(within(nav()).getByRole('tree')).toBeTruthy();
    expect(document.activeElement).toBe(
      within(nav()).getByRole('button', { name: 'Collapse sidebar' }),
    );
  });

  it('a leaf of the column navigates as the tree does', async () => {
    const user = userEvent.setup();
    const store = createPanelStore();
    store.toggleSidebar();
    const { nav, onChoose } = renderSidebar(store);
    await user.click(within(nav()).getByRole('button', { name: 'Home' }));
    expect(onChoose).toHaveBeenCalledWith('home', expect.objectContaining({ type: 'click' }));
  });

  it('a group opens its entries in a flyout with the right arrow, the current one checked with its count; choosing one navigates, and Escape gives the focus back', async () => {
    const user = userEvent.setup();
    const store = createPanelStore();
    store.toggleSidebar();
    const { nav, onChoose } = renderSidebar(store);
    const group = within(nav()).getByRole('button', { name: 'Group' });
    group.focus();
    await user.keyboard('{ArrowRight}');
    const menu = screen.getByRole('menu', { name: 'Group' });
    expect(within(menu).getByRole('group', { name: 'Group' })).toBeTruthy();
    const widgets = within(menu).getByRole('menuitemradio', { name: /Widgets/ });
    expect(widgets).toHaveAttribute('aria-checked', 'true');
    expect(widgets.textContent).toContain('89');
    expect(within(menu).getByRole('menuitemradio', { name: /Gadgets/ })).toHaveAttribute(
      'aria-checked',
      'false',
    );
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(group);

    await user.keyboard('{ArrowRight}{ArrowDown}{Enter}');
    expect(onChoose).toHaveBeenCalledWith('gadgets', undefined);
  });

  it('reports the group of the open flyout as open, shows counts that arrive while it is open, and tells the intent of its entries', async () => {
    const user = userEvent.setup();
    const store = createPanelStore();
    store.toggleSidebar();
    const opened = vi.fn();
    const intent = vi.fn();
    const bare: ShellRegistration = {
      ...registration,
      sidebar: {
        ...registration.sidebar!,
        nodes: [
          { id: 'home', label: 'Home', icon: 'house' },
          {
            id: 'group',
            label: 'Group',
            icon: 'layers',
            children: [{ id: 'widgets', label: 'Widgets', icon: 'box' }],
          },
        ],
      },
    };
    const props = { onSidebarOpen: opened, onSidebarIntent: intent, registration: bare };
    const { nav, rerender, onChoose } = renderSidebar(store, props);
    await user.hover(within(nav()).getByRole('button', { name: 'Home' }));
    expect(intent).toHaveBeenLastCalledWith('home', 'on', 'pointer');
    await user.unhover(within(nav()).getByRole('button', { name: 'Home' }));
    expect(intent).toHaveBeenLastCalledWith('home', 'off', 'pointer');

    within(nav()).getByRole('button', { name: 'Group' }).focus();
    await user.keyboard('{ArrowRight}');
    expect(opened.mock.lastCall?.[1]).toEqual(['group']);
    expect(intent).toHaveBeenLastCalledWith('widgets', 'on', 'focus');

    rerender(
      <MenuHost>
        <Shell
          registration={registration}
          tabs={staticTabs([{ title: 'Widgets', icon: 'box', path: ['Acme', 'Widgets'] }])}
          renderPage={() => null}
          empty={null}
          onChoose={onChoose}
          panel={staticPanel({ store })}
          onSidebarOpen={opened}
          onSidebarIntent={intent}
        />
      </MenuHost>,
    );
    expect(screen.getByRole('menuitemradio', { name: /Widgets/ }).textContent).toContain('89');

    await user.keyboard('{Escape}');
    expect(opened.mock.lastCall?.[1]).toEqual([]);
    expect(intent).toHaveBeenCalledWith('widgets', 'off', 'focus');
  });

  it('comes back collapsed at the width it had from the saved panel', () => {
    const before = createPanelStore();
    before.resizeSidebar({ size: 300 });
    before.toggleSidebar();
    const restored = restorePanel(JSON.parse(JSON.stringify(serialise(before.getSnapshot()))), {
      now: 0,
    });
    if (!restored.ok) {
      throw new Error(restored.detail);
    }

    const { nav, separator } = renderSidebar(createPanelStore({ initial: restored.state }));
    expect(nav()).toHaveAttribute('data-collapsed');
    expect(nav().style.getPropertyValue('--_size')).toBe('300px');
    expect(separator()).toHaveAttribute('aria-valuetext', 'Sidebar collapsed');
  });
});

/** A pointer event on the separator. jsdom has no PointerEvent, so a mouse event carries what the splitter reads. */
function pointer(
  target: Element,
  type: 'pointerdown' | 'pointermove' | 'pointerup',
  clientX: number,
) {
  const event = new MouseEvent(type, { bubbles: true, cancelable: true, button: 0, clientX });
  Object.defineProperties(event, { pointerId: { value: 1 }, isPrimary: { value: true } });
  fireEvent(target, event);
}

describe('dragging the separator across the collapse line', () => {
  let queue: FrameRequestCallback[] = [];

  beforeEach(() => {
    queue = [];
    vi.stubGlobal('requestAnimationFrame', (run: FrameRequestCallback) => queue.push(run));
    vi.stubGlobal('cancelAnimationFrame', vi.fn());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    Reflect.deleteProperty(HTMLElement.prototype, 'scrollTop');
  });

  /** jsdom has no layout and keeps no scroll offset: each element keeps what is written to it. */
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
  };

  /** A move of the pointer, and its frame. */
  const drag = (separator: Element, clientX: number) => {
    pointer(separator, 'pointermove', clientX);
    act(() => {
      for (const run of queue.splice(0)) {
        run(0);
      }
    });
  };

  it('draws the icon column before the release, which commits the collapse', () => {
    const { nav, separator, store } = renderSidebar();
    pointer(separator(), 'pointerdown', 244);
    drag(separator(), 100);
    expect(store.getSnapshot().sidebar.collapsed).toBe(false);
    expect(nav()).toHaveAttribute('data-collapsed');
    expect(within(nav()).queryByRole('tree')).toBeNull();
    expect(within(nav()).getByRole('button', { name: 'Group' })).toBeTruthy();
    expect(within(nav()).getByRole('button', { name: 'Expand sidebar' })).toBeTruthy();
    expect(separator()).toHaveAttribute('aria-valuetext', 'Sidebar collapsed');
    expect(separator()).toHaveAttribute('aria-valuemin', '40');
    expect(document.activeElement).toBe(separator());

    pointer(separator(), 'pointerup', 100);
    expect(store.getSnapshot().sidebar.collapsed).toBe(true);
    expect(nav()).toHaveAttribute('data-collapsed');
    expect(nav().style.inlineSize).toBe('');
  });

  it('draws the tree before the release of a drag out of the column', () => {
    const store = createPanelStore();
    store.toggleSidebar();
    const { nav, separator } = renderSidebar(store);
    pointer(separator(), 'pointerdown', 40);
    drag(separator(), 200);
    expect(store.getSnapshot().sidebar.collapsed).toBe(true);
    expect(nav()).not.toHaveAttribute('data-collapsed');
    expect(within(nav()).getByRole('tree')).toBeTruthy();
    expect(separator()).toHaveAttribute('aria-valuemin', '180');
    expect(separator()).toHaveAttribute('aria-valuetext', 'Sidebar expanded');
    expect(separator()).not.toHaveAttribute('aria-valuenow');
    pointer(separator(), 'pointerup', 200);
    expect(separator()).toHaveAttribute('aria-valuetext', 'Sidebar 200 pixels');
    expect(separator()).toHaveAttribute('aria-valuenow', '200');
    expect(store.getSnapshot().sidebar.collapsed).toBe(false);
    expect(within(nav()).getByRole('tree')).toBeTruthy();
  });

  it('puts the form and the width back together on Escape', () => {
    const { nav, separator } = renderSidebar();
    pointer(separator(), 'pointerdown', 244);
    drag(separator(), 100);
    expect(nav()).toHaveAttribute('data-collapsed');
    expect(within(nav()).queryByRole('tree')).toBeNull();
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(nav()).not.toHaveAttribute('data-collapsed');
    expect(within(nav()).getByRole('tree')).toBeTruthy();
    expect(nav().style.inlineSize).toBe('');
  });

  it('brings the tree back with its groups and scroll after a drag in and out', () => {
    stubScroll();
    const { nav, separator } = renderSidebar();
    const group = () => within(nav()).getByRole('treeitem', { name: /Group/ });
    fireEvent.click(group());
    expect(group()).toHaveAttribute('aria-expanded', 'false');
    within(nav()).getByRole('tree').scrollTop = 48;
    pointer(separator(), 'pointerdown', 244);
    drag(separator(), 100);
    expect(nav()).toHaveAttribute('data-collapsed');
    expect(within(nav()).queryByRole('tree')).toBeNull();
    drag(separator(), 244);
    expect(group()).toHaveAttribute('aria-expanded', 'false');
    expect(within(nav()).getByRole('tree').scrollTop).toBe(48);
    pointer(separator(), 'pointerup', 244);
    expect(group()).toHaveAttribute('aria-expanded', 'false');
  });

  it('keeps what is scrolled during the drag when it ends, and gives no old offset to a later toggle', () => {
    stubScroll();
    const { nav, separator } = renderSidebar();
    const tree = () => within(nav()).getByRole('tree');
    tree().scrollTop = 48;
    pointer(separator(), 'pointerdown', 244);
    drag(separator(), 100);
    drag(separator(), 244);
    tree().scrollTop = 96;
    pointer(separator(), 'pointerup', 244);
    expect(tree().scrollTop).toBe(96);

    pointer(separator(), 'pointerdown', 244);
    drag(separator(), 100);
    pointer(separator(), 'pointerup', 100);
    fireEvent.click(within(nav()).getByRole('button', { name: 'Expand sidebar' }));
    expect(tree().scrollTop).toBe(0);
  });

  it('brings the column back with its scroll after a drag out and in', () => {
    stubScroll();
    const store = createPanelStore();
    store.toggleSidebar();
    const { nav, separator } = renderSidebar(store);
    const column = () => nav().querySelector('[data-shell-part="sidebarColumn"]')!;
    column().scrollTop = 40;
    pointer(separator(), 'pointerdown', 40);
    drag(separator(), 200);
    expect(within(nav()).getByRole('tree')).toBeTruthy();
    drag(separator(), 40);
    expect(column().scrollTop).toBe(40);
  });

  it('draws the form in the frame that crosses the line, not after it', () => {
    const { nav, separator } = renderSidebar();
    pointer(separator(), 'pointerdown', 244);
    pointer(separator(), 'pointermove', 100);
    // Outside act, where React schedules an update for later unless it is flushed.
    vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', false);
    for (const run of queue.splice(0)) {
      run(0);
    }

    expect(nav().hasAttribute('data-collapsed')).toBe(true);
    expect(nav().style.inlineSize).toBe('40px');
  });

  it('closes an open flyout of the column when the drag starts', async () => {
    const user = userEvent.setup();
    const store = createPanelStore();
    store.toggleSidebar();
    const { nav, separator } = renderSidebar(store);
    within(nav()).getByRole('button', { name: 'Group' }).focus();
    await user.keyboard('{ArrowRight}');
    expect(screen.getByRole('menu', { name: 'Group' })).toBeTruthy();
    pointer(separator(), 'pointerdown', 40);
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(separator());
  });
});
