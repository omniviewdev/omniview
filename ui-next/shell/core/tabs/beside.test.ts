import { describe, expect, it } from 'vitest';
import { restoreTabs, serialise } from './persist';
import { checkInvariants } from './state';
import { areaWorld, boot, doneId, hostPage, stackPage, tabOf, type Harness } from './testing';
import type { Json, Route, TabId } from './types';

// A browser with pins: what a person presses opens in the tab on screen. A pinned tab keeps its page and an edited one its text: what is pressed there opens in one tab beside it, used again.

const EU = { connection: 'eu' };
const US = { connection: 'us' };
const at = (name: string, params: Readonly<Record<string, Json>> = {}) =>
  stackPage(name, { ...EU, ...params });

/** `services` with another `filter` is the same page; `editor` keeps its page over a filter too, so its text stays. */
const start = () =>
  boot({
    home: false,
    world: areaWorld(),
    samePage: (a, b) =>
      a.kind === undefined &&
      b.kind === undefined &&
      a.plugin === b.plugin &&
      a.contribution === b.contribution &&
      a.params.connection === b.params.connection &&
      a.params.name === b.params.name,
    keepsPage: (from, to) =>
      (from.location.route as Route).contribution === 'editor' &&
      (to.route as Route).contribution === 'editor',
  });
const page = (h: Harness, id: TabId | null = h.active()) =>
  id === null ? null : (tabOf(h, id).location.route as Route).contribution;
const pages = (h: Harness) => h.ids().map((id) => page(h, id));
const sound = (h: Harness) => {
  expect(checkInvariants(h.state())).toEqual([]);
};

describe('a press in an ordinary tab', () => {
  it('opens in the tab on screen, whatever other tab shows the page', () => {
    const h = start();
    const one = h.open(at('nodes'));
    const two = h.open(at('queues'), { how: 'new' });
    h.store.activate(one);
    expect(h.store.open(at('queues'))).toMatchObject({ id: one, change: 'navigated' });
    expect(h.ids()).toEqual([one, two]);
    h.store.back();
    expect(page(h)).toBe('nodes');
    sound(h);
  });

  it('does nothing to the page that is on screen but ask it to show what was named', () => {
    const h = start();
    const one = h.open(at('queues'));
    const before = tabOf(h, one).history;
    expect(h.store.open(at('queues'))).toMatchObject({ id: one, change: 'activated' });
    expect(tabOf(h, one).history).toBe(before);
  });

  it('opens a page of another connection there: in the tab that has it, else in a new one after the last of that connection', () => {
    const h = start();
    const us1 = h.open(stackPage('queues', US));
    const eu = h.open(at('queues'));
    const us2 = h.open(stackPage('nodes', US));
    expect(h.ids()).toEqual([us1, us2, eu]);
    h.store.activate(eu);
    expect(h.open(stackPage('queues', US))).toBe(us1);
    expect(h.ids()).toHaveLength(3);
    sound(h);
  });

  it('puts a new tab after the last one of its connection, in front or behind', () => {
    const h = start();
    const [a, us, b] = [
      h.open(at('queues')),
      h.open(stackPage('queues', US)),
      h.open(at('nodes'), { how: 'new' }),
    ];
    expect(h.ids()).toEqual([a, b, us]);
    h.store.activate(a);
    const c = h.open(at('jobs'), { how: 'background' });
    expect(h.ids()).toEqual([a, b, c, us]);
    expect(h.active()).toBe(a);
  });
});

