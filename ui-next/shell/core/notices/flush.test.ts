import { describe, expect, it } from 'vitest';
import { makeNotices } from './testing';
import { TIMING } from './types';

// One snapshot per flush. The store is the shape `useSyncExternalStore` wants: a
// snapshot that is always current, and a listener that is called at most once a frame, however many changes came in it. A change that is a no-op returns the same snapshot and tells nobody; what
// did not change is the same object, so a view that draws it can skip it.

const frame = TIMING.frame;

describe('the snapshot', () => {
  it('starts complete and empty, and is frozen plain data', () => {
    const { store } = makeNotices();
    const state = store.getSnapshot();
    expect(state).toEqual({
      version: 1,
      active: [],
      recent: [],
      counts: { all: 0, active: 0, attention: 0, unread: 0 },
      bell: {
        dot: '',
        unread: 0,
        errors: 0,
        warnings: 0,
        attention: 0,
        active: 0,
        label: 'Notifications',
      },
      activity: {
        count: 0,
        running: 0,
        queued: 0,
        paused: 0,
        worst: '',
        text: 'Activity',
        tooltip: 'Nothing is running',
        bar: undefined,
        cancel: undefined,
      },
      toasts: { items: [], paused: false, suspended: false },
      muted: [],
      undo: undefined,
    });
    expect(Object.isFrozen(state)).toBe(true);
    expect(Object.isFrozen(state.recent)).toBe(true);
  });

  it('is JSON, whatever happened: no function and no cycle', () => {
    const { store } = makeNotices();
    store.notify({
      title: 'Working',
      initiator: 'user',
      actions: [{ id: 'x', label: 'X', run: () => undefined }],
    });
    store.notify({
      title: 'A',
      actions: [{ id: 'go', route: { plugin: 'cloud', contribution: 'instances' } }],
    });
    store.mute('cloud');
    const text = JSON.stringify(store.getSnapshot());
    expect(typeof text).toBe('string');
    expect(text).not.toContain('function');
  });

  it('is the same object when nothing changed, and is current the moment a change is made, before anybody is told', () => {
    const { store } = makeNotices();
    const before = store.getSnapshot();
    expect(store.getSnapshot()).toBe(before);
    store.notify({ title: 'A' });
    expect(store.getSnapshot()).not.toBe(before);
    expect(store.getSnapshot().recent).toHaveLength(1);
  });

  it('keeps every part of it that did not change as the same object: a view skips what it already drew', () => {
    const { store } = makeNotices();
    const first = store.notify({ title: 'A' });
    const second = store.notify({ title: 'B' });
    const before = store.getSnapshot();
    store.read(first.id);
    const after = store.getSnapshot();
    expect(after.recent[1]).not.toBe(before.recent[1]);
    expect(after.recent[1]?.read).toBe(true);
    expect(after.recent[0]).toBe(before.recent[0]);
    expect(after.active).toBe(before.active);
    expect(after.activity).toBe(before.activity);
    expect(after.muted).toBe(before.muted);
    expect(after.toasts.items[0]).toBe(before.toasts.items[1]);
    expect(store.selectors.record(second.id)).toBe(before.recent[0]);
  });

  it('keeps the toasts of records that did not change as the same objects', () => {
    const { store } = makeNotices();
    store.notify({ title: 'A' });
    store.notify({ title: 'B' });
    const before = store.getSnapshot().toasts.items;
    store.mute('cloud');
    expect(store.getSnapshot().toasts.items).toBe(before);
  });

  it('offers one selector for each part, and each answers the same object while its part is the same', () => {
    const { store } = makeNotices();
    store.notify({ title: 'A' });
    const { selectors } = store;
    const state = store.getSnapshot();
    expect([
      selectors.toasts(),
      selectors.bell(),
      selectors.activity(),
      selectors.counts(),
      selectors.active(),
      selectors.recent(),
    ]).toEqual([
      state.toasts,
      state.bell,
      state.activity,
      state.counts,
      state.active,
      state.recent,
    ]);
    expect(selectors.record('n1')).toBe(state.recent[0]);
    expect(selectors.record('gone')).toBeUndefined();
    store.mute('cloud');
    expect(store.selectors.recent()).toBe(state.recent);
  });
});

