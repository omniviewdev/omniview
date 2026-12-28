import type { CodeEditorMarker } from '@omniviewdev/kit';
import type { GraphDiagnostic } from '@omniviewdev/runtime/models';

// Where a refused statement is wrong, in the editor's terms. The history counts a line from one and a column from one in Unicode code points; the editor counts a column in UTF-16 code units, so a character outside the basic plane (an emoji, a rare
// ideograph) before the fault moves the fault one unit to the right of where the history counted it, and a mark that combines with the letter before it is a code point of its own and one unit.

/** The text as it is sent to the history, and as the history numbers its lines: every line break is a line feed. */
export const normalised = (text: string): string => text.replace(/\r\n?/gu, '\n');

/** The statement of a run that was part of the text in the editor: the text of the editor (line breaks as line feeds), and where in it the part starts, as an offset in UTF-16 units of that text. */
export type Within = { readonly text: string; readonly start: number };

/** What the history says of a part of the text (it counts lines and columns from that part's start), said of the text it is part of, which is where the editor draws it. A diagnostic that names no line is left as it is. */
export function inWhole(diagnostic: GraphDiagnostic, within: Within): GraphDiagnostic {
  const lines = within.text.slice(0, within.start).split('\n');
  const above = lines.length - 1;
  const before = Array.from(lines.at(-1) ?? '').length;
  const { line, column, endLine, endColumn } = diagnostic;
  if (line < 1) {
    return diagnostic;
  }

  return {
    ...diagnostic,
    line: line + above,
    column: line === 1 && column >= 1 ? column + before : column,
    ...(endLine !== undefined && endLine >= 1
      ? {
          endLine: endLine + above,
          endColumn:
            endLine === 1 && endColumn !== undefined && endColumn >= 1
              ? endColumn + before
              : endColumn,
        }
      : {}),
  };
}

/** Where the character that is at `offset` in the text with every line break a line feed (`normalised`) is in `text` as it is written: a line break of two characters is one in the first and two in the second. */
export function rawOffset(text: string, offset: number): number {
  let seen = 0;
  for (let index = 0; index < text.length; index += 1) {
    if (seen === offset) {
      return index;
    }

    if (!(text.charAt(index) === '\r' && text.charAt(index + 1) === '\n')) {
      seen += 1;
    }
  }

  return text.length;
}

/** The column, in UTF-16 code units, of a column counted in code points (both from one). A column past the end of the line is the column after its last unit. */
export function utf16Column(line: string, column: number): number {
  let before = column - 1;
  let units = 0;
  for (const character of line) {
    if (before <= 0) {
      break;
    }

    units += character.length;
    before -= 1;
  }

  return units + 1;
}

/**
 * The markers a refusal makes in the text that was sent: one over the given span, else one character, or over the whole line when it names a line and no column, and none when it names no line, or one the text does not have (the message
 * is then shown as text). A place past the end of the line is the line's last character.
 */
export function markersOf(diagnostic: GraphDiagnostic, sent: string): readonly CodeEditorMarker[] {
  const lines = normalised(sent).split('\n');
  const line = lines[diagnostic.line - 1];
  if (line === undefined) {
    return [];
  }

  const message = diagnostic.code
    ? `${diagnostic.code}: ${diagnostic.message}`
    : diagnostic.message;
  const marker = { startLineNumber: diagnostic.line, severity: 'error', message } as const;
  if (diagnostic.column < 1) {
    return [{ ...marker, startColumn: 1, endColumn: Math.max(line.length, 1) + 1 }];
  }

  const start = utf16Column(line, diagnostic.column);
  const { endLine = 0, endColumn = 0 } = diagnostic;
  const lastLine = lines[endLine - 1];
  if (
    lastLine !== undefined &&
    endColumn > 0 &&
    (endLine > diagnostic.line || (endLine === diagnostic.line && endColumn > diagnostic.column))
  ) {
    return [
      {
        ...marker,
        startColumn: start,
        endLineNumber: endLine,
        endColumn: utf16Column(lastLine, endColumn),
      },
    ];
  }

  const point = line.codePointAt(start - 1);
  if (point !== undefined) {
    return [{ ...marker, startColumn: start, endColumn: start + (point > 0xffff ? 2 : 1) }];
  }

  // Past the end: the last character of the line, which is one code point and may be two units.
  const last = Array.from(line).at(-1)?.length ?? 1;
  return [{ ...marker, startColumn: Math.max(start - last, 1), endColumn: Math.max(start, 2) }];
}