describe('a pinned tab', () => {
  const pinned = () => {
    const h = start();
    const pin = h.open(at('service', { name: 'checkout' }));
    h.store.pin(pin);
    return { h, pin };
  };

  it('keeps its page: five presses from it leave one more tab, the first after the pins', () => {
    const { h, pin } = pinned();
    const plain = h.open(at('plain'), { how: 'new' });
    const before = tabOf(h, pin);
    let beside: TabId | undefined;
    for (const name of ['queues', 'nodes', 'jobs', 'queues', 'volumes']) {
      h.store.activate(pin);
      const id = h.open(at(name));
      expect(id).not.toBe(pin);
      beside ??= id;
      expect(id).toBe(beside);
      expect(h.ids()).toEqual([pin, beside, plain]);
      expect(h.active()).toBe(beside);
      expect(tabOf(h, pin)).toBe(before);
      sound(h);
    }

    // An ordinary tab that stood after the pins was never taken.
    expect(page(h, plain)).toBe('plain');
    h.store.back(beside);
    expect(page(h, beside)).toBe('queues');
    // In the tab beside it, presses stay in it.
    h.open(at('x'));
    expect(h.ids()).toHaveLength(3);
  });

  it('goes on in its own page for a filter, and back over it', () => {
    const { h, pin } = pinned();
    expect(h.store.open(at('service', { name: 'checkout', filter: 'a' }))).toMatchObject({
      id: pin,
      change: 'navigated',
    });
    expect(h.store.back()).toMatchObject({ id: pin });
    expect(tabOf(h, pin).location.route).toEqual(at('service', { name: 'checkout' }).route);
    expect(h.store.canForward()).toBe(true);
    expect(h.ids()).toEqual([pin]);
  });

  it('shares one tab beside all the pins of a connection, and has one for each connection', () => {
    const { h, pin } = pinned();
    const other = h.open(at('jobs'), { how: 'new' });
    h.store.pin(other);
    const beside = h.open(at('queues'));
    h.store.activate(pin);
    expect(h.open(at('nodes'))).toBe(beside);
    const us = h.open(stackPage('queues', US));
    h.store.pin(us);
    const besideUs = h.open(stackPage('nodes', US));
    expect(besideUs).not.toBe(beside);
    expect(h.ids()).toHaveLength(5);
    sound(h);
  });

  it.each<[string, (h: Harness, beside: TabId) => void]>([
    ['pinned', (h, beside) => h.store.pin(beside)],
    ['moved by hand', (h, beside) => h.store.reorder(beside, 5)],
    ['edited', (h, beside) => h.store.setUnsaved(beside, true)],
  ])('makes a new tab beside it once the one it had is %s', (_what, does) => {
    const { h, pin } = pinned();
    h.open(at('plain'), { how: 'new' });
    h.store.activate(pin);
    const beside = h.open(at('queues'));
    does(h, beside);
    h.store.activate(pin);
    const next = h.open(at('nodes'));
    expect(next).not.toBe(beside);
    expect(page(h, beside)).toBe('queues');
    h.store.activate(pin);
    expect(h.open(at('jobs'))).toBe(next);
    sound(h);
  });

  it('opens the page before it beside it for Back, as it was left, and stays with its own history', () => {
    const h = start();
    const pin = h.open(at('queues'));
    h.store.setPageState(pin, { scroll: { top: 40 } });
    h.store.open(at('service', { name: 'checkout' }));
    h.store.pin(pin);
    const before = tabOf(h, pin);
    expect(h.store.canBack()).toBe(true);
    const beside = doneId(h.store.back());
    expect(beside).not.toBe(pin);
    expect(page(h, beside)).toBe('queues');
    expect(tabOf(h, beside).pageState).toEqual({ scroll: { top: 40 } });
    expect(tabOf(h, pin)).toBe(before);
    expect(h.store.canForward(pin)).toBe(false);
    sound(h);
  });

  it('is asked nothing by a page that moves itself, and lets it', () => {
    const { h, pin } = pinned();
    h.store.navigate(pin, at('service', { name: 'checkout', part: 'logs' }), { byPage: true });
    h.store.replace(pin, at('service', { name: 'checkout', part: 'events' }).route);
    expect(tabOf(h, pin).location.route).toMatchObject({ params: { part: 'events' } });
    expect(tabOf(h, pin).flags.pinned).toBe(true);
    expect(h.ids()).toHaveLength(1);
  });

  it('makes the page of a pin that is told to go somewhere open beside it, behind where the pin is not on screen', () => {
    const { h, pin } = pinned();
    const us = h.open(stackPage('queues', US));
    const beside = doneId(h.store.navigate(pin, at('queues')));
    expect(beside).not.toBe(pin);
    expect(h.active()).toBe(us);
    expect(doneId(h.store.navigate(pin, at('nodes')))).toBe(beside);
    expect(h.active()).toBe(us);
    sound(h);
  });
});

