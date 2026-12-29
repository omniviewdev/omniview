import type { LogFeedLine } from '@omniviewdev/kit';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  LogFeedSourcesV1,
  LogFeedSourceV1,
  LogFeedV1,
  LogOpenOptionsV1,
  LogSourceSelectionV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { logTargetsOf, type FixtureLogHooks } from './logs';

// The fixture's two Logs sessions of a SET of sources (logs.ts, sourcesFeed.ts): a fake feed that implements the widened contract of a log feed (plugins/contract/v1.ts, LOGS-MS) the way a plugin on the SDK's v2 scheduler does, so that
// the host's strip, picker, states and card can be run against it in a real engine and in a test. `many` has a catalog of 340 sources over two dimensions (`unit`, 34 values, and `part`, 10), a limit of 20 and a ceiling of 100; `few` has a catalog
// of six, which the strip can draw as chips. Nothing here names what the sources are: they are units and parts. Time is the test's.

const ITEM = { name: 'orders-api', group: 'north-yard' } as const;
const MANY = 8;
const FEW = 9;
const READS = 10;
const DEFAULT: LogSourceSelectionV1 = { rules: [{ defaultsOnly: true }], include: [], exclude: [] };
const selection = (patch: Partial<LogSourceSelectionV1>): LogSourceSelectionV1 => ({
  ...DEFAULT,
  ...patch,
});

/** The sources of `many` that hold a slot when it opens: the first 20 of the 272 the default rule takes, by rank, that can be opened (three fail when they are, two end at once and two are not openable yet). */
const STREAMING_AT_OPEN = [
  'unit-01/part-a',
  'unit-01/part-b',
  'unit-01/part-d',
  'unit-01/part-f',
  'unit-01/part-g',
  'unit-01/part-h',
  'unit-02/part-a',
  'unit-02/part-c',
  'unit-02/part-d',
  'unit-02/part-e',
  'unit-02/part-h',
  'unit-03/part-a',
  'unit-03/part-b',
  'unit-03/part-c',
  'unit-03/part-e',
  'unit-03/part-f',
  'unit-03/part-g',
  'unit-03/part-h',
  'unit-04/part-b',
  'unit-04/part-c',
];
const FAILED_AT_OPEN = ['unit-01/part-c', 'unit-02/part-b', 'unit-03/part-d'];
const FORBIDDEN = 'Forbidden: reading this source is not allowed';

const hooks = (): FixtureLogHooks => {
  const found: unknown = Reflect.get(window, '__fixtureLogs');
  if (
    typeof found !== 'object' ||
    found === null ||
    typeof Reflect.get(found, 'refuseSelect') !== 'function'
  ) {
    throw new Error('the fixture published no way to change what its sets of sources do');
  }

  return found as FixtureLogHooks;
};

const kept: LogFeedV1[] = [];

function open(index: number, options?: LogOpenOptionsV1): LogFeedV1 {
  const target = logTargetsOf(ITEM)[index];
  if (target === undefined) {
    throw new Error(`the fixture has no target ${String(index)}`);
  }

  const feed = target.open(options);
  kept.push(feed);
  return feed;
}

function catalogOf(feed: LogFeedV1): LogFeedSourcesV1 {
  if (feed.sources === undefined) {
    throw new Error('the feed has no calls to choose its sources with');
  }

  return feed.sources;
}

const summaryOf = (feed: LogFeedV1) => {
  const summary = feed.getSnapshot().summary;
  if (summary === undefined) {
    throw new Error('the feed says no counts');
  }

  return summary;
};

const listing = (feed: LogFeedV1): readonly LogFeedSourceV1[] => feed.getSnapshot().sources ?? [];
const idsIn = (feed: LogFeedV1, state: string): string[] =>
  listing(feed)
    .filter((source) => source.state === state)
    .map((source) => source.id);
const sourceOf = (feed: LogFeedV1, id: string): LogFeedSourceV1 | undefined =>
  listing(feed).find((source) => source.id === id);
const linesOf = (feed: LogFeedV1): readonly LogFeedLine[] => feed.read(1_000_000).lines;
const at = (line: LogFeedLine): number => Date.parse(line.timestamp);

beforeEach(() => {
  Reflect.deleteProperty(window, '__fixtureLogs');
  vi.useFakeTimers({
    toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'performance', 'Date'],
  });
});

afterEach(() => {
  for (const feed of kept.splice(0)) {
    void feed.close();
  }

  vi.useRealTimers();
});

