import { describe, expect, it } from 'vitest';
import { restoreTabs, serialise } from './persist';
import { checkInvariants } from './state';
import {
  areaWorld,
  boot,
  doneId,
  hostPage,
  stackPage,
  tabOf,
  type Harness,
  type World,
} from './testing';
import type { TabId } from './types';

// Closing stays in the area of the tab: it never shows a page of another connection, a close of many never reaches one, and the last page of a connection leaves the window in it, with no page.

const EU = { connection: 'eu' };
const US = { connection: 'us' };
const start = (world: World = areaWorld()) => boot({ home: false, world });
const add = (h: Harness, at: Readonly<Record<string, string>>, name = 'services'): TabId =>
  h.open(stackPage(name, { ...at }), { how: 'new' });
const sound = (h: Harness) => {
  expect(checkInvariants(h.state())).toEqual([]);
};

describe('closing a tab of a connection', () => {
  it('names the connection of every tab that is left once the window stands in one with no page', () => {
    const h = start();
    const [eu1, us1] = [add(h, EU), add(h, US, 'volumes')];
    const named = () => h.store.selectors.identity(h.state(), us1)?.qualifier;
    h.store.activate(eu1);
    expect(named()).toBe('');
    h.store.close();
    expect(named()).toMatch(/^us\b/);
    h.store.activate(us1);
    expect(named()).toBe('');
  });

  it('shows the next one of the connection, then none, and then does nothing', () => {
    const h = start();
    const [eu1, us1, eu2] = [add(h, EU), add(h, US), add(h, EU, 'volumes')];
    h.store.activate(us1);
    h.store.activate(eu1);

    expect(h.store.close()).toMatchObject({ status: 'done', active: eu2 });
    expect(h.active()).toBe(eu2);
    expect(h.store.close()).toMatchObject({ status: 'done', active: null });
    expect(h.active()).toBeNull();
    expect(h.state().left).toEqual(stackPage('volumes', EU).route);
    expect(h.ids()).toEqual([us1]);
    sound(h);

    const before = h.state();
    expect(h.store.close().status).toBe('refused');
    expect(h.state()).toBe(before);
  });

  it('shows the one before it where none is after it', () => {
    const h = start();
    const eu1 = add(h, EU);
    add(h, US);
    add(h, EU, 'volumes');
    h.store.close();
    expect(h.active()).toBe(eu1);
  });

  it('keeps the drawn page of another connection, with the text in it, while no page is on screen', () => {
    const h = start();
    const us = add(h, US);
    h.store.setHolding(us, true);
    add(h, EU);
    h.store.close();
    expect(h.active()).toBeNull();
    expect(h.state().mounted).toEqual([us]);
    expect(tabOf(h, us).flags.holding).toBe(true);
    expect(h.state().recent).toEqual([us]);
    sound(h);
    h.store.activate(us);
    expect(h.state().left).toBeUndefined();
    sound(h);
  });

  it('is left with the first tab that opens there: one, in the connection of the empty page', () => {
    const h = start();
    const us = add(h, US);
    add(h, EU);
    h.store.close();
    // As an entry of the sidebar does: it names no connection.
    const eu = h.open(stackPage('volumes'));
    expect(tabOf(h, eu).location.route).toEqual(stackPage('volumes', EU).route);
    expect(h.ids()).toEqual([us, eu]);
    expect(h.state().left).toBeUndefined();
    sound(h);
  });

  it('is not left for a page of another connection that opens behind, and is for one of its own', () => {
    const h = start();
    add(h, EU);
    h.store.close();
    const pressed = { tab: '', moves: 0, visit: -1 };
    h.open(stackPage('services', US), { follow: pressed });
    expect(h.active()).toBeNull();
    expect(h.state().left).toBeDefined();
    sound(h);
    const eu = h.open(stackPage('services', EU), { how: 'background' });
    expect(h.active()).toBe(eu);
    sound(h);
  });

  it('brings back the newest closed tab of the connection, and the newest of all where none is named', () => {
    const h = start();
    const us = add(h, US);
    const eu = add(h, EU);
    const area = h.store.areaOf(eu);
    h.store.close(eu);
    h.store.close(us);
    expect(h.store.canReopen({ area })).toEqual({ ok: true });
    expect(doneId(h.store.reopen({ area }))).toBe(eu);
    expect(h.store.canReopen({ area }).ok).toBe(false);
    expect(h.store.reopen({ area })).toMatchObject({ status: 'refused' });
    expect(doneId(h.store.reopen())).toBe(us);
  });
});