describe('a tab with an unsaved edit', () => {
  it.each(['setUnsaved', 'setHolding', 'setKeeping'] as const)(
    'stays the same tab with its page (%s): the press opens right of it, in one tab used again, and nothing is asked',
    (says) => {
      const h = start();
      const edited = h.open(at('service', { name: 'checkout' }));
      const after = h.open(at('plain'), { how: 'new' });
      h.store.activate(edited);
      h.store[says](edited, true);
      const before = tabOf(h, edited);
      const beside = h.open(at('queues'));
      expect(h.ids()).toEqual([edited, beside, after]);
      expect(tabOf(h, edited)).toBe(before);
      h.store.activate(edited);
      expect(h.open(at('nodes'))).toBe(beside);
      h.store.activate(edited);
      expect(doneId(h.store.navigate(edited, at('jobs')))).toBe(beside);
      expect(tabOf(h, edited)).toBe(before);
      expect(h.ids()).toHaveLength(3);
      sound(h);

      // Saved, it is an ordinary tab again.
      h.store[says](edited, false);
      h.store.activate(edited);
      expect(h.open(at('queues'))).toBe(edited);
      // A close asks, as before.
      h.store[says](edited, true);
      expect(h.store.close(edited)).toMatchObject({ status: 'confirm', action: 'close' });
    },
  );

  it('goes on over a filter only where its page stays drawn, with its mark', () => {
    const h = start();
    const editor = h.open(at('editor'));
    h.store.setUnsaved(editor, true);
    expect(h.open(at('editor', { filter: 'a' }))).toBe(editor);
    expect(tabOf(h, editor).flags.unsaved).toBe(true);

    const list = h.open(at('services'), { how: 'new' });
    h.store.setUnsaved(list, true);
    expect(h.open(at('services', { filter: 'a' }))).not.toBe(list);
    expect(tabOf(h, list).flags.unsaved).toBe(true);
  });

  it('has a tab of its own beside it, apart from the one beside the pins', () => {
    const h = start();
    const pin = h.open(at('service', { name: 'checkout' }));
    h.store.pin(pin);
    const byPin = h.open(at('queues'));
    h.store.setUnsaved(byPin, true);
    const byEdit = h.open(at('nodes'));
    expect(h.ids()).toEqual([pin, byPin, byEdit]);
    h.store.activate(pin);
    const byPin2 = h.open(at('jobs'));
    expect(h.ids()).toEqual([pin, byPin2, byPin, byEdit]);
    h.store.activate(byPin);
    expect(h.open(at('queues', { x: 1 }))).toBe(byEdit);
    sound(h);
  });

  it('opens Back beside it, and lets a step between the entries its page made itself', () => {
    const h = start();
    const tab = h.open(at('queues'));
    h.open(at('editor'));
    h.store.navigate(tab, at('editor', { part: 'logs' }), { byPage: true });
    h.store.setHolding(tab, true);
    expect(h.store.back()).toMatchObject({ status: 'done', id: tab });
    expect(tabOf(h, tab).flags.holding).toBe(true);
    const beside = doneId(h.store.back());
    expect(beside).not.toBe(tab);
    expect(page(h, beside)).toBe('queues');
  });

  it('keeps a singleton with an edit where it is: it is shown, and its page is asked for the rest', () => {
    const h = start();
    const settings = h.open(hostPage('settings'));
    h.store.setUnsaved(settings, true);
    h.open(at('queues'));
    expect(h.store.open(hostPage('settings', { section: 'keys' }))).toMatchObject({
      status: 'done',
      id: settings,
      change: 'activated',
    });
    expect(tabOf(h, settings).flags.unsaved).toBe(true);
    expect(tabOf(h, settings).reveal?.route.params).toEqual({ section: 'keys' });
  });
});