describe("the fixture's set of 340 sources", () => {
  it('says its dimensions, what its resource supports, and counts that add up: 20 stream of the 272 the default rule takes, and the rest wait, wait to be openable, ended or failed', () => {
    const feed = open(MANY);
    const snapshot = feed.getSnapshot();
    expect(snapshot.dimensions).toEqual([
      { key: 'unit', label: 'Unit' },
      { key: 'part', label: 'Part' },
    ]);
    // Neither option is declared: a view that draws Since and Previous for what its feed declares draws neither here, and the strip's sweeps measure a filter row that has only the strip in it.
    expect(snapshot.options).toBeUndefined();
    expect(snapshot.state).toBe('streaming');
    expect(snapshot.stalled).toBeUndefined();
    expect(snapshot.endMessage).toBeUndefined();
    expect(summaryOf(feed)).toEqual({
      total: 340,
      selected: 272,
      streaming: 20,
      waiting: 245,
      pending: 2,
      failed: 3,
      failureClass: 'FORBIDDEN',
      limit: 20,
      ceiling: 100,
      revision: 1,
      catalogStopped: false,
    });
  });

  it('lists the sources that are selected, in rank order, the limit and 100 more of them, with the words behind each state, and none that is only in the catalog', () => {
    const feed = open(MANY);
    const listed = listing(feed);
    expect(listed).toHaveLength(120);
    expect(new Set(listed.map((source) => source.id)).size).toBe(120);
    expect(
      listed.every(
        (source) =>
          source.selected === true &&
          source.label === source.id &&
          source.labels?.unit !== undefined &&
          source.labels.part !== undefined,
      ),
    ).toBe(true);
    expect(idsIn(feed, 'streaming')).toEqual(STREAMING_AT_OPEN);
    expect(idsIn(feed, 'failed')).toEqual(FAILED_AT_OPEN);
    expect(idsIn(feed, 'ended')).toEqual(['unit-01/part-e', 'unit-02/part-f']);
    expect(idsIn(feed, 'pending')).toEqual(['unit-02/part-g', 'unit-04/part-a']);
    expect(idsIn(feed, 'waiting')).toHaveLength(93);
    expect(listed.map((source) => source.id).slice(0, 8)).toEqual([
      'unit-01/part-a',
      'unit-01/part-b',
      'unit-01/part-c',
      'unit-01/part-d',
      'unit-01/part-e',
      'unit-01/part-f',
      'unit-01/part-g',
      'unit-01/part-h',
    ]);
    expect(sourceOf(feed, 'unit-01/part-c')).toMatchObject({
      state: 'failed',
      code: 'FORBIDDEN',
      message: FORBIDDEN,
      pinned: false,
    });
    expect(sourceOf(feed, 'unit-01/part-e')).toMatchObject({
      state: 'ended',
      message: 'The source finished',
    });
    expect(sourceOf(feed, 'unit-02/part-g')).toMatchObject({
      state: 'pending',
      message: 'No instance to read yet',
    });
    expect(sourceOf(feed, 'unit-04/part-d')).toMatchObject({
      state: 'waiting',
      waitingReason: 'limit',
    });
    expect(sourceOf(feed, 'unit-01/part-a')).toMatchObject({
      state: 'streaming',
      selected: true,
      pinned: false,
    });
    expect(sourceOf(feed, 'unit-01/part-a')?.waitingReason).toBeUndefined();
    expect(sourceOf(feed, 'unit-01/part-a')?.code).toBeUndefined();
    // The two parts outside the default rule are in the catalog and not in the listing.
    expect(
      listed.some((source) => source.labels?.part === 'part-i' || source.labels?.part === 'part-j'),
    ).toBe(false);
  });

  it('is the same status until something in it changes: lines that come, and read, change nothing; a listing, a state and a count change it', async () => {
    const feed = open(MANY);
    await vi.advanceTimersByTimeAsync(1_000);
    const status = feed.getSnapshot();
    expect(feed.getSnapshot()).toBe(status);
    await vi.advanceTimersByTimeAsync(500);
    linesOf(feed);
    expect(feed.getSnapshot()).toBe(status);
    const listener = vi.fn();
    const stop = feed.subscribe(listener);
    await catalogOf(feed).select(selection({ exclude: ['unit-01/part-a'] }));
    expect(listener).toHaveBeenCalled();
    expect(feed.getSnapshot()).not.toBe(status);
    stop();
  });

  it('opens with the selection and the limit the host gives it when it reopens the session, and with the default selection and the limit of 20 when it gives none', () => {
    const again = open(MANY, { selection: selection({ exclude: ['unit-01/part-a'] }), limit: 5 });
    expect(summaryOf(again)).toMatchObject({
      selected: 271,
      streaming: 5,
      waiting: 259,
      limit: 5,
      revision: 1,
    });
    expect(sourceOf(again, 'unit-01/part-a')).toBeUndefined();
    const clamped = open(MANY, { limit: 1_000 });
    expect(summaryOf(clamped)).toMatchObject({ limit: 100, streaming: 100, waiting: 165 });
  });
});

