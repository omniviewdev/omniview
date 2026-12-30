import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { TabsState, TabsStore } from '../../shell/core/tabs';
import {
  openSession,
  SESSION_VERSION,
  type AttachOptions,
  type LoadedSession,
} from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import type {
  ContextV1,
  ContributionV1,
  CustomPageContextV1,
  CustomPageV1,
  DetailPageV1,
  DetailSource,
  OverviewPageV1,
  ShellScopeFace,
  SidebarContextV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { acme, widgetPage } from '../testing';
import type { ConnectionsApi, StateRecord } from './connections/api';
import { unusedVerbs } from './home/homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE, type PageLink } from './pages/route';
import { createScopeValues, loadScopes, type ScopeValuesWatcher } from './scopes';
import { deferred, zones, type Deferred } from './scopes/testing';
import type { WindowScopes } from './window/windowScopes';

// The scope a person chooses in a connection (SC1), through the real window and an invented plugin (Acme, widgets) that declares one dimension, zones: the host keeps the choice for the connection in the window, tells it to every page and the sidebar of that plugin in
// that connection (`ContextV1.scope`), draws the face the plugin placed for the dimension as a control, and keeps what was chosen through the storage it was given. The stores are the real ones over a place in memory and a reader the test answers; what the plugin's
// backend lists is the test's. The picker itself is the shell's (`ScopePicker.test.tsx`), and the values and the choice are the stores' (`scopes/`).

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

// jsdom hides a `[popover]` that no rule shows (its Popover API is the setup's stand-in, which marks an element and shows nothing), and a hidden element is inaccessible to the queries: this is the rule that shows it.
let shown: HTMLStyleElement | undefined;

beforeEach(() => {
  shown = document.createElement('style');
  shown.textContent = '[popover] { display: block !important; }';
  document.head.append(shown);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  shown?.remove();
  window.location.hash = '';
});

/** What the pages and the sidebar were told, in the order they were called: the call of a hook is a render of the page or the sidebar it belongs to. */
type Told = {
  readonly where: 'page' | 'sidebar';
  readonly context: ContextV1;
  readonly instance: Record<string, unknown>;
};

/** What a page says of the scope it was told: its one row is made from it, so what the host tells a page is what a person reads. */
function said(scope: ContextV1['scope']): string {
  const zone = scope?.find((each) => each.dimension === 'zone');
  if (zone === undefined) {
    return 'told no scope';
  }

  return zone.match === 'any' ? 'every zone' : `zones ${zone.values.join(' and ')}`;
}

/** The lane a plugin publishes: the connection it is read in, and the face of the dimension, with the plugin's own text (which a host that has no control for it draws). */
const laneOf = (context: ContextV1): readonly ShellScopeFace[] => [
  context.route.connection === undefined
    ? { label: 'Scope', icon: 'server', text: 'none' }
    : { label: 'Connection', icon: 'server', text: context.route.connection, role: 'connection' },
  {
    label: 'Zones',
    icon: 'layers',
    text: 'plugin says all',
    dimension: 'zone',
    cue: 'Does not filter Gadgets',
  },
];

const detailSource = (text: string): DetailSource => ({
  refreshing: false,
  refresh: async () => undefined,
  state: { kind: 'ready' },
  view: {
    state: { role: 'running', label: 'Running' },
    facts: [{ text }],
    commands: {},
    counts: {},
    tabs: { overview: { kind: 'overview', sections: [] } },
  },
});

/** A plugin that declares the dimension `zone`, whose pages of every kind say what they were told and record it in `told`. */
function plugin(id: string, told: Told[], patch: Partial<ContributionV1> = {}): PluginEntry {
  const record = (
    where: Told['where'],
    context: ContextV1,
    instance: Record<string, unknown>,
  ): void => {
    told.push({ where, context, instance });
  };

  /** One instance of a page is drawn once: what it keeps in state is the instance's, and another instance is the page drawn again from scratch. */
  const useInstance = (): Record<string, unknown> => {
    const [instance] = useState(() => ({}));
    return instance;
  };

  const listed = (title: string) =>
    widgetPage(title, (context) => {
      record('page', context, useInstance());
      return {
        frame: { tab: { title, icon: 'box' }, path: ['Acme', title], scope: laneOf(context) },
        source: {
          state: { kind: 'ready' },
          rows: [{ key: 'scope', name: said(context.scope) }],
          complete: true,
          refreshing: false,
          refresh: async () => undefined,
        },
      };
    });
  const detail: DetailPageV1 = {
    kind: 'detail',
    resourceType: 'type:acme/sprockets',
    definition: {
      kind: 'Sprocket',
      tile: { icon: 'box' },
      identity: { name: 'name' },
      list: { page: 'widgets', label: 'Widgets' },
      tabs: [{ id: 'overview', label: 'Overview' }],
    },
    usePage: (context) => {
      record('page', context, useInstance());
      return { scope: laneOf(context), source: detailSource(said(context.scope)) };
    },
  };
  const overview: OverviewPageV1 = {
    kind: 'overview',
    definition: {
      title: 'Overview',
      tile: { icon: 'server' },
      tabs: [{ id: 'overview', label: 'Overview' }],
    },
    usePage: (context) => {
      record('page', context, useInstance());
      return { scope: laneOf(context), source: detailSource(said(context.scope)) };
    },
  };
  const custom = (where: 'connection' | 'plugin'): CustomPageV1 => ({
    kind: 'custom',
    scope: where,
    title: 'Notes',
    icon: 'box',
    Body: ({ context }) => {
      record('page', context, useInstance());
      return <p>{`Notes: ${said(context.scope)}`}</p>;
    },
  });
  const base = acme();
  return {
    id,
    name: `${id} plugin`,
    phase: 'ready',
    contribution: acme({
      scopes: [zones],
      pages: {
        widgets: listed('Widgets'),
        gadgets: listed('Gadgets'),
        sprocket: detail,
        overview,
        notes: custom('connection'),
        ledger: { ...custom('connection'), title: 'Ledger', dimensions: ['zone'] },
        lobby: custom('plugin'),
      },
      sidebar: {
        ...base.sidebar,
        useNodes: (context: SidebarContextV1) => {
          record('sidebar', context, {});
          return undefined;
        },
      },
      ...patch,
    }),
  };
}

type Read = {
  readonly plugin: string;
  readonly connection: string;
  readonly dimension: string;
  readonly signal: AbortSignal;
  readonly answer: Deferred<readonly string[]>;
};

/** What a window is given to know the scope: the choices over a place in memory, and values read by a backend the test answers (`reads`, each waiting for its answer). */
async function stores(saved?: string, watch?: ScopeValuesWatcher) {
  const memory = memoryStorage(saved);
  const loaded = await loadScopes(
    { read: memory.storage.read, write: memory.storage.write },
    { log: vi.fn() },
  );
  const reads: Read[] = [];
  const values = createScopeValues(async (name, connection, dimension, signal) => {
    const answer = deferred<readonly string[]>();
    reads.push({ plugin: name, connection, dimension, signal, answer });
    return answer.promise;
  }, watch);
  const scopes: WindowScopes = { saved: loaded, values };
  return { memory, reads, scopes, selection: loaded.store };
}

type Place = { readonly plugin: string; readonly page: string; readonly connection?: string };

/** A window as a previous run left it: one tab for each place, the first on screen. */
function sessionOf(places: readonly Place[]): LoadedSession {
  const tabs = places.map((place, index) => ({
    id: `t${String(index + 1)}`,
    route: {
      plugin: place.plugin,
      contribution: place.page,
      params: place.connection === undefined ? {} : { connection: place.connection },
    },
    key: `${place.plugin}:${place.page}:${place.connection ?? ''}`,
    pinned: false,
  }));
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: { version: 2, active: tabs[0]?.id, tabs },
    rail: null,
    panel: { version: 1 },
  });
  return openSession(
    { read: async () => text, write: async () => undefined, keep: async () => undefined },
    text,
  );
}

