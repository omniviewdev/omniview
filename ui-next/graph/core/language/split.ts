import { lex } from './lexer';

// A text of the Query view may hold several statements, each ended by `;`. The editor reads a statement as the history does (strings, names in backticks and comments are one piece each, so a `;` in one of them ends nothing), and this cuts the text at the
// `;` that are left. Offsets are those of UTF-16 units of the text it is given, which is the editor's: nothing here changes a line break. All pure.

/** A statement of a text: from `start` to `end` (not included), without the space around it and without its terminator. `through` is where the terminator ends (`end` when it has none): a caret up to it is at the statement. */
export type Statement = { readonly start: number; readonly end: number; readonly through: number };

/** A place in a text: a caret when `start` and `end` are the same, else a selection (either way round). */
export type Range = { readonly start: number; readonly end: number };

/**
 * The statements of `text`, in order. A comment before a statement belongs to it; a text, or the rest of one, that holds nothing but comments and space is no statement, and neither is what lies between two terminators. A string, name or comment that is
 * never closed holds the rest of the text.
 */
export function statementsOf(text: string): readonly Statement[] {
  const found: Statement[] = [];
  let first = -1;
  let last = -1;
  for (const token of lex(text).tokens) {
    if (token.kind === 'punct' && text.charAt(token.start) === ';' && token.end - token.start === 1) {
      if (last >= 0) {
        found.push({ start: first, end: last, through: token.end });
      }

      first = -1;
      last = -1;
      continue;
    }

    if (first < 0) {
      first = token.start;
    }

    if (token.kind !== 'comment') {
      last = token.end;
    }
  }

  if (last >= 0) {
    found.push({ start: first, end: last, through: last });
  }

  return found;
}

/**
 * The statement a caret is at: the first whose span, up to its terminator, holds the caret (so a caret between two with nothing between is at the first); else the last one that starts before it (the caret is in the space or the comment after a
 * terminator, which is between two); else the first (the caret is before them all). None when there is no statement.
 */
export function statementAt(statements: readonly Statement[], caret: number): Statement | undefined {
  return statements.find((statement) => statement.start <= caret && caret <= statement.through) ?? statements.findLast((statement) => statement.start <= caret) ?? statements[0];
}

/**
 * What a run covers, as the part of `text` it reads: a selection that holds something other than space (trimmed), else the statement at the caret when the text holds more than one; none when the whole text is what to run. With no caret known, the caret is at
 * the start.
 */
export function partOf(text: string, selection: Range | undefined): Range | undefined {
  const [from, to] = selection === undefined ? [0, 0] : [Math.min(selection.start, selection.end), Math.max(selection.start, selection.end)];
  const [start, end] = [Math.min(from, text.length), Math.min(to, text.length)];
  const chosen = text.slice(start, end);
  if (chosen.trim() !== '') {
    const lead = chosen.length - chosen.trimStart().length;
    return { start: start + lead, end: start + lead + chosen.trim().length };
  }

  const statements = statementsOf(text);
  if (statements.length < 2) {
    return undefined;
  }

  const at = statementAt(statements, start);
  return at === undefined ? undefined : { start: at.start, end: at.end };
}
