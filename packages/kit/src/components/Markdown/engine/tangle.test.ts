import { expect, it } from 'vitest';
import { hasEndlessLine, isTangled, piecesOf, withoutLooseSkin } from './tangle';

it.each([
  ['letters of two directions', 'אa'.repeat(33)],
  ['the digits of another script', 'א٠'.repeat(33)],
  ['letters of the higher planes', '𞤀中'.repeat(33)],
  ['a mark that belongs to no letter', 'a\u05B0'.repeat(33)],
  ['marks on signs', ',\u0301'.repeat(33)],
  ['colours of the skin that belong to no hand', '🏽'.repeat(33)],
  ['letters that join, among Latin ones', 'aक'.repeat(33)],
  ['letters that are written as entities', '&#1488;a'.repeat(33)],
  ['two that a space holds together', 'א٠\u00A0'.repeat(22)],
  ['short ones without an end', 'ا٠ا٠ '.repeat(1600)],
  ['characters that set the direction', '\u202E '.repeat(61)],
])('tells words of %s', (_, words) => {
  expect(isTangled(`a ${words}`)).toBe(true);
});

it.each([
  ['Hebrew', 'שלום world, זה a test 12 & more '],
  ['Arabic with digits', 'كتب ٣ books (في) القاهرة، '],
  ['an isolated name', '\u2068שם\u2069 word word word '.repeat(10)],
  ['Chinese', '使用 API 调用,然后1个'.repeat(100)],
  ['pictures', `⚠️1️⃣👨\u200D👩\u200D👧👍🏽${'使用'.repeat(200)}`],
  ['a long address', `https://example.com/${'a-1/'.repeat(1000)}`],
])('leaves %s alone, as people write it', (_, words) => {
  expect(isTangled(words.repeat(3))).toBe(false);
});

it('finds the lines of code that have no end', () => {
  expect(hasEndlessLine('a'.repeat(9000))).toBe(false);
  expect(hasEndlessLine('// 使用 API\n'.repeat(3000))).toBe(false);
  expect(hasEndlessLine(`b\n${'使用 API '.repeat(3000)}`)).toBe(true);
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

it('leaves the colours of skin where they belong, and takes out many that belong nowhere', () => {
  const real = '👍🏽 ✌🏽 '.repeat(100);
  expect(withoutLooseSkin(`${real}🏽`)).toBe(`${real}🏽`);
  expect(withoutLooseSkin(`${real}${'a🏽'.repeat(65)}`)).toBe(`${real}${'a\uFFFD'.repeat(65)}`);
});
