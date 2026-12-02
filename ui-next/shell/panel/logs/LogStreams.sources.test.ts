import { afterEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, type PanelStore } from '../../core/panel';
import { DEFAULT_SELECTION, type LogSelectionResult, type LogSourceCatalog, type LogSourceSelection } from './catalog';
import type { LogOpenOptions, LogTarget } from './feed';
import { createLogStreams, type LogStreams } from './LogStreams';
import { fakeFeed, type FakeFeed } from './testing';
import { LOGS_TOOL } from './tool';

// What the registry holds for a session that streams a set of sources (LOGS-MS S4b): the options a target is reopened with and are passed on to the plugin's `open`, the selection and the limit the session has (kept in the
// host's record of it, so a reopening can start from them), the call that changes them, and the status of the stream, which the body reads from the registry and so adds no listener to the feed. Against the real panel
// model, with invented plugins and feeds.

type Harness = {
  readonly store: PanelStore;
  readonly streams: LogStreams;
  readonly warn: ReturnType<typeof vi.fn<(message: string, error?: unknown) => void>>;
  readonly target: (feed: FakeFeed, patch?: Partial<LogTarget>) => LogTarget;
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
    target: (feed, patch = {}) => ({ plugin: 'acme', id: 'item/orders-api/app', title: 'orders-api/app', scope: 'north', open: () => feed, ...patch }),
  };
}

afterEach(() => {
  vi.restoreAllMocks();
});

/** The calls of a catalog, each answered by the test when it chooses. */
function catalogOf(): { readonly catalog: LogSourceCatalog; readonly select: ReturnType<typeof vi.fn<LogSourceCatalog['select']>> } {
  const select = vi.fn<LogSourceCatalog['select']>(async () => Promise.resolve({ revision: 2, limit: 20 }));
  const catalog: LogSourceCatalog = {
    list: vi.fn<LogSourceCatalog['list']>(async () => Promise.resolve({ sources: [], next: undefined, revision: 1 })),
    facetValues: vi.fn<LogSourceCatalog['facetValues']>(async () => Promise.resolve({ values: [], next: undefined })),
    select,
  };
  return { catalog, select };
}

const ONLY_A: LogSourceSelection = { rules: [], include: ['orders-api/app'], exclude: [] };

describe('opening a target with the options the host reopens it with', () => {
  it('gives the target\'s `open` the options as they are: the selection and the limit the session had, the time to start from, and the previous instance', () => {
    const { streams, target } = harness();
    const feed = fakeFeed();
    const given = target(feed);
    const open = vi.spyOn(given, 'open');
    const options: LogOpenOptions = { selection: ONLY_A, limit: 40, since: new Date(1_000), previous: true };
    expect(streams.open(given, options)).toBeDefined();
    expect(open).toHaveBeenCalledTimes(1);
    expect(open).toHaveBeenCalledWith(options);
  });

  it('calls `open` with no argument for a target that is opened for the first time: a plugin that wrote its `open` before the options sees nothing new', () => {
    const { streams, target } = harness();
    const given = target(fakeFeed());
    const open = vi.spyOn(given, 'open');
    streams.open(given);
    expect(open).toHaveBeenCalledWith();
  });

  it('starts a session on the default selection and no limit of its own when it is opened for the first time, and keeps them in its record', () => {
    const { streams, target } = harness();
    const id = streams.open(target(fakeFeed()))?.id ?? '';
    expect(streams.recordOf(id)).toMatchObject({ selection: DEFAULT_SELECTION, limit: undefined });
    expect(DEFAULT_SELECTION).toEqual({ rules: [{ defaultsOnly: true }], include: [], exclude: [] });
  });

  it('starts a session that is reopened on the selection and the limit it was reopened with: they are what its record holds', () => {
    const { streams, target } = harness();
    const id = streams.open(target(fakeFeed()), { selection: ONLY_A, limit: 40 })?.id ?? '';
    expect(streams.recordOf(id)).toMatchObject({ selection: ONLY_A, limit: 40 });
  });
});