describe('who is told, and when (one snapshot per frame)', () => {
  it('tells the first change at once, and the rest at the end of the frame, once, however many there were', async () => {
    const { store, clock } = makeNotices();
    let told = 0;
    store.subscribe(() => {
      told += 1;
    });
    for (let index = 0; index < 100; index += 1) {
      store.forSource(`p${String(index % 50)}`).notify({ title: `Notice ${String(index)}` });
    }

    expect(told).toBe(1);
    await clock.advance(frame - 1);
    expect(told).toBe(1);
    await clock.advance(1);
    expect(told).toBe(2);
    await clock.advance(10 * frame);
    expect(told).toBe(2);
    expect(store.getSnapshot().recent).toHaveLength(100);
  });

  it('builds one snapshot for what a frame brought, not one for each change', async () => {
    const { store, clock } = makeNotices();
    store.subscribe(() => undefined);
    const notice = { title: 'Connection lost', key: 'connection' };
    store.notify(notice);
    await clock.advance(frame);
    const before = store.stats().snapshots;
    for (let repeat = 0; repeat < 1000; repeat += 1) {
      store.notify(notice);
    }

    await clock.advance(frame);
    // The first change of a frame is told at once; the rest are one trailing flush.
    expect(store.stats().snapshots - before).toBeLessThanOrEqual(2);
    expect(store.getSnapshot().recent[0]?.count).toBe(1001);
  });

  it('tells nobody of a change that changed nothing', async () => {
    const { store, clock } = makeNotices();
    let told = 0;
    store.notify({ title: 'A' });
    await clock.advance(frame);
    store.subscribe(() => {
      told += 1;
    });
    store.readAll();
    expect(told).toBe(1);
    await clock.advance(frame);
    store.readAll();
    store.dismissToasts();
    store.hold('pointer', false);
    store.unmuteAll();
    store.refresh();
    await clock.advance(frame);
    expect(told).toBe(1);
  });

  it('is told once more only when the frame had something to say: nothing pending, nothing said', async () => {
    const { store, clock } = makeNotices();
    let told = 0;
    store.subscribe(() => {
      told += 1;
    });
    store.notify({ title: 'A' });
    await clock.advance(5 * frame);
    expect(told).toBe(1);
    expect(clock.pending()).toBeLessThanOrEqual(1);
  });

  it('flushes what is pending when asked', () => {
    const { store } = makeNotices();
    let told = 0;
    store.subscribe(() => {
      told += 1;
    });
    store.notify({ title: 'A' });
    store.notify({ title: 'B' });
    expect(told).toBe(1);
    store.flush();
    expect(told).toBe(2);
    store.flush();
    expect(told).toBe(2);
  });

  it('lets a listener unsubscribe, and one that was removed is not called for the change that removed it', () => {
    const { store } = makeNotices();
    const calls: string[] = [];
    let stopB = (): void => undefined;
    store.subscribe(() => {
      calls.push('a');
      stopB();
    });
    stopB = store.subscribe(() => {
      calls.push('b');
    });
    store.notify({ title: 'A' });
    expect(calls).toEqual(['a']);
  });

  it('lets a listener change the store: that is told in the next frame, never recursively', async () => {
    const { store, clock } = makeNotices();
    let told = 0;
    store.subscribe(() => {
      told += 1;
      if (told === 1) {
        store.notify({ title: 'Second' });
      }
    });
    store.notify({ title: 'First' });
    expect(told).toBe(1);
    await clock.advance(frame);
    expect(told).toBe(2);
    expect(store.getSnapshot().recent.map((record) => record.name)).toEqual(['Second', 'First']);
  });

  it('keeps a listener that throws from breaking the others or the model', () => {
    const { store, errors } = makeNotices();
    const calls: string[] = [];
    store.subscribe(() => {
      throw new Error('broken view');
    });
    store.subscribe(() => {
      calls.push('ok');
    });
    store.notify({ title: 'A' });
    expect(calls).toEqual(['ok']);
    expect(errors.some((entry) => entry.where.includes('listener'))).toBe(true);
  });

  it("tells a selector's listener only when what it selected changed, with the value before", async () => {
    const { store, clock } = makeNotices();
    const seen: Array<[string, string]> = [];
    store.subscribeTo(
      (state) => state.bell.dot,
      (value, previous) => {
        seen.push([previous, value]);
      },
    );
    store.notify({ title: 'A' });
    await clock.advance(frame);
    store.notify({ title: 'B' });
    await clock.advance(frame);
    store.notify({ title: 'C', severity: 'error' });
    await clock.advance(frame);
    store.readAll();
    expect(seen).toEqual([
      ['', 'info'],
      ['info', 'error'],
      ['error', ''],
    ]);
  });

  it('can be given its own equality', async () => {
    const { store, clock } = makeNotices();
    let told = 0;
    store.subscribeTo(
      (state) => state.recent.map((record) => record.id),
      () => {
        told += 1;
      },
      (a, b) => a.join() === b.join(),
    );
    store.notify({ title: 'A' });
    await clock.advance(frame);
    store.readAll();
    expect(told).toBe(1);
  });

  it('stops everything when it is disposed: no timer, no listener', async () => {
    const { store, clock } = makeNotices();
    let told = 0;
    store.subscribe(() => {
      told += 1;
    });
    store.notify({ title: 'A' });
    store.notify({ title: 'B' });
    store.mute('cloud');
    store.remove('n1');
    store.dispose();
    expect(clock.pending()).toBe(0);
    await clock.advance(10 * 60_000);
    expect(told).toBe(1);
  });
});
