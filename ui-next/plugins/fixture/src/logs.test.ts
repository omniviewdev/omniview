import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { logCommandsOf, logTargetsOf, type FixtureLogCounters, type FixtureLogHooks } from './logs';

// The fixture plugin's Logs sessions (logs.ts): eleven targets of one item, the first eight over the kit's synthetic feed and the last three over a fake feed of a set of sources (sourcesFeed.test.ts), so that a check can see every state the host's
// Logs tool draws and count what a session opens, closes and listens to. The fixture is a plugin as far as the host can tell: what it hands over is a `LogTargetV1`.

const ITEM = { name: 'orders-api', group: 'north-yard' } as const;
const counters = (): FixtureLogCounters => {
  const found: unknown = Reflect.get(window, '__fixtureLogs');
  if (typeof found !== 'object' || found === null) {
    throw new Error('the fixture published no counters');
  }

  return found as FixtureLogCounters;
};

/** The members the counters offer besides the three numbers: not enumerable, so they are not in `{ ...counters }`. */
const hooks = (): FixtureLogHooks => {
  const found = counters();
  if (typeof Reflect.get(found, 'stats') !== 'function') {
    throw new Error('the fixture published no way to read what its sources emitted');
  }

  return found as FixtureLogCounters & FixtureLogHooks;
};

beforeEach(() => {
  Reflect.deleteProperty(window, '__fixtureLogs');
  vi.useFakeTimers({
    toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'performance', 'Date'],
  });
});

afterEach(() => {
  vi.useRealTimers();
});