describe('the pages of its catalog', () => {
  it('gives a page of 50 in the order of the labels, with the counts and the values of each dimension with the first, and a cursor that leads on from the last row', async () => {
    const feed = open(MANY);
    const first = await catalogOf(feed).list({}, undefined);
    expect(first.sources).toHaveLength(50);
    expect(first.sources.map((row) => row.label)).toEqual(
      [...first.sources.map((row) => row.label)].sort(),
    );
    expect(first.sources[0]).toMatchObject({
      id: 'unit-01/part-a',
      label: 'unit-01/part-a',
      labels: { unit: 'unit-01', part: 'part-a' },
      state: 'streaming',
      selected: true,
      pinned: false,
      kind: 'log',
      default: true,
    });
    expect(first).toMatchObject({ revision: 1, total: 340, matching: 340 });
    expect(first.next).toBeTypeOf('string');
    const unit = first.facets?.find((facet) => facet.key === 'unit');
    expect(unit?.more).toBe(true);
    expect(unit?.values).toHaveLength(20);
    expect(unit?.values[0]).toEqual({ value: 'unit-01', count: 10 });
    const part = first.facets?.find((facet) => facet.key === 'part');
    expect(part).toEqual({
      key: 'part',
      more: false,
      values: ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j'].map((letter) => ({
        value: `part-${letter}`,
        count: 34,
      })),
    });
    const second = await catalogOf(feed).list({}, first.next);
    expect(second.sources).toHaveLength(50);
    expect(second.facets).toBeUndefined();
    expect(second.total).toBeUndefined();
    expect((second.sources[0]?.label ?? '') > (first.sources.at(-1)?.label ?? '')).toBe(true);
  });

  it('pages through every source once, in seven pages, and says no cursor on the last', async () => {
    const feed = open(MANY);
    const ids: string[] = [];
    let cursor: string | undefined;
    let pages = 0;
    do {
      const page = await catalogOf(feed).list({}, cursor);
      ids.push(...page.sources.map((row) => row.id));
      cursor = page.next;
      pages += 1;
    } while (cursor !== undefined && pages < 20);

    expect(pages).toBe(7);
    expect(ids).toHaveLength(340);
    expect(new Set(ids).size).toBe(340);
  });

  it('gives as many rows as the query asks for, from 1 to 200', async () => {
    const feed = open(MANY);
    expect((await catalogOf(feed).list({ limit: 7 }, undefined)).sources).toHaveLength(7);
    expect((await catalogOf(feed).list({ limit: 500 }, undefined)).sources).toHaveLength(200);
    expect((await catalogOf(feed).list({ limit: 0 }, undefined)).sources).toHaveLength(1);
  });

  it('matches a text in the label, the id and the values, whatever its case; filters by value (or inside a key, and across keys), by the negation of a value, and by state', async () => {
    const feed = open(MANY);
    const sources = catalogOf(feed);
    expect((await sources.list({ text: 'UNIT-07' }, undefined)).matching).toBe(10);
    expect((await sources.list({ text: 'part-c' }, undefined)).matching).toBe(34);
    expect(
      (await sources.list({ text: 'unit-07/part-c' }, undefined)).sources.map((row) => row.id),
    ).toEqual(['unit-07/part-c']);
    expect(
      (
        await sources.list(
          {
            where: [
              { key: 'unit', values: ['unit-01', 'unit-02'] },
              { key: 'part', values: ['part-a'] },
            ],
          },
          undefined,
        )
      ).sources.map((row) => row.id),
    ).toEqual(['unit-01/part-a', 'unit-02/part-a']);
    expect(
      (await sources.list({ where: [{ key: 'part', values: ['part-a'], not: true }] }, undefined))
        .matching,
    ).toBe(306);
    expect(
      (await sources.list({ where: [{ key: 'colour', values: ['red'] }] }, undefined)).matching,
    ).toBe(0);
    expect(
      (await sources.list({ where: [{ key: 'colour', values: ['red'], not: true }] }, undefined))
        .matching,
    ).toBe(340);
    const failed = await sources.list({ states: ['failed'] }, undefined);
    expect(failed.sources.map((row) => row.id)).toEqual(FAILED_AT_OPEN);
    expect(
      failed.sources.every(
        (row) => row.state === 'failed' && row.code === 'FORBIDDEN' && row.message === FORBIDDEN,
      ),
    ).toBe(true);
    const waiting = await sources.list({ states: ['waiting'], limit: 200 }, undefined);
    expect(waiting).toMatchObject({ matching: 245 });
    expect(waiting.sources.every((row) => row.waitingReason === 'limit' && row.selected)).toBe(
      true,
    );
    expect((await sources.list({ states: ['available'] }, undefined)).matching).toBe(68);
    expect((await sources.list({ states: ['removed'] }, undefined)).matching).toBe(0);
  });

  it("counts the values of a dimension among the sources that match everything but that dimension's own filter", async () => {
    const feed = open(MANY);
    const page = await catalogOf(feed).list(
      { where: [{ key: 'unit', values: ['unit-01'] }] },
      undefined,
    );
    expect(page.matching).toBe(10);
    const unit = page.facets?.find((facet) => facet.key === 'unit');
    const part = page.facets?.find((facet) => facet.key === 'part');
    expect(unit?.values).toHaveLength(20);
    expect(unit?.values.every((value) => value.count === 10)).toBe(true);
    expect(part?.values).toHaveLength(10);
    expect(part?.values.every((value) => value.count === 1)).toBe(true);
  });

  it('leaves out the sources that were removed unless the query asks for that state', async () => {
    const feed = open(MANY);
    hooks().removeSource('unit-05/part-a');
    const sources = catalogOf(feed);
    expect((await sources.list({}, undefined)).matching).toBe(339);
    expect((await sources.list({ text: 'unit-05' }, undefined)).matching).toBe(9);
    const removed = await sources.list({ states: ['removed'] }, undefined);
    expect(removed.sources).toHaveLength(1);
    expect(removed.sources[0]).toMatchObject({
      id: 'unit-05/part-a',
      state: 'removed',
      selected: false,
    });
  });
});

describe('the values of a dimension', () => {
  it('pages through every value of a dimension in the order of the values, 20 at a time, with how many sources have each', async () => {
    const feed = open(MANY);
    const first = await catalogOf(feed).facetValues('unit', '', undefined);
    expect(first.values).toHaveLength(20);
    expect(first.values[0]).toEqual({ value: 'unit-01', count: 10 });
    expect(first.values.at(-1)).toEqual({ value: 'unit-20', count: 10 });
    expect(first.next).toBeTypeOf('string');
    const second = await catalogOf(feed).facetValues('unit', '', first.next);
    expect(second.values.map((entry) => entry.value)).toEqual(
      Array.from({ length: 14 }, (_, index) => `unit-${String(index + 21)}`),
    );
    expect(second.next).toBeUndefined();
  });

  it('narrows the values to the ones that hold a text, whatever its case, and has none for a key that is not a dimension', async () => {
    const feed = open(MANY);
    const some = await catalogOf(feed).facetValues('unit', 'UNIT-3', undefined);
    expect(some.values.map((entry) => entry.value)).toEqual([
      'unit-30',
      'unit-31',
      'unit-32',
      'unit-33',
      'unit-34',
    ]);
    expect(some.next).toBeUndefined();
    const parts = await catalogOf(feed).facetValues('part', 'part-', undefined);
    expect(parts.values).toHaveLength(10);
    expect(parts.values.every((entry) => entry.count === 34)).toBe(true);
    expect(await catalogOf(feed).facetValues('colour', '', undefined)).toEqual({
      values: [],
      next: undefined,
    });
  });
});

