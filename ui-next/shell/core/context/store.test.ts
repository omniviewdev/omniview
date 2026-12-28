import { describe, expect, it, vi } from 'vitest';
import type { SubjectV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { boot, cloudPage } from '../tabs/testing';
import { createTabContextStore, type TabParts } from './store';

// The per-tab store: what a page says it is focused on and what is selected in it, for each open tab. Never saved. It keeps nothing for a tab that is not open, and it is bound to the page instance: a page writes with the instance it was drawn for
// (`instance(tab, location)`), and an instance that the tab has left (it navigated, reloaded, closed, or the id came back with a reopen) writes nothing.

const subject = (id: string, label?: string, incarnation?: string): SubjectV1 => ({
  kind: 'resource',
  route: { connection: 'c1' },
  reference: {
    address: { provider: 'widgets', authority: 'acme', type: 'gadgets', scope: [], id },
    ...(incarnation === undefined ? {} : { incarnation }),
  },
  ...(label === undefined ? {} : { label }),
});

function world() {
  const h = boot();
  const [a, b] = h.openAll(['instances', 'volumes']);
  const store = createTabContextStore();
  const stop = store.attach(h.store);
  const listener = vi.fn();
  store.subscribe(listener);
  /** The instance of the page the tab is at now. */
  const at = (tab: string) => {
    const location = h.state().tabs[tab]?.location;
    return location === undefined ? undefined : store.instance(tab, location);
  };

  /** A write from the page the tab is at now. */
  const put = (tab: string, parts: TabParts) => {
    const page = at(tab);
    if (page === undefined) {
      throw new Error(`${tab} has no page`);
    }

    store.set(page, parts);
  };

  return { h, a: a ?? '', b: b ?? '', store, stop, listener, at, put };
}

/** An array that counts the descriptors read of it, by index and for `length`. */
function counted<T>(target: T[]) {
  const reads: Array<string | symbol> = [];
  const proxy = new Proxy(target, {
    getOwnPropertyDescriptor: (held, key) => {
      reads.push(key);
      return Reflect.getOwnPropertyDescriptor(held, key);
    },
  });
  return {
    proxy,
    reads,
    indexes: () => reads.filter((key) => typeof key === 'string' && /^\d+$/.test(key)).length,
    lengths: () => reads.filter((key) => key === 'length').length,
  };
}

describe('the per-tab store', () => {
  it("holds a tab's focus and selection, and answers the same object until they change", () => {
    const { a, store, put } = world();
    put(a, {
      focus: subject('g-1', 'Gadget one'),
      selection: { count: 2, subjects: [subject('g-1'), subject('g-2')] },
    });

    const held = store.get(a);
    expect(held?.focus).toEqual(subject('g-1', 'Gadget one'));
    expect(held?.selection?.count).toBe(2);
    expect(held?.selection?.subjects).toHaveLength(2);
    expect(store.get(a)).toBe(held);
    expect(store.get('nobody')).toBeUndefined();
  });

  it("keeps each tab's parts apart", () => {
    const { a, b, store, put } = world();
    put(a, { focus: subject('g-1') });
    put(b, { focus: subject('g-2') });

    expect(store.get(a)?.focus).toEqual(subject('g-1'));
    expect(store.get(b)?.focus).toEqual(subject('g-2'));
    put(a, {});
    expect(store.get(a)).toBeUndefined();
    expect(store.get(b)?.focus).toEqual(subject('g-2'));
  });

  it('notifies nobody for an equal set, even when the value is a new object', () => {
    const { a, store, listener, put } = world();
    put(a, {
      focus: subject('g-1', 'Gadget one'),
      selection: { count: 1, subjects: [subject('g-1', 'Gadget one')] },
    });
    expect(listener).toHaveBeenCalledTimes(1);
    const held = store.get(a);

    put(a, {
      focus: subject('g-1', 'Gadget one'),
      selection: { count: 1, subjects: [subject('g-1', 'Gadget one')] },
    });
    expect(listener).toHaveBeenCalledTimes(1);
    expect(store.get(a)).toBe(held);

    // A label is display text and is held, so a new one is a change.
    put(a, {
      focus: subject('g-1', 'Renamed'),
      selection: held?.selection ?? { count: 0, subjects: [] },
    });
    expect(listener).toHaveBeenCalledTimes(2);

    // Setting nothing for a tab that holds nothing is not a change.
    put(a, {});
    put(a, {});
    expect(listener).toHaveBeenCalledTimes(3);
  });

  it('notifies for a change of a subject, an incarnation, a count and a cleared selection', () => {
    const { a, listener, put } = world();
    put(a, { focus: subject('g-1', undefined, 'uid-1') });
    put(a, { focus: subject('g-1', undefined, 'uid-2') });
    put(a, { focus: subject('g-2', undefined, 'uid-2') });
    put(a, {
      focus: subject('g-2', undefined, 'uid-2'),
      selection: { count: 5, subjects: [subject('g-2')] },
    });
    put(a, {
      focus: subject('g-2', undefined, 'uid-2'),
      selection: { count: 6, subjects: [subject('g-2')] },
    });
    put(a, { focus: subject('g-2', undefined, 'uid-2') });
    expect(listener).toHaveBeenCalledTimes(6);
  });

  it('holds beside a selection the scope it was read in: the same selection read in another scope is a change, and a scope with no selection is held for nothing', () => {
    const { a, store, listener, put } = world();
    const selection = { count: 1, subjects: [subject('g-1')] };
    put(a, { selection, selectionScope: 'north' });
    expect(store.get(a)?.selectionScope).toBe('north');
    put(a, { selection, selectionScope: 'north' });
    expect(listener).toHaveBeenCalledTimes(1);
    put(a, { selection, selectionScope: 'south' });
    expect(listener).toHaveBeenCalledTimes(2);
    expect(store.get(a)?.selectionScope).toBe('south');
    // A selection bound to what is not text, or to more than the store holds, could not be matched to a page: it is not held.
    put(a, { focus: subject('g-1'), selection, selectionScope: 7 as unknown as string });
    expect(store.get(a)).toEqual({ focus: subject('g-1') });
    put(a, { focus: subject('g-1'), selection, selectionScope: 'x'.repeat(5000) });
    expect(store.get(a)).toEqual({ focus: subject('g-1') });
    put(a, { focus: subject('g-1'), selectionScope: 'north' });
    expect(store.get(a)).not.toHaveProperty('selectionScope');
  });

  it('holds no selection that is cleared: a count of nothing and no subjects is no selection', () => {
    const { a, store, put } = world();
    put(a, { selection: { count: 0, subjects: [] } });
    expect(store.get(a)).toBeUndefined();
  });

  it('drops the parts of a tab that closes, and notifies once', () => {
    const { a, b, h, store, listener, put } = world();
    put(a, { focus: subject('g-1') });
    put(b, { focus: subject('g-2') });
    listener.mockClear();

    h.store.close(a);
    expect(store.get(a)).toBeUndefined();
    expect(store.get(b)?.focus).toEqual(subject('g-2'));
    expect(listener).toHaveBeenCalledTimes(1);

    // A tab closed with nothing held is not a change.
    h.store.close(b);
    expect(listener).toHaveBeenCalledTimes(2);
    h.store.close(h.ids()[0] ?? '');
    expect(listener).toHaveBeenCalledTimes(2);
  });
});

describe('the parts belong to the page instance', () => {
  it('keeps the parts of a tab that moves, is shown and hidden, or changes what is not identity (a sub-tab)', () => {
    const { a, b, h, store, listener, put } = world();
    put(a, { focus: subject('g-1') });
    const page = store.instance(a, h.state().tabs[a].location);
    listener.mockClear();

    h.store.reorder(a, 0);
    h.store.activate(b);
    h.store.activate(a);
    // The same place, another sub-tab: the route changes, the key does not.
    h.store.replace(a, { plugin: 'cloud', contribution: 'instances', params: { tab: 'events' } });
    expect(h.state().tabs[a].location.route).toMatchObject({ params: { tab: 'events' } });

    expect(store.get(a)?.focus).toEqual(subject('g-1'));
    expect(listener).not.toHaveBeenCalled();
    // The page that was drawn for that place still writes.
    expect(page).toBeDefined();
    store.set(page!, { focus: subject('g-2') });
    expect(store.get(a)?.focus).toEqual(subject('g-2'));
  });

  it('drops the parts of a tab that navigates to another place, and notifies once', () => {
    const { a, h, store, listener, put } = world();
    put(a, { focus: subject('g-1'), selection: { count: 1, subjects: [subject('g-1')] } });
    listener.mockClear();

    h.store.navigate(a, cloudPage('instances', { item: 'i-2' }));
    expect(store.get(a)).toBeUndefined();
    expect(listener).toHaveBeenCalledTimes(1);

    // The next navigation, with nothing held, is no change.
    h.store.navigate(a, cloudPage('instances', { item: 'i-3' }));
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it('drops the parts of a tab that reloads: the page is drawn again', () => {
    const { a, h, store, listener, put } = world();
    put(a, { focus: subject('g-1') });
    listener.mockClear();

    h.store.reload(a);
    expect(store.get(a)).toBeUndefined();
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it('refuses a write from a page instance the tab has left, and gives the new page its own', () => {
    const { a, h, store, listener, at } = world();
    const first = h.state().tabs[a].location;
    const held = at(a)!;
    store.set(held, { focus: subject('g-1') });

    h.store.navigate(a, cloudPage('instances', { item: 'i-2' }));
    listener.mockClear();
    // A page that was held while the tab moved on writes late: nothing is held for it, and nothing for the page the tab is at.
    store.set(held, { focus: subject('late') });
    expect(store.get(a)).toBeUndefined();
    expect(listener).not.toHaveBeenCalled();
    // It cannot get an instance for a place the tab has left.
    expect(store.instance(a, first)).toBeUndefined();

    const next = at(a)!;
    expect(next).not.toBe(held);
    store.set(next, { focus: subject('g-2') });
    expect(store.get(a)?.focus).toEqual(subject('g-2'));
    store.set(held, { focus: subject('late') });
    expect(store.get(a)?.focus).toEqual(subject('g-2'));

    // Back is a new page instance, too.
    h.store.reload(a);
    store.set(next, { focus: subject('after-reload') });
    expect(store.get(a)).toBeUndefined();
  });

  it('answers the same instance for the same page, and none for a place the tab is not at', () => {
    const { a, b, h, store, at } = world();

    expect(at(a)).toBe(at(a));
    expect(at(a)).not.toBe(at(b));
    expect(store.instance(a, h.state().tabs[b].location)).toBeUndefined();
    expect(store.instance('never-opened', h.state().tabs[a].location)).toBeUndefined();
  });

  it('keeps nothing for a closed tab, and a reopened tab that comes back with its id holds nothing and cannot be written to by its old page', () => {
    const { a, h, store, at } = world();
    const old = at(a)!;
    store.set(old, { focus: subject('g-1') });
    const location = h.state().tabs[a].location;
    h.store.close(a);

    // A page's effect that runs after its tab closed writes nothing.
    store.set(old, { focus: subject('g-1') });
    expect(store.get(a)).toBeUndefined();
    expect(store.instance(a, location)).toBeUndefined();

    h.store.reopen();
    expect(h.state().tabs[a]).toBeDefined();
    expect(h.state().tabs[a]?.location.key).toBe(location.key);
    expect(h.state().tabs[a]?.location.generation).toBe(location.generation);
    expect(store.get(a)).toBeUndefined();

    // The place is the same, and so is the id; the page is not the same page.
    store.set(old, { focus: subject('late') });
    expect(store.get(a)).toBeUndefined();
    const fresh = at(a)!;
    expect(fresh).not.toBe(old);
    store.set(fresh, { focus: subject('g-3') });
    expect(store.get(a)?.focus).toEqual(subject('g-3'));
  });

  it('refuses a write that was admitted while the tab left the page it was written for', () => {
    const { a, h, store, at } = world();
    const page = at(a)!;
    // A hostile focus whose own trap moves the tab while it is read.
    const hostile = new Proxy(subject('g-1'), {
      getOwnPropertyDescriptor: (held, key) => {
        h.store.navigate(a, cloudPage('instances', { item: 'i-9' }));
        return Reflect.getOwnPropertyDescriptor(held, key);
      },
    });

    store.set(page, { focus: hostile });
    expect(store.get(a)).toBeUndefined();
  });

  it('holds nothing before it is attached and nothing after the stop of its attach', () => {
    const h = boot();
    const [a] = h.openAll(['instances']);
    const location = h.state().tabs[a ?? ''].location;
    const store = createTabContextStore();
    expect(store.instance(a ?? '', location)).toBeUndefined();

    const stop = store.attach(h.store);
    const page = store.instance(a ?? '', location)!;
    store.set(page, { focus: subject('g-1') });
    expect(store.get(a ?? '')?.focus).toBeDefined();
    const listener = vi.fn();
    store.subscribe(listener);

    stop();
    expect(store.get(a ?? '')).toBeUndefined();
    expect(listener).toHaveBeenCalledTimes(1);
    store.set(page, { focus: subject('g-1') });
    expect(store.get(a ?? '')).toBeUndefined();
    expect(store.instance(a ?? '', location)).toBeUndefined();

    // The tabs store no longer reaches it: closing a tab notifies nobody.
    h.store.close(a ?? '');
    expect(listener).toHaveBeenCalledTimes(1);
    stop();
  });

  it('listens to one tabs store at a time: a new attach stops the earlier one and drops what it held', () => {
    const first = boot();
    const second = boot();
    const [a] = first.openAll(['instances']);
    const [b] = second.openAll(['volumes']);
    const store = createTabContextStore();
    const stopFirst = store.attach(first.store);
    const pageA = store.instance(a ?? '', first.state().tabs[a ?? ''].location)!;
    store.set(pageA, { focus: subject('g-1') });

    const stopSecond = store.attach(second.store);
    expect(store.get(a ?? '')).toBeUndefined();
    store.set(pageA, { focus: subject('g-1') });
    expect(store.get(a ?? '')).toBeUndefined();
    const pageB = store.instance(b ?? '', second.state().tabs[b ?? ''].location)!;
    store.set(pageB, { focus: subject('g-2') });
    expect(store.get(b ?? '')).toBeDefined();

    // The stop of the earlier attach does not stop the later one.
    stopFirst();
    expect(store.get(b ?? '')).toBeDefined();
    stopSecond();
    expect(store.get(b ?? '')).toBeUndefined();
  });

  it('stops notifying a listener that unsubscribed, and every other one still hears', () => {
    const { a, store, listener, put } = world();
    const other = vi.fn();
    const stop = store.subscribe(other);
    stop();
    put(a, { focus: subject('g-1') });

    expect(other).not.toHaveBeenCalled();
    expect(listener).toHaveBeenCalledTimes(1);
  });
});

describe('what a page writes is bounded and read as data, once', () => {
  const route = { connection: 'c1' };
  const address = (id: string) => ({
    provider: 'widgets',
    authority: 'acme',
    type: 'gadgets',
    scope: [],
    id,
  });

  it('holds a copy: a page that changes the object it gave changes nothing held', () => {
    const { a, store, put } = world();
    const given = {
      kind: 'resource',
      route: { connection: 'c1' },
      reference: { address: address('g-1') },
      label: 'Gadget one',
    };
    put(a, { focus: given as SubjectV1 });
    given.label = 'Changed';
    given.route.connection = 'c2';

    expect(store.get(a)?.focus).toEqual({
      kind: 'resource',
      route,
      reference: { address: address('g-1') },
      label: 'Gadget one',
    });
    expect(Object.isFrozen(store.get(a))).toBe(true);
  });

  it('cuts a label at 120 units and holds at most 20 selection subjects of a count that stays whole', () => {
    const { a, store, put } = world();
    const many = Array.from({ length: 30 }, (_, at) => subject(`g-${at}`, 'x'.repeat(200)));
    put(a, { focus: subject('g-1', 'y'.repeat(130)), selection: { count: 30, subjects: many } });

    expect(store.get(a)?.focus?.label).toBe('y'.repeat(120));
    expect(store.get(a)?.selection?.count).toBe(30);
    expect(store.get(a)?.selection?.subjects).toHaveLength(20);
    expect(store.get(a)?.selection?.subjects[0]).toEqual(subject('g-0', 'x'.repeat(120)));
  });

  it('looks at no more than 20 places of a selection of a million, and reads its length once', () => {
    const { a, store, put } = world();
    const subjects = new Array<SubjectV1>(1_000_000);
    for (let at = 0; at < 25; at += 1) {
      subjects[at] = subject(`g-${at}`);
    }

    const probe = counted(subjects);
    put(a, { selection: { count: 1_000_000, subjects: probe.proxy } });

    expect(probe.indexes()).toBeLessThanOrEqual(20);
    expect(probe.lengths()).toBe(1);
    expect(store.get(a)?.selection?.subjects).toHaveLength(20);
  });

  it('refuses a selection whose list is longer than its count, before it cuts the list', () => {
    const { a, store, put } = world();
    const subjects = Array.from({ length: 25 }, (_, at) => subject(`g-${at}`));

    put(a, { selection: { count: 22, subjects } });
    expect(store.get(a)).toBeUndefined();
    put(a, { selection: { count: 25, subjects } });
    expect(store.get(a)?.selection?.count).toBe(25);
  });

  it('refuses a focus that is not a subject, a subject of two arms, an accessor and a throwing proxy, and does not throw', () => {
    const { a, store, put } = world();
    const trap = () => {
      throw new Error('trap');
    };

    let calls = 0;
    const hooked = { kind: 'connection', route };
    Object.defineProperty(hooked, 'label', {
      get: () => ((calls += 1), 'Hooked'),
      enumerable: true,
    });
    const refused: unknown[] = [
      'g-1',
      { kind: 'connection', route, reference: { address: address('g-1') } },
      { kind: 'bogus', route },
      hooked,
      new Proxy({}, { getOwnPropertyDescriptor: trap, get: trap, has: trap }),
      Object.create({ kind: 'connection', route }),
    ];
    for (const focus of refused) {
      expect(() => {
        put(a, { focus: focus as SubjectV1 });
      }).not.toThrow();
      expect(store.get(a)).toBeUndefined();
    }

    expect(calls).toBe(0);
  });

  it('contains a parts object, a selection and a list that throw when they are read, and a revoked proxy', () => {
    const { a, store, put } = world();
    const trap = () => {
      throw new Error('trap');
    };

    const revoked = Proxy.revocable([], {});
    revoked.revoke();
    const lengthThrows = new Proxy([subject('g-1')], { getOwnPropertyDescriptor: trap });
    const negative = new Proxy([subject('g-1')], {
      getOwnPropertyDescriptor: (held, key) =>
        key === 'length'
          ? { value: -1, writable: true, enumerable: false, configurable: false }
          : Reflect.getOwnPropertyDescriptor(held, key),
    });
    const hostile: unknown[] = [
      new Proxy({}, { getOwnPropertyDescriptor: trap, get: trap, has: trap, ownKeys: trap }),
      { selection: new Proxy({}, { getOwnPropertyDescriptor: trap, get: trap, has: trap }) },
      { selection: { count: 1, subjects: lengthThrows } },
      { selection: { count: 1, subjects: negative } },
      { selection: { count: 1, subjects: revoked.proxy } },
      { focus: revoked.proxy },
    ];
    for (const parts of hostile) {
      expect(() => {
        put(a, parts as TabParts);
      }).not.toThrow();
      expect(store.get(a)).toBeUndefined();
    }
  });

  it('refuses a selection whose count is not a whole number, is below its subjects, or whose parts are not a record', () => {
    const { a, store, put } = world();
    const one = subject('g-1');
    for (const selection of [
      { count: -1, subjects: [] },
      { count: 1.5, subjects: [one] },
      { count: Number.NaN, subjects: [] },
      { count: 0, subjects: [one] },
      { count: 1, subjects: 'g-1' },
      { count: 'one', subjects: [one] },
      'selected',
      { subjects: [one] },
    ]) {
      put(a, { selection: selection as unknown as TabParts['selection'] });
      expect(store.get(a), JSON.stringify(selection)).toBeUndefined();
    }
  });

  it('ignores parts it does not know, and a parts object that is not one', () => {
    const { a, store, put } = world();
    const extra: Record<string, unknown> = {
      focus: subject('g-1'),
      hover: subject('g-2'),
      time: 5,
    };
    put(a, extra);
    expect(Object.keys(store.get(a) ?? {})).toEqual(['focus']);

    put(a, null as unknown as TabParts);
    put(a, 'focus' as unknown as TabParts);
    expect(store.get(a)).toBeUndefined();
  });
});
