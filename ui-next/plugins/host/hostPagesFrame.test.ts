import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createElement, useEffect } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { acme } from '../testing';
import type { PluginSource } from '../loader/pluginSource';
import {
  registerHostPage,
  type HostPageDefinition,
  type HostPageProps,
} from '../../shell/hostPages';
import { HOST_PLUGIN } from '../../shell/hostPages';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// PluginHost registers product pages at import time. Keep the frame in its own
// module graph so registry tests can still start with no pages.
const page = (
  id: string,
  title: string,
  icon: HostPageDefinition['icon'] = 'box',
): HostPageDefinition => ({ id, title, icon, Page: () => null });
const ACME: PluginEntry = { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() };

/** How often the stand-in pages of the frame tests were drawn from scratch. */
const mounts = { follows: 0, leaves: 0 };

/** A stand-in page that follows its route, counts how often it is drawn from scratch, and changes its own route when it is pressed. */
function Follows({ tabs, tabId }: HostPageProps) {
  useEffect(() => {
    mounts.follows += 1;
  }, []);
  return createElement(
    'button',
    {
      type: 'button',
      onClick: () => {
        tabs.replace(tabId, { plugin: HOST_PLUGIN, contribution: 'follows', params: { n: '2' } });
      },
    },
    'change follows',
  );
}

/** The same, for a page that does not follow its route. */
function Leaves({ tabs, tabId }: HostPageProps) {
  useEffect(() => {
    mounts.leaves += 1;
  }, []);
  return createElement(
    'button',
    {
      type: 'button',
      onClick: () => {
        tabs.replace(tabId, { plugin: HOST_PLUGIN, contribution: 'leaves', params: { n: '2' } });
      },
    },
    'change leaves',
  );
}

