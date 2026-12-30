import type { LogSessionOpenRequest } from '@omniviewdev/runtime/ui/v2';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, restorePanel, serialise, type PanelStore } from '../../core/panel';
import type { LogTarget } from './feed';
import { sessionLogKeep } from './kept';
import { createLogStreams, type LogStreams } from './LogStreams';
import { fakeFeed, type FakeFeed } from './testing';
import { followedAgain, LOGS_TOOL } from './tool';

// A window that loads again while logs are open (its page crashed): what was kept of them, and the same log followed again in the same tab.

const LAST = new Date('2026-12-26T05:22:47.701Z');
const request = (over: Partial<LogSessionOpenRequest> = {}): LogSessionOpenRequest => ({
  plugin: 'acme',
  connection: 'conn-1',
  origins: [{ resourceKey: 'k', resourceId: 'worker' }],
  ...over,
});

type Window = {
  readonly store: PanelStore;
  readonly streams: LogStreams;
  readonly opened: ReturnType<typeof vi.fn<(asked: LogSessionOpenRequest) => FakeFeed>>;
};

/** One browser tab: its sessionStorage and the saved panel live from one load of the window to the next. */
function browser() {
  const held = new Map<string, string>();
  const sessionStorage = {
    getItem: (key: string) => held.get(key) ?? null,
    setItem: (key: string, value: string) => {
      held.set(key, value);
    },
  };
  let saved: unknown;
  let ids = 0;
  let current: Window | undefined;
  return {
    held,
    load: (): Window => {
      const restored =
        saved === undefined
          ? undefined
          : restorePanel(JSON.parse(JSON.stringify(saved)), { now: 5 });
      const store = createPanelStore({
        now: () => 10,
        ...(restored?.ok === true ? { initial: restored.state } : {}),
      });
      store.registerTool(LOGS_TOOL);
      store.syncPlugins([{ id: 'acme', tools: [] }]);
      const opened = vi.fn((_: LogSessionOpenRequest) => fakeFeed({ state: 'streaming' }));
      const streams = createLogStreams(store, {
        newId: () => `log-${String(++ids)}`,
        warn: vi.fn(),
        keep: { ...sessionLogKeep({ sessionStorage }), open: opened },
      });
      streams.attach();
      current = { store, streams, opened };
      return current;
    },
    /** The page crashed: nothing of it runs any more, and only what was saved is there. */
    crash: () => {
      saved = current === undefined ? undefined : serialise(current.store.getSnapshot());
      vi.clearAllTimers();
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
const following = (
  over: Partial<LogSessionOpenRequest> = {},
): { feed: FakeFeed; reads: (asked: LogSessionOpenRequest) => void } => {
  let now = request(over);
  return {
    feed: {
      ...fakeFeed({ state: 'streaming' }),
      continuation: () => ({ request: now, missing: false }),
    },
    reads: (asked) => {
      now = asked;
    },
  };
};

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('a window that loads again with a log open', () => {
  it('offers to follow the log, opens nothing by itself, and reads it on from its latest line in the same tab', () => {
    const tab = browser();
    const first = tab.load();
    const { feed, reads } = following();
    const id = first.streams.open(target(feed))?.id ?? '';
    reads(request({ sinceTime: LAST }));
    vi.advanceTimersByTime(5000);
    tab.crash();

    const second = tab.load();
    expect(second.opened).not.toHaveBeenCalled();
    expect(second.store.getSnapshot().sessions[id]).toMatchObject({
      state: 'ended',
      cause: 'Window reloaded.',
    });
    expect(second.streams.feedOf(id)).toBeUndefined();
    const changed = vi.fn();
    second.streams.subscribeFeeds(changed);
    second.streams.followOf(id)?.();
    expect(second.opened).toHaveBeenCalledOnce();
    expect(second.opened.mock.calls[0]?.[0]).toMatchObject({
      ...request(),
      sinceTime: LAST,
      opening: followedAgain(LAST),
    });
    expect(changed).toHaveBeenCalled();
    expect(Object.keys(second.store.getSnapshot().sessions)).toEqual([id]);
    expect(second.store.getSnapshot().sessions[id]).toMatchObject({
      state: 'running',
      cause: '',
      title: 'worker',
      scope: 'north',
    });
    expect(second.streams.recordOf(id)).toMatchObject({
      id: 'deployment/worker',
      resource: { label: 'Deployment worker' },
    });
    expect(second.streams.followOf(id)).toBeUndefined();
  });

  it('begins with a line that says from when it reads, and the day when it is another one', () => {
    vi.setSystemTime(new Date(2026, 11, 26, 10, 5));
    expect(followedAgain(new Date(2026, 11, 26, 9, 59))).toBe('Followed again · from 9:59 AM');
    expect(followedAgain(new Date(2026, 11, 25, 23, 58))).toBe(
      'Followed again · from Fri 11:58 PM',
    );
    expect(followedAgain(new Date(2026, 11, 26, 9, 59), true)).toBe(
      'Followed again · from 9:59 AM · some lines may be missing',
    );
    expect(followedAgain(undefined)).toBe('Followed again');
  });

  it('offers it again after a second reload, followed or not', () => {
    const tab = browser();
    const id = tab.load().streams.open(target(following().feed))?.id ?? '';
    tab.crash();
    const left = tab.load();
    left.streams.open(target(following().feed, 'deployment/other'));
    tab.crash();
    expect(tab.load().streams.followOf(id)).toBeDefined();
  });

  it('offers nothing for a log that had ended, one that cannot be read on, and one of an app that started again', () => {
    const tab = browser();
    const { streams } = tab.load();
    const { feed } = following();
    const ended = streams.open(target(feed, 'ended'))?.id ?? '';
    const deaf = streams.open(target(fakeFeed({ state: 'streaming' }), 'deaf'))?.id ?? '';
    const live = streams.open(target(following().feed, 'live'))?.id ?? '';
    const over = following().feed;
    const byItself = streams.open(target(over, 'over'))?.id ?? '';
    streams.stopOf(ended)?.();
    over.set({ state: 'ended' });
    // At once: the page crashes before what is kept is brought up to date by the clock.
    tab.crash();
    const second = tab.load();
    expect(
      [ended, byItself, deaf, live].map((id) => second.streams.followOf(id) !== undefined),
    ).toEqual([false, false, false, true]);
    tab.crash();
    tab.held.clear();
    const restarted = tab.load();
    expect(restarted.streams.followOf(live)).toBeUndefined();
    expect(restarted.store.getSnapshot().sessions[live]?.cause).toBe(
      'The session ended when the app restarted.',
    );
  });

  it('forgets a log whose tab is closed, and shows the one that the person opened anew meanwhile', () => {
    const tab = browser();
    const { streams } = tab.load();
    const [closed, twin] = ['closed', 'twin'].map(
      (id) => streams.open(target(following().feed, id))?.id ?? '',
    );
    tab.crash();
    const second = tab.load();
    second.store.closeSession(closed ?? '');
    expect(second.streams.followOf(closed ?? '')).toBeUndefined();
    const anew = second.streams.open(target(following().feed, 'twin'))?.id ?? '';
    second.streams.followOf(twin ?? '')?.();
    expect(second.opened).not.toHaveBeenCalled();
    expect(second.store.getSnapshot().active.logs).toBe(anew);
  });

  it('keeps what is open when the window is let go of, for that may be a reload', () => {
    const tab = browser();
    const { streams, store } = tab.load();
    const stop = streams.attach();
    const id = streams.open(target(following().feed))?.id ?? '';
    const saved = store.getSnapshot();
    stop();
    expect([...tab.held.values()].join('')).toContain(id);
    expect(saved.sessions[id]).toBeDefined();
  });
});
