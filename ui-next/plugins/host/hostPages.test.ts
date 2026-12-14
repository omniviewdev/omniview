import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createElement, useEffect } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { createTabsStore, type Contributions, type Route, type TabsStore } from '../../shell';
import { acme } from '../testing';
import { createContributions, type PluginSource } from './contributions';
import { allHostPages, HOST_PLUGIN, hostPageOf, openHostPage, railBadgesOf, railPages, registerHostPage, type HostPageDefinition, type HostPageProps, type RailBadge, type RailBadgeSource } from './hostPages';
import { createHostPalette, type HostPalette } from './palette';
import type * as Host from './PluginHost';
import type { PluginEntry } from './pluginStore';
import { Published } from './published';
import { NO_ROUTE } from './route';

// The registry of the host's own pages and the three places that read it: the tab model's `describe` and `availability` (contributions.ts), and the palette's commands (palette.ts). The registry is module state with no way to
// remove a page, and a test file has its own module graph, so the first describe runs before any page is registered and every later one registers pages of its own ids. The pages are invented (alpha, beta, gamma).

const page = (id: string, title: string, icon: HostPageDefinition['icon'] = 'box'): HostPageDefinition => ({ id, title, icon, Page: () => null });

const route = (contribution: string, plugin: string = HOST_PLUGIN, params: Route['params'] = {}): Route => ({ plugin, contribution, params });

/** Two tabs, so that none of the three tab commands is left out for want of another tab. */
function openTwo(tabs: TabsStore): void {
  tabs.open({ route: route('widgets', 'acme') }, { how: 'new' });
  tabs.open({ route: route('gadgets', 'acme') }, { how: 'new' });
}

const ids = (): string[] => allHostPages().map((registered) => registered.id);

/** How often the stand-in pages of the frame tests were drawn from scratch. */
const mounts = { follows: 0, leaves: 0 };

/** A stand-in page that follows its route, counts how often it is drawn from scratch, and changes its own route when it is pressed. */
function Follows({ tabs, tabId }: HostPageProps) {
  useEffect(() => {
    mounts.follows += 1;
  }, []);
  return createElement('button', { type: 'button', onClick: () => {
    tabs.replace(tabId, { plugin: HOST_PLUGIN, contribution: 'follows', params: { n: '2' } });
  } }, 'change follows');
}

/** The same, for a page that does not follow its route. */
function Leaves({ tabs, tabId }: HostPageProps) {
  useEffect(() => {
    mounts.leaves += 1;
  }, []);
  return createElement('button', { type: 'button', onClick: () => {
    tabs.replace(tabId, { plugin: HOST_PLUGIN, contribution: 'leaves', params: { n: '2' } });
  } }, 'change leaves');
}

const ACME: PluginEntry = { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() };

/** The plugin source and the tab model the palette and the contributions are built over: one invented plugin that can open two tabs, so that the tab commands are all available. */
function world(entries: readonly PluginEntry[] = [ACME]) {
  const plugins: PluginSource = { getSnapshot: () => entries, subscribe: () => () => undefined };
  const contributions = createContributions({ plugins, frames: new Published() });
  let counter = 0;
  const tabs = createTabsStore({
    contributions,
    newId: () => {
      counter += 1;
      return `t${String(counter)}`;
    },
  });
  return { plugins, contributions, tabs };
}

/** The palette's command rows, as the palette store lists them with no query: the host's own commands. */
function commandsOf(palette: HostPalette): Array<{ readonly title: string; readonly context: string; readonly icon: string | undefined; readonly command: string | undefined }> {
  palette.store.open({ kind: 'commands' });
  const section = palette.store.getSnapshot().sections.find((candidate) => candidate.id === 'commands');
  return (section?.rows ?? []).map((row) => ({ title: row.title.text, context: row.context.text, icon: row.tile?.icon, command: row.action.type === 'run' ? row.action.command.id : undefined }));
}

