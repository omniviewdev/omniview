import { describe, expect, it, vi } from 'vitest';
import { createEventsReconnect, type EventsLink, type EventsReconnect } from '../../eventsReconnect';
import { createGraphHistoryFollower, GRAPH_WATCH_MAX_TARGETS, type GraphHistoryFollowed, type GraphHistoryFollower, type GraphHistoryFollowerDeps, type GraphHistoryFollowOptions, type GraphHistorySignal } from './graph-history-changes';
import type { GraphWatchDelta, GraphWatchRequest } from './graph-history';

// The window's follower of the host's nudge, over a stand-in for the host, the page and the events connection. The host grants a watch for each `watch` until it is let go; the nudges are told by `told`; a turn of the event loop is `turn`, and time is what
// `later` lets pass: the wait before an ask that was refused is made again. What a read of a watch (`WatchNext`) says is what the test gave `says`: nothing, until it does.

const NORTH = { pluginID: 'acme', connectionID: 'north' };
const SOUTH = { pluginID: 'acme', connectionID: 'south' };
const EAST = { pluginID: 'globex', connectionID: 'east' };
const WEST = { pluginID: 'globex', connectionID: 'west' };

const settle = async (): Promise<void> => {
  for (let step = 0; step < 16; step++) {
    await Promise.resolve();
  }
};

type Wait = { readonly task: () => void; readonly milliseconds: number; cancelled: boolean; ran: boolean };

/** What a read of a watch says when nothing changed: a cursor, no change, no reset and no state. */
const quiet = (cursor = 'cursor'): GraphWatchDelta =>
  ({
    cursor,
    more: false,
    coverage: { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '', beforeHistoryStart: false, skipped: [] },
    truncation: { truncated: false, causes: [] },
    nodes: [],
    edges: [],
    keys: [],
    runs: [],
    state: { recording: false, record: false },
  }) as unknown as GraphWatchDelta;

/** What a read says when something changed: the flags of the state, a change of what the watch follows, or a reset. */
const changed = (what: { readonly nodes?: number; readonly recording?: boolean; readonly record?: boolean; readonly reset?: boolean; readonly cursor?: string } = {}): GraphWatchDelta => {
  const base = quiet(what.cursor ?? 'cursor-after');
  return {
    ...base,
    nodes: Array.from({ length: what.nodes ?? 0 }, () => ({}) as unknown as GraphWatchDelta['nodes'][number]),
    state: { recording: what.recording ?? false, record: what.record ?? false },
    ...(what.reset === true ? { reset: { cause: 'reach', connections: [] } as GraphWatchDelta['reset'] } : {}),
  } as GraphWatchDelta;
};

function rig(options: { readonly native?: boolean; readonly load?: string; readonly refuse?: boolean; readonly events?: EventsReconnect } = {}) {
  const granted = new Map<string, GraphWatchRequest>();
  const asked: GraphWatchRequest[] = [];
  const released: string[] = [];
  const reads: Array<{ readonly token: string; readonly cursor: string }> = [];
  const reported: unknown[] = [];
  let turnsRefused = false;
  let documentBroken = false;
  let counter = 0;
  let refuse = options.refuse ?? false;
  let says: (token: string) => GraphWatchDelta | undefined = () => quiet();
  let readsRefused = false;
  let readsFail: Error | undefined;
  let watchFail: Error | undefined;
  let deciding: ((request: GraphWatchRequest) => Error | undefined) | undefined;
  let holding: (() => Promise<void>) | undefined;
  let handler: ((payload: unknown) => void) | undefined;
  let listening = 0;
  const document = { visibilityState: 'visible' as 'visible' | 'hidden', listeners: new Map<string, Set<() => void>>() };
  const page = { listeners: new Map<string, Set<() => void>>() };
  const reconnects = new Set<() => void>();
  const links = new Set<(link: EventsLink) => void>();
  let link: EventsLink = 'up';
  const tasks: Array<() => void> = [];
  const waits: Wait[] = [];
  const target = (listeners: Map<string, Set<() => void>>) => ({
    addEventListener: (type: string, listener: () => void): void => {
      const set = listeners.get(type) ?? new Set();
      set.add(listener);
      listeners.set(type, set);
    },
    removeEventListener: (type: string, listener: () => void): void => {
      listeners.get(type)?.delete(listener);
    },
  });
  const deps = {
    watch: async (request: GraphWatchRequest) => {
      asked.push(request);
      if (watchFail !== undefined) {
        throw watchFail;
      }

      const decided = deciding?.(request);
      if (decided !== undefined) {
        throw decided;
      }

      if (refuse) {
        throw new Error('refused');
      }

      counter += 1;
      const token = `watch-${String(counter)}`;
      granted.set(token, request);
      return { token, cursor: `cursor-${String(counter)}` };
    },
    unwatch: async (token: string) => {
      released.push(token);
      granted.delete(token);
    },
    next: async (token: string, cursor: string) => {
      reads.push({ token, cursor });
      await holding?.();
      if (readsFail !== undefined) {
        throw readsFail;
      }

      if (readsRefused) {
        throw new Error('the read was refused');
      }

      return says(token);
    },
    listen: (next: (payload: unknown) => void) => {
      listening += 1;
      handler = next;
      return () => {
        listening -= 1;
        handler = undefined;
      };
    },
    document: Object.defineProperty(target(document.listeners), 'visibilityState', {
      get: () => {
        if (documentBroken) {
          throw new Error('the document is gone');
        }

        return document.visibilityState;
      },
    }),
    page: target(page.listeners),
    onReconnect:
      options.events?.subscribe ??
      ((listener: () => void) => {
        reconnects.add(listener);
        return () => {
          reconnects.delete(listener);
        };
      }),
    observeLink:
      options.events?.observeLink ??
      ((listener: (next: EventsLink) => void) => {
        links.add(listener);
        listener(link);
        return () => {
          links.delete(listener);
        };
      }),
    native: options.native ?? false,
    load: options.load ?? 'load-1',
    schedule: (task: () => void) => {
      if (turnsRefused) {
        throw new TypeError('Illegal invocation');
      }

      tasks.push(task);
    },
    delay: (task: () => void, milliseconds: number) => {
      const wait: Wait = { task, milliseconds, cancelled: false, ran: false };
      waits.push(wait);
      return () => {
        wait.cancelled = true;
      };
    },
    report: (error: unknown) => {
      reported.push(error);
    },
  } as unknown as GraphHistoryFollowerDeps;
  const follower = createGraphHistoryFollower(deps);
  const fire = (listeners: Map<string, Set<() => void>>, type: string): void => {
    for (const listener of [...(listeners.get(type) ?? [])]) listener();
  };
  const pending = (): Wait[] => waits.filter((wait) => !wait.cancelled && !wait.ran);
  return {
    follower,
    granted,
    asked,
    /** What the page let go of at the host, in order: a watch the host let go of itself is none of them. */
    released,
    /** What the follower read of the host, in order. */
    reads,
    /** What the follower said through its report, in order. */
    reported,
    /** What the host's event comes to, with the name of the window that emitted it when it was not the host. */
    told: (payload: unknown, sender?: string): void => {
      handler?.(sender === undefined ? { data: payload } : { data: payload, sender });
    },
    /** What a read of the watch with this token says, from now on. */
    says: (next: (token: string) => GraphWatchDelta | undefined): void => {
      says = next;
    },
    refuseReads: (value: boolean): void => {
      readsRefused = value;
    },
    /** Makes a read refused with this error, or none again. */
    refuseReadsAs: (error: Error | undefined): void => {
      readsFail = error;
    },
    /** Makes the asks refused with this error, or none again. */
    refuseWatchesAs: (error: Error | undefined): void => {
      watchFail = error;
    },
    /** Decides for each ask whether the host refuses it, and with what: an ask it leaves through is granted. None again with `undefined`. */
    decideAsks: (decide: ((request: GraphWatchRequest) => Error | undefined) | undefined): void => {
      deciding = decide;
    },
    /** Runs this before each read answers: it may hold the read. */
    holdReads: (hold: () => Promise<void>): void => {
      holding = hold;
    },
    /** The turns of the event loop that were asked for, run. */
    turn: (): void => {
      for (const task of tasks.splice(0)) task();
    },
    hide: (): void => {
      document.visibilityState = 'hidden';
      fire(document.listeners, 'visibilitychange');
    },
    show: (): void => {
      document.visibilityState = 'visible';
      fire(document.listeners, 'visibilitychange');
    },
    pagehide: (): void => {
      fire(page.listeners, 'pagehide');
    },
    pageshow: (): void => {
      fire(page.listeners, 'pageshow');
    },
    reconnect: (): void => {
      for (const listener of [...reconnects]) listener();
    },
    /** The events connection goes down or comes up, as the transport says it. */
    transportUp: (up: boolean): void => {
      link = up ? 'up' : 'down';
      for (const listener of [...links]) listener(link);
    },
    refuse: (value: boolean): void => {
      refuse = value;
    },
    /** The platform refuses to run a turn of the event loop, as a function that is called on the wrong object does. */
    refuseTurns: (value: boolean): void => {
      turnsRefused = value;
    },
    /** The page can no longer say whether it is shown. */
    breakDocument: (value: boolean): void => {
      documentBroken = value;
    },
    /** The waits that are pending before an ask is made again, in the order they were made. */
    waits: (): number[] => pending().map((wait) => wait.milliseconds),
    /** Lets the earliest wait that is pending end, and lets the host answer what it was asked then. */
    later: async (): Promise<void> => {
      const [wait] = pending();
      if (wait !== undefined) {
        wait.ran = true;
        wait.task();
      }

      await settle();
    },
    holds: () => ({
      events: listening,
      document: [...document.listeners.values()].reduce((count, set) => count + set.size, 0),
      page: [...page.listeners.values()].reduce((count, set) => count + set.size, 0),
      reconnects: reconnects.size,
      transport: links.size,
    }),
  };
}

