import { describe, expect, it, vi } from 'vitest';
import { createEventsReconnect, type EventsLink, type EventsReconnect } from '../../eventsReconnect';
import { createGraphHistoryFollower, type GraphHistoryFollowed, type GraphHistoryFollower, type GraphHistoryFollowerDeps, type GraphHistoryFollowOptions, type GraphHistorySignal } from './graph-history-changes';
import type { GraphHistorySubscribeRequest } from './graph-history';

// The window's follower of the host's signal, over a stand-in for the host, the page and the events connection. The host grants an interest for each `subscribe` until it is let go; the page's events are told by `told`; a turn of the event loop is `turn`, and
// time is what `later` lets pass: the wait before an ask that was refused is made again.

const NORTH = { pluginID: 'acme', connectionID: 'north' };
const SOUTH = { pluginID: 'acme', connectionID: 'south' };

const settle = async (): Promise<void> => {
  for (let step = 0; step < 6; step++) {
    await Promise.resolve();
  }
};

type Wait = { readonly task: () => void; readonly milliseconds: number; cancelled: boolean; ran: boolean };

function rig(options: { readonly native?: boolean; readonly load?: string; readonly refuse?: boolean; readonly events?: EventsReconnect } = {}) {
  const granted = new Map<string, GraphHistorySubscribeRequest>();
  const asked: GraphHistorySubscribeRequest[] = [];
  const released: string[] = [];
  const reported: unknown[] = [];
  let turnsRefused = false;
  let documentBroken = false;
  let counter = 0;
  let refuse = options.refuse ?? false;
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
    subscribe: async (request: GraphHistorySubscribeRequest) => {
      asked.push(request);
      if (refuse) {
        throw new Error('refused');
      }

      counter += 1;
      const id = `interest-${String(counter)}`;
      granted.set(id, request);
      return id;
    },
    unsubscribe: async (id: string) => {
      released.push(id);
      granted.delete(id);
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
    /** What the page let go of at the host, in order: an interest the host let go of itself is none of them. */
    released,
    /** What the follower said through its report, in order. */
    reported,
    /** What the host's event comes to, with the name of the window that emitted it when it was not the host. */
    told: (payload: unknown, sender?: string): void => {
      handler?.(sender === undefined ? { data: payload } : { data: payload, sender });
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

const signal = (flags: Partial<{ data: boolean; recording: boolean; record: boolean }>, followed = NORTH): Record<string, unknown> => ({ ...followed, data: false, recording: false, record: false, ...flags });

/** The host's word that it let go of interests, which names no connection and says nothing changed. */
const lost = (...interests: string[]): Record<string, unknown> => ({ pluginID: '', connectionID: '', data: false, recording: false, record: false, lost: interests });

const EVERYTHING = { data: true, recording: true, record: true };

const heard = (): { readonly listener: (change: GraphHistorySignal) => void; readonly calls: GraphHistorySignal[] } => {
  const calls: GraphHistorySignal[] = [];
  return { listener: (change) => calls.push(change), calls };
};

type Following = { readonly follower: GraphHistoryFollower; readonly turn: () => void };

/** Follows a connection, waits for the host to grant the interest and takes the catch-up that comes with it: what the page is told from here on is what it is told after. */
async function follow(host: Following, target: GraphHistoryFollowed | undefined, options?: GraphHistoryFollowOptions) {
  const page = heard();
  const stop = host.follower.onChange(target, page.listener, options);
  await settle();
  host.turn();
  page.calls.length = 0;
  return { page, stop };
}

describe('the interests a window takes at the host', () => {
  it('takes one for a connection however many pages follow it, one with data when a page reads, and lets go with the last page', async () => {
    const host = rig();
    const first = host.follower.onChange(NORTH, () => undefined);
    const second = host.follower.onChange(NORTH, () => undefined);
    await settle();
    expect([...host.granted.values()].map(({ data }) => data)).toEqual([false]);
    expect(host.asked[0]).toEqual({ target: { pluginID: 'acme', route: { connection: 'north' } }, data: false, load: 'load-1', replaces: '' });

    const reading = host.follower.onChange(NORTH, () => undefined, { data: true });
    await settle();
    expect([...host.granted.values()].map(({ data }) => data), 'the interest that reads replaces the one that does not').toEqual([true]);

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
    expect(request, 'the request names no connection, and so has no target at all').toEqual({ data: false, load: 'load-1', replaces: '' });
    expect(JSON.stringify(request), 'a route is decoded as a route of the host, which has a connection: an empty one is refused before the call is made').not.toContain('route');
    stop();
  });

  it('lets go of an interest that the host grants after the page stopped', async () => {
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
    expect(host.follower.stats()).toEqual({ listeners: 0, interests: 0, attached: false });
    expect(host.holds()).toEqual({ events: 0, document: 0, page: 0, reconnects: 0, transport: 0 });
    expect(host.waits(), 'no wait is left for an ask').toEqual([]);

    // A reload: the page that is gone leaves with `pagehide`, and the one that replaces it is another load with interests of its own.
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
});

describe('when a page is told', () => {
  it('is told once, with everything it asked for, when the host grants its interest', async () => {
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

  it('is told once more, with everything, when the interest it follows with is made one with data', async () => {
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
    expect(another.calls, 'a page that joins an interest the host already has is told nothing by that').toEqual([]);
  });

  it('is told once for a turn of the event loop, with the flags of everything that came meanwhile', async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true });

    host.told(signal({ data: true }));
    host.told(signal({ recording: true }));
    host.told(signal({ data: true }));
    expect(page.calls, 'nothing is told inside the event that came').toEqual([]);
    host.turn();
    expect(page.calls).toEqual([{ data: true, recording: true, record: false }]);
  });

  it('is told only of its own connection, and not of data it did not ask for', async () => {
    const host = rig();
    const reads = await follow(host, NORTH, { data: true });
    const watches = await follow(host, NORTH);

    host.told(signal({ data: true }, SOUTH));
    host.told(signal({ data: true, record: true }));
    host.turn();
    expect(reads.page.calls).toEqual([{ data: true, recording: false, record: true }]);
    expect(watches.page.calls).toEqual([{ data: false, recording: false, record: true }]);
  });

  it('tells the page that follows every connection of the recording and the record of any, and of nothing else', async () => {
    const host = rig();
    const settings = await follow(host, undefined);

    host.told(signal({ data: true }, SOUTH));
    host.turn();
    expect(settings.page.calls, 'a change of data is none of its business').toEqual([]);
    host.told(signal({ record: true }, SOUTH));
    host.turn();
    expect(settings.page.calls).toEqual([{ data: false, recording: false, record: true }]);
  });

  it("ignores what is not the host's payload", async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true });

    for (const payload of [undefined, null, 'north', 7, {}, { pluginID: 'acme' }, { pluginID: 1, connectionID: 'north', data: true }]) host.told(payload);
    host.turn();
    expect(page.calls).toEqual([]);
  });

  it('is told nothing while the document is hidden, and once, with every flag it asked for, when it is shown again', async () => {
    const host = rig();
    const reads = await follow(host, NORTH, { data: true });
    const watches = await follow(host, NORTH);

    host.hide();
    host.told(signal({ data: true }));
    host.told(signal({ record: true }));
    host.turn();
    expect(reads.page.calls).toEqual([]);
    host.show();
    host.turn();
    expect(reads.page.calls, 'one catch-up for what came and for what may have been missed').toEqual([EVERYTHING]);
    expect(watches.page.calls).toEqual([{ data: false, recording: true, record: true }]);

    host.show();
    host.turn();
    expect(reads.page.calls.length, 'a document that is shown again with nothing hidden is told nothing more than once for each time it was shown').toBe(2);
  });

  it('is told once, with everything, when the events connection comes back, and takes its interests again', async () => {
    const host = rig();
    const { page } = await follow(host, NORTH, { data: true });
    const [first] = [...host.granted.keys()];

    host.reconnect();
    await settle();
    host.turn();
    expect(page.calls).toEqual([EVERYTHING]);
    expect(host.granted.size, 'the interest that was held is let go and another taken').toBe(1);
    expect([...host.granted.keys()]).not.toContain(first);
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

    host.told(signal({ record: true }));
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
    host.told(signal({ record: true }));
    expect(lives, 'a page that cannot be told draws that it is not live').toEqual([false, true, false]);
    expect(host.reported.map(String)).toEqual(['TypeError: Illegal invocation']);

    host.told(signal({ record: true }));
    host.told(signal({ recording: true }));
    expect(host.reported, 'the failure is said once for as long as it lasts, and not for each signal').toHaveLength(1);
    expect(lives).toEqual([false, true, false]);

    host.refuseTurns(false);
    host.told(signal({ record: true }));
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
    host.told(signal({ record: true }));
    host.told(signal({ recording: true }));
    host.refuseTurns(false);
    host.told(signal({ data: true }));
    host.turn();
    expect(page.calls, 'everything that came while turns were refused is told together, once').toEqual([EVERYTHING]);

    host.told(signal({ data: true }));
    host.turn();
    expect(page.calls, 'and the flag is not left set: the next signal is told').toEqual([EVERYTHING, { data: true, recording: false, record: false }]);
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
    host.told(signal({ record: true }));
    host.turn();
    expect(lives).toEqual([false, true, false]);
    expect(host.reported.map(String)).toEqual(['Error: the document is gone']);

    host.told(signal({ record: true }));
    host.turn();
    expect(host.reported, 'the same failure is not said again while it lasts').toHaveLength(1);
    expect(lives, 'and the page does not flap').toEqual([false, true, false]);
    expect(page.calls).toEqual([]);

    host.breakDocument(false);
    host.told(signal({ record: true }));
    host.turn();
    expect(lives).toEqual([false, true, false, true]);
    expect(page.calls, 'what came while it lasted is told').toEqual([{ data: false, recording: false, record: true }]);
  });
});

describe('when a page is not live', () => {
  it('is live once the host has granted its interest and the events connection is up, and not otherwise', async () => {
    const host = rig();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined);
    host.follower.onLive(NORTH, (live) => lives.push(live));
    expect(lives, 'not live while the host has not granted the interest').toEqual([false]);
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

  it('is not live when the host refuses the interest, and asks again after a wait that grows, with no events connection that comes back', async () => {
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

  it('is not live while the interest the host holds has no data for a page that reads data, and is when the host grants one that has', async () => {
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
    expect([...host.granted.values()].map(({ data }) => data), 'the host refused the upgrade and holds the interest it had').toEqual([false]);
    expect(lives, 'a refused upgrade does not leave the page believing that it is told of data').toEqual([false, true, false]);

    host.refuse(false);
    await host.later();
    expect([...host.granted.values()].map(({ data }) => data)).toEqual([true]);
    expect(lives).toEqual([false, true, false, true]);
  });

  it('is not live while the page is away, and takes its interests again, with one catch-up, when it is shown from the back button', async () => {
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

describe('when the host lets go of interests for room', () => {
  it('drops the interests the host names and no others, says that it is not live, and asks again after a wait', async () => {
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

    host.told(lost('interest-1'));
    expect(lives, 'the interest the host names is gone, and the other is kept').toEqual({ north: [true, false], south: [true] });
    expect(host.released, 'the host let go of it itself: there is nothing for the page to let go of').toEqual([]);
    expect(host.waits()).toEqual([1000]);

    await host.later();
    expect(host.asked, 'it asked again for what it lost, and for that alone').toHaveLength(3);
    expect(lives.north).toEqual([true, false, true]);
    host.turn();
    expect(page.calls, 'and is told once, with everything, when the host grants it').toEqual([EVERYTHING]);
  });

  it('is not ended by an identifier that a window made up, or by the identifier of the load it chose', async () => {
    const host = rig({ load: 'load-1' });
    await follow(host, NORTH, { data: true });
    const lives: boolean[] = [];
    host.follower.onLive(NORTH, (live) => lives.push(live));

    host.told(lost('load-1', 'made-up', 'interest-99'));
    expect(lives).toEqual([true]);
    expect(host.waits()).toEqual([]);
  });

  it('is not ended by a notice that comes after it took another interest: it drops the one the notice names', async () => {
    const host = rig();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined);
    host.follower.onLive(NORTH, (live) => lives.push(live));
    await settle();
    host.follower.onChange(NORTH, () => undefined, { data: true });
    await settle();
    expect([...host.granted.keys()], 'the interest with data replaced the first').toEqual(['interest-2']);
    expect(lives).toEqual([false, true, false, true]);

    host.told(lost('interest-1'));
    expect(lives, 'the notice was on its way when the page took the second: it names the first, which is gone').toEqual([false, true, false, true]);
    expect(host.waits()).toEqual([]);
    expect(host.follower.stats().interests).toBe(1);
  });

  it('drops an interest that the host names before the page has read the answer that granted it, and asks again', async () => {
    const host = rig();
    const lives: boolean[] = [];
    host.follower.onChange(NORTH, () => undefined, { data: true });
    host.follower.onLive(NORTH, (live) => lives.push(live));
    host.told(lost('interest-1'));
    await settle();
    expect(lives, 'it was let go of before the page knew that it had it').toEqual([false]);
    expect(host.released).toEqual([]);
    expect(host.waits()).toEqual([1000]);

    await host.later();
    expect(lives).toEqual([false, true]);
  });

  it('asks again for everything it holds when the host says that it let go of more than it names', async () => {
    const host = rig();
    await follow(host, NORTH, { data: true });
    await follow(host, SOUTH, { data: true });
    const asked = host.asked.length;

    host.told(lost('*'));
    expect(host.follower.stats().interests).toBe(0);
    expect(host.waits()).toEqual([1000, 1000]);
    await host.later();
    await host.later();
    expect(host.asked).toHaveLength(asked + 2);
    expect(host.follower.stats().interests).toBe(2);
  });

  it('waits longer each time the host lets go of the same interest within half a minute, and begins again once it was kept that long', async () => {
    const host = rig();
    await follow(host, NORTH, { data: true });

    host.told(lost('interest-1'));
    expect(host.waits(), 'the first time').toEqual([1000]);
    await host.later();
    expect(host.waits(), 'it is kept: the half minute that ends the count begins').toEqual([30_000]);

    host.told(lost('interest-2'));
    expect(host.waits(), 'the second time within it, which ends that half minute').toEqual([2000]);
    await host.later();
    host.told(lost('interest-3'));
    expect(host.waits(), 'the third').toEqual([4000]);
    await host.later();
    expect(host.waits()).toEqual([30_000]);

    await host.later();
    expect(host.waits(), 'it was kept for half a minute').toEqual([]);
    host.told(lost('interest-4'));
    expect(host.waits(), 'the count began again').toEqual([1000]);
  });

  it('asks nothing while the page is hidden, and asks as soon as it is shown again', async () => {
    const host = rig();
    await follow(host, NORTH, { data: true });
    const asked = host.asked.length;

    host.hide();
    host.told(lost('interest-1'));
    expect(host.waits()).toEqual([1000]);
    await host.later();
    expect(host.asked, 'the wait ended while the page was hidden: nothing was asked').toHaveLength(asked);

    host.show();
    await settle();
    expect(host.asked).toHaveLength(asked + 1);
    expect(host.follower.stats().interests).toBe(1);
  });

  it('is live again when the page is shown from the back button, which is a page that begins again', async () => {
    const host = rig();
    await follow(host, NORTH, { data: true });
    const lives: boolean[] = [];
    host.follower.onLive(NORTH, (live) => lives.push(live));

    host.told(lost('interest-1'));
    host.pagehide();
    expect(host.waits(), 'a page that is gone from view asks for nothing').toEqual([]);
    host.pageshow();
    await settle();
    expect(lives).toEqual([true, false, true]);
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

    host.told(signal({ data: true }), 'main');
    host.told(lost('interest-1'), 'a-plugin-window');
    host.turn();
    expect(page.calls, 'nothing that a window emitted tells the page that anything changed').toEqual([]);
    expect(lives, 'and nothing that a window emitted ends its interest').toEqual([false, true]);

    host.told(signal({ data: true }));
    host.told(signal({ recording: true }), '');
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

  it('is live as soon as the host grants the interest, though the socket that the runtime opened at load was never seen', async () => {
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

    const again = new scope.WebSocket(eventsUrl);
    expect(lives, 'the runtime opens another socket only when the one it had dropped').toEqual([false, true, false]);
    again.dispatchEvent(new Event('open'));
    await settle();
    host.turn();
    expect(lives).toEqual([false, true, false, true]);
    expect(page.calls, 'and the page is told once, with everything, for what it missed while the socket was away').toEqual([EVERYTHING]);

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

describe('the listeners', () => {
  it('are not called by a payload of another follower', () => {
    const listener = vi.fn();
    const host = rig();
    host.follower.onChange(NORTH, listener);
    host.told(lost('somebody-else'));
    host.turn();
    expect(listener).not.toHaveBeenCalled();
  });
});
