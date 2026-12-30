import { describe, expect, it } from 'vitest';
import {
  entryFrom,
  entryOf,
  fitsLimit,
  layoutOf,
  LAYOUT_LIMIT,
  listOf,
  MAX_COLUMNS,
  MAX_ID,
  pageKey,
  readDocument,
  sameEntry,
  writeDocument,
  type StoredColumn,
  type StoredList,
} from './document';

// What the host keeps of a person's arrangements is text a person, an older build or a newer one wrote: it is read for each item, and an item that is not one is dropped alone.

const doc = (lists: unknown, more: Record<string, unknown> = {}) => ({
  version: 1,
  lists,
  ...more,
});
const list = (...columns: StoredColumn[]): StoredList => ({ columns });
const NOTHING = {
  lists: new Map(),
  details: new Map(),
  sidebars: new Map(),
  pages: new Map(),
  chrome: undefined,
};

describe('readDocument', () => {
  it('reads nothing stored as nothing, written as the first write', () => {
    expect(readDocument(undefined)).toEqual({ ...NOTHING, foreign: false, dropped: 0 });
  });

  it('reads the columns of each scope in document order: the id, hidden only when it is true, and the width', () => {
    const read = readDocument(
      doc({
        'acme/type:acme/res:/widgets': {
          columns: [
            { id: 'name' },
            { id: 'age', hidden: true },
            { id: 'status', width: 140 },
            { id: 'node', hidden: true, width: 90 },
          ],
        },
        'acme/page:gadgets': { columns: [{ id: 'name' }] },
      }),
    );
    expect(read.foreign).toBe(false);
    expect(read.dropped).toBe(0);
    expect([...read.lists.keys()]).toEqual(['acme/type:acme/res:/widgets', 'acme/page:gadgets']);
    expect(read.lists.get('acme/type:acme/res:/widgets')).toEqual(
      list(
        { id: 'name' },
        { id: 'age', hidden: true },
        { id: 'status', width: 140 },
        { id: 'node', hidden: true, width: 90 },
      ),
    );
  });

  it('reads the tabs and sections of each detail page and the items of the bars, the same way: an id, and hidden when it is true', () => {
    const read = readDocument(
      doc(
        {},
        {
          details: {
            'acme/widgets': {
              tabs: [{ id: 'logs' }, { id: 'events', hidden: true, width: 90 }],
              sections: [{ id: 'labels', hidden: true }],
            },
            'acme/nodes': { sections: [{ id: 'taints' }] },
          },
          chrome: { statusBar: [{ id: 'clock' }, { id: 'sync', hidden: 'yes' }], topBar: [] },
        },
      ),
    );
    expect(read.dropped).toBe(0);
    expect(read.details.get('acme/widgets')).toEqual({
      tabs: [{ id: 'logs' }, { id: 'events', hidden: true }],
      sections: [{ id: 'labels', hidden: true }],
    });
    expect(read.details.get('acme/nodes')).toEqual({ sections: [{ id: 'taints' }] });
    expect(read.chrome).toEqual({ statusBar: [{ id: 'clock' }, { id: 'sync' }] });
  });

  it('drops an item that is not an id with its members, and counts it: a number, an empty or an over-long id, a repeated id', () => {
    const read = readDocument(
      doc(
        {
          list: {
            columns: [
              { id: 'name' },
              { id: 7 },
              { id: '' },
              { id: 'x'.repeat(257) },
              { id: 'name', width: 90 },
              'age',
              null,
              { id: 'status' },
            ],
          },
        },
        { details: { page: { tabs: [{ id: 'a' }, { id: 'a' }, 3] } } },
      ),
    );
    expect(read.lists.get('list')).toEqual(list({ id: 'name' }, { id: 'status' }));
    expect(read.details.get('page')).toEqual({ tabs: [{ id: 'a' }] });
    expect(read.dropped).toBe(8);
  });

  it('keeps hidden for the value true only, and a width only when it is a finite positive number, rounded', () => {
    const read = readDocument(
      doc({
        list: {
          columns: [
            { id: 'a', hidden: 'yes', width: 'wide' },
            { id: 'b', hidden: false, width: -4 },
            { id: 'c', width: 0 },
            { id: 'd', width: Number.NaN },
            { id: 'e', width: 120.6 },
            { id: 'f', width: 0.4 },
            { id: 'g', width: 1e9 },
            { id: 'h', hidden: true, width: null },
          ],
        },
      }),
    );
    expect(read.lists.get('list')).toEqual(
      list(
        { id: 'a' },
        { id: 'b' },
        { id: 'c' },
        { id: 'd' },
        { id: 'e', width: 121 },
        { id: 'f' },
        { id: 'g', width: 8192 },
        { id: 'h', hidden: true },
      ),
    );
  });

  it('reads an entry that holds no readable item as no entry, and counts the part that is not an entry', () => {
    const read = readDocument(
      doc(
        {
          none: { columns: [] },
          bad: { columns: 'name' },
          worse: 4,
          ok: { columns: [{ id: 'name' }] },
        },
        { details: { empty: {}, odd: 'text' }, chrome: 'text' },
      ),
    );
    expect([...read.lists.keys()]).toEqual(['ok']);
    expect(read.details.size).toBe(0);
    expect(read.chrome).toBeUndefined();
    expect(read.dropped).toBe(4);
  });

  it('drops a name that is empty or longer than an owner, a slash and a scope can be', () => {
    const named = (name: string): [string, unknown] => [name, { columns: [{ id: 'a' }] }];
    const read = readDocument(
      doc(Object.fromEntries([named(''), named('x'.repeat(1230)), named('x'.repeat(1229))])),
    );
    expect([...read.lists.keys()]).toEqual(['x'.repeat(1229)]);
    expect(read.dropped).toBe(2);
  });

  it('reads a document of another version as foreign, and reads nothing of it: it is what a newer build wrote', () => {
    const read = readDocument({ version: 2, lists: { list: { columns: [{ id: 'name' }] } } });
    expect(read).toEqual({ ...NOTHING, foreign: true, dropped: 0 });
  });

  it('reads what is not a document of this build as nothing that the first write replaces: a text, a list, a null, an object with no version', () => {
    for (const value of ['text', ['a'], null, 4, { lists: {} }]) {
      expect(readDocument(value)).toEqual({ ...NOTHING, foreign: false, dropped: 1 });
    }
  });

  it('finds an entry by the key the store files it under', () => {
    const read = readDocument(
      doc(
        { a: { columns: [{ id: 'x' }] } },
        { details: { a: { tabs: [{ id: 'y' }] } }, chrome: { topBar: [{ id: 'z' }] } },
      ),
    );
    expect(entryOf(read, 'lists/a')).toEqual(list({ id: 'x' }));
    expect(entryOf(read, 'details/a')).toEqual({ tabs: [{ id: 'y' }] });
    expect(entryOf(read, 'chrome')).toEqual({ topBar: [{ id: 'z' }] });
    expect(entryOf(read, 'lists/b')).toBeUndefined();
  });
});

