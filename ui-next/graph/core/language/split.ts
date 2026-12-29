import { lex } from './lexer';

// A text of the Query view may hold several statements, each ended by `;`. The editor reads a statement as the history does (strings, names in backticks and comments are one piece each, so a `;` in one of them ends nothing), and this cuts the text at the
// `;` that are left. Offsets are those of UTF-16 units of the text it is given, which is the editor's. Nothing here trims, rewrites or drops a character: a part is exactly the substring it names, because the host validates what it is sent (a comment, a line
// terminator it does not take), and it must see what the person wrote. All pure.

/** A piece of a text between two terminators, from `start` to `end` (not included), exactly as written, without the terminator that ends it. Put back with `;` between them, the pieces are the text. `code` is whether it holds a piece that is no comment. */
export type Segment = {
  readonly start: number;
  readonly end: number;
  readonly code: boolean;
  readonly first: number;
};

/** A segment that holds something to run. `first` is where its first piece starts (a comment before the statement counts), and `through` is where its terminator ends (`end` when it has none): a caret from `first` up to there is at the statement. */
export type Statement = {
  readonly start: number;
  readonly end: number;
  readonly first: number;
  readonly through: number;
};

/** A place in a text: a caret when `start` and `end` are the same, else a selection (either way round). */
export type Range = { readonly start: number; readonly end: number };

/** Every piece of `text` between terminators, in order: one more than there are terminators, and empty ones too. */
export function segmentsOf(text: string): readonly Segment[] {
  const segments: Segment[] = [];
  let start = 0;
  let first = -1;
  let code = false;
  const close = (end: number): void => {
    segments.push({ start, end, code, first: first < 0 ? end : first });
  };

  for (const token of lex(text).tokens) {
    if (
      token.kind === 'punct' &&
      text.charAt(token.start) === ';' &&
      token.end - token.start === 1
    ) {
      close(token.start);
      start = token.end;
      first = -1;
      code = false;
      continue;
    }

    if (first < 0) {
      first = token.start;
    }

    code ||= token.kind !== 'comment';
  }

  close(text.length);
  return segments;
}

/**
 * The statements of `text`, in order: the pieces between terminators that hold a word of the language. A piece of nothing but comments and space is no statement, and neither is what lies between two terminators. A string, name or comment that is never closed
 * holds the rest of the text.
 */
export function statementsOf(text: string): readonly Statement[] {
  return segmentsOf(text).flatMap(({ start, end, code, first }): Statement[] =>
    code ? [{ start, end, first, through: text.charAt(end) === ';' ? end + 1 : end }] : [],
  );
}

/**
 * The statement a caret is at: the first whose words and terminator hold the caret (so a caret between two with nothing between is at the first); else the last one that starts before it (the caret is in the space or the comment after a terminator, which is
 * between two); else the first (the caret is before them all). None when there is no statement.
 */
export function statementAt(
  statements: readonly Statement[],
  caret: number,
): Statement | undefined {
  return (
    statements.find((statement) => statement.first <= caret && caret <= statement.through) ??
    statements.findLast((statement) => statement.first <= caret) ??
    statements[0]
  );
}

/**
 * What a run covers, as the part of `text` it reads: a selection exactly as it is highlighted, else the statement at the caret when the text holds more than one; none when the whole text is what to run. A selection of nothing but space is an empty range:
 * nothing to run, and never the text around it. With no caret known, the caret is at the start.
 */
export function partOf(text: string, selection: Range | undefined): Range | undefined {
  const [from, to] =
    selection === undefined
      ? [0, 0]
      : [Math.min(selection.start, selection.end), Math.max(selection.start, selection.end)];
  const [start, end] = [Math.min(from, text.length), Math.min(to, text.length)];
  if (start < end) {
    return text.slice(start, end).trim() === '' ? { start, end: start } : { start, end };
  }

  const statements = statementsOf(text);
  if (statements.length < 2) {
    return undefined;
  }

  const at = statementAt(statements, start);
  return at === undefined ? undefined : { start: at.start, end: at.end };
}
