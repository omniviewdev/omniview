import { describe, expect, it } from 'vitest';
import { createMatcher, type Matcher } from '../Highlight';
import {
  admit,
  carryIds,
  cellsOf,
  CLIP_AT,
  CLIP_MARK,
  clipText,
  columnsOf,
  flattenRows,
  hasKids,
  jsonString,
  kidsOf,
  labelOf,
  leafLine,
  lineText,
  markLimited,
  MAX_COLUMNS,
  MAX_MARKS,
  OBJECT_TREE_BUDGETS,
  openToDepth,
  pathOf,
  pointerOf,
  rootsOf,
  searchOf,
  summaryText,
  typeText,
  valueText,
  viewOf,
  type Describe,
  type Found,
  type ObjectEntry,
  type ObjectField,
  type ObjectPath,
  type ObjectTreeBudgets,
  type Snapshot,
  type View,
} from './model';

const matcher = (query: string): Matcher => createMatcher(query) as Matcher;
const ids = (rows: ReadonlyArray<{ readonly node: ObjectEntry }>) =>
  rows.map((row) => pointerOf(pathOf(row.node)));
const SMALL: ObjectTreeBudgets = { nodes: 40, depth: 8, text: 200 };

type Tree = {
  readonly snapshot: Snapshot;
  readonly view: View;
  readonly roots: readonly ObjectEntry[];
};

/** The roots and view of a value, as the part makes them. */
function tree(value: unknown, describe?: Describe, budgets?: ObjectTreeBudgets): Tree {
  const snapshot = admit(value, budgets);
  const view = viewOf(describe, 'v');
  return { snapshot, view, roots: rootsOf(snapshot, view) };
}

/** The entry at a pointer. */
function at(snapshot: Snapshot, pointer: string): ObjectEntry {
  const found = snapshot.entries.find(
    (entry) => pointerOf(pathOf(entry)) === pointer && entry.kind !== 'more',
  );
  if (found === undefined) {
    throw new Error(`no entry at ${pointer}`);
  }

  return found;
}

describe('pointers', () => {
  it('writes a path as a JSON Pointer, escaping ~ and / in a name', () => {
    expect(pointerOf([])).toBe('');
    expect(pointerOf(['a', 0, 'b/c', 'd~e'])).toBe('/a/0/b~1c/d~0e');
  });

  it("makes an entry's path from its parents, so that a name with a slash is not a second level", () => {
    const { roots, view } = tree({ 'a/b': { c: 1 }, a: { b: 2 } });
    expect(ids(flattenRows(roots, openToDepth(roots, view, 5), view))).toEqual([
      '/a~1b',
      '/a~1b/c',
      '/a',
      '/a/b',
    ]);
  });
});

