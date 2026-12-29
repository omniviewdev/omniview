import { expect, it } from 'vitest';
import { isEndless, isTangled, piecesOf, Turns, turnsTooOften, withoutLooseSkin } from './tangle';

it.each([
  ['letters of two directions', 'אa'.repeat(9)],
  ['digits among them', 'א1'.repeat(9)],
  ['the digits of another script', 'א٠'.repeat(9)],
  ['letters of the higher planes', '𞤀中'.repeat(9)],
  ['longer runs', 'אבגדabcd٠١٢٣'.repeat(9)],
  ['runs that a space holds together', 'א٠\u00A0'.repeat(9)],
  ['signs for the direction', '\u202Eא\u202C'.repeat(9)],
  ['letters that join, among Latin ones', 'aक'.repeat(34)],
  ['letters of Thai with marks of another script', 'ก\u0301'.repeat(33)],
  ['circles around spaces', '\u00A0\u20DD'.repeat(129)],
  ['letters of Thai and Hindi', 'กक'.repeat(33)],
  ['letters of Thai with marks of Khmer', 'ก\u17D2'.repeat(33)],
  ['letters of Thai among digits', 'ก1'.repeat(33)],
  ['Braille among Hebrew', 'א⠁'.repeat(9)],
  ['letters in circles among Hebrew', 'אⓐ'.repeat(9)],
  ['Roman numerals among Hebrew', 'אⅧ'.repeat(9)],
  ['Mongolian with signs that are no picture', `${'ᠠ'.repeat(120)}©`.repeat(2)],
  ['one letter of Burmese', 'က'.repeat(600)],
  ['one letter of Lao, with spaces', 'ກກກກ '.repeat(200)],
  ['digits of Arabic among letters', 'ก٠'.repeat(9)],
  ['signs for pictures behind signs', ',\uFE0F'.repeat(17)],
  ['marks of Thai behind Latin letters', 'a\u0E35'.repeat(129)],
  ['marks of Tibetan behind Latin letters', 'a\u0F90'.repeat(33)],
  ['marks of Arabic behind Latin letters', 'a\u064E'.repeat(33)],
  ['parts of Korean letters', '\u1161'.repeat(129)],
  ['marks without an end', ',\u0301'.repeat(129)],
  ['signs for pictures behind letters', 'a\uFE0F'.repeat(17)],
])('tells a word of %s', (_, word) => {
  expect(turnsTooOften(`a ${word}`)).toBe(true);
});

it('tells a paragraph of short words that turn', () => {
  expect(turnsTooOften('אa1 '.repeat(1100))).toBe(true);
  expect(turnsTooOften('אa1 '.repeat(500))).toBe(false);
});

it('counts through the parts of a word', () => {
  const turns = new Turns();
  const parts = Array.from({ length: 20 }, (_, at) => turns.isTooMany(at % 2 === 0 ? 'א' : 'a'));
  expect(parts.indexOf(true)).toBe(16);
});

it('tells more signs for the direction than a browser follows', () => {
  expect(isTangled('\u202E '.repeat(61))).toBe(true);
  expect(isTangled('&#8238; '.repeat(61))).toBe(true);
  expect(isTangled('\u2068שם\u2069 word '.repeat(20))).toBe(false);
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

it('leaves the colours of skin where they belong, and takes out many that belong nowhere', () => {
  const real = '👍🏽 ✌🏽 '.repeat(100);
  expect(withoutLooseSkin(`${real}🏽`)).toBe(`${real}🏽`);
  expect(withoutLooseSkin(`${real}${'a🏽'.repeat(65)}`)).toBe(`${real}${'a\uFFFD'.repeat(65)}`);
});

it('leaves a row of pictures and the marks of vowels alone', () => {
  for (const text of [
    '❤️'.repeat(70),
    '⚠️✅'.repeat(100),
    'مُحَمَّدٌ '.repeat(500),
    'שָׁלוֹם '.repeat(500),
    'e\u0301'.repeat(100),
  ]) {
    expect(turnsTooOften(text)).toBe(false);
  }
});