describe('layoutOf and listOf', () => {
  it('gives the kit table the order of the columns in the document, the hidden ones and the widths, and leaves out what nothing says', () => {
    expect(
      layoutOf(list({ id: 'name' }, { id: 'age', hidden: true }, { id: 'status', width: 140 })),
    ).toEqual({ order: ['name', 'age', 'status'], hidden: ['age'], widths: { status: 140 } });
    expect(layoutOf(list({ id: 'name' }, { id: 'age' }))).toEqual({ order: ['name', 'age'] });
    expect(layoutOf(undefined)).toBeUndefined();
  });

  it('stores a layout as its order, with the hidden and the sized columns where they are in it', () => {
    expect(
      listOf({ order: ['name', 'age', 'status'], hidden: ['age'], widths: { status: 140.2 } }),
    ).toEqual(list({ id: 'name' }, { id: 'age', hidden: true }, { id: 'status', width: 140 }));
  });

  it('puts a column that is only hidden, or only sized, after the ones that were seen: it was seen too', () => {
    expect(listOf({ order: ['name'], hidden: ['age'], widths: { status: 90 } })).toEqual(
      list({ id: 'name' }, { id: 'age', hidden: true }, { id: 'status', width: 90 }),
    );
    expect(listOf({ widths: { status: 90 } })).toEqual(list({ id: 'status', width: 90 }));
  });

  it('keeps a repeated id once, drops what is not an id and what is not a width', () => {
    expect(listOf({ order: ['name', 'name', '', 'x'.repeat(257)], widths: { name: -3 } })).toEqual(
      list({ id: 'name' }),
    );
  });

  it('stores a layout that says nothing as no list: the scope leaves the document', () => {
    expect(listOf({})).toBeUndefined();
    expect(listOf({ order: [], hidden: [], widths: {} })).toBeUndefined();
  });

  it('is what readDocument reads back, for every layout it makes', () => {
    const layout = {
      order: ['name', 'age', 'status'],
      hidden: ['age'],
      widths: { name: 200, status: 140 },
    };
    const stored = listOf(layout);
    expect(layoutOf(readDocument(doc({ list: stored })).lists.get('list'))).toEqual(layout);
  });
});