/** A session that hands the test the window's tab model as the window gives it to the session that saves it: the tabs as they are now. */
function watched(session: LoadedSession) {
  const held: { options?: AttachOptions } = {};
  const through: LoadedSession = {
    saved: session.saved,
    restore: session.restore,
    attach: (options) => {
      held.options = options;
      return session.attach(options);
    },
  };
  return {
    session: through,
    state: (): TabsState => {
      if (held.options === undefined) {
        throw new Error('the window gave its tabs to no session');
      }

      return (held.options.tabs as TabsStore).getSnapshot();
    },
  };
}

const link = (
  plugin: string,
  page: string,
  connection?: string,
  params: Record<string, string> = {},
): PageLink => ({ plugin, page, connection, params });

/** The host's list of shells, which is not what these tests are about: none, and no question to a host that is not there (the window asks it for the terminal's menu, and would print that it cannot). */
const NONE: readonly never[] = [];
const NO_SHELLS = { subscribe: () => () => undefined, getSnapshot: () => NONE };

function mount(initial: readonly PluginEntry[], over: Partial<PluginHostProps> = {}) {
  const plugins = { getSnapshot: () => initial, subscribe: () => () => undefined };
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: NO_SHELLS },
    ...over,
  };
  const view = render(<PluginHost {...props} />);
  return {
    ...view,
    user: userEvent.setup(),
    again: (next: Partial<PluginHostProps>) => {
      view.rerender(<PluginHost {...props} {...next} />);
    },
  };
}

const lane = () => within(screen.getByRole('group', { name: 'Acme scope' }));
/** The control the lane draws for the dimension: the button that says what is chosen. */
const control = (text?: string) =>
  screen.getByRole('button', { name: text === undefined ? /^Zones:/ : `Zones: ${text}` });
const noControl = () => screen.queryByRole('button', { name: /^Zones:/ });
const tabs = () => screen.queryAllByRole('tab');
const tab = (at: number): HTMLElement => {
  const found = tabs()[at];
  if (found === undefined) {
    throw new Error(`the strip has no tab ${String(at)}`);
  }

  return found;
};

const pagesTold = (told: readonly Told[]) => told.filter((each) => each.where === 'page');
const lastPage = (told: readonly Told[]): ContextV1 | undefined => pagesTold(told).at(-1)?.context;
/** Who was told, once each: the kind of the call, the plugin, the page and the connection its route names. */
const whoWasTold = (told: readonly Told[]): string[] =>
  [
    ...new Set(
      told.map(({ where, context }) =>
        `${where} ${context.plugin} ${context.route.page} ${context.route.connection ?? ''}`.trim(),
      ),
    ),
  ].sort();

