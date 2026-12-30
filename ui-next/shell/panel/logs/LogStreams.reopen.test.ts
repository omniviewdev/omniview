import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, type PanelStore } from '../../core/panel';
import {
  DEFAULT_SELECTION,
  type LogSelectionResult,
  type LogSourceCatalog,
  type LogSourceSelection,
} from './catalog';
import type { LogOpenOptions, LogSourceListing, LogSupportedOptions, LogTarget } from './feed';
import {
  createLogStreams,
  type LogReadOutcome,
  type LogReopened,
  type LogStreams,
} from './LogStreams';
import { SOURCES_BUSY } from './reads';
import { fakeFeed, type FakeFeed, type FakeFeedOptions } from './testing';
import { LOGS_TOOL } from './tool';

// What the registry does when the reader changes how a session is read (LOGS-MS 3.3, 4.5): Since and Previous read the log again in the same panel session. The registry opens the target again with the session's selection and limit
// and the new options, puts the new feed in the session in place of the one it had, lets the old one go, and keeps what the session is read with in its record. A reading that cannot be made leaves the session as it was. Against the real
// panel model, with invented plugins and feeds; the clock is the test's.

const OPTIONS: LogSupportedOptions = {
  since: { label: 'Since' },
  previous: { label: 'Previous instance' },
};
const NOW = new Date('2026-12-02T10:00:00.000Z');
const ONLY_A: LogSourceSelection = { rules: [], include: ['orders-api/app'], exclude: [] };

type Harness = {
  readonly store: PanelStore;
  readonly streams: LogStreams;
  readonly warn: ReturnType<typeof vi.fn<(message: string, error?: unknown) => void>>;
  /** A target that opens the feeds it is given, one for each call, and the calls it was made with. */
  readonly target: (
    ...feeds: Array<FakeFeed | Error | unknown>
  ) => LogTarget & { readonly open: ReturnType<typeof vi.fn<LogTarget['open']>> };
};

function harness(): Harness {
  let counter = 0;
  const store = createPanelStore({ now: () => 1_000, newId: () => `store-${String(++counter)}` });
  store.registerTool(LOGS_TOOL);
  store.syncPlugins([{ id: 'acme', tools: [] }]);
  const warn = vi.fn<(message: string, error?: unknown) => void>();
  const streams = createLogStreams(store, { newId: () => `log-${String(++counter)}`, warn });
  streams.attach();
  return {
    store,
    streams,
    warn,
    target: (...feeds) => {
      const queue = [...feeds];
      const open = vi.fn<LogTarget['open']>(() => {
        const next = queue.shift();
        if (next instanceof Error) {
          throw next;
        }

        return next as FakeFeed;
      });
      return {
        plugin: 'acme',
        id: 'item/orders-api/app',
        title: 'orders-api/app',
        scope: 'north',
        open,
      };
    },
  };
}

