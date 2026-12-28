import { analyse, type Classified } from './context';

// Where the clauses that the page points at are in a statement, read with the language's own lexer and grammar, so that a word in a string, in a comment or in a name in backticks is never taken for one, and a word that the grammar reads as a name (a variable called
// `limit`) is not either. The page shows the statement's own `LIMIT` as a token that selects it, and the instant of its own `AS OF` where it reads one. All pure, and read from the text only.

/** A clause of a statement: where it is in the text (offsets of UTF-16 units, from `start` up to `end`), and what it says as it is written, its pieces apart by one space each. */
export type ClauseSpan = { readonly start: number; readonly end: number; readonly text: string };

/** The statement's `AS OF`: the clause, the time it names as it is written, and that time when it is one string (a time written out), without its quotes. */
export type AsOfSpan = ClauseSpan & {
  readonly operand: string;
  readonly literal: string | undefined;
};

/**
 * The statement's own `LIMIT` and its number or parameter (`LIMIT 50`, `limit $n`), as written. None when the statement has none that the grammar reads as one, and while the clause is being typed and has no number or parameter yet.
 */
export function limitOf(text: string): ClauseSpan | undefined {
  const { tokens } = analyse(text);
  const index = tokens.findIndex(
    (token) =>
      token.role === 'keyword' && token.after.clause === 'limit' && token.before.clause !== 'limit',
  );
  const keyword = tokens[index];
  const operand = tokens.slice(index + 1).find((token) => token.kind !== 'comment');
  if (
    keyword === undefined ||
    operand === undefined ||
    (operand.kind !== 'number' && operand.kind !== 'param')
  ) {
    return undefined;
  }

  return {
    start: keyword.start,
    end: operand.end,
    text: `${text.slice(keyword.start, keyword.end)} ${text.slice(operand.start, operand.end)}`,
  };
}

/**
 * The statement's own `AS OF` and the time it names: `AS OF '2026-12-01T10:00:00Z'`, `AS OF $at`, `AS OF now() - duration('PT1H')`. The operand is what stands between `OF` and the word that opens the pattern, comments left out, its pieces apart by one space each
 * (a time that is written with a call keeps its brackets as they are written). None when the statement has none, and while the clause is being typed and names nothing yet.
 */
export function asOfOf(text: string): AsOfSpan | undefined {
  const { tokens } = analyse(text);
  const of = tokens.findIndex(
    (token) =>
      token.role === 'keyword' && token.before.clause === 'asOfAs' && token.after.clause === 'asOf',
  );
  const as = tokens[of - 1];
  if (as === undefined) {
    return undefined;
  }

  const operand: Classified[] = [];
  for (const token of tokens.slice(of + 1)) {
    if (token.before.clause !== 'asOf' || token.after.clause !== 'asOf') {
      break;
    }

    if (token.kind !== 'comment') {
      operand.push(token);
    }
  }

  const first = operand[0];
  const last = operand.at(-1);
  if (first === undefined || last === undefined) {
    return undefined;
  }

  // Pieces apart by a space, except where the text has none between them: a call's brackets and a name's dot are one piece of the clause as it is written.
  const written = operand
    .map(
      (token, index) =>
        `${index > 0 && text.slice(operand[index - 1]?.end, token.start) !== '' ? ' ' : ''}${text.slice(token.start, token.end)}`,
    )
    .join('');
  const literal =
    operand.length === 1 && first.kind === 'string' && !first.open
      ? text.slice(first.start + 1, first.end - 1)
      : undefined;
  return { start: as.start, end: last.end, text: `AS OF ${written}`, operand: written, literal };
}