/** What the host tells a native window of a watch: its token and the flags of what it has to read. */
const nudge = (flags: Partial<{ data: boolean; recording: boolean; record: boolean }>, token = 'watch-1'): Record<string, unknown> => ({ token, ...flags });

/** What the host tells a window of a watch it let go of, for room. */
const ended = (token: string): Record<string, unknown> => ({ token, ended: 'room' });

/** What reaches every page of a browser: a nudge with nothing in it. */
const BARE = {};

const EVERYTHING = { data: true, recording: true, record: true };

const heard = (): { readonly listener: (change: GraphHistorySignal) => void; readonly calls: GraphHistorySignal[] } => {
  const calls: GraphHistorySignal[] = [];
  return { listener: (change) => calls.push(change), calls };
};

type Following = { readonly follower: GraphHistoryFollower; readonly turn: () => void };

/** Follows a connection, waits for the host to grant the watch and takes the catch-up that comes with it: what the page is told from here on is what it is told after. */
async function follow(host: Following, target: GraphHistoryFollowed | undefined, options?: GraphHistoryFollowOptions) {
  const page = heard();
  const stop = host.follower.onChange(target, page.listener, options);
  await settle();
  host.turn();
  page.calls.length = 0;
  return { page, stop };
}

describe('the watches a window takes at the host', () => {
  it('takes one for a connection however many pages follow it, one with data when a page reads, and lets go with the last page', async () => {
    const host = rig();
    const first = host.follower.onChange(NORTH, () => undefined);
    const second = host.follower.onChange(NORTH, () => undefined);
    await settle();
    expect([...host.granted.values()].map((request) => request.changes !== undefined)).toEqual([false]);
    expect(host.asked[0]).toEqual({ state: { pluginID: 'acme', connection: 'north' }, load: 'load-1', replaces: '' });

    const reading = host.follower.onChange(NORTH, () => undefined, { data: true });
    await settle();
    expect([...host.granted.values()].map((request) => request.changes?.connections), 'the watch that reads replaces the one that does not').toEqual([[{ pluginID: 'acme', connection: 'north' }]]);
    expect(host.released).toEqual(['watch-1']);

    first();
    second();
    expect(host.granted.size, 'a page that reads is still there').toBe(1);
    reading();
    await settle();
    expect(host.granted.size).toBe(0);
    expect(host.holds()).toEqual({ events: 0, document: 0, page: 0, reconnects: 0, transport: 0 });
  });

  it('asks for the recording and the record of every connection with no connection, and never for data', async () => {
    const host = rig();
    const stop = host.follower.onChange(undefined, () => undefined, { data: true });
    await settle();
    const [request] = [...host.granted.values()];
    expect(request, 'the request names no connection and no changes').toEqual({ state: { pluginID: '', connection: '' }, load: 'load-1', replaces: '' });
    expect(JSON.stringify(request), 'there is no part that reads data').not.toContain('changes');
    stop();
  });

  it('lets go of a watch that the host grants after the page stopped', async () => {
    const host = rig();
    const stop = host.follower.onChange(NORTH, () => undefined);
    stop();
    await settle();
    expect(host.granted.size).toBe(0);
  });

  it('leaves nothing behind after a hundred pages came and went, and after a reload that did not say it was leaving', async () => {
    const host = rig();
    for (let page = 0; page < 100; page++) {
      const stops = [host.follower.onChange(NORTH, () => undefined, { data: page % 2 === 0 }), host.follower.onChange(SOUTH, () => undefined), host.follower.onChange(undefined, () => undefined)];
      const watch = host.follower.onLive(NORTH, () => undefined);
      if (page % 3 === 0) await settle();
      for (const stop of stops) stop();
      watch();
    }

    await settle();
    expect(host.granted.size).toBe(0);
    expect(host.follower.stats()).toEqual({ listeners: 0, watches: 0, attached: false });
    expect(host.holds()).toEqual({ events: 0, document: 0, page: 0, reconnects: 0, transport: 0 });
    expect(host.waits(), 'no wait is left for an ask').toEqual([]);

    // A reload: the page that is gone leaves with `pagehide`, and the one that replaces it is another load with watches of its own.
    const before = rig({ load: 'load-before' });
    before.follower.onChange(NORTH, () => undefined, { data: true });
    await settle();
    expect(before.granted.size).toBe(1);
    before.pagehide();
    await settle();
    expect(before.granted.size, 'the page lets go of what it asked for as it leaves').toBe(0);
    const after = rig({ load: 'load-after' });
    after.follower.onChange(NORTH, () => undefined, { data: true });
    await settle();
    expect([...after.granted.values()].map(({ load }) => load)).toEqual(['load-after']);
  });

  it('lets go of every watch on pagehide, as many as it took', async () => {
    const host = rig();
    host.follower.onChange(NORTH, () => undefined, { data: true });
    host.follower.onChange(SOUTH, () => undefined);
    host.follower.onChange(undefined, () => undefined);
    await settle();
    expect(host.asked).toHaveLength(3);

    host.pagehide();
    await settle();
    expect([...host.released].sort(), 'one let go of for each watch that was taken').toEqual(['watch-1', 'watch-2', 'watch-3']);
    expect(host.follower.stats().watches).toBe(0);
  });
});

