import { describe, expect, it, vi } from 'vitest';
import { connectionArea } from '../../../shell/core/tabs';
import { boot, dest, doneId } from '../../../shell/core/tabs/testing';
import {
  connection,
  connectionStore,
  organizationStore,
  pluginSource,
  readyEntry,
  saidOf,
} from '../home/homeTesting';
import { staticPanel } from '../../../shell/panel/testing';
import type { EnvironmentSource } from '../../../shell/organization/contracts';
import { appArea } from '../context/contributions';
import { newTabRoute } from '../pages/newTabRoute';
import { createPlaces } from './store';

const widgets = (cluster: string) => dest('stack', 'services', { connection: cluster });
const eight = ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h'].map((key) => connection('stack', key, key));

function world(phase: 'asked' | 'ready' = 'ready') {
  const { store: tabs } = boot({ home: false });
  const said = saidOf(eight, {
    folders: [
      {
        key: 'one',
        name: 'One',
        of: [
          ['stack', 'b'],
          ['stack', 'a'],
        ],
      },
    ],
  });
  const organization = organizationStore(phase === 'ready' ? said : undefined, phase);
  const plugins = pluginSource([]);
  const connections = connectionStore(eight);
  const panel = staticPanel();
  const open = vi.fn<(plugin: string, key: string) => void>();
  const followed = new Set<string>();
  const production = new Map<string, () => void>();
  const environments: EnvironmentSource = {
    of: (_plugin, key) =>
      followed.has(key) && key === 'a' ? { word: 'Production', production: true } : undefined,
    follow: (_plugin, key, listener) => {
      followed.add(key);
      production.set(key, listener);
      return () => followed.delete(key);
    },
  };
  const places = createPlaces({
    environments,
    tabs,
    plugins,
    connections,
    organization,
    panel: panel.store,
    open,
    home: () => undefined,
    itemsOf: () => [],
  });
  const told = vi.fn<() => void>();
  places.subscribe(told);
  const row = () => places.getSnapshot().units.map(({ places: of }) => of.map(({ name }) => name));
  return {
    followed,
    production,
    connections,
    tabs,
    said,
    organization,
    plugins,
    open,
    places,
    told,
    row,
  };
}