describe('a selection', () => {
  it('re-evaluates which sources stream and says the revision it made and the limit it took: the counts and the states follow', async () => {
    const feed = open(MANY);
    const result = await catalogOf(feed).select(
      { rules: [{ text: 'unit-07' }], include: [], exclude: [] },
      30,
    );
    expect(result).toEqual({ revision: 2, limit: 30 });
    expect(summaryOf(feed)).toEqual({
      total: 340,
      selected: 10,
      streaming: 10,
      waiting: 0,
      pending: 0,
      failed: 0,
      failureClass: '',
      limit: 30,
      ceiling: 100,
      revision: 2,
      catalogStopped: false,
    });
    expect(idsIn(feed, 'streaming')).toHaveLength(10);
    expect(listing(feed)).toHaveLength(10);
    expect(sourceOf(feed, 'unit-01/part-a')).toBeUndefined();
    const page = await catalogOf(feed).list({ states: ['available'], limit: 200 }, undefined);
    expect(page.matching).toBe(330);
    expect(page.sources.every((row) => !row.selected && row.state === 'available')).toBe(true);
  });

  it('keeps the limit when it is given none, and takes one from 1 to the ceiling of 100', async () => {
    const feed = open(MANY);
    expect((await catalogOf(feed).select(DEFAULT, 1_000)).limit).toBe(100);
    expect(summaryOf(feed)).toMatchObject({ limit: 100, streaming: 100, waiting: 165 });
    expect((await catalogOf(feed).select(DEFAULT)).limit).toBe(100);
    expect((await catalogOf(feed).select(DEFAULT, 0)).limit).toBe(1);
    expect(summaryOf(feed)).toMatchObject({ limit: 1, streaming: 1, waiting: 264 });
  });

  it('streams a source that is named before the sources that are not, in the place of the lowest of them: it is pinned, and the rest wait for a slot', async () => {
    const feed = open(MANY);
    await catalogOf(feed).select(selection({ include: ['unit-30/part-i'] }));
    expect(sourceOf(feed, 'unit-30/part-i')).toMatchObject({
      state: 'streaming',
      pinned: true,
      selected: true,
    });
    expect(listing(feed)[0]?.id).toBe('unit-30/part-i');
    const page = await catalogOf(feed).list({ text: 'unit-30/part-i' }, undefined);
    expect(page.sources[0]).toMatchObject({
      id: 'unit-30/part-i',
      state: 'streaming',
      pinned: true,
      selected: true,
    });
    expect(summaryOf(feed)).toMatchObject({ streaming: 20, waiting: 246, selected: 273 });
    expect(idsIn(feed, 'waiting')[0]).toBe('unit-04/part-c');
  });

  it('leaves a source out when it is excluded, and the next waiting source takes its slot; a source that is named and excluded is out', async () => {
    const feed = open(MANY);
    await catalogOf(feed).select(
      selection({ exclude: ['unit-01/part-a', 'unit-01/part-b'], include: ['unit-01/part-b'] }),
    );
    expect(sourceOf(feed, 'unit-01/part-a')).toBeUndefined();
    expect(sourceOf(feed, 'unit-01/part-b')).toBeUndefined();
    expect(summaryOf(feed)).toMatchObject({ streaming: 20, selected: 270 });
    expect(idsIn(feed, 'streaming')).toEqual([
      ...STREAMING_AT_OPEN.slice(2),
      'unit-04/part-d',
      'unit-04/part-e',
    ]);
    const out = await catalogOf(feed).list({ text: 'unit-01/part-a' }, undefined);
    expect(out.sources[0]).toMatchObject({ state: 'available', selected: false });
  });

  it('takes only the sources it names when it has no rule: a selection with no rule is fixed', async () => {
    const feed = open(MANY);
    await catalogOf(feed).select({
      rules: [],
      include: ['unit-10/part-a', 'unit-11/part-i', 'unit-12/part-j'],
      exclude: [],
    });
    expect(summaryOf(feed)).toMatchObject({ selected: 3, streaming: 3, waiting: 0, failed: 0 });
    expect(listing(feed).every((source) => source.pinned === true)).toBe(true);
  });

  it('makes no new revision for a selection and a limit that are what they were, and one for each that is not', async () => {
    const feed = open(MANY);
    expect(await catalogOf(feed).select(DEFAULT)).toEqual({ revision: 1, limit: 20 });
    expect(
      await catalogOf(feed).select(
        { rules: [{ defaultsOnly: true }], include: [], exclude: [] },
        20,
      ),
    ).toEqual({ revision: 1, limit: 20 });
    expect(await catalogOf(feed).select(DEFAULT, 21)).toEqual({ revision: 2, limit: 21 });
    expect(await catalogOf(feed).select(selection({ include: ['unit-30/part-a'] }), 21)).toEqual({
      revision: 3,
      limit: 21,
    });
  });

  it('refuses a selection that names more than 5,000 sources one by one, and changes nothing', async () => {
    const feed = open(MANY);
    const status = feed.getSnapshot();
    const names = Array.from({ length: 2_501 }, (_, index) => `unit-${String(index)}/part-a`);
    await expect(
      catalogOf(feed).select(selection({ include: names, exclude: names })),
    ).rejects.toThrow(/5,000/);
    expect(feed.getSnapshot()).toBe(status);
  });
});

