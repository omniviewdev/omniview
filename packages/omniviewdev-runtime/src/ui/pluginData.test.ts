import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

type Told = { readonly data: unknown };
const host = vi.hoisted(() => ({
  snapshot: vi.fn(),
  swap: vi.fn(),
  on: vi.fn(),
  reconnect: vi.fn(),
}));
vi.mock(
  '../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/data/servicewrapper',
  () => ({ GetSnapshot: host.snapshot, CompareAndSwap: host.swap }),
);
vi.mock('@wailsio/runtime', () => ({ Events: { On: host.on } }));
vi.mock('../eventsReconnect', () => ({ onEventsReconnect: host.reconnect }));
import { pluginData, type PluginData } from './pluginData';

// The host's store as the accessor sees it: a value and the revision of its bytes ('' while nothing is stored), the compare-and-swap that refuses a stale revision, and the events it tells.
const LIMIT = 512 * 1024;
let keys = 0;
let stored: { value: unknown; revision: string };
let revisions = 0;
let told: Array<(event: Told) => void>;
let reconnected: Array<() => void>;
const offEvent = vi.fn();
const offReconnect = vi.fn();
const write = (value: unknown): void => {
  stored = { value, revision: `r${String(++revisions)}` };
};
const tell = (data: unknown): void => told.forEach((listener) => listener({ data }));
/** A store for a key nobody else of the file uses: the accessor keeps one for each plugin and key for the life of the page. */
const store = () => pluginData({ pluginID: 'acme', key: `pins-${String(++keys)}` });
const settled = async (target: PluginData, phase: string) =>
  vi.waitFor(() => expect(target.getSnapshot().phase).toBe(phase));
type Answer = { value: unknown; revision: string };
/** Lets every promise that can settle without time passing settle: the clock is the test's own (fake), so there is nothing to wait for. */
const tick = async () => vi.advanceTimersByTimeAsync(0);

beforeEach(() => {
  vi.useFakeTimers();
  revisions = 0;
  stored = { value: null, revision: '' };
  told = [];
  reconnected = [];
  host.snapshot.mockReset().mockImplementation(async () => ({ ...stored }));
  host.swap
    .mockReset()
    .mockImplementation(async (_plugin: string, _key: string, revision: string, value: unknown) => {
      if (revision !== stored.revision) return false;
      write(value);
      return true;
    });
  host.on.mockReset().mockImplementation((_name: string, listener: (event: Told) => void) => {
    told.push(listener);
    return offEvent;
  });
  host.reconnect.mockReset().mockImplementation((listener: () => void) => {
    reconnected.push(listener);
    return offReconnect;
  });
  offEvent.mockReset();
  offReconnect.mockReset();
});
afterEach(() => {
  vi.useRealTimers();
});

