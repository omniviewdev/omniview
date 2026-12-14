import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { LAYOUT_LIMIT } from './document';
import { createColumnLayoutStore, createColumnLayouts, FIRST_READ_MS, SAVE_DELAY_MS } from './store';
import { fakeBackend } from './testing';

// The column layout store over a stand-in for the runtime's `pluginData` (`testing.ts`): the rules of reading, of what a list sees, and of writing, each with the host's answers decided by the test.

const DOC = {
  version: 1,
  lists: {
    a: { columns: [{ id: 'name' }, { id: 'age', hidden: true }, { id: 'status', width: 140 }] },
    b: { columns: [{ id: 'x' }, { id: 'y', width: 90 }] },
  },
};

const A_LAYOUT = { order: ['name', 'age', 'status'], hidden: ['age'], widths: { status: 140 } };

function lifecycle() {
  const listeners = new Set<() => void>();
  return {
    onHide: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    hide: () => {
      for (const listener of [...listeners]) {
        listener();
      }
    },
    followers: () => listeners.size,
  };
}

function setup(stored?: unknown) {
  const backend = fakeBackend(stored);
  const page = lifecycle();
  const report = vi.fn();
  const store = createColumnLayoutStore({ backend, lifecycle: page, report });
  return { backend, page, report, store };
}

/** The store, activated and answered. */
function ready(stored: unknown = DOC) {
  const made = setup(stored);
  made.store.activate();
  made.backend.answer();
  return made;
}

const settle = async (ms = 0) => vi.advanceTimersByTimeAsync(ms);

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('reading: the first read is waited for, but not for long', () => {
  it('holds the lists while the first read is out, and gives the defaults, read-only, when it has not answered in FIRST_READ_MS', async () => {
    const { store } = setup(DOC);
    store.activate();
    expect(store.waiting()).toBe(true);
    expect(store.snapshot('a')).toEqual({ layout: undefined, writable: false });
    await settle(FIRST_READ_MS - 1);
    expect(store.waiting()).toBe(true);
    await settle(1);
    expect(store.waiting()).toBe(false);
    expect(store.snapshot('a')).toEqual({ layout: undefined, writable: false });
  });

  it('applies the late answer once: the list reads one snapshot for the wait and the defaults, and one for the answer, never the defaults again', async () => {
    const { backend, store } = setup(DOC);
    const read: unknown[] = [];
    store.subscribe(() => {
      read.push(store.snapshot('a'));
    });
    store.activate();
    await settle(FIRST_READ_MS + 200);
    backend.answer();
    await settle(1000);
    const distinct = [...new Set(read)];
    expect(distinct).toHaveLength(2);
    expect(distinct[0]).toEqual({ layout: undefined, writable: false });
    expect(distinct[1]).toEqual({ layout: A_LAYOUT, writable: true });
    expect(read.at(-1)).toBe(distinct[1]);
  });

  it('is done waiting the moment the first read answers, and the deadline then says nothing', async () => {
    const { backend, store } = setup(DOC);
    store.activate();
    await settle(40);
    backend.answer();
    expect(store.waiting()).toBe(false);
    expect(store.snapshot('a')).toEqual({ layout: A_LAYOUT, writable: true });
    const listener = vi.fn();
    store.subscribe(listener);
    await settle(FIRST_READ_MS * 4);
    expect(listener).not.toHaveBeenCalled();
  });

  it('is done waiting when the first read fails, shows the defaults read-only, and applies the answer of a later read', async () => {
    const { backend, store } = setup(DOC);
    store.activate();
    backend.fail();
    expect(store.waiting()).toBe(false);
    expect(store.snapshot('a')).toEqual({ layout: undefined, writable: false });
    backend.answer();
    expect(store.snapshot('a')).toEqual({ layout: A_LAYOUT, writable: true });
  });

  it('is late, not unreadable, while the first read is out; unreadable when it fails; readable again when a later read answers', async () => {
    const { backend, store } = setup(DOC);
    store.activate();
    await settle(FIRST_READ_MS);
    expect(store.unreadable()).toBe(false);
    backend.fail();
    expect(store.unreadable()).toBe(true);
    backend.answer();
    expect(store.unreadable()).toBe(false);
  });

  it('is unreadable when the host holds a document of another build, and stays readable when a later read fails after an answer', () => {
    const { backend, store } = ready();
    backend.fail();
    expect(store.unreadable()).toBe(false);
    backend.remote({ version: 2, lists: {} });
    expect(store.unreadable()).toBe(true);
  });

  it('does not wait at all for a store that holds an answer already, and follows the host once however often it is activated', () => {
    const { backend, store } = setup(DOC);
    backend.answer();
    store.activate();
    store.activate();
    expect(store.waiting()).toBe(false);
    expect(store.snapshot('a').layout).toEqual(A_LAYOUT);
    expect(backend.followers()).toBe(1);
  });

  it('reads a scope with no choices as the defaults, and writable once the host has answered', () => {
    const { store } = ready();
    expect(store.snapshot('nothing-saved')).toEqual({ layout: undefined, writable: true });
  });

  it('keeps what it read while a later read fails, and applies what the next one answers', () => {
    const { backend, store } = ready();
    backend.fail();
    expect(store.snapshot('a')).toEqual({ layout: A_LAYOUT, writable: true });
    backend.remote({ version: 1, lists: { a: { columns: [{ id: 'name' }] } } });
    expect(store.snapshot('a')).toEqual({ layout: { order: ['name'] }, writable: true });
  });
});

