import { describe, expect, it } from 'vitest';
import { createMatcher, type Matcher } from '../Highlight';
import { CLIP_AT, CLIP_MARK, clipText, columnsOf, flattenRows, hasKids, kidsOf, MAX_COLUMNS, openToDepth, pointerOf, rootsOf, scalarText, searchOf, summaryText, typeText, valueText, type ObjectField, type ObjectPath, type ObjectValue } from './model';

const matcher = (query: string): Matcher => createMatcher(query) as Matcher;
const ids = (rows: ReadonlyArray<{ readonly id: string }>) => rows.map((row) => row.id);

describe('pointers', () => {
  it('writes a path as a JSON Pointer, escaping ~ and / in a name', () => {
    expect(pointerOf([])).toBe('');
    expect(pointerOf(['a', 0, 'b/c', 'd~e'])).toBe('/a/0/b~1c/d~0e');
  });

  it('gives every entry the pointer of its path, so that a name with a slash is not a second level', () => {
    const roots = rootsOf({ 'a/b': { c: 1 }, a: { b: 2 } }, undefined, 'x');
    const all = ids(flattenRows(roots, openToDepth(roots, 5)));
    expect(all).toEqual(['/a~1b', '/a~1b/c', '/a', '/a/b']);
    expect(new Set(all).size).toBe(all.length);
  });
});

describe('text', () => {
  it('cuts a long text with the mark and keeps a short one whole', () => {
    expect(clipText('short')).toBe('short');
    const long = 'x'.repeat(CLIP_AT + 40);
    expect(clipText(long)).toBe(`${'x'.repeat(CLIP_AT)}${CLIP_MARK}`);
  });

  it('never cuts between the two halves of a character', () => {
    const text = `${'x'.repeat(CLIP_AT - 1)}😀tail`;
    expect(clipText(text)).toBe(`${'x'.repeat(CLIP_AT - 1)}${CLIP_MARK}`);
  });

  it('draws an empty string as two quotes, a line break as an arrow, and the rest as it is', () => {
    expect(scalarText('')).toBe('""');
    expect(scalarText('a\nb')).toBe('a ↵ b');
    expect(scalarText(null)).toBe('null');
    expect(scalarText(false)).toBe('false');
    expect(scalarText(3.5)).toBe('3.5');
  });

  it('copies the whole of a value: a string as itself, a group as indented JSON', () => {
    const long = 'y'.repeat(CLIP_AT * 3);
    expect(valueText(long)).toBe(long);
    expect(valueText({ a: [1] })).toBe('{\n  "a": [\n    1\n  ]\n}');
    expect(valueText(null)).toBe('null');
  });

  it('counts what a group holds', () => {
    expect(summaryText([])).toBe('0 items');
    expect(summaryText([1])).toBe('1 item');
    expect(summaryText({ a: 1, b: 2 })).toBe('2 fields');
    expect(summaryText({ a: 1 })).toBe('1 field');
  });

  it('says a field\'s type words, with "enum" where it has choices', () => {
    expect(typeText(undefined)).toBeUndefined();
    expect(typeText({ description: 'only words' })).toBeUndefined();
    expect(typeText({ type: ['string', 'null'] })).toBe('string | null');
    expect(typeText({ type: 'string', enum: ['a'] })).toBe('string enum');
  });
});

describe('rows', () => {
  const value: ObjectValue = { a: { b: { c: 1 } }, d: [10, 20], e: 'x' };

  it('draws the members of a root object, and opens a group only when it is in the open set', () => {
    const roots = rootsOf(value, undefined, 'v');
    expect(ids(flattenRows(roots, new Set()))).toEqual(['/a', '/d', '/e']);
    expect(ids(flattenRows(roots, new Set(['/a', '/d'])))).toEqual(['/a', '/a/b', '/d', '/d/0', '/d/1', '/e']);
  });

  it('says each row\'s level, set and place in it, and whether it opens', () => {
    const roots = rootsOf(value, undefined, 'v');
    const rows = flattenRows(roots, new Set(['/a']));
    expect(rows.map((row) => [row.id, row.level, row.position, row.setSize, row.expandable, row.expanded])).toEqual([
      ['/a', 1, 1, 3, true, true],
      ['/a/b', 2, 1, 1, true, false],
      ['/d', 1, 2, 3, true, false],
      ['/e', 1, 3, 3, false, false],
    ]);
  });

  it('makes the entries of a group when it is opened, not before', () => {
    const roots = rootsOf(value, undefined, 'v');
    const a = roots[0];
    expect(a?.kids).toBeUndefined();
    flattenRows(roots, new Set());
    expect(a?.kids).toBeUndefined();
    flattenRows(roots, new Set(['/a']));
    expect(a?.kids).toHaveLength(1);
  });

  it('keeps the same entry for a row from one pass to the next, so that a row can tell nothing changed', () => {
    const roots = rootsOf(value, undefined, 'v');
    const first = flattenRows(roots, new Set(['/a']));
    const second = flattenRows(roots, new Set(['/a', '/d']));
    expect(second[1]?.node).toBe(first[1]?.node);
  });

  it('opens the groups down to a depth', () => {
    const roots = rootsOf(value, undefined, 'v');
    expect([...openToDepth(roots, 0)]).toEqual([]);
    expect([...openToDepth(roots, 1)].sort()).toEqual(['/a', '/d']);
    expect([...openToDepth(roots, 2)].sort()).toEqual(['/a', '/a/b', '/d']);
  });

  it('draws a value that is no group as one row, and an empty group as a row that does not open', () => {
    expect(ids(flattenRows(rootsOf('text', undefined, 'v'), new Set()))).toEqual(['']);
    const empty = rootsOf({ a: {}, b: [] }, undefined, 'v');
    expect(flattenRows(empty, new Set(['/a', '/b'])).every((row) => !row.expandable)).toBe(true);
    expect(hasKids(empty[0]!)).toBe(false);
  });
});