describe("the window's frame for a host page", () => {
  const BETA: PluginEntry = {
    id: 'beta',
    name: 'Beta plugin',
    phase: 'ready',
    contribution: acme({ plugin: { name: 'Beta' }, rail: { icon: 'server', order: 2 } }),
  };
  const entries: readonly PluginEntry[] = [ACME, BETA];

  beforeAll(() => {
    registerHostPage({
      id: 'plugins',
      title: 'Plugins',
      icon: 'blocks',
      Page: () => createElement('p', null, 'the page of the host'),
    });
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  /** A window saved with one tab, the page of the host's own, on screen. */
  function saved() {
    const route = { plugin: HOST_PLUGIN, contribution: 'plugins', params: {} };
    const text = JSON.stringify({
      version: SESSION_VERSION,
      tabs: {
        version: 2,
        active: 'host-tab',
        tabs: [{ id: 'host-tab', route, key: 'host:plugins', pinned: false, preview: false }],
      },
      rail: null,
      panel: { version: 1 },
    });
    return openSession(
      { read: async () => text, write: async () => undefined, keep: async () => undefined },
      text,
    );
  }

  const mount = () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const plugins: PluginSource = { getSnapshot: () => entries, subscribe: () => () => undefined };
    render(
      createElement(PluginHost, {
        plugins,
        inventory: 'ready',
        link: NO_ROUTE,
        onRetry: vi.fn(),
        onRetryInventory: vi.fn(),
        session: saved(),
      }),
    );
  };

  const frame = (): HTMLElement => {
    const found = document.querySelector<HTMLElement>('[data-shell-part="frame"]');
    if (found === null) {
      throw new Error('the window draws no frame');
    }

    return found;
  };

  const railButtons = (): HTMLElement[] =>
    within(screen.getByRole('group', { name: 'Plugins' })).getAllByRole('button');

  it('has the rail, no sidebar and no scope lane, draws the page as a pane, and marks no entry of the rail current', () => {
    mount();

    expect(screen.getByText('the page of the host')).toBeInTheDocument();
    expect(
      within(screen.getByRole('tablist', { name: 'Open tabs' }))
        .getAllByRole('tab')
        .map((tab) => tab.textContent),
    ).toEqual(['Plugins']);
    expect(frame()).toHaveAttribute('data-rail');
    expect(frame()).not.toHaveAttribute('data-sidebar');
    expect(screen.queryByRole('navigation', { name: /navigation$/ })).toBeNull();
    expect(screen.queryByRole('group', { name: /scope$/ })).toBeNull();
    const layouts = [...document.querySelectorAll('[data-layout]')].map((element) =>
      element.getAttribute('data-layout'),
    );
    expect(layouts.length).toBeGreaterThan(0);
    expect(new Set(layouts)).toEqual(new Set(['pane']));
    expect(railButtons()).toHaveLength(2);
    expect(railButtons().filter((button) => button.hasAttribute('aria-current'))).toEqual([]);
  });

  it("has no sidebar, the page's own layout and the app's landmark for Home while a plugin is still loading", () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const text = JSON.stringify({
      version: SESSION_VERSION,
      tabs: {
        version: 2,
        active: 'h',
        tabs: [
          {
            id: 'h',
            route: { plugin: HOST_PLUGIN, contribution: 'home', params: {} },
            pinned: false,
            preview: false,
          },
        ],
      },
      panel: { version: 1 },
    });
    const listed: readonly PluginEntry[] = [
      ACME,
      { id: 'slow', name: 'Slow plugin', phase: 'loading' },
    ];
    const loading: PluginSource = { getSnapshot: () => listed, subscribe: () => () => undefined };
    render(
      createElement(PluginHost, {
        plugins: loading,
        inventory: 'ready',
        link: NO_ROUTE,
        onRetry: vi.fn(),
        onRetryInventory: vi.fn(),
        session: openSession(
          { read: async () => text, write: async () => undefined, keep: async () => undefined },
          text,
        ),
      }),
    );

    expect(frame()).not.toHaveAttribute('data-sidebar');
    expect(screen.getByRole('main', { name: 'Omniview workspace' })).toBeInTheDocument();
    expect(
      new Set(
        [...document.querySelectorAll('[data-layout]')].map((element) =>
          element.getAttribute('data-layout'),
        ),
      ),
    ).toEqual(new Set(['frame']));
  });

  it("opens the plugin's home in a tab when its rail entry is chosen, instead of changing a sidebar, and keeps the page's tab", async () => {
    mount();
    const entry = railButtons().find((button) => button.getAttribute('aria-label') === 'Beta');
    expect(entry).toBeDefined();

    await act(async () => {
      await userEvent.setup().click(entry ?? document.body);
    });

    const tabs = within(screen.getByRole('tablist', { name: 'Open tabs' })).getAllByRole('tab');
    expect(tabs.map((tab) => tab.textContent)).toEqual(['Plugins', 'Widgets']);
    expect(tabs[1]).toHaveAttribute('aria-selected', 'true');
    expect(frame()).toHaveAttribute('data-sidebar');
    expect(screen.getByRole('navigation', { name: 'Acme navigation' })).toBeInTheDocument();
    expect(
      railButtons()
        .filter((button) => button.hasAttribute('aria-current'))
        .map((button) => button.getAttribute('aria-label')),
    ).toEqual(['Beta']);
  });

  /** A window saved with these tabs of the host's own pages, the first on screen. */
  const mountSaved = (
    list: ReadonlyArray<{ readonly id: string; readonly contribution: string }>,
  ) => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const plugins: PluginSource = { getSnapshot: () => entries, subscribe: () => () => undefined };
    const tabs = list.map((tab) => ({
      id: tab.id,
      route: { plugin: HOST_PLUGIN, contribution: tab.contribution, params: {} },
      key: `host:${tab.contribution}`,
      pinned: false,
      preview: false,
    }));
    const text = JSON.stringify({
      version: SESSION_VERSION,
      tabs: { version: 2, active: list[0]?.id ?? null, tabs },
      rail: null,
      panel: { version: 1 },
    });
    render(
      createElement(PluginHost, {
        plugins,
        inventory: 'ready',
        link: NO_ROUTE,
        onRetry: vi.fn(),
        onRetryInventory: vi.fn(),
        session: openSession(
          { read: async () => text, write: async () => undefined, keep: async () => undefined },
          text,
        ),
      }),
    );
  };

  it('does not bring back a saved tab of a page the window does not offer, and keeps the others', () => {
    registerHostPage({
      ...page('iota', 'Iota'),
      unavailable: () => 'Iota is not in this version of Omniview.',
      Page: () => createElement('p', null, 'the page iota'),
    });
    mountSaved([
      { id: 'a', contribution: 'plugins' },
      { id: 'b', contribution: 'iota' },
    ]);

    expect(
      within(screen.getByRole('tablist', { name: 'Open tabs' }))
        .getAllByRole('tab')
        .map((tab) => tab.textContent),
    ).toEqual(['Plugins']);
    expect(screen.queryByText('the page iota')).toBeNull();
  });

  it('keeps a page that follows its route when only the parameters change', async () => {
    registerHostPage({
      ...page('follows', 'Follows'),
      singleton: false,
      followsRoute: true,
      Page: Follows,
    });
    mounts.follows = 0;
    mountSaved([{ id: 'a', contribution: 'follows' }]);
    expect(mounts.follows).toBe(1);

    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'change follows' }));
    });

    expect(mounts.follows).toBe(1);
    expect(screen.getByRole('button', { name: 'change follows' })).toBeInTheDocument();
  });

  it('draws a page that does not follow its route again when the parameters change', async () => {
    registerHostPage({ ...page('leaves', 'Leaves'), singleton: false, Page: Leaves });
    mounts.leaves = 0;
    mountSaved([{ id: 'a', contribution: 'leaves' }]);
    expect(mounts.leaves).toBe(1);

    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'change leaves' }));
    });

    expect(mounts.leaves).toBe(2);
  });

  describe('with host pages that ask for an entry in the rail', () => {
    const stand = (
      id: string,
      title: string,
      order: number | undefined,
      icon: HostPageDefinition['icon'] = 'layers',
    ): HostPageDefinition => ({
      id,
      title,
      icon,
      ...(order === undefined ? {} : { rail: { order } }),
      Page: () => createElement('p', null, `the page ${id}`),
    });
    const pages = () => within(screen.getByRole('group', { name: 'Pages' }));
    const current = () =>
      pages()
        .getAllByRole('button')
        .filter((button) => button.hasAttribute('aria-current'))
        .map((button) => button.getAttribute('aria-label'));

    beforeAll(() => {
      // The product's own Credentials page asks for an entry too: it is replaced by a stand-in that does not, so that the group holds what these tests registered.
      registerHostPage(stand('credentials', 'Credentials', undefined, 'key-round'));
      registerHostPage(stand('railed-two', 'Railed two', 2));
      registerHostPage(stand('railed-one', 'Railed one', 1, 'key-round'));
    });

    it('draws the entries in the bottom group under the plugins, in order, named by the pages, and marks the page on screen', () => {
      mountSaved([{ id: 'a', contribution: 'railed-two' }]);

      expect(
        pages()
          .getAllByRole('button')
          .map((button) => button.getAttribute('aria-label')),
      ).toEqual(['Railed one', 'Railed two']);
      expect(current()).toEqual(['Railed two']);
      expect(railButtons().filter((button) => button.hasAttribute('aria-current'))).toEqual([]);
    });

    it("opens the page of the entry that is chosen as the palette's command does: in the tab on screen when it is a page of the host, and shown again where it is open, not in a second tab", async () => {
      mountSaved([{ id: 'a', contribution: 'plugins' }]);
      expect(current()).toEqual([]);
      const user = userEvent.setup();
      const choose = async (name: string) => {
        await act(async () => {
          await user.click(
            within(screen.getByRole('group', { name: 'Pages' })).getByRole('button', { name }),
          );
        });
      };

      const tabNames = () =>
        within(screen.getByRole('tablist', { name: 'Open tabs' }))
          .getAllByRole('tab')
          .map((tab) => tab.textContent);

      await choose('Railed one');
      expect(screen.getByText('the page railed-one')).toBeInTheDocument();
      expect(current()).toEqual(['Railed one']);
      expect(tabNames()).toEqual(['Railed one']);

      // A plugin's tab comes forward, and the entry brings the page's own tab back.
      await act(async () => {
        await user.click(
          railButtons().find((button) => button.getAttribute('aria-label') === 'Beta') ??
            document.body,
        );
      });
      expect(tabNames()).toEqual(['Railed one', 'Widgets']);
      expect(current()).toEqual([]);
      await choose('Railed one');
      expect(tabNames()).toEqual(['Railed one', 'Widgets']);
      expect(current()).toEqual(['Railed one']);
    });

    it("marks no page current while the tab on screen is a plugin's, and the plugin's entry is", async () => {
      mountSaved([{ id: 'a', contribution: 'railed-one' }]);
      await act(async () => {
        await userEvent
          .setup()
          .click(
            railButtons().find((button) => button.getAttribute('aria-label') === 'Beta') ??
              document.body,
          );
      });

      expect(current()).toEqual([]);
      expect(
        railButtons()
          .filter((button) => button.hasAttribute('aria-current'))
          .map((button) => button.getAttribute('aria-label')),
      ).toEqual(['Beta']);
    });

    it('has no group for a page the window does not offer', () => {
      registerHostPage({
        ...stand('railed-off', 'Railed off', 3),
        unavailable: () => 'Not in this version of Omniview.',
      });
      mountSaved([{ id: 'a', contribution: 'plugins' }]);

      expect(
        pages()
          .getAllByRole('button')
          .map((button) => button.getAttribute('aria-label')),
      ).toEqual(['Railed one', 'Railed two']);
    });
  });
});
