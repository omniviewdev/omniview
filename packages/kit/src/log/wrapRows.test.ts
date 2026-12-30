// The arithmetic of a wrapped row (LOGS-MS D11, MNR-L1): a log line is monospace text that breaks anywhere, so the rows it takes are its characters over the columns of the
// message cell, and the height of those rows is the density's row and the text's line height. Nothing here reads the DOM: the list measures a character cell and a width once, and
// the rest is computed. A line that holds a character that is not one cell wide is the one the DOM has to say the rows of.
import { describe, expect, it } from 'vitest';
import {
  columnsOf,
  everyCharacterIsOneCell,
  visualRows,
  WRAP_MAX_HEIGHT,
  WRAP_MAX_ROWS,
  wrappedHeight,
} from './wrapRows';

describe('the columns of the message cell', () => {
  it('are the whole character cells in its width: a cell that does not fit is not a column', () => {
    expect(columnsOf(640, 8)).toBe(80);
    expect(columnsOf(647.9, 8)).toBe(80);
    expect(columnsOf(648, 8)).toBe(81);
    expect(columnsOf(7.9, 8)).toBe(1);
  });

  it('are as exact as the layout is: a width that is a whole number of cells by a hair of rounding is that many', () => {
    // 7.8125 px a cell is what a 13 px monospace face measures; 100 of them are 781.25, and a width that the layout rounds to 781.2499 is 100 columns, not 99.
    expect(columnsOf(781.25, 7.8125)).toBe(100);
    expect(columnsOf(781.2499999, 7.8125)).toBe(100);
  });

  it('are none while the list has not measured a cell or a width', () => {
    expect(columnsOf(0, 8)).toBe(0);
    expect(columnsOf(640, 0)).toBe(0);
    expect(columnsOf(Number.NaN, 8)).toBe(0);
  });
});

describe('the visual rows of a line', () => {
  it('are its characters over the columns, rounded up, and never fewer than one', () => {
    expect(visualRows(0, 80)).toBe(1);
    expect(visualRows(1, 80)).toBe(1);
    expect(visualRows(80, 80)).toBe(1);
    expect(visualRows(81, 80)).toBe(2);
    expect(visualRows(160, 80)).toBe(2);
    expect(visualRows(161, 80)).toBe(3);
    expect(visualRows(2000, 148)).toBe(14);
    expect(visualRows(1_048_576, 80)).toBe(13_108);
  });

  it('are one while there is no column to wrap at, and a line is not made taller by a width nobody has measured', () => {
    expect(visualRows(5000, 0)).toBe(1);
  });
});

describe('the height of a wrapped row', () => {
  // The density's row is 24 px and a line of the message is 18 px: the first row of text sits in the 24 px, and each row after it adds 18.
  const metrics = { rowHeight: 24, lineHeight: 18 };

  it("is the density's row for one row of text, and a line more for each row after it", () => {
    expect(wrappedHeight(1, false, metrics)).toBe(24);
    expect(wrappedHeight(2, false, metrics)).toBe(42);
    expect(wrappedHeight(3, false, metrics)).toBe(60);
    expect(wrappedHeight(50, false, metrics)).toBe(906);
  });

  it('has one line more for the control of a line that is cut ("Show more", "Show less")', () => {
    expect(wrappedHeight(50, true, metrics)).toBe(924);
    expect(wrappedHeight(1, true, metrics)).toBe(42);
  });

  it('follows the density and the text size it is given: a 32 px row and a 20 px line', () => {
    expect(wrappedHeight(3, false, { rowHeight: 32, lineHeight: 20 })).toBe(72);
  });
});

describe('what the cap of 50 rows allows', () => {
  it('is 92,400,000 px of rows at 100,000 lines if every line is cut, at 24 and 18 px: more than an engine can scroll, which is what the guard of the list is for', () => {
    expect(WRAP_MAX_ROWS).toBe(50);
    const everyLineCut =
      100_000 * wrappedHeight(WRAP_MAX_ROWS, true, { rowHeight: 24, lineHeight: 18 });
    expect(everyLineCut).toBe(92_400_000);
    expect(everyLineCut).toBeGreaterThan(WRAP_MAX_HEIGHT);
  });

  it('keeps the content under 2^24 px, where an engine keeps every whole pixel of a scroll offset, and under the 17.9 million of the engine that scrolls the least', () => {
    expect(WRAP_MAX_HEIGHT).toBeLessThan(2 ** 24);
    expect(WRAP_MAX_HEIGHT).toBeLessThan(17_895_697);
  });
});

describe('a line whose rows are computed', () => {
  it('is one in which every character is one cell: the printable ASCII, and nothing else', () => {
    expect(everyCharacterIsOneCell('')).toBe(true);
    expect(
      everyCharacterIsOneCell('GET /api/v1/items?limit=500 200 12ms {"a":[1,2,3]} ~!@#$%^&*()_+'),
    ).toBe(true);
    expect(everyCharacterIsOneCell(' '.repeat(5) + '~')).toBe(true);
    expect(everyCharacterIsOneCell('x'.repeat(1_048_576))).toBe(true);
  });

  it('is not one with a tab: it goes to the next stop, however far that is', () => {
    expect(everyCharacterIsOneCell('a\tb')).toBe(false);
  });

  it('is not one with a wide character (CJK, an emoji), a combining mark or a character that takes no room (a zero-width joiner, a soft hyphen)', () => {
    expect(everyCharacterIsOneCell('日本語')).toBe(false);
    expect(everyCharacterIsOneCell('ok \u{1F680}')).toBe(false);
    expect(everyCharacterIsOneCell('e\u0301')).toBe(false);
    expect(everyCharacterIsOneCell('a\u200db')).toBe(false);
    expect(everyCharacterIsOneCell('co\u00adop')).toBe(false);
  });

  it('is not one with a control character or a character the monospace face may not have (Latin-1 included): the DOM says how many rows they make', () => {
    expect(everyCharacterIsOneCell('a\rb')).toBe(false);
    expect(everyCharacterIsOneCell('a\u007fb')).toBe(false);
    expect(everyCharacterIsOneCell('café')).toBe(false);
    expect(everyCharacterIsOneCell('x'.repeat(5000) + '→')).toBe(false);
  });
});