describe('reading: what is read is checked', () => {
  it('uses the columns that are columns and the widths that are widths, and nothing else, whatever the host held', () => {
    const { store } = ready({
      version: 1,
      lists: { a: { columns: [{ id: 'name', width: 'wide' }, { id: 7 }, { id: 'age', hidden: 'yes', width: -3 }, { id: 'status', width: 99.6 }, { id: 'name' }, null] }, b: 'not a list' },
    });
    expect(store.snapshot('a').layout).toEqual({ order: ['name', 'age', 'status'], widths: { status: 100 } });
    expect(store.snapshot('b')).toEqual({ layout: undefined, writable: true });
  });

  it('draws the defaults, writes nothing and writes over nothing, for a document of another version', async () => {
    const { backend, store } = ready({ version: 2, lists: { a: { columns: [{ id: 'name' }] } } });
    expect(store.snapshot('a')).toEqual({ layout: undefined, writable: false });
    store.writer('a')({ order: ['name', 'age'] });
    await settle(SAVE_DELAY_MS * 3);
    expect(backend.swaps).toEqual([]);
  });

  it('replaces a value that is no document of this build with the first choice, and says it was damaged once', async () => {
    const { backend, report, store } = ready('garbage');
    expect(store.snapshot('a')).toEqual({ layout: undefined, writable: true });
    store.writer('a')({ order: ['name'] });
    await settle(SAVE_DELAY_MS);
    expect(backend.host().value).toEqual({ version: 1, lists: { a: { columns: [{ id: 'name' }] } } });
    expect(report).toHaveBeenCalledTimes(1);
  });
});