describe('when a page is told', () => {
  it('is told once, with everything it asked for, when the host grants its watch', async () => {
    const host = rig();
    const reads = heard();
    const watches = heard();
    host.follower.onChange(NORTH, reads.listener, { data: true });
    host.follower.onChange(NORTH, watches.listener);
    await settle();
    expect(reads.calls, 'nothing is told inside the call that granted it').toEqual([]);
    host.turn();
    expect(reads.calls, 'what changed between its first read and the moment the host takes its baseline is never told otherwise').toEqual([EVERYTHING]);
    expect(watches.calls).toEqual([{ data: false, recording: true, record: true }]);
  });

  it('is told once more, with everything, when the watch it follows with is made one with data', async () => {
    const host = rig();
    const watches = await follow(host, NORTH);
    const reads = heard();
    host.follower.onChange(NORTH, reads.listener, { data: true });
    await settle();
    host.turn();
    expect(reads.calls).toEqual([EVERYTHING]);
    expect(watches.page.calls, 'the page that was there is told as well: it asked for none of the data, and has not been told since the one it had').toEqual([{ data: false, recording: true, record: true }]);

    const another = heard();
    host.follower.onChange(NORTH, another.listener, { data: true });
    await settle();
    host.turn();
    expect(another.calls, 'a page that joins a watch the host already has is told nothing by that').toEqual([]);
  });

  it('is told once for a turn of the event loop, with the flags of everything that came meanwhile', async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true });

    host.told(nudge({ data: true }));
    host.told(nudge({ recording: true }));
    host.told(nudge({ data: true }));
    expect(page.calls, 'nothing is told inside the event that came').toEqual([]);
    host.turn();
    expect(page.calls).toEqual([{ data: true, recording: true, record: false }]);
    expect(host.reads, 'a nudge that names its watch is told as it came, and nothing is read for it').toEqual([]);
  });

  it('is told only of its own connection, and not of data it did not ask for', async () => {
    const host = rig();
    const reads = await follow(host, NORTH, { data: true });
    const watches = await follow(host, NORTH);
    await follow(host, SOUTH, { data: true });

    host.told(nudge({ data: true }, 'watch-2'));
    host.told(nudge({ data: true, record: true }, 'watch-1'));
    host.turn();
    expect(reads.page.calls).toEqual([{ data: true, recording: false, record: true }]);
    expect(watches.page.calls).toEqual([{ data: false, recording: false, record: true }]);
  });

  it('tells the page that follows every connection of the recording and the record of any, and of nothing else', async () => {
    const host = rig();
    const settings = await follow(host, undefined);

    host.told(nudge({ data: true }));
    host.turn();
    expect(settings.page.calls, 'a change of data is none of its business').toEqual([]);
    host.told(nudge({ record: true }));
    host.turn();
    expect(settings.page.calls).toEqual([{ data: false, recording: false, record: true }]);
  });

  it("ignores what is not the host's payload, and a nudge of a watch that the page does not hold", async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true });

    for (const payload of [undefined, null, 'north', 7, [], { token: 1, data: true }, { token: 'watch-1', ended: 7 }, nudge({ data: true }, 'watch-99'), nudge({ data: true }, 'load-1')]) host.told(payload);
    host.turn();
    expect(page.calls).toEqual([]);
    expect(host.reads).toEqual([]);
  });

  it('reads every watch it holds when it is told what reaches every page, and tells what each read says', async () => {
    const host = rig();
    const north = await follow(host, NORTH, { data: true });
    const south = await follow(host, SOUTH);
    const settings = await follow(host, undefined);
    host.says((token) => (token === 'watch-1' ? changed({ nodes: 2, cursor: 'north-2' }) : token === 'watch-2' ? changed({ record: true }) : quiet('settings-2')));

    host.told(BARE);
    await settle();
    host.turn();
    expect([...host.reads].sort((a, b) => a.token.localeCompare(b.token)), 'each watch is read, from the cursor it was granted with').toEqual([
      { token: 'watch-1', cursor: 'cursor-1' },
      { token: 'watch-2', cursor: 'cursor-2' },
      { token: 'watch-3', cursor: 'cursor-3' },
    ]);
    expect(north.page.calls, 'a change of what the watch follows is data').toEqual([{ data: true, recording: false, record: false }]);
    expect(south.page.calls).toEqual([{ data: false, recording: false, record: true }]);
    expect(settings.page.calls, 'a watch that has nothing since its cursor tells no page').toEqual([]);

    host.says(() => quiet());
    host.told(BARE);
    await settle();
    expect(host.reads.slice(3).map(({ token, cursor }) => `${token}@${cursor}`).sort(), 'the cursor of the last read is where the next begins').toEqual(['watch-1@north-2', 'watch-2@cursor-after', 'watch-3@settings-2']);
  });

  it('is told data by a reset, and tells a page that does not read data nothing of it', async () => {
    const host = rig();
    const reads = await follow(host, NORTH, { data: true });
    const watches = await follow(host, NORTH);
    host.says(() => changed({ reset: true }));

    host.told(BARE);
    await settle();
    host.turn();
    expect(reads.page.calls).toEqual([{ data: true, recording: false, record: false }]);
    expect(watches.page.calls).toEqual([]);
  });

  it('takes a watch again, and tells its pages everything, when the host does not know the one it holds', async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true });
    const lives: boolean[] = [];
    host.follower.onLive(NORTH, (live) => lives.push(live));
    host.says(() => undefined);

    host.told(BARE);
    await settle();
    expect(lives, 'the watch is none of this window\u2019s any more').toEqual([true, false]);
    expect(host.waits()).toEqual([1000]);
    await host.later();
    host.turn();
    expect(lives).toEqual([true, false, true]);
    expect(page.calls, 'and is told once, with everything, when the host grants it').toEqual([EVERYTHING]);
    expect(host.released, 'there was nothing to let go of').toEqual([]);
  });

  it('tells a page everything when the read of its watch is refused, which is what it would read anyway', async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true });
    host.refuseReads(true);

    host.told(BARE);
    await settle();
    host.turn();
    expect(page.calls).toEqual([EVERYTHING]);
  });

  it('is told nothing while the document is hidden, reads nothing, and is told once when it is shown again', async () => {
    const host = rig();
    const reads = await follow(host, NORTH, { data: true });
    const watches = await follow(host, NORTH);

    host.hide();
    host.told(nudge({ data: true }));
    host.told(nudge({ record: true }));
    host.told(BARE);
    host.turn();
    await settle();
    expect(reads.page.calls).toEqual([]);
    expect(host.reads, 'a page that is hidden asks the host nothing').toEqual([]);

    host.says(() => changed({ nodes: 1 }));
    host.show();
    await settle();
    host.turn();
    expect(host.reads, 'one read for the watch, from its cursor').toEqual([{ token: 'watch-1', cursor: 'cursor-1' }]);
    expect(reads.page.calls, 'one catch-up for what came and for what may have been missed').toEqual([{ data: true, recording: false, record: true }]);
    expect(watches.page.calls).toEqual([{ data: false, recording: false, record: true }]);
  });

  it('is told nothing when it is shown again after nothing changed', async () => {
    const host = rig();
    const reads = await follow(host, NORTH, { data: true });
    host.hide();
    host.show();
    await settle();
    host.turn();
    expect(host.reads, 'the watch is read, from where it was').toEqual([{ token: 'watch-1', cursor: 'cursor-1' }]);
    expect(reads.page.calls, 'it says nothing changed since its cursor, so no page reads again').toEqual([]);
  });

  it('is told, once, what came while the events connection was away, and keeps its watches', async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true });
    host.says(() => changed({ nodes: 3, recording: true }));

    host.reconnect();
    await settle();
    host.turn();
    expect(page.calls).toEqual([{ data: true, recording: true, record: false }]);
    expect(host.granted.size, 'the watch that was held is the watch that is kept').toBe(1);
    expect(host.released).toEqual([]);
    expect(host.reads).toEqual([{ token: 'watch-1', cursor: 'cursor-1' }]);

    host.says(() => quiet());
    host.reconnect();
    await settle();
    host.turn();
    expect(page.calls, 'and nothing more when it was away and nothing came').toHaveLength(1);
  });

  it('does not let a page that throws keep the others from being told, and says what it threw', async () => {
    const host = rig();
    const page = heard();
    host.follower.onChange(NORTH, () => {
      throw new Error('a page that throws');
    });
    host.follower.onChange(NORTH, page.listener);
    await settle();
    host.turn();
    host.reported.length = 0;
    page.calls.length = 0;

    host.told(nudge({ record: true }));
    host.turn();
    expect(page.calls).toHaveLength(1);
    expect(host.reported.map(String)).toEqual(['Error: a page that throws']);
  });

  it('does not let a page that watches whether it is live, and throws, keep the others from hearing', async () => {
    const host = rig();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined);
    host.follower.onLive(NORTH, (live) => {
      if (live) {
        throw new Error('a page that throws when it hears that it is live');
      }
    });
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();
    expect(lives).toEqual([false, true]);
    expect(host.reported.map(String)).toEqual(['Error: a page that throws when it hears that it is live']);
  });
});

