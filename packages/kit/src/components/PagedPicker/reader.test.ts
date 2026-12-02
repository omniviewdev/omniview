// The reader of a paged catalog: the one place a picker decides which answer it still wants. A request that was superseded is dropped, whenever it answers (sequence numbers), and its
// signal is aborted so the caller can stop the work. These tests are the rules of the list, with no React in them: the loader is a function that holds each request until the test answers it.
import { describe, expect, it } from 'vitest';
import { PagedReader, type ReaderPage } from './reader';

type Item = { readonly id: string; readonly text: string };
type Query = { readonly text: string };
type Meta = { readonly matching: number };

const item = (id: string, text = id): Item => ({ id, text });
const page = (items: readonly Item[], next?: string, meta?: Meta): ReaderPage<Item, Meta> => ({ items, next, meta });

type Call = {
  readonly query: Query;
  readonly cursor: string | undefined;
  readonly signal: AbortSignal;
  readonly answer: (answer: ReaderPage<Item, Meta>) => Promise<void>;
  readonly fail: (error: unknown) => Promise<void>;
};

/** A loader that holds every request until the test answers it, and a reader over it. */
function setup(cap = 100) {
  const calls: Call[] = [];
  const reader = new PagedReader<Item, Query, Meta>({
    load: async (query, cursor, signal) =>
      new Promise((resolve, reject) => {
        calls.push({
          query,
          cursor,
          signal,
          answer: async (answer) => {
            resolve(answer);
            await settle();
          },
          fail: async (error) => {
            // A loader may reject with any value, and the reader tells it by its text.
            // eslint-disable-next-line @typescript-eslint/prefer-promise-reject-errors
            reject(error);
            await settle();
          },
        });
      }),
    id: (entry) => entry.id,
    same: (a, b) => a.id === b.id && a.text === b.text,
    cap,
  });
  return { calls, reader, ids: () => reader.getSnapshot().items.map((entry) => entry.id) };
}

/** What a promise callback needs to have run: the reader's own `then` and the one after it. */
const settle = async () => {
  for (let turn = 0; turn < 4; turn += 1) {
    await Promise.resolve();
  }
};

describe('PagedReader: the first page', () => {
  it('is loading until the first page of the query comes, and then holds its rows and what it says of the catalog', async () => {
    const { calls, reader, ids } = setup();
    expect(reader.getSnapshot().phase).toBe('loading');
    reader.query({ text: 'a' });
    expect(calls).toHaveLength(1);
    expect(calls[0]?.query).toEqual({ text: 'a' });
    expect(calls[0]?.cursor).toBeUndefined();
    expect(reader.getSnapshot().phase).toBe('loading');
    await calls[0]?.answer(page([item('a1'), item('a2')], 'c1', { matching: 7 }));
    const snapshot = reader.getSnapshot();
    expect(snapshot.phase).toBe('ready');
    expect(ids()).toEqual(['a1', 'a2']);
    expect(snapshot.hasMore).toBe(true);
    expect(snapshot.meta).toEqual({ matching: 7 });
    expect(snapshot.settled).toBe(1);
  });

  it('drops the answer of a query that was superseded, whenever it comes, and aborts its request', async () => {
    const { calls, reader, ids } = setup();
    reader.query({ text: 'a' });
    reader.query({ text: 'ab' });
    expect(calls.map((call) => call.query.text)).toEqual(['a', 'ab']);
    expect(calls[0]?.signal.aborted).toBe(true);
    expect(calls[1]?.signal.aborted).toBe(false);
    // The newer one answers first; the older one answers after it and is not heard.
    await calls[1]?.answer(page([item('ab1')], undefined, { matching: 1 }));
    await calls[0]?.answer(page([item('a1'), item('a2'), item('a3')], undefined, { matching: 3 }));
    expect(ids()).toEqual(['ab1']);
    expect(reader.getSnapshot().meta).toEqual({ matching: 1 });
    expect(reader.getSnapshot().settled).toBe(1);
  });

  it('drops the answer of a superseded query that comes before the newer one too: the rows of the old query are never shown for the new one', async () => {
    const { calls, reader, ids } = setup();
    reader.query({ text: 'a' });
    reader.query({ text: 'ab' });
    await calls[0]?.answer(page([item('a1')]));
    expect(reader.getSnapshot().phase).toBe('loading');
    expect(ids()).toEqual([]);
    await calls[1]?.answer(page([item('ab1')]));
    expect(ids()).toEqual(['ab1']);
  });

  it('forgets the rows and the counts of the old query when a new one starts, so nothing of it is read for the new one', async () => {
    const { calls, reader, ids } = setup();
    reader.query({ text: 'a' });
    await calls[0]?.answer(page([item('a1')], undefined, { matching: 1 }));
    reader.query({ text: 'b' });
    expect(reader.getSnapshot().phase).toBe('loading');
    expect(reader.getSnapshot().meta).toBeUndefined();
    expect(ids()).toEqual([]);
  });

  it('counts the queries that settled, one each', async () => {
    const { calls, reader } = setup();
    reader.query({ text: 'a' });
    await calls[0]?.answer(page([item('a1')], 'c1'));
    reader.more();
    await calls[1]?.answer(page([item('a2')]));
    // A page after the first is no new query.
    expect(reader.getSnapshot().settled).toBe(1);
    reader.query({ text: 'b' });
    await calls[2]?.answer(page([]));
    expect(reader.getSnapshot().settled).toBe(2);
  });
});

