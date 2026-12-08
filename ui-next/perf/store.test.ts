import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createWkPerfStore, WATCH_INTERVAL_MS, type WkPerfHost } from './store';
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
    revealTrace: vi.fn<WkPerfHost['revealTrace']>(async () => undefined),
    copy: vi.fn<WkPerfHost['copy']>(async () => true),
  };
  return { host, stop, emit: (data: unknown) => listener?.(data), listening: () => listener !== undefined };
}

const withCapture = (seq: number) => statusPayload({ seq, captures: [{ kind: 'cpu', startMs: 1000, durationMs: 30_000 }] });

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('the store of the host\'s status', () => {
  it('listens to nothing and asks for nothing until something reads it, and stops when the last reader goes', () => {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);
    expect(feed.host.onStatus).not.toHaveBeenCalled();
    expect(feed.host.status).not.toHaveBeenCalled();

    const stopFace = store.face.subscribe(() => undefined);
    const stopDetail = store.detail.subscribe(() => undefined);
    expect(feed.host.onStatus).toHaveBeenCalledTimes(1);
    expect(feed.host.status).toHaveBeenCalledExactlyOnceWith(false);

    stopFace();
    expect(feed.listening()).toBe(true);
    stopDetail();
    expect(feed.stop).toHaveBeenCalledTimes(1);
    expect(feed.listening()).toBe(false);
  });

  it('draws a face from what the page was told at load until the host says more', () => {
    const store = createWkPerfStore(bootStatus, fakeHost().host);

    expect(store.face.getSnapshot()).toEqual({ state: 'idle', health: 'ok', clients: 0, captures: [] });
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
      feed.emit(statusPayload({ seq, trace: { bytes: seq * 1000, events: seq * 40, marks: seq, dropped: 0, rejected: 0, failed: false, rate: [seq] } }));
    }

    expect(bar).not.toHaveBeenCalled();
    expect(detail).toHaveBeenCalledTimes(60);

    feed.emit(withCapture(61));
    expect(bar).toHaveBeenCalledTimes(1);
    expect(detail).toHaveBeenCalledTimes(61);
    feed.emit(withCapture(62));
    expect(bar).toHaveBeenCalledTimes(1);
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

  it('asks again while a window watches, every five seconds, and stops when the last watcher goes', () => {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);

    const first = store.watch();
    const second = store.watch();
    expect(feed.host.status).toHaveBeenCalledTimes(1);
    expect(feed.host.status).toHaveBeenLastCalledWith(true);

    vi.advanceTimersByTime(WATCH_INTERVAL_MS);
    expect(feed.host.status).toHaveBeenCalledTimes(2);
    vi.advanceTimersByTime(2 * WATCH_INTERVAL_MS);
    expect(feed.host.status).toHaveBeenCalledTimes(4);

    first();
    first();
    vi.advanceTimersByTime(WATCH_INTERVAL_MS);
    expect(feed.host.status).toHaveBeenCalledTimes(5);

    second();
    vi.advanceTimersByTime(10 * WATCH_INTERVAL_MS);
    expect(feed.host.status).toHaveBeenCalledTimes(5);
  });

  it('leaves the window with the status it has when the host does not answer', async () => {
    const feed = fakeHost();
    feed.host.status.mockRejectedValue(new Error('no binding'));
    feed.host.revealTrace.mockRejectedValue(new Error('no file manager'));
    const store = createWkPerfStore(bootStatus, feed.host);
    store.face.subscribe(() => undefined);
    const stop = store.watch();

    await vi.advanceTimersByTimeAsync(WATCH_INTERVAL_MS);

    expect(store.face.getSnapshot().state).toBe('idle');
    expect(await store.revealTrace()).toBe(false);
    stop();
  });

  it('copies the path of the trace, and shows it by the host\'s call, which takes no path', async () => {
    const feed = fakeHost();
    const store = createWkPerfStore(bootStatus, feed.host);

    expect(await store.copyTrace()).toBe(true);
    expect(feed.host.copy).toHaveBeenCalledExactlyOnceWith(bootStatus.trace);
    expect(await store.revealTrace()).toBe(true);
    expect(feed.host.revealTrace).toHaveBeenCalledExactlyOnceWith();
  });

  it('is off, and touches nothing of the host, when the host launched with no recorder', async () => {
    const feed = fakeHost();
    const store = createWkPerfStore(undefined, feed.host);

    store.face.subscribe(() => undefined)();
    store.detail.subscribe(() => undefined)();
    store.watch()();
    vi.advanceTimersByTime(WATCH_INTERVAL_MS * 3);

    expect(store.face.getSnapshot().state).toBe('off');
    expect(await store.copyTrace()).toBe(false);
    expect(feed.host.onStatus).not.toHaveBeenCalled();
    expect(feed.host.status).not.toHaveBeenCalled();
  });
});