function paletteOver(tabs: TabsStore, contributions: Contributions, plugins: PluginSource): HostPalette {
  return createHostPalette({ tabs, plugins, contributions, nodes: new Published(), panel: undefined, platform: 'mac', onCloseWindow: undefined });
}

describe('with no host page registered', () => {
  it('finds none, and the palette offers the tab commands it always did and no more', () => {
    const { plugins, contributions, tabs } = world();
    openTwo(tabs);

    expect(allHostPages()).toEqual([]);
    expect(hostPageOf(route('alpha'))).toBeUndefined();
    expect(commandsOf(paletteOver(tabs, contributions, plugins)).map((command) => command.title)).toEqual(['Close tab', 'Close other tabs', 'Close tabs to the left', 'Close all but pinned', 'Duplicate tab', 'Pin tab', 'Reload tab', 'Next tab', 'Previous tab']);
  });
});

describe('the registry', () => {
  it('finds a registered page by the route that names it, and lists it', () => {
    const alpha = page('alpha', 'Alpha');
    registerHostPage(alpha);

    expect(hostPageOf(route('alpha'))).toBe(alpha);
    expect(allHostPages()).toContain(alpha);
  });

  it('finds a page for a route of the host and for no route of a plugin, whatever contribution it names', () => {
    registerHostPage(page('alpha', 'Alpha'));

    expect(hostPageOf(route('alpha', 'acme'))).toBeUndefined();
    expect(hostPageOf(route('alpha', 'alpha'))).toBeUndefined();
  });

  it('finds no page for a host route nothing is registered for', () => {
    registerHostPage(page('alpha', 'Alpha'));

    expect(hostPageOf(route('nothing-is-registered-here'))).toBeUndefined();
  });

  it('keeps the two pages of two ids, in the order they were registered', () => {
    const beta = page('beta', 'Beta');
    const gamma = page('gamma', 'Gamma');
    registerHostPage(beta);
    registerHostPage(gamma);

    expect(hostPageOf(route('beta'))).toBe(beta);
    expect(hostPageOf(route('gamma'))).toBe(gamma);
    expect(ids().filter((id) => id === 'beta' || id === 'gamma')).toEqual(['beta', 'gamma']);
  });

  it('replaces the page of an id registered again, and lists one page for it: a test or a probe registers a fake over the real one', () => {
    const first = page('delta', 'Delta');
    const fake = page('delta', 'Delta, faked');
    registerHostPage(first);
    const before = ids().length;

    registerHostPage(fake);

    expect(hostPageOf(route('delta'))).toBe(fake);
    expect(allHostPages()).not.toContain(first);
    expect(ids().filter((id) => id === 'delta')).toEqual(['delta']);
    expect(ids()).toHaveLength(before);
  });
});

describe('what the tab model asks the host about a host route', () => {
  it('describes it as the page: its title and glyph, one singleton tab, no path, no scope and no plugin name', () => {
    registerHostPage(page('epsilon', 'Epsilon', 'layers'));
    const { contributions } = world();

    expect(contributions.describe(route('epsilon'))).toEqual({ title: 'Epsilon', icon: 'layers', singleton: true, path: [] });
  });

  it('is available, whether or not any plugin is installed', () => {
    registerHostPage(page('epsilon', 'Epsilon'));

    expect(world().contributions.availability?.(route('epsilon'))).toEqual({ state: 'available' });
    expect(world([{ id: 'acme', name: 'Acme plugin', phase: 'loading' }]).contributions.availability?.(route('epsilon'))).toEqual({ state: 'available' });
  });

  it('does not describe a host route no page is registered for as a page, and does not open it', () => {
    registerHostPage(page('epsilon', 'Epsilon'));
    const { contributions } = world();

    expect(contributions.describe(route('zeta'))).toBeUndefined();
    expect(contributions.availability?.(route('zeta'))).toEqual({ state: 'unavailable', reason: 'This plugin is not installed, or is turned off.' });
  });

  it('keeps ONE tab for the page however often it is opened: the second open shows the first', () => {
    registerHostPage(page('epsilon', 'Epsilon'));
    const { tabs } = world();

    const first = tabs.open({ route: route('epsilon') }, { how: 'new' });
    const second = tabs.open({ route: route('epsilon') }, { how: 'new' });

    expect(first.status).toBe('done');
    expect(second.status).toBe('done');
    const state = tabs.getSnapshot();
    expect(state.order).toHaveLength(1);
    expect(state.tabs[state.order[0] ?? '']?.face).toMatchObject({ title: 'Epsilon', icon: 'box' });
  });
});

