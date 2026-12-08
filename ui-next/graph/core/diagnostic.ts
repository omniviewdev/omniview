import type { CodeEditorMarker } from '@omniviewdev/kit';
import type { GraphHistoryDiagnostic } from '@omniviewdev/runtime/models';

// Where a refused statement is wrong, in the editor's terms. The history counts a line from one and a column from one in Unicode code points; the editor counts a column in UTF-16 code units, so a character outside the basic plane (an emoji, a rare
// ideograph) before the fault moves the fault one unit to the right of where the history counted it, and a mark that combines with the letter before it is a code point of its own and one unit.

/** The text as it is sent to the history, and as the history numbers its lines: every line break is a line feed. */
export const normalised = (text: string): string => text.replace(/\r\n?/gu, '\n');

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
 * The markers a refusal makes in the text that was sent: one over the character the history points at, or over the whole line when it names a line and no column, and none when it names no line, or one the text does not have (the message
 * is then shown as text). A place past the end of the line is the line's last character.
 */
export function markersOf(diagnostic: GraphHistoryDiagnostic, sent: string): readonly CodeEditorMarker[] {
  const line = diagnostic.line < 1 ? undefined : normalised(sent).split('\n')[diagnostic.line - 1];
  if (line === undefined) {
    return [];
  }

  const marker = { startLineNumber: diagnostic.line, severity: 'error', message: diagnostic.message } as const;
  if (diagnostic.column < 1) {
    return [{ ...marker, startColumn: 1, endColumn: Math.max(line.length, 1) + 1 }];
  }

  const start = utf16Column(line, diagnostic.column);
  const point = line.codePointAt(start - 1);
  if (point !== undefined) {
    return [{ ...marker, startColumn: start, endColumn: start + (point > 0xffff ? 2 : 1) }];
  }

  // Past the end: the last character of the line, which is one code point and may be two units.
  const last = Array.from(line).at(-1)?.length ?? 1;
  return [{ ...marker, startColumn: Math.max(start - last, 1), endColumn: Math.max(start, 2) }];
}