describe('text', () => {
  it('cuts a long text with the mark and keeps a short one whole, never between the two halves of a character', () => {
    expect(clipText('short')).toBe('short');
    expect(clipText('x'.repeat(CLIP_AT + 40))).toBe(`${'x'.repeat(CLIP_AT)}${CLIP_MARK}`);
    expect(clipText(`${'x'.repeat(CLIP_AT - 1)}😀tail`)).toBe(
      `${'x'.repeat(CLIP_AT - 1)}${CLIP_MARK}`,
    );
  });

  it('draws a line break as an arrow, and a control or bidi formatting character as its escape', () => {
    expect(lineText('a \n\r\n b')).toBe('a ↵ b');
    expect(lineText('a\u2028b')).toBe('a ↵ b');
    expect(lineText('x\u202Ey\u2066z\u0007')).toBe(String.raw`x\u202Ey\u2066z\u0007`);
    expect(lineText('a\tb')).toBe(String.raw`a\tb`);
  });

  it("cuts a text it did not look at all of, white space and all, at the line's length", () => {
    const line = lineText(`a${' '.repeat(100_000)}\nb`);
    expect(line).toBe(`a${' '.repeat(CLIP_AT - 1)}${CLIP_MARK}`);
  });

  it('draws an empty string as two quotes, so that it is not mistaken for an absent value', () => {
    const { snapshot } = tree({ empty: '' });
    expect(leafLine(at(snapshot, '/empty'))).toEqual({ line: '""', cut: false });
  });

  it('writes a JSON string itself: quotes, backslashes, controls and a lone half of a character escaped', () => {
    expect(jsonString('a"b\\c\n\u0001')).toBe(String.raw`"a\"b\\c\n\u0001"`);
    expect(jsonString('😀')).toBe('"😀"');
    expect(jsonString('\uD800x')).toBe(String.raw`"\ud800x"`);
  });

  it('copies the whole of a value: a string as itself, a group as indented JSON with the elements an array has', () => {
    const long = 'y'.repeat(CLIP_AT * 3);
    const { snapshot } = tree({ long, group: { a: [1, , 3], b: {} } });
    expect(valueText(at(snapshot, '/long'))).toBe(long);
    expect(valueText(at(snapshot, '/group'))).toBe(
      '{\n  "a": [\n    1,\n    3\n  ],\n  "b": {}\n}',
    );
  });

  it('counts what a group holds', () => {
    const { snapshot } = tree({ none: [], one: [1], two: { a: 1, b: 2 }, single: { a: 1 } });
    expect(
      ['/none', '/one', '/two', '/single'].map((pointer) => summaryText(at(snapshot, pointer))),
    ).toEqual(['0 items', '1 item', '2 fields', '1 field']);
  });

  it('says a field\'s type words, with "enum" where it has choices', () => {
    expect(typeText(undefined)).toBeUndefined();
    expect(typeText({ description: 'only words' })).toBeUndefined();
    expect(typeText({ type: ['string', 'null'] })).toBe('string | null');
    expect(typeText({ type: 'string', enum: ['a'] })).toBe('string enum');
  });

  it('marks at most so many matches in a text', () => {
    expect(markLimited(matcher('e')).ranges('e'.repeat(MAX_MARKS * 4))).toHaveLength(MAX_MARKS);
  });
});