describe("the fixture's Logs sessions", () => {
  it("are eleven targets of one item: an id of their own, the item's group as the scope but for the twin, and the item as the resource a card links to", () => {
    const targets = logTargetsOf(ITEM);
    expect(targets.map((target) => target.title)).toEqual([
      'orders-api/app',
      'orders-api/migrate',
      'orders-api/sync',
      'orders-api/audit',
      'orders-api/pair',
      'orders-api/late',
      'orders-api/app',
      'orders-api/quiet',
      'orders-api/many',
      'orders-api/few',
      'orders-api/reads',
    ]);
    expect(new Set(targets.map((target) => target.id)).size).toBe(11);
    expect(targets.map((target) => target.scope)).toEqual([
      ...Array<string>(6).fill('north-yard'),
      'south-yard',
      ...Array<string>(4).fill('north-yard'),
    ]);
    for (const target of targets) {
      expect(target.resource).toMatchObject({
        label: 'Item orders-api',
        kind: 'Item',
        route: { page: 'item', params: { name: 'orders-api', group: 'north-yard' } },
      });
    }
  });

  it("has a third set of sources that is read again: a command whose label is not the first session's (the seam presses that one by name), and hooks that do not show in the counters", () => {
    const commands = logCommandsOf(ITEM, undefined);
    expect(commands).toHaveLength(11);
    expect(commands.at(-1)).toMatchObject({ id: 'logs-reads' });
    expect(commands.filter((command) => command.label.includes('Logs: app'))).toHaveLength(1);
    expect(logTargetsOf(ITEM)[10]?.id).toBe('item/orders-api/reads');
    const feed = logTargetsOf(ITEM)[10]?.open({ previous: true });
    expect({ ...counters() }).toEqual({ opened: 1, closed: 0, listeners: 0 });
    const found = hooks();
    expect(found.opens).toEqual([{ previous: true }]);
    expect(typeof found.failNextOpen).toBe('function');
    expect(typeof found.noPrevious).toBe('function');
    void feed?.close();
  });

  it('has a hook that makes the next open of the set that is read again fail while it is starting: the feed is made, says Since and Previous, lists no source and writes no line, and then fails with the reason as its cause, once', () => {
    const target = logTargetsOf(ITEM)[10];
    // The hooks are the page's, made by its first open of a session: the set is opened once before a check says how the next open goes.
    void target?.open()?.close();
    hooks().failNextStart('The pod is not ready');
    const failing = target?.open({ previous: true });
    expect(failing?.getSnapshot()).toMatchObject({
      state: 'starting',
      sources: [],
      options: {
        since: { label: expect.any(String) as string },
        previous: { label: expect.any(String) as string },
      },
    });
    expect(failing?.getSnapshot().cause).toBeUndefined();
    vi.advanceTimersByTime(1_000);
    expect(failing?.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { message: 'The pod is not ready' },
    });
    expect(failing?.read(100).lines).toEqual([]);
    expect(hooks().opens).toEqual([{}, { previous: true }]);
    // Once: the open after it is a feed that streams.
    const next = target?.open({ previous: true });
    vi.advanceTimersByTime(1_000);
    expect(next?.getSnapshot().state).toBe('streaming');
    expect(next?.getSnapshot().sources?.length).toBeGreaterThan(0);
    expect({ ...counters() }).toEqual({ opened: 3, closed: 1, listeners: 0 });
    void failing?.close();
    void next?.close();
    expect({ ...counters() }).toEqual({ opened: 3, closed: 3, listeners: 0 });
  });

  it('keeps the feed that fails while it is starting in its state until a held feed is let go, as a check holds the others (`hold`, `endHeld`): the host sees it starting for as long as the check wants', () => {
    const target = logTargetsOf(ITEM)[10];
    void target?.open()?.close();
    hooks().hold(true);
    hooks().failNextStart('The pod is not ready');
    const failing = target?.open();
    vi.advanceTimersByTime(10_000);
    expect(failing?.getSnapshot().state).toBe('starting');
    hooks().endHeld();
    expect(failing?.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { message: 'The pod is not ready' },
    });
    void failing?.close();
  });

  it('does not fail a feed that was closed while it was starting: the close takes the failure away, and the feed says it ended', () => {
    const target = logTargetsOf(ITEM)[10];
    void target?.open()?.close();
    hooks().failNextStart('The pod is not ready');
    const failing = target?.open();
    void failing?.close();
    vi.advanceTimersByTime(10_000);
    expect(failing?.getSnapshot().state).toBe('ended');
    expect(failing?.getSnapshot().cause).toBeUndefined();
  });

  it('has a twin of the first: its title and another id and another yard as its scope, so the strip has two tabs of one title and each says which yard it is (TI1)', () => {
    const [app, , , , , , twin] = logTargetsOf(ITEM);
    expect(twin?.title).toBe(app?.title);
    expect(twin?.id).not.toBe(app?.id);
    expect(twin).toMatchObject({ id: 'item/orders-api/app@south-yard', scope: 'south-yard' });
    expect(app?.scope).toBe('north-yard');
    // Opened by the same press as any other: its own stream, which goes on.
    const feed = twin?.open();
    vi.advanceTimersByTime(1_000);
    expect(feed?.getSnapshot().state).toBe('streaming');
    void feed?.close();
  });

  it('has one session that follows two sources: it lists them with their labels and its lines take them in turn; the others follow one and list none', () => {
    const targets = logTargetsOf(ITEM);
    const pair = targets[4]?.open();
    expect(pair?.getSnapshot().sources).toEqual([
      { id: 'pair/app', label: 'app' },
      { id: 'pair/worker', label: 'worker' },
    ]);
    vi.advanceTimersByTime(500);
    const lines = pair?.read(100).lines ?? [];
    expect(lines.length).toBeGreaterThan(4);
    expect(lines.map((line) => line.source)).toEqual(
      lines.map((line) => (line.seq % 2 === 1 ? 'pair/app' : 'pair/worker')),
    );
    const single = targets[0]?.open();
    expect(single?.getSnapshot().sources).toBeUndefined();
    void pair?.close();
    void single?.close();
  });

  it("has one session whose second source speaks later (the log's Source column appears while it is open): one source is listed at first, and `speak()` lists a second and writes its first line, once", () => {
    const second = 'late/orders-7d8c6f49b-f8q4m/init-migrations';
    const late = logTargetsOf(ITEM)[5]?.open();
    expect(late?.getSnapshot().sources).toEqual([{ id: 'late/app' }]);
    vi.advanceTimersByTime(100);
    const before = late?.read(1_000).lines ?? [];
    expect(before.length).toBeGreaterThan(10);
    expect(new Set(before.map((line) => line.source))).toEqual(new Set(['late/app']));

    hooks().speak();
    expect(late?.getSnapshot().sources).toEqual([{ id: 'late/app' }, { id: second }]);
    const spoke = late?.read(1_000).lines ?? [];
    expect(spoke.filter((line) => line.source === second)).toHaveLength(1);
    // Once: it has spoken, and a second call lists nothing new and writes nothing.
    const listed = late?.getSnapshot();
    hooks().speak();
    expect(late?.getSnapshot()).toBe(listed);
    expect((late?.read(1_000).lines ?? []).filter((line) => line.source === second)).toHaveLength(
      0,
    );
    void late?.close();
  });

  it('does not speak for a session that was closed, and does nothing when no session has a second source to give', () => {
    const targets = logTargetsOf(ITEM);
    const late = targets[5]?.open();
    const app = targets[0]?.open();
    void late?.close();
    hooks().speak();
    expect(late?.getSnapshot().sources).toEqual([{ id: 'late/app' }]);
    expect(app?.getSnapshot().sources).toBeUndefined();
    void app?.close();
  });

  it('start nothing until the host opens them, and count what a check reads: opened, closed, and the listeners on their feeds now', () => {
    const [stream] = logTargetsOf(ITEM);
    expect(Reflect.get(window, '__fixtureLogs')).toBeUndefined();
    const feed = stream?.open();
    expect(counters()).toEqual({ opened: 1, closed: 0, listeners: 0 });
    const first = feed?.subscribe(() => undefined);
    const second = feed?.subscribe(() => undefined);
    expect(counters().listeners).toBe(2);
    first?.();
    first?.();
    expect(counters().listeners).toBe(1);
    void feed?.close();
    expect(counters()).toEqual({ opened: 1, closed: 1, listeners: 1 });
    void feed?.close();
    expect(counters().closed).toBe(1);
    second?.();
    expect(counters().listeners).toBe(0);
  });

  it('give the first a stream that goes on at about twenty lines a second', () => {
    const feed = logTargetsOf(ITEM)[0]?.open();
    vi.advanceTimersByTime(1_000);
    expect(feed?.getSnapshot().state).toBe('streaming');
    expect(feed?.stats().received).toBeGreaterThanOrEqual(15);
    expect(feed?.stats().received).toBeLessThanOrEqual(25);
    vi.advanceTimersByTime(60_000);
    expect(feed?.getSnapshot().state).toBe('streaming');
    void feed?.close();
  });

  it('give the second a stream that ends after a moment of lines', () => {
    const feed = logTargetsOf(ITEM)[1]?.open();
    vi.advanceTimersByTime(1_000);
    expect(feed?.getSnapshot().state).toBe('streaming');
    vi.advanceTimersByTime(1_000);
    expect(feed?.getSnapshot()).toMatchObject({ state: 'ended', cause: undefined });
    expect(feed?.stats().received).toBeGreaterThan(10);
  });

  it('give the third a stream that fails with a cause, after a moment of lines', () => {
    const feed = logTargetsOf(ITEM)[2]?.open();
    vi.advanceTimersByTime(1_000);
    expect(feed?.getSnapshot().state).toBe('streaming');
    vi.advanceTimersByTime(1_000);
    expect(feed?.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'source', message: 'The source did not answer' },
    });
    expect(feed?.stats().received).toBeGreaterThan(10);
  });

  it("have one that makes no line at all, and stays connected: the toolbar's Clear and Copy have nothing to act on there, and say why", () => {
    const quiet = logTargetsOf(ITEM)[7];
    expect(quiet).toMatchObject({ id: 'item/orders-api/quiet', title: 'orders-api/quiet' });
    const feed = quiet?.open();
    vi.advanceTimersByTime(5_000);
    expect(feed?.stats()).toEqual({ received: 0, dropped: 0, held: 0, live: 0 });
    expect(feed?.getSnapshot().state).toBe('streaming');
    expect(feed?.read(100)).toEqual({ lines: [], dropped: 0, held: 0 });
    void feed?.close();
  });

  it('give the fourth ten thousand lines a second', () => {
    const feed = logTargetsOf(ITEM)[3]?.open();
    vi.advanceTimersByTime(1_000);
    expect(feed?.stats().received).toBeGreaterThanOrEqual(9_500);
    expect(feed?.stats().received).toBeLessThanOrEqual(10_500);
    void feed?.close();
  });

  it('close what they opened: the clocks stop, the stream is over, and nothing is left running', () => {
    const feeds = logTargetsOf(ITEM).map((target) => target.open());
    expect(vi.getTimerCount()).toBeGreaterThan(0);
    for (const feed of feeds) {
      void feed.close();
    }

    expect(vi.getTimerCount()).toBe(0);
    expect(feeds.map((feed) => feed.getSnapshot().state)).toEqual(Array<string>(11).fill('ended'));
    expect(counters()).toMatchObject({ opened: 11, closed: 11 });
  });

  it("drop what they held when they are closed, as the runtime's stream does: a stream the host keeps after closing it (A21) holds no line", () => {
    const feed = logTargetsOf(ITEM)[3]?.open();
    vi.advanceTimersByTime(1_000);
    expect(feed?.stats().held).toBeGreaterThan(0);
    void feed?.close();
    expect(feed?.stats().held).toBe(0);
    expect(feed?.read(100).lines).toEqual([]);
  });

  it('drop what they held when they are closed while paused too, and are still over: a pause the reader never lifted does not keep the lines of a stream the host holds after closing it', () => {
    const feed = logTargetsOf(ITEM)[3]?.open();
    vi.advanceTimersByTime(500);
    feed?.pause();
    vi.advanceTimersByTime(500);
    expect(feed?.getSnapshot()).toMatchObject({ state: 'paused', paused: true });
    expect(feed?.stats().held).toBeGreaterThan(0);
    void feed?.close();
    expect(feed?.stats().held).toBe(0);
    expect(feed?.getSnapshot().state).toBe('ended');
  });

  it('count every call to close, per feed and in the order the feeds were opened, repeats included, where `closed` counts a feed once: a host that closes a stream twice is seen', () => {
    const targets = logTargetsOf(ITEM);
    const app = targets[0]?.open();
    const ends = targets[1]?.open();
    void app?.close();
    void app?.close();
    void ends?.close();
    expect(counters()).toMatchObject({ opened: 2, closed: 2 });
    expect([...hooks().closeCalls]).toEqual([2, 1]);
    expect(Object.keys(counters())).toEqual(['opened', 'closed', 'listeners']);
  });

  it('keep what happened to a stream that failed or ended on its own: closing it later is no new end', () => {
    const [, ends, fails] = logTargetsOf(ITEM);
    const over = ends?.open();
    const broken = fails?.open();
    vi.advanceTimersByTime(3_000);
    void over?.close();
    void broken?.close();
    expect(over?.getSnapshot().state).toBe('ended');
    expect(broken?.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { message: 'The source did not answer' },
    });
    expect(vi.getTimerCount()).toBe(0);
  });
});