describe('what a list sees: one snapshot for each scope, the same object until that scope\'s content changes', () => {
  it('leaves the snapshot of a scope as it was when the host\'s key changes in another scope', () => {
    const { backend, store } = ready();
    const a = store.snapshot('a');
    const b = store.snapshot('b');
    backend.remote({ ...DOC, lists: { ...DOC.lists, b: { columns: [{ id: 'x' }, { id: 'y', width: 91 }] } } });
    expect(store.snapshot('a')).toBe(a);
    expect(store.snapshot('b')).not.toBe(b);
    expect(store.snapshot('b').layout).toEqual({ order: ['x', 'y'], widths: { y: 91 } });
  });

  it('leaves every snapshot as it was when the key is written again with the same content, as the echo of a write does', () => {
    const { backend, store } = ready();
    const a = store.snapshot('a');
    const b = store.snapshot('b');
    const calls = vi.fn();
    store.subscribe(calls);
    backend.remote(JSON.parse(JSON.stringify(DOC)));
    expect(calls).toHaveBeenCalled();
    expect(store.snapshot('a')).toBe(a);
    expect(store.snapshot('b')).toBe(b);
    expect(store.snapshot('a').layout).toBe(a.layout);
  });

  it('gives a new snapshot, with a new layout, when the host\'s key changes this scope: an order, a hidden mark, a width', () => {
    const { backend, store } = ready();
    const before = store.snapshot('a');
    backend.remote({ ...DOC, lists: { ...DOC.lists, a: { columns: [{ id: 'status', width: 140 }, { id: 'name' }, { id: 'age', hidden: true }] } } });
    const after = store.snapshot('a');
    expect(after).not.toBe(before);
    expect(after.layout).toEqual({ order: ['status', 'name', 'age'], hidden: ['age'], widths: { status: 140 } });
  });

  it('keeps the same layout object when only whether the scope can be written changes', () => {
    const { backend, store } = setup(DOC);
    store.activate();
    backend.answer();
    const answered = store.snapshot('a');
    backend.fail();
    expect(store.snapshot('a')).toBe(answered);
    expect(store.writer('a')).toBe(store.writer('a'));
    expect(store.writer('a')).not.toBe(store.writer('b'));
  });
});