// What is told is told in a turn of the event loop that the platform runs. When it cannot be asked for, the follower must not go on as if it were: it used to set its flag, fail, and be told of nothing again, and the page said nothing of it.
describe('when what a page is told cannot reach it', () => {
  it('is not live, says why once, and is live again when a turn runs', async () => {
    const host = rig();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined);
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();
    host.turn();
    expect(lives).toEqual([false, true]);

    host.refuseTurns(true);
    host.told(nudge({ record: true }));
    expect(lives, 'a page that cannot be told draws that it is not live').toEqual([false, true, false]);
    expect(host.reported.map(String)).toEqual(['TypeError: Illegal invocation']);

    host.told(nudge({ record: true }));
    host.told(nudge({ recording: true }));
    expect(host.reported, 'the failure is said once for as long as it lasts, and not for each nudge').toHaveLength(1);
    expect(lives).toEqual([false, true, false]);

    host.refuseTurns(false);
    host.told(nudge({ record: true }));
    host.turn();
    expect(lives, 'a turn that ran ends it').toEqual([false, true, false, true]);
  });

  it('does not wait on a turn that was never asked for: what came meanwhile is told when the next one is', async () => {
    const host = rig();
    const page = heard();
    host.follower.onChange(NORTH, page.listener, { data: true });
    await settle();
    host.turn();
    page.calls.length = 0;

    host.refuseTurns(true);
    host.told(nudge({ record: true }));
    host.told(nudge({ recording: true }));
    host.refuseTurns(false);
    host.told(nudge({ data: true }));
    host.turn();
    expect(page.calls, 'everything that came while turns were refused is told together, once').toEqual([EVERYTHING]);

    host.told(nudge({ data: true }));
    host.turn();
    expect(page.calls, 'and the flag is not left set: the next nudge is told').toEqual([EVERYTHING, { data: true, recording: false, record: false }]);
  });

  it('says a failure of the telling itself once, is not live for as long as it lasts, and is told again when it passes', async () => {
    const host = rig();
    const page = heard();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, page.listener);
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();
    host.turn();
    page.calls.length = 0;

    host.breakDocument(true);
    host.told(nudge({ record: true }));
    host.turn();
    expect(lives).toEqual([false, true, false]);
    expect(host.reported.map(String)).toEqual(['Error: the document is gone']);

    host.told(nudge({ record: true }));
    host.turn();
    expect(host.reported, 'the same failure is not said again while it lasts').toHaveLength(1);
    expect(lives, 'and the page does not flap').toEqual([false, true, false]);
    expect(page.calls).toEqual([]);

    host.breakDocument(false);
    host.told(nudge({ record: true }));
    host.turn();
    expect(lives).toEqual([false, true, false, true]);
    expect(page.calls, 'what came while it lasted is told').toEqual([{ data: false, recording: false, record: true }]);
  });
});