describe('the scope a person chose, told to the pages of a connection', () => {
  it('is every value while nothing is chosen, and the values chosen once something is: the page says it', async () => {
    const { selection, scopes } = await stores();
    const told: Told[] = [];
    mount([plugin('acme', told)], { link: link('acme', 'widgets', 'north'), scopes });

    expect(lastPage(told)?.scope).toEqual([{ dimension: 'zone', match: 'any' }]);
    expect(screen.getByText('every zone')).toBeInTheDocument();

    act(() => {
      selection.set('acme', 'north', zones, ['outer', 'inner']);
    });

    expect(lastPage(told)?.scope).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['inner', 'outer'] },
    ]);
    expect(screen.getByText('zones inner and outer')).toBeInTheDocument();
    expect(screen.queryByText('every zone')).toBeNull();
  });

  it.each([
    ['a list page', 'widgets', {}],
    ['a detail page', 'sprocket', { name: 'alpha' }],
    ['an overview page', 'overview', {}],
    ['a custom page read in a connection', 'notes', {}],
  ])(
    'tells %s of the connection what is chosen, before it is chosen and after',
    async (_kind, page, params) => {
      const { selection, scopes } = await stores();
      const told: Told[] = [];
      mount([plugin('acme', told)], { link: link('acme', page, 'north', params), scopes });

      expect(lastPage(told)?.route.connection).toBe('north');
      expect(lastPage(told)?.scope).toEqual([{ dimension: 'zone', match: 'any' }]);

      act(() => {
        selection.set('acme', 'north', zones, ['inner']);
      });

      expect(lastPage(told)?.scope).toEqual([
        { dimension: 'zone', match: 'oneOf', values: ['inner'] },
      ]);
    },
  );

  it('tells a page the choice made for its own connection and no other: the same plugin in another connection, and another plugin in the same one, are other choices', async () => {
    const { selection, scopes } = await stores();
    selection.set('acme', 'south', zones, ['outer']);
    selection.set('beta', 'north', zones, ['middle']);
    const told: Told[] = [];
    mount([plugin('acme', told)], { link: link('acme', 'widgets', 'north'), scopes });

    expect(lastPage(told)?.scope).toEqual([{ dimension: 'zone', match: 'any' }]);
  });

  it('tells the same list, in the same context, until the choice changes: a render of the window, and a choice of another connection, are not a change', async () => {
    const { selection, scopes } = await stores();
    const told: Told[] = [];
    const { again } = mount([plugin('acme', told)], {
      link: link('acme', 'widgets', 'north'),
      scopes,
    });
    const settled = lastPage(told);

    again({});
    again({});
    act(() => {
      selection.set('acme', 'south', zones, ['outer']);
    });
    expect(lastPage(told)).toBe(settled);
    expect(lastPage(told)?.scope).toBe(settled?.scope);

    act(() => {
      selection.set('acme', 'north', zones, ['inner']);
    });
    const changed = lastPage(told);
    expect(changed).not.toBe(settled);
    expect(changed?.scope).not.toBe(settled?.scope);

    again({});
    expect(lastPage(told)).toBe(changed);
    expect(lastPage(told)?.scope).toBe(changed?.scope);
  });

  it('tells nothing, the member is absent, of a route that names no connection, of a plugin that declares no dimension, and in a window that keeps no choice', async () => {
    const { scopes } = await stores();
    const without: Told[] = [];
    const declared: Told[] = [];
    const empty: Told[] = [];
    const kept: Told[] = [];
    const alone: Told[] = [];
    mount([plugin('acme', without)], { link: link('acme', 'widgets'), scopes });
    cleanup();
    mount([plugin('acme', declared, { scopes: undefined })], {
      link: link('acme', 'widgets', 'north'),
      scopes,
    });
    cleanup();
    mount([plugin('acme', empty, { scopes: [] })], {
      link: link('acme', 'widgets', 'north'),
      scopes,
    });
    cleanup();
    mount([plugin('acme', kept)], { link: link('acme', 'widgets', 'north') });
    cleanup();
    mount([plugin('acme', alone)], { link: link('acme', 'lobby', 'north'), scopes });

    for (const [name, told] of [
      ['a route with no connection', without],
      ['a plugin with no dimension', declared],
      ['no dimension at all', empty],
      ['a window with no choices', kept],
      ['a custom page read in no connection', alone],
    ] as const) {
      expect(pagesTold(told).length, name).toBeGreaterThan(0);
      for (const { context } of told) {
        expect('scope' in context, name).toBe(false);
      }
    }
  });
});

describe('the scope a person chose, told to the sidebar', () => {
  it("is told to the sidebar's hook for the connection of the page it is called for: every value, then what is chosen", async () => {
    const { selection, scopes } = await stores();
    const told: Told[] = [];
    mount([plugin('acme', told)], { link: link('acme', 'widgets', 'north'), scopes });

    const sidebar = () => told.filter((each) => each.where === 'sidebar').at(-1)?.context;
    expect(sidebar()?.route.connection).toBe('north');
    expect(sidebar()?.scope).toEqual([{ dimension: 'zone', match: 'any' }]);

    act(() => {
      selection.set('acme', 'north', zones, ['inner']);
    });

    expect(sidebar()?.scope).toEqual([{ dimension: 'zone', match: 'oneOf', values: ['inner'] }]);
  });

  it("tells none for a page read in no connection, and keeps the sidebar's context the same for as long as the choice is", async () => {
    const { scopes } = await stores();
    const bare: Told[] = [];
    mount([plugin('acme', bare)], { link: link('acme', 'lobby'), scopes });
    expect(bare.filter((each) => each.where === 'sidebar').length).toBeGreaterThan(0);
    for (const { context } of bare.filter((each) => each.where === 'sidebar')) {
      expect('scope' in context).toBe(false);
    }

    cleanup();
    const told: Told[] = [];
    const { again } = mount([plugin('acme', told)], {
      link: link('acme', 'widgets', 'north'),
      scopes,
    });
    const settled = told.filter((each) => each.where === 'sidebar').at(-1)?.context;
    again({});
    again({});

    expect(told.filter((each) => each.where === 'sidebar').at(-1)?.context).toBe(settled);
  });
});