describe('a host page that names its tab for a route', () => {
  it('is described as the page says for the route, and by its title for a route that says nothing more', () => {
    registerHostPage({ ...page('eta', 'Eta'), titleOf: (own) => (typeof own.params.name === 'string' ? `Eta · ${own.params.name}` : 'Eta') });
    const { contributions } = world();

    expect(contributions.describe(route('eta', HOST_PLUGIN, { name: 'checkout' }))).toMatchObject({ title: 'Eta · checkout', singleton: true, path: [] });
    expect(contributions.describe(route('eta'))).toMatchObject({ title: 'Eta' });
  });

  it('names the tab again when the route changes, and not before', () => {
    registerHostPage({ ...page('eta', 'Eta'), singleton: false, titleOf: (own) => (typeof own.params.name === 'string' ? `Eta · ${own.params.name}` : 'Eta') });
    const { tabs } = world();
    tabs.open({ route: route('eta') }, { how: 'new' });
    const id = tabs.getSnapshot().order[0] ?? '';

    expect(tabs.getSnapshot().tabs[id]?.face.title).toBe('Eta');
    tabs.replace(id, route('eta', HOST_PLUGIN, { name: 'checkout' }));
    expect(tabs.getSnapshot().tabs[id]?.face.title).toBe('Eta · checkout');
  });
});

describe('a host page the window does not offer', () => {
  let why: string | undefined;
  const theta: HostPageDefinition = { ...page('theta', 'Theta'), unavailable: () => why };

  it('is refused when a route names it, with the page’s own sentence, and opens when the page is offered', () => {
    registerHostPage(theta);
    const { contributions, tabs } = world();
    why = 'Theta is not in this version of Omniview.';

    expect(contributions.availability?.(route('theta'))).toEqual({ state: 'unavailable', reason: 'Theta is not in this version of Omniview.' });
    expect(tabs.open({ route: route('theta') }, { how: 'new' })).toMatchObject({ status: 'refused', message: 'Theta is not in this version of Omniview.' });
    expect(tabs.getSnapshot().order).toEqual([]);

    why = undefined;
    expect(contributions.availability?.(route('theta'))).toEqual({ state: 'available' });
    expect(tabs.open({ route: route('theta') }, { how: 'new' }).status).toBe('done');
  });

  it('is not brought back with a saved tab or an entry of a history, while the pages that are offered, and every plugin’s, are', () => {
    registerHostPage(theta);
    const { contributions } = world();
    why = 'Theta is not in this version of Omniview.';

    expect(contributions.restore?.(route('theta'))).toBe(false);
    const plugins = route('widgets', 'acme');
    expect(contributions.restore?.(plugins)).toBe(plugins);
    why = undefined;
    const kept = route('theta');
    expect(contributions.restore?.(kept)).toBe(kept);
  });

  it('is left out of the palette while it is not offered, and is in it when it is', () => {
    registerHostPage(theta);
    const { plugins, contributions, tabs } = world();
    openTwo(tabs);

    why = 'Theta is not in this version of Omniview.';
    expect(commandsOf(paletteOver(tabs, contributions, plugins)).map((command) => command.command)).not.toContain('host.theta');

    why = undefined;
    expect(commandsOf(paletteOver(tabs, contributions, plugins)).map((command) => command.command)).toContain('host.theta');
  });
});