describe('changing the sources a session streams', () => {
  it('asks the feed to select them, with the limit when there is one, and answers what the feed answered', async () => {
    const { streams, target } = harness();
    const { catalog, select } = catalogOf();
    select.mockResolvedValueOnce({ revision: 7, limit: 40 });
    const id = streams.open(target(fakeFeed({ state: 'streaming', catalog })))?.id ?? '';
    await expect(streams.select(id, ONLY_A, 40)).resolves.toEqual({ revision: 7, limit: 40 });
    expect(select).toHaveBeenCalledWith(ONLY_A, 40);
    await streams.select(id, DEFAULT_SELECTION);
    expect(select).toHaveBeenLastCalledWith(DEFAULT_SELECTION, undefined);
  });

  it('keeps the selection and the limit the feed answered (it may clamp the limit) in the record of the session, once it did', async () => {
    const { streams, target } = harness();
    const { catalog, select } = catalogOf();
    const answer = Promise.withResolvers<LogSelectionResult>();
    select.mockReturnValueOnce(answer.promise);
    const id = streams.open(target(fakeFeed({ state: 'streaming', catalog })))?.id ?? '';
    const pending = streams.select(id, ONLY_A, 500);
    expect(streams.recordOf(id)).toMatchObject({ selection: DEFAULT_SELECTION, limit: undefined });
    answer.resolve({ revision: 3, limit: 100 });
    await pending;
    expect(streams.recordOf(id)).toMatchObject({ selection: ONLY_A, limit: 100 });
  });

  it('keeps the limit the session had when the call leaves it out: the feed keeps its limit and answers it', async () => {
    const { streams, target } = harness();
    const { catalog, select } = catalogOf();
    select.mockResolvedValueOnce({ revision: 2, limit: 30 });
    const id = streams.open(target(fakeFeed({ state: 'streaming', catalog })), { selection: DEFAULT_SELECTION, limit: 30 })?.id ?? '';
    await streams.select(id, ONLY_A);
    expect(select).toHaveBeenCalledWith(ONLY_A, undefined);
    expect(streams.recordOf(id)).toMatchObject({ selection: ONLY_A, limit: 30 });
  });

  it('leaves the record as it was, and tells the caller, when the feed refuses', async () => {
    const { streams, target } = harness();
    const { catalog, select } = catalogOf();
    select.mockRejectedValueOnce(new Error('The log session is closed.'));
    const id = streams.open(target(fakeFeed({ state: 'streaming', catalog })), { selection: DEFAULT_SELECTION, limit: 30 })?.id ?? '';
    await expect(streams.select(id, ONLY_A, 40)).rejects.toThrow('The log session is closed.');
    expect(streams.recordOf(id)).toMatchObject({ selection: DEFAULT_SELECTION, limit: 30 });
  });

  it('keeps what the latest call chose when the answers come in the other order', async () => {
    const { streams, target } = harness();
    const { catalog, select } = catalogOf();
    const answers = [Promise.withResolvers<LogSelectionResult>(), Promise.withResolvers<LogSelectionResult>()];
    select.mockReturnValueOnce(answers[0]?.promise ?? Promise.reject(new Error('no answer'))).mockReturnValueOnce(answers[1]?.promise ?? Promise.reject(new Error('no answer')));
    const id = streams.open(target(fakeFeed({ state: 'streaming', catalog })))?.id ?? '';
    const first = streams.select(id, ONLY_A, 10);
    const second = streams.select(id, DEFAULT_SELECTION, 20);
    answers[1]?.resolve({ revision: 5, limit: 20 });
    await second;
    answers[0]?.resolve({ revision: 4, limit: 10 });
    await first;
    expect(streams.recordOf(id)).toMatchObject({ selection: DEFAULT_SELECTION, limit: 20 });
  });

  it('rejects, and asks nothing of the feed, for a session whose feed has no calls to choose with, for one that ended, and for one that is not here', async () => {
    const { streams, target } = harness();
    const plain = streams.open(target(fakeFeed({ state: 'streaming' }), { id: 'plain' }))?.id ?? '';
    await expect(streams.select(plain, ONLY_A)).rejects.toThrow('cannot choose its sources');
    const { catalog, select } = catalogOf();
    const ended = streams.open(target(fakeFeed({ state: 'streaming', catalog }), { id: 'ended' }))?.id ?? '';
    streams.stopOf(ended)?.();
    await expect(streams.select(ended, ONLY_A)).rejects.toThrow('has ended');
    expect(select).not.toHaveBeenCalled();
    await expect(streams.select('nobody', ONLY_A)).rejects.toThrow('no log session');
  });
});

