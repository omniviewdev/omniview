import { describe, expect, it, vi } from 'vitest';
import { areaOfTab, connectionArea } from './area';
import { restoreTabs, serialise } from './persist';
import { checkInvariants } from './state';
import {
  boot,
  cloudPage,
  doneId,
  hostPage,
  makeWorld,
  stackPage,
  tabOf,
  type World,
} from './testing';
import type { Contributions, Route, TabId } from './types';

// A tab stays in its area: the connection its page is read in, the pages of its app that are read in none, or the window's own. Nothing that opens a page, and no step in a history, takes a tab of one area to a page of another.

const NORTH = { connection: 'north' };
const SOUTH = { connection: 'south' };

/** The fixture world, where `overview` of a plugin is read in no connection, and says which area a page is in as the plugin host does. */
function areas(): World {
  const world = makeWorld();
  const contributions: Contributions = {
    ...world.contributions,
    area: (route) => {
      if (route.kind === undefined && route.plugin === 'host') {
        const { plugin, connection } = route.params;
        return typeof plugin === 'string' && typeof connection === 'string'
          ? connectionArea(plugin, connection)
          : 'home';
      }

      const key = route.kind === undefined ? route.params.connection : route.connection;
      if (typeof key === 'string') {
        return connectionArea(route.plugin, key);
      }

      return route.kind === undefined && route.contribution === 'overview'
        ? `app:${route.plugin}`
        : undefined;
    },
  };
  return { ...world, contributions };
}

const bootAreas = () => boot({ home: false, world: areas() });
const connectionIn = (h: ReturnType<typeof boot>, id: TabId) =>
  (tabOf(h, id).location.route as Route).params.connection;

describe('a tab never changes its connection', () => {
  it('opens a tab for a link from a page that is read in no connection, where Back is off, and leaves that page', () => {
    const h = bootAreas();
    const all = h.open(stackPage('overview'));
    const north = h.open(stackPage('services', NORTH));

    expect(h.ids()).toEqual([all, north]);
    expect(tabOf(h, all).location.route.kind).toBeUndefined();
    expect((tabOf(h, all).location.route as Route).contribution).toBe('overview');
    expect(h.active()).toBe(north);
    expect(h.store.canBack(north)).toBe(false);
  });

  it.each(['here', 'smart'] as const)(
    'opens %s in another connection as a tab of its own, and shows it the second time',
    (how) => {
      const h = bootAreas();
      const north = h.open(stackPage('services', NORTH));
      const south = h.open(stackPage('services', SOUTH), { how });
      expect(h.ids()).toEqual([north, south]);
      h.store.activate(north);
      expect(h.store.open(stackPage('services', SOUTH), { how })).toMatchObject({
        id: south,
        change: 'activated',
      });
      expect(connectionIn(h, north)).toBe('north');
      expect(h.ids()).toHaveLength(2);
    },
  );

  it.each(['push', 'replace'] as const)(
    'makes a tab for a navigation (%s) into another connection, shows it the second time, and keeps what is typed in the tab that was asked',
    (history) => {
      const h = bootAreas();
      const north = h.open(stackPage('services', NORTH));
      h.store.setUnsaved(north, true);
      const before = tabOf(h, north);

      const south = doneId(h.store.navigate(north, stackPage('services', SOUTH), { history }));
      expect(south).not.toBe(north);
      expect(h.active()).toBe(south);
      expect(tabOf(h, north)).toBe(before);

      h.store.activate(north);
      expect(h.store.navigate(north, stackPage('services', SOUTH), { history })).toEqual({
        status: 'done',
        id: south,
      });
      expect(h.ids()).toEqual([north, south]);
      expect(checkInvariants(h.state())).toEqual([]);
    },
  );

  it('makes it behind for a tab that is not on screen, and leaves the screen', () => {
    const h = bootAreas();
    const north = h.open(stackPage('services', NORTH));
    const elsewhere = h.open(cloudPage('buckets'));
    const south = doneId(h.store.navigate(north, stackPage('services', SOUTH)));
    expect(h.active()).toBe(elsewhere);
    expect(h.state().recent).not.toContain(south);
    expect(connectionIn(h, north)).toBe('north');
  });

  it('refuses a page that would take its own tab to another connection', () => {
    const h = bootAreas();
    const north = h.open(stackPage('services', NORTH));
    const before = h.state();
    const south = stackPage('services', SOUTH);
    expect(h.store.navigate(north, south, { byPage: true })).toMatchObject({ status: 'refused' });
    expect(h.store.replace(north, south.route)).toMatchObject({ status: 'refused' });
    expect(h.state()).toBe(before);
  });

  it('fills the tab of a page that waits for a choice, once', () => {
    const h = bootAreas();
    const waiting = h.open(stackPage('services'));
    expect(h.store.navigate(waiting, stackPage('services', NORTH))).toEqual({
      status: 'done',
      id: waiting,
    });
    expect(h.ids()).toEqual([waiting]);

    // Back at the page that waited, the tab is the first connection's all the same.
    h.store.back(waiting);
    expect(connectionIn(h, waiting)).toBeUndefined();
    const south = doneId(h.store.navigate(waiting, stackPage('services', SOUTH)));
    expect(south).not.toBe(waiting);
  });

  it('holds two connections of one key in two plugins apart', () => {
    const h = bootAreas();
    const stack = h.open(stackPage('services', NORTH));
    const graph = h.open(hostPage('home', { plugin: 'stack', ...NORTH }), { how: 'new' });
    const other = h.open(hostPage('home', { plugin: 'cloud', ...NORTH }), { how: 'new' });
    const area = (id: TabId) => h.store.areaOf(id);
    expect(area(graph)).toBe(area(stack));
    expect(area(other)).not.toBe(area(stack));
    expect(connectionArea('a', 'b:c')).not.toBe(connectionArea('a:b', 'c'));
  });

  it('goes by the route alone where the host cannot say, and says that it failed', () => {
    const failing = vi.fn(() => {
      throw new Error('area');
    });
    const world = makeWorld();
    const h = boot({
      home: false,
      world: { ...world, contributions: { ...world.contributions, area: failing } },
    });
    const north = h.open(stackPage('services', NORTH));
    expect(doneId(h.store.navigate(north, stackPage('services', SOUTH)))).not.toBe(north);
    expect(h.errors[0]?.where).toBe('area() of stack');
  });
});

