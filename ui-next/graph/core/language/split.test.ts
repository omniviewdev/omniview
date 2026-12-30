import { describe, expect, it } from 'vitest';
import { partOf, segmentsOf, statementAt, statementsOf } from './split';

/** The parts of a text exactly as they stand in it: nothing is trimmed, so what the host is sent is what the person wrote. */
const slices = (text: string): string[] =>
  statementsOf(text).map(({ start, end }) => text.slice(start, end));

describe('the statements of a text', () => {
  it('are cut at a semicolon, each exactly as written between the terminators, and without its own terminator', () => {
    expect(slices('MATCH (a) RETURN a;\n  MATCH (b) RETURN b ;  ')).toEqual([
      'MATCH (a) RETURN a',
      '\n  MATCH (b) RETURN b ',
    ]);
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
    expect(slices('MATCH (a) RETURN a;; MATCH (b) RETURN b')).toEqual([
      'MATCH (a) RETURN a',
      ' MATCH (b) RETURN b',
    ]);
  });

  it('do not end at a semicolon in a string, in a name in backticks, or in a comment', () => {
    expect(
      slices('MATCH (n) WHERE n.name = \'a;b\' RETURN n; MATCH (m) WHERE m.name = "c;d" RETURN m'),
    ).toEqual([
      "MATCH (n) WHERE n.name = 'a;b' RETURN n",
      ' MATCH (m) WHERE m.name = "c;d" RETURN m',
    ]);
    expect(slices('MATCH (n:`odd;kind`) RETURN n; RETURN 1')).toEqual([
      'MATCH (n:`odd;kind`) RETURN n',
      ' RETURN 1',
    ]);
    expect(slices('MATCH (n) // one; two\nRETURN n; /* three; */ RETURN 2')).toEqual([
      'MATCH (n) // one; two\nRETURN n',
      ' /* three; */ RETURN 2',
    ]);
  });

  it('read an escaped quote and a doubled backtick as part of what they are in', () => {
    expect(slices("RETURN 'it\\'s; here'; RETURN 2")).toEqual([
      "RETURN 'it\\'s; here'",
      ' RETURN 2',
    ]);
    expect(slices('MATCH (n:`a``;b`) RETURN n; RETURN 2')).toEqual([
      'MATCH (n:`a``;b`) RETURN n',
      ' RETURN 2',
    ]);
  });

  it('keep a comment, whether it comes before the statement, after its last word, or after its terminator, with the statement it is next to', () => {
    expect(slices('MATCH (n) RETURN n /* note */; RETURN 2')).toEqual([
      'MATCH (n) RETURN n /* note */',
      ' RETURN 2',
    ]);
    expect(slices('// the first\nRETURN 1; // about the second\nRETURN 2; // the end')).toEqual([
      '// the first\nRETURN 1',
      ' // about the second\nRETURN 2',
    ]);
  });

  it('keep every character the host validates: a line separator or a next line is not space to cut away', () => {
    expect(slices('RETURN 1\u2028; RETURN 2\u0085;\u2029RETURN 3')).toEqual([
      'RETURN 1\u2028',
      ' RETURN 2\u0085',
      '\u2029RETURN 3',
    ]);
  });

  it('keep a string that is never closed as the rest of the statement', () => {
    expect(slices("RETURN 1; RETURN 'open; RETURN 3")).toEqual([
      'RETURN 1',
      " RETURN 'open; RETURN 3",
    ]);
  });

  it('count offsets in UTF-16 units of the text it is given, line breaks of any kind included', () => {
    const text = "RETURN '😀';\r\nRETURN 2";
    const [first, second] = statementsOf(text);

    expect(text.slice(first?.start, first?.end)).toBe("RETURN '😀'");
    expect(text.slice(second?.start, second?.end)).toBe('\r\nRETURN 2');
  });
});