describe('admission', () => {
  it('makes a member that holds a group above it a circular leaf', () => {
    const loop: Record<string, unknown> = { name: 'loop' };
    loop.self = loop;
    loop.list = [loop, { up: loop }];
    const { snapshot } = tree(loop);
    expect(['/self', '/list/0', '/list/1/up'].map((pointer) => at(snapshot, pointer).kind)).toEqual(
      ['circular', 'circular', 'circular'],
    );
  });

  it('reads a group held twice in two places, as two groups, within the node budget', () => {
    let shared: Record<string, unknown> = { leaf: 1 };
    for (let level = 0; level < 30; level += 1) {
      shared = { a: shared, b: shared };
    }

    const { snapshot } = tree(shared, undefined, { ...SMALL, depth: 64 });
    const read = snapshot.entries.filter((entry) => entry.kind !== 'more');
    expect(read.length).toBeLessThanOrEqual(SMALL.nodes + 1);
    expect(at(snapshot, '/a').kind).toBe('object');
    expect(at(snapshot, '/b').kind).toBe('object');
    expect(snapshot.entries.some((entry) => entry.kind === 'more')).toBe(true);
  });

  it('stops reading once the budget is spent: an object held many times is listed once, and no group after it is listed', () => {
    let listed = 0;
    let described = 0;
    const members: Record<string, unknown> = { k0: 0, k1: 1, k2: 2, k3: 3, k4: 4 };
    const shared = new Proxy(members, {
      ownKeys: (target) => {
        listed += 1;
        return Reflect.ownKeys(target);
      },
      getOwnPropertyDescriptor: (target, key) => {
        described += 1;
        return Reflect.getOwnPropertyDescriptor(target, key);
      },
    });
    const { snapshot } = tree(
      { a: shared, b: shared, many: Array.from({ length: 1000 }, () => shared) },
      undefined,
      SMALL,
    );
    expect(listed).toBe(1);
    expect(described).toBeLessThanOrEqual(SMALL.nodes);
    expect(at(snapshot, '/b').kids?.map((kid) => kid.segment)).toEqual([
      'k0',
      'k1',
      'k2',
      'k3',
      'k4',
    ]);
    const unread = at(snapshot, '/many/0');
    expect(unread.size).toBeUndefined();
    expect(summaryText(unread)).toBe('not read');
    expect(unread.kids?.map((kid) => kid.text)).toEqual(['[not shown]']);
  });

  it('never walks a prototype chain: a Proxy that is its own prototype is read as an object', () => {
    let walked = 0;
    const looping: Record<string, unknown> = new Proxy(
      { a: 1 },
      {
        getPrototypeOf: () => {
          walked += 1;
          if (walked > 1000) {
            throw new Error('walked the chain');
          }

          return looping;
        },
      },
    );
    const { snapshot } = tree({ looping });
    expect(at(snapshot, '/looping').kind).toBe('object');
    expect(at(snapshot, '/looping/a').text).toBe('1');
    expect(walked).toBe(0);
  });

  it('keeps a scalar that is not a string whole or not at all, and copies valid JSON that says what it left out', () => {
    const { snapshot } = tree({ s: 'xy', n: 12_345, b: true }, undefined, { ...SMALL, text: 6 });
    expect(leafLine(at(snapshot, '/n')).line).toBe('[not shown: 5 characters]');
    expect(at(snapshot, '/b').kind).not.toBe('boolean');
    expect(JSON.parse(valueText(snapshot.top))).toEqual({
      s: 'xy',
      n: '[not shown: 5 characters]',
      b: '[not shown: 4 characters]',
    });
  });

  it('reads a value deeper than the depth budget level by level, and does not read under the last level', () => {
    let deep: Record<string, unknown> = { end: true };
    for (let level = 0; level < 10_000; level += 1) {
      deep = { down: deep };
    }

    const { snapshot } = tree(deep, undefined, SMALL);
    const last = at(snapshot, `/${Array.from({ length: SMALL.depth }, () => 'down').join('/')}`);
    expect(last.kind).toBe('object');
    expect(last.size).toBeUndefined();
    expect(last.kids?.map((kid) => [kid.kind, kid.text])).toEqual([['more', '[not shown]']]);
  });

  it('reads the elements an array has, wherever they are, and says its length', () => {
    const sparse: unknown[] = [];
    sparse.length = 4_294_967_295;
    sparse[1] = 'one';
    sparse[4_294_967_000] = 'far';
    const { snapshot } = tree({ sparse }, undefined, SMALL);
    const array = at(snapshot, '/sparse');
    expect(array.kids?.map((kid) => [kid.segment, kid.text])).toEqual([
      [1, 'one'],
      [4_294_967_000, 'far'],
    ]);
    expect(summaryText(array)).toBe('4294967295 items');
  });

  it('keeps names and leaf texts up to the text budget: a string past it keeps its start and says how much it lost', () => {
    const { snapshot } = tree({ a: 'x'.repeat(150), b: 'y'.repeat(100) }, undefined, SMALL);
    const b = at(snapshot, '/b');
    expect(b.text).toBe('y'.repeat(SMALL.text - 150 - 2));
    expect(b.omitted).toBe(100 - b.text.length);
    expect(valueText(b)).toBe(
      `${b.text}${CLIP_MARK}[not shown: ${String(b.omitted)} more characters]`,
    );
    expect(leafLine(b).cut).toBe(true);
  });

  it('never runs a getter, a toJSON or an inherited member', () => {
    let ran = 0;
    const proto = { inherited: 'not own' };
    const value = Object.create(proto, {
      get: { enumerable: true, get: () => (ran += 1) },
      hidden: { enumerable: false, value: 'not enumerable' },
      toJSON: {
        enumerable: true,
        value: function toJSON() {
          ran += 1;
        },
      },
    }) as Record<string, unknown>;
    const { snapshot } = tree({ value });
    expect(at(snapshot, '/value').kids?.map((kid) => [kid.segment, kid.kind])).toEqual([
      ['get', 'accessor'],
      ['toJSON', 'function'],
    ]);
    expect(valueText(at(snapshot, '/value'))).toBe(
      '{\n  "get": "[accessor]",\n  "toJSON": "ƒ toJSON()"\n}',
    );
    expect(ran).toBe(0);
  });

  it('makes a member whose Proxy trap throws an unreadable leaf, and reads the members beside it', () => {
    const throws = () => {
      throw new Error('trap');
    };

    const { snapshot } = tree({
      keys: new Proxy({}, { ownKeys: throws }),
      member: new Proxy({ a: 1 }, { getOwnPropertyDescriptor: throws }),
      proto: new Proxy({}, { getPrototypeOf: throws }),
      fine: 1,
    });
    expect(at(snapshot, '/keys').kind).toBe('unreadable');
    expect(at(snapshot, '/member/a').kind).toBe('unreadable');
    expect(at(snapshot, '/proto').kind).toBe('object');
    expect(at(snapshot, '/fine').text).toBe('1');
  });

  it("keeps nothing of the caller's value: the snapshot is the same after the value changes", () => {
    const value = { a: { b: 1 } };
    const { snapshot } = tree(value);
    value.a.b = 2;
    expect(at(snapshot, '/a/b').text).toBe('1');
  });
});