/** A tab as 0.38 could save it: a history that goes through several connections. */
const mixed = (entries: readonly Route[], index: number) => ({
  id: 'saved',
  route: entries[index],
  key: 'k',
  pinned: false,
  preview: false,
  history: { entries, index },
});
const page = (contribution: string, params: Route['params'] = {}): Route => ({
  plugin: 'stack',
  contribution,
  params,
});
const restored = (entries: readonly Route[], index: number, world = areas()) => {
  const result = restoreTabs(
    { version: 3, active: 'saved', recent: ['saved'], tabs: [mixed(entries, index)] },
    { contributions: world.contributions },
  );
  if (!result.ok) {
    throw new Error(result.reason);
  }

  return result.state;
};

describe('a tab that was saved with pages of several connections', () => {
  const eu1 = page('services', NORTH);
  const us = page('services', SOUTH);
  const eu2 = page('volumes', NORTH);

  it('comes back at its page, with the pages of its own connection in its history', () => {
    const state = restored([eu1, us, page('overview'), eu2, us], 3);
    expect(state.tabs.saved?.history).toEqual({ entries: [eu1, eu2], index: 1 });
    expect(checkInvariants(state)).toEqual([]);
  });

  it('keeps the pages of one connection alone where the page on screen says none yet, and never leads from one connection to another', () => {
    // The plugin has not loaded: the host cannot say what its first page is read in.
    const world = makeWorld();
    const state = restored([eu1, page('overview'), us], 1, world);
    expect(state.tabs.saved?.history).toEqual({ entries: [eu1, page('overview')], index: 1 });
  });

  it('is told the same when it is reopened from the closed tabs, and when it arrives from another window', () => {
    const h = bootAreas();
    const id = doneId(h.store.adopt(mixed([us, eu1, us, eu2], 3)));
    expect(tabOf(h, id).history).toEqual({ entries: [eu1, eu2], index: 1 });

    const state = h.state();
    const entry = { ...state.closed[0] };
    expect(entry).toEqual({});
    h.store.close(id);
    const closed = h.state().closed[0];
    const again = boot({
      home: false,
      world: areas(),
      initial: {
        ...h.state(),
        closed: [{ ...closed, history: { entries: [us, eu1, us, eu2], index: 3 } }],
      },
    });
    const back = doneId(again.store.reopen());
    expect(tabOf(again, back).history).toEqual({ entries: [eu1, eu2], index: 1 });
  });

  it('is left as it was when nothing in it is of another area', () => {
    const h = bootAreas();
    const id = h.open(stackPage('services', NORTH));
    h.store.navigate(id, stackPage('volumes', NORTH));
    const result = restoreTabs(serialise(h.state()), { contributions: areas().contributions });
    expect(result).toMatchObject({ ok: true, repaired: false });
  });
});

it('knows the area of a tab that waits by what its history names', () => {
  const h = bootAreas();
  const waiting = h.open(stackPage('services'));
  expect(h.store.areaOf(waiting)).toBeUndefined();
  h.store.navigate(waiting, stackPage('services', NORTH));
  h.store.back(waiting);
  expect(h.store.areaOf(waiting)).toBe(connectionArea('stack', 'north'));
  expect(areaOfTab({ area: () => undefined }, tabOf(h, waiting))).toBeUndefined();
});