describe('the status of a session\'s stream', () => {
  it('is the feed\'s own, the same object until it changes, and its listeners are told when it does', () => {
    const { streams, target } = harness();
    const feed = fakeFeed({ state: 'streaming' });
    const id = streams.open(target(feed))?.id ?? '';
    const status = streams.statusOf(id);
    expect(status).toBeDefined();
    const first = status?.getSnapshot();
    expect(first).toBe(feed.getSnapshot());
    expect(status?.getSnapshot()).toBe(first);
    const heard = vi.fn();
    status?.subscribe(heard);
    feed.set({ summary: { streaming: 1, limit: 20, ceiling: 100, revision: 1 } });
    expect(heard).toHaveBeenCalledTimes(1);
    expect(status?.getSnapshot()).toBe(feed.getSnapshot());
    expect(status?.getSnapshot()).not.toBe(first);
  });

  it('adds no listener to the feed: the registry\'s one is the only one, however many bodies read the status', () => {
    const { streams, target } = harness();
    const feed = fakeFeed({ state: 'streaming' });
    const id = streams.open(target(feed))?.id ?? '';
    expect(feed.listeners()).toBe(1);
    const stops = [streams.statusOf(id)?.subscribe(() => undefined), streams.statusOf(id)?.subscribe(() => undefined)];
    expect(feed.listeners()).toBe(1);
    for (const stop of stops) {
      stop?.();
    }

    expect(feed.listeners()).toBe(1);
  });

  it('is one object for a session, so a view that subscribes to it is not made to subscribe again', () => {
    const { streams, target } = harness();
    const id = streams.open(target(fakeFeed()))?.id ?? '';
    expect(streams.statusOf(id)).toBe(streams.statusOf(id));
    expect(streams.statusOf(id)?.subscribe).toBe(streams.statusOf(id)?.subscribe);
    expect(streams.statusOf('nobody')).toBeUndefined();
  });

  it('stops telling a listener that unsubscribed, and tells the others', () => {
    const { streams, target } = harness();
    const feed = fakeFeed({ state: 'streaming' });
    const status = streams.statusOf(streams.open(target(feed))?.id ?? '');
    const gone = vi.fn();
    const stays = vi.fn();
    const stop = status?.subscribe(gone);
    status?.subscribe(stays);
    stop?.();
    stop?.();
    feed.set({ endMessage: undefined, dimensions: [{ key: 'group', label: 'Group' }] });
    expect(gone).not.toHaveBeenCalled();
    expect(stays).toHaveBeenCalledTimes(1);
  });

  it('says how the stream ended when the registry closes it: the status it reads is the closed feed\'s, and its listeners are told once', () => {
    const { streams, target } = harness();
    const feed = fakeFeed({
      state: 'streaming',
      close: () => {
        feed.set({ state: 'ended', endMessage: 'The read ended: 3 sources were not read.' });
      },
    });
    const id = streams.open(target(feed))?.id ?? '';
    const status = streams.statusOf(id);
    const heard = vi.fn();
    status?.subscribe(heard);
    streams.stopOf(id)?.();
    expect(status?.getSnapshot()).toMatchObject({ state: 'ended', endMessage: 'The read ended: 3 sources were not read.' });
    expect(heard).toHaveBeenCalledTimes(1);
  });
});

describe('a feed that has calls to choose sources with', () => {
  it('is refused, and closed, when they are not a catalog: a plugin\'s mistake, which the host names', () => {
    const { streams, target, warn, store } = harness();
    const feed = fakeFeed({ state: 'streaming' });
    const broken = { ...feed, sources: { select: () => undefined } } as unknown as FakeFeed;
    expect(streams.open(target(broken))).toBeUndefined();
    expect(feed.closed()).toBe(1);
    expect(warn).toHaveBeenCalledWith(expect.stringContaining('list, facetValues and select'));
    expect(Object.keys(store.getSnapshot().sessions)).toEqual([]);
  });

  it('is the feed the registry gives back, by identity, with its calls', () => {
    const { streams, target } = harness();
    const { catalog } = catalogOf();
    const feed = fakeFeed({ state: 'streaming', catalog });
    const id = streams.open(target(feed))?.id ?? '';
    expect(streams.feedOf(id)).toBe(feed);
    expect(streams.feedOf(id)?.sources).toBe(catalog);
  });
});
