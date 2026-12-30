import { describe, expect, it } from 'vitest';
import { inWhole, markersOf, normalised, rawOffset, utf16Column } from './diagnostic';

// Where a refusal points, in the editor's columns: the history counts code points from one and the editor counts UTF-16 units from one. Each test names a text the two count differently, or the same.

const refused = (line: number, column: number, message = 'Unexpected character.') => ({
  message,
  line,
  column,
});

/** The text of the line up to a marker's start and what it covers, to read a marker as a person would: the characters it is over. */
const covered = (
  text: string,
  marker: {
    readonly startLineNumber: number;
    readonly startColumn: number;
    readonly endColumn?: number | undefined;
  },
): string =>
  (normalised(text).split('\n')[marker.startLineNumber - 1] ?? '').slice(
    marker.startColumn - 1,
    (marker.endColumn ?? marker.startColumn + 1) - 1,
  );

describe('the text that is sent', () => {
  it('has a line feed for every line break: a pair and a lone carriage return too, so the lines are the lines the history counts', () => {
    expect(normalised('a\r\nb\rc\nd\r\n\r\ne')).toBe('a\nb\nc\nd\n\ne');
  });
});

describe('a column counted in code points, as the editor counts it', () => {
  it.each([
    ['ASCII, one unit each', 'MATCH (n', 8, 8],
    ['letters in the basic plane that are not ASCII, one unit each', 'ÅÄÖ é 汉字 x', 9, 9],
    ['a character outside the basic plane, two units', 'a😀b', 3, 4],
    ['two of them before the place', '😀😀x', 3, 5],
    ['a mark that combines, a code point of its own and one unit', 'e\u0301e\u0301e\u0301x', 7, 7],
    ['a family emoji, joined: each person and each joiner is a code point', '👨‍👩x', 5, 7],
    ['the first column', 'abc', 1, 1],
    ['the column just past the end of the line', 'abc', 4, 4],
    ['a column far past the end of the line is the column after its last unit', 'a😀', 40, 4],
    ['a column that is not one, from the history that does not know it', 'abc', 0, 1],
  ])('is %s', (_say, line, column, units) => {
    expect(utf16Column(line, column)).toBe(units);
  });
});

describe('the markers of a refusal', () => {
  it('are one over the character it points at, for a statement of one line', () => {
    const text = 'MATCH (n:Widget) RETRUN n';
    const [marker, ...more] = markersOf(refused(1, 18), text);

    expect(more).toEqual([]);
    expect(marker).toMatchObject({
      startLineNumber: 1,
      startColumn: 18,
      endColumn: 19,
      severity: 'error',
      message: 'Unexpected character.',
    });
    expect(covered(text, marker ?? { startLineNumber: 0, startColumn: 0 })).toBe('R');
  });

  it('count the lines of the text as the history does, whatever the line breaks of the text were', () => {
    const text = 'MATCH (n)\r\nWHERE n.name = $x\r\nRETURN n.\rname';
    const [marker] = markersOf(refused(3, 9), text);

    expect(marker).toMatchObject({ startLineNumber: 3, startColumn: 9 });
    expect(covered(text, marker ?? { startLineNumber: 0, startColumn: 0 })).toBe('.');
  });

  it('move to the right of each character outside the basic plane that comes before the fault on its line, and are over that character when it is the fault', () => {
    const before = "MATCH (n) WHERE n.name = '😀😀' AND ";
    const text = `${before}¤`;
    // The code point of the fault is counted with each emoji as one, and the editor counts each as two units.
    const [marker] = markersOf(refused(1, Array.from(before).length + 1), text);

    expect(marker?.startColumn).toBe(before.length + 1);
    expect(covered(text, marker ?? { startLineNumber: 0, startColumn: 0 })).toBe('¤');

    const [onEmoji] = markersOf(
      refused(1, Array.from("MATCH (n) WHERE n.name = '").length + 1),
      text,
    );
    expect(onEmoji?.endColumn).toBe((onEmoji?.startColumn ?? 0) + 2);
    expect(covered(text, onEmoji ?? { startLineNumber: 0, startColumn: 0 })).toBe('😀');
  });

  it('count a mark that combines as a column of its own', () => {
    const text = 'RETURN "e\u0301e\u0301" ?';
    const column = Array.from('RETURN "e\u0301e\u0301" ').length + 1;
    const [marker] = markersOf(refused(1, column), text);

    expect(covered(text, marker ?? { startLineNumber: 0, startColumn: 0 })).toBe('?');
  });

  it('cover the whole line when the refusal names a line and no column', () => {
    const [marker] = markersOf(refused(2, 0), 'MATCH (n)\nRETURN n LIMIT');

    expect(marker).toMatchObject({ startLineNumber: 2, startColumn: 1, endColumn: 15 });
  });

  it('are over the last character of the line when the place is past its end, which may be a character of two units', () => {
    expect(markersOf(refused(1, 9), 'MATCH (n')[0]).toMatchObject({ startColumn: 8, endColumn: 9 });
    expect(markersOf(refused(1, 9), 'MATCH 😀')[0]).toMatchObject({ startColumn: 7, endColumn: 9 });
  });

  it('are none when the refusal names no line, or a line the text does not have: the message is the answer, and it is shown as text', () => {
    expect(markersOf(refused(0, 0), 'MATCH (n')).toEqual([]);
    expect(markersOf(refused(0, 5), 'MATCH (n')).toEqual([]);
    expect(markersOf(refused(4, 1), 'MATCH (n\nRETURN n')).toEqual([]);
  });

  it('are over a line that is empty', () => {
    expect(markersOf(refused(2, 1), 'MATCH (n)\n')[0]).toMatchObject({
      startLineNumber: 2,
      startColumn: 1,
    });
  });

  it('are at the line of the text and the column of the character on that line however long the line is: an editor that wraps the line draws the marker under the same character', () => {
    // A line of more than 400 units, which the editor draws as several lines at any width, with a character outside the basic plane before the fault.
    const before = `MATCH (n) WHERE n.name = '😀' AND ${'n.size > 1 AND '.repeat(28)}`;
    const text = `${before}¤ RETURN n\nRETURN m`;
    const [marker] = markersOf(refused(1, Array.from(before).length + 1), text);

    expect(before.length).toBeGreaterThan(400);
    expect(marker).toMatchObject({ startLineNumber: 1, startColumn: before.length + 1 });
    expect(covered(text, marker ?? { startLineNumber: 0, startColumn: 0 })).toBe('¤');
  });

  it('count the lines after a long line as the text does, and not as the editor draws them', () => {
    const text = `MATCH (n) WHERE ${'n.size > 1 AND '.repeat(40)}n.size > 2\nRETURN n.\nname`;
    const [marker] = markersOf(refused(2, 9), text);

    expect(marker).toMatchObject({ startLineNumber: 2, startColumn: 9 });
    expect(covered(text, marker ?? { startLineNumber: 0, startColumn: 0 })).toBe('.');
  });
});

