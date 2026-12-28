import { describe, expect, it } from 'vitest';
import { diffRecords, sameValue } from './diffRecords';
import type { DiffRow } from './types';

/** The rows as `status key` lines, nested rows indented: the shape of a result, in the order it has. */
const outline = (rows: readonly DiffRow[], indent = ''): string[] =>
  rows.flatMap((row) => [
    `${indent}${row.status} ${row.key}`,
    ...(row.nested === undefined ? [] : outline(row.nested.rows, `${indent}  `)),
  ]);
const value = (cell: { readonly kind: string; readonly value?: unknown } | undefined) =>
  cell?.kind === 'value' ? cell.value : cell;

describe('when two values are the same', () => {
  it('is by kind first: 1 and "1", null and false, 0 and "" are different', () => {
    expect(sameValue(1, '1')).toBe(false);
    expect(sameValue(null, false)).toBe(false);
    expect(sameValue(0, '')).toBe(false);
    expect(sameValue('a', 'a')).toBe(true);
    expect(sameValue(Number.NaN, Number.NaN)).toBe(true);
  });

  it('is by content for objects, whatever the order of their keys, and by place for lists', () => {
    expect(sameValue({ a: 1, b: [1, 2] }, { b: [1, 2], a: 1 })).toBe(true);
    expect(sameValue({ a: 1 }, { a: 1, b: 2 })).toBe(false);
    expect(sameValue([1, 2], [2, 1])).toBe(false);
    expect(sameValue([1], [1, 1])).toBe(false);
    expect(sameValue({ a: 1 }, [1])).toBe(false);
  });
});

describe('comparing two records', () => {
  const before = { a: 1, b: 2, c: 3, d: 'x' };
  const after = { b: 2, c: 4, e: 5, a: 1 };

  it('gives changed, added and removed rows in that order, and counts what is unchanged in the order of the later record', () => {
    const result = diffRecords(before, after);
    expect(outline(result.rows)).toEqual(['changed c', 'added e', 'removed d']);
    expect(result.counts).toEqual({ added: 1, removed: 1, changed: 1 });
    expect(result.unchanged.count).toBe(2);
    expect(result.unchanged.items?.map((item) => item.key)).toEqual(['b', 'a']);
    expect(result.omitted).toBeUndefined();
  });

  it('gives a changed row both values and an added or removed row only the side that exists', () => {
    const [changed, added, removed] = diffRecords(before, after).rows;
    expect(changed).toMatchObject({
      status: 'changed',
      before: { kind: 'value', value: 3 },
      after: { kind: 'value', value: 4 },
    });
    expect(added).toMatchObject({ status: 'added', after: { kind: 'value', value: 5 } });
    expect(added?.before).toBeUndefined();
    expect(removed).toMatchObject({ status: 'removed', before: { kind: 'value', value: 'x' } });
    expect(removed?.after).toBeUndefined();
  });

  it('reads an absent record as an empty one: every fact of the other is added or removed', () => {
    expect(outline(diffRecords(undefined, { a: 1 }).rows)).toEqual(['added a']);
    expect(outline(diffRecords({ a: 1 }, undefined).rows)).toEqual(['removed a']);
    expect(diffRecords(undefined, undefined)).toMatchObject({
      rows: [],
      unchanged: { count: 0 },
      counts: { added: 0, removed: 0, changed: 0 },
    });
  });

  it('puts the keys and values in the code face when asked, in the rows and in the unchanged facts', () => {
    const result = diffRecords({ a: 1, b: 2 }, { a: 1, b: 3 }, { code: true });
    expect(result.rows[0]).toMatchObject({ code: true });
    expect(result.unchanged.items?.[0]).toMatchObject({ code: true });
    expect(diffRecords({ a: 1 }, { a: 2 }).rows[0]).not.toHaveProperty('code');
  });

  it('gives every row an id that is its path, so that the rows of one group never share one', () => {
    const result = diffRecords({ env: { A: '1' } }, { env: { A: '2' }, x: 1 });
    expect(result.rows.map((row) => row.id)).toEqual(['env', 'x']);
    expect(result.rows[0]?.nested?.rows[0]?.id).toBe('env/A');
  });
});

describe('a value that changes kind', () => {
  it('is one changed fact, both values whole: a number that became text, null that became false, an object that became a list', () => {
    for (const [from, to] of [
      [1, '1'],
      [null, false],
      [{ x: 1 }, [1]],
      ['text', { x: 1 }],
    ] as const) {
      const [row] = diffRecords({ k: from }, { k: to }).rows;
      expect(row?.nested, JSON.stringify([from, to])).toBeUndefined();
      expect([value(row?.before), value(row?.after)]).toEqual([from, to]);
    }
  });
});