describe('the palette\'s commands for the host\'s pages', () => {
  it('offers a command for each host page', () => {
    registerHostPage(page('alpha', 'Alpha', 'layers'));
    registerHostPage(page('beta', 'Beta', 'server'));
    const { plugins, contributions, tabs } = world();
    openTwo(tabs);

    const commands = commandsOf(paletteOver(tabs, contributions, plugins));

    const own = commands.filter((command) => command.command?.startsWith('host.') === true && !command.command.startsWith('host.tab.'));
    expect(own).toEqual(allHostPages()
      .map((registered) => ({ title: registered.title, context: 'Window', icon: registered.icon, command: `host.${registered.id}` })));
    expect(own.map((command) => command.command)).toEqual(expect.arrayContaining(['host.alpha', 'host.beta']));
    const titles = commands.map((command) => command.title);
    expect(titles[0]).toBe('Close tab');
    expect(titles.indexOf('Alpha')).toBeGreaterThan(titles.indexOf('Previous tab'));
    expect(titles.indexOf('Beta')).toBeGreaterThan(titles.indexOf('Previous tab'));
  });

  it('opens the page\'s singleton tab through the tab model, as a smart open from a command, and shows the same tab the next time', () => {
    registerHostPage(page('gamma', 'Gamma'));
    const { plugins, contributions, tabs } = world();
    const open = vi.spyOn(tabs, 'open');
    const palette = paletteOver(tabs, contributions, plugins);
    commandsOf(palette);
    const row = palette.store.getSnapshot().rows.find((candidate) => candidate.title.text === 'Gamma');

    expect(palette.store.activate(row?.id ?? '')).toMatchObject({ status: 'ran', outcome: 'done' });
    expect(open).toHaveBeenCalledWith({ route: { plugin: HOST_PLUGIN, contribution: 'gamma' } }, { how: 'smart', source: 'command' });
    expect(tabs.getSnapshot().order).toHaveLength(1);

    commandsOf(palette);
    const again = palette.store.getSnapshot().rows.find((candidate) => candidate.title.text === 'Gamma');
    expect(palette.store.activate(again?.id ?? '')).toMatchObject({ status: 'ran', outcome: 'done' });
    expect(tabs.getSnapshot().order).toHaveLength(1);
  });
});