// A page that is not on screen is hidden by React (`Activity`, `shell/tabs/PageHost.tsx`): its effects are released, so it holds no subscription and its renders wait. It is told what was chosen when it is shown, and not before: what it says then is what was chosen, whichever tab chose it.
describe('the scope a person chose, when the window has several tabs', () => {
  const places: readonly Place[] = [
    { plugin: 'acme', page: 'widgets', connection: 'north' },
    { plugin: 'acme', page: 'gadgets', connection: 'north' },
    { plugin: 'acme', page: 'widgets', connection: 'south' },
    { plugin: 'beta', page: 'widgets', connection: 'north' },
  ];

  /** The four tabs, each drawn once so that each is kept mounted in the background, and the first on screen again. */
  async function drawnAll() {
    const world = await stores();
    const told: Told[] = [];
    const view = mount([plugin('acme', told), plugin('beta', told)], {
      session: sessionOf(places),
      scopes: world.scopes,
    });
    for (const at of [1, 2, 3, 0]) {
      await view.user.click(tab(at));
    }

    told.length = 0;
    return { ...world, told, ...view };
  }

  /** What the pages that are on screen say, as a person reads them: the pages kept hidden are in the document and are not seen. */
  const pageSays = (text: string) =>
    screen
      .queryAllByText(text)
      .filter((node) => node.closest<HTMLElement>('[data-page-slot]')?.style.display !== 'none');

  it('draws again the page on screen and the sidebar of that plugin in that connection, and nothing else, for a choice made in it', async () => {
    const { selection, told } = await drawnAll();

    act(() => {
      selection.set('acme', 'north', zones, ['inner']);
    });

    expect(whoWasTold(told)).toEqual(['page acme widgets north', 'sidebar acme widgets north']);
    expect(told.every(({ context }) => context.scope?.[0]?.match === 'oneOf')).toBe(true);
    expect(pageSays('zones inner')).toHaveLength(1);
  });

  it('tells the page of the same connection that is kept in the background when it is shown, and not the pages of another connection or another plugin: they say every value', async () => {
    const { selection, told, user } = await drawnAll();
    act(() => {
      selection.set('acme', 'north', zones, ['inner']);
    });
    told.length = 0;

    await user.click(tab(1));
    expect(lastPage(told)?.route).toMatchObject({ page: 'gadgets', connection: 'north' });
    expect(lastPage(told)?.scope).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['inner'] },
    ]);
    expect(pageSays('zones inner')).toHaveLength(1);

    await user.click(tab(2));
    expect(pageSays('every zone')).toHaveLength(1);
    expect(pageSays('zones inner')).toHaveLength(0);

    await user.click(tab(3));
    expect(pageSays('every zone')).toHaveLength(1);
    expect(pageSays('zones inner')).toHaveLength(0);
  });

  it('draws again nothing that is on screen for a choice made in a connection that is not, and the page of that connection says it when it is shown', async () => {
    const { selection, told, user } = await drawnAll();

    act(() => {
      selection.set('acme', 'south', zones, ['outer']);
    });
    expect(told).toEqual([]);
    act(() => {
      selection.set('beta', 'north', zones, ['middle']);
    });
    expect(told).toEqual([]);
    expect(pageSays('every zone')).toHaveLength(1);

    await user.click(tab(2));
    expect(pageSays('zones outer')).toHaveLength(1);
    await user.click(tab(3));
    expect(pageSays('zones middle')).toHaveLength(1);
  });
});