describe('rows', () => {
  const value = { a: { b: { c: 1 } }, d: [10, 20], e: 'x' };

  it('draws the members of a root object, and opens a group only when it is in the open set', () => {
    const { roots, view, snapshot } = tree(value);
    expect(ids(flattenRows(roots, new Set(), view))).toEqual(['/a', '/d', '/e']);
    expect(
      ids(flattenRows(roots, new Set([at(snapshot, '/a').id, at(snapshot, '/d').id]), view)),
    ).toEqual(['/a', '/a/b', '/d', '/d/0', '/d/1', '/e']);
  });

  it("says each row's level, set and place in it, and whether it opens", () => {
    const { roots, view, snapshot } = tree(value);
    const rows = flattenRows(roots, new Set([at(snapshot, '/a').id]), view);
    expect(
      rows.map((row) => [
        pointerOf(pathOf(row.node)),
        row.level,
        row.position,
        row.setSize,
        row.expandable,
        row.expanded,
      ]),
    ).toEqual([
      ['/a', 1, 1, 3, true, true],
      ['/a/b', 2, 1, 1, true, false],
      ['/d', 1, 2, 3, true, false],
      ['/e', 1, 3, 3, false, false],
    ]);
  });

  it('keeps the same entry for a row from one pass to the next, so that a row can tell nothing changed', () => {
    const { roots, view, snapshot } = tree(value);
    const first = flattenRows(roots, new Set([at(snapshot, '/a').id]), view);
    const second = flattenRows(
      roots,
      new Set([at(snapshot, '/a').id, at(snapshot, '/d').id]),
      view,
    );
    expect(second[1]?.node).toBe(first[1]?.node);
  });

  it('opens the groups down to a depth', () => {
    const { roots, view, snapshot } = tree(value);
    const pointers = (open: ReadonlySet<string>) =>
      [...open].map((id) => pointerOf(pathOf(snapshot.entries[Number(id)]!))).sort();
    expect(pointers(openToDepth(roots, view, 0))).toEqual([]);
    expect(pointers(openToDepth(roots, view, 1))).toEqual(['/a', '/d']);
    expect(pointers(openToDepth(roots, view, 2))).toEqual(['/a', '/a/b', '/d']);
  });

  it('draws a value that is no group as one row, and an empty group as a row that does not open', () => {
    const scalar = tree('text');
    expect(ids(flattenRows(scalar.roots, new Set(), scalar.view))).toEqual(['']);
    const empty = tree({ a: {}, b: [] });
    expect(
      flattenRows(empty.roots, new Set(empty.roots.map((root) => root.id)), empty.view).every(
        (row) => !row.expandable,
      ),
    ).toBe(true);
    expect(hasKids(empty.view, empty.roots[0]!)).toBe(false);
  });

  it('keeps the groups open at the paths that are still there when the value changes', () => {
    const before = tree(value);
    const after = tree({ a: { b: { c: 2 } }, d: { now: 'an object' }, e: 'x' });
    const open = new Set(['/a', '/a/b', '/d'].map((pointer) => at(before.snapshot, pointer).id));
    expect(
      [...carryIds(open, before.snapshot, after.snapshot)]
        .map((id) => pointerOf(pathOf(after.snapshot.entries[Number(id)]!)))
        .sort(),
    ).toEqual(['/a', '/a/b']);
  });
});