describe('a press that is answered late', () => {
  it('finds a tab that was pinned, or edited, meanwhile', () => {
    for (const does of ['pin', 'setUnsaved'] as const) {
      const h = start();
      const tab = h.open(at('queues'));
      const { active, activeVisit } = h.state();
      const follow = { tab: active!, moves: tabOf(h, tab).moves, visit: activeVisit };
      h.store[does](tab, true);
      const opened = h.open(at('nodes'), { follow });
      expect(opened).not.toBe(tab);
      expect(page(h, tab)).toBe('queues');
    }
  });
});

describe('the empty tab', () => {
  it('is filled by the next press, and Back does not lead to it', () => {
    const h = start();
    h.open(at('service', { name: 'checkout' }));
    const empty = h.open(at('new'), { how: 'new' });
    expect(h.open(at('queues'))).toBe(empty);
    expect(h.store.canBack()).toBe(false);
    expect(h.open(at('nodes'))).toBe(empty);
    expect(pages(h)).toEqual(['service', 'nodes']);
    h.store.back();
    expect(page(h)).toBe('queues');
    expect(h.store.canBack()).toBe(false);
  });

  it('is not kept among the closed tabs', () => {
    const h = start();
    h.open(at('queues'));
    h.open(at('new'), { how: 'new' });
    h.store.close();
    expect(h.state().closed).toEqual([]);
  });
});

describe('a saved window', () => {
  const again = (saved: unknown) => {
    const read = restoreTabs(saved, { contributions: areaWorld().contributions });
    if (!read.ok) {
      throw new Error(read.reason);
    }

    return read;
  };

  it('comes back with its pins and the tab beside them, which is used again', () => {
    const h = start();
    const pin = h.open(at('service', { name: 'checkout' }));
    h.store.pin(pin);
    const beside = h.open(at('queues'));
    const read = again(JSON.parse(JSON.stringify(serialise(h.state()))));
    expect(read.repaired).toBe(false);
    const next = boot({ home: false, world: areaWorld(), initial: read.state });
    next.store.activate(pin);
    expect(next.open(at('nodes'))).toBe(beside);
  });

  it('comes back from 0.38 with a preview as an ordinary tab: the same tabs, order and pins', () => {
    const tab = (id: string, name: string, over: Readonly<Record<string, unknown>> = {}) => ({
      id,
      route: at(name).route,
      pinned: false,
      preview: false,
      ...over,
    });
    const read = again({
      version: 3,
      active: 'c',
      recent: ['c', 'a'],
      tabs: [
        tab('a', 'queues', { pinned: true }),
        tab('b', 'nodes'),
        tab('c', 'jobs', { preview: true }),
      ],
    });
    expect(read.repaired).toBe(false);
    expect(read.state.order).toEqual(['a', 'b', 'c']);
    expect(read.state.active).toBe('c');
    expect(read.state.tabs.a?.flags.pinned).toBe(true);
  });

  it('keeps one tab beside the pins of a connection, whatever the document says', () => {
    const tab = (id: string, over: Readonly<Record<string, unknown>>) => ({
      id,
      route: at(id).route,
      ...over,
    });
    const read = again({
      version: 3,
      active: 'a',
      recent: ['a'],
      tabs: [
        tab('a', { pinned: true, beside: 'pins' }),
        tab('b', { beside: 'pins' }),
        tab('c', { beside: 'pins' }),
        tab('d', { beside: 'b' }),
      ],
    });
    expect(['a', 'b', 'c', 'd'].map((id) => read.state.tabs[id]?.beside)).toEqual([
      undefined,
      'pins',
      undefined,
      undefined,
    ]);
    expect(checkInvariants(read.state)).toEqual([]);
  });

  it('gives a tab that is reopened, or came from another window, no such place', () => {
    const h = start();
    const pin = h.open(at('service', { name: 'checkout' }));
    h.store.pin(pin);
    const beside = h.open(at('queues'));
    h.store.close(beside);
    expect(tabOf(h, doneId(h.store.reopen())).beside).toBeUndefined();
  });
});
