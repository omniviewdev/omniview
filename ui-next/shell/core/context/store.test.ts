import { describe, expect, it, vi } from 'vitest';
import type { SubjectV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { boot, cloudPage } from '../tabs/testing';
import { createTabContextStore, type TabParts } from './store';

// The per-tab store: what a page says it is focused on and what is selected in it, for each open tab. Never saved. It keeps nothing for a tab that is not open.

const subject = (id: string, label?: string, incarnation?: string): SubjectV1 => ({
  kind: 'resource',
  route: { connection: 'c1' },
  reference: { address: { provider: 'widgets', authority: 'acme', type: 'gadgets', scope: [], id }, ...(incarnation === undefined ? {} : { incarnation }) },
  ...(label === undefined ? {} : { label }),
});

function world() {
  const h = boot();
  const [a, b] = h.openAll(['instances', 'volumes']);
  const store = createTabContextStore();
  const stop = store.attach(h.store);
  const listener = vi.fn();
  store.subscribe(listener);
  return { h, a: a ?? '', b: b ?? '', store, stop, listener };
}

describe('the per-tab store', () => {
  it('holds a tab\'s focus and selection, and answers the same object until they change', () => {
    const { a, store } = world();
    store.set(a, { focus: subject('g-1', 'Gadget one'), selection: { count: 2, subjects: [subject('g-1'), subject('g-2')] } });

    const held = store.get(a);
    expect(held?.focus).toEqual(subject('g-1', 'Gadget one'));
    expect(held?.selection?.count).toBe(2);
    expect(held?.selection?.subjects).toHaveLength(2);
    expect(store.get(a)).toBe(held);
    expect(store.get('nobody')).toBeUndefined();
  });

  it('keeps each tab\'s parts apart', () => {
    const { a, b, store } = world();
    store.set(a, { focus: subject('g-1') });
    store.set(b, { focus: subject('g-2') });

    expect(store.get(a)?.focus).toEqual(subject('g-1'));
    expect(store.get(b)?.focus).toEqual(subject('g-2'));
    store.set(a, {});
    expect(store.get(a)).toBeUndefined();
    expect(store.get(b)?.focus).toEqual(subject('g-2'));
  });

  it('notifies nobody for an equal set, even when the value is a new object with another label', () => {
    const { a, store, listener } = world();
    store.set(a, { focus: subject('g-1', 'Gadget one'), selection: { count: 1, subjects: [subject('g-1', 'Gadget one')] } });
    expect(listener).toHaveBeenCalledTimes(1);
    const held = store.get(a);

    store.set(a, { focus: subject('g-1', 'Gadget one'), selection: { count: 1, subjects: [subject('g-1', 'Gadget one')] } });
    expect(listener).toHaveBeenCalledTimes(1);
    expect(store.get(a)).toBe(held);

    // A label is display text and is held, so a new one is a change.
    store.set(a, { focus: subject('g-1', 'Renamed'), selection: held?.selection ?? { count: 0, subjects: [] } });
    expect(listener).toHaveBeenCalledTimes(2);

    // Setting nothing for a tab that holds nothing is not a change.
    store.set(a, {});
    store.set(a, {});
    expect(listener).toHaveBeenCalledTimes(3);
  });

  it('notifies for a change of a subject, an incarnation, a count and a cleared selection', () => {
    const { a, store, listener } = world();
    store.set(a, { focus: subject('g-1', undefined, 'uid-1') });
    store.set(a, { focus: subject('g-1', undefined, 'uid-2') });
    store.set(a, { focus: subject('g-2', undefined, 'uid-2') });
    store.set(a, { focus: subject('g-2', undefined, 'uid-2'), selection: { count: 5, subjects: [subject('g-2')] } });
    store.set(a, { focus: subject('g-2', undefined, 'uid-2'), selection: { count: 6, subjects: [subject('g-2')] } });
    store.set(a, { focus: subject('g-2', undefined, 'uid-2') });
    expect(listener).toHaveBeenCalledTimes(6);
  });

  it('holds no selection that is cleared: a count of nothing and no subjects is no selection', () => {
    const { a, store } = world();
    store.set(a, { selection: { count: 0, subjects: [] } });
    expect(store.get(a)).toBeUndefined();
  });

  it('drops the parts of a tab that closes, and notifies once', () => {
    const { a, b, h, store, listener } = world();
    store.set(a, { focus: subject('g-1') });
    store.set(b, { focus: subject('g-2') });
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

  it('keeps the parts of a tab that moves, navigates or is shown and hidden', () => {
    const { a, b, h, store, listener } = world();
    store.set(a, { focus: subject('g-1') });
    listener.mockClear();

    h.store.reorder(a, 0);
    h.store.activate(b);
    h.store.activate(a);
    h.store.navigate(a, cloudPage('instances', { item: 'i-2' }));
    expect(store.get(a)?.focus).toEqual(subject('g-1'));
    expect(listener).not.toHaveBeenCalled();
  });

  it('keeps nothing for a tab that is not open, and holds nothing for a tab that was closed and comes back', () => {
    const { a, h, store } = world();
    store.set('never-opened', { focus: subject('g-1') });
    expect(store.get('never-opened')).toBeUndefined();

    store.set(a, { focus: subject('g-1') });
    h.store.close(a);
    // A page's effect that runs after its tab closed writes nothing.
    store.set(a, { focus: subject('g-1') });
    expect(store.get(a)).toBeUndefined();

    h.store.reopen();
    expect(h.state().tabs[a]).toBeDefined();
    expect(store.get(a)).toBeUndefined();
  });

  it('holds nothing before it is attached and nothing after the stop of its attach', () => {
    const h = boot();
    const [a] = h.openAll(['instances']);
    const store = createTabContextStore();
    store.set(a ?? '', { focus: subject('g-1') });
    expect(store.get(a ?? '')).toBeUndefined();

    const stop = store.attach(h.store);
    store.set(a ?? '', { focus: subject('g-1') });
    expect(store.get(a ?? '')?.focus).toBeDefined();
    const listener = vi.fn();
    store.subscribe(listener);

    stop();
    expect(store.get(a ?? '')).toBeUndefined();
    expect(listener).toHaveBeenCalledTimes(1);
    store.set(a ?? '', { focus: subject('g-1') });
    expect(store.get(a ?? '')).toBeUndefined();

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
    store.set(a ?? '', { focus: subject('g-1') });

    const stopSecond = store.attach(second.store);
    expect(store.get(a ?? '')).toBeUndefined();
    store.set(b ?? '', { focus: subject('g-2') });
    expect(store.get(b ?? '')).toBeDefined();

    // The stop of the earlier attach does not stop the later one.
    stopFirst();
    expect(store.get(b ?? '')).toBeDefined();
    stopSecond();
    expect(store.get(b ?? '')).toBeUndefined();
  });

  it('stops notifying a listener that unsubscribed, and every other one still hears', () => {
    const { a, store, listener } = world();
    const other = vi.fn();
    const stop = store.subscribe(other);
    stop();
    store.set(a, { focus: subject('g-1') });

    expect(other).not.toHaveBeenCalled();
    expect(listener).toHaveBeenCalledTimes(1);
  });
});

describe('what a page writes is bounded and read as data, once', () => {
  const route = { connection: 'c1' };
  const address = (id: string) => ({ provider: 'widgets', authority: 'acme', type: 'gadgets', scope: [], id });

  it('holds a copy: a page that changes the object it gave changes nothing held', () => {
    const { a, store } = world();
    const given = { kind: 'resource', route: { connection: 'c1' }, reference: { address: address('g-1') }, label: 'Gadget one' };
    store.set(a, { focus: given as SubjectV1 });
    given.label = 'Changed';
    given.route.connection = 'c2';

    expect(store.get(a)?.focus).toEqual({ kind: 'resource', route, reference: { address: address('g-1') }, label: 'Gadget one' });
    expect(Object.isFrozen(store.get(a))).toBe(true);
  });

  it('cuts a label at 120 units and holds at most 20 selection subjects of a count that stays whole', () => {
    const { a, store } = world();
    const many = Array.from({ length: 30 }, (_, at) => subject(`g-${at}`, 'x'.repeat(200)));
    store.set(a, { focus: subject('g-1', 'y'.repeat(130)), selection: { count: 30, subjects: many } });

    expect(store.get(a)?.focus?.label).toBe('y'.repeat(120));
    expect(store.get(a)?.selection?.count).toBe(30);
    expect(store.get(a)?.selection?.subjects).toHaveLength(20);
    expect(store.get(a)?.selection?.subjects[0]).toEqual(subject('g-0', 'x'.repeat(120)));
  });

  it('reads at most 20 entries of a selection, not all of a very long one', () => {
    const { a, store } = world();
    let reads = 0;
    const subjects = new Array<SubjectV1>(1_000_000);
    const hook = (at: number) =>
      Object.defineProperty(subjects, at, {
        get: () => {
          reads += 1;
          return subject(`g-${at}`);
        },
        enumerable: true,
      });
    for (let at = 0; at < 25; at += 1) {
      hook(at);
    }

    // Entries read through an accessor are refused, so none counts; what matters is that the walk is bounded.
    store.set(a, { selection: { count: 1_000_000, subjects } });
    expect(reads).toBe(0);
    expect(store.get(a)?.selection?.subjects ?? []).toHaveLength(0);
  });

  it('refuses a focus that is not a subject, a subject of two arms, an accessor and a throwing proxy, and does not throw', () => {
    const { a, store } = world();
    const trap = () => {
      throw new Error('trap');
    };

    let calls = 0;
    const hooked = { kind: 'connection', route };
    Object.defineProperty(hooked, 'label', { get: () => (calls += 1, 'Hooked'), enumerable: true });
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
        store.set(a, { focus: focus as SubjectV1 });
      }).not.toThrow();
      expect(store.get(a)).toBeUndefined();
    }

    expect(calls).toBe(0);
  });

  it('refuses a selection whose count is not a whole number, is below its subjects, or whose parts are not a record', () => {
    const { a, store } = world();
    const one = subject('g-1');
    for (const selection of [{ count: -1, subjects: [] }, { count: 1.5, subjects: [one] }, { count: Number.NaN, subjects: [] }, { count: 0, subjects: [one] }, { count: 1, subjects: 'g-1' }, { count: 'one', subjects: [one] }, 'selected', { subjects: [one] }]) {
      store.set(a, { selection: selection as unknown as TabParts['selection'] });
      expect(store.get(a), JSON.stringify(selection)).toBeUndefined();
    }
  });

  it('ignores parts it does not know, and a parts object that is not one', () => {
    const { a, store } = world();
    const extra: Record<string, unknown> = { focus: subject('g-1'), hover: subject('g-2'), time: 5 };
    store.set(a, extra);
    expect(Object.keys(store.get(a) ?? {})).toEqual(['focus']);

    store.set(a, null as unknown as TabParts);
    store.set(a, 'focus' as unknown as TabParts);
    expect(store.get(a)).toBeUndefined();
  });
});