beforeEach(() => {
  vi.useFakeTimers({
    now: NOW,
    toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'performance', 'Date'],
  });
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/** Lets the promise callbacks that are due run. */
const settle = async (): Promise<void> => {
  for (let tick = 0; tick < 12; tick += 1) {
    await Promise.resolve();
  }
};

function catalogOf(): {
  readonly catalog: LogSourceCatalog;
  readonly select: ReturnType<typeof vi.fn<LogSourceCatalog['select']>>;
} {
  const select = vi.fn<LogSourceCatalog['select']>(async (_selection, limit) =>
    Promise.resolve({ revision: 2, limit: limit ?? 20 }),
  );
  const catalog: LogSourceCatalog = {
    list: vi.fn<LogSourceCatalog['list']>(async () =>
      Promise.resolve({ sources: [], next: undefined, revision: 1 }),
    ),
    facetValues: vi.fn<LogSourceCatalog['facetValues']>(async () =>
      Promise.resolve({ values: [], next: undefined }),
    ),
    select,
  };
  return { catalog, select };
}

/** The feed of a session as it runs: streaming, and saying what its resource supports. */
const running = (over: FakeFeedOptions = {}): FakeFeed =>
  fakeFeed({ state: 'streaming', options: OPTIONS, ...over });

/** The minutes ago a time is, from the test's clock. */
const minutesAgo = (time: Date | undefined): number | undefined =>
  time === undefined ? undefined : Math.round((NOW.getTime() - time.getTime()) / 60_000);

describe('reading a session again', () => {
  it('opens the target again with the selection and the limit the session has, the time the reader asked for worked out once from the clock, and whether the previous instance is read', () => {
    const { streams, target } = harness();
    const first = running();
    const next = running();
    const given = target(first, next);
    const id = streams.open(given)?.id ?? '';
    expect(streams.reopen(id, { since: '15m' })).toEqual({ status: 'reopened' });
    expect(given.open).toHaveBeenCalledTimes(2);
    const options = given.open.mock.calls[1]?.[0];
    expect(options).toMatchObject({ selection: DEFAULT_SELECTION, previous: false });
    expect(options?.limit).toBeUndefined();
    expect(options?.since).toEqual(new Date('2026-12-02T09:45:00.000Z'));
  });

  it('gives the selection and the limit the session was chosen with: what the feed accepted last', async () => {
    const { streams, target } = harness();
    const { catalog } = catalogOf();
    const given = target(running({ catalog }), running());
    const id = streams.open(given)?.id ?? '';
    await streams.select(id, ONLY_A, 40);
    streams.reopen(id, { previous: true });
    expect(given.open.mock.calls[1]?.[0]).toMatchObject({
      selection: ONLY_A,
      limit: 40,
      previous: true,
    });
  });

  it("puts the new feed in the session: the stream the registry gives is the new one, the old one is closed once and let go of, and the new one has the registry's one listener", () => {
    const { streams, target } = harness();
    const first = running();
    const next = running();
    const id = streams.open(target(first, next))?.id ?? '';
    streams.reopen(id, { previous: true });
    expect(streams.feedOf(id)).toBe(next);
    expect(first.closed()).toBe(1);
    expect(first.listeners()).toBe(0);
    expect(next.closed()).toBe(0);
    expect(next.listeners()).toBe(1);
  });

  it('tells whoever follows the feeds once, when the session has the new feed, and never for a reading that was refused', () => {
    const { streams, target } = harness();
    const id = streams.open(target(running(), new Error('no')))?.id ?? '';
    const told = vi.fn();
    streams.subscribeFeeds(told);
    streams.reopen(id, { previous: true });
    expect(told).not.toHaveBeenCalled();
    const again = harness();
    const next = running();
    const other = again.streams.open(again.target(running(), next))?.id ?? '';
    const heard = vi.fn(() => {
      expect(again.streams.feedOf(other)).toBe(next);
    });
    const stop = again.streams.subscribeFeeds(heard);
    again.streams.reopen(other, { previous: true });
    expect(heard).toHaveBeenCalledTimes(1);
    stop();
    again.streams.reopen(other, { since: '5m' });
    expect(heard).toHaveBeenCalledTimes(1);
  });

  it('keeps the panel session as it was: its id, title, scope, plugin, tool and place; only its state follows the new feed', () => {
    const { store, streams, target } = harness();
    const first = running();
    const other =
      streams.open({
        plugin: 'acme',
        id: 'item/orders-api/other',
        title: 'orders-api/other',
        scope: 'north',
        open: () => running(),
      })?.id ?? '';
    const id = streams.open(target(first, running({ state: 'ended' })))?.id ?? '';
    const before = store.getSnapshot();
    expect(before.sessions[id]?.state).toBe('running');
    streams.reopen(id, { since: '1h' });
    const after = store.getSnapshot();
    expect(after.order).toEqual(before.order);
    expect(after.order).toEqual([other, id]);
    expect(after.sessions[id]).toMatchObject({
      id,
      title: 'orders-api/app',
      scope: 'north',
      plugin: 'acme',
      tool: 'logs',
      state: 'ended',
    });
    expect(after.active).toEqual(before.active);
    expect(Object.keys(after.sessions)).toEqual(Object.keys(before.sessions));
  });

  it('writes the state of the new feed to the session: a stream that ended in the time the plugin took is not one that runs', () => {
    const { store, streams, target } = harness();
    const first = running();
    const next = running({ state: 'ended' });
    const id = streams.open(target(first, next))?.id ?? '';
    expect(streams.reopen(id, { previous: true })).toEqual({ status: 'reopened' });
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'ended' });
    expect(streams.feedOf(id)).toBe(next);
    expect(first.closed()).toBe(1);
  });

  it('keeps what the session is read with in its record: the range the reader chose with the time it worked out to, and whether the previous instance is read', () => {
    const { streams, target } = harness();
    const id = streams.open(target(running(), running(), running()))?.id ?? '';
    expect(streams.recordOf(id)).toMatchObject({ since: undefined, previous: false });
    streams.reopen(id, { since: '15m' });
    const record = streams.recordOf(id);
    expect(record?.since?.id).toBe('15m');
    expect(minutesAgo(record?.since?.from)).toBe(15);
    expect(record?.previous).toBe(false);
  });

  it('works the time out from the range at every reading, and not once: the previous instance that is asked for later is read from the range counted back from then, and the record says that time', () => {
    const { streams, target } = harness();
    const given = target(running(), running(), running());
    const id = streams.open(given)?.id ?? '';
    streams.reopen(id, { since: '15m' });
    expect(given.open.mock.calls[1]?.[0]?.since).toEqual(new Date('2026-12-02T09:45:00.000Z'));
    vi.advanceTimersByTime(10 * 60_000);
    streams.reopen(id, { previous: true });
    const from = new Date('2026-12-02T09:55:00.000Z');
    expect(streams.recordOf(id)?.since).toEqual({ id: '15m', from });
    expect(given.open.mock.calls[2]?.[0]?.since).toEqual(from);
    expect(given.open.mock.calls[2]?.[0]?.previous).toBe(true);
    expect(streams.recordOf(id)).toMatchObject({ previous: true });
  });

  it('reads a range again that the session has already: the time is counted back from now, so that the same press moves it, and the session has the new feed', () => {
    const { streams, target } = harness();
    const first = running();
    const next = running();
    const again = running();
    const given = target(first, next, again);
    const id = streams.open(given)?.id ?? '';
    expect(streams.reopen(id, { since: '15m' })).toEqual({ status: 'reopened' });
    vi.advanceTimersByTime(40 * 60_000);
    expect(streams.reopen(id, { since: '15m' })).toEqual({ status: 'reopened' });
    expect(given.open).toHaveBeenCalledTimes(3);
    expect(given.open.mock.calls[2]?.[0]?.since).toEqual(new Date('2026-12-02T10:25:00.000Z'));
    expect(streams.recordOf(id)?.since).toEqual({
      id: '15m',
      from: new Date('2026-12-02T10:25:00.000Z'),
    });
    expect(streams.feedOf(id)).toBe(again);
    expect(next.closed()).toBe(1);
  });

  it("goes back to the feed's own tail with no range: the target is opened with no time, and the record has none", () => {
    const { streams, target } = harness();
    const given = target(running(), running(), running());
    const id = streams.open(given)?.id ?? '';
    streams.reopen(id, { since: '6h' });
    streams.reopen(id, { since: null });
    expect(given.open.mock.calls[2]?.[0]?.since).toBeUndefined();
    expect(streams.recordOf(id)?.since).toBeUndefined();
  });

  it('keeps the selection and the limit in the record across the reading', async () => {
    const { streams, target } = harness();
    const { catalog } = catalogOf();
    const id =
      streams.open(target(running({ catalog }), running({ catalog: catalogOf().catalog })))?.id ??
      '';
    await streams.select(id, ONLY_A, 40);
    streams.reopen(id, { since: '5m' });
    expect(streams.recordOf(id)).toMatchObject({ selection: ONLY_A, limit: 40 });
  });
});