describe('the window\'s frame for a host page', () => {
  // PluginHost registers the product's own page when it is imported, so it is imported here, after the tests above that need the registry empty; the page is then replaced by a stand-in with the same id, which draws a word.
  let PluginHost: typeof Host.PluginHost;
  const BETA: PluginEntry = { id: 'beta', name: 'Beta plugin', phase: 'ready', contribution: acme({ plugin: { name: 'Beta' }, rail: { icon: 'server', order: 2 } }) };
  const entries: readonly PluginEntry[] = [ACME, BETA];

  beforeAll(async () => {
    ({ PluginHost } = await import('./PluginHost'));
    registerHostPage({ id: 'plugins', title: 'Plugins', icon: 'blocks', Page: () => createElement('p', null, 'the page of the host') });
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  /** A window saved with one tab, the page of the host's own, on screen. */
  function saved() {
    const route = { plugin: HOST_PLUGIN, contribution: 'plugins', params: {} };
    const text = JSON.stringify({ version: SESSION_VERSION, tabs: { version: 1, active: 'host-tab', tabs: [{ id: 'host-tab', route, key: 'host:plugins', pinned: false, preview: false }] }, rail: null, panel: { version: 1 } });
    return openSession({ read: async () => text, write: async () => undefined, keep: async () => undefined }, text);
  }

  const mount = () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const plugins: PluginSource = { getSnapshot: () => entries, subscribe: () => () => undefined };
    render(createElement(PluginHost, { plugins, inventory: 'ready', link: NO_ROUTE, onRetry: vi.fn(), onRetryInventory: vi.fn(), session: saved() }));
  };

  const frame = (): HTMLElement => {
    const found = document.querySelector<HTMLElement>('[data-shell-part="frame"]');
    if (found === null) {
      throw new Error('the window draws no frame');
    }

    return found;
  };

  const railButtons = (): HTMLElement[] => within(screen.getByRole('group', { name: 'Plugins' })).getAllByRole('button');

  it('has the rail, no sidebar and no scope lane, draws the page as a pane, and marks no entry of the rail current', () => {
    mount();

    expect(screen.getByText('the page of the host')).toBeInTheDocument();
    expect(within(screen.getByRole('tablist', { name: 'Open tabs' })).getAllByRole('tab').map((tab) => tab.textContent)).toEqual(['Plugins']);
    expect(frame()).toHaveAttribute('data-rail');
    expect(frame()).not.toHaveAttribute('data-sidebar');
    expect(screen.queryByRole('navigation', { name: /navigation$/ })).toBeNull();
    expect(screen.queryByRole('group', { name: /scope$/ })).toBeNull();
    const layouts = [...document.querySelectorAll('[data-layout]')].map((element) => element.getAttribute('data-layout'));
    expect(layouts.length).toBeGreaterThan(0);
    expect(new Set(layouts)).toEqual(new Set(['pane']));
    expect(railButtons()).toHaveLength(2);
    expect(railButtons().filter((button) => button.hasAttribute('aria-current'))).toEqual([]);
  });

  it('opens the plugin\'s home in a tab when its rail entry is chosen, instead of changing a sidebar, and keeps the page\'s tab', async () => {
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
    expect(railButtons().filter((button) => button.hasAttribute('aria-current')).map((button) => button.getAttribute('aria-label'))).toEqual(['Beta']);
  });

  /** A window saved with these tabs of the host's own pages, the first on screen. */
  const mountSaved = (list: ReadonlyArray<{ readonly id: string; readonly contribution: string }>) => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const plugins: PluginSource = { getSnapshot: () => entries, subscribe: () => () => undefined };
    const tabs = list.map((tab) => ({ id: tab.id, route: { plugin: HOST_PLUGIN, contribution: tab.contribution, params: {} }, key: `host:${tab.contribution}`, pinned: false, preview: false }));
    const text = JSON.stringify({ version: SESSION_VERSION, tabs: { version: 1, active: list[0]?.id ?? null, tabs }, rail: null, panel: { version: 1 } });
    render(createElement(PluginHost, { plugins, inventory: 'ready', link: NO_ROUTE, onRetry: vi.fn(), onRetryInventory: vi.fn(), session: openSession({ read: async () => text, write: async () => undefined, keep: async () => undefined }, text) }));
  };

  it('does not bring back a saved tab of a page the window does not offer, and keeps the others', () => {
    registerHostPage({ ...page('iota', 'Iota'), unavailable: () => 'Iota is not in this version of Omniview.', Page: () => createElement('p', null, 'the page iota') });
    mountSaved([{ id: 'a', contribution: 'plugins' }, { id: 'b', contribution: 'iota' }]);

    expect(within(screen.getByRole('tablist', { name: 'Open tabs' })).getAllByRole('tab').map((tab) => tab.textContent)).toEqual(['Plugins']);
    expect(screen.queryByText('the page iota')).toBeNull();
  });

  it('keeps a page that follows its route when only the parameters change', async () => {
    registerHostPage({ ...page('follows', 'Follows'), singleton: false, followsRoute: true, Page: Follows });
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
    const stand = (id: string, title: string, order: number | undefined, icon: HostPageDefinition['icon'] = 'layers'): HostPageDefinition => ({ id, title, icon, ...(order === undefined ? {} : { rail: { order } }), Page: () => createElement('p', null, `the page ${id}`) });
    const pages = () => within(screen.getByRole('group', { name: 'Pages' }));
    const current = () => pages().getAllByRole('button').filter((button) => button.hasAttribute('aria-current')).map((button) => button.getAttribute('aria-label'));

    beforeAll(() => {
      // The product's own Credentials page asks for an entry too: it is replaced by a stand-in that does not, so that the group holds what these tests registered.
      registerHostPage(stand('credentials', 'Credentials', undefined, 'key-round'));
      registerHostPage(stand('railed-two', 'Railed two', 2));
      registerHostPage(stand('railed-one', 'Railed one', 1, 'key-round'));
    });

    it('draws the entries in the bottom group under the plugins, in order, named by the pages, and marks the page on screen', () => {
      mountSaved([{ id: 'a', contribution: 'railed-two' }]);

      expect(pages().getAllByRole('button').map((button) => button.getAttribute('aria-label'))).toEqual(['Railed one', 'Railed two']);
      expect(current()).toEqual(['Railed two']);
      expect(railButtons().filter((button) => button.hasAttribute('aria-current'))).toEqual([]);
    });

    it('opens the page of the entry that is chosen as the palette\'s command does: in the tab on screen when it is a page of the host, and shown again where it is open, not in a second tab', async () => {
      mountSaved([{ id: 'a', contribution: 'plugins' }]);
      expect(current()).toEqual([]);
      const user = userEvent.setup();
      const choose = async (name: string) => {
        await act(async () => {
          await user.click(within(screen.getByRole('group', { name: 'Pages' })).getByRole('button', { name }));
        });
      };

      const tabNames = () => within(screen.getByRole('tablist', { name: 'Open tabs' })).getAllByRole('tab').map((tab) => tab.textContent);

      await choose('Railed one');
      expect(screen.getByText('the page railed-one')).toBeInTheDocument();
      expect(current()).toEqual(['Railed one']);
      expect(tabNames()).toEqual(['Railed one']);

      // A plugin's tab comes forward, and the entry brings the page's own tab back.
      await act(async () => {
        await user.click(railButtons().find((button) => button.getAttribute('aria-label') === 'Beta') ?? document.body);
      });
      expect(tabNames()).toEqual(['Railed one', 'Widgets']);
      expect(current()).toEqual([]);
      await choose('Railed one');
      expect(tabNames()).toEqual(['Railed one', 'Widgets']);
      expect(current()).toEqual(['Railed one']);
    });

    it('marks no page current while the tab on screen is a plugin\'s, and the plugin\'s entry is', async () => {
      mountSaved([{ id: 'a', contribution: 'railed-one' }]);
      await act(async () => {
        await userEvent.setup().click(railButtons().find((button) => button.getAttribute('aria-label') === 'Beta') ?? document.body);
      });

      expect(current()).toEqual([]);
      expect(railButtons().filter((button) => button.hasAttribute('aria-current')).map((button) => button.getAttribute('aria-label'))).toEqual(['Beta']);
    });

    it('has no group for a page the window does not offer', () => {
      registerHostPage({ ...stand('railed-off', 'Railed off', 3), unavailable: () => 'Not in this version of Omniview.' });
      mountSaved([{ id: 'a', contribution: 'plugins' }]);

      expect(pages().getAllByRole('button').map((button) => button.getAttribute('aria-label'))).toEqual(['Railed one', 'Railed two']);
    });
  });
});