describe('when a page is not live', () => {
  it('is live once the host has granted its watch and the events connection is up, and not otherwise', async () => {
    const host = rig();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined);
    host.follower.onLive(NORTH, (live) => lives.push(live));
    expect(lives, 'not live while the host has not granted the watch').toEqual([false]);
    await settle();
    expect(lives).toEqual([false, true]);

    host.transportUp(false);
    expect(lives).toEqual([false, true, false]);
    host.transportUp(true);
    expect(lives).toEqual([false, true, false, true]);
  });

  it('is live in a native window whatever its events socket says, since it has none', async () => {
    const host = rig({ native: true });
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined);
    host.follower.onLive(NORTH, (live) => lives.push(live));
    host.transportUp(false);
    await settle();
    expect(lives).toEqual([false, true]);
  });

  it('is not live when the host refuses the watch, and asks again after a wait that grows, with no events connection that comes back', async () => {
    const host = rig({ refuse: true });
    const lives: boolean[] = [];
    const page = heard();
    host.follower.onChange(NORTH, page.listener, { data: true });
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();
    expect(lives).toEqual([false]);
    expect(host.waits(), 'the first wait').toEqual([1000]);

    await host.later();
    expect(host.asked).toHaveLength(2);
    expect(host.waits()).toEqual([2000]);
    await host.later();
    expect(host.waits()).toEqual([4000]);

    host.refuse(false);
    await host.later();
    expect(lives, 'the host granted it the next time it was asked').toEqual([false, true]);
    expect(host.waits(), 'once it is granted nothing waits').toEqual([]);
    host.turn();
    expect(page.calls, 'and the page is told once, with everything').toEqual([EVERYTHING]);
  });

  it('never waits longer than half a minute to ask again', async () => {
    const host = rig({ refuse: true });
    host.follower.onChange(NORTH, () => undefined);
    await settle();
    const waited: number[] = [];
    for (let refusal = 0; refusal < 8; refusal++) {
      waited.push(...host.waits());
      await host.later();
    }

    expect(waited).toEqual([1000, 2000, 4000, 8000, 16_000, 30_000, 30_000, 30_000]);
  });

  it('stops asking when the last page stops, and when the page is hidden by the back button', async () => {
    const host = rig({ refuse: true });
    const stop = host.follower.onChange(NORTH, () => undefined);
    await settle();
    expect(host.waits()).toEqual([1000]);
    stop();
    expect(host.waits(), 'no page follows: nothing is asked again').toEqual([]);

    const away = rig({ refuse: true });
    away.follower.onChange(NORTH, () => undefined);
    await settle();
    expect(away.waits()).toEqual([1000]);
    away.pagehide();
    expect(away.waits(), 'a page that is gone from view asks for nothing').toEqual([]);
    await away.later();
    expect(away.asked).toHaveLength(1);
  });

  it('does not ask again while the page is hidden, and asks as soon as it is shown again', async () => {
    const host = rig({ refuse: true });
    host.follower.onChange(NORTH, () => undefined);
    await settle();
    host.hide();
    await host.later();
    expect(host.asked, 'the wait ended while the page was hidden: nothing was asked').toHaveLength(1);

    host.refuse(false);
    host.show();
    await settle();
    expect(host.asked).toHaveLength(2);
    expect(host.granted.size, 'a page that is shown again takes what it could not').toBe(1);
  });

  it('is not live while the watch the host holds has no data for a page that reads data, and is when the host grants one that has', async () => {
    const host = rig();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined);
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();
    expect(lives).toEqual([false, true]);

    host.refuse(true);
    host.follower.onChange(NORTH, () => undefined, { data: true });
    expect(lives, 'it asks for more than the host holds').toEqual([false, true, false]);
    await settle();
    expect([...host.granted.values()].map((request) => request.changes !== undefined), 'the host refused the upgrade and holds the watch it had').toEqual([false]);
    expect(lives, 'a refused upgrade does not leave the page believing that it is told of data').toEqual([false, true, false]);

    host.refuse(false);
    await host.later();
    expect([...host.granted.values()].map((request) => request.changes !== undefined)).toEqual([true]);
    expect(lives).toEqual([false, true, false, true]);
  });

  it('is not live while the page is away, and takes its watches again, with one catch-up, when it is shown from the back button', async () => {
    const host = rig();
    const page = heard();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, page.listener, { data: true });
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();

    host.pagehide();
    await settle();
    expect(host.granted.size).toBe(0);
    expect(lives).toEqual([false, true, false]);

    host.pageshow();
    await settle();
    host.turn();
    expect(host.granted.size).toBe(1);
    expect(lives).toEqual([false, true, false, true]);
    expect(page.calls).toEqual([EVERYTHING]);
  });
});

describe('when the host lets go of watches for room', () => {
  it('drops the watches the host names and no others, says that it is not live, and asks again after a wait', async () => {
    const host = rig();
    const page = heard();
    host.follower.onChange(NORTH, page.listener, { data: true });
    host.follower.onChange(SOUTH, () => undefined, { data: true });
    await settle();
    host.turn();
    page.calls.length = 0;
    const lives = { north: [] as boolean[], south: [] as boolean[] };
    host.follower.onLive(NORTH, (live) => lives.north.push(live));
    host.follower.onLive(SOUTH, (live) => lives.south.push(live));
    expect(lives).toEqual({ north: [true], south: [true] });

    host.told(ended('watch-1'));
    expect(lives, 'the watch the host names is gone, and the other is kept').toEqual({ north: [true, false], south: [true] });
    expect(host.released, 'the host let go of it itself: there is nothing for the page to let go of').toEqual([]);
    expect(host.waits()).toEqual([1000]);

    await host.later();
    expect(host.asked, 'it asked again for what it lost, and for that alone').toHaveLength(3);
    expect(lives.north).toEqual([true, false, true]);
    host.turn();
    expect(page.calls, 'and is told once, with everything, when the host grants it').toEqual([EVERYTHING]);
  });

  it('is not ended by a token that a window made up, or by the identifier of the load it chose', async () => {
    const host = rig({ load: 'load-1' });
    await follow(host, NORTH, { data: true });
    const lives: boolean[] = [];
    host.follower.onLive(NORTH, (live) => lives.push(live));

    host.told(ended('load-1'));
    host.told(ended('made-up'));
    host.told(ended('watch-99'));
    expect(lives).toEqual([true]);
    expect(host.waits()).toEqual([]);
  });

  it('is not ended by a notice that comes after it took another watch: it drops the one the notice names', async () => {
    const host = rig();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined);
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();
    host.follower.onChange(NORTH, () => undefined, { data: true });
    await settle();
    expect([...host.granted.keys()], 'the watch with data replaced the first').toEqual(['watch-2']);
    expect(lives).toEqual([false, true, false, true]);

    host.told(ended('watch-1'));
    expect(lives, 'the notice was on its way when the page took the second: it names the first, which is gone').toEqual([false, true, false, true]);
    expect(host.waits()).toEqual([]);
    expect(host.follower.stats().watches).toBe(1);
  });

  it('drops a watch that the host names before the page has read the answer that granted it, and asks again', async () => {
    const host = rig();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined, { data: true });
    host.follower.onLive(NORTH, (live) => lives.push(live));
    host.told(ended('watch-1'));
    await settle();
    expect(lives, 'it was let go of before the page knew that it had it').toEqual([false]);
    expect(host.released).toEqual([]);
    expect(host.waits()).toEqual([1000]);

    await host.later();
    expect(lives).toEqual([false, true]);
  });

  it('asks again for each watch the host names, each told on its own', async () => {
    const host = rig();
    await follow(host, NORTH, { data: true });
    await follow(host, SOUTH, { data: true });
    const asked = host.asked.length;

    host.told(ended('watch-1'));
    host.told(ended('watch-2'));
    expect(host.follower.stats().watches).toBe(0);
    expect(host.waits()).toEqual([1000, 1000]);
    await host.later();
    await host.later();
    expect(host.asked).toHaveLength(asked + 2);
    expect(host.follower.stats().watches).toBe(2);

    host.told({ token: 'watch-3', ended: 'retired' });
    expect(host.follower.stats().watches, 'a watch that was told to have ended because the window was retired is dropped as well').toBe(1);
  });

  it('waits longer each time the host lets go of the same watch within half a minute, and begins again once it was kept that long', async () => {
    const host = rig();
    await follow(host, NORTH, { data: true });

    host.told(ended('watch-1'));
    expect(host.waits(), 'the first time').toEqual([1000]);
    await host.later();
    expect(host.waits(), 'it is kept: the half minute that ends the count begins').toEqual([30_000]);

    host.told(ended('watch-2'));
    expect(host.waits(), 'the second time within it, which ends that half minute').toEqual([2000]);
    await host.later();
    host.told(ended('watch-3'));
    expect(host.waits(), 'the third').toEqual([4000]);
    await host.later();
    expect(host.waits()).toEqual([30_000]);

    await host.later();
    expect(host.waits(), 'it was kept for half a minute').toEqual([]);
    host.told(ended('watch-4'));
    expect(host.waits(), 'the count began again').toEqual([1000]);
  });

  it('asks nothing while the page is hidden, and asks as soon as it is shown again', async () => {
    const host = rig();
    await follow(host, NORTH, { data: true });
    const asked = host.asked.length;

    host.hide();
    host.told(ended('watch-1'));
    expect(host.waits(), 'a hidden page arms no wait').toEqual([]);
    await host.later();
    expect(host.asked, 'and nothing was asked').toHaveLength(asked);

    host.show();
    await settle();
    expect(host.asked).toHaveLength(asked + 1);
    expect(host.follower.stats().watches).toBe(1);
  });

  it('is live again when the page is shown from the back button, which is a page that begins again', async () => {
    const host = rig();
    await follow(host, NORTH, { data: true });
    const lives: boolean[] = [];
    host.follower.onLive(NORTH, (live) => lives.push(live));

    host.told(ended('watch-1'));
    host.pagehide();
    expect(host.waits(), 'a page that is gone from view asks for nothing').toEqual([]);
    host.pageshow();
    await settle();
    expect(lives).toEqual([true, false, true]);
  });
});