describe('PagedReader: failures', () => {
  it('says why the first page failed, and asks again for the same query on retry', async () => {
    const { calls, reader, ids } = setup();
    reader.query({ text: 'a' });
    await calls[0]?.fail(new Error('Forbidden'));
    expect(reader.getSnapshot().phase).toBe('failed');
    expect(reader.getSnapshot().failure).toBe('Forbidden');
    reader.retry();
    expect(calls).toHaveLength(2);
    expect(calls[1]?.query).toEqual({ text: 'a' });
    expect(calls[1]?.cursor).toBeUndefined();
    expect(reader.getSnapshot().phase).toBe('loading');
    expect(reader.getSnapshot().failure).toBeUndefined();
    await calls[1]?.answer(page([item('a1')]));
    expect(ids()).toEqual(['a1']);
    expect(reader.getSnapshot().phase).toBe('ready');
  });

  it('says a failure that is not an error by its text, and does not call an aborted request a failure', async () => {
    const { calls, reader } = setup();
    reader.query({ text: 'a' });
    await calls[0]?.fail('unreachable');
    expect(reader.getSnapshot().failure).toBe('unreachable');
    reader.query({ text: 'b' });
    reader.query({ text: 'c' });
    // The request of "b" was aborted by "c": the loader rejects, as a fetch does, and nobody hears of it.
    await calls[1]?.fail(new DOMException('Aborted', 'AbortError'));
    expect(reader.getSnapshot().failure).toBeUndefined();
    expect(reader.getSnapshot().phase).toBe('loading');
  });

  it('keeps the rows when a later page fails, says so, and asks for the same cursor on retry', async () => {
    const { calls, reader, ids } = setup();
    reader.query({ text: 'a' });
    await calls[0]?.answer(page([item('a1')], 'c1'));
    reader.more();
    await calls[1]?.fail(new Error('Timed out'));
    expect(ids()).toEqual(['a1']);
    expect(reader.getSnapshot().phase).toBe('ready');
    expect(reader.getSnapshot().failure).toBe('Timed out');
    expect(reader.getSnapshot().loadingMore).toBe(false);
    reader.retry();
    expect(calls[2]?.cursor).toBe('c1');
    await calls[2]?.answer(page([item('a2')]));
    expect(ids()).toEqual(['a1', 'a2']);
    expect(reader.getSnapshot().failure).toBeUndefined();
  });
});