describe('a reading that is refused', () => {
  /** The registry gave this reason, asked nothing of the plugin, and left the session as it was. */
  const refusedWith = (
    message: string,
    run: () => LogReopened,
    h: Harness,
    id: string,
    first: FakeFeed,
  ) => {
    expect(run()).toEqual({ status: 'refused', message });
    expect(h.streams.feedOf(id)).toBe(first);
    expect(first.closed()).toBe(0);
  };

  it('is the answer, with the reason, for a session that is not here', () => {
    const { streams } = harness();
    expect(streams.reopen('nobody', { previous: true })).toEqual({
      status: 'refused',
      message: 'There is no log session to read again.',
    });
  });

  it("is the answer for a session that was stopped, one its plugin's unload ended, and one whose feed ended or failed on its own: none is read again, and the plugin is not asked", () => {
    const { store, streams, target } = harness();
    const stopped = running();
    const first = target(stopped, running());
    const a = streams.open(first)?.id ?? '';
    streams.stopOf(a)?.();
    expect(streams.reopen(a, { previous: true })).toEqual({
      status: 'refused',
      message: 'The log session has ended.',
    });
    expect(first.open).toHaveBeenCalledTimes(1);

    const ended = running();
    const given = target(ended, running());
    const b = streams.open({ ...given, id: 'ended' })?.id ?? '';
    ended.set({ state: 'ended' });
    expect(streams.reopen(b, { previous: true })).toEqual({
      status: 'refused',
      message: 'The log session has ended.',
    });
    const failed = running();
    const c = streams.open({ ...target(failed, running()), id: 'failed' })?.id ?? '';
    failed.set({ state: 'failed', cause: { stage: 'session', message: 'It broke' } });
    expect(streams.reopen(c, { previous: true })).toEqual({
      status: 'refused',
      message: 'The log session has failed.',
    });

    const kept = running();
    const d = streams.open({ ...target(kept, running()), id: 'kept' })?.id ?? '';
    store.syncPlugins([]);
    expect(streams.reopen(d, { previous: true })).toEqual({
      status: 'refused',
      message: 'The log session has ended.',
    });
  });

  it('is the answer while the feed has not started: a second reading made before the first one connected would close a stream that is still being made', () => {
    const h = harness();
    const first = running({ state: 'starting' });
    const given = h.target(first, running());
    const id = h.streams.open(given)?.id ?? '';
    refusedWith(
      'The log is still connecting.',
      () => h.streams.reopen(id, { previous: true }),
      h,
      id,
      first,
    );
    expect(given.open).toHaveBeenCalledTimes(1);
  });

  it('is the answer for an option the feed does not say it supports: the range for a feed that cannot start from a time, the previous instance for one that has none', () => {
    const h = harness();
    const first = running({ options: { previous: { label: 'Previous instance' } } });
    const given = h.target(first, running());
    const id = h.streams.open(given)?.id ?? '';
    refusedWith(
      'This log cannot be read that way.',
      () => h.streams.reopen(id, { since: '5m' }),
      h,
      id,
      first,
    );
    const other = running({ options: { since: { label: 'Since' } } });
    const b = h.streams.open({ ...h.target(other, running()), id: 'since-only' })?.id ?? '';
    expect(h.streams.reopen(b, { previous: true })).toEqual({
      status: 'refused',
      message: 'This log cannot be read that way.',
    });
    const none = running({ options: undefined });
    const c = h.streams.open({ ...h.target(none, running()), id: 'none' })?.id ?? '';
    expect(h.streams.reopen(c, { since: '5m' })).toEqual({
      status: 'refused',
      message: 'This log cannot be read that way.',
    });
    expect(given.open).toHaveBeenCalledTimes(1);
  });

  it("is the answer for a reading the session has when there is no time to count again: the feed's own tail asked for when it is the tail, nothing asked for, and the previous instance as it is: no change and no new stream", () => {
    const h = harness();
    const first = running();
    const given = h.target(first, running(), running());
    const id = h.streams.open(given)?.id ?? '';
    refusedWith(
      'The log is read that way already.',
      () => h.streams.reopen(id, { previous: false }),
      h,
      id,
      first,
    );
    refusedWith(
      'The log is read that way already.',
      () => h.streams.reopen(id, { since: null }),
      h,
      id,
      first,
    );
    refusedWith('The log is read that way already.', () => h.streams.reopen(id, {}), h, id, first);
    refusedWith(
      'The log is read that way already.',
      () => h.streams.reopen(id, { since: null, previous: false }),
      h,
      id,
      first,
    );
    expect(given.open).toHaveBeenCalledTimes(1);
    h.streams.reopen(id, { previous: true });
    const current = h.streams.feedOf(id);
    expect(h.streams.reopen(id, { previous: true })).toEqual({
      status: 'refused',
      message: 'The log is read that way already.',
    });
    expect(h.streams.feedOf(id)).toBe(current);
  });

  it('is the answer while a change of the sources is on its way to the feed, with the reason the controls say: a log read again now would be asked for a selection that the feed has not taken, and is read again when the feed has answered', async () => {
    const h = harness();
    const { catalog, select } = catalogOf();
    const answer = Promise.withResolvers<LogSelectionResult>();
    select.mockReturnValueOnce(answer.promise);
    const first = running({ catalog });
    const given = h.target(first, running());
    const id = h.streams.open(given)?.id ?? '';
    const pending = h.streams.select(id, ONLY_A, 40);
    refusedWith(SOURCES_BUSY, () => h.streams.reopen(id, { previous: true }), h, id, first);
    expect(given.open).toHaveBeenCalledTimes(1);
    answer.resolve({ revision: 3, limit: 40 });
    await pending;
    expect(h.streams.reopen(id, { previous: true })).toEqual({ status: 'reopened' });
    expect(given.open.mock.calls[1]?.[0]).toMatchObject({ selection: ONLY_A, limit: 40 });
  });

  it("is the answer until the last of two changes in flight is answered, whichever of them the feed answers first: the later one's answer does not end the wait for the earlier", async () => {
    const h = harness();
    const { catalog, select } = catalogOf();
    const early = Promise.withResolvers<LogSelectionResult>();
    const late = Promise.withResolvers<LogSelectionResult>();
    select.mockReturnValueOnce(early.promise).mockReturnValueOnce(late.promise);
    const first = running({ catalog });
    const id = h.streams.open(h.target(first, running()))?.id ?? '';
    const one = h.streams.select(id, ONLY_A, 10);
    const two = h.streams.select(id, DEFAULT_SELECTION, 20);
    late.resolve({ revision: 4, limit: 20 });
    await two;
    refusedWith(SOURCES_BUSY, () => h.streams.reopen(id, { previous: true }), h, id, first);
    early.resolve({ revision: 3, limit: 10 });
    await one;
    expect(h.streams.reopen(id, { previous: true })).toEqual({ status: 'reopened' });
  });

  it('is not the answer for a change that the feed refused: a call that was answered with a refusal is no longer on its way', async () => {
    const h = harness();
    const { catalog, select } = catalogOf();
    select.mockRejectedValueOnce(new Error('too many sources'));
    const id = h.streams.open(h.target(running({ catalog }), running()))?.id ?? '';
    await expect(h.streams.select(id, ONLY_A, 40)).rejects.toThrow('too many sources');
    expect(h.streams.reopen(id, { previous: true })).toEqual({ status: 'reopened' });
  });

  it("is the answer, with the plugin's own words, when the plugin's `open` throws: nothing was changed, the old stream is not closed and is still listened to, the log says why, and nobody is told of a new feed", () => {
    const { streams, target, warn } = harness();
    const first = running();
    const refusal = new Error('The fixture refused to open again');
    const given = target(first, refusal);
    const id = streams.open(given)?.id ?? '';
    const told = vi.fn();
    streams.subscribeFeeds(told);
    const before = streams.recordOf(id);
    expect(streams.reopen(id, { since: '15m' })).toEqual({
      status: 'refused',
      message: 'The fixture refused to open again',
    });
    expect(streams.feedOf(id)).toBe(first);
    expect(first.closed()).toBe(0);
    expect(first.listeners()).toBe(1);
    expect(told).not.toHaveBeenCalled();
    expect(streams.recordOf(id)).toMatchObject({
      since: before?.since,
      previous: before?.previous,
    });
    expect(warn).toHaveBeenCalledWith(
      expect.stringContaining('could not read the log again'),
      refusal,
    );
  });

  it('is the answer when what the plugin gave is not a feed: it is closed if it can be, the old stream stays, and the reason is that the plugin gave none', () => {
    const { streams, target, warn } = harness();
    const first = running();
    const close = vi.fn();
    const id = streams.open(target(first, { close }))?.id ?? '';
    expect(streams.reopen(id, { previous: true })).toEqual({
      status: 'refused',
      message: 'The plugin gave no log stream.',
    });
    expect(close).toHaveBeenCalledTimes(1);
    expect(streams.feedOf(id)).toBe(first);
    expect(first.closed()).toBe(0);
    expect(warn).toHaveBeenCalledWith(expect.stringContaining('gave no log feed'));
  });

  it("is the answer when the new feed's status cannot be read: it is closed, the old stream stays", () => {
    const { streams, target } = harness();
    const first = running();
    const broken = running();
    vi.spyOn(broken, 'getSnapshot').mockImplementation(() => {
      throw new Error('no status');
    });
    const id = streams.open(target(first, broken))?.id ?? '';
    expect(streams.reopen(id, { previous: true })).toEqual({
      status: 'refused',
      message: 'The plugin gave a log stream whose status cannot be read.',
    });
    expect(broken.closed()).toBe(1);
    expect(streams.feedOf(id)).toBe(first);
  });

  it('is the answer when the new feed cannot be listened to: it is closed, the old stream stays and is still listened to', () => {
    const { streams, target } = harness();
    const first = running();
    const deaf = running();
    vi.spyOn(deaf, 'subscribe').mockImplementation(() => {
      throw new Error('cannot listen');
    });
    const id = streams.open(target(first, deaf))?.id ?? '';
    expect(streams.reopen(id, { previous: true })).toEqual({
      status: 'refused',
      message: 'The plugin gave a log stream that cannot be listened to.',
    });
    expect(deaf.closed()).toBe(1);
    expect(streams.feedOf(id)).toBe(first);
    expect(first.listeners()).toBe(1);
  });
});

