import { describe, expect, it } from 'vitest';
import {
  PREVIEW_COLUMNS,
  PREVIEW_LINES,
  isMultiLine,
  needsWarning,
  oneLineOf,
  previewOf,
} from './pastePolicy';

// When a paste is asked about (#697 step 5, the setting `multiLinePasteWarning`): `never` never asks, `always` asks for a paste of more than one line, and `auto` asks for one only when the program has NOT asked for bracketed
// paste (a program that did tells a paste from typing and decides for itself, so the warning would be a second question about what it already guards). One trailing newline does not make a paste of one line a paste of two:
// `echo hi` copied with its newline is one command. The dialog shows three lines of 30 characters (VS Code's shape), and what it shows is bounded by that, whatever the paste is (a megabyte of 20,000 lines is read for its first
// three lines and counted, never laid out).

describe('a paste of more than one line', () => {
  it.each([
    ['', false],
    ['one', false],
    ['one\n', false],
    ['one\r\n', false],
    ['one\r', false],
    ['one\ntwo', true],
    ['one\r\ntwo', true],
    ['one\rtwo', true],
    ['one\n\n', true],
    ['\none', true],
    ['\n', false],
    ['one\ntwo\n', true],
  ])('is %j: %s', (text, wanted) => {
    expect(isMultiLine(text)).toBe(wanted);
  });
});

describe('when the paste is asked about', () => {
  const MULTI = 'one\ntwo\nthree';

  it('never asks with the setting never, whatever the text and the program', () => {
    expect(needsWarning('never', MULTI, false)).toBe(false);
    expect(needsWarning('never', MULTI, true)).toBe(false);
  });

  it('asks with always for a paste of more than one line, bracketed paste or not, and never for one line', () => {
    expect(needsWarning('always', MULTI, false)).toBe(true);
    expect(needsWarning('always', MULTI, true)).toBe(true);
    expect(needsWarning('always', 'one line', false)).toBe(false);
    expect(needsWarning('always', 'one line\n', true)).toBe(false);
  });

  it('asks with auto for a paste of more than one line only when bracketed paste is off', () => {
    expect(needsWarning('auto', MULTI, false)).toBe(true);
    expect(needsWarning('auto', MULTI, true)).toBe(false);
    expect(needsWarning('auto', 'one line\n', false)).toBe(false);
  });
});

describe('what the dialog shows of a paste', () => {
  it('is the first three lines, each cut at 30 characters with an ellipsis, and how many lines there are more', () => {
    expect(PREVIEW_LINES).toBe(3);
    expect(PREVIEW_COLUMNS).toBe(30);
    const long = 'x'.repeat(45);
    expect(previewOf(`a\nb\n${long}\nd\ne\n`)).toEqual({
      lines: ['a', 'b', `${'x'.repeat(30)}…`],
      more: 2,
      total: 5,
    });
    expect(previewOf('a\r\nb\r\nc\r\nd')).toEqual({ lines: ['a', 'b', 'c'], more: 1, total: 4 });
    expect(previewOf('a\rb')).toEqual({ lines: ['a', 'b'], more: 0, total: 2 });
  });

  it('does not count the one trailing newline as a line', () => {
    expect(previewOf('a\nb\n')).toEqual({ lines: ['a', 'b'], more: 0, total: 2 });
  });

  it('keeps a line of exactly 30 characters whole, and cuts one of 31', () => {
    expect(previewOf(`${'y'.repeat(30)}\nz`).lines[0]).toBe('y'.repeat(30));
    expect(previewOf(`${'y'.repeat(31)}\nz`).lines[0]).toBe(`${'y'.repeat(30)}…`);
  });

  it('cuts by characters and not by UTF-16 units: an emoji is not split in the middle', () => {
    const text = `${'😀'.repeat(31)}\nb`;
    const [first] = previewOf(text).lines;
    expect(first).toBe(`${'😀'.repeat(30)}…`);
  });

  it('shows control characters as their pictures, so that a line is never drawn as something it is not (ESC, a tab, a bell)', () => {
    expect(previewOf('a\u001b[31mb\tc\u0007\nd').lines[0]).toBe('a␛[31mb␉c␇');
  });

  it('is bounded for a paste of a megabyte and 20,000 lines: it counts the lines and keeps three of 30 characters', () => {
    const text = Array.from(
      { length: 20_000 },
      (_, index) => `${String(index)} ${'z'.repeat(40)}`,
    ).join('\n');
    expect(text.length).toBeGreaterThan(800_000);
    const shown = previewOf(text);
    expect(shown.total).toBe(20_000);
    expect(shown.more).toBe(19_997);
    expect(shown.lines.join('').length).toBeLessThanOrEqual(3 * (PREVIEW_COLUMNS + 1));
  });
});

describe('a paste as one line', () => {
  it('is the lines joined by one space each, the one trailing newline dropped', () => {
    expect(oneLineOf('one\ntwo\nthree\n')).toBe('one two three');
    expect(oneLineOf('one\r\ntwo')).toBe('one two');
    expect(oneLineOf('one\rtwo')).toBe('one two');
    expect(oneLineOf('one')).toBe('one');
  });

  it('keeps empty lines out of the spaces it makes: no run of spaces for a blank line', () => {
    expect(oneLineOf('one\n\n\ntwo')).toBe('one two');
  });

  it('never has a line break in it', () => {
    expect(oneLineOf('a\nb\r\nc\rd\u2028e\u2029f')).not.toMatch(/[\r\n\u2028\u2029]/);
  });
});