describe('what a check reads of the sources, apart from the three counters', () => {
  it('is what the sources emitted, still hold (nobody read it) and dropped, in members that are not enumerable: the counters stay the three numbers a check compares', () => {
    const feed = logTargetsOf(ITEM)[3]?.open();
    vi.advanceTimersByTime(1_000);
    const { emitted, held, dropped } = hooks().stats();
    expect(emitted).toBeGreaterThanOrEqual(9_500);
    expect(emitted).toBeLessThanOrEqual(10_500);
    expect({ emitted, held, dropped }).toEqual({
      emitted: feed?.stats().received,
      held: feed?.stats().held,
      dropped: 0,
    });
    expect(held).toBe(emitted);
    expect(Object.keys(counters())).toEqual(['opened', 'closed', 'listeners']);
    expect({ ...counters() }).toEqual({ opened: 1, closed: 0, listeners: 0 });
    void feed?.close();
  });

  it("keeps what nobody reads up to the stream's bound and counts the rest as dropped: every line emitted is held, dropped or read", () => {
    const feed = logTargetsOf(ITEM)[3]?.open();
    vi.advanceTimersByTime(12_000);
    const full = hooks().stats();
    expect(full.held).toBe(100_000);
    expect(full.dropped).toBeGreaterThanOrEqual(19_000);
    expect(full.emitted).toBe(full.held + full.dropped);
    const batch = feed?.read(1_000);
    expect(batch?.lines).toHaveLength(1_000);
    const after = hooks().stats();
    expect(after.held).toBe(99_000);
    expect(after.emitted).toBe(after.held + after.dropped + 1_000);
    void feed?.close();
  });

  it('stops the sources when told to, and only the sources: the feed stays open and listened to, and nothing more is emitted', () => {
    const feed = logTargetsOf(ITEM)[3]?.open();
    const stop = feed?.subscribe(() => undefined);
    vi.advanceTimersByTime(1_000);
    const before = hooks().stats().emitted;
    hooks().stopSources();
    vi.advanceTimersByTime(2_000);
    expect(hooks().stats().emitted).toBe(before);
    expect(counters()).toMatchObject({ opened: 1, closed: 0, listeners: 1 });
    expect(feed?.getSnapshot().state).toBe('streaming');
    stop?.();
    void feed?.close();
  });

  it('counts a feed that was closed in what was emitted and dropped, and no longer in what it holds', () => {
    const [first, , , audit] = logTargetsOf(ITEM);
    const a = first?.open();
    const b = audit?.open();
    vi.advanceTimersByTime(1_000);
    const open = hooks().stats();
    void b?.close();
    const closed = hooks().stats();
    expect(closed.emitted).toBe(open.emitted);
    expect(closed.held).toBeLessThan(open.held);
    expect(closed.held).toBe(a?.stats().held);
    void a?.close();
  });
});

