import { describe, expect, it, vi } from 'vitest';
import { createTabsStore, type Contributions, type Route, type TabsStore } from '../../shell';
import { acme } from '../testing';
import { createContributions } from './context/contributions';
import { type PluginSource } from '../loader/pluginSource';
import {
  allHostPages,
  hostPageOf,
  openHostPage,
  railBadgesOf,
  railPages,
  registerHostPage,
  type HostPageDefinition,
} from '../../shell/hostPages';
import { HOST_PLUGIN, type RailBadge, type RailBadgeSource } from '../../shell/hostPages';
import { createHostPalette, type HostPalette, type HostPaletteDeps } from './palette/palette';
import type { PluginEntry } from '../loader/pluginStore';
import { Published } from './context/published';

// The registry of the host's own pages and the three places that read it: the tab model's `describe` and `availability` (contributions.ts), and the palette's commands (palette.ts). The registry is module state with no way to
// remove a page, and a test file has its own module graph, so the first describe runs before any page is registered and every later one registers pages of its own ids. The pages are invented (alpha, beta, gamma).

const page = (
  id: string,
  title: string,
  icon: HostPageDefinition['icon'] = 'box',
): HostPageDefinition => ({ id, title, icon, Page: () => null });

const route = (
  contribution: string,
  plugin: string = HOST_PLUGIN,
  params: Route['params'] = {},
): Route => ({ plugin, contribution, params });

/** Two tabs, so that none of the three tab commands is left out for want of another tab. */
function openTwo(tabs: TabsStore): void {
  tabs.open({ route: route('widgets', 'acme') }, { how: 'new' });
  tabs.open({ route: route('gadgets', 'acme') }, { how: 'new' });
}

const ids = (): string[] => allHostPages().map((registered) => registered.id);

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
function commandsOf(
  palette: HostPalette,
): Array<{
  readonly title: string;
  readonly context: string;
  readonly icon: string | undefined;
  readonly command: string | undefined;
}> {
  palette.store.open({ kind: 'commands' });
  const section = palette.store
    .getSnapshot()
    .sections.find((candidate) => candidate.id === 'commands');
  return (section?.rows ?? []).map((row) => ({
    title: row.title.text,
    context: row.context.text,
    icon: row.tile?.icon,
    command: row.action.type === 'run' ? row.action.command.id : undefined,
  }));
}

function paletteOver(
  tabs: TabsStore,
  contributions: Contributions,
  plugins: PluginSource,
  sourceNeeds?: HostPaletteDeps['sourceNeeds'],
): HostPalette {
  return createHostPalette({
    tabs,
    plugins,
    contributions,
    nodes: new Published(),
    panel: undefined,
    platform: 'mac',
    onCloseWindow: undefined,
    sourceNeeds,
  });
}