describe('the host pages that ask for an entry in the rail', () => {
  const railed = (id: string, order: number, extra: Partial<HostPageDefinition> = {}): HostPageDefinition => ({ ...page(id, id.toUpperCase()), rail: { order }, ...extra });
  const mine = (): string[] => railPages().map((registered) => registered.id).filter((id) => id.startsWith('rail-'));

  it('lists only the pages that asked for one, lowest order first, and tells pages of the same order apart by their id', () => {
    registerHostPage(railed('rail-c', 2));
    registerHostPage(railed('rail-b', 1));
    registerHostPage(railed('rail-a', 1));
    registerHostPage(page('rail-none', 'Rail none'));

    expect(mine()).toEqual(['rail-a', 'rail-b', 'rail-c']);
  });

  it('leaves out a page the window does not offer, and takes it back when it is offered', () => {
    let why: string | undefined = 'Not in this version of Omniview.';
    registerHostPage(railed('rail-d', 5, { unavailable: () => why }));
    expect(mine()).not.toContain('rail-d');

    why = undefined;
    expect(mine()).toContain('rail-d');
  });

  it('opens a singleton page in the one tab and shows that tab again, and opens another tab each time for a page that is not a singleton', () => {
    registerHostPage(railed('rail-single', 1));
    registerHostPage(railed('rail-many', 1, { singleton: false }));
    const { tabs } = world();
    const single = hostPageOf(route('rail-single'));
    const many = hostPageOf(route('rail-many'));

    expect(openHostPage(tabs, single!, 'rail').status).toBe('done');
    expect(openHostPage(tabs, single!, 'rail').status).toBe('done');
    expect(tabs.getSnapshot().order).toHaveLength(1);
    openHostPage(tabs, many!, 'rail');
    openHostPage(tabs, many!, 'rail');
    expect(tabs.getSnapshot().order).toHaveLength(3);
  });

  it('tells a page that asks which tab shows it, each time an entry opens it and the open is done, the tab that is shown again included, and tells it nothing when the open is refused', () => {
    const told: string[] = [];
    registerHostPage(
      railed('rail-told', 1, {
        opened: (_tabs, tab) => {
          told.push(tab);
        },
      }),
    );
    registerHostPage(
      railed('rail-told-off', 1, {
        unavailable: () => 'Not in this version of Omniview.',
        opened: (_tabs, tab) => {
          told.push(`refused ${tab}`);
        },
      }),
    );
    const { tabs } = world();
    const page = hostPageOf(route('rail-told'));
    const first = openHostPage(tabs, page!, 'rail');
    const second = openHostPage(tabs, page!, 'rail');

    expect(first.status === 'done' && second.status === 'done' ? [first.id, second.id] : []).toEqual([told[0], told[1]]);
    expect(told).toHaveLength(2);
    expect(told[0]).toBe(told[1]);
    expect(openHostPage(tabs, hostPageOf(route('rail-told-off'))!, 'rail').status).toBe('refused');
    expect(told).toHaveLength(2);
  });
});