describe('the face of a dimension, in the lane', () => {
  it("is a control, with the plugin's words for it and what is chosen as its text, in place of the text the plugin wrote; the cue is drawn beside it", async () => {
    const { scopes } = await stores();
    mount([plugin('acme', [])], { link: link('acme', 'widgets', 'north'), scopes });

    expect(lane().getByRole('button', { name: 'Zones: All zones' })).toBeInTheDocument();
    expect(document.body).not.toHaveTextContent('plugin says all');
    expect(lane().getByText('Does not filter Gadgets')).toBeInTheDocument();
  });

  it('is text, as the plugin wrote it, for a dimension the plugin did not declare, and on a page read in no connection: the window makes no control of it', async () => {
    const { scopes } = await stores();
    mount([plugin('acme', [], { scopes: [{ ...zones, dimension: 'band' }] })], {
      link: link('acme', 'widgets', 'north'),
      scopes,
    });

    expect(noControl()).toBeNull();
    expect(screen.getByRole('group', { name: 'Acme scope' })).toHaveTextContent(
      'Zones: plugin says all',
    );
    expect(lane().queryByText('Does not filter Gadgets')).toBeNull();
    cleanup();

    mount([plugin('acme', [])], { link: link('acme', 'widgets'), scopes });
    expect(noControl()).toBeNull();
    expect(lane().getByText('none')).toBeInTheDocument();
  });

  it("is text, as the plugin wrote it, in a window that keeps no choice, and the connection's face is as it was", async () => {
    mount([plugin('acme', [])], { link: link('acme', 'widgets', 'north') });

    expect(noControl()).toBeNull();
    expect(screen.getByRole('group', { name: 'Acme scope' })).toHaveTextContent(
      'Zones: plugin says all',
    );
    expect(lane().getByText('north')).toBeInTheDocument();
  });

  it("reads the values from the plugin's backend when the picker opens, for the connection of the page, and offers them in the plugin's words", async () => {
    const { reads, scopes } = await stores();
    const { user } = mount([plugin('acme', [])], {
      link: link('acme', 'widgets', 'north'),
      scopes,
    });
    expect(reads).toHaveLength(0);

    await user.click(control('All zones'));

    expect(reads).toHaveLength(1);
    expect(reads[0]).toMatchObject({ plugin: 'acme', connection: 'north', dimension: 'zone' });
    expect(screen.getByRole('combobox', { name: 'Zones' })).toHaveAttribute(
      'placeholder',
      'Search zones',
    );

    reads[0]?.answer.resolve(['outer', 'inner', 'middle']);
    for (const value of ['inner', 'middle', 'outer']) {
      expect(
        await screen.findByRole('option', { name: new RegExp(`^${value}`) }),
      ).toBeInTheDocument();
    }
  });

  it('keeps the choice a person makes in it for the connection: the face says it, the page is told it, the picker stays open and the face is the same element', async () => {
    const { reads, scopes, selection } = await stores();
    const told: Told[] = [];
    const { user } = mount([plugin('acme', told)], {
      link: link('acme', 'widgets', 'north'),
      scopes,
    });
    const face = control('All zones');
    await user.click(face);
    reads[0]?.answer.resolve(['outer', 'inner', 'middle']);

    await user.click(await screen.findByRole('option', { name: /^inner/ }));
    expect(control('inner')).toBe(face);
    expect(screen.getByRole('listbox', { name: 'Zones' })).toBeInTheDocument();
    expect(screen.getByText('zones inner')).toBeInTheDocument();
    expect(selection.get('acme', 'north', [zones])).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['inner'] },
    ]);

    await user.click(screen.getByRole('option', { name: /^outer/ }));
    expect(control('inner, outer')).toBe(face);
    expect(screen.getByRole('listbox', { name: 'Zones' })).toBeInTheDocument();
    expect(lastPage(told)?.scope).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['inner', 'outer'] },
    ]);

    await user.click(screen.getByRole('option', { name: /^middle/ }));
    expect(control('3 zones')).toBe(face);
    await user.click(screen.getByRole('option', { name: 'All zones' }));
    expect(control('All zones')).toBe(face);
    expect(screen.getByText('every zone')).toBeInTheDocument();
    expect(selection.get('acme', 'north', [zones])).toEqual([{ dimension: 'zone', match: 'any' }]);
  });

  it('takes a typed value when the backend does not list the dimension, and says so', async () => {
    const { reads, scopes } = await stores();
    const { user } = mount([plugin('acme', [])], {
      link: link('acme', 'widgets', 'north'),
      scopes,
    });
    await user.click(control('All zones'));

    reads[0]?.answer.reject({ code: 'UNSUPPORTED', title: 'Unsupported', message: 'No.' });
    expect(
      await screen.findByText('The list is not offered here. Type a name to choose it.'),
    ).toBeInTheDocument();

    await user.keyboard('outer{Enter}');

    expect(control('outer')).toBeInTheDocument();
    expect(screen.getByText('zones outer')).toBeInTheDocument();
  });

  // A window keeps at most 512 choices (`scopes/selection.ts`), and the store tells nobody of one it refuses: the press that cannot be kept is told in the window's notices, as a row that cannot be opened is (`Couldn't open north`), and the face stays as it was.
  const kept = (connections: readonly string[]): string =>
    JSON.stringify({
      version: 1,
      choices: connections.map((connection) => ({
        plugin: 'acme',
        connection,
        dimension: 'zone',
        values: ['outer'],
      })),
    });
  const others = Array.from({ length: 511 }, (_, index) => `c${String(index).padStart(3, '0')}`);

  it('tells the person that the choice cannot be kept when the window keeps the most it can, once for each press, and the face stays as it was', async () => {
    const { reads, scopes, selection } = await stores(kept([...others, 'other']));
    const { user } = mount([plugin('acme', [])], {
      link: link('acme', 'widgets', 'north'),
      scopes,
    });
    const face = control('All zones');
    await user.click(face);
    reads[0]?.answer.resolve(['outer', 'inner', 'middle']);

    await user.click(await screen.findByRole('option', { name: /^inner/ }));
    expect(
      await screen.findAllByRole('alert', { name: "Error: Couldn't keep the choice of Zones" }),
    ).toHaveLength(1);
    expect(control('All zones')).toBe(face);
    expect(selection.get('acme', 'north', [zones])).toEqual([{ dimension: 'zone', match: 'any' }]);

    await user.click(screen.getByRole('option', { name: /^middle/ }));
    // The notices fold a repeat of what they said into the one toast, with its count: two refused presses are two notices.
    expect(
      await screen.findByRole('alert', {
        name: "Error: Couldn't keep the choice of Zones 2 times",
      }),
    ).toBeInTheDocument();
    expect(control('All zones')).toBe(face);
  });

  it('tells nothing when the window keeps the most it can and the choice is one it holds: that one is changed and taken away as it was', async () => {
    const { reads, scopes, selection } = await stores(kept([...others, 'north']));
    const { user } = mount([plugin('acme', [])], {
      link: link('acme', 'widgets', 'north'),
      scopes,
    });
    await user.click(control('outer'));
    reads[0]?.answer.resolve(['outer', 'inner']);

    await user.click(await screen.findByRole('option', { name: /^inner/ }));
    expect(control('inner, outer')).toBeInTheDocument();
    await user.click(screen.getByRole('option', { name: 'All zones' }));

    expect(control('All zones')).toBeInTheDocument();
    expect(selection.get('acme', 'north', [zones])).toEqual([{ dimension: 'zone', match: 'any' }]);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('ends the read of a connection the tab on screen leaves: the picker was opened on it, and its answer is of no use now', async () => {
    const { reads, scopes } = await stores();
    const places: readonly Place[] = [
      { plugin: 'acme', page: 'widgets', connection: 'north' },
      { plugin: 'acme', page: 'widgets', connection: 'south' },
    ];
    const { user } = mount([plugin('acme', [])], { session: sessionOf(places), scopes });
    await user.click(control('All zones'));
    expect(reads[0]?.connection).toBe('north');
    expect(reads[0]?.signal.aborted).toBe(false);

    await user.click(tab(1));

    expect(reads[0]?.signal.aborted).toBe(true);
  });

  it('leaves a read alone while the tab stays in its connection, whatever else the window does', async () => {
    const { reads, scopes } = await stores();
    const { user, again } = mount([plugin('acme', [])], {
      link: link('acme', 'widgets', 'north'),
      scopes,
    });
    await user.click(control('All zones'));

    again({});

    expect(reads[0]?.signal.aborted).toBe(false);
  });
});