/** What a reading that waits for the new feed to start answers: the promise of how it ends. */
const reading = async (answer: LogReopened): Promise<LogReadOutcome> => {
  if (answer.status !== 'reading') {
    throw new Error(`the registry answered ${answer.status}, wanted reading`);
  }

  return answer.outcome;
};

describe('a reading that waits for the new feed to start', () => {
  const failed = (message: string) =>
    ({ state: 'failed', cause: { stage: 'create', message } }) as const;

  it('says it is reading, and keeps the feed the session has until the new one has left `starting`: nothing is closed, nobody is told of a new feed, and the session is as it was', () => {
    const { store, streams, target } = harness();
    const first = running();
    const next = running({ state: 'starting' });
    const id = streams.open(target(first, next))?.id ?? '';
    const told = vi.fn();
    streams.subscribeFeeds(told);
    const answer = streams.reopen(id, { previous: true });
    expect(answer.status).toBe('reading');
    expect(streams.feedOf(id)).toBe(first);
    expect(first.closed()).toBe(0);
    expect(first.listeners()).toBe(1);
    expect(next.closed()).toBe(0);
    expect(told).not.toHaveBeenCalled();
    expect(streams.recordOf(id)).toMatchObject({ since: undefined, previous: false });
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'running' });
  });

  it('says in the status the views read that it is being read again, with the reads that were asked for, and tells the views when it begins and when it is over', async () => {
    const { streams, target } = harness();
    const next = running({ state: 'starting' });
    const id = streams.open(target(running(), next))?.id ?? '';
    const status = streams.statusOf(id);
    const heard = vi.fn();
    status?.subscribe(heard);
    expect(status?.getSnapshot().reading).toBeUndefined();
    const outcome = reading(streams.reopen(id, { since: '15m', previous: true }));
    expect(heard).toHaveBeenCalledTimes(1);
    expect(status?.getSnapshot().reading).toEqual({ since: '15m', previous: true });
    // The same object until something changes, and the state in it is the feed's that goes on.
    expect(status?.getSnapshot()).toBe(status?.getSnapshot());
    expect(status?.getSnapshot().state).toBe('streaming');
    next.set({ state: 'streaming' });
    await outcome;
    expect(status?.getSnapshot().reading).toBeUndefined();
    expect(heard.mock.calls.length).toBeGreaterThan(1);
  });

  it('takes the new feed when it has left `starting`: the old one is closed once and let go of, the record has the reads, the views are told once and the answer is that it was reopened', async () => {
    const { store, streams, target } = harness();
    const first = running();
    const next = running({ state: 'starting' });
    const id = streams.open(target(first, next))?.id ?? '';
    const told = vi.fn(() => {
      expect(streams.feedOf(id)).toBe(next);
    });
    streams.subscribeFeeds(told);
    const outcome = reading(streams.reopen(id, { since: '15m' }));
    expect(streams.feedOf(id)).toBe(first);
    next.set({ state: 'streaming' });
    await expect(outcome).resolves.toEqual({ status: 'reopened' });
    expect(streams.feedOf(id)).toBe(next);
    expect(told).toHaveBeenCalledTimes(1);
    expect(first.closed()).toBe(1);
    expect(first.listeners()).toBe(0);
    expect(next.closed()).toBe(0);
    expect(next.listeners()).toBe(1);
    expect(streams.recordOf(id)?.since?.id).toBe('15m');
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'running' });
    // What the new feed says from here is the session's, and what the old one says is not.
    next.set({ state: 'ended' });
    first.set({ state: 'failed', cause: { stage: 'session', message: 'late' } });
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'ended' });
  });

  it('takes a new feed that ended as soon as it started, as the log of a finished read: the session ends with it', async () => {
    const { store, streams, target } = harness();
    const first = running();
    const next = running({ state: 'starting' });
    const id = streams.open(target(first, next))?.id ?? '';
    const outcome = reading(streams.reopen(id, { previous: true }));
    next.set({ state: 'ended', endMessage: 'The read ended.' });
    await expect(outcome).resolves.toEqual({ status: 'reopened' });
    expect(streams.feedOf(id)).toBe(next);
    expect(first.closed()).toBe(1);
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'ended' });
  });

  it("keeps the old feed the session's while the new one fails to start: the new one is closed once and let go of, the record and the status are as they were, and the answer is the feed's own words", async () => {
    const { store, streams, target } = harness();
    const first = running();
    const next = running({ state: 'starting' });
    const id = streams.open(target(first, next))?.id ?? '';
    const status = streams.statusOf(id);
    const told = vi.fn();
    streams.subscribeFeeds(told);
    const outcome = reading(streams.reopen(id, { since: '1h', previous: true }));
    next.set(failed('No such container'));
    await expect(outcome).resolves.toEqual({ status: 'refused', message: 'No such container' });
    expect(next.closed()).toBe(1);
    expect(next.listeners()).toBe(0);
    expect(first.closed()).toBe(0);
    expect(first.listeners()).toBe(1);
    expect(streams.feedOf(id)).toBe(first);
    expect(streams.recordOf(id)).toMatchObject({ since: undefined, previous: false });
    expect(status?.getSnapshot().reading).toBeUndefined();
    expect(status?.getSnapshot()).toBe(first.getSnapshot());
    expect(told).not.toHaveBeenCalled();
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'running' });
  });

  it("is refused at once when the new feed has failed in the time the plugin took, as a reading that failed while it started: it is closed, the session is as it was and the reason is the feed's own", () => {
    const { store, streams, target } = harness();
    const first = running();
    const next = running();
    next.set(failed('No such container'));
    const id = streams.open(target(first, next))?.id ?? '';
    expect(streams.reopen(id, { previous: true })).toEqual({
      status: 'refused',
      message: 'No such container',
    });
    expect(next.closed()).toBe(1);
    expect(next.listeners()).toBe(0);
    expect(streams.feedOf(id)).toBe(first);
    expect(first.closed()).toBe(0);
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'running' });
  });

  it('says why in words of its own when the feed that failed to start gave none', async () => {
    const { streams, target } = harness();
    const next = running({ state: 'starting' });
    const id = streams.open(target(running(), next))?.id ?? '';
    const outcome = reading(streams.reopen(id, { previous: true }));
    next.set({ state: 'failed', cause: undefined });
    await expect(outcome).resolves.toEqual({
      status: 'refused',
      message: 'The plugin could not start the log again.',
    });
  });

  it('refuses another reading and a change of the sources while it waits: the controls say the log is connecting, and the answers say why', async () => {
    const { streams, target } = harness();
    const old = catalogOf();
    const again = catalogOf();
    const first = running({ catalog: old.catalog });
    const next = running({ state: 'starting', catalog: again.catalog });
    const given = target(first, next);
    const id = streams.open(given)?.id ?? '';
    const outcome = reading(streams.reopen(id, { previous: true }));
    expect(streams.reopen(id, { since: '5m' })).toEqual({
      status: 'refused',
      message: 'The log is still connecting.',
    });
    expect(given.open).toHaveBeenCalledTimes(2);
    await expect(streams.select(id, ONLY_A, 40)).rejects.toThrow('The log is being read again.');
    expect(old.select).not.toHaveBeenCalled();
    expect(again.select).not.toHaveBeenCalled();
    next.set({ state: 'streaming' });
    await outcome;
    // The session has the new feed now, and a change of the sources is made to it.
    await expect(streams.select(id, ONLY_A, 40)).resolves.toMatchObject({ limit: 40 });
    expect(old.select).not.toHaveBeenCalled();
    expect(again.select).toHaveBeenCalledWith(ONLY_A, 40);
  });

  it('can be read again once the first reading is over, whether it was taken or failed', async () => {
    const { streams, target } = harness();
    const next = running({ state: 'starting' });
    const id =
      streams.open(target(running(), next, running({ state: 'starting' }), running()))?.id ?? '';
    const failing = reading(streams.reopen(id, { previous: true }));
    next.set(failed('No such container'));
    await failing;
    const again = streams.reopen(id, { previous: true });
    expect(again.status).toBe('reading');
  });

  it('closes both feeds, once each, when the tab is closed while it waits: the session is gone, and the answer says it ended', async () => {
    const { store, streams, target } = harness();
    const first = running();
    const next = running({ state: 'starting' });
    const id = streams.open(target(first, next))?.id ?? '';
    const outcome = reading(streams.reopen(id, { previous: true }));
    store.closeSession(id);
    await expect(outcome).resolves.toEqual({
      status: 'refused',
      message: 'The log session has ended.',
    });
    expect(first.closed()).toBe(1);
    expect(next.closed()).toBe(1);
    expect(first.listeners()).toBe(0);
    expect(next.listeners()).toBe(0);
    next.set({ state: 'streaming' });
    expect(first.closed()).toBe(1);
    expect(next.closed()).toBe(1);
  });

  it('closes both feeds, once each, when the session is stopped while it waits, and the new feed is never taken after that', async () => {
    const { store, streams, target } = harness();
    const first = running();
    const next = running({ state: 'starting' });
    const id = streams.open(target(first, next))?.id ?? '';
    const outcome = reading(streams.reopen(id, { previous: true }));
    streams.stopOf(id)?.();
    await expect(outcome).resolves.toEqual({
      status: 'refused',
      message: 'The log session has ended.',
    });
    expect(first.closed()).toBe(1);
    expect(next.closed()).toBe(1);
    next.set({ state: 'streaming' });
    expect(streams.feedOf(id)).toBe(first);
    expect(streams.statusOf(id)?.getSnapshot().state).toBe('ended');
    expect(streams.statusOf(id)?.getSnapshot().reading).toBeUndefined();
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'ended' });
    expect(next.closed()).toBe(1);
  });

  it('closes both feeds, once each, when the plugin is unloaded while it waits: the session that the unload ended is kept with the feed it had, which is closed, and the new feed is let go of', async () => {
    const { store, streams, target } = harness();
    const first = running();
    const next = running({ state: 'starting' });
    const id = streams.open(target(first, next))?.id ?? '';
    const outcome = reading(streams.reopen(id, { previous: true }));
    store.syncPlugins([]);
    await expect(outcome).resolves.toEqual({
      status: 'refused',
      message: 'The log session has ended.',
    });
    expect(first.closed()).toBe(1);
    expect(next.closed()).toBe(1);
    expect(streams.feedOf(id)).toBe(first);
  });

  it("goes on with the old feed's own changes while it waits, and takes the new feed all the same when the old one ended meanwhile: what the reader asked for is the new feed", async () => {
    const { store, streams, target } = harness();
    const first = running();
    const next = running({ state: 'starting' });
    const id = streams.open(target(first, next))?.id ?? '';
    const outcome = reading(streams.reopen(id, { previous: true }));
    first.set({ state: 'ended' });
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'ended' });
    next.set({ state: 'streaming' });
    await expect(outcome).resolves.toEqual({ status: 'reopened' });
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'running' });
    expect(streams.feedOf(id)).toBe(next);
    expect(first.closed()).toBe(1);
  });

  it("says nothing of the new feed while it starts: what it says is not the session's, and its options are not the record's until the session has it", async () => {
    const { streams, target } = harness();
    const first = running();
    const next = running({ state: 'starting', options: { since: { label: 'From' } } });
    const id = streams.open(target(first, next))?.id ?? '';
    const outcome = reading(streams.reopen(id, { previous: true }));
    next.set({ endMessage: 'Something', options: { since: { label: 'From' } } });
    expect(streams.recordOf(id)?.options).toEqual(OPTIONS);
    expect(streams.statusOf(id)?.getSnapshot().endMessage).toBeUndefined();
    next.set({ state: 'streaming' });
    await outcome;
    expect(streams.recordOf(id)?.options).toEqual({ since: { label: 'From' } });
  });
});