describe('what a check does to a set of sources', () => {
  it('makes the next selection, and every one after it, reject with the words it is given, until it is told to let them through: nothing changes while it does', async () => {
    const feed = open(MANY);
    const status = feed.getSnapshot();
    hooks().refuseSelect('The sources are read only');
    await expect(
      catalogOf(feed).select(selection({ exclude: ['unit-01/part-a'] })),
    ).rejects.toThrow('The sources are read only');
    await expect(catalogOf(feed).select(DEFAULT, 50)).rejects.toThrow('The sources are read only');
    expect(feed.getSnapshot()).toBe(status);
    hooks().refuseSelect(undefined);
    expect(await catalogOf(feed).select(selection({ exclude: ['unit-01/part-a'] }))).toEqual({
      revision: 2,
      limit: 20,
    });
  });

  it('fails a source with a class and words of its own: its slot goes to the next that waits, the counts follow, no revision is made, and a line says so', async () => {
    const feed = open(MANY);
    linesOf(feed);
    hooks().failSource('unit-01/part-a');
    expect(sourceOf(feed, 'unit-01/part-a')).toMatchObject({
      state: 'failed',
      code: 'FORBIDDEN',
      message: FORBIDDEN,
    });
    expect(summaryOf(feed)).toMatchObject({
      streaming: 20,
      waiting: 244,
      failed: 4,
      failureClass: 'FORBIDDEN',
      revision: 1,
    });
    expect(idsIn(feed, 'streaming')).toContain('unit-04/part-d');
    hooks().failSource('unit-01/part-b', { code: 'NOT_FOUND', message: 'It is gone' });
    expect(sourceOf(feed, 'unit-01/part-b')).toMatchObject({
      state: 'failed',
      code: 'NOT_FOUND',
      message: 'It is gone',
    });
    expect(summaryOf(feed)).toMatchObject({ failed: 5, failureClass: 'NOT_FOUND' });
    const said = linesOf(feed).filter(
      (line) => line.origin === 'system' && line.source === 'unit-01/part-b',
    );
    expect(said).toHaveLength(1);
    expect(said[0]).toMatchObject({ level: 'error', text: expect.stringContaining('It is gone') });
  });

  it('removes a source: it is listed as removed, the catalog says 339 and a new revision, its slot goes to the next that waits, and a line says so', async () => {
    const feed = open(MANY);
    linesOf(feed);
    hooks().removeSource('unit-01/part-a');
    expect(sourceOf(feed, 'unit-01/part-a')).toMatchObject({ state: 'removed', selected: false });
    expect(summaryOf(feed)).toMatchObject({
      total: 339,
      selected: 271,
      streaming: 20,
      waiting: 244,
      revision: 2,
    });
    expect(idsIn(feed, 'streaming')).toContain('unit-04/part-d');
    const said = linesOf(feed).filter(
      (line) => line.origin === 'system' && line.source === 'unit-01/part-a',
    );
    expect(said).toHaveLength(1);
    expect(said[0]?.text).toContain('removed');
    // It does nothing for a source the catalog does not have, or one that is gone.
    hooks().removeSource('unit-99/part-z');
    hooks().removeSource('unit-01/part-a');
    expect(summaryOf(feed).revision).toBe(2);
  });

  it('stalls every source that is selected, now and later: nothing streams, nothing waits, and the status says why while the session stays open', async () => {
    const feed = open(MANY);
    hooks().stall();
    expect(summaryOf(feed)).toMatchObject({
      streaming: 0,
      waiting: 0,
      pending: 0,
      failed: 272,
      failureClass: 'FORBIDDEN',
    });
    expect(feed.getSnapshot().stalled).toEqual({
      failureClass: 'FORBIDDEN',
      failed: 272,
      message: FORBIDDEN,
    });
    expect(feed.getSnapshot().state).toBe('streaming');
    await catalogOf(feed).select({ rules: [], include: ['unit-10/part-a'], exclude: [] });
    expect(feed.getSnapshot().stalled).toEqual({
      failureClass: 'FORBIDDEN',
      failed: 1,
      message: FORBIDDEN,
    });
    hooks().stall(false);
    expect(feed.getSnapshot().stalled).toBeUndefined();
    expect(summaryOf(feed)).toMatchObject({ streaming: 1, failed: 0 });
  });

  it('answers the next page of the catalog late, once, and drops it when its signal aborts', async () => {
    const feed = open(MANY);
    hooks().slowNext(500);
    let answered = false;
    const slow = catalogOf(feed)
      .list({}, undefined)
      .then((page) => {
        answered = true;
        return page;
      });
    const quick = await catalogOf(feed).list({ text: 'unit-07' }, undefined);
    expect(quick.matching).toBe(10);
    await vi.advanceTimersByTimeAsync(499);
    expect(answered).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    expect((await slow).matching).toBe(340);

    hooks().slowNext(500);
    const timers = vi.getTimerCount();
    const controller = new AbortController();
    const cut = catalogOf(feed).list({}, undefined, controller.signal);
    const rejected = expect(cut).rejects.toMatchObject({ name: 'AbortError' });
    controller.abort();
    await rejected;
    expect(vi.getTimerCount()).toBe(timers);
    expect(hooks().catalogCalls.at(-1)).toMatchObject({ call: 'list', aborted: true });
  });

  it('answers a late page whatever its signal says, when told the feed does not look at its signal: an answer comes for a request nobody wants, which a picker must drop', async () => {
    const feed = open(MANY);
    hooks().slowNext(500, true);
    const controller = new AbortController();
    const late = catalogOf(feed).list({}, undefined, controller.signal);
    controller.abort();
    await vi.advanceTimersByTimeAsync(499);
    expect(hooks().catalogCalls.at(-1)).toMatchObject({
      call: 'list',
      answered: false,
      aborted: true,
    });
    await vi.advanceTimersByTimeAsync(1);
    expect((await late).matching).toBe(340);
    expect(hooks().catalogCalls.at(-1)).toMatchObject({
      call: 'list',
      answered: true,
      aborted: true,
    });
    // It is for the next page only: the one after answers at once, and a signal that aborted before the call is refused.
    const next = new AbortController();
    next.abort();
    await expect(catalogOf(feed).list({}, undefined, next.signal)).rejects.toMatchObject({
      name: 'AbortError',
    });
  });

  it('keeps the calls it was asked, in order, as plain data: a page, the values of a dimension and a selection, and whether a call was cut short', async () => {
    const feed = open(MANY);
    const first = await catalogOf(feed).list({ text: 'unit-07', limit: 4 }, undefined);
    expect(first.next).toBeTypeOf('string');
    await catalogOf(feed).list({ text: 'unit-07', limit: 4 }, first.next);
    await catalogOf(feed).facetValues('unit', 'unit-3', undefined);
    await catalogOf(feed).select(selection({ include: ['unit-30/part-a'] }), 25);
    const calls = hooks().catalogCalls;
    expect(calls.map((call) => call.call)).toEqual(['list', 'list', 'facetValues', 'select']);
    expect(calls[0]).toEqual({
      call: 'list',
      asked: { query: { text: 'unit-07', limit: 4 }, cursor: undefined },
      answered: true,
      aborted: false,
    });
    expect(calls[1]?.asked).toEqual({ query: { text: 'unit-07', limit: 4 }, cursor: first.next });
    expect(calls[2]?.asked).toEqual({ key: 'unit', text: 'unit-3', cursor: undefined });
    expect(calls[3]?.asked).toEqual({
      selection: selection({ include: ['unit-30/part-a'] }),
      limit: 25,
    });
    expect(JSON.parse(JSON.stringify(calls))).toHaveLength(4);
    // A signal that aborts after the answer cuts nothing short: what a picker does to the request of a query it has left.
    const controller = new AbortController();
    await catalogOf(feed).list({}, undefined, controller.signal);
    controller.abort();
    expect(hooks().catalogCalls.at(-1)).toMatchObject({
      call: 'list',
      answered: true,
      aborted: false,
    });
  });

  it('says the counts of the set that was opened last, and nothing when none is open', () => {
    const feed = open(MANY);
    open(FEW);
    expect(hooks().summary()).toMatchObject({ total: 6, limit: 2 });
    void kept.pop()?.close();
    expect(hooks().summary()).toEqual(summaryOf(feed));
    void kept.pop()?.close();
    expect(hooks().summary()).toBeUndefined();
  });
});

