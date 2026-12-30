import { describe, expect, it } from 'vitest';
import { count, groupBy, max, min, sum, worst } from './groupBy';

type Row = { group: string; size?: number; state?: 'bad' | 'ok' | 'other' };
const rows: Row[] = [
  { group: 'b', size: 2, state: 'ok' },
  { group: 'a', size: 0, state: 'ok' },
  { group: 'b', state: 'bad' },
  { group: 'c' },
  { group: 'b', size: 5 },
];
const figures = {
  total: sum((row: Row) => row.size),
  top: max((row: Row) => row.size),
  low: min((row: Row) => row.size),
  n: count<Row>(),
  state: worst((row: Row) => row.state, ['bad', 'ok']),
};

describe('groupBy', () => {
  const [b, a, c] = groupBy(rows, (row) => row.group, figures);

  it('keeps the order of first rows and of rows inside a group', () => {
    expect([b!.key, a!.key, c!.key]).toEqual(['b', 'a', 'c']);
    expect(b!.rows).toEqual([rows[0], rows[2], rows[4]]);
  });

  it('says how many parts a figure does not know', () => {
    expect(b!.values).toEqual({
      total: { value: 7, unknown: 1 },
      top: { value: 5, unknown: 1 },
      low: { value: 2, unknown: 1 },
      n: 3,
      state: { value: 'bad', unknown: 1 },
    });
  });

  it('keeps zero apart from unknown', () => {
    expect(a!.values.total).toEqual({ value: 0, unknown: 0 });
    expect(c!.values.total).toEqual({ value: undefined, unknown: 1 });
    expect(c!.values.state).toEqual({ value: undefined, unknown: 1 });
  });

  it('counts a state outside the order, and a number that is none, as unknown', () => {
    const [only] = groupBy<Row, typeof figures>(
      [{ group: 'x', size: Number.NaN, state: 'other' }],
      (row) => row.group,
      figures,
    );
    expect(only!.values.total).toEqual({ value: undefined, unknown: 1 });
    expect(only!.values.state).toEqual({ value: undefined, unknown: 1 });
  });
});