describe('tables', () => {
  const lines = [
    { sku: 'a', quantity: 1, notes: { gift: true }, price: 2 },
    { sku: 'b', quantity: 2, price: 3 },
  ];
  const field = (path: ObjectPath): ObjectField | undefined =>
    path.length === 1 && path[0] === 'lines' ? { listKeys: ['sku'] } : undefined;

  it('takes the list keys first, then every member that is no group wherever it is present, in the order met', () => {
    const { snapshot, view } = tree({ lines }, field);
    expect(columnsOf(view, at(snapshot, '/lines'))).toEqual(['sku', 'quantity', 'price']);
  });

  it('works out the columns when the rows are first drawn, not while the array is closed', () => {
    const { snapshot, view, roots } = tree({ lines }, field);
    flattenRows(roots, new Set(), view);
    expect(view.columns.has(at(snapshot, '/lines'))).toBe(false);
    flattenRows(roots, new Set([at(snapshot, '/lines').id]), view);
    expect(view.columns.has(at(snapshot, '/lines'))).toBe(true);
  });

  it('is no table without list keys, with an element that is not an object, or with no element', () => {
    const columns = (value: unknown, describe: Describe) => {
      const made = tree({ lines: value }, describe);
      return columnsOf(made.view, at(made.snapshot, '/lines'));
    };

    expect(columns(lines, undefined)).toBeUndefined();
    expect(columns(lines, () => ({ listKeys: [] }))).toBeUndefined();
    expect(columns([{ sku: 'a' }, 'x'], field)).toBeUndefined();
    expect(columns([], field)).toBeUndefined();
  });

  it('stops at the most columns, and the members left over open under the row', () => {
    const wide = [{ id: 1, a: 1, b: 2, c: 3, d: 4, e: 5, f: 6, g: 7 }];
    const { snapshot, view } = tree({ lines: wide }, (path) =>
      path.length === 1 ? { listKeys: ['id'] } : undefined,
    );
    expect(columnsOf(view, at(snapshot, '/lines'))).toHaveLength(MAX_COLUMNS);
    expect(kidsOf(view, at(snapshot, '/lines/0')).map((kid) => kid.segment)).toEqual(['f', 'g']);
  });

  it('names a row by its list keys and gives it a cell for each column: its own member, or none', () => {
    const { snapshot, view, roots } = tree(
      { lines: [{ sku: 'a', quantity: 1 }, { sku: 'b' }] },
      field,
    );
    const rows = flattenRows(roots, new Set([at(snapshot, '/lines').id]), view);
    expect(ids(rows)).toEqual(['/lines', '/lines/0', '/lines/1']);
    expect(labelOf(view, at(snapshot, '/lines/0'))).toBe('a');
    expect(
      cellsOf(view, at(snapshot, '/lines/0'))?.map((cell) => cell && pointerOf(pathOf(cell))),
    ).toEqual(['/lines/0/sku', '/lines/0/quantity']);
    expect(cellsOf(view, at(snapshot, '/lines/1'))?.[1]).toBeUndefined();
    expect(rows[1]?.expandable).toBe(false);
  });

  it('names a row by its own members only, never by one it inherits', () => {
    const { snapshot, view } = tree({ lines: [{ sku: 'a' }] }, (path) =>
      path.length === 1 ? { listKeys: ['constructor', 'sku'] } : undefined,
    );
    expect(labelOf(view, at(snapshot, '/lines/0'))).toBe('a');
  });

  it('draws a table at the top as one row named by the label, so that its columns have a row to stand on', () => {
    const { roots, view } = tree(lines, (path) =>
      path.length === 0 ? { listKeys: ['sku'] } : undefined,
    );
    expect(roots).toHaveLength(1);
    expect(labelOf(view, roots[0]!)).toBe('v');
    expect(columnsOf(view, roots[0]!)).toEqual(['sku', 'quantity', 'price']);
  });
});

