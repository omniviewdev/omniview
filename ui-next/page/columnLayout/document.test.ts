import { describe, expect, it } from 'vitest';
import { fitsLimit, layoutOf, LAYOUT_LIMIT, listOf, MAX_COLUMNS, readDocument, sameList, writeDocument, type StoredColumn, type StoredList } from './document';

// What the host keeps of a person's column choices is text a person, an older build or a newer one wrote: it is read for each column, and a column that is not one is dropped alone.

const doc = (lists: unknown) => ({ version: 1, lists });
const list = (...columns: StoredColumn[]): StoredList => ({ columns });

describe('readDocument', () => {
  it('reads nothing stored as no lists, written as the first write', () => {
    expect(readDocument(undefined)).toEqual({ lists: new Map(), foreign: false, dropped: 0 });
  });

  it('reads the columns of each scope in document order: the id, hidden only when it is true, and the width', () => {
    const read = readDocument(doc({
      'type:acme/res:/widgets': { columns: [{ id: 'name' }, { id: 'age', hidden: true }, { id: 'status', width: 140 }, { id: 'node', hidden: true, width: 90 }] },
      'page:gadgets': { columns: [{ id: 'name' }] },
    }));
    expect(read.foreign).toBe(false);
    expect(read.dropped).toBe(0);
    expect([...read.lists.keys()]).toEqual(['type:acme/res:/widgets', 'page:gadgets']);
    expect(read.lists.get('type:acme/res:/widgets')).toEqual(list({ id: 'name' }, { id: 'age', hidden: true }, { id: 'status', width: 140 }, { id: 'node', hidden: true, width: 90 }));
  });

  it('drops a column that is not an id with its members, and counts it: a number, an empty or an over-long id, a repeated id', () => {
    const read = readDocument(doc({
      list: { columns: [{ id: 'name' }, { id: 7 }, { id: '' }, { id: 'x'.repeat(257) }, { id: 'name', width: 90 }, 'age', null, { id: 'status' }] },
    }));
    expect(read.lists.get('list')).toEqual(list({ id: 'name' }, { id: 'status' }));
    expect(read.dropped).toBe(6);
  });

  it('keeps hidden for the value true only, and a width only when it is a finite positive number, rounded', () => {
    const read = readDocument(doc({
      list: { columns: [
        { id: 'a', hidden: 'yes', width: 'wide' },
        { id: 'b', hidden: false, width: -4 },
        { id: 'c', width: 0 },
        { id: 'd', width: Number.NaN },
        { id: 'e', width: 120.6 },
        { id: 'f', width: 0.4 },
        { id: 'g', width: 1e9 },
        { id: 'h', hidden: true, width: null },
      ] },
    }));
    expect(read.lists.get('list')).toEqual(list(
      { id: 'a' }, { id: 'b' }, { id: 'c' }, { id: 'd' }, { id: 'e', width: 121 }, { id: 'f' }, { id: 'g', width: 8192 }, { id: 'h', hidden: true },
    ));
  });

  it('reads a list that holds no readable column as no list, and counts the part that is not a list', () => {
    const read = readDocument(doc({ none: { columns: [] }, bad: { columns: 'name' }, worse: 4, ok: { columns: [{ id: 'name' }] } }));
    expect([...read.lists.keys()]).toEqual(['ok']);
    expect(read.dropped).toBe(2);
  });

  it('reads a document of another version as foreign, and reads nothing of it: it is what a newer build wrote', () => {
    const read = readDocument({ version: 2, lists: { list: { columns: [{ id: 'name' }] } } });
    expect(read).toEqual({ lists: new Map(), foreign: true, dropped: 0 });
  });

  it('reads what is not a document of this build as no lists that the first write replaces: a text, a list, a null, an object with no version', () => {
    for (const value of ['text', ['a'], null, 4, { lists: {} }]) {
      expect(readDocument(value)).toEqual({ lists: new Map(), foreign: false, dropped: 1 });
    }
  });
});