describe('with no host page registered', () => {
  it('finds none, and the palette offers the tab commands it always did and no more', () => {
    const { plugins, contributions, tabs } = world();
    openTwo(tabs);

    expect(allHostPages()).toEqual([]);
    expect(hostPageOf(route('alpha'))).toBeUndefined();
    expect(
      commandsOf(paletteOver(tabs, contributions, plugins)).map((command) => command.title),
    ).toEqual([
      'Close tab',
      'Close other tabs',
      'Close tabs to the left',
      'Close all but pinned',
      'Close all in Acme',
      'Duplicate tab',
      'Pin tab',
      'Reload tab',
      'Next tab',
      'Previous tab',
    ]);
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

    expect(contributions.describe(route('epsilon'))).toEqual({
      title: 'Epsilon',
      icon: 'layers',
      singleton: true,
      path: [],
    });
  });

  it('is available, whether or not any plugin is installed', () => {
    registerHostPage(page('epsilon', 'Epsilon'));

    expect(world().contributions.availability?.(route('epsilon'))).toEqual({ state: 'available' });
    expect(
      world([{ id: 'acme', name: 'Acme plugin', phase: 'loading' }]).contributions.availability?.(
        route('epsilon'),
      ),
    ).toEqual({ state: 'available' });
  });

  it('does not describe a host route no page is registered for as a page, and does not open it', () => {
    registerHostPage(page('epsilon', 'Epsilon'));
    const { contributions } = world();

    expect(contributions.describe(route('zeta'))).toBeUndefined();
    expect(contributions.availability?.(route('zeta'))).toEqual({
      state: 'unavailable',
      reason: 'This plugin is not installed, or is turned off.',
    });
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
    registerHostPage({
      ...page('eta', 'Eta'),
      titleOf: (own) => (typeof own.params.name === 'string' ? `Eta · ${own.params.name}` : 'Eta'),
    });
    const { contributions } = world();

    expect(contributions.describe(route('eta', HOST_PLUGIN, { name: 'checkout' }))).toMatchObject({
      title: 'Eta · checkout',
      singleton: true,
      path: [],
    });
    expect(contributions.describe(route('eta'))).toMatchObject({ title: 'Eta' });
  });

  it('names the tab again when the route changes, and not before', () => {
    registerHostPage({
      ...page('eta', 'Eta'),
      singleton: false,
      titleOf: (own) => (typeof own.params.name === 'string' ? `Eta · ${own.params.name}` : 'Eta'),
    });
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

    expect(contributions.availability?.(route('theta'))).toEqual({
      state: 'unavailable',
      reason: 'Theta is not in this version of Omniview.',
    });
    expect(tabs.open({ route: route('theta') }, { how: 'new' })).toMatchObject({
      status: 'refused',
      message: 'Theta is not in this version of Omniview.',
    });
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
    expect(
      commandsOf(paletteOver(tabs, contributions, plugins)).map((command) => command.command),
    ).not.toContain('host.theta');

    why = undefined;
    expect(
      commandsOf(paletteOver(tabs, contributions, plugins)).map((command) => command.command),
    ).toContain('host.theta');
  });
});

describe("the palette's commands for the host's pages", () => {
  it('offers a command for each host page', () => {
    registerHostPage(page('alpha', 'Alpha', 'layers'));
    registerHostPage(page('beta', 'Beta', 'server'));
    const { plugins, contributions, tabs } = world();
    openTwo(tabs);

    const commands = commandsOf(paletteOver(tabs, contributions, plugins));

    const own = commands.filter(
      (command) =>
        command.command?.startsWith('host.') === true && !command.command.startsWith('host.tab.'),
    );
    expect(own).toEqual(
      allHostPages().map((registered) => ({
        title: registered.title,
        context: 'Window',
        icon: registered.icon,
        command: `host.${registered.id}`,
      })),
    );
    expect(own.map((command) => command.command)).toEqual(
      expect.arrayContaining(['host.alpha', 'host.beta']),
    );
    const titles = commands.map((command) => command.title);
    expect(titles[0]).toBe('Close tab');
    expect(titles.indexOf('Alpha')).toBeGreaterThan(titles.indexOf('Previous tab'));
    expect(titles.indexOf('Beta')).toBeGreaterThan(titles.indexOf('Previous tab'));
  });

  it("opens the page's singleton tab through the tab model, as a smart open from a command, and shows the same tab the next time", () => {
    registerHostPage(page('gamma', 'Gamma'));
    const { plugins, contributions, tabs } = world();
    const open = vi.spyOn(tabs, 'open');
    const palette = paletteOver(tabs, contributions, plugins);
    commandsOf(palette);
    const row = palette.store
      .getSnapshot()
      .rows.find((candidate) => candidate.title.text === 'Gamma');

    expect(palette.store.activate(row?.id ?? '')).toMatchObject({ status: 'ran', outcome: 'done' });
    expect(open).toHaveBeenCalledWith(
      { route: { plugin: HOST_PLUGIN, contribution: 'gamma' } },
      { how: 'smart', source: 'command' },
    );
    expect(tabs.getSnapshot().order).toHaveLength(1);

    commandsOf(palette);
    const again = palette.store
      .getSnapshot()
      .rows.find((candidate) => candidate.title.text === 'Gamma');
    expect(palette.store.activate(again?.id ?? '')).toMatchObject({
      status: 'ran',
      outcome: 'done',
    });
    expect(tabs.getSnapshot().order).toHaveLength(1);
  });
});

