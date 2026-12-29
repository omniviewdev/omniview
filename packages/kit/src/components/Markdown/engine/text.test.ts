import { expect, it } from 'vitest';
import { isEndless, isTurning, piecesOf } from './text';

it('tells more signs for the direction than a browser follows', () => {
  expect(isTurning('\u202E '.repeat(61))).toBe(true);
  expect(isTurning('&#8238; '.repeat(61))).toBe(true);
  expect(isTurning('\u2068שם\u2069 word '.repeat(20))).toBe(false);
});

it('finds the lines of code that have no end', () => {
  expect(isEndless('a'.repeat(9000))).toBe(false);
  expect(isEndless('// 使用 API\n'.repeat(1500))).toBe(false);
  expect(isEndless('// 使用 API\n'.repeat(3000))).toBe(true);
  expect(isEndless(`b\n${'使用 API '.repeat(3000)}`)).toBe(true);
});

it('cuts a text at its lines, and never within a character', () => {
  const text = `b${'a\n'.repeat(3000)}${'😀'.repeat(5000)}\nc\nd`;
  const pieces = piecesOf(text);
  expect(pieces.map((piece) => piece.text + (piece.endsLine ? '\n' : '')).join('')).toBe(text);
  expect(
    pieces.every((piece) => !/[\uD800-\uDBFF]$/.test(piece.text) && piece.text.length <= 1025),
  ).toBe(true);
  expect(piecesOf('a'.repeat(9000))).toHaveLength(1);
  // What stands beside the beginning of a line is only the rest of it.
  expect(pieces.at(-1)).toEqual({ text: 'c\nd', endsLine: false });
});