describe('the choice, through the storage the window was given', () => {
  it('is kept when the window goes, and is there when the next window reads the same place: the face, the page and the choice itself', async () => {
    const first = await stores();
    const { user, unmount } = mount([plugin('acme', [])], {
      link: link('acme', 'widgets', 'north'),
      scopes: first.scopes,
    });
    await user.click(control('All zones'));
    first.reads[0]?.answer.resolve(['outer', 'inner']);
    await user.click(await screen.findByRole('option', { name: /^outer/ }));
    expect(control('outer')).toBeInTheDocument();

    unmount();
    await new Promise<void>((resolve) => {
      setTimeout(resolve, 0);
    });
    expect(first.memory.writes).toHaveLength(1);
    expect(JSON.parse(first.memory.writes[0] ?? '{}')).toEqual({
      version: 1,
      choices: [{ plugin: 'acme', connection: 'north', dimension: 'zone', values: ['outer'] }],
    });

    const second = await stores(first.memory.text());
    const told: Told[] = [];
    mount([plugin('acme', told)], {
      link: link('acme', 'widgets', 'north'),
      scopes: second.scopes,
    });

    expect(control('outer')).toBeInTheDocument();
    expect(screen.getByText('zones outer')).toBeInTheDocument();
    expect(lastPage(told)?.scope).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['outer'] },
    ]);
  });

  it("is the window's and the connection's: another connection of the same window starts from every value", async () => {
    const first = await stores();
    first.selection.set('acme', 'north', zones, ['outer']);

    mount([plugin('acme', [])], { link: link('acme', 'widgets', 'south'), scopes: first.scopes });

    expect(control('All zones')).toBeInTheDocument();
    expect(screen.getByText('every zone')).toBeInTheDocument();
  });
});

describe('the identity of a tab', () => {
  it("does not change with the choice: the choice opens no tab, changes no tab's key or place, makes no entry for Back, and the page is not drawn again from scratch", async () => {
    const { scopes, selection, reads } = await stores();
    const told: Told[] = [];
    const places: readonly Place[] = [
      { plugin: 'acme', page: 'widgets', connection: 'north' },
      { plugin: 'acme', page: 'widgets', connection: 'south' },
    ];
    const held = watched(sessionOf(places));
    const { user } = mount([plugin('acme', told)], { session: held.session, scopes });
    const keysOf = (state: TabsState) =>
      state.order.map((id) => [id, state.tabs[id]?.location.key, state.tabs[id]?.location.route]);
    const names = () => tabs().map((tab) => tab.getAttribute('aria-label'));
    const before = {
      keys: keysOf(held.state()),
      names: names(),
      active: held.state().active,
      instance: pagesTold(told).at(-1)?.instance,
    };
    expect(before.keys).toHaveLength(2);

    await user.click(control('All zones'));
    reads[0]?.answer.resolve(['outer', 'inner']);
    await user.click(await screen.findByRole('option', { name: /^outer/ }));
    expect(control('outer')).toBeInTheDocument();
    act(() => {
      selection.set('acme', 'north', zones, ['inner']);
      selection.set('acme', 'south', zones, ['middle']);
    });

    expect(control('inner')).toBeInTheDocument();
    expect(keysOf(held.state())).toEqual(before.keys);
    expect(held.state().active).toBe(before.active);
    expect(names()).toEqual(before.names);
    expect(tabs()).toHaveLength(2);
    expect(
      within(screen.getByRole('group', { name: 'Navigation' })).getByRole('button', {
        name: 'Back',
      }),
    ).toHaveAttribute('aria-disabled', 'true');
    expect(pagesTold(told).at(-1)?.instance).toBe(before.instance);
  });
});

/** The host's list of one plugin's connections, which the test changes: a plugin that stops, or a connection removed, is a list without it (`<plugin>/connection/sync`). `answered` counts the reads the host made of it. */
function listing(first: ReadonlyArray<{ readonly id: string; readonly name: string }>) {
  let current = first;
  let answered = 0;
  const heard = new Set<() => void>();
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => {
      const listed: Record<string, StateRecord[]> = {
        acme: current.map((connection) => ({ connection, readiness: 'CONNECTED' })),
      };
      answered += 1;
      return Promise.resolve(listed);
    },
    start: async () => Promise.resolve({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: (_plugin, listener) => {
      heard.add(listener);
      return () => {
        heard.delete(listener);
      };
    },
  };
  return {
    api,
    answered: () => answered,
    change: (next: ReadonlyArray<{ readonly id: string; readonly name: string }>) => {
      current = next;
      for (const listener of [...heard]) {
        listener();
      }
    },
  };
}

// A connection the host's list drops (SC1): what both stores cached for it is let go, with the plugin and key the list gave it. The choice saved for it stays.
describe("a connection that leaves the window's list", () => {
  it('is let go of in both stores with the plugin and the key the list gave it, and not the one that stays, while the choice saved for it stays', async () => {
    const { scopes, selection } = await stores();
    selection.set('acme', 'south', zones, ['inner']);
    const selectionForgot = vi.spyOn(selection, 'forget');
    const valuesForgot = vi.spyOn(scopes.values, 'forget');
    const host = listing([
      { id: 'north', name: 'north' },
      { id: 'south', name: 'south' },
    ]);
    mount([plugin('acme', [])], {
      link: link('acme', 'widgets', 'north'),
      scopes,
      connections: host.api,
    });
    await screen.findByRole('group', { name: 'Acme scope' });

    host.change([{ id: 'north', name: 'North prod' }]);
    await waitFor(() => {
      expect(selectionForgot).toHaveBeenCalledTimes(1);
    });

    expect(selectionForgot.mock.calls).toEqual([['acme', 'south']]);
    expect(valuesForgot.mock.calls).toEqual([['acme', 'south']]);
    expect(selection.get('acme', 'south', [zones])).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['inner'] },
    ]);
  });
});