describe('writing: the choice is shown at once, and written once for a burst', () => {
  it('shows a choice before it is written, keeps showing it while the write is out, and shows the same object when the host holds it', async () => {
    const { backend, store } = ready();
    backend.hold();
    const mine = { order: ['name', 'status', 'age'], hidden: ['age'], widths: { status: 160 } };
    store.writer('a')(mine);
    const shown = store.snapshot('a');
    expect(shown.layout).toEqual(mine);
    await settle(SAVE_DELAY_MS);
    expect(backend.swaps).toHaveLength(1);
    expect(store.snapshot('a')).toBe(shown);
    backend.settle();
    await settle();
    expect(store.snapshot('a')).toBe(shown);
    expect(backend.host().value).toEqual({
      version: 1,
      lists: { a: { columns: [{ id: 'name' }, { id: 'status', width: 160 }, { id: 'age', hidden: true }] }, b: DOC.lists.b },
    });
  });

  it('writes once, SAVE_DELAY_MS after the last choice of a burst, with the last choice', async () => {
    const { backend, store } = ready();
    const write = store.writer('a');
    write({ order: ['name'], widths: { name: 200 } });
    await settle(200);
    write({ order: ['name'], widths: { name: 210 } });
    await settle(200);
    write({ order: ['name'], widths: { name: 220 } });
    await settle(SAVE_DELAY_MS - 1);
    expect(backend.swaps).toHaveLength(0);
    await settle(1);
    expect(backend.swaps).toHaveLength(1);
    expect(backend.swaps[0]?.expected).toBe('r0');
    expect(backend.host().value).toEqual({ version: 1, lists: { a: { columns: [{ id: 'name', width: 220 }] }, b: DOC.lists.b } });
    await settle(SAVE_DELAY_MS * 4);
    expect(backend.swaps).toHaveLength(1);
  });

  it('writes once for a burst whose choices are made while a write is out: each waits its own quiet time, and the write that lands does not send them', async () => {
    const { backend, store } = ready();
    backend.hold();
    const write = store.writer('a');
    write({ order: ['name'], widths: { name: 200 } });
    await settle(SAVE_DELAY_MS);
    expect(backend.swaps).toHaveLength(1);

    // 50 ms after the write went out a choice is made; 50 ms later the write lands.
    await settle(50);
    write({ order: ['name'], widths: { name: 210 } });
    await settle(50);
    backend.settle();
    await settle();
    expect(backend.swaps).toHaveLength(1);

    // Another choice, 150 ms after the last: the burst goes on, and its one write is SAVE_DELAY_MS after the last of it.
    await settle(100);
    write({ order: ['name'], widths: { name: 220 } });
    await settle(SAVE_DELAY_MS - 1);
    expect(backend.swaps).toHaveLength(1);
    await settle(1);
    expect(backend.swaps).toHaveLength(2);
    expect(backend.swaps[1]?.expected).toBe('r1');
    backend.settle();
    await settle();
    expect(backend.host().value).toEqual({ version: 1, lists: { a: { columns: [{ id: 'name', width: 220 }] }, b: DOC.lists.b } });
    await settle(SAVE_DELAY_MS * 4);
    expect(backend.swaps).toHaveLength(2);
  });

  it('writes at once what the page being hidden asks for while a write is out, though a choice is waiting for its quiet time', async () => {
    const { backend, page, store } = ready();
    backend.hold();
    const write = store.writer('a');
    write({ order: ['name'], widths: { name: 200 } });
    await settle(SAVE_DELAY_MS);
    await settle(50);
    write({ order: ['name'], widths: { name: 210 } });
    backend.settle();
    await settle();
    expect(backend.swaps).toHaveLength(1);
    page.hide();
    await settle();
    expect(backend.swaps).toHaveLength(2);
    backend.settle();
    await settle();
    expect(backend.host().value).toEqual({ version: 1, lists: { a: { columns: [{ id: 'name', width: 210 }] }, b: DOC.lists.b } });
    await settle(SAVE_DELAY_MS * 2);
    expect(backend.swaps).toHaveLength(2);
  });

  it('writes the choices of several scopes in a burst together, in one write', async () => {
    const { backend, store } = ready();
    store.writer('a')({ order: ['name'] });
    store.writer('c')({ order: ['z'], hidden: ['z'] });
    await settle(SAVE_DELAY_MS);
    expect(backend.swaps).toHaveLength(1);
    expect(backend.host().value).toEqual({
      version: 1,
      lists: { a: { columns: [{ id: 'name' }] }, b: DOC.lists.b, c: { columns: [{ id: 'z', hidden: true }] } },
    });
  });

  it('writes at once when the page is hidden or goes away, and not again when the delay runs out', async () => {
    const { backend, page, store } = ready();
    store.writer('a')({ order: ['name'], widths: { name: 99 } });
    expect(backend.swaps).toHaveLength(0);
    page.hide();
    await settle();
    expect(backend.swaps).toHaveLength(1);
    await settle(SAVE_DELAY_MS * 3);
    expect(backend.swaps).toHaveLength(1);
  });

  it('writes nothing for a choice the host already holds, or for none', async () => {
    const { backend, page, store } = ready();
    store.writer('a')(A_LAYOUT);
    store.writer('nothing-saved')({});
    page.hide();
    await settle(SAVE_DELAY_MS * 2);
    expect(backend.swaps).toEqual([]);
  });

  it('writes nothing for a burst that ends where it began', async () => {
    const { backend, store } = ready();
    const write = store.writer('a');
    write({ order: ['name'] });
    write(A_LAYOUT);
    await settle(SAVE_DELAY_MS * 2);
    expect(backend.swaps).toEqual([]);
    expect(store.snapshot('a').layout).toEqual(A_LAYOUT);
  });

  it('takes the scope out of the document for a choice that says nothing (a reset), and leaves the other scopes', async () => {
    const { backend, store } = ready();
    store.writer('a')({});
    expect(store.snapshot('a')).toEqual({ layout: undefined, writable: true });
    await settle(SAVE_DELAY_MS);
    expect(backend.host().value).toEqual({ version: 1, lists: { b: DOC.lists.b } });
  });

  it('writes the lists of other scopes back as they were read, the ones it could not read and what a later build added to them', async () => {
    const raw = { version: 1, lists: { a: { columns: [{ id: 'name' }] }, odd: 'not a list', kept: { columns: [{ id: 'k', pinned: true }] } }, note: 'later build' };
    const { backend, store } = ready(raw);
    store.writer('a')({ order: ['name', 'age'] });
    await settle(SAVE_DELAY_MS);
    expect(backend.host().value).toEqual({ ...raw, lists: { ...raw.lists, a: { columns: [{ id: 'name' }, { id: 'age' }] } } });
  });

  it('writes nothing, and shows nothing, before the host has answered a read: not on the delay, not when the page is hidden', async () => {
    const { backend, page, store } = setup(DOC);
    store.activate();
    store.writer('a')({ order: ['name'] });
    await settle(SAVE_DELAY_MS * 2);
    page.hide();
    backend.fail();
    store.writer('a')({ order: ['name'] });
    await settle(SAVE_DELAY_MS * 2);
    page.hide();
    expect(backend.swaps).toEqual([]);
    expect(store.snapshot('a')).toEqual({ layout: undefined, writable: false });
  });
});