const refusedAs = (code: string, kind?: string): Error => Object.assign(new Error(code), { code, class: kind, title: code, message: code });

describe('how the follower reads, and how it takes a refusal', () => {
  it('reads at most two watches at once, however many it holds', async () => {
    const host = rig();
    const targets = ['a', 'b', 'c', 'd', 'e'].map((connectionID) => ({ pluginID: 'acme', connectionID }));
    for (const target of targets) await follow(host, target);
    const release: Array<() => void> = [];
    let running = 0;
    let most = 0;
    host.holdReads(() => {
      running += 1;
      most = Math.max(most, running);
      return new Promise<void>((resolve) => {
        release.push(() => {
          running -= 1;
          resolve();
        });
      });
    });

    host.told(BARE);
    await settle();
    expect(release, 'two reads are under way and three wait').toHaveLength(2);
    while (release.length > 0) {
      release.shift()?.();
      await settle();
    }

    expect(host.reads).toHaveLength(5);
    expect(most).toBe(2);
  });

  it('keeps its cursor and tells nobody when the host is busy, and arms no timer', async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true });
    host.refuseReadsAs(refusedAs('RESOURCE_LIMIT', 'busy'));

    host.told(BARE);
    await settle();
    host.turn();
    expect(page.calls, 'a read that was refused as busy is owed to the next nudge').toEqual([]);
    expect(host.waits()).toEqual([]);

    host.refuseReadsAs(undefined);
    host.says(() => changed({ nodes: 1 }));
    host.told(BARE);
    await settle();
    host.turn();
    expect(host.reads.map(({ cursor }) => cursor), 'and the next read begins at the cursor it kept').toEqual(['cursor-1', 'cursor-1']);
    expect(page.calls).toEqual([{ data: true, recording: false, record: false }]);
  });

  it('follows the pages of a long delta without telling, and tells the page once at the end', async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true });
    let served = 0;
    host.says(() => {
      served += 1;
      return { ...changed({ nodes: 1, cursor: `page-${String(served)}` }), more: served < 3 };
    });

    host.told(BARE);
    await settle();
    host.turn();
    expect(host.reads.map(({ cursor }) => cursor)).toEqual(['cursor-1', 'page-1', 'page-2']);
    expect(page.calls, 'told once').toEqual([{ data: true, recording: false, record: false }]);
  });

  it('takes the watch again when a delta is longer than the pages it follows', async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true });
    host.says(() => ({ ...changed({ nodes: 1 }), more: true }));

    host.told(BARE);
    await settle();
    host.turn();
    expect(host.reads).toHaveLength(4);
    expect(host.released, 'the watch was let go of, and another taken').toEqual(['watch-1']);
    expect(host.granted.size).toBe(1);
    expect(page.calls, 'its page is told everything when the new one is granted').toEqual([EVERYTHING]);
  });

  it('leaves no read owed after a watch is lost in the middle of one', async () => {
    const host = rig();
    await follow(host, NORTH, { data: true });
    host.says(() => undefined);
    host.told(BARE);
    host.told(BARE);
    await settle();
    await host.later();
    const reads = host.reads.length;
    host.says(() => quiet());
    host.told(BARE);
    await settle();
    expect(host.reads.length, 'one read for the new watch, not two').toBe(reads + 1);
  });

  it('does not ask again after a refusal that will not pass, until a page asks again or the page is shown', async () => {
    const host = rig();
    host.refuseWatchesAs(refusedAs('FORBIDDEN'));
    const stop = host.follower.onChange(NORTH, () => undefined, { data: true });
    await settle();
    expect(host.asked).toHaveLength(1);
    expect(host.waits(), 'no wait for a refusal that is final').toEqual([]);

    host.follower.onChange(NORTH, () => undefined);
    await settle();
    expect(host.asked, 'a page that asks again is a new ask').toHaveLength(2);

    host.hide();
    host.show();
    await settle();
    expect(host.asked, 'and so is the page that is shown again').toHaveLength(3);
    stop();
  });

  it('asks again after a refusal that is only busy', async () => {
    const host = rig();
    host.refuseWatchesAs(refusedAs('RESOURCE_LIMIT', 'busy'));
    host.follower.onChange(NORTH, () => undefined);
    await settle();
    expect(host.waits()).toEqual([1000]);
  });

  it('cancels its waits when the page is hidden, and asks when it is shown', async () => {
    const host = rig({ refuse: true });
    host.follower.onChange(NORTH, () => undefined);
    await settle();
    expect(host.waits()).toEqual([1000]);
    host.hide();
    expect(host.waits(), 'a hidden page holds no timer').toEqual([]);
    host.refuse(false);
    host.show();
    await settle();
    expect(host.granted.size).toBe(1);
  });
});