// A page, the sidebar and the lane are read in a connection: the one the route names, else the plugin's only connection (written into the route, `inOnlyConnection`), so that a plugin with one connection and no landing has the control and the
// scope on every route, and not only on the ones a link from Home names. With several connections nothing says which, and the host does not guess.
describe('a route that names no connection', () => {
  const north = { id: 'north', name: 'north' };
  const south = { id: 'south', name: 'south' };

  it('has the control of the only connection on a custom page that follows the dimension', async () => {
    const { scopes, selection } = await stores();
    selection.set('acme', 'north', zones, ['inner']);
    mount([plugin('acme', [])], {
      link: link('acme', 'ledger'),
      scopes,
      connections: listing([north]).api,
    });
    await waitFor(() => {
      expect(control('inner')).toBeInTheDocument();
    });
  });

  it('is read in the only connection the plugin has: the page, the sidebar and the lane are told and drawn for it, and the read the picker makes is its own', async () => {
    const { scopes, selection, reads } = await stores();
    selection.set('acme', 'north', zones, ['inner']);
    const told: Told[] = [];
    const { user } = mount([plugin('acme', told)], {
      link: link('acme', 'widgets'),
      scopes,
      connections: listing([north]).api,
    });

    await waitFor(() => {
      expect(told.at(-1)?.context.scope).toBeDefined();
    });
    const chosen = selection.get('acme', 'north', [zones]);
    expect(told.filter((each) => each.where === 'page').at(-1)?.context.scope).toBe(chosen);
    expect(told.filter((each) => each.where === 'sidebar').at(-1)?.context.scope).toBe(chosen);
    expect(told.at(-1)?.context.route.connection).toBe('north');
    await user.click(control('inner'));
    expect(reads.map((read) => [read.plugin, read.connection, read.dimension])).toEqual([
      ['acme', 'north', 'zone'],
    ]);
  });

  it('is read in no connection when the plugin has several: the page and the sidebar are told nothing, and the face stays the text the plugin wrote', async () => {
    const { scopes, selection } = await stores();
    selection.set('acme', 'north', zones, ['inner']);
    const told: Told[] = [];
    const host = listing([north, south]);
    mount([plugin('acme', told)], {
      session: sessionOf([{ plugin: 'acme', page: 'widgets' }]),
      scopes,
      connections: host.api,
    });
    await waitFor(() => {
      expect(host.answered()).toBeGreaterThan(0);
    });
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(told.length).toBeGreaterThan(0);
    for (const each of told) {
      expect('scope' in each.context).toBe(false);
    }

    expect(noControl()).toBeNull();
  });
});

describe('a custom page that is read in a connection', () => {
  const north = { id: 'north', name: 'north' };

  it('has the control of the dimension it follows beside the connection, and is told what is chosen in it', async () => {
    const { reads, scopes } = await stores();
    const told: Told[] = [];
    const { user } = mount([plugin('acme', told)], {
      link: link('acme', 'ledger', 'north'),
      scopes,
      connections: listing([north]).api,
    });
    const group = await screen.findByRole('group', { name: 'Acme scope' });
    expect(
      within(group)
        .getAllByRole('button')
        .map((button) => button.getAttribute('aria-label') ?? button.textContent),
    ).toEqual(['Connection: north', 'Zones: All zones']);
    await user.click(control('All zones'));
    reads[0]?.answer.resolve(['outer', 'inner']);
    await user.click(await screen.findByRole('option', { name: /^inner/ }));
    await waitFor(() => {
      expect(told.filter((each) => each.where === 'page').at(-1)?.context.scope).toEqual([
        { dimension: 'zone', match: 'oneOf', values: ['inner'] },
      ]);
    });
    expect(control('inner')).toBeInTheDocument();
  });

  it('says a start that failed in a notice when the list it was chosen in is closed, though the list of another face is open', async () => {
    const { scopes } = await stores();
    const start = deferred<never>();
    const south: StateRecord = {
      connection: { id: 'south', name: 'south' },
      readiness: 'DISCONNECTED',
    };
    const api: ConnectionsApi = {
      ...listing([north]).api,
      states: async () => ({ acme: [{ connection: north, readiness: 'CONNECTED' }, south] }),
      start: async () => start.promise,
    };
    const { user } = mount([plugin('acme', [])], {
      link: link('acme', 'ledger', 'north'),
      scopes,
      connections: api,
    });
    await user.click(await screen.findByRole('button', { name: 'Connection: north' }));
    await user.click(await screen.findByRole('option', { name: /^south/ }));
    await user.keyboard('{Escape}');
    await user.click(control('All zones'));
    expect(screen.getByRole('combobox', { name: 'Zones' })).toBeInTheDocument();
    start.reject(new Error('Connection refused.'));

    expect(await screen.findByText(/did not open in south$/)).toBeInTheDocument();
  });

  it.each(['a press in it', 'no press'])(
    'goes to the connection that was chosen though it set its own parameters meanwhile, by %s',
    async (by) => {
      const { scopes } = await stores();
      const start = deferred<{ status: string }>();
      let set: CustomPageContextV1['setParams'] | undefined;
      const Filtered = ({ context }: { readonly context: CustomPageContextV1 }) => {
        set = context.setParams;
        return (
          <>
            <button
              type="button"
              onClick={() => {
                context.setParams({ filter: 'mine' });
              }}
            >
              Filter
            </button>
            <p>{`in ${context.route.connection ?? ''}, filter ${context.route.params.filter ?? 'none'}`}</p>
          </>
        );
      };

      const page: CustomPageV1 = {
        kind: 'custom',
        scope: 'connection',
        title: 'Ledger',
        icon: 'box',
        Body: Filtered,
      };
      const entry = plugin('acme', []);
      const shown =
        entry.phase === 'ready'
          ? {
              ...entry,
              contribution: {
                ...entry.contribution,
                pages: { ...entry.contribution.pages, ledger: page },
              },
            }
          : entry;
      const states = async () => ({
        acme: [
          { connection: north, readiness: 'CONNECTED' },
          { connection: { id: 'south', name: 'south' }, readiness: 'DISCONNECTED' },
        ],
      });
      const { user } = mount([shown], {
        link: link('acme', 'ledger', 'north'),
        scopes,
        connections: { ...listing([north]).api, states, start: async () => start.promise },
      });
      await user.click(await screen.findByRole('button', { name: 'Connection: north' }));
      await user.click(await screen.findByRole('option', { name: /^south/ }));
      await user.keyboard('{Escape}');
      if (by === 'no press') {
        act(() => set?.({ filter: 'mine' }));
      } else {
        await user.click(screen.getByRole('button', { name: 'Filter' }));
      }

      expect(screen.getByText('in north, filter mine')).toBeInTheDocument();
      expect(
        screen.getByRole('button', { name: 'Connection: north, connecting to south' }),
      ).toBeInTheDocument();
      start.resolve({ status: 'CONNECTED' });
      expect(await screen.findByText('in south, filter none')).toBeInTheDocument();
    },
  );

  it('has the connection alone when it follows none', async () => {
    const { scopes } = await stores();
    mount([plugin('acme', [])], {
      link: link('acme', 'notes', 'north'),
      scopes,
      connections: listing([north]).api,
    });
    expect(await screen.findByRole('group', { name: 'Acme scope' })).toBeInTheDocument();
    expect(noControl()).toBeNull();
  });
});