describe('the lines of a set of sources', () => {
  it('opens with every source that holds a slot replaying, and its replay: six lines flagged as a replay and older than any that follows, and live once the replay is over', async () => {
    const feed = open(MANY);
    expect(
      listing(feed)
        .filter((source) => source.state === 'streaming')
        .every((source) => source.replay === 'replaying'),
    ).toBe(true);
    const lines = linesOf(feed);
    const replayed = lines.filter((line) => line.replay === true);
    expect(new Set(replayed.map((line) => line.source))).toEqual(
      new Set([...STREAMING_AT_OPEN, 'unit-01/part-e', 'unit-02/part-f']),
    );
    for (const id of STREAMING_AT_OPEN) {
      expect(replayed.filter((line) => line.source === id)).toHaveLength(6);
    }

    expect(replayed.every((line) => at(line) < Date.now())).toBe(true);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(
      listing(feed)
        .filter((source) => source.state === 'streaming')
        .every((source) => source.replay === 'live'),
    ).toBe(true);
    const live = linesOf(feed);
    expect(live.length).toBeGreaterThan(10);
    expect(live.every((line) => line.replay !== true)).toBe(true);
  });

  it('writes lines with timestamps from several sources and from none that waits: neutral text, levels, and a time that is a time', async () => {
    const feed = open(MANY);
    linesOf(feed);
    await vi.advanceTimersByTimeAsync(3_000);
    const lines = linesOf(feed);
    const sources = new Set(lines.map((line) => line.source));
    expect(sources.size).toBeGreaterThan(10);
    for (const source of sources) {
      expect(STREAMING_AT_OPEN).toContain(source);
    }

    expect(lines.every((line) => Number.isFinite(at(line)) && line.text !== '')).toBe(true);
    expect(new Set(lines.map((line) => line.seq)).size).toBe(lines.length);
    expect(lines.some((line) => line.level === 'info')).toBe(true);
  });

  it('does not make its lines arrive in the order of their times: two sources are out of order, and the lines of one source never are', async () => {
    const feed = open(MANY);
    linesOf(feed);
    await vi.advanceTimersByTimeAsync(3_000);
    const lines = linesOf(feed);
    let across = 0;
    for (let index = 1; index < lines.length; index += 1) {
      const before = lines[index - 1];
      const line = lines[index];
      if (
        before !== undefined &&
        line !== undefined &&
        before.source !== line.source &&
        at(line) < at(before)
      ) {
        across += 1;
      }
    }

    expect(across).toBeGreaterThan(0);
    for (const id of STREAMING_AT_OPEN) {
      const own = lines.filter((line) => line.source === id).map(at);
      expect(own).toEqual([...own].sort((a, b) => a - b));
    }
  });

  it('gives a source that joins later its replay, flagged and older than the lines of the sources that were there, and then its lines as they are made', async () => {
    const feed = open(MANY);
    await vi.advanceTimersByTimeAsync(1_000);
    linesOf(feed);
    await catalogOf(feed).select(selection({ include: ['unit-30/part-a'] }));
    expect(sourceOf(feed, 'unit-04/part-c')).toMatchObject({
      state: 'waiting',
      waitingReason: 'limit',
    });
    await vi.advanceTimersByTimeAsync(3_000);
    const lines = linesOf(feed).filter((line) => line.source === 'unit-30/part-a');
    expect(lines.slice(0, 6).every((line) => line.replay === true)).toBe(true);
    expect(lines.slice(6).length).toBeGreaterThan(0);
    expect(lines.slice(6).every((line) => line.replay !== true)).toBe(true);
    expect(Math.max(...lines.slice(0, 6).map(at))).toBeLessThan(
      Math.min(...lines.slice(6).map(at)),
    );
  });

  it('writes nothing for a source that was turned off, and a line that says it resumed when it is turned on again', async () => {
    const feed = open(MANY);
    await vi.advanceTimersByTimeAsync(500);
    linesOf(feed);
    await catalogOf(feed).select(selection({ exclude: ['unit-01/part-a'] }));
    linesOf(feed);
    await vi.advanceTimersByTimeAsync(3_000);
    expect(linesOf(feed).some((line) => line.source === 'unit-01/part-a')).toBe(false);
    await catalogOf(feed).select(DEFAULT);
    await vi.advanceTimersByTimeAsync(500);
    const back = linesOf(feed).filter((line) => line.source === 'unit-01/part-a');
    expect(back.filter((line) => line.origin === 'system')).toHaveLength(1);
    expect(back.find((line) => line.origin === 'system')?.text).toContain('resumed');
  });

  it('writes the lines a check gives it as it gives them: in that order, each stamped at its own offset from now, and flagged as it says', () => {
    const feed = open(MANY);
    linesOf(feed);
    const now = Date.now();
    hooks().write([
      { source: 'unit-01/part-a', at: -20, text: 'first' },
      { source: 'unit-01/part-b', at: -50, text: 'second', level: 'warn' },
      { source: 'unit-30/part-a', at: -900, text: 'third', replay: true },
    ]);
    const lines = linesOf(feed).filter((line) => ['first', 'second', 'third'].includes(line.text));
    expect(lines.map((line) => line.text)).toEqual(['first', 'second', 'third']);
    expect(lines.map(at)).toEqual([now - 20, now - 50, now - 900]);
    expect(lines.map((line) => line.level)).toEqual([undefined, 'warn', undefined]);
    expect(lines.map((line) => line.replay === true)).toEqual([false, false, true]);
    expect(new Set(lines.map((line) => line.seq)).size).toBe(3);
  });

  it('goes quiet when the sources are told to, and ends with the words of its end when it is closed: no clock is left, and a selection is refused', async () => {
    const feed = open(MANY);
    await vi.advanceTimersByTimeAsync(500);
    linesOf(feed);
    hooks().stopSources();
    await vi.advanceTimersByTimeAsync(2_000);
    expect(linesOf(feed)).toEqual([]);
    expect(feed.getSnapshot().state).toBe('streaming');
    await feed.close();
    expect(feed.getSnapshot()).toMatchObject({
      state: 'ended',
      endMessage: 'The session was closed',
    });
    expect(vi.getTimerCount()).toBe(0);
    await expect(catalogOf(feed).select(DEFAULT)).rejects.toThrow('The log session has ended.');
  });
});

