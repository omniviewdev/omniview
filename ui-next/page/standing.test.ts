import { describe, expect, it } from 'vitest';
import { confirmedFor, refusedWords } from './standing';

const refused = (values: string[], more = 0) => ({
  refused: [{ dimension: 'zone', values, more }],
});

describe('refusedWords', () => {
  it.each([
    [refused([]), undefined],
    [refused(['b', 'a']), 'You may not list Items in a and b.'],
    [
      refused(['f', 'e', 'd', 'c', 'b', 'a'], 3),
      'You may not list Items in a, b, c, d and 5 more.',
    ],
    [refused([], 3), 'You may not list Items in a part of what is chosen.'],
  ])('%j', (standing, words) => {
    expect(refusedWords('Items', standing)).toBe(words);
  });
});

it('takes a date from before the press for an answer only where one read serves several presses', () => {
  const date = { refused: [], confirmedAt: 9000 };
  expect(confirmedFor(date, 9000)).toBe(true);
  expect(confirmedFor(date, 10_000)).toBe(false);
  expect(confirmedFor({ ...date, readOnce: true }, 10_000)).toBe(true);
  expect(confirmedFor({ refused: [] }, 10_000)).toBe(true);
});
