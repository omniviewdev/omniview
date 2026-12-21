import { describe, expect, it } from 'vitest';
import { partOf, statementAt, statementsOf } from './split';

const slices = (text: string): string[] => statementsOf(text).map(({ start, end }) => text.slice(start, end));

describe('the statements of a text', () => {
  it('are cut at a semicolon and each is trimmed of space and of its terminator', () => {
    expect(slices('MATCH (a) RETURN a;\n  MATCH (b) RETURN b ;  ')).toEqual(['MATCH (a) RETURN a', 'MATCH (b) RETURN b']);
  });

  it('are one for a text with no semicolon, and one for a text with a trailing terminator only', () => {
    expect(slices('MATCH (a) RETURN a')).toEqual(['MATCH (a) RETURN a']);
    expect(slices('MATCH (a) RETURN a;')).toEqual(['MATCH (a) RETURN a']);
  });

  it('are none for a text that is empty, space, terminators, or comments', () => {
    expect(statementsOf('')).toEqual([]);
    expect(statementsOf(' \n ')).toEqual([]);
    expect(statementsOf(';;')).toEqual([]);
    expect(statementsOf('// nothing\n/* here */')).toEqual([]);
  });

  it('leave out an empty tail, and an empty statement between two terminators', () => {
    expect(slices('MATCH (a) RETURN a;\n\n')).toEqual(['MATCH (a) RETURN a']);
    expect(slices('MATCH (a) RETURN a;; MATCH (b) RETURN b')).toEqual(['MATCH (a) RETURN a', 'MATCH (b) RETURN b']);
  });

  it('do not end at a semicolon in a string, in a name in backticks, or in a comment', () => {
    expect(slices('MATCH (n) WHERE n.name = \'a;b\' RETURN n; MATCH (m) WHERE m.name = "c;d" RETURN m')).toEqual(['MATCH (n) WHERE n.name = \'a;b\' RETURN n', 'MATCH (m) WHERE m.name = "c;d" RETURN m']);
    expect(slices('MATCH (n:`odd;kind`) RETURN n; RETURN 1')).toEqual(['MATCH (n:`odd;kind`) RETURN n', 'RETURN 1']);
    expect(slices('MATCH (n) // one; two\nRETURN n; /* three; */ RETURN 2')).toEqual(['MATCH (n) // one; two\nRETURN n', '/* three; */ RETURN 2']);
  });

  it('read an escaped quote and a doubled backtick as part of what they are in', () => {
    expect(slices('RETURN \'it\\\'s; here\'; RETURN 2')).toEqual(['RETURN \'it\\\'s; here\'', 'RETURN 2']);
    expect(slices('MATCH (n:`a``;b`) RETURN n; RETURN 2')).toEqual(['MATCH (n:`a``;b`) RETURN n', 'RETURN 2']);
  });

  it('hold a comment before a statement as part of that statement, and a comment after the last one as none', () => {
    expect(slices('// the first\nRETURN 1; // about the second\nRETURN 2; // the end')).toEqual(['// the first\nRETURN 1', '// about the second\nRETURN 2']);
  });

  it('keep a string that is never closed as the rest of the statement', () => {
    expect(slices('RETURN 1; RETURN \'open; RETURN 3')).toEqual(['RETURN 1', 'RETURN \'open; RETURN 3']);
  });

  it('count offsets in UTF-16 units of the text it is given, line breaks of any kind included', () => {
    const text = 'RETURN \'😀\';\r\nRETURN 2';
    const [first, second] = statementsOf(text);

    expect(text.slice(first?.start, first?.end)).toBe('RETURN \'😀\'');
    expect(text.slice(second?.start, second?.end)).toBe('RETURN 2');
  });
});

describe('the statement at a caret', () => {
  const text = 'RETURN 1;\nRETURN 22 ;\n\nRETURN 333';
  const spans = statementsOf(text);
  const at = (caret: number): string | undefined => {
    const found = statementAt(spans, caret);
    return found === undefined ? undefined : text.slice(found.start, found.end);
  };

  it('is the one whose span holds the caret, the ends of the span included', () => {
    expect(at(0)).toBe('RETURN 1');
    expect(at(4)).toBe('RETURN 1');
    expect(at(8)).toBe('RETURN 1');
    expect(at(10)).toBe('RETURN 22');
    expect(at(text.indexOf('333') + 1)).toBe('RETURN 333');
    expect(at(text.length)).toBe('RETURN 333');
  });

  it('is the first of two when the caret is between them, at the terminator or in the space after it', () => {
    expect(at(9)).toBe('RETURN 1');
    expect(at(text.indexOf(';\n\n') + 1)).toBe('RETURN 22');
    expect(at(text.indexOf('\n\nRETURN 333') + 1)).toBe('RETURN 22');
    expect(at(text.indexOf('RETURN 333') - 1)).toBe('RETURN 22');
  });

  it('is the first of two with no space between them, and the first statement for a caret before it', () => {
    const packed = statementsOf('a;b');
    expect(statementAt(packed, 2)).toMatchObject({ start: 0, end: 1 });
    expect(statementAt(statementsOf('   RETURN 1'), 0)).toMatchObject({ start: 3, end: 11 });
  });

  it('is none for a text with no statement', () => {
    expect(statementAt([], 0)).toBeUndefined();
  });
});

describe('the part of a text that a run covers', () => {
  it('is the selection when there is one, trimmed, even when the text holds one statement', () => {
    const text = 'MATCH (n) RETURN n;  ';
    expect(partOf(text, { start: 0, end: 9 })).toEqual({ start: 0, end: 9 });
    expect(partOf(text, { start: 5, end: 12 })).toEqual({ start: 6, end: 12 });
    expect(partOf(text, { start: 9, end: 6 })).toEqual({ start: 6, end: 9 });
  });

  it('is the statement at the caret when the text holds more than one, and none (the whole text) when it holds one', () => {
    const text = 'RETURN 1; RETURN 2';
    expect(partOf(text, { start: 14, end: 14 })).toEqual({ start: 10, end: 18 });
    expect(partOf(text, { start: 2, end: 2 })).toEqual({ start: 0, end: 8 });
    expect(partOf('RETURN 1;', { start: 2, end: 2 })).toBeUndefined();
    expect(partOf('RETURN 1', undefined)).toBeUndefined();
  });

  it('is the statement at the start of the text when no caret is known, and ignores a selection of space only', () => {
    const text = 'RETURN 1; RETURN 2';
    expect(partOf(text, undefined)).toEqual({ start: 0, end: 8 });
    expect(partOf(text, { start: 9, end: 10 })).toEqual({ start: 0, end: 8 });
  });

  it('keeps a selection that lies beyond the text inside it', () => {
    expect(partOf('RETURN 1', { start: 2, end: 400 })).toEqual({ start: 2, end: 8 });
  });
});
