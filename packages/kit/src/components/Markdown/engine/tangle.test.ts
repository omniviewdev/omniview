import { expect, it } from 'vitest';
import { isTangled, piecesOf } from './tangle';

it.each([
  ['letters of two directions', 'אa'.repeat(300)],
  ['digits among them', 'א1'.repeat(300)],
  ['characters that set the direction', '\u202Eא\u202C'.repeat(300)],
  ['letters that are written as entities', '&#1488;a'.repeat(300)],
])('tells a word of %s', (_, word) => {
  expect(isTangled(`a ${word}`)).toBe(true);
});

it('leaves what people write alone, and looks at lines only where they do not wrap', () => {
  const words = 'שלום world, זה a test 12 & more '.repeat(2000);
  expect(isTangled(words)).toBe(false);
  expect(isTangled(words, true)).toBe(true);
  expect(isTangled(words.replaceAll(', ', ',\n'), true)).toBe(false);
  expect(isTangled('使用 API 调用 '.repeat(2000))).toBe(false);
});

it('cuts a text at its lines, and never within a character', () => {
  const text = `${'a\n'.repeat(3000)}${'😀'.repeat(5000)}`;
  const pieces = piecesOf(`b${text}`);
  expect(pieces.join('')).toBe(`b${text}`);
  expect(pieces[0]?.endsWith('\n')).toBe(true);
  expect(pieces.every((piece) => !/[\uD800-\uDBFF]$/.test(piece) && piece.length <= 2049)).toBe(
    true,
  );
});