describe('writing: a conflict, a failure, a refusal, a limit', () => {
  it('re-applies the lists it changed to what the host holds when another window wrote first, and keeps what that window wrote', async () => {
    const { backend, store } = ready();
    backend.hold();
    store.writer('a')({ order: ['name'], widths: { name: 180 } });
    await settle(SAVE_DELAY_MS);
    expect(backend.swaps).toHaveLength(1);
    // Another window changes scope b while this window's write is out.
    backend.remote({ ...DOC, lists: { ...DOC.lists, b: { columns: [{ id: 'y' }, { id: 'x' }] } } });
    backend.settle();
    await settle();
    expect(backend.swaps).toHaveLength(2);
    expect(backend.swaps[1]?.expected).toBe('r1');
    backend.settle();
    await settle();
    expect(backend.host().value).toEqual({ version: 1, lists: { a: { columns: [{ id: 'name', width: 180 }] }, b: { columns: [{ id: 'y' }, { id: 'x' }] } } });
    expect(store.snapshot('a').layout).toEqual({ order: ['name'], widths: { name: 180 } });
    expect(store.snapshot('b').layout).toEqual({ order: ['y', 'x'] });
  });

  it('does not take the list out of the document when another window wrote the same choice first: what the host holds is not owed again', async () => {
    const { backend, store } = ready();
    backend.hold();
    store.writer('a')({ order: ['name'], widths: { name: 180 } });
    await settle(SAVE_DELAY_MS);
    expect(backend.swaps).toHaveLength(1);
    // Another window made the same choice and landed it while this one's write was out: the runtime reads the key again before it answers, and the host holds this window's list.
    backend.remote({ ...DOC, lists: { ...DOC.lists, a: { columns: [{ id: 'name', width: 180 }] } } });
    backend.settle();
    await settle();
    await settle(SAVE_DELAY_MS * 2);
    expect(backend.swaps).toHaveLength(1);
    expect(backend.host().value).toEqual({ version: 1, lists: { a: { columns: [{ id: 'name', width: 180 }] }, b: DOC.lists.b } });
    expect(store.snapshot('a').layout).toEqual({ order: ['name'], widths: { name: 180 } });
  });

  it('does not take the list out of the document when a write fails after it landed: the retry finds the host holding the choice', async () => {
    const { backend, page, store } = ready();
    backend.hold();
    store.writer('a')({ order: ['name'], widths: { name: 180 } });
    await settle(SAVE_DELAY_MS);
    expect(backend.swaps).toHaveLength(1);
    // The write landed, and the answer to it never came.
    backend.remote({ ...DOC, lists: { ...DOC.lists, a: { columns: [{ id: 'name', width: 180 }] } } });
    backend.settle('failed');
    await settle();
    page.hide();
    await settle(SAVE_DELAY_MS * 2);
    expect(backend.swaps).toHaveLength(1);
    expect(backend.host().value).toEqual({ version: 1, lists: { a: { columns: [{ id: 'name', width: 180 }] }, b: DOC.lists.b } });
    expect(store.snapshot('a').layout).toEqual({ order: ['name'], widths: { name: 180 } });
  });

  it('still writes the choice of another list, with the lists it holds, after a write that landed and failed: only the list the host holds is let go', async () => {
    const { backend, page, store } = ready();
    backend.hold();
    store.writer('a')({ order: ['name'], widths: { name: 180 } });
    await settle(SAVE_DELAY_MS);
    backend.remote({ ...DOC, lists: { ...DOC.lists, a: { columns: [{ id: 'name', width: 180 }] } } });
    backend.settle('failed');
    await settle();
    store.writer('b')({ order: ['x'] });
    page.hide();
    await settle();
    backend.settle();
    await settle();
    expect(backend.swaps).toHaveLength(2);
    expect(backend.host().value).toEqual({ version: 1, lists: { a: { columns: [{ id: 'name', width: 180 }] }, b: { columns: [{ id: 'x' }] } } });
  });

  it('counts the lists the host holds when it checks a new choice against LAYOUT_LIMIT, not the ones that are owed no more', async () => {
    const big = (count: number) => ({ columns: Array.from({ length: count }, (_, index) => ({ id: `${'c'.repeat(240)}${String(index)}` })) });
    const choice = (count: number) => ({ order: big(count).columns.map((column) => column.id) });
    // The host holds two lists of 512 columns: a little under the limit.
    const { backend, report, store } = ready({ version: 1, lists: { one: big(512), a: big(1) } });
    backend.hold();
    store.writer('a')(choice(512));
    await settle(SAVE_DELAY_MS);
    expect(backend.swaps).toHaveLength(1);
    // The write landed and the answer failed: the host holds the choice, and nothing of it is owed.
    backend.remote({ version: 1, lists: { one: big(512), a: big(512) } });
    backend.settle('failed');
    await settle();
    expect(report).toHaveBeenCalledTimes(1);

    // What the host holds with this choice is over the limit: it is refused, not shown, not written.
    store.writer('c')(choice(40));
    expect(report).toHaveBeenCalledTimes(2);
    expect(store.snapshot('c').layout).toBeUndefined();
    await settle(SAVE_DELAY_MS * 2);
    expect(backend.swaps).toHaveLength(1);
  });

  it('re-applies at once after a conflict even while a choice waits for its quiet time: the retry carries it, and the timer then finds nothing owed', async () => {
    const { backend, store } = ready();
    backend.hold();
    const write = store.writer('a');
    write({ order: ['name'], widths: { name: 200 } });
    await settle(SAVE_DELAY_MS);
    await settle(50);
    write({ order: ['name'], widths: { name: 210 } });
    // Another window wrote while this one's write was out.
    backend.remote({ ...DOC, lists: { ...DOC.lists, b: { columns: [{ id: 'y' }, { id: 'x' }] } } });
    backend.settle();
    await settle();
    expect(backend.swaps).toHaveLength(2);
    expect(backend.swaps[1]?.expected).toBe('r1');
    backend.settle();
    await settle();
    expect(backend.host().value).toEqual({ version: 1, lists: { a: { columns: [{ id: 'name', width: 210 }] }, b: { columns: [{ id: 'y' }, { id: 'x' }] } } });
    await settle(SAVE_DELAY_MS * 2);
    expect(backend.swaps).toHaveLength(2);
  });

  it('gives a write up after five conflicts in a row, says so once, and keeps showing the choice', async () => {
    const { backend, report, store } = ready();
    backend.hold();
    store.writer('a')({ order: ['name'] });
    await settle(SAVE_DELAY_MS);
    for (let attempt = 0; attempt < 5; attempt += 1) {
      backend.settle('conflict');
      await settle();
    }

    expect(backend.swaps).toHaveLength(5);
    expect(report).toHaveBeenCalledTimes(1);
    expect(store.snapshot('a').layout).toEqual({ order: ['name'] });
  });

  it('keeps a choice the host could not take, says so once, and writes it with the next change', async () => {
    const { backend, report, store } = ready();
    backend.hold();
    store.writer('a')({ order: ['name'] });
    await settle(SAVE_DELAY_MS);
    backend.settle('failed');
    await settle();
    expect(report).toHaveBeenCalledTimes(1);
    expect(store.snapshot('a').layout).toEqual({ order: ['name'] });
    store.writer('b')({ order: ['x'] });
    await settle(SAVE_DELAY_MS);
    backend.settle();
    await settle();
    expect(backend.swaps).toHaveLength(2);
    expect(backend.host().value).toEqual({ version: 1, lists: { a: { columns: [{ id: 'name' }] }, b: { columns: [{ id: 'x' }] } } });
  });

  it('drops a choice the host refuses to keep, and says so once', async () => {
    const { backend, report, store } = ready();
    backend.hold();
    store.writer('a')({ order: ['name'] });
    await settle(SAVE_DELAY_MS);
    backend.settle('refused');
    await settle();
    expect(report).toHaveBeenCalledTimes(1);
    expect(store.snapshot('a').layout).toEqual(A_LAYOUT);
  });

  it('refuses a choice that would take the document past LAYOUT_LIMIT: nothing is shown, nothing is written, and it is said once', async () => {
    const big = () => ({ columns: Array.from({ length: 512 }, (_, index) => ({ id: `${'c'.repeat(240)}${String(index)}` })) });
    const { backend, page, report, store } = ready({ version: 1, lists: { one: big(), two: big(), three: big(), a: DOC.lists.a } });
    expect(JSON.stringify(backend.host().value).length).toBeGreaterThan(LAYOUT_LIMIT);
    store.writer('a')({ order: ['name'] });
    expect(store.snapshot('a').layout).toEqual(A_LAYOUT);
    store.writer('a')({ order: ['name', 'age'] });
    page.hide();
    await settle(SAVE_DELAY_MS * 2);
    expect(backend.swaps).toEqual([]);
    expect(store.snapshot('a').layout).toEqual(A_LAYOUT);
    expect(report).toHaveBeenCalledTimes(1);
  });

  it('refuses a choice with more columns than a list keeps', async () => {
    const { backend, page, report, store } = ready();
    store.writer('a')({ order: Array.from({ length: 513 }, (_, index) => `c${String(index)}`) });
    page.hide();
    await settle(SAVE_DELAY_MS);
    expect(backend.swaps).toEqual([]);
    expect(store.snapshot('a').layout).toEqual(A_LAYOUT);
    expect(report).toHaveBeenCalledTimes(1);
  });

  it('drops what it owes when the host\'s document turns into another build\'s, and writes nothing over it', async () => {
    const { backend, page, store } = ready();
    store.writer('a')({ order: ['name'] });
    backend.remote({ version: 2, lists: {} });
    page.hide();
    await settle(SAVE_DELAY_MS * 2);
    expect(backend.swaps).toEqual([]);
    expect(store.snapshot('a')).toEqual({ layout: undefined, writable: false });
  });
});

