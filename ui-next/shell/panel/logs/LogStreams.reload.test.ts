import type { LogSessionOpenOptions, SignalLogRequest } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it, vi } from 'vitest';
import { createPanelStore, restorePanel, serialise, type PanelStore } from '../../core/panel';
import { DEFAULT_SELECTION } from './catalog';
import type { LogTarget } from './feed';
import { sessionLogKeep } from './kept';
import { createLogStreams, type LogStreams } from './LogStreams';
import { fakeFeed, type FakeFeed } from './testing';
import { LOGS_TOOL } from './tool';

// A window that loads again while logs are open (it was reloaded, or its page crashed): the host went on holding each log, and the same tab has it again.

const request = (over: Partial<SignalLogRequest> = {}): SignalLogRequest => ({
  plugin: 'acme',
  connection: 'conn-1',
  signal: 'acme.logs',
  tail: 1000,
  ...over,
});

const PLUGIN = [{ id: 'acme', tools: [] }];

type Window = {
  readonly store: PanelStore;
  readonly streams: LogStreams;
  readonly opened: ReturnType<
    typeof vi.fn<(asked: SignalLogRequest, options?: LogSessionOpenOptions) => FakeFeed>
  >;
  /** The sessions that the start of the window was asked to leave alone, and those that were closed. */
  readonly spared: string[];
  readonly closed: string[];
};

/** A feed whose log the host holds for the session `id`, which changes when its connection to the host was made again. */
const held = (id: string, over: Partial<SignalLogRequest> = {}) => {
  let session = id;
  const feed: FakeFeed = {
    ...fakeFeed({ state: 'streaming' }),
    handover: () => ({ session, request: request(over) }),
  };
  return {
    feed,
    reconnect: (to: string) => {
      session = to;
      feed.set({});
    },
  };
};

/** One browser tab: its sessionStorage and the saved panel live from one load of the window to the next. */
function browser() {
  const stored = new Map<string, string>();
  const sessionStorage = {
    getItem: (key: string) => stored.get(key) ?? null,
    setItem: (key: string, value: string) => {
      stored.set(key, value);
    },
  };
  let saved: unknown;
  let ids = 0;
  let current: Window | undefined;
  return {
    load: (plugins: Parameters<PanelStore['syncPlugins']>[0] = PLUGIN): Window => {
      const restored =
        saved === undefined
          ? undefined
          : restorePanel(JSON.parse(JSON.stringify(saved)), { now: 5 });
      const store = createPanelStore({
        now: () => 10,
        ...(restored?.ok === true ? { initial: restored.state } : {}),
      });
      store.registerTool(LOGS_TOOL);
      store.syncPlugins(plugins);
      const spared: string[] = [];
      const closed: string[] = [];
      const opened = vi.fn(
        (_: SignalLogRequest, options?: LogSessionOpenOptions) =>
          held(`${options?.resume ?? 'new'}+`).feed,
      );
      const streams = createLogStreams(store, {
        newId: () => `log-${String(++ids)}`,
        warn: vi.fn(),
        keep: {
          ...sessionLogKeep({ sessionStorage }),
          open: opened,
          spare: (sessions) => spared.push(...sessions),
          close: async (session) => {
            closed.push(session);
          },
        },
      });
      streams.attach();
      current = { store, streams, opened, spared, closed };
      return current;
    },
    /** The page is gone: nothing of it runs any more, and only what was saved is there. */
    crash: () => {
      saved = current === undefined ? undefined : serialise(current.store.getSnapshot());
    },
  };
}

const target = (feed: FakeFeed, id = 'deployment/worker'): LogTarget => ({
  plugin: 'acme',
  id,
  title: 'worker',
  scope: 'north',
  resource: { label: 'Deployment worker', kind: 'Deployment' },
  open: () => feed,
});

