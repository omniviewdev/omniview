// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as WailsRuntime from '@wailsio/runtime';

// The follower of a page, made as the page makes it (`graphHistoryFollower`): over the platform's own functions, and not over stand-ins. Every other test of the follower hands it a `schedule` and a `delay` of its own, so none of them ran what a page runs. One of the page's
// was `queueMicrotask` stored as a member of the dependencies and called as `deps.schedule(task)`, which a browser refuses ("Illegal invocation") because the receiver is not the page's own, and which Node's `queueMicrotask`, the one these tests would have run, does not
// refuse. So the platform's functions here are made to refuse what a browser refuses.

type HostEvent = { readonly name: string; readonly data: unknown; readonly sender?: string };

const wails = vi.hoisted(() => ({
  handlers: [] as Array<(event: HostEvent) => void>,
  asked: [] as unknown[],
  unwatched: [] as string[],
  read: [] as Array<{ readonly token: string; readonly cursor: string }>,
  refusals: 0,
}));

vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<typeof WailsRuntime>()),
  Events: {
    On: (_name: string, handler: (event: HostEvent) => void) => {
      wails.handlers.push(handler);
      return () => {
        wails.handlers.splice(wails.handlers.indexOf(handler), 1);
      };
    },
  },
}));

vi.mock('./graph-query-client', () => ({
  Watch: async (request: unknown) => {
    wails.asked.push(request);
    if (wails.refusals > 0) {
      wails.refusals -= 1;
      throw new Error('refused');
    }

    return { token: `watch-${String(wails.asked.length)}`, cursor: 'cursor' };
  },
  WatchNext: async (token: string, cursor: string) => {
    wails.read.push({ token, cursor });
    return {
      cursor: 'cursor-after',
      more: false,
      coverage: {},
      truncation: {},
      nodes: [{}],
      edges: [],
      keys: [],
      runs: [],
      state: { recording: false, record: false },
    };
  },
  Unwatch: async (token: string) => {
    wails.unwatched.push(token);
  },
}));

const NORTH = { pluginID: 'acme', connectionID: 'north' };
const EVERYTHING = { data: true, recording: true, record: true };

/**
 * A function of the platform as a browser makes it: called on anything but the page's global object, or on nothing (as a function that is called as itself is), it works; called on any other object it is refused.
 */
function platform<Arguments extends unknown[], Result>(name: string, real: (...args: Arguments) => Result): (...args: Arguments) => Result {
  return function (this: unknown, ...args: Arguments): Result {
    if (this !== undefined && this !== null && this !== globalThis) {
      throw new TypeError(`Illegal invocation: ${name} was called on ${Object.prototype.toString.call(this)}`);
    }

    return real(...args);
  };
}

const drain = async (): Promise<void> => {
  for (let step = 0; step < 10; step++) {
    await Promise.resolve();
  }
};

const heardOf = (calls: unknown[]) => (change: unknown) => calls.push(change);

async function follower() {
  const module = await import('./graph-history-changes');
  return module.graphHistoryFollower();
}