describe('the pieces of any text', () => {
  /** A fixed pseudo-random sequence: the same texts on every run. */
  const next = ((seed) => () => {
    seed = (Math.imul(seed, 1_103_515_245) + 12_345) >>> 0;
    return seed / 2 ** 32;
  })(20_261_221);
  const PIECES = [
    'a',
    ' ',
    '\n',
    '\r\n',
    '\r',
    '\u2028',
    '\u2029',
    '\u0085',
    ';',
    ';',
    "'",
    '"',
    '`',
    '``',
    '/*',
    '*/',
    '//',
    '\\',
    'é',
    '😀',
    'MATCH (n) ',
    'RETURN 1',
  ];
  const texts = Array.from({ length: 400 }, () =>
    Array.from(
      { length: Math.floor(next() * 24) },
      () => PIECES[Math.floor(next() * PIECES.length)],
    ).join(''),
  );

  it('put back, with the terminators between them, make the text byte for byte', () => {
    for (const text of texts) {
      const segments = segmentsOf(text);
      expect(
        segments.map(({ start, end }) => text.slice(start, end)).join(';'),
        JSON.stringify(text),
      ).toBe(text);
    }
  });

  it('hold each statement as a piece of them, and a piece is a statement only when it holds a word of the language', () => {
    for (const text of texts) {
      const segments = segmentsOf(text);
      for (const statement of statementsOf(text)) {
        expect(
          segments.some(
            ({ start, end, code }) => code && start === statement.start && end === statement.end,
          ),
          JSON.stringify(text),
        ).toBe(true);
        expect(
          statement.start <= statement.first &&
            statement.first < statement.end &&
            statement.end <= statement.through,
          JSON.stringify(text),
        ).toBe(true);
      }
    }
  });

  it('are sent as the highlighted text: a part is exactly the substring it names, for a caret and for a selection', () => {
    for (const text of texts) {
      for (const caret of [0, Math.floor(text.length / 2), text.length]) {
        const part = partOf(text, { start: caret, end: caret });
        if (part !== undefined) {
          expect(
            statementsOf(text).some(({ start, end }) => start === part.start && end === part.end),
            JSON.stringify([text, caret]),
          ).toBe(true);
        }
      }

      const from = Math.floor(next() * (text.length + 1));
      const to = Math.floor(next() * (text.length + 1));
      const [start, end] = [Math.min(from, to), Math.max(from, to)];
      const part = partOf(text, { start: from, end: to });
      if (start < end) {
        expect(
          part === undefined ? undefined : text.slice(part.start, part.end),
          JSON.stringify([text, from, to]),
        ).toBe(text.slice(start, end).trim() === '' ? '' : text.slice(start, end));
      }
    }
  });
});

describe('the statement at a caret', () => {
  const text = 'RETURN 1;\nRETURN 22 ;\n\nRETURN 333';
  const spans = statementsOf(text);
  const at = (caret: number): string | undefined => {
    const found = statementAt(spans, caret);
    return found === undefined ? undefined : text.slice(found.first, found.end).trim();
  };

  it('is the one whose words and terminator hold the caret, the ends included', () => {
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
    expect(statementAt(statementsOf('   RETURN 1'), 0)).toMatchObject({
      start: 0,
      first: 3,
      end: 11,
    });
  });

  it('is none for a text with no statement', () => {
    expect(statementAt([], 0)).toBeUndefined();
  });
});

describe('the part of a text that a run covers', () => {
  it('is the selection exactly as it is highlighted, space and comments included, even when the text holds one statement', () => {
    const text = 'MATCH (n) RETURN n; ';
    expect(partOf(text, { start: 0, end: 9 })).toEqual({ start: 0, end: 9 });
    expect(partOf(text, { start: 5, end: 12 })).toEqual({ start: 5, end: 12 });
    expect(partOf(text, { start: 9, end: 6 })).toEqual({ start: 6, end: 9 });
  });

  it('is nothing for a selection of space only, and never the text around it', () => {
    const text = 'RETURN 1; \n RETURN 2';
    expect(partOf(text, { start: 9, end: 12 })).toEqual({ start: 9, end: 9 });
    expect(partOf('RETURN 1;\u2028RETURN 2', { start: 9, end: 10 })).toEqual({ start: 9, end: 9 });
  });

  it('is the statement at the caret when the text holds more than one, and none (the whole text) when it holds one', () => {
    const text = 'RETURN 1; RETURN 2';
    expect(partOf(text, { start: 14, end: 14 })).toEqual({ start: 9, end: 18 });
    expect(partOf(text, { start: 2, end: 2 })).toEqual({ start: 0, end: 8 });
    expect(partOf('RETURN 1;', { start: 2, end: 2 })).toBeUndefined();
    expect(partOf('RETURN 1', undefined)).toBeUndefined();
  });

  it('is the statement at the start of the text when no caret is known', () => {
    expect(partOf('RETURN 1; RETURN 2', undefined)).toEqual({ start: 0, end: 8 });
  });

  it('keeps a selection that lies beyond the text inside it', () => {
    expect(partOf('RETURN 1', { start: 2, end: 400 })).toEqual({ start: 2, end: 8 });
  });
});