describe('a window that loads again with a log open', () => {
  it('has the log that the host held in the same tab, without being asked', () => {
    const tab = browser();
    const id = tab.load().streams.open(target(held('host-1').feed))?.id ?? '';
    tab.crash();

    const { store, streams, opened, spared, closed } = tab.load();
    expect(spared).toEqual(['host-1']);
    expect(opened).toHaveBeenCalledOnce();
    expect(opened).toHaveBeenCalledWith(
      expect.objectContaining({ ...request(), selection: DEFAULT_SELECTION }),
      { resume: 'host-1' },
    );
    expect(Object.keys(store.getSnapshot().sessions)).toEqual([id]);
    expect(store.getSnapshot().sessions[id]).toMatchObject({
      state: 'running',
      cause: '',
      title: 'worker',
      scope: 'north',
    });
    expect(streams.recordOf(id)).toMatchObject({
      id: 'deployment/worker',
      resource: { label: 'Deployment worker' },
    });
    expect(closed).toEqual([]);
    expect(streams.takeFocus(id)).toBe(false);
  });

  it('waits for the plugin of the log, as a log that starts', () => {
    const tab = browser();
    const id = tab.load().streams.open(target(held('host-1').feed))?.id ?? '';
    tab.crash();
    const { store, streams, opened } = tab.load([]);
    const told = vi.fn();
    streams.subscribeFeeds(told);
    expect(opened).not.toHaveBeenCalled();
    expect(store.getSnapshot().sessions[id]?.state).toBe('starting');
    store.syncPlugins(PLUGIN);
    expect(opened).toHaveBeenCalledOnce();
    expect(told).toHaveBeenCalled();
    expect(streams.feedOf(id)).toBeDefined();
  });

  it('has it again after a second reload, and a log whose stream had ended, but none that was stopped', () => {
    const tab = browser();
    const { streams } = tab.load();
    const over = held('host-over');
    streams.open(target(over.feed, 'over'));
    over.feed.set({ state: 'ended' });
    const stopped = streams.open(target(held('host-stopped').feed, 'stopped'))?.id ?? '';
    streams.stopOf(stopped)?.();
    tab.crash();
    expect(tab.load().spared).toEqual(['host-over']);
    tab.crash();
    const third = tab.load();
    expect(third.spared).toEqual(['host-over+']);
    expect(third.streams.feedOf(stopped)).toBeUndefined();
    expect(third.store.getSnapshot().sessions[stopped]?.state).toBe('ended');
  });

  it('knows the session that a connection to the host that was made again gave the log', () => {
    const tab = browser();
    const { feed, reconnect } = held('host-1');
    tab.load().streams.open(target(feed));
    reconnect('host-2');
    tab.crash();
    expect(tab.load().spared).toEqual(['host-2']);
  });

  it('reads the log as the reader had it, and anew when the reader changes that', async () => {
    const tab = browser();
    const first = tab.load();
    const options = { since: { label: 'Since' }, previous: { label: 'Previous' } };
    const feeds = [held('host-1'), held('host-2', { since: new Date(1000), tail: undefined })].map(
      ({ feed }) => feed,
    );
    for (const feed of feeds) {
      feed.set({ options });
    }

    const id = first.streams.open({ ...target(feeds[0]), open: () => feeds.shift()! })?.id ?? '';
    expect(first.streams.reopen(id, { since: '15m' })).toEqual({ status: 'reopened' });
    const { since } = first.streams.recordOf(id) ?? {};
    tab.crash();

    const { streams, opened } = tab.load();
    expect(opened).toHaveBeenLastCalledWith(expect.objectContaining({ since: new Date(1000) }), {
      resume: 'host-2',
    });
    expect(streams.recordOf(id)).toMatchObject({ since, previous: false });
    expect(streams.reopen(id, { since: null })).toEqual({ status: 'reopened' });
    const [asked, options2] = opened.mock.lastCall ?? [];
    expect([asked?.since, asked?.previous, options2]).toEqual([undefined, false, undefined]);
  });

  it('closes the log in the host when its tab is closed before the plugin is there', () => {
    const tab = browser();
    const id = tab.load().streams.open(target(held('host-1').feed))?.id ?? '';
    tab.crash();
    const { store, closed } = tab.load([]);
    store.closeSession(id);
    expect(closed).toEqual(['host-1']);
    tab.crash();
    expect(tab.load().spared).toEqual([]);
  });

  it('keeps nothing of a stream that the host does not hold', () => {
    const tab = browser();
    const id = tab.load().streams.open(target(fakeFeed({ state: 'streaming' })))?.id ?? '';
    tab.crash();
    const { store, spared, opened } = tab.load();
    expect(spared).toEqual([]);
    expect(opened).not.toHaveBeenCalled();
    expect(store.getSnapshot().sessions[id]?.cause).toBe(
      'The session ended when the app restarted.',
    );
  });
});