describe('the follower a page makes', () => {
  const reported = vi.fn();
  let stops: Array<() => void> = [];

  beforeEach(() => {
    vi.resetModules();
    wails.handlers.length = 0;
    wails.asked.length = 0;
    wails.unwatched.length = 0;
    wails.read.length = 0;
    wails.refusals = 0;
    reported.mockReset();
    stops = [];
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    vi.stubGlobal('queueMicrotask', platform('queueMicrotask', globalThis.queueMicrotask.bind(globalThis)));
    vi.stubGlobal('setTimeout', platform('setTimeout', globalThis.setTimeout));
    vi.stubGlobal('clearTimeout', platform('clearTimeout', globalThis.clearTimeout));
    vi.stubGlobal('reportError', reported);
  });

  afterEach(() => {
    for (const stop of stops) {
      stop();
    }

    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  it('refuses what a browser refuses: a function of the platform that is called through a member of an object', () => {
    const members = { schedule: globalThis.queueMicrotask, delay: globalThis.setTimeout, cancel: globalThis.clearTimeout };
    expect(() => {
      members.schedule(() => undefined);
    }).toThrow('Illegal invocation');
    expect(() => {
      members.delay(() => undefined, 0);
    }).toThrow('Illegal invocation');
    expect(() => {
      members.cancel(0);
    }).toThrow('Illegal invocation');
    expect(() => {
      globalThis.queueMicrotask(() => undefined);
    }, 'called as itself it works').not.toThrow();
  });

  it('tells a page when the host grants its watch, and when the host says that something changed', async () => {
    const page = await follower();
    const told: unknown[] = [];
    const lives: boolean[] = [];
    stops.push(page.onChange(NORTH, heardOf(told), { data: true }), page.onLive(NORTH, (live) => lives.push(live)));
    await drain();
    expect(told, 'told once, with everything, as the grant is read').toEqual([EVERYTHING]);
    expect(lives).toEqual([false, true]);

    expect(wails.handlers).toHaveLength(1);
    wails.handlers[0]?.({ name: 'resource/graph-watch/changed', data: { token: 'watch-1', data: true } });
    await drain();
    expect(told, 'and told again of what the host said').toEqual([EVERYTHING, { data: true, recording: false, record: false }]);
    expect(lives).toEqual([false, true]);
    expect(reported).not.toHaveBeenCalled();
    expect(wails.read, 'a nudge that names its watch is told as it came, and nothing is read for it').toEqual([]);
  });

  it('reads its watches when it is told what reaches every page of a browser, and tells the page what the read says', async () => {
    const page = await follower();
    const told: unknown[] = [];
    stops.push(page.onChange(NORTH, heardOf(told), { data: true }));
    await drain();
    told.length = 0;

    wails.handlers[0]?.({ name: 'resource/graph-watch/changed', data: {} });
    await drain();
    expect(wails.read).toEqual([{ token: 'watch-1', cursor: 'cursor' }]);
    expect(told, 'what the read of the watch says changed is told to the page').toEqual([{ data: true, recording: false, record: false }]);
  });

  it('holds no timer and reads nothing while the page is hidden, and lets go of every watch it took when the page is hidden for good', async () => {
    const page = await follower();
    stops.push(page.onChange(NORTH, () => undefined, { data: true }), page.onChange({ pluginID: 'acme', connectionID: 'south' }, () => undefined), page.onChange(undefined, () => undefined));
    await drain();
    expect(wails.asked, 'one watch for each connection followed').toHaveLength(3);

    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' });
    try {
      document.dispatchEvent(new Event('visibilitychange'));
      expect(vi.getTimerCount(), 'a hidden page holds no timer, at the moment it is hidden').toBe(0);
      wails.handlers[0]?.({ name: 'resource/graph-watch/changed', data: {} });
      wails.handlers[0]?.({ name: 'resource/graph-watch/changed', data: { token: 'watch-1', data: true } });
      await drain();
      expect(vi.getTimerCount()).toBe(0);
      expect(wails.read, 'and reads nothing').toEqual([]);

      window.dispatchEvent(new Event('pagehide'));
      await drain();
      expect(wails.unwatched.toSorted(), 'every watch is let go of: as many as were taken').toEqual(['watch-1', 'watch-2', 'watch-3']);
    } finally {
      delete (document as { visibilityState?: unknown }).visibilityState;
    }
  });

  it('asks again through its own timers when the host refuses, and takes the wait back when the page stops', async () => {
    wails.refusals = 1;
    const page = await follower();
    const lives: boolean[] = [];
    const stop = page.onChange(NORTH, () => undefined);
    stops.push(page.onLive(NORTH, (live) => lives.push(live)));
    await drain();
    expect(lives).toEqual([false]);
    expect(vi.getTimerCount(), 'one wait, before the next ask').toBe(1);

    await vi.advanceTimersByTimeAsync(1000);
    await drain();
    expect(wails.asked).toHaveLength(2);
    expect(lives).toEqual([false, true]);
    expect(vi.getTimerCount(), 'once it is granted nothing waits').toBe(0);

    wails.refusals = 1;
    const second = page.onChange({ pluginID: 'acme', connectionID: 'south' }, () => undefined);
    await drain();
    expect(vi.getTimerCount()).toBe(1);
    second();
    expect(vi.getTimerCount(), 'a page that stops takes its wait back').toBe(0);
    stop();
  });

  it('asks for the recording and the record of every connection in the shape the host decodes: no target, not an empty route', async () => {
    const page = await follower();
    stops.push(page.onChange(undefined, () => undefined));
    await drain();
    expect(wails.asked).toHaveLength(1);
    const [request] = wails.asked as [{ readonly load: string }];
    expect(JSON.parse(JSON.stringify(request)) as unknown).toEqual({ state: { pluginID: '', connection: '' }, load: request.load, replaces: '' });
    expect(request.load, 'the page load is named by an identifier the page made').toMatch(/^[0-9a-f-]{36}$/u);
  });

  it('says that it cannot tell a page, and draws it not live, when the platform refuses a turn of the event loop', async () => {
    vi.stubGlobal('queueMicrotask', () => {
      throw new TypeError('Illegal invocation');
    });
    const page = await follower();
    const told: unknown[] = [];
    const lives: boolean[] = [];
    stops.push(page.onChange(NORTH, heardOf(told), { data: true }), page.onLive(NORTH, (live) => lives.push(live)));
    await drain();
    expect(told).toEqual([]);
    expect(lives, 'a page that cannot be told draws that it is not live').toEqual([false, true, false]);
    expect(reported, 'and it is said where the app hears the page\u2019s errors, once').toHaveBeenCalledTimes(1);
    expect(reported.mock.calls[0]?.[0]).toBeInstanceOf(TypeError);
  });
});