describe('closing many', () => {
  it('reaches the tabs of the connection of the tab it was asked on, and no other', () => {
    const h = start();
    const [us1, eu1, eu2, us2, eu3] = [
      add(h, US),
      add(h, EU),
      add(h, EU, 'a'),
      add(h, US, 'b'),
      add(h, EU, 'c'),
    ];
    // A new tab stands with the others of its connection; a person put this one between.
    h.store.reorder(us2, 3);
    expect(h.store.inArea(eu2)).toEqual([eu1, eu2, eu3]);
    h.store.closeMany('left', eu2);
    expect(h.ids()).toEqual([us1, eu2, us2, eu3]);
    h.store.closeMany('right', eu2);
    expect(h.ids()).toEqual([us1, eu2, us2]);
    h.store.closeMany('others', us1);
    expect(h.ids()).toEqual([us1, eu2]);
    h.store.closeMany('unpinned', eu2);
    expect(h.ids()).toEqual([us1]);
    sound(h);
  });

  it('closes all of a connection, the pinned too, and asks once about what is unsaved', () => {
    const h = start();
    const [eu1, us, eu2] = [add(h, EU), add(h, US), add(h, EU, 'a')];
    h.store.pin(eu1);
    h.store.setUnsaved(eu2, true);
    h.store.setUnsaved(us, true);
    expect(h.store.closeMany('area', eu1)).toEqual({
      status: 'confirm',
      action: 'close',
      tabs: [eu2],
    });
    h.store.closeMany('area', eu1, { confirmed: true });
    expect(h.ids()).toEqual([us]);
    expect(h.active()).toBeNull();
    expect(tabOf(h, us).flags.unsaved).toBe(true);
    sound(h);
  });
});

describe('closing a page of no connection', () => {
  it('leads to the open Home tab, and opens one where none is open', () => {
    const h = start();
    const home = h.open(hostPage('home'));
    const all = h.open(stackPage('overview'), { how: 'new' });
    add(h, US);
    h.store.activate(all);
    h.store.close();
    expect(h.active()).toBe(home);

    const again = h.open(stackPage('overview'), { how: 'new' });
    h.store.close(home);
    expect(h.active()).toBe(again);
    h.store.close();
    expect(tabOf(h, h.current()).location.route).toEqual(
      hostPage('home').route && { plugin: 'host', contribution: 'home', params: {} },
    );
    expect(h.state().left).toBeUndefined();
    sound(h);
  });

  it('leads from Home to the tab used last, and to the empty window with none', () => {
    const h = start();
    const us = add(h, US);
    add(h, EU);
    h.store.activate(us);
    const home = h.open(hostPage('home'), { how: 'new' });
    h.store.close(home);
    expect(h.active()).toBe(us);

    const alone = start();
    alone.open(hostPage('home'));
    alone.store.close();
    expect(alone.ids()).toEqual([]);
    expect(alone.state().left).toBeUndefined();
    sound(alone);
  });
});

describe('closing a page that says no area', () => {
  it('leads Home while tabs of a connection are open, and to the empty window with none', () => {
    const h = start();
    const waiting = h.open(stackPage('services'));
    add(h, US);
    h.store.activate(waiting);
    h.store.close();
    expect(h.store.areaOf(h.current())).toBe('home');

    const alone = start();
    alone.open(stackPage('services'));
    alone.store.close();
    expect(alone.ids()).toEqual([]);
    expect(alone.state().left).toBeUndefined();
  });
});

describe('a window that is left with no page of a connection', () => {
  const emptied = () => {
    const h = start();
    const us = add(h, US);
    add(h, EU);
    h.store.close();
    return { h, us };
  };
  const again = (saved: unknown) =>
    restoreTabs(saved, { contributions: areaWorld().contributions });

  it('comes back so, with no tab of another connection on screen', () => {
    const { h, us } = emptied();
    const read = again(JSON.parse(JSON.stringify(serialise(h.state()))));
    expect(read).toMatchObject({
      ok: true,
      repaired: false,
      state: { active: null, order: [us], recent: [us], mounted: [], left: h.state().left },
    });
  });

  it('comes back so with no tab at all', () => {
    const h = start();
    add(h, EU);
    h.store.close();
    const read = again(serialise(h.state()));
    expect(read).toMatchObject({ ok: true, state: { active: null, order: [], started: true } });
    expect(read.ok && read.state.left).toEqual(stackPage('services', EU).route);
  });

  it.each([
    ['none (0.38 writes none)', undefined],
    ['a damaged one', { plugin: 7 }],
    ['nonsense', 'eu'],
  ])('comes back with nothing chosen where the saved place is %s', (_what, left) => {
    const { h, us } = emptied();
    const read = again({ ...serialise(h.state()), left });
    expect(read).toMatchObject({ ok: true, state: { active: null, order: [us] } });
    expect(read.ok && read.state.left).toBeUndefined();
  });

  it('is not where a tab is on screen, whatever the document says', () => {
    const { h, us } = emptied();
    const read = again({ ...serialise(h.state()), active: us });
    expect(read.ok && read.state).toMatchObject({ active: us });
    expect(read.ok && read.state.left).toBeUndefined();
  });
});
