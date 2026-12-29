import { describe, expect, it, vi } from 'vitest';
import {
  createTabsStore,
  restoreTabs,
  type TabRoute,
  type TabsState,
  type TabsStore,
} from '../../../shell/core/tabs';
import { ConnectionNames } from '../../../shell/connections/connectionName';
import type { PluginEntry } from '../../loader/pluginStore';
import { acme } from '../../testing';
import { createConnectionActions } from '../connections/actions';
import { createContributions, samePage } from './contributions';
import { Published } from './published';

// The tab model with what the plugin host says of its pages, as the window has it, also after a restart with a plugin that loads after its tabs.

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

it('keeps the page about a connection that is chosen from it', async () => {
  const w = makeWorld();
  const store = w.store();
  store.open({ route: at('settings', { id: 'eu' }) });
  const { id } = onScreen(store);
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
});