describe('following the host', () => {
  it('shows a change another window made to this scope, and takes a choice made here over it only until the host holds it', async () => {
    const { backend, store } = ready();
    backend.remote({ ...DOC, lists: { ...DOC.lists, a: { columns: [{ id: 'name', width: 300 }] } } });
    expect(store.snapshot('a').layout).toEqual({ order: ['name'], widths: { name: 300 } });
    backend.hold();
    store.writer('a')({ order: ['name'], widths: { name: 310 } });
    await settle(SAVE_DELAY_MS);
    backend.remote({ ...DOC, lists: { ...DOC.lists, a: { columns: [{ id: 'name', width: 320 }] } } });
    expect(store.snapshot('a').layout).toEqual({ order: ['name'], widths: { name: 310 } });
    backend.settle('conflict');
    await settle();
    backend.settle();
    await settle();
    expect(backend.host().value).toEqual({ version: 1, lists: { a: { columns: [{ id: 'name', width: 310 }] }, b: DOC.lists.b } });
    expect(store.snapshot('a').layout).toEqual({ order: ['name'], widths: { name: 310 } });
  });

  it('shows what the host holds again once the host holds a write, even when a later write by another window replaced it', async () => {
    const { backend, store } = ready();
    store.writer('a')({ order: ['name'], widths: { name: 150 } });
    await settle(SAVE_DELAY_MS);
    backend.remote({ ...DOC, lists: { ...DOC.lists, a: { columns: [{ id: 'name', width: 400 }] } } });
    expect(store.snapshot('a').layout).toEqual({ order: ['name'], widths: { name: 400 } });
  });

  it('keeps showing a choice that was written while the read that follows the write failed, until a read shows the host holds it', async () => {
    const { backend, store } = ready();
    backend.failNextRead();
    store.writer('a')({ order: ['name'], widths: { name: 150 } });
    await settle(SAVE_DELAY_MS);
    expect(backend.swaps).toHaveLength(1);
    expect(store.snapshot('a').layout).toEqual({ order: ['name'], widths: { name: 150 } });
    backend.answer();
    expect(store.snapshot('a').layout).toEqual({ order: ['name'], widths: { name: 150 } });
    backend.remote({ ...DOC, lists: { ...DOC.lists, a: { columns: [{ id: 'name', width: 400 }] } } });
    expect(store.snapshot('a').layout).toEqual({ order: ['name'], widths: { name: 400 } });
  });

  it('stops showing a choice once its write has landed, when the key it reads again is already another window\'s later write', async () => {
    const { backend, store } = ready();
    backend.interleave({ ...DOC, lists: { ...DOC.lists, a: { columns: [{ id: 'name', width: 400 }] } } });
    store.writer('a')({ order: ['name'], widths: { name: 150 } });
    await settle(SAVE_DELAY_MS);
    expect(backend.swaps).toHaveLength(1);
    expect(store.snapshot('a').layout).toEqual({ order: ['name'], widths: { name: 400 } });
  });

  it('starts again after it was disposed, showing what it read and not waiting for the host to answer once more', () => {
    const { backend, page, store } = ready();
    store.dispose();
    expect(backend.followers()).toBe(0);
    store.activate();
    expect(backend.followers()).toBe(1);
    expect(page.followers()).toBe(1);
    expect(store.waiting()).toBe(false);
    expect(store.snapshot('a')).toEqual({ layout: A_LAYOUT, writable: true });
  });

  it('writes what it owes and lets go of the host and the page when it is disposed', async () => {
    const { backend, page, store } = ready();
    store.writer('a')({ order: ['name'] });
    store.dispose();
    await settle();
    expect(backend.swaps).toHaveLength(1);
    expect(backend.followers()).toBe(0);
    expect(page.followers()).toBe(0);
  });
});