describe('the host pages that ask for an entry in the rail', () => {
  const railed = (
    id: string,
    order: number,
    extra: Partial<HostPageDefinition> = {},
  ): HostPageDefinition => ({ ...page(id, id.toUpperCase()), rail: { order }, ...extra });
  const mine = (): string[] =>
    railPages()
      .map((registered) => registered.id)
      .filter((id) => id.startsWith('rail-'));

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

  it('shows the tab that already holds a page that asks to be reused, wherever it is in the strip, and opens one when none does', () => {
    registerHostPage(railed('rail-reuse', 3, { singleton: false, reuse: true }));
    const { tabs } = world();
    const reused = hostPageOf(route('rail-reuse'))!;

    const first = openHostPage(tabs, reused, 'toolbar');
    tabs.open({ route: route('widgets', 'acme') }, { how: 'new' });
    expect(tabs.getSnapshot().order).toHaveLength(2);
    expect(tabs.getSnapshot().active).not.toBe(first.status === 'done' ? first.id : undefined);

    const again = openHostPage(tabs, reused, 'toolbar');
    expect(again.status === 'done' && first.status === 'done' ? again.id : undefined).toBe(
      first.status === 'done' ? first.id : 'missing',
    );
    expect(tabs.getSnapshot().active).toBe(first.status === 'done' ? first.id : undefined);
    expect(tabs.getSnapshot().order).toHaveLength(2);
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

    expect(
      first.status === 'done' && second.status === 'done' ? [first.id, second.id] : [],
    ).toEqual([told[0], told[1]]);
    expect(told).toHaveLength(2);
    expect(told[0]).toBe(told[1]);
    expect(openHostPage(tabs, hostPageOf(route('rail-told-off'))!, 'rail').status).toBe('refused');
    expect(told).toHaveLength(2);
  });
});