describe('tables', () => {
  const lines: ObjectValue = [
    { sku: 'a', quantity: 1, notes: { gift: true }, price: 2 },
    { sku: 'b', quantity: 2, price: 3 },
  ];
  const field = (path: ObjectPath): ObjectField | undefined => (path.length === 1 && path[0] === 'lines' ? { listKeys: ['sku'] } : undefined);

  it('takes the list keys first, then every member that is a scalar wherever it is present, in the order met', () => {
    expect(columnsOf(lines, ['sku'])).toEqual(['sku', 'quantity', 'price']);
  });

  it('is no table without list keys, with an element that is not an object, or with no element', () => {
    expect(columnsOf(lines, undefined)).toBeUndefined();
    expect(columnsOf(lines, [])).toBeUndefined();
    expect(columnsOf([{ sku: 'a' }, 'x'], ['sku'])).toBeUndefined();
    expect(columnsOf([], ['sku'])).toBeUndefined();
  });

  it('stops at the most columns, and the members left over open under the row', () => {
    const wide = [{ id: 1, a: 1, b: 2, c: 3, d: 4, e: 5, f: 6, g: 7 }];
    const columns = columnsOf(wide, ['id']);
    expect(columns).toHaveLength(MAX_COLUMNS);
    const roots = rootsOf({ lines: wide }, (path) => (path.length === 1 ? { listKeys: ['id'] } : undefined), 'v');
    const element = kidsOf(roots[0]!)[0]!;
    expect(kidsOf(element).map((kid) => kid.key)).toEqual(['f', 'g']);
  });

  it('draws the rows of a table named by their list keys, with the cells in the order of the columns', () => {
    const roots = rootsOf({ lines }, field, 'v');
    const rows = flattenRows(roots, new Set(['/lines']));
    expect(ids(rows)).toEqual(['/lines', '/lines/0', '/lines/1']);
    expect(rows[0]?.node.columns).toEqual(['sku', 'quantity', 'price']);
    expect(rows[1]?.node.key).toBe('a');
    expect(rows[1]?.node.cells).toEqual(['a', 1, 2]);
    expect(rows[1]?.expandable).toBe(true);
    expect(rows[2]?.expandable).toBe(false);
    expect(ids(flattenRows(roots, new Set(['/lines', '/lines/0'])))).toContain('/lines/0/notes');
  });

  it('draws an array without list keys as plain elements', () => {
    const roots = rootsOf({ lines }, undefined, 'v');
    const rows = flattenRows(roots, new Set(['/lines']));
    expect(rows[0]?.node.columns).toBeUndefined();
    expect(rows[1]?.node.key).toBe('[0]');
    expect(rows[1]?.node.cells).toBeUndefined();
  });

  it('draws a table at the top as one row named by the label, so that its columns have a row to stand on', () => {
    const roots = rootsOf(lines, (path) => (path.length === 0 ? { listKeys: ['sku'] } : undefined), 'Lines');
    expect(roots).toHaveLength(1);
    expect(roots[0]?.key).toBe('Lines');
    expect(roots[0]?.columns).toEqual(['sku', 'quantity', 'price']);
  });
});

describe('search', () => {
  const value: ObjectValue = { spec: { template: { image: 'registry/app:1' }, replicas: 3 }, other: { deep: { deeper: 'nothing' } }, name: 'app' };

  it('finds a name deep in the object, shows it with the groups above it, and opens those', () => {
    const roots = rootsOf(value, undefined, 'v');
    const found = searchOf(roots, matcher('image'));
    expect(found.hits).toBe(1);
    expect(ids(flattenRows(roots, found.opened, found))).toEqual(['/spec', '/spec/template', '/spec/template/image']);
    expect([...found.opened].sort()).toEqual(['/spec', '/spec/template']);
  });

  it('finds a value by the whole of its text, not by what its row shows of it', () => {
    const long = `${'z'.repeat(CLIP_AT + 20)}needle`;
    const roots = rootsOf({ a: { text: long }, b: 1 }, undefined, 'v');
    expect(searchOf(roots, matcher('needle')).hits).toBe(1);
  });

  it('matches without regard to case, and a number or a boolean by its text', () => {
    const roots = rootsOf(value, undefined, 'v');
    expect(searchOf(roots, matcher('REPLICAS')).hits).toBe(1);
    expect(searchOf(roots, matcher('3')).hits).toBe(1);
  });

  it('shows all of a group whose own name hit once it is open, and does not open it', () => {
    const roots = rootsOf(value, undefined, 'v');
    const found = searchOf(roots, matcher('other'));
    expect(ids(flattenRows(roots, found.opened, found))).toEqual(['/other']);
    expect(ids(flattenRows(roots, new Set([...found.opened, '/other', '/other/deep']), found))).toEqual(['/other', '/other/deep', '/other/deep/deeper']);
  });

  it('finds nothing in a query that hits nothing', () => {
    const roots = rootsOf(value, undefined, 'v');
    const found = searchOf(roots, matcher('absent'));
    expect(found.hits).toBe(0);
    expect(flattenRows(roots, found.opened, found)).toEqual([]);
  });

  it('finds the cell of a table row, and shows the row with the table above it', () => {
    const roots = rootsOf({ lines: [{ sku: 'a', qty: 'nine' }, { sku: 'b', qty: 'ten' }] }, (path) => (path.length === 1 ? { listKeys: ['sku'] } : undefined), 'v');
    const found = searchOf(roots, matcher('ten'));
    expect(ids(flattenRows(roots, found.opened, found))).toEqual(['/lines', '/lines/1']);
  });
});
