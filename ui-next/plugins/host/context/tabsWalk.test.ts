import { describe, expect, it, vi } from 'vitest';
import {
  checkInvariants,
  createTabsStore,
  restoreTabs,
  type TabRoute,
  type TabsState,
  type TabsStore,
} from '../../../shell/core/tabs';
import { createPanelStore } from '../../../shell/core/panel';
import { serialiseSession } from '../../../shell/session/document';
import { ConnectionNames } from '../../../shell/connections/connectionName';
import { GRAPH_PAGE } from '../../../graph/route';
import {
  HOME_PAGE_ID,
  HOME_ROUTE,
  HOST_PLUGIN,
  hostPageOf,
  openHostPage,
  registerHostPage,
} from '../../../shell/hostPages';
import type { PluginEntry } from '../../loader/pluginStore';
import { acme } from '../../testing';
import { createConnectionActions } from '../connections/actions';
import { newTabPage } from '../pages/NewTab';
import { newTabRoute } from '../pages/newTabRoute';
import { openNewTab } from '../pages/openNewTab';
import { areaConnectionOf, createContributions, samePage } from './contributions';
import { Published } from './published';

// The tab model with what the plugin host says of its pages, as the window has it: whatever a person does in whatever order, also over restarts with a plugin that loads after its tabs.

for (const [id, singleton] of [
  [HOME_PAGE_ID, false],
  ['plugins', true],
  [GRAPH_PAGE, false],
] as const) {
  registerHostPage({ id, title: id, icon: 'box', Page: () => null, singleton });
}

registerHostPage(newTabPage);

const contribution = () => {
  const base = acme();
  const page = { kind: 'custom', icon: 'box', scope: 'plugin', Body: () => null } as const;
  return {
    ...base,
    landing: 'landing',
    pages: {
      ...base.pages,
      landing: { ...page, title: 'All' },
      settings: { ...page, title: 'Settings', subject: 'id' },
    },
  };
};

