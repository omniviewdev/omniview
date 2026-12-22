import { MenuHost } from '@omniviewdev/kit';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { createPanelStore, restorePanel, serialise, type PanelStore } from './core/panel';
import { staticPanel } from './panel/testing';
import { installPopover, teardown } from './notices/testing';
import type { ShellRegistration } from './registration';
import { Shell } from './Shell';
import { staticTabs, STATIC_RAIL } from './testing';

// The sidebar's separator and its collapsed column (UX findings 2026-12, status/ux-sidebar.md). Plugin-agnostic: an invented plugin and tree.
const registration: ShellRegistration = {
  plugin: { name: 'Acme' },
  rail: STATIC_RAIL,
  sidebar: {
    label: 'Acme items',
    title: 'Items',
    nodes: [
      { id: 'home', label: 'Home', icon: 'house' },
      { id: 'group', label: 'Group', icon: 'layers', children: [{ id: 'widgets', label: 'Widgets', icon: 'box', count: 89 }, { id: 'gadgets', label: 'Gadgets', icon: 'box' }] },
    ],
    open: ['group'],
    current: 'widgets',
  },
};

function renderSidebar(store: PanelStore = createPanelStore(), extra: Partial<Parameters<typeof Shell>[0]> = {}) {
  const onChoose = vi.fn();
  const tabs = staticTabs([{ title: 'Widgets', icon: 'box', path: ['Acme', 'Widgets'] }]);
  const view = render(
    <MenuHost>
      <Shell registration={registration} tabs={tabs} renderPage={() => null} empty={null} onChoose={onChoose} panel={staticPanel({ store })} {...extra} />
    </MenuHost>,
  );
  const nav = () => screen.getByRole('navigation', { name: 'Acme items' });
  return { ...view, store, onChoose, nav, separator: () => screen.getByRole('separator', { name: 'Resize sidebar' }) };
}

// jsdom has no Popover API: the flyout is a popover, and `installPopover` is the rule that shows it.
beforeAll(installPopover);
afterAll(teardown);

afterEach(() => {
  cleanup();
});

describe('the sidebar\'s separator', () => {
  it('is a vertical separator in the tab order that names what it sizes and says its width within the window\'s limits', () => {
    const { separator, nav } = renderSidebar();
    const handle = separator();
    expect(handle).toHaveAttribute('aria-orientation', 'vertical');
    expect(handle).toHaveAttribute('tabindex', '0');
    expect(handle).toHaveAttribute('aria-controls', nav().id);
    expect(handle).toHaveAttribute('aria-valuenow', '244');
    expect(handle).toHaveAttribute('aria-valuemin', '180');
    expect(handle).toHaveAttribute('aria-valuemax', String(Math.max(180, Math.min(480, Math.floor(window.innerWidth * 0.4)))));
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
  it('the header\'s toggle collapses it to a column of its top-level nodes, the one holding the page marked, and the column\'s toggle expands it with the focus kept', async () => {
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
    expect(document.activeElement).toBe(within(nav()).getByRole('button', { name: 'Collapse sidebar' }));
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
    expect(within(menu).getByRole('menuitemradio', { name: /Gadgets/ })).toHaveAttribute('aria-checked', 'false');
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
      sidebar: { ...registration.sidebar!, nodes: [{ id: 'home', label: 'Home', icon: 'house' }, { id: 'group', label: 'Group', icon: 'layers', children: [{ id: 'widgets', label: 'Widgets', icon: 'box' }] }] },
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
        <Shell registration={registration} tabs={staticTabs([{ title: 'Widgets', icon: 'box', path: ['Acme', 'Widgets'] }])} renderPage={() => null} empty={null} onChoose={onChoose} panel={staticPanel({ store })} onSidebarOpen={opened} onSidebarIntent={intent} />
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
    const restored = restorePanel(JSON.parse(JSON.stringify(serialise(before.getSnapshot()))), { now: 0 });
    if (!restored.ok) {
      throw new Error(restored.detail);
    }

    const { nav, separator } = renderSidebar(createPanelStore({ initial: restored.state }));
    expect(nav()).toHaveAttribute('data-collapsed');
    expect(nav().style.getPropertyValue('--_size')).toBe('300px');
    expect(separator()).toHaveAttribute('aria-valuetext', 'Sidebar collapsed');
  });
});