describe('an object that changed', () => {
  it('is compared key by key: what differs inside is the row\u2019s nested rows, and what is the same is counted', () => {
    const [row] = diffRecords(
      { env: { A: '1', B: '2' } },
      { env: { A: '1', B: '3', C: '4' } },
    ).rows;
    expect(row).toMatchObject({ status: 'changed', key: 'env' });
    expect(row?.before).toBeUndefined();
    expect(outline(row?.nested?.rows ?? [])).toEqual(['changed B', 'added C']);
    expect(row?.nested?.unchanged.count).toBe(1);
  });

  it('is followed to the depth it is given, and below it is one changed fact, drawn whole', () => {
    const before = { a: { b: { c: 1 } } };
    const after = { a: { b: { c: 2 } } };
    const deep = diffRecords(before, after).rows[0];
    expect(deep?.nested?.rows[0]?.nested?.rows[0]).toMatchObject({ key: 'c', status: 'changed' });
    const shallow = diffRecords(before, after, { depth: 1 }).rows[0];
    expect(shallow?.nested?.rows[0]?.nested).toBeUndefined();
    expect(value(shallow?.nested?.rows[0]?.before)).toEqual({ c: 1 });
    const flat = diffRecords(before, after, { depth: 0 }).rows[0];
    expect(flat?.nested).toBeUndefined();
    expect(value(flat?.after)).toEqual({ b: { c: 2 } });
  });
});

describe('a list that changed', () => {
  const items = (before: unknown[], after: unknown[]) => {
    const [row] = diffRecords({ k: before as never }, { k: after as never }).rows;
    return row?.nested;
  };

  it('is compared as a sequence: an item removed from the front is one removal, not a change of every item after it', () => {
    const nested = items([1, 2, 3, 4], [2, 3, 4]);
    expect(outline(nested?.rows ?? [])).toEqual(['removed Item 1']);
    expect(nested?.unchanged.count).toBe(3);
  });

  it('names an item by its place counted from 1, in the later list for an item that is still there and in the earlier for one that is gone', () => {
    const nested = items(['--serve', '--verbose'], ['--serve', '--quiet']);
    expect(nested?.rows.map((row) => [row.id, row.key, row.status])).toEqual([
      ['k/-1', 'Item 2', 'removed'],
      ['k/+1', 'Item 2', 'added'],
    ]);
    expect(nested?.unchanged.items).toEqual([
      { key: 'Item 1', value: { kind: 'value', value: '--serve' } },
    ]);
  });

  it('reads an item of the same shape that meets a removed one as that item edited in place, and compares the two in turn', () => {
    const nested = items(
      [{ name: 'app', image: 'x:1' }, { name: 'side' }],
      [{ name: 'app', image: 'x:2' }, { name: 'side' }],
    );
    expect(outline(nested?.rows ?? [])).toEqual(['changed Item 1', '  changed image']);
    expect(nested?.rows[0]?.nested?.unchanged.count).toBe(1);
    expect(nested?.unchanged.count).toBe(1);
  });

  it('does not read two scalars as one edited item: the old one is removed and the new one added', () => {
    expect(outline(items([1, 2], [1, 3])?.rows ?? [])).toEqual(['removed Item 2', 'added Item 2']);
  });

  it('puts an item added in the middle at its place, and keeps the same items in a different order as a change', () => {
    expect(outline(items(['a', 'c'], ['a', 'b', 'c'])?.rows ?? [])).toEqual(['added Item 2']);
    expect(outline(items(['a', 'b'], ['b', 'a'])?.rows ?? [])).not.toEqual([]);
  });

  it('matches the stretch between the first and the last item that differ only while its table is small, and otherwise says removed and added', () => {
    const run = (size: number) => {
      const left = [
        ...Array.from({ length: size }, (_, index) => `a${String(index)}`),
        'same',
        ...Array.from({ length: size }, (_, index) => `b${String(index)}`),
      ];
      const right = [
        ...Array.from({ length: size }, (_, index) => `c${String(index)}`),
        'same',
        ...Array.from({ length: size }, (_, index) => `d${String(index)}`),
      ];
      return diffRecords(
        { k: ['first', ...left, 'last'] },
        { k: ['First', ...right, 'Last'] },
        { limit: 1000 },
      ).rows[0]?.nested;
    };

    expect(run(50)?.unchanged.count).toBe(1);
    expect(run(150)?.unchanged.count).toBe(0);
  });
});

describe('limits', () => {
  it('keeps at most `limit` rows, says how many it left out, and still counts every row', () => {
    const after = Object.fromEntries(
      Array.from({ length: 5 }, (_, index) => [`k${String(index)}`, index]),
    );
    const result = diffRecords({}, after, { limit: 2 });
    expect(result.rows).toHaveLength(2);
    expect(result.omitted).toBe(3);
    expect(result.counts).toEqual({ added: 5, removed: 0, changed: 0 });
  });

  it('keeps at most `limit` of the unchanged names, and counts them all', () => {
    const same = Object.fromEntries(
      Array.from({ length: 5 }, (_, index) => [`k${String(index)}`, index]),
    );
    const result = diffRecords(same, same, { limit: 2 });
    expect(result.unchanged.count).toBe(5);
    expect(result.unchanged.items).toHaveLength(2);
  });
});