describe('entryFrom', () => {
  it('stores the groups a person arranged as items, with no group that has none, and nothing for a person who arranged nothing', () => {
    expect(
      entryFrom({
        tabs: [{ id: 'logs' }, { id: 'events', hidden: true }, { id: 'logs' }, { id: '' }],
        sections: [],
      }),
    ).toEqual({ tabs: [{ id: 'logs' }, { id: 'events', hidden: true }] });
    expect(entryFrom({ tabs: [], sections: [] })).toBeUndefined();
  });
});

describe('sameEntry', () => {
  it('is true for the same items in the same order alike in hidden and width, and for no entry on both sides', () => {
    expect(
      sameEntry(
        list({ id: 'a' }, { id: 'b', hidden: true, width: 90 }),
        list({ id: 'a' }, { id: 'b', hidden: true, width: 90 }),
      ),
    ).toBe(true);
    expect(sameEntry(undefined, undefined)).toBe(true);
    expect(sameEntry({ tabs: [{ id: 'a' }] }, { tabs: [{ id: 'a' }], sections: [] })).toBe(true);
  });

  it('is false when the order, a hidden mark, a width or a group differs, or one side has no entry', () => {
    expect(sameEntry(list({ id: 'a' }, { id: 'b' }), list({ id: 'b' }, { id: 'a' }))).toBe(false);
    expect(sameEntry(list({ id: 'a' }), list({ id: 'a', hidden: true }))).toBe(false);
    expect(sameEntry(list({ id: 'a', width: 90 }), list({ id: 'a', width: 91 }))).toBe(false);
    expect(sameEntry(list({ id: 'a' }), undefined)).toBe(false);
    expect(sameEntry(list({ id: 'a' }), list({ id: 'a' }, { id: 'b' }))).toBe(false);
    expect(sameEntry({ tabs: [{ id: 'a' }] }, { sections: [{ id: 'a' }] })).toBe(false);
  });
});