describe('the places of the window', () => {
  it('follow the tabs, in the order of the host', () => {
    const { tabs, row, places } = world();
    tabs.open(widgets('g'), { how: 'new' });
    tabs.open(widgets('a'), { how: 'new' });
    tabs.open(widgets('b'), { how: 'background' });
    expect(row()).toEqual([['b', 'a'], ['g']]);
    expect(places.getSnapshot().chosen?.name).toBe('a');
  });

  it('are named by the app that an empty tab stands in, though its page is the window’s own', () => {
    const { tabs, places } = world();
    vi.spyOn(tabs, 'areaOf').mockReturnValue(appArea('stack'));
    tabs.open({ route: newTabRoute({ plugin: 'stack' }) }, { how: 'new' });
    expect(places.getSnapshot().chosen?.name).toBe('stack');
  });

  it('are named as their tabs were saved until the window knows the app', () => {
    const { tabs, places } = world();
    vi.spyOn(tabs, 'areaOf').mockReturnValue(appArea('stack'));
    // An empty tab names no app, and does not hide the one that does.
    tabs.open({ route: newTabRoute({ plugin: 'stack' }) }, { how: 'new' });
    const id = doneId(tabs.open(dest('stack', 'settings'), { how: 'new' }));
    const said = tabs.getSnapshot().tabs[id].face.pluginName;
    expect(said).not.toBe('stack');
    expect(places.getSnapshot().chosen?.name).toBe(said);
  });

  it('say that the connection on screen is production, and follow no other card', () => {
    const { tabs, places, followed, production } = world();
    tabs.open(widgets('a'), { how: 'new' });
    production.get('a')?.();
    expect(places.getSnapshot().chosen?.environment).toEqual({
      word: 'Production',
      production: true,
    });
    tabs.open(widgets('b'), { how: 'new' });
    expect(places.getSnapshot().chosen?.environment).toBeUndefined();
    expect([...followed]).toEqual(['b']);
  });

  it('go to the tab of a place that was used last, and open none that has one', () => {
    const { tabs, places, open } = world();
    const first = doneId(tabs.open(widgets('a'), { how: 'new' }));
    tabs.open(dest('stack', 'service', { connection: 'a', name: 'x' }), { how: 'new' });
    tabs.activate(first);
    tabs.open(widgets('b'), { how: 'new' });
    places.choose(connectionArea('stack', 'a'));
    expect(tabs.getSnapshot().active).toBe(first);
    expect(tabs.getSnapshot().order).toHaveLength(3);
    expect(open).not.toHaveBeenCalled();
  });

  it('wait for the order of the host while the plugins start, and name what is on screen', () => {
    const { tabs, row, places, organization, said } = world('asked');
    tabs.open(widgets('a'), { how: 'new' });
    expect(row()).toEqual([]);
    expect(places.getSnapshot().chosen?.name).toBe('a');
    organization.say(said);
    expect(row()).toEqual([['a']]);
  });

  it('wait no longer once the plugins have started, or when the host cannot say it', () => {
    const late = world('asked');
    late.tabs.open(widgets('a'), { how: 'new' });
    late.plugins.set([readyEntry('stack', 'Stack')]);
    expect(late.row()).toEqual([['a']]);
    const unread = world('asked');
    unread.tabs.open(widgets('a'), { how: 'new' });
    unread.organization.say(undefined, 'unread');
    expect(unread.row()).toEqual([['a']]);
  });

  it('say that a connection has no name once the host has said which there are, and not before', () => {
    const { store } = boot({ home: false });
    const id = doneId(store.open(widgets('gone'), { how: 'new' }));
    const state = store.getSnapshot();
    const { face } = state.tabs[id];
    // The tab of a connection that nobody has named.
    const context = face.context && {
      ...face.context,
      connection: face.context.connection && { ...face.context.connection, name: '' },
    };
    const nameless = {
      ...state,
      tabs: { [id]: { ...state.tabs[id], face: { ...face, context } } },
    };
    const connections = connectionStore(eight);
    connections.set({ loaded: false });
    const places = createPlaces({
      environments: undefined,
      tabs: { ...store, getSnapshot: () => nameless },
      plugins: pluginSource([]),
      connections,
      organization: undefined,
      panel: staticPanel().store,
      open: () => undefined,
      home: () => undefined,
      itemsOf: () => [],
    });
    const name = () => places.getSnapshot().chosen?.name;
    expect(name()).toBe('');
    connections.set({ loaded: true });
    expect(name()).toBe('Unnamed connection');
  });

  it('say which connection a choice waits for, while the person stays where they made it', () => {
    const { tabs, places, connections } = world();
    const start = (key?: string) => {
      connections.set({
        connections: eight.map((one) =>
          one.key === key ? { ...one, busy: 'connecting' as const } : one,
        ),
      });
    };
    tabs.open(widgets('a'), { how: 'new' });
    start('b');
    // Somebody else starts it: nobody waits for it here.
    expect(places.getSnapshot().starting).toBeUndefined();
    places.choose(connectionArea('stack', 'b'));
    expect(places.getSnapshot().starting).toBe('b');
    const at = doneId(tabs.open(widgets('c'), { how: 'new' }));
    expect(places.getSnapshot().starting).toBeUndefined();
    tabs.close(at);
    places.choose(connectionArea('stack', 'a'));
    places.choose(connectionArea('stack', 'b'));
    expect(places.getSnapshot().starting).toBe('b');
    start();
    expect(places.getSnapshot().starting).toBeUndefined();
    // It has come to its end: whoever starts it the next time did not choose it here.
    start('b');
    expect(places.getSnapshot().starting).toBeUndefined();
  });

  it('stay at a connection whose last tab was closed', () => {
    const { tabs, places, row } = world();
    tabs.open(widgets('a'), { how: 'new' });
    const only = doneId(tabs.open(widgets('g'), { how: 'new' }));
    tabs.close(only);
    expect(tabs.getSnapshot().active).toBeNull();
    expect(places.getSnapshot().chosen?.name).toBe('g');
    expect(row()).toEqual([['a'], ['g']]);
  });

  it('say what their tabs hold unsaved, under what is worse of the connection', () => {
    const { tabs, places, connections } = world();
    const id = doneId(tabs.open(widgets('g'), { how: 'new' }));
    const mark = () => places.getSnapshot().chosen?.mark?.kind;
    expect(mark()).toBeUndefined();
    tabs.setUnsaved(id, true);
    expect(mark()).toBe('unsaved');
    connections.set({
      connections: eight.map((one) => (one.key === 'g' ? { ...one, state: 'unreachable' } : one)),
    });
    expect(mark()).toBe('failed');
    expect(places.getSnapshot().chosen?.mark?.word).toBe('Not responding');
  });

  it('say nothing again for a tab that only has another title', () => {
    const { tabs, told } = world();
    const id = doneId(tabs.open(widgets('a'), { how: 'new' }));
    told.mockClear();
    tabs.markAttention(id, 'warning');
    expect(told).not.toHaveBeenCalled();
  });
});