describe('whom the follower hears', () => {
  it('hears only the host: an event of its name that a window or a plugin emitted says nothing of the history', async () => {
    const host = rig();
    const page = heard();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, page.listener, { data: true });
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();
    host.turn();
    page.calls.length = 0;

    host.told(nudge({ data: true }), 'main');
    host.told(ended('watch-1'), 'a-plugin-window');
    host.told(BARE, 'a-plugin-window');
    host.turn();
    await settle();
    expect(page.calls, 'nothing that a window emitted tells the page that anything changed').toEqual([]);
    expect(lives, 'and nothing that a window emitted ends its watch').toEqual([false, true]);
    expect(host.reads, 'or has it read the host').toEqual([]);

    host.told(nudge({ data: true }));
    host.told(nudge({ recording: true }), '');
    host.turn();
    expect(page.calls, 'what the host emitted has no sender').toEqual([{ data: true, recording: true, record: false }]);
  });
});

// A window that is served to a browser has one events socket, made by the runtime's script when the page loads, before anything listens. What the follower asks
// of it is the link as the events signal keeps it, and these tests run over that signal itself and not over a stand-in that says what they would like to hear.
class FakeSocket extends EventTarget {
  readyState = 0;
  readonly url: string;
  constructor(url: string | URL) {
    super();
    this.url = String(url);
    this.addEventListener('open', () => {
      this.readyState = 1;
    });
    this.addEventListener('close', () => {
      this.readyState = 3;
    });
  }
}

describe('the events connection of a window that is served to a browser', () => {
  const eventsUrl = 'ws://127.0.0.1:9245/wails/events';

  it('is live as soon as the host grants the watch, though the socket that the runtime opened at load was never seen', async () => {
    const scope = { WebSocket: FakeSocket as unknown as typeof WebSocket, location: { href: 'http://127.0.0.1:9245/' } };
    new scope.WebSocket(eventsUrl).dispatchEvent(new Event('open'));
    const host = rig({ events: createEventsReconnect(scope) });
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined, { data: true });
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();
    expect(lives, 'a socket that was not seen is not one that is down').toEqual([false, true]);
  });

  it('is not live from the moment a socket is made after that, which is the connection that came back, until it opens', async () => {
    const scope = { WebSocket: FakeSocket as unknown as typeof WebSocket, location: { href: 'http://127.0.0.1:9245/' } };
    new scope.WebSocket(eventsUrl).dispatchEvent(new Event('open'));
    const host = rig({ events: createEventsReconnect(scope) });
    const lives: boolean[] = [];
    const page = heard();
    host.follower.onChange(NORTH, page.listener, { data: true });
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();
    host.turn();
    page.calls.length = 0;
    host.says(() => changed({ nodes: 1 }));

    const again = new scope.WebSocket(eventsUrl);
    expect(lives, 'the runtime opens another socket only when the one it had dropped').toEqual([false, true, false]);
    again.dispatchEvent(new Event('open'));
    await settle();
    host.turn();
    expect(lives).toEqual([false, true, false, true]);
    expect(page.calls, 'and the page is told once, of what the read of its watch says it missed while the socket was away').toEqual([{ data: true, recording: false, record: false }]);

    again.dispatchEvent(new Event('close'));
    expect(lives).toEqual([false, true, false, true, false]);
  });

  it('is told of a connection that dropped and never came back: a socket that is made and does not open is down', async () => {
    const scope = { WebSocket: FakeSocket as unknown as typeof WebSocket, location: { href: 'http://127.0.0.1:9245/' } };
    new scope.WebSocket(eventsUrl).dispatchEvent(new Event('open'));
    const host = rig({ events: createEventsReconnect(scope) });
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined);
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();

    const attempt = new scope.WebSocket(eventsUrl);
    attempt.dispatchEvent(new Event('close'));
    expect(lives).toEqual([false, true, false]);
  });
});

/** The connections a request names for its data, as `plugin/connection`, in the order it names them. */
const namedBy = (request: GraphWatchRequest | undefined): string[] => (request?.changes?.connections ?? []).map(({ pluginID, connection }) => `${pluginID}/${connection}`);