describe('search', () => {
  const value = {
    spec: { template: { image: 'registry/app:1' }, replicas: 3 },
    other: { deep: { deeper: 'nothing' } },
    name: 'app',
  };
  const opened = (made: Tree, found: Found) =>
    flattenRows(made.roots, found.opened, made.view, found);

  it('finds a name deep in the object, shows it with the groups above it, and opens those', () => {
    const made = tree(value);
    const found = searchOf(made.snapshot, matcher('image'));
    expect(found.hits).toBe(1);
    expect(ids(opened(made, found))).toEqual(['/spec', '/spec/template', '/spec/template/image']);
  });

  it('finds a value by the whole of its text, not by what its row shows of it', () => {
    const made = tree({ a: { text: `${'z'.repeat(CLIP_AT + 20)}needle` }, b: 1 });
    expect(searchOf(made.snapshot, matcher('needle')).hits).toBe(1);
  });

  it('matches without regard to case, and a number by its text', () => {
    const made = tree(value);
    expect(searchOf(made.snapshot, matcher('REPLICAS')).hits).toBe(1);
    expect(searchOf(made.snapshot, matcher('3')).hits).toBe(1);
  });

  it('shows all of a group whose own name hit once it is open, and does not open it', () => {
    const made = tree(value);
    const found = searchOf(made.snapshot, matcher('other'));
    expect(ids(opened(made, found))).toEqual(['/other']);
    const all = new Set([
      ...found.opened,
      at(made.snapshot, '/other').id,
      at(made.snapshot, '/other/deep').id,
    ]);
    expect(ids(flattenRows(made.roots, all, made.view, found))).toEqual([
      '/other',
      '/other/deep',
      '/other/deep/deeper',
    ]);
  });

  it('finds a cell of a table row, and shows the row with the table above it', () => {
    const made = tree(
      {
        lines: [
          { sku: 'a', qty: 'nine' },
          { sku: 'b', qty: 'ten' },
        ],
      },
      (path) => (path.length === 1 ? { listKeys: ['sku'] } : undefined),
    );
    expect(ids(opened(made, searchOf(made.snapshot, matcher('ten'))))).toEqual([
      '/lines',
      '/lines/1',
    ]);
    expect(ids(opened(made, searchOf(made.snapshot, matcher('qty'))))).toEqual([
      '/lines',
      '/lines/0',
      '/lines/1',
    ]);
  });

  it('asks the matcher at most twice for each entry admission made, however many paths lead through a group held twice', () => {
    let shared: Record<string, unknown> = { leaf: 'needle' };
    for (let level = 0; level < 40; level += 1) {
      shared = { a: shared, b: shared };
    }

    const { snapshot } = tree(shared, undefined, { ...SMALL, depth: 64 });
    let asked = 0;
    const counting: Matcher = {
      test: (text) => {
        asked += 1;
        return text.includes('needle');
      },
      ranges: () => [],
    };
    searchOf(snapshot, counting);
    expect(asked).toBeLessThanOrEqual(2 * snapshot.entries.length);
    expect(snapshot.entries.length).toBeLessThanOrEqual(2 * SMALL.nodes + 1);
  });

  it('finds nothing in a query that hits nothing', () => {
    const made = tree(value);
    const found = searchOf(made.snapshot, matcher('absent'));
    expect(found.hits).toBe(0);
    expect(opened(made, found)).toEqual([]);
  });
});

describe('budgets', () => {
  it('are the stated ones', () => {
    expect(OBJECT_TREE_BUDGETS).toEqual({ nodes: 50_000, depth: 64, text: 2_097_152 });
  });
});