describe('pluginData', () => {
  it('reads when the first subscriber arrives, once for all of them, and is one store for each plugin and key', async () => {
    const first = store();
    const again = pluginData({ pluginID: 'acme', key: `pins-${String(keys)}` });
    expect(again).toBe(first);
    expect(pluginData({ pluginID: 'acme', key: 'other' })).not.toBe(first);
    expect(pluginData({ pluginID: 'beta', key: `pins-${String(keys)}` })).not.toBe(first);
    expect(first.getSnapshot()).toEqual({ phase: 'loading', value: undefined, revision: '' });
    expect(host.snapshot).not.toHaveBeenCalled();

    write({ pins: ['a'] });
    const listener = vi.fn();
    const stop = first.subscribe(listener);
    const stopSecond = first.subscribe(vi.fn());
    await settled(first, 'ready');
    expect(host.snapshot).toHaveBeenCalledExactlyOnceWith('acme', `pins-${String(keys)}`);
    expect(first.getSnapshot()).toEqual({ phase: 'ready', value: { pins: ['a'] }, revision: 'r1' });
    // A read that finds what the store holds changes nothing and tells nobody.
    const held = first.getSnapshot();
    await first.refresh();
    expect(first.getSnapshot()).toBe(held);
    expect(listener).toHaveBeenCalledTimes(1);
    stop();
    stopSecond();
  });

  it('says a key nobody wrote is absent: no value and no revision, and a value written as JSON null has a revision', async () => {
    const empty = store();
    const stop = empty.subscribe(vi.fn());
    await settled(empty, 'ready');
    expect(empty.getSnapshot()).toEqual({ phase: 'ready', value: undefined, revision: '' });
    expect(await empty.swap('', null)).toEqual({ kind: 'swapped' });
    expect(empty.getSnapshot()).toEqual({ phase: 'ready', value: null, revision: 'r1' });
    stop();
  });

  it('swaps on the revision it is given, then holds what the host holds, and never rejects: a failure of the host is an answer', async () => {
    const target = store();
    const stop = target.subscribe(vi.fn());
    await settled(target, 'ready');
    expect(await target.swap('', { count: 1 })).toEqual({ kind: 'swapped' });
    expect(host.swap).toHaveBeenCalledExactlyOnceWith('acme', `pins-${String(keys)}`, '', {
      count: 1,
    });
    expect(target.getSnapshot()).toEqual({ phase: 'ready', value: { count: 1 }, revision: 'r1' });

    // A write that failed half way: the host answers an error and holds the value all the same, and the store says what the host holds.
    const failure = new Error('the host could not finish');
    host.swap.mockImplementationOnce(async () => {
      write({ count: 2 });
      throw failure;
    });
    expect(await target.swap('r1', { count: 3 })).toEqual({ kind: 'failed', error: failure });
    expect(target.getSnapshot()).toEqual({ phase: 'ready', value: { count: 2 }, revision: 'r2' });
    stop();
  });

  it('reads again before it answers a conflict, so that a retry is made on what another window wrote', async () => {
    const target = store();
    const stop = target.subscribe(vi.fn());
    await settled(target, 'ready');
    expect(await target.swap('', 1)).toEqual({ kind: 'swapped' });
    write(5);
    const answer = await target.swap('r1', 2);
    expect(answer).toEqual({ kind: 'conflict' });
    expect(target.getSnapshot()).toEqual({ phase: 'ready', value: 5, revision: 'r2' });
    expect(await target.swap(target.getSnapshot().revision, 6)).toEqual({ kind: 'swapped' });
    expect(stored.value).toBe(6);
    stop();
  });

  it('refuses a value that is not JSON or is over 512 KiB of UTF-8 before the host is asked, and sends one of exactly 512 KiB', async () => {
    const target = store();
    const stop = target.subscribe(vi.fn());
    await settled(target, 'ready');
    const cyclic: Record<string, unknown> = {};
    cyclic.self = cyclic;
    for (const value of [undefined, cyclic, 1n]) {
      expect(await target.swap('', value), String(value)).toEqual({
        kind: 'refused',
        reason: 'not-json',
      });
    }

    // The text of a string is two quotes and its characters: this one is one byte over, and the next is the same in characters and over in bytes.
    for (const value of ['x'.repeat(LIMIT - 1), 'é'.repeat(LIMIT / 2)]) {
      expect(await target.swap('', value)).toEqual({ kind: 'refused', reason: 'too-large' });
    }

    expect(host.swap).not.toHaveBeenCalled();
    expect(await target.swap('', 'x'.repeat(LIMIT - 2))).toEqual({ kind: 'swapped' });
    stop();
  });

  it('listens before it first reads, reads again when the host tells of its key and when the events connection comes back, hears nothing of another key, and lets go with its last subscriber', async () => {
    const target = store();
    const listener = vi.fn();
    const stop = target.subscribe(listener);
    await settled(target, 'ready');
    expect(host.on).toHaveBeenCalledExactlyOnceWith('plugin/data/changed', expect.any(Function));
    expect(host.reconnect).toHaveBeenCalledOnce();
    expect(host.on.mock.invocationCallOrder[0]).toBeLessThan(
      host.snapshot.mock.invocationCallOrder[0]!,
    );

    write('from another window');
    for (const data of [
      { pluginID: 'acme', key: 'other' },
      { pluginID: 'beta', key: `pins-${String(keys)}` },
      null,
      undefined,
      'acme',
      {},
    ])
      tell(data);
    await Promise.resolve();
    expect(host.snapshot).toHaveBeenCalledOnce();
    tell({ pluginID: 'acme', key: `pins-${String(keys)}` });
    await vi.waitFor(() => expect(target.getSnapshot().value).toBe('from another window'));
    expect(host.snapshot).toHaveBeenCalledTimes(2);

    write('while the connection was down');
    reconnected.forEach((reconnect) => reconnect());
    await vi.waitFor(() =>
      expect(target.getSnapshot().value).toBe('while the connection was down'),
    );
    expect(host.snapshot).toHaveBeenCalledTimes(3);
    expect(listener).toHaveBeenCalledTimes(3);

    stop();
    expect([offEvent.mock.calls.length, offReconnect.mock.calls.length]).toEqual([1, 1]);
    const later = target.subscribe(vi.fn());
    await vi.waitFor(() => expect(host.snapshot).toHaveBeenCalledTimes(4));
    expect([host.on.mock.calls.length, host.reconnect.mock.calls.length]).toEqual([2, 2]);
    later();
  });

  it('says the read failed and keeps what it last had, and recovers on the next read', async () => {
    const target = store();
    host.snapshot.mockRejectedValueOnce(new Error('unreadable'));
    const stop = target.subscribe(vi.fn());
    await settled(target, 'error');
    expect(target.getSnapshot()).toEqual({ phase: 'error', value: undefined, revision: '' });

    write(['kept']);
    await target.refresh();
    expect(target.getSnapshot()).toEqual({ phase: 'ready', value: ['kept'], revision: 'r1' });
    host.snapshot.mockRejectedValueOnce(new Error('unreadable again'));
    await expect(target.refresh()).resolves.toBeUndefined();
    expect(target.getSnapshot()).toEqual({ phase: 'error', value: ['kept'], revision: 'r1' });
    stop();
  });

  it('reads one at a time: what is told while a read is out costs one more read, and an answer that was late never replaces a newer one', async () => {
    const target = store();
    const first = Promise.withResolvers<{ value: unknown; revision: string }>();
    host.snapshot.mockImplementationOnce(async () => first.promise);
    const stop = target.subscribe(vi.fn());
    await vi.waitFor(() => expect(host.snapshot).toHaveBeenCalledOnce());
    write('newer');
    for (let count = 0; count < 3; count += 1)
      tell({ pluginID: 'acme', key: `pins-${String(keys)}` });
    first.resolve({ value: 'older', revision: 'r0' });
    await vi.waitFor(() => expect(target.getSnapshot().revision).toBe('r1'));
    expect(host.snapshot).toHaveBeenCalledTimes(2);
    expect(target.getSnapshot()).toEqual({ phase: 'ready', value: 'newer', revision: 'r1' });
    stop();
  });

  it('sends the revision the caller read and no other: a caller that is behind gets a conflict, and the key is not replaced', async () => {
    const target = store();
    const stop = target.subscribe(vi.fn());
    await settled(target, 'ready');
    write('first');
    await target.refresh();
    const behind = target.getSnapshot().revision;
    // The store has read what another window wrote, and the caller has not.
    write('another window');
    await target.refresh();
    expect(target.getSnapshot().revision).not.toBe(behind);
    expect(await target.swap(behind, 'mine')).toEqual({ kind: 'conflict' });
    expect(host.swap).toHaveBeenCalledExactlyOnceWith(
      'acme',
      `pins-${String(keys)}`,
      behind,
      'mine',
    );
    expect(stored.value).toBe('another window');
    stop();
  });

  it('answers a swap only after a read that started once the host had answered, even when a read was already out', async () => {
    const target = store();
    const out = Promise.withResolvers<Answer>();
    host.snapshot.mockImplementationOnce(async () => out.promise);
    const stop = target.subscribe(vi.fn());
    await tick();
    expect(host.snapshot).toHaveBeenCalledOnce();
    // The host answers the swap at once, and the swap asks for its read behind the one that is out.
    const swapping = target.swap('', 'mine');
    await tick();
    out.resolve({ value: null, revision: '' });
    expect(await swapping).toEqual({ kind: 'swapped' });
    expect(target.getSnapshot()).toEqual({ phase: 'ready', value: 'mine', revision: 'r1' });
    stop();
  });

  it('keeps listening while a subscriber remains: the first of two to leave does not stop the events', async () => {
    const target = store();
    const stopFirst = target.subscribe(vi.fn());
    const stopSecond = target.subscribe(vi.fn());
    await settled(target, 'ready');
    stopFirst();
    expect([offEvent.mock.calls.length, offReconnect.mock.calls.length]).toEqual([0, 0]);
    write('from another window');
    tell({ pluginID: 'acme', key: `pins-${String(keys)}` });
    await vi.waitFor(() => {
      expect(target.getSnapshot().value).toBe('from another window');
    });
    stopSecond();
    expect([offEvent.mock.calls.length, offReconnect.mock.calls.length]).toEqual([1, 1]);
  });

  it('contains a subscriber that throws: the others are still told, swap and refresh still resolve, and the error is reported where an event handler’s is', async () => {
    const target = store();
    let throwing = false;
    const other = vi.fn();
    const stop = target.subscribe(() => {
      if (throwing) {
        throw new Error('listener failed');
      }
    });
    const stopOther = target.subscribe(other);
    await settled(target, 'ready');
    const reported: Array<() => void> = [];
    vi.stubGlobal('queueMicrotask', (callback: () => void) => {
      reported.push(callback);
    });
    try {
      throwing = true;
      other.mockClear();
      expect(await target.swap('', 'mine')).toEqual({ kind: 'swapped' });
      expect(other).toHaveBeenCalledOnce();
      write('from another window');
      await expect(target.refresh()).resolves.toBeUndefined();
      expect(other).toHaveBeenCalledTimes(2);
      expect(reported).toHaveLength(2);
      expect(() => {
        reported[0]!();
      }).toThrow('listener failed');
    } finally {
      vi.unstubAllGlobals();
    }

    stop();
    stopOther();
  });

  it('answers a refresh with the first read that starts after the call, and never holds it behind the events that go on arriving', async () => {
    const target = store();
    const reads: Array<PromiseWithResolvers<Answer>> = [];
    host.snapshot.mockImplementation(async () => {
      const read = Promise.withResolvers<Answer>();
      reads.push(read);
      return read.promise;
    });
    const stop = target.subscribe(vi.fn());
    await tick();
    expect(reads).toHaveLength(1);
    // Asked while the first read is out: the second read answers it.
    const answered = vi.fn();
    void target.refresh().then(answered);
    reads[0]!.resolve({ value: 'a', revision: 'r1' });
    await tick();
    expect(reads).toHaveLength(2);
    // Told while the second read is out: a third is owed to that, and the refresh is not made to wait for it.
    tell({ pluginID: 'acme', key: `pins-${String(keys)}` });
    reads[1]!.resolve({ value: 'b', revision: 'r2' });
    await tick();
    expect(answered).toHaveBeenCalledOnce();
    expect(reads).toHaveLength(3);
    reads[2]!.resolve({ value: 'c', revision: 'r3' });
    await tick();
    expect(target.getSnapshot()).toEqual({ phase: 'ready', value: 'c', revision: 'r3' });
    stop();
  });

  it('gives up on a call the host does not answer within 10 s: a read is the error phase and a swap is failed, nothing waits behind it, and its late answer is dropped', async () => {
    vi.useFakeTimers();
    try {
      const target = store();
      const hung = Promise.withResolvers<Answer>();
      host.snapshot.mockImplementationOnce(async () => hung.promise);
      const phases: string[] = [];
      const stop = target.subscribe(() => {
        phases.push(target.getSnapshot().phase);
      });
      const asked = vi.fn();
      void target.refresh().then(asked);
      await vi.advanceTimersByTimeAsync(9_999);
      expect([target.getSnapshot().phase, asked.mock.calls.length]).toEqual(['loading', 0]);
      // The read that was out is given up, and the read that the refresh was waiting for goes out and answers.
      await vi.advanceTimersByTimeAsync(1);
      expect(phases).toEqual(['error', 'ready']);
      expect(asked).toHaveBeenCalledOnce();
      hung.resolve({ value: 'late', revision: 'r9' });
      await vi.advanceTimersByTimeAsync(0);
      expect(target.getSnapshot()).toEqual({ phase: 'ready', value: undefined, revision: '' });

      const never = Promise.withResolvers<boolean>();
      host.swap.mockImplementationOnce(async () => never.promise);
      const swapping = target.swap('', 'mine');
      await vi.advanceTimersByTimeAsync(10_000);
      expect(await swapping).toEqual({
        kind: 'failed',
        error: new Error('The host did not answer in time.'),
      });
      stop();
    } finally {
      vi.useRealTimers();
    }
  });
});
