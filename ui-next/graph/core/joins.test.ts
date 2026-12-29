import { describe, expect, it } from 'vitest';
import { answerRows, joinsAnswer, refusal } from '../testing';
import { JOINS_STATEMENT } from './catalogStatements';
import { pairsOf, readJoins, type Join } from './joins';

// How the kinds are joined, as the history answers it: a row for each sense that the relationships of a pair of kinds are stored in, read from the columns by name.

const row = (
  inverse: boolean | undefined,
  count: number,
  exact = true,
  type = 'owns',
  from = 'widgets',
  to = 'sprockets',
): Join => ({ type, from, to, inverse, count, exact });

describe('the statement', () => {
  it('asks the history for the sense of each relationship, with the columns that the page reads by name', () => {
    expect(JOINS_STATEMENT).toBe(
      "CALL graph.catalog({facet: 'edgeTypes', sense: true}) YIELD type, src_kind, dst_kind, inverse, count, exact RETURN type, src_kind, dst_kind, inverse, count, exact",
    );
  });
});

describe('the rows of the answer', () => {
  it('say which way the relationships were stored, or that the history does not know, and whether the count is all there are', () => {
    const read = readJoins(
      joinsAnswer([
        ['owns', 'widgets', 'sprockets', false, 9],
        ['owns', 'sprockets', 'widgets', true, 2, false],
        ['uses', 'widgets', 'gadgets', null, 1],
      ]),
    );

    expect(read?.joins).toEqual([
      { type: 'owns', from: 'widgets', to: 'sprockets', inverse: false, count: 9, exact: true },
      { type: 'owns', from: 'sprockets', to: 'widgets', inverse: true, count: 2, exact: false },
      { type: 'uses', from: 'widgets', to: 'gadgets', inverse: undefined, count: 1, exact: true },
    ]);
  });

  it('are read by the names of their columns, whatever their order', () => {
    const answer = answerRows(
      [
        ['exact', 'bool'],
        ['count', 'integer'],
        ['inverse', 'bool'],
        ['dst_kind', 'string'],
        ['src_kind', 'string'],
        ['type', 'string'],
      ],
      [
        [
          { bool: true },
          { int: 4 },
          { bool: true },
          { string: 'sprockets' },
          { string: 'widgets' },
          { string: 'owns' },
        ],
      ],
    );

    expect(readJoins(answer)?.joins).toEqual([row(true, 4)]);
  });

  it('leave out a row that is not one, and are not read at all when a column is missing', () => {
    const odd = answerRows(
      [
        ['type', 'string'],
        ['src_kind', 'string'],
        ['dst_kind', 'string'],
        ['inverse', 'bool'],
        ['count', 'integer'],
        ['exact', 'bool'],
      ],
      [
        [
          { string: 'owns' },
          { string: 'widgets' },
          { string: 'sprockets' },
          { bool: false },
          { int: 3 },
          { bool: true },
        ],
        [
          { string: 'owns' },
          { string: 'widgets' },
          { string: 'sprockets' },
          { string: 'no' },
          { int: 1 },
          { bool: true },
        ],
        [
          { string: 'owns' },
          { string: 'widgets' },
          { string: 'sprockets' },
          { bool: true },
          { int: 1 },
          null,
        ],
        [
          { string: 'owns' },
          null,
          { string: 'sprockets' },
          { bool: true },
          { int: 1 },
          { bool: true },
        ],
      ],
    );
    expect(readJoins(odd)?.joins).toEqual([row(false, 3)]);

    const before = answerRows(
      [
        ['type', 'string'],
        ['src_kind', 'string'],
        ['dst_kind', 'string'],
        ['count', 'integer'],
      ],
      [[{ string: 'owns' }, { string: 'widgets' }, { string: 'sprockets' }, { int: 3 }]],
    );
    expect(readJoins(before)).toBeUndefined();
    expect(readJoins(refusal('Expected RETURN', 1, 1))).toBeUndefined();
  });

  it('say that the history stopped looking before it knew the sense of some, when the answer names the bound on its scan', () => {
    const rows = [['owns', 'widgets', 'sprockets', null, 9, false]] as const;

    expect(readJoins(joinsAnswer(rows, { meta: { truncated: ['scan'] } }))?.cut).toBe(true);
    expect(readJoins(joinsAnswer(rows, { meta: { truncated: ['rows'] } }))?.cut).toBe(false);
    expect(readJoins(joinsAnswer(rows))?.cut).toBe(false);
  });
});

describe('the pairs of kinds', () => {
  it('add the rows of a pair together, as at least so many when the count of any is not exact, in the order the pairs first come', () => {
    const pairs = pairsOf([
      row(false, 5),
      row(undefined, 3, false),
      row(false, 7, true, 'uses', 'widgets', 'gadgets'),
      row(true, 2),
    ]);

    expect(
      pairs.map(({ type, to, count, exact, rows }) => [type, to, count, exact, rows.length]),
    ).toEqual([
      ['owns', 'sprockets', 10, false, 3],
      ['uses', 'gadgets', 7, true, 1],
    ]);
  });

  it('keep the two ends of a relationship apart: the other way round is another pair', () => {
    expect(
      pairsOf([row(false, 1), row(false, 1, true, 'owns', 'sprockets', 'widgets')]),
    ).toHaveLength(2);
  });
});