describe('the connections that the links of a page reach', () => {
  it('are named by the watch of the connection after the connection itself, each once, and none that names no connection', async () => {
    const host = rig();
    host.follower.onChange(NORTH, () => undefined, { data: true, links: [EAST, NORTH, WEST, EAST, { pluginID: '', connectionID: 'nowhere' }, { pluginID: 'globex', connectionID: '' }] });
    await settle();

    expect(host.asked).toHaveLength(1);
    expect(namedBy(host.asked[0])).toEqual(['acme/north', 'globex/east', 'globex/west']);
    expect(host.asked[0]?.state, 'the state that it follows is the connection\'s alone').toEqual({ pluginID: 'acme', connection: 'north' });
  });

  it('are named for a page that reads data and no other: not for one that follows the state alone, nor for one that follows every connection', async () => {
    const host = rig();
    host.follower.onChange(NORTH, () => undefined, { links: [EAST] });
    host.follower.onChange(undefined, () => undefined, { data: true, links: [EAST] });
    await settle();

    expect(host.asked.map((request) => request.changes)).toEqual([undefined, undefined]);
    expect(host.asked[1]?.state).toEqual({ pluginID: '', connection: '' });
  });

  it('are the ones that every page of the connection says, in one watch, which is taken again when a page goes', async () => {
    const host = rig();
    const first = host.follower.onChange(NORTH, () => undefined, { data: true, links: [EAST] });
    await settle();
    const second = host.follower.onChange(NORTH, () => undefined, { data: true, links: [WEST, EAST] });
    await settle();

    expect(host.asked.map(namedBy), 'a connection that two pages say is named once').toEqual([['acme/north', 'globex/east'], ['acme/north', 'globex/east', 'globex/west']]);
    expect(host.granted.size, 'one watch for the connection, whatever the number of pages').toBe(1);
    expect(host.released).toEqual(['watch-1']);

    second();
    await settle();
    expect(host.asked.map(namedBy).at(-1), 'what only the page that went said is not named any more').toEqual(['acme/north', 'globex/east']);
    expect(host.granted.size).toBe(1);

    first();
    await settle();
    expect(host.granted.size, 'and the watch goes with the last page').toBe(0);
  });

  it('take the watch again once when they change, with the page told all the while, and not when they say what they said before', async () => {
    const host = rig();
    const { page, stop } = await follow(host, NORTH, { data: true, links: [EAST] });
    const lives: boolean[] = [];
    host.follower.onLive(NORTH, (live) => lives.push(live));

    stop.links([EAST, WEST]);
    expect(host.asked, 'one more ask').toHaveLength(2);
    expect(namedBy(host.asked[1])).toEqual(['acme/north', 'globex/east', 'globex/west']);
    expect(host.released, 'the watch it has is let go of when the new one is granted').toEqual([]);
    host.told(nudge({ data: true }, 'watch-1'));
    host.turn();
    expect(page.calls, 'and until then it is told what the old one tells').toEqual([{ data: true, recording: false, record: false }]);

    await settle();
    expect(host.released).toEqual(['watch-1']);
    expect([...host.granted.keys()]).toEqual(['watch-2']);
    expect(lives, 'live the whole time').toEqual([true]);

    stop.links([WEST, EAST]);
    stop.links([EAST, WEST, EAST, NORTH]);
    await settle();
    expect(host.asked, 'the same connections in another order, or twice over, are not another set').toHaveLength(2);
    expect(host.released).toEqual(['watch-1']);
  });

  it('tell the pages that read data once when connections are gained, and nothing when they are lost', async () => {
    const host = rig();
    const { page, stop } = await follow(host, NORTH, { data: true });
    const state = heard();
    host.follower.onChange(NORTH, state.listener);
    await settle();
    host.turn();
    state.calls.length = 0;

    stop.links([EAST]);
    await settle();
    host.turn();
    expect(page.calls, 'what changed in a connection that was not followed, since the page read what it shows of it, is not known').toEqual([{ data: true, recording: false, record: false }]);
    expect(state.calls, 'a page that reads no data has nothing to read again').toEqual([]);

    page.calls.length = 0;
    stop.links([]);
    await settle();
    host.turn();
    expect(host.asked.map(namedBy).at(-1)).toEqual(['acme/north']);
    expect(page.calls, 'a connection that is lost says nothing').toEqual([]);

    stop.links([WEST]);
    await settle();
    host.turn();
    expect(page.calls).toEqual([{ data: true, recording: false, record: false }]);
  });

  it('are heard of: a nudge of the watch that names them tells the page that the data changed, and a reset that reads again says it too', async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true, links: [EAST] });
    host.says(() => ({ ...quiet('cursor-after'), reset: { cause: 'links', connections: [] } }) as unknown as GraphWatchDelta);

    host.told(BARE);
    await settle();
    host.turn();
    expect(host.reads, 'one read of the one watch').toEqual([{ token: 'watch-1', cursor: 'cursor-1' }]);
    expect(page.calls).toEqual([{ data: true, recording: false, record: false }]);
  });

  it('are named by at most as many connections as the host takes in all, the one followed first, and the page is told that it is not complete while some are left out', async () => {
    const host = rig();
    const many = Array.from({ length: GRAPH_WATCH_MAX_TARGETS + 8 }, (_, index) => ({ pluginID: 'globex', connectionID: `c${String(index).padStart(2, '0')}` }));
    const states: Array<readonly [live: boolean, complete: boolean]> = [];
    host.follower.onLive(NORTH, (live, complete) => states.push([live, complete]));
    const stop = host.follower.onChange(NORTH, () => undefined, { data: true, links: many });
    await settle();

    expect(host.asked).toHaveLength(1);
    const named = namedBy(host.asked[0]);
    expect(named).toHaveLength(GRAPH_WATCH_MAX_TARGETS);
    expect(named.slice(0, 2), 'the connection it follows is first, and then the ones in the order they were said').toEqual(['acme/north', 'globex/c00']);
    expect(named.at(-1)).toBe(`globex/c${String(GRAPH_WATCH_MAX_TARGETS - 2).padStart(2, '0')}`);
    expect(host.granted.size).toBe(1);
    expect(states.at(-1), 'told of what the watch follows, and of less than the links reach: the page says that it may be out of date').toEqual([true, false]);

    stop.links(many.slice(0, GRAPH_WATCH_MAX_TARGETS - 1));
    await settle();
    expect(namedBy(host.asked.at(-1))).toHaveLength(GRAPH_WATCH_MAX_TARGETS);
    expect(states.at(-1), 'complete once the watch names all of them').toEqual([true, true]);

    stop.links(many);
    await settle();
    expect(states.at(-1)).toEqual([true, false]);
    stop();
  });

  it('are followed without them when the host refuses a watch that names one, and asked for again when the page says other connections', async () => {
    const host = rig();
    const refusesWest = (request: GraphWatchRequest): Error | undefined => (namedBy(request).includes('globex/west') ? refusedAs('FORBIDDEN') : undefined);
    host.decideAsks(refusesWest);
    const states: Array<readonly [live: boolean, complete: boolean]> = [];
    host.follower.onLive(NORTH, (live, complete) => states.push([live, complete]));
    const page = heard();
    const stop = host.follower.onChange(NORTH, page.listener, { data: true, links: [EAST, WEST] });
    await settle();

    expect(host.asked.map(namedBy), 'the host refuses the whole, and the connection is followed alone').toEqual([['acme/north', 'globex/east', 'globex/west'], ['acme/north']]);
    expect(host.waits(), 'it is no refusal that passes by waiting').toEqual([]);
    expect(states.at(-1), 'the page is told of the connection, and that what its links reach is not followed').toEqual([true, false]);
    host.turn();
    expect(page.calls, 'it is told once, as when any watch is granted').toEqual([EVERYTHING]);

    stop.links([WEST, EAST]);
    await settle();
    expect(host.asked, 'the set that was refused is not asked for again').toHaveLength(2);

    stop.links([EAST]);
    await settle();
    expect(host.asked.map(namedBy).slice(2), 'another set is asked for').toEqual([['acme/north', 'globex/east']]);
    expect(states.at(-1), 'and the page is complete when it is granted').toEqual([true, true]);

    stop.links([EAST, WEST]);
    await settle();
    expect(host.asked.map(namedBy).slice(3), 'the set that was refused is refused again, and the connection is followed with the rest').toEqual([['acme/north', 'globex/east', 'globex/west'], ['acme/north']]);
    expect(states.at(-1)).toEqual([true, false]);

    stop.links([]);
    await settle();
    expect(states.at(-1), 'nothing is left out when the links reach no connection').toEqual([true, true]);
    stop();
  });

  it('are refused for good when the connection itself is refused, as a connection with none is', async () => {
    const host = rig();
    host.refuseWatchesAs(refusedAs('FORBIDDEN'));
    host.follower.onChange(NORTH, () => undefined, { data: true, links: [EAST] });
    await settle();

    expect(host.asked.map(namedBy), 'the whole, and the connection alone').toEqual([['acme/north', 'globex/east'], ['acme/north']]);
    expect(host.waits()).toEqual([]);
    expect(host.granted.size).toBe(0);
    host.follower.onChange(NORTH, () => undefined, { data: true });
    await settle();
    expect(host.asked.map(namedBy).slice(2), 'and it is asked again when a page asks again, as it is for any refusal that is final').toEqual([['acme/north', 'globex/east'], ['acme/north']]);
  });

  it('are asked again with the pages that are left, and none are asked for by a page that has stopped', async () => {
    const host = rig();
    const { stop } = await follow(host, NORTH, { data: true, links: [EAST] });
    stop();
    stop.links([WEST]);
    await settle();
    expect(host.asked, 'a page that stopped says nothing more').toHaveLength(1);
    expect(host.granted.size).toBe(0);
  });
});

describe('the listeners', () => {
  it('are not called by a payload of another follower', () => {
    const listener = vi.fn();
    const host = rig();
    host.follower.onChange(NORTH, listener);
    host.told(ended('somebody-else'));
    host.turn();
    expect(listener).not.toHaveBeenCalled();
  });
});