describe('layoutOf and listOf', () => {
  it('gives the kit table the order of the columns in the document, the hidden ones and the widths, and leaves out what nothing says', () => {
    expect(layoutOf(list({ id: 'name' }, { id: 'age', hidden: true }, { id: 'status', width: 140 }))).toEqual({ order: ['name', 'age', 'status'], hidden: ['age'], widths: { status: 140 } });
    expect(layoutOf(list({ id: 'name' }, { id: 'age' }))).toEqual({ order: ['name', 'age'] });
    expect(layoutOf(undefined)).toBeUndefined();
  });

  it('stores a layout as its order, with the hidden and the sized columns where they are in it', () => {
    expect(listOf({ order: ['name', 'age', 'status'], hidden: ['age'], widths: { status: 140.2 } })).toEqual(list({ id: 'name' }, { id: 'age', hidden: true }, { id: 'status', width: 140 }));
  });

  it('puts a column that is only hidden, or only sized, after the ones that were seen: it was seen too', () => {
    expect(listOf({ order: ['name'], hidden: ['age'], widths: { status: 90 } })).toEqual(list({ id: 'name' }, { id: 'age', hidden: true }, { id: 'status', width: 90 }));
    expect(listOf({ widths: { status: 90 } })).toEqual(list({ id: 'status', width: 90 }));
  });

  it('keeps a repeated id once, drops what is not an id and what is not a width', () => {
    expect(listOf({ order: ['name', 'name', '', 'x'.repeat(257)], widths: { name: -3 } })).toEqual(list({ id: 'name' }));
  });

  it('stores a layout that says nothing as no list: the scope leaves the document', () => {
    expect(listOf({})).toBeUndefined();
    expect(listOf({ order: [], hidden: [], widths: {} })).toBeUndefined();
  });

  it('is what readDocument reads back, for every layout it makes', () => {
    const layout = { order: ['name', 'age', 'status'], hidden: ['age'], widths: { name: 200, status: 140 } };
    const stored = listOf(layout);
    expect(layoutOf(readDocument(doc({ list: stored })).lists.get('list'))).toEqual(layout);
  });
});

describe('sameList', () => {
  it('is true for the same columns in the same order alike in hidden and width, and for no list on both sides', () => {
    expect(sameList(list({ id: 'a' }, { id: 'b', hidden: true, width: 90 }), list({ id: 'a' }, { id: 'b', hidden: true, width: 90 }))).toBe(true);
    expect(sameList(undefined, undefined)).toBe(true);
  });

  it('is false when the order, a hidden mark or a width differs, or one side has no list', () => {
    expect(sameList(list({ id: 'a' }, { id: 'b' }), list({ id: 'b' }, { id: 'a' }))).toBe(false);
    expect(sameList(list({ id: 'a' }), list({ id: 'a', hidden: true }))).toBe(false);
    expect(sameList(list({ id: 'a', width: 90 }), list({ id: 'a', width: 91 }))).toBe(false);
    expect(sameList(list({ id: 'a' }), undefined)).toBe(false);
    expect(sameList(list({ id: 'a' }), list({ id: 'a' }, { id: 'b' }))).toBe(false);
  });
});

describe('writeDocument', () => {
  it('sets the lists that changed, takes out the ones that are null, and writes every other list as it was read, those it could not read too', () => {
    const stored = {
      version: 1,
      lists: { keep: { columns: [{ id: 'a', pinned: true }] }, odd: 'not a list', gone: { columns: [{ id: 'a' }] }, change: { columns: [{ id: 'a' }] } },
      note: 'left by a later build',
    };
    const next = writeDocument(stored, new Map([['gone', null], ['change', list({ id: 'b', width: 90 })], ['fresh', list({ id: 'c' })]]));
    expect(next).toEqual({
      version: 1,
      lists: { keep: { columns: [{ id: 'a', pinned: true }] }, odd: 'not a list', change: { columns: [{ id: 'b', width: 90 }] }, fresh: { columns: [{ id: 'c' }] } },
      note: 'left by a later build',
    });
  });

  it('starts again over something that is not this document, and does not change what it was given', () => {
    const stored = { version: 1, lists: { a: { columns: [{ id: 'x' }] } } };
    const before = JSON.stringify(stored);
    writeDocument(stored, new Map([['a', null]]));
    expect(JSON.stringify(stored)).toBe(before);
    expect(writeDocument('text', new Map([['a', list({ id: 'x' })]]))).toEqual({ version: 1, lists: { a: { columns: [{ id: 'x' }] } } });
    expect(writeDocument(undefined, new Map())).toEqual({ version: 1, lists: {} });
  });
});

describe('limits', () => {
  it('holds a document to LAYOUT_LIMIT bytes of UTF-8, as the text that is written', () => {
    expect(fitsLimit({ version: 1, lists: { a: { columns: [{ id: 'x' }] } } })).toBe(true);
    const wide = { version: 1, lists: { a: { columns: [{ id: 'é'.repeat(LAYOUT_LIMIT / 2) }] } } };
    expect(JSON.stringify(wide).length).toBeLessThan(LAYOUT_LIMIT);
    expect(fitsLimit(wide)).toBe(false);
  });

  it('reads at most MAX_COLUMNS columns of a list', () => {
    const columns = Array.from({ length: MAX_COLUMNS + 5 }, (_, index) => ({ id: `c${String(index)}` }));
    expect(readDocument(doc({ list: { columns } })).lists.get('list')?.columns).toHaveLength(MAX_COLUMNS);
  });
});