// The host's watch of the values of a dimension (SC1, S5b): the window asks to be told of a change once for each dimension whose control it draws, in the connection the page is read in, and lets go of it when the control goes. The page a tab is moved to publishes
// its frame, which has the face, after its first draw, so the first draw of it has no lane: that is no control that went, and the stream the plugin holds for the window is not cancelled and asked for again each time a person goes from a page of a connection to another page of it.
describe('the values the lane follows', () => {
  /** The host's side of the watch: each watch the window asked, and how many times it let go of it. */
  function watching() {
    const asked: Array<{
      readonly plugin: string;
      readonly connection: string;
      readonly dimension: string;
      stopped: number;
    }> = [];
    const watch: ScopeValuesWatcher = (name, connection, dimension) => {
      const entry = { plugin: name, connection, dimension, stopped: 0 };
      asked.push(entry);
      return () => {
        entry.stopped += 1;
      };
    };

    return {
      watch,
      asked,
      now: () =>
        asked.map(
          ({ plugin: name, connection, dimension, stopped }) =>
            `${name}/${connection}/${dimension} stopped ${String(stopped)}`,
        ),
    };
  }

  const north = { id: 'north', name: 'north' };
  const south = { id: 'south', name: 'south' };
  const places: readonly Place[] = [
    { plugin: 'acme', page: 'widgets', connection: 'north' },
    { plugin: 'acme', page: 'gadgets', connection: 'north' },
    { plugin: 'acme', page: 'widgets', connection: 'south' },
    { plugin: 'acme', page: 'notes', connection: 'north' },
  ];

  /** The window with four tabs, the first on screen, over a list of connections that is read as the real window reads it: nothing, then both connected. */
  async function opened() {
    const host = watching();
    const { scopes } = await stores(undefined, host.watch);
    const view = mount([plugin('acme', [])], {
      session: sessionOf(places),
      scopes,
      connections: listing([north, south]).api,
    });
    await waitFor(() => {
      expect(host.asked).toHaveLength(1);
    });
    return { ...host, ...view };
  }

  it('is asked once for the dimension of the connection the tab is read in, when the list of connections says it is connected', async () => {
    const { now } = await opened();

    expect(now()).toEqual(['acme/north/zone stopped 0']);
  });

  it('is kept when the tab goes to another page of the connection and back: the next page has published no frame yet, and that is no control that went', async () => {
    const { user, now } = await opened();

    await user.click(tab(1));
    expect(await screen.findByRole('button', { name: /^Zones:/ })).toBeInTheDocument();
    await user.click(tab(0));
    expect(await screen.findByRole('button', { name: /^Zones:/ })).toBeInTheDocument();

    expect(now()).toEqual(['acme/north/zone stopped 0']);
  });

  it('is let go of, and asked for the other connection, when the tab goes to another connection', async () => {
    const { user, now } = await opened();

    await user.click(tab(2));
    await waitFor(() => {
      expect(now()).toEqual(['acme/north/zone stopped 1', 'acme/south/zone stopped 0']);
    });
  });

  it('is let go of when the page that is shown places no control for the dimension, and asked for again when one that does is shown', async () => {
    const { user, now } = await opened();

    await user.click(tab(3));
    await waitFor(() => {
      expect(now()).toEqual(['acme/north/zone stopped 1']);
    });

    await user.click(tab(0));
    await waitFor(() => {
      expect(now()).toEqual(['acme/north/zone stopped 1', 'acme/north/zone stopped 0']);
    });
  });
});