describe('the registry after a reading', () => {
  it('asks the new feed, once, for the selection and the limit the session has, since a plugin whose `open` does not take them runs the default; the old feed is asked nothing', async () => {
    const { streams, target } = harness();
    const old = catalogOf();
    const again = catalogOf();
    const id =
      streams.open(target(running({ catalog: old.catalog }), running({ catalog: again.catalog })))
        ?.id ?? '';
    await streams.select(id, ONLY_A, 40);
    old.select.mockClear();
    streams.reopen(id, { previous: true });
    await settle();
    expect(again.select).toHaveBeenCalledTimes(1);
    expect(again.select).toHaveBeenCalledWith(ONLY_A, 40);
    expect(old.select).not.toHaveBeenCalled();
  });

  it('says in the log that the new feed refused them, and the record keeps what the session had', async () => {
    const { streams, target, warn } = harness();
    const again = catalogOf();
    const refusal = new Error('too many sources');
    again.select.mockRejectedValueOnce(refusal);
    const id =
      streams.open(
        target(running({ catalog: catalogOf().catalog }), running({ catalog: again.catalog })),
      )?.id ?? '';
    streams.reopen(id, { previous: true });
    await settle();
    expect(warn).toHaveBeenCalledWith(expect.stringContaining('reopened'), refusal);
    expect(streams.recordOf(id)).toMatchObject({ selection: DEFAULT_SELECTION });
  });

  it('asks nothing of a feed that has no calls to choose with', async () => {
    const { streams, target, warn } = harness();
    const id = streams.open(target(running(), running()))?.id ?? '';
    streams.reopen(id, { previous: true });
    await settle();
    expect(warn).not.toHaveBeenCalled();
    expect(streams.recordOf(id)).toMatchObject({ previous: true });
  });

  it("closes the new feed with the session, once, and the old one stays closed once: the tab's closing is the session's end", () => {
    const { store, streams, target } = harness();
    const first = running();
    const next = running();
    const id = streams.open(target(first, next))?.id ?? '';
    streams.reopen(id, { previous: true });
    store.closeSession(id);
    expect(next.closed()).toBe(1);
    expect(first.closed()).toBe(1);
    expect(next.listeners()).toBe(0);
    expect(streams.feedOf(id)).toBeUndefined();
  });

  it('logs a close of the old feed that fails, and has read the log again all the same', async () => {
    const { streams, target, warn } = harness();
    const failure = new Error('close failed');
    const first = running({ close: async () => Promise.reject(failure) });
    const next = running();
    const id = streams.open(target(first, next))?.id ?? '';
    expect(streams.reopen(id, { previous: true })).toEqual({ status: 'reopened' });
    await settle();
    expect(warn).toHaveBeenCalledWith(
      expect.stringContaining('could not close the log stream'),
      failure,
    );
    expect(streams.feedOf(id)).toBe(next);
  });

  it("does not take what the old feed says as it closes for the session's own: a stream that publishes that it ended as it is closed changes nothing of the session now", () => {
    const { store, streams, target } = harness();
    const first: FakeFeed = running({
      close: () => {
        first.set({ state: 'ended', endMessage: 'The read ended.' });
      },
    });
    const id = streams.open(target(first, running()))?.id ?? '';
    streams.reopen(id, { previous: true });
    expect(store.getSnapshot().sessions[id]).toMatchObject({ state: 'running' });
    expect(streams.statusOf(id)?.getSnapshot().state).toBe('streaming');
    expect(streams.statusOf(id)?.getSnapshot().endMessage).toBeUndefined();
  });

  it('can read the log again more than once: each reading is made from the one before, so the session ends up with the options of the last', () => {
    const { streams, target } = harness();
    const given = target(running(), running(), running(), running());
    const id = streams.open(given)?.id ?? '';
    streams.reopen(id, { since: '5m' });
    streams.reopen(id, { previous: true });
    streams.reopen(id, { since: '24h', previous: false });
    const last = given.open.mock.calls[3]?.[0];
    expect(minutesAgo(last?.since)).toBe(24 * 60);
    expect(last?.previous).toBe(false);
    expect(streams.recordOf(id)).toMatchObject({ previous: false });
    expect(streams.recordOf(id)?.since?.id).toBe('24h');
  });
});