describe("the badges of the rail's entries of the host pages", () => {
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
    return {
      made,
      listening: () => listeners.size,
      say: (next: RailBadge | undefined) => {
        said = next;
        for (const listener of [...listeners]) {
          listener();
        }
      },
    };
  }

  it("reads the source each page that asks for a badge makes for the window, once, with the window's own services, and none from a page that does not ask", () => {
    const { made } = source({ count: 2, label: '2 need your action' });
    const asked: unknown[] = [];
    registerHostPage({
      ...page('badge-asks', 'Asks'),
      rail: {
        order: 10,
        badge: (window) => {
          asked.push(window);
          return made;
        },
      },
    });
    registerHostPage({ ...page('badge-silent', 'Silent'), rail: { order: 11 } });
    const window = { connections: undefined, notices: { notify: vi.fn() } };

    const badges = railBadgesOf(window);

    expect(asked).toEqual([window]);
    expect([...badges.getSnapshot()]).toEqual([
      ['badge-asks', { count: 2, label: '2 need your action' }],
    ]);
  });

  it('listens to a source for as long as it is listened to, and says the same map until a badge changes, so that a store of it does not draw again for nothing', () => {
    const driven = source(undefined);
    registerHostPage({
      ...page('badge-driven', 'Driven'),
      rail: { order: 12, badge: () => driven.made },
    });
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

describe('the commands the top row draws a button for', () => {
  it("names Home and Plugins as the registry has them, and runs a command as the palette's row does: Home is shown where it is open", () => {
    registerHostPage({ ...page('home', 'Home', 'house'), singleton: false, reuse: true });
    registerHostPage(page('plugins', 'Plugins', 'puzzle'));
    const { plugins, contributions, tabs } = world();
    const palette = paletteOver(tabs, contributions, plugins);

    expect(palette.windowCommands?.items).toEqual([
      { id: 'host.home', title: 'Home', icon: 'house' },
      { id: 'host.plugins', title: 'Plugins', icon: 'puzzle' },
    ]);
    palette.windowCommands?.run('host.home');
    palette.windowCommands?.run('host.plugins');
    palette.windowCommands?.run('host.home');
    palette.windowCommands?.run('host.plugins');
    expect(
      tabs.getSnapshot().order.map((id) => {
        const shown = tabs.getSnapshot().tabs[id]?.location.route;
        return shown?.kind === undefined ? shown?.contribution : undefined;
      }),
    ).toEqual(['home', 'plugins']);
  });

  it('has Data sources after Plugins, with what says that a source needs the person', () => {
    const needs = () => () => undefined;
    registerHostPage({ ...page('home', 'Home', 'house'), singleton: false, reuse: true });
    registerHostPage(page('plugins', 'Plugins', 'puzzle'));
    registerHostPage(page('data-sources', 'Data sources', 'cable'));
    const { plugins, contributions, tabs } = world();

    expect(paletteOver(tabs, contributions, plugins, needs).windowCommands?.items).toEqual([
      { id: 'host.home', title: 'Home', icon: 'house' },
      { id: 'host.plugins', title: 'Plugins', icon: 'puzzle' },
      { id: 'host.data-sources', title: 'Data sources', icon: 'cable', needs },
    ]);
  });

  it('opens the page of a button in a tab of its own: Plugins does not replace the Home tab the person just opened, and Home is shown again from Plugins', () => {
    registerHostPage({ ...page('home', 'Home', 'house'), singleton: false, reuse: true });
    registerHostPage(page('plugins', 'Plugins', 'puzzle'));
    const { plugins, contributions, tabs } = world();
    const palette = paletteOver(tabs, contributions, plugins);

    palette.windowCommands?.run('host.home');
    const home = tabs.getSnapshot().active;
    palette.windowCommands?.run('host.plugins');

    const state = tabs.getSnapshot();
    expect(state.order).toHaveLength(2);
    expect(state.order[0]).toBe(home);
    expect(state.tabs[state.order[0]]?.location.route).toMatchObject({ contribution: 'home' });
    expect(state.active).not.toBe(home);

    palette.windowCommands?.run('host.home');
    expect(tabs.getSnapshot().active).toBe(home);
    expect(tabs.getSnapshot().order).toHaveLength(2);
  });

  it("opens Home and Plugins from a palette row as their buttons do: neither replaces the other's tab", () => {
    registerHostPage({ ...page('home', 'Home', 'house'), singleton: false, reuse: true });
    registerHostPage(page('plugins', 'Plugins', 'puzzle'));
    const { plugins, contributions, tabs } = world();
    const palette = paletteOver(tabs, contributions, plugins);
    const choose = (command: string) => {
      commandsOf(palette);
      const row = palette.store
        .getSnapshot()
        .rows.find(
          (candidate) => candidate.action.type === 'run' && candidate.action.command.id === command,
        );
      expect(palette.store.activate(row?.id ?? '')).toMatchObject({
        status: 'ran',
        outcome: 'done',
      });
    };

    choose('host.home');
    const home = tabs.getSnapshot().active;
    choose('host.plugins');

    expect(tabs.getSnapshot().order).toHaveLength(2);
    expect(tabs.getSnapshot().order[0]).toBe(home);
    expect(tabs.getSnapshot().tabs[home ?? '']?.location.route).toMatchObject({
      contribution: 'home',
    });

    choose('host.home');
    expect(tabs.getSnapshot().active).toBe(home);
    expect(tabs.getSnapshot().order).toHaveLength(2);
  });

  it('lists Search this page in the palette, and not among the commands Keyboard settings can bind: its key is fixed', () => {
    document.body.innerHTML =
      '<div data-shell-region="island"><div data-page-empty><input data-ov-search></div></div>';
    const { plugins, contributions, tabs } = world();
    const palette = paletteOver(tabs, contributions, plugins);

    expect(commandsOf(palette).map((command) => command.command)).toContain('host.page.search');
    expect(palette.commands().map((command) => command.id)).not.toContain('host.page.search');
    document.body.innerHTML = '';
  });
});