describe('an offset of the text as it is sent, in the text as it is written', () => {
  it('counts a line break of two characters as one, and any other character as itself', () => {
    const text = 'a\r\nb\rc\nd😀e';
    for (let offset = 0; offset <= normalised(text).length; offset += 1) {
      const at = rawOffset(text, offset);
      expect(normalised(text.slice(0, at)).length, `offset ${offset}`).toBe(offset);
    }

    expect(rawOffset(text, 99)).toBe(text.length);
  });
});

describe('a refusal of a part of the text, said of the text', () => {
  const whole = 'RETURN 1;\n  😀 RETURN oops';
  const within = { text: whole, start: whole.indexOf('RETURN oops') };

  it('moves a place on the first line of the part by where the part starts on its line, in code points, and a place on a later line by the lines above it only', () => {
    expect(inWhole({ message: 'm', line: 1, column: 8 }, within)).toMatchObject({
      line: 2,
      column: 8 + 4,
    });
    expect(inWhole({ message: 'm', line: 3, column: 8 }, within)).toMatchObject({
      line: 4,
      column: 8,
    });
  });

  it('moves the end of a span as it moves the start, and leaves a column that is none and a diagnostic with no line', () => {
    expect(
      inWhole({ message: 'm', line: 1, column: 8, endLine: 1, endColumn: 12 }, within),
    ).toMatchObject({ line: 2, column: 12, endLine: 2, endColumn: 16 });
    expect(inWhole({ message: 'm', line: 1, column: 0 }, within)).toMatchObject({
      line: 2,
      column: 0,
    });
    expect(inWhole({ message: 'm', line: 0, column: 0 }, within)).toEqual({
      message: 'm',
      line: 0,
      column: 0,
    });
  });

  it('is marked where the part is in the text: the marker covers the same characters as the part’s own', () => {
    const [marker] = markersOf(inWhole({ message: 'm', line: 1, column: 8 }, within), whole);
    expect(covered(whole, marker ?? { startLineNumber: 0, startColumn: 0 })).toBe('o');
  });

  it('is the diagnostic as it is for a part that starts the text', () => {
    expect(
      inWhole({ message: 'm', line: 1, column: 4 }, { text: 'RETURN 1', start: 0 }),
    ).toMatchObject({ line: 1, column: 4 });
  });
});