describe('the status a view reads after a reading', () => {
  it("is the same store, with the new feed's status: its listeners are told once when the session has the new feed, and again for what the new feed says; the old feed is not heard", () => {
    const { streams, target } = harness();
    const first = running();
    const next = running();
    const id = streams.open(target(first, next))?.id ?? '';
    const status = streams.statusOf(id);
    const heard = vi.fn();
    status?.subscribe(heard);
    streams.reopen(id, { previous: true });
    expect(streams.statusOf(id)).toBe(status);
    expect(heard).toHaveBeenCalledTimes(1);
    expect(status?.getSnapshot()).toBe(next.getSnapshot());
    next.set({ endMessage: 'Something' });
    expect(heard).toHaveBeenCalledTimes(2);
    expect(status?.getSnapshot()).toBe(next.getSnapshot());
    first.set({ endMessage: 'Late news of a stream that went' });
    expect(heard).toHaveBeenCalledTimes(2);
  });

  it("says what the session's feeds said they support while the new feed says nothing yet: a feed that was just opened has not heard from its plugin, and the controls must not go for a moment", () => {
    const { streams, target } = harness();
    const next = running({ options: undefined });
    const id = streams.open(target(running(), next))?.id ?? '';
    streams.reopen(id, { previous: true });
    expect(next.getSnapshot().options).toBeUndefined();
    expect(streams.statusOf(id)?.getSnapshot().options).toEqual(OPTIONS);
    expect(streams.recordOf(id)?.options).toEqual(OPTIONS);
    // The status is the same object until something in it changes.
    expect(streams.statusOf(id)?.getSnapshot()).toBe(streams.statusOf(id)?.getSnapshot());
  });

  it('says what the new feed says when it says it, and no longer what the old one did', () => {
    const { streams, target } = harness();
    const next = running({ options: undefined });
    const id = streams.open(target(running(), next))?.id ?? '';
    streams.reopen(id, { previous: true });
    next.set({ options: { since: { label: 'From' } } });
    expect(streams.statusOf(id)?.getSnapshot().options).toEqual({ since: { label: 'From' } });
    expect(streams.recordOf(id)?.options).toEqual({ since: { label: 'From' } });
  });

  it("is what the first feed says, untouched, until a reading is made: the status is the feed's own object", () => {
    const { streams, target } = harness();
    const first = running();
    const id = streams.open(target(first))?.id ?? '';
    expect(streams.statusOf(id)?.getSnapshot()).toBe(first.getSnapshot());
  });
});