describe('writeDocument', () => {
  it('sets the entries that changed, takes out the ones that are null, and writes every other entry as it was read, those it could not read too', () => {
    const stored = {
      version: 1,
      revision: 4,
      lists: {
        keep: { columns: [{ id: 'a', pinned: true }] },
        odd: 'not a list',
        gone: { columns: [{ id: 'a' }] },
        change: { columns: [{ id: 'a' }], panelsOpen: true },
      },
      note: 'left by a later build',
    };
    const next = writeDocument(
      stored,
      new Map([
        ['lists/gone', null],
        ['lists/change', list({ id: 'b', width: 90 })],
        ['lists/fresh', list({ id: 'c' })],
      ]),
    );
    expect(next).toEqual({
      version: 1,
      revision: 4,
      lists: {
        keep: { columns: [{ id: 'a', pinned: true }] },
        odd: 'not a list',
        change: { columns: [{ id: 'b', width: 90 }], panelsOpen: true },
        fresh: { columns: [{ id: 'c' }] },
      },
      note: 'left by a later build',
    });
  });

  it('sets the detail pages and the bars, and leaves their members alone when it writes none', () => {
    const stored = {
      version: 1,
      lists: {},
      details: { page: { tabs: [{ id: 'a' }], sections: [{ id: 's' }], extra: 1 } },
      chrome: { statusBar: [{ id: 'x' }], topBar: [{ id: 'y' }], extra: 2 },
    };
    expect(writeDocument(stored, new Map())).toEqual(stored);
    const next = writeDocument(
      stored,
      new Map([
        ['details/page', { tabs: [{ id: 'b' }] }],
        ['details/other', { sections: [{ id: 't', hidden: true }] }],
        ['chrome', { statusBar: [{ id: 'z' }] }],
      ]),
    );
    expect(next).toEqual({
      version: 1,
      lists: {},
      details: {
        page: { tabs: [{ id: 'b' }], extra: 1 },
        other: { sections: [{ id: 't', hidden: true }] },
      },
      chrome: { statusBar: [{ id: 'z' }], extra: 2 },
    });
    expect(
      writeDocument(
        stored,
        new Map([
          ['chrome', null],
          ['details/page', null],
        ]),
      ),
    ).toEqual({ version: 1, lists: {}, details: {}, chrome: {} });
  });

  it('starts again over something that is not this document, and does not change what it was given', () => {
    const stored = { version: 1, lists: { a: { columns: [{ id: 'x' }] } } };
    const before = JSON.stringify(stored);
    writeDocument(stored, new Map([['lists/a', null]]));
    expect(JSON.stringify(stored)).toBe(before);
    expect(writeDocument('text', new Map([['lists/a', list({ id: 'x' })]]))).toEqual({
      version: 1,
      lists: { a: { columns: [{ id: 'x' }] } },
    });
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

  it('reads at most MAX_COLUMNS items of a group', () => {
    const columns = Array.from({ length: MAX_COLUMNS + 5 }, (_, index) => ({
      id: `c${String(index)}`,
    }));
    expect(readDocument(doc({ list: { columns } })).lists.get('list')?.columns).toHaveLength(
      MAX_COLUMNS,
    );
  });
});

describe('the layouts of pages', () => {
  it("reads a page's choice and drops alone what is no id", () => {
    const read = readDocument({
      version: 1,
      pages: {
        'host/widgets': { layout: 'table', later: true },
        'host/empty': { layout: '' },
        'host/number': { layout: 3 },
        'host/text': 'table',
        'host/long': { layout: 'x'.repeat(MAX_ID + 1) },
      },
    });
    expect([...read.pages]).toEqual([['host/widgets', { layout: [{ id: 'table' }] }]]);
    expect(read.dropped).toBe(4);
  });

  it('takes a choice back by taking its entry out, and keeps the others', () => {
    const stored = {
      version: 1,
      pages: { 'host/widgets': { layout: 'table' }, 'host/gadgets': { layout: 'list' } },
      lists: {},
    };
    expect(writeDocument(stored, new Map([[pageKey('host/widgets'), null]])).pages).toEqual({
      'host/gadgets': { layout: 'list' },
    });
  });
});

describe('the row buttons of a list', () => {
  it('are stored beside the columns and read back in their order, with or without columns', () => {
    for (const layout of [
      { order: ['name'], rowButtons: ['page:logs', 'action:restart'] },
      { rowButtons: ['page:logs'] },
    ]) {
      expect(layoutOf(listOf(layout))).toEqual(layout);
    }
  });
});
