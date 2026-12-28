import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  createWkPerfStore,
  PANEL_CLOSE,
  PANEL_OPEN,
  WATCH_INTERVAL_MS,
  type WkPerfHost,
} from './store';
import { bootStatus, statusPayload } from './testing';

/** A host the test drives: it holds what the store asked of it and says when its events come. */
function fakeHost() {
  let listener: ((data: unknown) => void) | undefined;
  const stop = vi.fn(() => {
    listener = undefined;
  });
  const host = {
    onStatus: vi.fn<WkPerfHost['onStatus']>((next) => {
      listener = next;
      return stop;
    }),
    status: vi.fn<WkPerfHost['status']>(async () => undefined),
    watch: vi.fn<WkPerfHost['watch']>(async () => undefined),
    unwatch: vi.fn<WkPerfHost['unwatch']>(async () => undefined),
    revealTrace: vi.fn<WkPerfHost['revealTrace']>(async () => undefined),
    copy: vi.fn<WkPerfHost['copy']>(async () => true),
  };
  return {
    host,
    stop,
    emit: (data: unknown) => listener?.(data),
    listening: () => listener !== undefined,
  };
}

/** A promise the test settles when it says so: a call of the host that answers late. */
const deferred = () => Promise.withResolvers<unknown>();

const withCapture = (seq: number) =>
  statusPayload({ seq, captures: [{ kind: 'cpu', startMs: 1000, durationMs: 30_000 }] });

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("the store of the host's status", () => {
  it('listens to nothing and asks for nothing until something reads it, and stops when the last reader goes', () => {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);
    expect(feed.host.onStatus).not.toHaveBeenCalled();
    expect(feed.host.status).not.toHaveBeenCalled();

    const stopFace = store.face.subscribe(() => undefined);
    const stopDetail = store.detail.subscribe(() => undefined);
    expect(feed.host.onStatus).toHaveBeenCalledTimes(1);
    expect(feed.host.status).toHaveBeenCalledExactlyOnceWith();
    expect(feed.host.watch).not.toHaveBeenCalled();

    stopFace();
    expect(feed.listening()).toBe(true);
    stopDetail();
    expect(feed.stop).toHaveBeenCalledTimes(1);
    expect(feed.listening()).toBe(false);
  });

  it('draws a face from what the page was told at load until the host says more', () => {
    const store = createWkPerfStore(bootStatus, fakeHost().host);

    expect(store.face.getSnapshot()).toEqual({
      state: 'idle',
      health: 'ok',
      lost: [],
      clients: 0,
      captures: [],
    });
    expect(store.detail.getSnapshot()).toBeUndefined();
  });

  it('takes the status an ask answers, so that a page that loads mid-capture says so at once', async () => {
    const feed = fakeHost();
    feed.host.status.mockResolvedValue(withCapture(5));
    const store = createWkPerfStore(bootStatus, feed.host);
    const told = vi.fn();
    store.face.subscribe(told);

    await vi.advanceTimersByTimeAsync(0);

    expect(store.face.getSnapshot().state).toBe('capturing');
    expect(told).toHaveBeenCalledTimes(1);
  });

  it('tells the bar only when the face changes, and the detail for every status: a status of numbers alone draws the bar not at all', () => {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);
    const bar = vi.fn();
    const detail = vi.fn();
    store.face.subscribe(bar);
    store.detail.subscribe(detail);

    // A minute at the host's rate: the size, the events and the rate move every second, the face does not.
    for (let seq = 1; seq <= 60; seq += 1) {
      feed.emit(
        statusPayload({
          seq,
          trace: {
            bytes: seq * 1000,
            events: seq * 40,
            marks: seq,
            dropped: 0,
            rejected: 0,
            failed: false,
            rate: [seq],
          },
        }),
      );
    }

    expect(bar).not.toHaveBeenCalled();
    expect(detail).toHaveBeenCalledTimes(60);

    feed.emit(withCapture(61));
    expect(bar).toHaveBeenCalledTimes(1);
    expect(detail).toHaveBeenCalledTimes(61);
    feed.emit(withCapture(62));
    expect(bar).toHaveBeenCalledTimes(1);
  });

  it('tells the bar when a refused batch is the one thing that changed, because the bar draws it', () => {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);
    const bar = vi.fn();
    store.face.subscribe(bar);

    feed.emit(statusPayload({ seq: 1 }));
    feed.emit(statusPayload({ seq: 2, trace: { rejected: 1 } }));

    expect(bar).toHaveBeenCalledTimes(1);
    expect(store.face.getSnapshot()).toMatchObject({ health: 'attention', lost: ['rejected'] });
  });

  it('keeps the newest status when an older one arrives late, and drops what is not a status', () => {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);
    store.detail.subscribe(() => undefined);

    feed.emit(statusPayload({ seq: 9, uptimeMs: 9000 }));
    feed.emit(statusPayload({ seq: 4, uptimeMs: 4000 }));
    feed.emit(statusPayload({ seq: 9, uptimeMs: 1 }));
    feed.emit({ nonsense: true });
    feed.emit(null);

    expect(store.detail.getSnapshot()?.uptimeMs).toBe(9000);
  });

  it('asks again while a window watches, every five seconds, under one lease, and ends the lease when the last watcher goes', async () => {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);

    const first = store.watch();
    const second = store.watch();
    expect(feed.host.watch).toHaveBeenCalledTimes(1);
    const [lease] = feed.host.watch.mock.calls[0] ?? [];
    expect(lease).toMatch(/^w[a-z0-9]+\.1$/);

    vi.advanceTimersByTime(WATCH_INTERVAL_MS);
    expect(feed.host.watch).toHaveBeenCalledTimes(2);
    vi.advanceTimersByTime(2 * WATCH_INTERVAL_MS);
    expect(feed.host.watch).toHaveBeenCalledTimes(4);
    expect(new Set(feed.host.watch.mock.calls.map(([name]) => name))).toEqual(new Set([lease]));

    // One of two watchers going changes nothing, however often it says so.
    first();
    first();
    vi.advanceTimersByTime(WATCH_INTERVAL_MS);
    expect(feed.host.watch).toHaveBeenCalledTimes(5);
    expect(feed.host.unwatch).not.toHaveBeenCalled();

    second();
    await vi.advanceTimersByTimeAsync(0);
    expect(feed.host.unwatch).toHaveBeenCalledExactlyOnceWith(lease);
    await vi.advanceTimersByTimeAsync(10 * WATCH_INTERVAL_MS);
    expect(feed.host.watch).toHaveBeenCalledTimes(5);
    expect(feed.host.unwatch).toHaveBeenCalledTimes(1);
  });

  it('ends a lease after the last ask of it has answered and not before: an ask that answers after the detail closed does not leave the lease standing', async () => {
    const feed = fakeHost();
    const order: string[] = [];
    const late = deferred();
    feed.host.watch.mockImplementationOnce(async (lease) => {
      order.push(`watch ${lease}`);
      await late.promise;
      order.push(`answered ${lease}`);
      return undefined;
    });
    feed.host.unwatch.mockImplementation(async (lease) => {
      order.push(`unwatch ${lease}`);
    });
    const store = createWkPerfStore(bootStatus, feed.host);

    const stop = store.watch();
    const [lease] = feed.host.watch.mock.calls[0] ?? [];
    stop();
    await vi.advanceTimersByTimeAsync(0);
    // The host runs each call on its own: an end sent now could run before the ask it has not answered, and the ask would leave the lease standing.
    expect(feed.host.unwatch).not.toHaveBeenCalled();

    late.resolve(undefined);
    await vi.advanceTimersByTimeAsync(0);
    expect(order).toEqual([
      `watch ${String(lease)}`,
      `answered ${String(lease)}`,
      `unwatch ${String(lease)}`,
    ]);
  });

  it('waits for every ask of the open, the one made when it opened and the one of the timer, whichever answers first', async () => {
    const feed = fakeHost();
    const opening = deferred();
    const renewing = deferred();
    feed.host.watch.mockReturnValueOnce(opening.promise).mockReturnValueOnce(renewing.promise);
    const store = createWkPerfStore(bootStatus, feed.host);

    const stop = store.watch();
    vi.advanceTimersByTime(WATCH_INTERVAL_MS);
    expect(feed.host.watch).toHaveBeenCalledTimes(2);
    stop();

    renewing.resolve(undefined);
    await vi.advanceTimersByTimeAsync(0);
    expect(feed.host.unwatch).not.toHaveBeenCalled();

    opening.resolve(undefined);
    await vi.advanceTimersByTimeAsync(0);
    expect(feed.host.unwatch).toHaveBeenCalledTimes(1);
  });

  it('names each open of the detail by a lease of its own, so that the end of one open cannot end the next', async () => {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);

    store.watch()();
    const reopened = store.watch();
    await vi.advanceTimersByTimeAsync(0);

    const leases = feed.host.watch.mock.calls.map(([lease]) => lease);
    expect(leases).toHaveLength(2);
    expect(leases[0]).not.toBe(leases[1]);
    // The end of the first open names the first lease and never the second, which is held while the second open is on screen.
    expect(feed.host.unwatch).toHaveBeenCalledExactlyOnceWith(leases[0]);

    reopened();
    await vi.advanceTimersByTimeAsync(0);
    expect(feed.host.unwatch.mock.calls.map(([lease]) => lease)).toEqual(leases);
  });

  it('gives each window a name of its own, so that one closing the detail does not end the lease of another', () => {
    const one = fakeHost();
    const other = fakeHost();

    createWkPerfStore(bootStatus, one.host).watch();
    createWkPerfStore(bootStatus, other.host).watch();

    expect(one.host.watch.mock.calls[0]?.[0]).not.toBe(other.host.watch.mock.calls[0]?.[0]);
  });

  it('writes a mark to the trace when the detail comes on screen and when it goes, once each however many watch', () => {
    const feed = fakeHost();
    const mark = vi.fn<(stage: string) => void>();
    const store = createWkPerfStore(bootStatus, feed.host, mark);

    const first = store.watch();
    const second = store.watch();
    expect(mark.mock.calls).toEqual([[PANEL_OPEN]]);

    first();
    expect(mark).toHaveBeenCalledTimes(1);
    second();
    expect(mark.mock.calls).toEqual([[PANEL_OPEN], [PANEL_CLOSE]]);
    expect([PANEL_OPEN, PANEL_CLOSE]).toEqual(['wkperf.panel.open', 'wkperf.panel.close']);
  });

  it('leaves the window with the status it has when the host does not answer', async () => {
    const feed = fakeHost();
    feed.host.status.mockRejectedValue(new Error('no binding'));
    feed.host.watch.mockRejectedValue(new Error('no binding'));
    feed.host.unwatch.mockRejectedValue(new Error('no binding'));
    feed.host.revealTrace.mockRejectedValue(new Error('no file manager'));
    const store = createWkPerfStore(bootStatus, feed.host);
    store.face.subscribe(() => undefined);
    const stop = store.watch();

    await vi.advanceTimersByTimeAsync(WATCH_INTERVAL_MS);

    expect(store.face.getSnapshot().state).toBe('idle');
    expect(await store.revealTrace()).toBe(false);
    stop();
    await vi.advanceTimersByTimeAsync(0);
    expect(feed.host.unwatch).toHaveBeenCalledTimes(1);
  });

  it("copies the path of the trace, and shows it by the host's call, which takes no path", async () => {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);

    expect(await store.copyTrace()).toBe(true);
    expect(feed.host.copy).toHaveBeenCalledExactlyOnceWith(bootStatus.trace);
    expect(await store.revealTrace()).toBe(true);
    expect(feed.host.revealTrace).toHaveBeenCalledExactlyOnceWith();
  });

  it('is off, and touches nothing of the host, when the host launched with no recorder', async () => {
    const feed = fakeHost();
    const mark = vi.fn();
    const store = createWkPerfStore(undefined, feed.host, mark);

    store.face.subscribe(() => undefined)();
    store.detail.subscribe(() => undefined)();
    store.watch()();
    vi.advanceTimersByTime(WATCH_INTERVAL_MS * 3);

    expect(store.face.getSnapshot().state).toBe('off');
    expect(await store.copyTrace()).toBe(false);
    expect(feed.host.onStatus).not.toHaveBeenCalled();
    expect(feed.host.status).not.toHaveBeenCalled();
    expect(feed.host.watch).not.toHaveBeenCalled();
    expect(feed.host.unwatch).not.toHaveBeenCalled();
    expect(mark).not.toHaveBeenCalled();
  });
});