describe('the streams a check holds live (`hold`, `endHeld`)', () => {
  // A check that presses a target again needs the stream its second press opened to be live at its third, however slow its page: the first press's stream comes to its state by itself (1.5 s after it opens), and the one opened
  // while the check holds is the one that does not, until the check says so.
  it('stay live where they would end or fail by themselves, only for the feeds opened while the hold is on, and come to their state when told', () => {
    const [, ends, fails] = logTargetsOf(ITEM);
    const early = ends?.open();
    hooks().hold(true);
    const held = ends?.open();
    const heldFails = fails?.open();
    hooks().hold(false);
    const late = ends?.open();
    vi.advanceTimersByTime(3_000);
    expect(early?.getSnapshot().state).toBe('ended');
    expect(late?.getSnapshot().state).toBe('ended');
    expect(held?.getSnapshot().state).toBe('streaming');
    expect(heldFails?.getSnapshot().state).toBe('streaming');
    vi.advanceTimersByTime(60_000);
    expect(held?.getSnapshot().state).toBe('streaming');
    hooks().endHeld();
    expect(held?.getSnapshot()).toMatchObject({ state: 'ended', cause: undefined });
    expect(heldFails?.getSnapshot()).toMatchObject({
      state: 'failed',
      cause: { stage: 'source', message: 'The source did not answer' },
    });
    // Nothing is held any more: another call ends nothing, and the hooks are no counters.
    hooks().endHeld();
    expect({ ...counters() }).toEqual({ opened: 4, closed: 0, listeners: 0 });
    expect(Object.keys(counters())).toEqual(['opened', 'closed', 'listeners']);
    for (const feed of [early, held, heldFails, late]) {
      void feed?.close();
    }
  });

  it('forget a held stream that is closed before it is told to end: it is over as a closed stream is, nothing fails it later, and no timer is left', () => {
    const [app, , fails] = logTargetsOf(ITEM);
    // The hooks are on the counters, which exist once a feed has been opened (the logs probe presses a command before it holds a stream).
    const first = app?.open();
    hooks().hold(true);
    const held = fails?.open();
    hooks().hold(false);
    void held?.close();
    hooks().endHeld();
    expect(held?.getSnapshot()).toMatchObject({ state: 'ended', cause: undefined });
    void first?.close();
    vi.advanceTimersByTime(5_000);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('hold nothing by default: a feed opened with no hold on ends by itself, 1.5 s after it opens, as it always did', () => {
    const [, ends] = logTargetsOf(ITEM);
    const feed = ends?.open();
    vi.advanceTimersByTime(1_500);
    expect(feed?.getSnapshot().state).toBe('ended');
    expect(typeof hooks().hold).toBe('function');
    expect(typeof hooks().endHeld).toBe('function');
  });
});