describe('the listing a view reads across a reading', () => {
  const listing: readonly LogSourceListing[] = [
    { id: 'a', label: 'a', state: 'streaming' },
    { id: 'b', label: 'b', state: 'ended', message: 'No previous instance' },
  ];
  const dimensions = [{ key: 'unit', label: 'Unit' }];
  const statusOf = (streams: LogStreams, id: string) => streams.statusOf(id)?.getSnapshot();

  it('is the sources the feed that went listed, with their dimensions, while the new feed lists none of its own: the strip does not lose its chips for the time the new feed takes to say its sources', () => {
    const { streams, target } = harness();
    const id = streams.open(target(running({ sources: listing, dimensions }), running()))?.id ?? '';
    expect(statusOf(streams, id)?.carried).toBeUndefined();
    streams.reopen(id, { previous: true });
    const status = statusOf(streams, id);
    expect(status?.carried).toEqual({ sources: listing, dimensions });
    // What the feed says of itself is what it says: no sources yet. A fact (every source ended) is read from that, never from what was carried.
    expect(status?.sources).toBeUndefined();
    expect(statusOf(streams, id)).toBe(status);
  });

  it("is the new feed's own once it lists sources, and no longer the one that went", () => {
    const { streams, target } = harness();
    const next = running();
    const id = streams.open(target(running({ sources: listing, dimensions }), next))?.id ?? '';
    streams.reopen(id, { previous: true });
    const heard = vi.fn();
    streams.statusOf(id)?.subscribe(heard);
    const own: readonly LogSourceListing[] = [{ id: 'c', label: 'c', state: 'streaming' }];
    next.set({ sources: own });
    expect(heard).toHaveBeenCalled();
    expect(statusOf(streams, id)?.carried).toBeUndefined();
    expect(statusOf(streams, id)?.sources).toBe(own);
  });

  it('is no longer carried once the new feed says its counts, whether it lists sources or not: a feed that has told its totals has said what its sources are', () => {
    const { streams, target } = harness();
    const next = running();
    const id = streams.open(target(running({ sources: listing, dimensions }), next))?.id ?? '';
    streams.reopen(id, { previous: true });
    expect(statusOf(streams, id)?.carried).toBeDefined();
    next.set({
      summary: { total: 0, selected: 0, streaming: 0, limit: 20, ceiling: 100, revision: 1 },
    });
    expect(statusOf(streams, id)?.carried).toBeUndefined();
  });

  it("is nothing when the feed that went listed none, and nothing once the new feed is over: a log that ended or failed is the view's own filter over the lines it holds", () => {
    const { streams, target } = harness();
    const id = streams.open(target(running(), running()))?.id ?? '';
    streams.reopen(id, { previous: true });
    expect(statusOf(streams, id)?.carried).toBeUndefined();
    const next = running();
    const other =
      streams.open({ ...target(running({ sources: listing, dimensions }), next), id: 'other' })
        ?.id ?? '';
    streams.reopen(other, { previous: true });
    expect(statusOf(streams, other)?.carried).toBeDefined();
    next.set({ state: 'ended' });
    expect(statusOf(streams, other)?.carried).toBeUndefined();
    const stopped = running();
    const third =
      streams.open({ ...target(running({ sources: listing, dimensions }), stopped), id: 'third' })
        ?.id ?? '';
    streams.reopen(third, { previous: true });
    streams.stopOf(third)?.();
    expect(statusOf(streams, third)?.carried).toBeUndefined();
  });

  it('stays across a second reading while no feed has listed its own: what the strip showed is what it goes on showing', () => {
    const { streams, target } = harness();
    const id =
      streams.open(target(running({ sources: listing, dimensions }), running(), running()))?.id ??
      '';
    streams.reopen(id, { previous: true });
    streams.reopen(id, { previous: false });
    expect(statusOf(streams, id)?.carried).toEqual({ sources: listing, dimensions });
  });

  it('is the listing of the feed that went at the second reading when that one listed its own', () => {
    const { streams, target } = harness();
    const next = running();
    const own: readonly LogSourceListing[] = [{ id: 'c', label: 'c', state: 'streaming' }];
    const id =
      streams.open(target(running({ sources: listing, dimensions }), next, running()))?.id ?? '';
    streams.reopen(id, { previous: true });
    next.set({ sources: own, dimensions: [] });
    streams.reopen(id, { previous: false });
    expect(statusOf(streams, id)?.carried).toEqual({ sources: own, dimensions: [] });
  });
});

describe('opening a target for the first time', () => {
  it("takes no range and no previous instance from the options: those are the reader's, and come only through a reading", () => {
    const { streams, target } = harness();
    const given = target(running());
    const options: LogOpenOptions = { selection: ONLY_A, limit: 40 };
    const id = streams.open(given, options)?.id ?? '';
    expect(streams.recordOf(id)).toMatchObject({
      selection: ONLY_A,
      limit: 40,
      since: undefined,
      previous: false,
    });
  });
});