describe('a window\'s stores', () => {
  it('makes the store of a plugin when it is first asked for, once, and starts reading it only when the plugin activates', () => {
    const made = new Map<string, ReturnType<typeof fakeBackend>>();
    const backend = vi.fn((plugin: string) => {
      const one = fakeBackend(DOC);
      made.set(plugin, one);
      return one;
    });
    const layouts = createColumnLayouts({ backend, lifecycle: lifecycle(), report: vi.fn() });
    const store = layouts.of('acme');
    expect(layouts.of('acme')).toBe(store);
    expect(backend).toHaveBeenCalledTimes(1);
    expect(made.get('acme')?.followers()).toBe(0);
    layouts.activate('acme');
    layouts.activate('acme');
    expect(made.get('acme')?.followers()).toBe(1);
    expect(store.waiting()).toBe(true);
    expect(layouts.of('other')).not.toBe(store);
    expect(backend).toHaveBeenCalledTimes(2);
    expect(made.get('other')?.followers()).toBe(0);
  });

  it('disposes every store it made: what each owes is written and each lets go of the host', async () => {
    const backends = new Map<string, ReturnType<typeof fakeBackend>>();
    const layouts = createColumnLayouts({
      backend: (plugin) => {
        const one = fakeBackend(DOC);
        backends.set(plugin, one);
        return one;
      },
      lifecycle: lifecycle(),
      report: vi.fn(),
    });
    for (const plugin of ['one', 'two']) {
      layouts.activate(plugin);
      backends.get(plugin)?.answer();
      layouts.of(plugin).writer('a')({ order: ['name'] });
    }

    layouts.dispose();
    await settle();
    expect([...backends.values()].map((backend) => backend.swaps.length)).toEqual([1, 1]);
    expect([...backends.values()].map((backend) => backend.followers())).toEqual([0, 0]);
  });
});