describe('PagedReader: more pages', () => {
  it('asks for the next page with the cursor the last one gave, and appends it', async () => {
    const { calls, reader, ids } = setup();
    reader.query({ text: '' });
    await calls[0]?.answer(page([item('a1'), item('a2')], 'c1'));
    reader.more();
    expect(calls[1]?.cursor).toBe('c1');
    expect(calls[1]?.query).toEqual({ text: '' });
    expect(reader.getSnapshot().loadingMore).toBe(true);
    await calls[1]?.answer(page([item('a3')], 'c2'));
    expect(ids()).toEqual(['a1', 'a2', 'a3']);
    expect(reader.getSnapshot().loadingMore).toBe(false);
    expect(reader.getSnapshot().hasMore).toBe(true);
    reader.more();
    await calls[2]?.answer(page([item('a4')]));
    expect(reader.getSnapshot().hasMore).toBe(false);
  });

  it('asks for one page at a time, and not before the first one came or when there is none left', async () => {
    const { calls, reader } = setup();
    reader.more();
    expect(calls).toHaveLength(0);
    reader.query({ text: '' });
    reader.more();
    expect(calls).toHaveLength(1);
    await calls[0]?.answer(page([item('a1')], 'c1'));
    reader.more();
    reader.more();
    expect(calls).toHaveLength(2);
    await calls[1]?.answer(page([item('a2')]));
    reader.more();
    expect(calls).toHaveLength(2);
  });

  it('drops the answer of a page whose query was superseded', async () => {
    const { calls, reader, ids } = setup();
    reader.query({ text: 'a' });
    await calls[0]?.answer(page([item('a1')], 'c1'));
    reader.more();
    reader.query({ text: 'b' });
    expect(calls[1]?.signal.aborted).toBe(true);
    await calls[1]?.answer(page([item('a2')]));
    await calls[2]?.answer(page([item('b1')]));
    expect(ids()).toEqual(['b1']);
  });

  it('drops a row that comes twice, by its id, and keeps the first', async () => {
    const { calls, reader } = setup();
    reader.query({ text: '' });
    await calls[0]?.answer(page([item('a1', 'first'), item('a2')], 'c1'));
    reader.more();
    await calls[1]?.answer(page([item('a2', 'second'), item('a3')]));
    expect(reader.getSnapshot().items).toEqual([item('a1', 'first'), item('a2'), item('a3')]);
  });

  it('takes what a later page says of the catalog when it says it, and keeps what the first said when it does not', async () => {
    const { calls, reader } = setup();
    reader.query({ text: '' });
    await calls[0]?.answer(page([item('a1')], 'c1', { matching: 5 }));
    reader.more();
    await calls[1]?.answer(page([item('a2')], 'c2'));
    expect(reader.getSnapshot().meta).toEqual({ matching: 5 });
    reader.more();
    await calls[2]?.answer(page([item('a3')], undefined, { matching: 6 }));
    expect(reader.getSnapshot().meta).toEqual({ matching: 6 });
  });
});

describe('PagedReader: the cap', () => {
  it('holds at most the cap, cuts the page that goes over it, and says the catalog has more', async () => {
    const { calls, reader, ids } = setup(5);
    reader.query({ text: '' });
    await calls[0]?.answer(page([item('a1'), item('a2'), item('a3')], 'c1'));
    expect(reader.getSnapshot().capped).toBe(false);
    reader.more();
    await calls[1]?.answer(page([item('a4'), item('a5'), item('a6')], 'c2'));
    expect(ids()).toEqual(['a1', 'a2', 'a3', 'a4', 'a5']);
    expect(reader.getSnapshot().capped).toBe(true);
    expect(reader.getSnapshot().hasMore).toBe(false);
  });

  it('never asks for a page once it is at the cap', async () => {
    const { calls, reader } = setup(2);
    reader.query({ text: '' });
    await calls[0]?.answer(page([item('a1'), item('a2')], 'c1'));
    reader.more();
    expect(calls).toHaveLength(1);
  });

  it('is not capped when the rows are all there are, even at the cap', async () => {
    const { calls, reader } = setup(2);
    reader.query({ text: '' });
    await calls[0]?.answer(page([item('a1'), item('a2')]));
    expect(reader.getSnapshot().capped).toBe(false);
    expect(reader.getSnapshot().hasMore).toBe(false);
  });
});