describe("the fixture's set of six sources, which the strip can draw as chips", () => {
  it('has a catalog of six that is listed whole, with a limit of 2 and a source in each state but removed and not selected', () => {
    const feed = open(FEW);
    expect(summaryOf(feed)).toEqual({
      total: 6,
      selected: 6,
      streaming: 2,
      waiting: 1,
      pending: 1,
      failed: 1,
      failureClass: 'FORBIDDEN',
      limit: 2,
      ceiling: 10,
      revision: 1,
      catalogStopped: false,
    });
    expect(listing(feed).map((source) => [source.id, source.state])).toEqual([
      ['u1/a', 'streaming'],
      ['u1/b', 'failed'],
      ['u1/c', 'ended'],
      ['u2/a', 'streaming'],
      ['u2/b', 'pending'],
      ['u2/c', 'waiting'],
    ]);
    expect(feed.getSnapshot().dimensions).toEqual([
      { key: 'unit', label: 'Unit' },
      { key: 'part', label: 'Part' },
    ]);
    expect(feed.getSnapshot().options).toBeUndefined();
  });

  it('lists a source it does not stream too, as one that is only in the catalog, once it is excluded: the listing is the whole catalog while the catalog holds 50 sources or fewer', async () => {
    const feed = open(FEW);
    await catalogOf(feed).select(selection({ exclude: ['u2/a'] }));
    expect(listing(feed)).toHaveLength(6);
    expect(sourceOf(feed, 'u2/a')).toMatchObject({ state: 'available', selected: false });
    expect(idsIn(feed, 'streaming')).toEqual(['u1/a', 'u2/c']);
    expect(summaryOf(feed)).toMatchObject({ total: 6, selected: 5, streaming: 2, waiting: 0 });
  });

  it('answers the same calls as the large one, and a removed source stays in the listing as removed while the view may hold its lines', async () => {
    const feed = open(FEW);
    expect((await catalogOf(feed).list({}, undefined)).sources.map((row) => row.id)).toEqual([
      'u1/a',
      'u1/b',
      'u1/c',
      'u2/a',
      'u2/b',
      'u2/c',
    ]);
    hooks().removeSource('u1/a');
    expect(sourceOf(feed, 'u1/a')).toMatchObject({ state: 'removed' });
    expect(summaryOf(feed)).toMatchObject({ total: 5, streaming: 2, waiting: 0 });
    expect(listing(feed)).toHaveLength(6);
  });
});