describe('the badges of the rail\'s entries of the host pages', () => {
  /** A source a test drives: what it says now, and who listens to it. */
  function source(first: RailBadge | undefined) {
    let said = first;
    const listeners = new Set<() => void>();
    const made: RailBadgeSource = {
      subscribe: (listener) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      getSnapshot: () => said,
    };
    return { made, listening: () => listeners.size, say: (next: RailBadge | undefined) => {
      said = next;
      for (const listener of [...listeners]) {
        listener();
      }
    } };
  }

  it('reads the source each page that asks for a badge makes for the window, once, with the window\'s own services, and none from a page that does not ask', () => {
    const { made } = source({ count: 2, label: '2 need your action' });
    const asked: unknown[] = [];
    registerHostPage({ ...page('badge-asks', 'Asks'), rail: { order: 10, badge: (window) => {
      asked.push(window);
      return made;
    } } });
    registerHostPage({ ...page('badge-silent', 'Silent'), rail: { order: 11 } });
    const window = { connections: undefined, notices: { notify: vi.fn() } };

    const badges = railBadgesOf(window);

    expect(asked).toEqual([window]);
    expect([...badges.getSnapshot()]).toEqual([['badge-asks', { count: 2, label: '2 need your action' }]]);
  });

  it('listens to a source for as long as it is listened to, and says the same map until a badge changes, so that a store of it does not draw again for nothing', () => {
    const driven = source(undefined);
    registerHostPage({ ...page('badge-driven', 'Driven'), rail: { order: 12, badge: () => driven.made } });
    const badges = railBadgesOf({});
    const told = vi.fn();

    const stop = badges.subscribe(told);
    expect(driven.listening()).toBe(1);
    const empty = badges.getSnapshot();
    expect(badges.getSnapshot()).toBe(empty);

    const one: RailBadge = { count: 1, label: '1 needs your action' };
    driven.say(one);
    expect(told).toHaveBeenCalledTimes(1);
    const lit = badges.getSnapshot();
    expect(lit.get('badge-driven')).toBe(one);
    expect(badges.getSnapshot()).toBe(lit);

    driven.say(undefined);
    expect(badges.getSnapshot().has('badge-driven')).toBe(false);
    stop();
    expect(driven.listening()).toBe(0);
  });
});