describe('PagedReader: refresh', () => {
  /** Three pages of three rows: a, b and c. Page b began with the cursor "c1" and page c with "c2". */
  async function loaded() {
    const context = setup();
    const { calls, reader } = context;
    reader.query({ text: '' });
    await calls[0]?.answer(page([item('a1'), item('a2'), item('a3')], 'c1', { matching: 9 }));
    reader.more();
    await calls[1]?.answer(page([item('b1'), item('b2'), item('b3')], 'c2'));
    reader.more();
    await calls[2]?.answer(page([item('c1'), item('c2'), item('c3')], 'c3'));
    return context;
  }

  it('reads again from the page that holds the first row in view, keeps the pages before it, and drops the pages after it', async () => {
    const { calls, reader, ids } = await loaded();
    reader.refresh(4);
    expect(calls).toHaveLength(4);
    expect(calls[3]?.cursor).toBe('c1');
    // The rows are as they were while the answer is on its way.
    expect(ids()).toEqual(['a1', 'a2', 'a3', 'b1', 'b2', 'b3', 'c1', 'c2', 'c3']);
    expect(reader.getSnapshot().phase).toBe('ready');
    await calls[3]?.answer(page([item('b0'), item('b1'), item('b2', 'changed'), item('b3')], 'c9'));
    expect(ids()).toEqual(['a1', 'a2', 'a3', 'b0', 'b1', 'b2', 'b3']);
    expect(reader.getSnapshot().hasMore).toBe(true);
    reader.more();
    expect(calls[4]?.cursor).toBe('c9');
  });

  it('starts from the first page when that is where the first row in view is, and takes its counts', async () => {
    const { calls, reader } = await loaded();
    reader.refresh(0);
    expect(calls[3]?.cursor).toBeUndefined();
    await calls[3]?.answer(page([item('a1')], 'c1', { matching: 10 }));
    expect(reader.getSnapshot().meta).toEqual({ matching: 10 });
    expect(reader.getSnapshot().items.map((entry) => entry.id)).toEqual(['a1']);
  });

  it('keeps the row that did not change as the very object it was, and replaces the one that did', async () => {
    const { calls, reader } = await loaded();
    const before = reader.getSnapshot().items;
    reader.refresh(3);
    await calls[3]?.answer(page([item('b1'), item('b2', 'changed'), item('b3')]));
    const after = reader.getSnapshot().items;
    expect(after[0]).toBe(before[0]);
    expect(after[3]).toBe(before[3]);
    expect(after[4]).not.toBe(before[4]);
    expect(after[4]?.text).toBe('changed');
    expect(after[5]).toBe(before[5]);
  });

  it('does not show the row of the pages it kept twice when the fresh page carries it again', async () => {
    const { calls, reader, ids } = await loaded();
    reader.refresh(3);
    await calls[3]?.answer(page([item('a3'), item('b1')]));
    expect(ids()).toEqual(['a1', 'a2', 'a3', 'b1']);
  });

  it('drops the answer of a page that was in flight when it began, and the answer of an older refresh', async () => {
    const { calls, reader, ids } = await loaded();
    reader.more();
    expect(calls[3]?.cursor).toBe('c3');
    reader.refresh(0);
    expect(calls[3]?.signal.aborted).toBe(true);
    await calls[3]?.answer(page([item('d1')]));
    expect(ids()).toHaveLength(9);
    reader.refresh(4);
    expect(calls[4]?.signal.aborted).toBe(true);
    await calls[4]?.answer(page([item('z1')]));
    expect(ids()).toHaveLength(9);
    await calls[5]?.answer(page([item('b1')]));
    expect(ids()).toEqual(['a1', 'a2', 'a3', 'b1']);
  });

  it('drops the answer that comes after a new query, and does nothing while the first page of the query is still on its way', async () => {
    const { calls, reader, ids } = await loaded();
    reader.refresh(3);
    reader.query({ text: 'x' });
    await calls[3]?.answer(page([item('b1')]));
    expect(ids()).toEqual([]);
    reader.refresh(0);
    expect(calls).toHaveLength(5);
    await calls[4]?.answer(page([item('x1')]));
    expect(ids()).toEqual(['x1']);
  });

  it('counts the re-reads that were applied, so that a reader of it can tell that the rows are the answer of one and not of a page', async () => {
    const { calls, reader } = await loaded();
    expect(reader.getSnapshot().refreshed).toBe(0);
    reader.refresh(3);
    expect(reader.getSnapshot().refreshed).toBe(0);
    await calls[3]?.answer(page([item('b1')], 'c9'));
    expect(reader.getSnapshot().refreshed).toBe(1);
    reader.more();
    await calls[4]?.answer(page([item('d1')]));
    expect(reader.getSnapshot().refreshed).toBe(1);
    // A read that is superseded or fails is not applied.
    reader.refresh(0);
    await calls[5]?.fail(new Error('Timed out'));
    expect(reader.getSnapshot().refreshed).toBe(1);
  });

  it('keeps the rows, and says nothing, when the read fails: the next one tries again', async () => {
    const { calls, reader, ids } = await loaded();
    reader.refresh(3);
    await calls[3]?.fail(new Error('Timed out'));
    expect(ids()).toHaveLength(9);
    expect(reader.getSnapshot().failure).toBeUndefined();
    expect(reader.getSnapshot().phase).toBe('ready');
    // The failed read was not a page in flight: paging goes on from where it was.
    reader.more();
    expect(calls[4]?.cursor).toBe('c3');
  });

  it('asks for no page while the list is being read again, and asks for one when the re-read has landed, from the cursor it gave: the list is not complete before', async () => {
    const { calls, reader, ids } = await loaded();
    // The page after the last is on its way when the catalog changes.
    reader.more();
    expect(calls[3]?.cursor).toBe('c3');
    reader.refresh(4);
    expect(calls[3]?.signal.aborted).toBe(true);
    // The list is at its end still, and asks for its next page again: not while the re-read is on its way, which would run beside it.
    reader.more();
    expect(calls).toHaveLength(5);
    expect(calls[4]?.cursor).toBe('c1');
    // A row came in above, so b3 is pushed off its page, and the cursor after it moved.
    await calls[4]?.answer(page([item('b0'), item('b1'), item('b2')], 'c9'));
    expect(calls).toHaveLength(6);
    expect(calls[5]?.cursor).toBe('c9');
    await calls[5]?.answer(page([item('b3'), item('d1')]));
    expect(ids()).toEqual(['a1', 'a2', 'a3', 'b0', 'b1', 'b2', 'b3', 'd1']);
    expect(reader.getSnapshot().hasMore).toBe(false);
  });

  it('asks for the page that was on its way when the re-read began once the re-read has landed, though nothing asked for it again: the re-read superseded it, and the list may be at its end with nothing to tell it', async () => {
    const { calls, reader, ids } = await loaded();
    reader.more();
    expect(calls[3]?.cursor).toBe('c3');
    reader.refresh(4);
    expect(calls[3]?.signal.aborted).toBe(true);
    await calls[4]?.answer(page([item('b1'), item('b2'), item('b3')], 'c9'));
    expect(calls).toHaveLength(6);
    expect(calls[5]?.cursor).toBe('c9');
    await calls[5]?.answer(page([item('d1')]));
    expect(ids()).toEqual(['a1', 'a2', 'a3', 'b1', 'b2', 'b3', 'd1']);
  });

  it('asks for the page that was wanted when the re-read fails, from the cursor it had, and asks for none that nobody wanted', async () => {
    const { calls, reader } = await loaded();
    reader.refresh(4);
    reader.more();
    reader.more();
    expect(calls).toHaveLength(4);
    await calls[3]?.fail(new Error('Timed out'));
    expect(calls).toHaveLength(5);
    expect(calls[4]?.cursor).toBe('c3');

    const again = await loaded();
    again.reader.refresh(4);
    await again.calls[3]?.answer(page([item('b1')], 'c9'));
    expect(again.calls).toHaveLength(4);
  });

  it('keeps the wish for a page across a re-read that is read again, and asks once', async () => {
    const { calls, reader } = await loaded();
    reader.refresh(4);
    reader.more();
    reader.refresh(4);
    expect(calls).toHaveLength(5);
    await calls[3]?.answer(page([item('b1')], 'c8'));
    expect(calls).toHaveLength(5);
    await calls[4]?.answer(page([item('b1')], 'c9'));
    expect(calls).toHaveLength(6);
    expect(calls[5]?.cursor).toBe('c9');
  });

  it('forgets the re-read that was on its way, and the wish for a page, when a new query starts: the list pages again, and the next re-read asks for none', async () => {
    const { calls, reader } = await loaded();
    reader.refresh(4);
    reader.more();
    reader.query({ text: 'x' });
    await calls[4]?.answer(page([item('x1'), item('x2'), item('x3')], 'x1'));
    // The re-read of the old query is gone with it: the new list is not held back by it.
    reader.more();
    expect(calls[5]?.cursor).toBe('x1');
    await calls[5]?.answer(page([item('x4')], 'x2'));
    reader.refresh(0);
    await calls[6]?.answer(page([item('x1'), item('x2'), item('x3')], 'x1'));
    expect(calls).toHaveLength(7);
  });

  it('reads again the pages that the rows in view are in, one after the other with the cursor the page before gave, and shows the answer when it is whole: no row in view goes while it is on its way', async () => {
    const { calls, reader, ids } = await loaded();
    const before = ids();
    // The first row in view is a3, in the first page, and the last is b2, in the second.
    reader.refresh(2, 4);
    expect(calls).toHaveLength(4);
    expect(calls[3]?.cursor).toBeUndefined();
    await calls[3]?.answer(page([item('a0'), item('a1'), item('a2')], 'c1x', { matching: 10 }));
    expect(calls).toHaveLength(5);
    expect(calls[4]?.cursor).toBe('c1x');
    expect(ids()).toEqual(before);
    // A row came in above, so b3 is pushed off the second page; the pages after it are dropped, to be asked for when the list scrolls to them.
    await calls[4]?.answer(page([item('a3'), item('b1'), item('b2')], 'c2x'));
    expect(ids()).toEqual(['a0', 'a1', 'a2', 'a3', 'b1', 'b2']);
    expect(reader.getSnapshot().meta).toEqual({ matching: 10 });
    expect(reader.getSnapshot().refreshed).toBe(1);
    expect(reader.getSnapshot().hasMore).toBe(true);
    reader.more();
    expect(calls[5]?.cursor).toBe('c2x');
  });

  it('reads one page when the rows in view are in one, and stops at the page that ends the catalog, whatever the rows in view say', async () => {
    const { calls, reader, ids } = await loaded();
    reader.refresh(3, 5);
    expect(calls[3]?.cursor).toBe('c1');
    await calls[3]?.answer(page([item('b1'), item('b2'), item('b3')], 'c2'));
    expect(calls).toHaveLength(4);

    reader.refresh(2, 4);
    await calls[4]?.answer(page([item('a1'), item('a2'), item('a3')]));
    // The first page says there is no page after it: there is nothing for the second read to ask.
    expect(calls).toHaveLength(5);
    expect(ids()).toEqual(['a1', 'a2', 'a3']);
    expect(reader.getSnapshot().hasMore).toBe(false);
  });

  it('keeps the rows as they were when the second page of the re-read fails, and drops the answer of a re-read that was superseded between its pages', async () => {
    const { calls, reader, ids } = await loaded();
    const before = ids();
    reader.refresh(2, 4);
    await calls[3]?.answer(page([item('a0'), item('a1'), item('a2')], 'c1x'));
    await calls[4]?.fail(new Error('Timed out'));
    expect(ids()).toEqual(before);
    expect(reader.getSnapshot().failure).toBeUndefined();
    expect(reader.getSnapshot().refreshed).toBe(0);

    reader.refresh(2, 4);
    await calls[5]?.answer(page([item('a0'), item('a1'), item('a2')], 'c1x'));
    expect(calls).toHaveLength(7);
    // Another read took its place while the second page was on its way.
    reader.refresh(0);
    expect(calls[6]?.signal.aborted).toBe(true);
    await calls[6]?.answer(page([item('z1')]));
    expect(ids()).toEqual(before);
    expect(calls).toHaveLength(8);
    await calls[7]?.answer(page([item('a1')]));
    expect(ids()).toEqual(['a1']);
  });

  it('reads the first page again when it lands, if the catalog changed while it was on its way: the page that came may not have seen the change', async () => {
    const { calls, reader, ids } = setup();
    reader.query({ text: 'a' });
    // Nothing to read again yet: the list has no row, and the request is the first page's.
    reader.refresh(0);
    expect(calls).toHaveLength(1);
    await calls[0]?.answer(page([item('a1'), item('a2')], 'c1', { matching: 2 }));
    expect(ids()).toEqual(['a1', 'a2']);
    expect(calls).toHaveLength(2);
    expect(calls[1]?.cursor).toBeUndefined();
    await calls[1]?.answer(page([item('a0'), item('a1'), item('a2')], 'c2', { matching: 3 }));
    expect(ids()).toEqual(['a0', 'a1', 'a2']);
    expect(reader.getSnapshot().meta).toEqual({ matching: 3 });
    // One change is one read: nothing is left to ask for.
    expect(calls).toHaveLength(2);
  });

  it('reads nothing again for a first page that failed, nor after a new query: the change belongs to the query it came for', async () => {
    const { calls, reader } = setup();
    reader.query({ text: 'a' });
    reader.refresh(0);
    await calls[0]?.fail(new Error('Forbidden'));
    reader.retry();
    await calls[1]?.answer(page([item('a1')]));
    expect(calls).toHaveLength(2);

    reader.query({ text: 'b' });
    reader.refresh(0);
    reader.query({ text: 'c' });
    await calls[3]?.answer(page([item('c1')]));
    expect(calls).toHaveLength(4);
  });
});

describe('PagedReader: its end', () => {
  it('aborts the request in flight and drops its answer when it is disposed, and works again for a new query', async () => {
    const { calls, reader, ids } = setup();
    reader.query({ text: 'a' });
    reader.dispose();
    expect(calls[0]?.signal.aborted).toBe(true);
    await calls[0]?.answer(page([item('a1')]));
    expect(ids()).toEqual([]);
    reader.query({ text: 'a' });
    await calls[1]?.answer(page([item('a1')]));
    expect(ids()).toEqual(['a1']);
  });

  it('tells its listeners when something changed, and gives the same snapshot until then', async () => {
    const { calls, reader } = setup();
    let told = 0;
    const stop = reader.subscribe(() => {
      told += 1;
    });
    const before = reader.getSnapshot();
    expect(reader.getSnapshot()).toBe(before);
    reader.query({ text: 'a' });
    expect(told).toBeGreaterThan(0);
    const mid = told;
    expect(reader.getSnapshot()).not.toBe(before);
    stop();
    await calls[0]?.answer(page([item('a1')]));
    expect(told).toBe(mid);
  });
});