const NO_PREVIOUS = 'No previous instance';
const linesTagged = (feed: LogFeedV1, tag: string): readonly LogFeedLine[] =>
  linesOf(feed).filter((line) => line.origin !== 'system' && line.text.startsWith(tag));

describe("the fixture's set that can be read again", () => {
  it('declares since and previous in generic words, lists three sources that all stream, and none that is outside the default rule', () => {
    const feed = open(READS);
    const snapshot = feed.getSnapshot();
    expect(snapshot.options).toEqual({
      since: { label: 'Since' },
      previous: { label: 'Previous run' },
    });
    expect(snapshot.dimensions).toEqual([
      { key: 'unit', label: 'Unit' },
      { key: 'part', label: 'Part' },
    ]);
    expect(summaryOf(feed)).toMatchObject({
      total: 3,
      selected: 3,
      streaming: 3,
      waiting: 0,
      failed: 0,
      pending: 0,
      limit: 3,
      ceiling: 10,
    });
    expect(listing(feed).map((source) => [source.id, source.state])).toEqual([
      ['u1/a', 'streaming'],
      ['u1/b', 'streaming'],
      ['u1/c', 'streaming'],
    ]);
  });

  it('tags the lines of a read with its number, so that a check tells the lines of two reads apart, and numbers a read for each open', async () => {
    const first = open(READS);
    await vi.advanceTimersByTimeAsync(1_000);
    const one = linesOf(first);
    expect(one.length).toBeGreaterThan(18);
    expect(one.every((line) => line.text.startsWith('[read 1] '))).toBe(true);
    const second = open(READS, { since: new Date(Date.now() - 300_000) });
    await vi.advanceTimersByTimeAsync(1_000);
    const two = linesOf(second);
    expect(two.length).toBeGreaterThan(18);
    expect(two.every((line) => line.text.startsWith('[read 2] '))).toBe(true);
    expect(linesTagged(second, '[read 1]')).toEqual([]);
  });

  it('gives the replay of a read lines of several levels, so that the level filter has something to keep and something to hide', () => {
    const feed = open(READS);
    const levels = new Set(linesOf(feed).map((line) => line.level));
    expect([...levels].sort()).toEqual(['debug', 'error', 'info', 'warn']);
  });

  it('writes the options of every open as it received them, in order: none, a time, the previous reading and the selection', () => {
    const since = new Date(Date.now() - 900_000);
    const named = selection({ exclude: ['u1/a'] });
    open(READS);
    open(READS, { since, previous: true, selection: named, limit: 2 });
    const { opens } = hooks();
    expect(opens).toHaveLength(2);
    expect(opens[0]).toEqual({});
    expect(opens[1]).toEqual({ since, previous: true, selection: named, limit: 2 });
    // The sets that cannot be read again are not in it.
    open(MANY);
    open(FEW);
    expect(hooks().opens).toHaveLength(2);
  });

  it('opens with the previous reading on: one source has no previous instance and ends with the words of it, writing nothing, and the others stream', () => {
    const feed = open(READS, { previous: true });
    expect(summaryOf(feed)).toMatchObject({ selected: 3, streaming: 2, failed: 0 });
    expect(sourceOf(feed, 'u1/c')).toMatchObject({ state: 'ended', message: NO_PREVIOUS });
    expect(idsIn(feed, 'streaming')).toEqual(['u1/a', 'u1/b']);
    expect(linesOf(feed).filter((line) => line.source === 'u1/c')).toEqual([]);
    expect(feed.getSnapshot().state).toBe('streaming');
  });

  it('leaves the previous reading off by default and when the open says so: every source streams', () => {
    expect(idsIn(open(READS, { previous: false }), 'ended')).toEqual([]);
    expect(idsIn(open(READS), 'ended')).toEqual([]);
  });

  it('ends every source with the words of it when `noPrevious()` was called, for the opens with the previous reading on and for no other', async () => {
    open(READS);
    hooks().noPrevious();
    expect(idsIn(open(READS), 'streaming')).toHaveLength(3);
    const previous = open(READS, { previous: true });
    expect(idsIn(previous, 'ended')).toEqual(['u1/a', 'u1/b', 'u1/c']);
    expect(listing(previous).every((source) => source.message === NO_PREVIOUS)).toBe(true);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(linesOf(previous)).toEqual([]);
    hooks().noPrevious(false);
    expect(idsIn(open(READS, { previous: true }), 'ended')).toEqual(['u1/c']);
  });

  it('makes the next open throw the reason it is given, once: the options of that open are in the list, the read is numbered, and the open after it is fine', () => {
    open(READS);
    hooks().failNextOpen('The previous reading is not available');
    expect(() => open(READS, { previous: true })).toThrow('The previous reading is not available');
    expect(hooks().opens).toEqual([{}, { previous: true }]);
    const again = open(READS);
    expect(hooks().opens).toHaveLength(3);
    expect(linesOf(again).every((line) => line.text.startsWith('[read 3] '))).toBe(true);
    // Once: the open after the refused one is not refused too.
    expect(() => open(READS)).not.toThrow();
  });

  it("answers the catalog like the other sets: a source off the selection is not streamed, and the tag of its lines is the same read's", async () => {
    const feed = open(READS);
    await catalogOf(feed).select(selection({ exclude: ['u1/a'] }));
    expect(idsIn(feed, 'streaming')).toEqual(['u1/b', 'u1/c']);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(
      linesOf(feed).filter((line) => line.source === 'u1/a' && line.text.startsWith('[read 1]'))
        .length,
    ).toBeGreaterThan(0);
  });
});