function makeWorld(phase: 'ready' | 'loading' = 'ready') {
  const listeners = new Set<() => void>();
  const entriesIn = (now: 'ready' | 'loading'): readonly PluginEntry[] =>
    ['acme', 'other'].map((id) =>
      now === 'ready'
        ? { id, name: id, phase: now, contribution: contribution() }
        : { id, name: id, phase: now },
    );
  let entries = entriesIn(phase);
  const plugins = {
    getSnapshot: () => entries,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
  const contributions = createContributions({
    plugins,
    frames: new Published(),
    names: new ConnectionNames(),
    choice: () => ({ state: 'ready', keys: ['eu', 'us'], last: 'eu' }),
  });
  let made = 0;
  return {
    plugins,
    contributions,
    set: (next: 'ready' | 'loading') => {
      entries = entriesIn(next);
      for (const listener of listeners) {
        listener();
      }
    },
    store: (initial?: TabsState) =>
      createTabsStore({
        contributions,
        initial,
        newId: () => `n${String(++made)}`,
        samePage: (from, to) => samePage(plugins, from, to),
        onError: (error) => {
          throw error;
        },
      }),
  };
}
type World = ReturnType<typeof makeWorld>;

const at = (page: string, params: Record<string, string> = {}, plugin = 'acme') => ({
  plugin,
  contribution: page,
  params,
});
const saved = (route: TabRoute, entries: readonly TabRoute[], index: number) => ({
  version: 3,
  active: 'a',
  recent: ['a'],
  tabs: [{ id: 'a', route, key: 'a', pinned: false, history: { entries, index } }],
});
const restored = (w: World, document: unknown): TabsStore => {
  const back = restoreTabs(document, { contributions: w.contributions });
  if (!back.ok) {
    throw new Error(back.reason);
  }

  return w.store(back.state);
};
const onScreen = (store: TabsStore) => {
  const { active, tabs } = store.getSnapshot();
  if (active === null) {
    throw new Error('no tab is on screen');
  }

  return tabs[active];
};

describe('a page whose area is not known while its plugin loads', () => {
  it('is not gone Back to from a tab of another connection, before the plugin loads and after', () => {
    const w = makeWorld('loading');
    const us = at('widgets', { connection: 'us' });
    const store = restored(w, saved(us, [at('landing'), at('settings', { id: 'eu' }), us], 2));
    for (const phase of ['loading', 'ready'] as const) {
      w.set(phase);
      expect(store.canBack('a')).toBe(false);
      store.back('a');
      expect(onScreen(store).location.route).toEqual(us);
    }
  });

  it('is not left in its tab for a page of a connection', () => {
    const w = makeWorld('loading');
    const store = restored(w, saved(at('landing'), [at('landing')], 0));
    store.open({ route: at('widgets', { connection: 'eu' }) });
    expect(store.getSnapshot().order).toHaveLength(2);
  });
});

it.each([false, true])(
  'keeps the page about a connection that is chosen from it (pinned: %s)',
  async (pinned) => {
    const w = makeWorld();
    const store = w.store();
    store.open({ route: at('settings', { id: 'eu' }) });
    const { id } = onScreen(store);
    store.pin(id, pinned);
    const actions = createConnectionActions({
      tabs: store,
      plugins: w.plugins,
      connections: {
        connect: vi.fn(async () => ({ status: 'connected' as const })),
        getSnapshot: () => ({ connections: [], loaded: true, failed: false }),
      },
    } as unknown as Parameters<typeof createConnectionActions>[0]);
    await actions.goOrSwitch('acme', 'eu');
    const { [id]: tab } = store.getSnapshot().tabs;
    expect(tab.history.entries[0]).toEqual(at('settings', { id: 'eu' }));
    expect(onScreen(store).location.route).toMatchObject({ params: { connection: 'eu' } });
    expect(onScreen(store).id === id).toBe(!pinned);
  },
);

it('lets whatever opens from an empty tab take its place, also a page of a connection it did not stand in', () => {
  const w = makeWorld();
  const store = w.store();
  store.open({ route: at('widgets', { connection: 'us' }) });
  store.open({ route: newTabRoute({}) }, { how: 'new' });
  store.open({ route: at('widgets', { connection: 'eu' }) });
  expect(store.getSnapshot().order).toHaveLength(2);
  expect(onScreen(store).location.route).toEqual(at('widgets', { connection: 'eu' }));
  expect(store.canBack()).toBe(false);
});

it('saves an empty tab as Home for an older build, and has it back as it was', () => {
  const w = makeWorld();
  const store = w.store();
  const empty = newTabRoute({ plugin: 'acme', connection: 'eu' });
  store.open({ route: empty }, { how: 'new' });
  // As the window writes it.
  const { tabs: document } = JSON.parse(
    JSON.stringify(
      serialiseSession({
        tabs: store,
        panel: createPanelStore().getSnapshot(),
        terminalScreenReader: false,
      }),
    ),
  ) as { readonly tabs: unknown };
  expect(document).toMatchObject({
    tabs: [{ route: HOME_ROUTE, history: { entries: [HOME_ROUTE], index: 0 } }],
  });
  const back = restoreTabs(document, { contributions: w.contributions });
  expect(back.ok && [back.repaired, Object.values(back.state.tabs)[0].location.route]).toEqual([
    false,
    empty,
  ]);
});

it('keeps one tab beside the pins of the connection that a pinned empty tab leads to', () => {
  const w = makeWorld();
  const store = w.store();
  const us = { connection: 'us' };
  store.open({ route: at('widgets', us) });
  store.pin(onScreen(store).id, true);
  store.open({ route: at('gadgets', us) });
  const beside = onScreen(store).id;
  store.open({ route: newTabRoute({ plugin: 'acme', connection: 'eu' }) }, { how: 'new' });
  store.pin(onScreen(store).id, true);
  store.open({ route: at('widgets', { ...us, q: 'x' }) });
  expect(onScreen(store).id).toBe(beside);
});

it('opens Home in the empty tab on screen, and nowhere over a page', () => {
  const store = makeWorld().store();
  const home = hostPageOf(HOME_ROUTE)!;
  store.open({ route: newTabRoute({}) }, { how: 'new' });
  openHostPage(store, home, 'command', 'new');
  expect(store.getSnapshot().order).toHaveLength(1);
  expect(onScreen(store).location.route).toEqual(HOME_ROUTE);
  store.open({ route: at('landing') }, { how: 'new' });
  openHostPage(store, home, 'command', 'new');
  expect(store.getSnapshot().order).toHaveLength(3);
});

it('steps in place in a pinned page there is one of', () => {
  const w = makeWorld();
  const store = w.store();
  const plugins = (params: Record<string, string>) => at('plugins', params, HOST_PLUGIN);
  store.open({ route: plugins({}) });
  store.pin(onScreen(store).id, true);
  store.open({ route: plugins({ plugin: 'acme' }) });
  store.back();
  expect(store.getSnapshot().order).toHaveLength(1);
  expect(onScreen(store).location.route).toEqual(plugins({}));
});

const OPS = [
  ...['open', 'open', 'open', 'open', 'navigate', 'back', 'back', 'forward', 'pin', 'edit', 'edit'],
  ...['close', 'reopen', 'new-tab', 'activate', 'activate', 'duplicate', 'restart', 'late'],
];

it.each([1, 2, 3, 4])(
  'keeps every tab in its area, and the page and the place of every tab that holds one (walk %i)',
  (walk) => {
    let seed = walk * 7919;
    const below = (n: number): number => {
      seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
      return Math.floor((seed / 4294967296) * n);
    };
    const pick = <T>(list: readonly T[]): T => list[below(list.length)];
    const w = makeWorld();
    let store = w.store();
    const routes: TabRoute[] = [
      HOME_ROUTE,
      at('plugins', {}, HOST_PLUGIN),
      at(GRAPH_PAGE, {}, HOST_PLUGIN),
    ];
    for (const plugin of ['acme', 'other']) {
      routes.push(at('landing', {}, plugin), at('widgets', {}, plugin), newTabRoute({ plugin }));
      for (const connection of ['eu', 'us']) {
        routes.push(
          at('widgets', { connection }, plugin),
          at('gadgets', { connection, q: 'x' }, plugin),
          at('settings', { id: connection }, plugin),
          at(GRAPH_PAGE, { plugin, connection }, HOST_PLUGIN),
          newTabRoute({ plugin, connection }),
          { kind: 'extension-view', plugin, point: 'tools', offer: 'other/x', connection },
        );
      }
    }

    const placeOf = (route: TabRoute): string | undefined => {
      const connection = areaConnectionOf(w.plugins.getSnapshot(), route);
      return connection && `${connection.plugin}/${connection.key}`;
    };
    const places = new Map<string, string>();
    for (let i = 0; i < 400; i += 1) {
      const before = store.getSnapshot();
      const id = pick(before.order) as string | undefined;
      const op = id === undefined ? 'open' : pick(OPS);
      const target = id ?? '';
      const to = { route: pick(routes) };
      const said = `${String(i)}: ${op} ${target} ${JSON.stringify(to.route)}`;
      switch (op) {
        case 'open':
          store.open(to, { how: pick(['smart', 'smart', 'smart', 'new', 'background']) });
          break;
        case 'late':
          store.open(to, { follow: { tab: target, moves: 0, visit: 0 } });
          break;
        case 'navigate':
          store.navigate(target, to, { reuse: below(2) === 0 });
          break;
        case 'back':
          store.back(target);
          break;
        case 'forward':
          store.forward(target);
          break;
        case 'pin':
          store.pin(target);
          break;
        case 'edit':
          store.setUnsaved(target, below(3) > 0);
          break;
        case 'close':
          store.close(target, { confirmed: true });
          break;
        case 'reopen':
          store.reopen();
          break;
        case 'new-tab':
          openNewTab(store, w.plugins);
          break;
        case 'activate':
          store.activate(target);
          break;
        case 'duplicate':
          store.duplicate(target);
          break;
        default: {
          // The window starts again, with its plugins there or still loading.
          w.set(pick(['ready', 'loading'] as const));
          store = restored(w, JSON.parse(JSON.stringify(store.serialise())));
          w.set('ready');
          expect(store.getSnapshot().order, said).toEqual(before.order);
        }
      }

      const after = store.getSnapshot();
      expect(checkInvariants(after), said).toEqual([]);
      for (const { id: each, history, location, flags } of Object.values(after.tabs)) {
        const place = placeOf(location.route);
        // An empty tab has no page to keep: the first one says where the tab is.
        if (Object.hasOwn(before.tabs, each) && before.tabs[each].face.empty === true) {
          places.delete(each);
        }

        expect(places.get(each) ?? place, said).toBe(place ?? places.get(each));
        if (place !== undefined) {
          places.set(each, place);
        }

        const old = before.tabs[each] as (typeof before.tabs)[string] | undefined;
        if (old !== undefined && op !== 'restart' && (old.flags.pinned || old.flags.reported)) {
          const stays =
            old.location.key === location.key ||
            samePage(w.plugins, old.location.route, location.route);
          expect(stays, said).toBe(true);
          expect(flags.reported || !old.flags.reported || op === 'edit', said).toBe(true);
        }

        expect(history.entries[history.index], said).toEqual(location.route);
        const led = new Set(history.entries.map(placeOf).filter((one) => one !== undefined));
        expect(led.size, said).toBeLessThan(2);
      }

      if (op !== 'close') {
        expect(
          before.order.filter((each) => !Object.hasOwn(after.tabs, each)),
          said,
        ).toEqual([]);
      }

      if (op !== 'close' && op !== 'pin') {
        expect(
          after.order.filter((each) => Object.hasOwn(before.tabs, each)),
          said,
        ).toEqual(before.order);
      }

      for (const each of after.order.length > 25 ? after.order.slice(8) : []) {
        store.close(each, { confirmed: true });
      }
    }
  },
);
