import type { LexKind } from './lexer';
import { FUNCTION_NAMES } from './vocabulary';

// Where a statement is, and what a piece of it then is. The language reads a word as a keyword only where its grammar expects one (so a kind may be called `Match` or `Order`, and `RETURN match` returns a variable): this is that rule, as a small machine over
// the pieces of the text. It keeps the clause the statement is in, what the last piece was, and which brackets are open and what each holds, and for each piece it answers what the piece is and where the statement is after it. It never fails: a statement that is
// being typed is almost never a statement, and the machine goes on, taking a word that is not expected where it stands for a name. All pure.

/** The clause a statement is in, as the clauses of the grammar come one after the other: a statement, an `AS OF` time, a `MATCH` and what follows it, or a `CALL` and what follows it. */
export type Clause =
  | 'start'
  | 'explained'
  | 'asOfAs'
  | 'asOf'
  | 'match'
  | 'where'
  | 'return'
  | 'order'
  | 'limit'
  | 'call'
  | 'yield'
  | 'yieldWhere';

/** What the last piece was, so far as the next one is concerned. */
export type Prev =
  /** Nothing yet, or a `;`. */
  | 'start'
  /** A word of the grammar that is followed by an operand or a name: `MATCH`, `WHERE`, `RETURN`, `BY`, `LIMIT`, `CALL`, `YIELD`, `OF`, `AND`, `DISTINCT`, `EXPLAIN`. */
  | 'clause'
  /** An opening bracket. */
  | 'open'
  /** A value, or a name that is complete: it may be followed by an operator or by what comes after a value. */
  | 'value'
  /** An operator, or a comma: a value follows. */
  | 'operator'
  | 'dot'
  /** The colon of a label, of a type or of a key in a map. */
  | 'colon'
  | 'pipe'
  /** The `AS` of an alias: a name follows. */
  | 'as'
  /** A dash of a relationship, or the `<` or `>` of its arrow. */
  | 'dash'
  /** `ORDER`: `BY` follows. */
  | 'order'
  | 'is'
  | 'isNot'
  | 'starts'
  /** A name that a bracket follows: the call of a function or a procedure. */
  | 'callee'
  /** `shortestPath`: a path follows in brackets. */
  | 'pathCall';

/** What a bracket that is open holds: a node pattern, a relationship, a map, the arguments of a call, a path in `shortestPath`, a group of conditions, a list. */
export type FrameKind = 'node' | 'rel' | 'map' | 'call' | 'path' | 'group' | 'list';

/** Where a statement is. A value, never changed: the editor holds one at the end of each line. */
export type Position = {
  readonly clause: Clause;
  readonly prev: Prev;
  /** The open brackets, the innermost last. */
  readonly frames: readonly FrameKind[];
  /** An operator has been read in the condition that is being written: a value or an `AND` follows, and not another operator. */
  readonly sawOperator: boolean;
};

/** Where a statement starts. */
export const START: Position = { clause: 'start', prev: 'start', frames: [], sawOperator: false };

/** What a piece of a statement is, by the meaning that its colour and its completion go by. */
export type Role =
  | 'keyword'
  | 'function'
  | 'procedure'
  | 'type'
  | 'variable'
  | 'property'
  | 'key'
  | 'parameter'
  | 'string'
  | 'number'
  | 'comment'
  | 'operator'
  | 'plain';

/** The most brackets a position holds open: a statement nested deeper is refused, and a position stays small however the text is nested. */
const MOST_FRAMES = 32;

type Rule = { readonly after: Prev; readonly clause: Clause; readonly prev: Prev };

/** The words that open the next clause, by the clause the statement is in: what the last piece must have been, the clause, and what the word itself is then. */
const CLAUSES: Readonly<Record<Clause, Readonly<Record<string, Rule>>>> = {
  start: {
    EXPLAIN: { after: 'start', clause: 'explained', prev: 'clause' },
    AS: { after: 'start', clause: 'asOfAs', prev: 'clause' },
    MATCH: { after: 'start', clause: 'match', prev: 'clause' },
    CALL: { after: 'start', clause: 'call', prev: 'clause' },
  },
  explained: {
    AS: { after: 'clause', clause: 'asOfAs', prev: 'clause' },
    MATCH: { after: 'clause', clause: 'match', prev: 'clause' },
    CALL: { after: 'clause', clause: 'call', prev: 'clause' },
  },
  asOfAs: { OF: { after: 'clause', clause: 'asOf', prev: 'clause' } },
  asOf: {
    MATCH: { after: 'value', clause: 'match', prev: 'clause' },
    CALL: { after: 'value', clause: 'call', prev: 'clause' },
  },
  match: {
    WHERE: { after: 'value', clause: 'where', prev: 'clause' },
    RETURN: { after: 'value', clause: 'return', prev: 'clause' },
  },
  where: { RETURN: { after: 'value', clause: 'return', prev: 'clause' } },
  call: {
    YIELD: { after: 'value', clause: 'yield', prev: 'clause' },
    RETURN: { after: 'value', clause: 'return', prev: 'clause' },
  },
  yield: {
    WHERE: { after: 'value', clause: 'yieldWhere', prev: 'clause' },
    RETURN: { after: 'value', clause: 'return', prev: 'clause' },
  },
  yieldWhere: { RETURN: { after: 'value', clause: 'return', prev: 'clause' } },
  return: {
    ORDER: { after: 'value', clause: 'order', prev: 'order' },
    LIMIT: { after: 'value', clause: 'limit', prev: 'clause' },
  },
  order: { LIMIT: { after: 'value', clause: 'limit', prev: 'clause' } },
  limit: {},
};

/** The piece the machine reads: what the lexer says it is, its text, and the next significant token when it is a name. */
export type Piece = { readonly kind: LexKind; readonly text: string; readonly next: string };

export type Step = { readonly role: Role; readonly position: Position };

/** The innermost bracket that is open, if any. */
export const top = (position: Position): FrameKind | undefined => position.frames.at(-1);

/** Whether a node pattern may begin here: in the pattern of a `MATCH`, and in the path that `shortestPath` holds. */
const atPattern = (position: Position): boolean =>
  (position.clause === 'match' && position.frames.length === 0) || top(position) === 'path';

/** Whether a value is what the next piece must be: after a word that is followed by an operand, an opening bracket, an operator, the colon of a key in a map. */
export const wantsValue = (position: Position): boolean =>
  position.prev === 'clause' ||
  position.prev === 'open' ||
  position.prev === 'operator' ||
  (position.prev === 'colon' && top(position) === 'map');

const inCondition = (position: Position): boolean =>
  (position.clause === 'where' || position.clause === 'yieldWhere') &&
  (top(position) === undefined || top(position) === 'group');

const named = (position: Position, role: Role, next: string, called = false): Step => ({
  role,
  position: { ...position, prev: called && next === '(' ? 'callee' : 'value' },
});

/** What a name is where the grammar expects a name, which a word and a name in backticks alike are, and never a keyword. `null`: a name is not what is expected here. */
function nameAt(position: Position, next: string): Step | null {
  const frame = top(position);
  // Each part of a MATCH can bind its path. Even `true = (...)` names a variable.
  if (position.clause === 'match' && frame === undefined && next === '=') {
    return named(position, 'variable', next);
  }

  if (
    position.clause === 'call' &&
    frame === undefined &&
    (position.prev === 'clause' || position.prev === 'dot')
  ) {
    return named(position, 'procedure', next, true);
  }

  if (position.prev === 'dot') {
    return named(position, 'property', next);
  }

  if (
    (position.prev === 'colon' || position.prev === 'pipe') &&
    (frame === 'node' || frame === 'rel')
  ) {
    return named(position, 'type', next);
  }

  if (position.prev === 'as') {
    return named(position, 'variable', next);
  }

  if (position.prev === 'open' && (frame === 'node' || frame === 'rel')) {
    return named(position, 'variable', next);
  }

  if (
    frame === 'map' &&
    (position.prev === 'open' || position.prev === 'operator') &&
    next === ':'
  ) {
    return named(position, 'key', next);
  }

  return null;
}

const literal = (upper: string): boolean =>
  upper === 'TRUE' || upper === 'FALSE' || upper === 'NULL';

/** A word where the grammar may expect a keyword: whether it is one, or a function, or a name. */
function wordAt(position: Position, text: string, next: string): Step {
  const expected = nameAt(position, next);
  if (expected !== null) {
    return expected;
  }

  // Only ASCII words are keywords. Unicode folding can turn a binding such as `falſe` into a literal.
  const upper = /^[a-zA-Z]+$/u.test(text) ? text.toUpperCase() : '';
  const frame = top(position);
  const table = CLAUSES[position.clause];
  const clause = frame === undefined && Object.hasOwn(table, upper) ? table[upper] : undefined;
  if (clause?.after === position.prev) {
    return {
      role: 'keyword',
      position: { ...position, clause: clause.clause, prev: clause.prev, sawOperator: false },
    };
  }

  const keyword = (prev: Prev, sawOperator = position.sawOperator): Step => ({
    role: 'keyword',
    position: { ...position, prev, sawOperator },
  });
  if (inCondition(position) && position.prev === 'value') {
    if (upper === 'AND') {
      return keyword('clause', false);
    }

    if (!position.sawOperator) {
      if (upper === 'IN') {
        return keyword('operator', true);
      }

      if (upper === 'STARTS') {
        return keyword('starts', true);
      }

      if (upper === 'IS') {
        return keyword('is', true);
      }
    }
  }

  if (upper === 'WITH' && position.prev === 'starts') {
    return keyword('operator');
  }

  if (upper === 'NOT' && position.prev === 'is') {
    return keyword('isNot');
  }

  if (upper === 'NULL' && (position.prev === 'is' || position.prev === 'isNot')) {
    return keyword('value');
  }

  if (upper === 'BY' && position.prev === 'order') {
    return keyword('clause');
  }

  if (
    upper === 'AS' &&
    frame === undefined &&
    (position.clause === 'return' || position.clause === 'yield') &&
    position.prev === 'value'
  ) {
    return keyword('as');
  }

  if (
    (upper === 'ASC' || upper === 'DESC' || upper === 'ASCENDING' || upper === 'DESCENDING') &&
    frame === undefined &&
    position.clause === 'order' &&
    position.prev === 'value'
  ) {
    return keyword('value');
  }

  if (upper === 'DISTINCT') {
    const beforeItem =
      frame === undefined &&
      position.clause === 'return' &&
      position.prev === 'clause' &&
      next !== '' &&
      next !== ',' &&
      next !== ';' &&
      !/^[aA][sS]$/u.test(next);
    if (
      beforeItem ||
      (frame === 'call' && position.prev === 'open' && position.clause !== 'call')
    ) {
      // The expression starts here; a second `distinct` can only be a name.
      return keyword('operator');
    }
  }

  if (literal(upper) && next !== '.' && next !== '(' && wantsValue(position)) {
    return keyword('value');
  }

  if (next === '(') {
    if (upper === 'SHORTESTPATH') {
      return { role: 'function', position: { ...position, prev: 'pathCall' } };
    }

    return {
      role: FUNCTION_NAMES.has(text.toLowerCase()) ? 'function' : 'variable',
      position: { ...position, prev: 'callee' },
    };
  }

  return { role: 'variable', position: { ...position, prev: 'value' } };
}

const push = (position: Position, kind: FrameKind): Position =>
  position.frames.length >= MOST_FRAMES
    ? { ...position, prev: 'open' }
    : { ...position, frames: [...position.frames, kind], prev: 'open', sawOperator: false };

/** Closes the innermost bracket when it is one of `kinds`; a closing bracket that closes none of what is open is left where it is, and says only that a value is complete. */
const pop = (position: Position, kinds: readonly FrameKind[]): Position => {
  const frame = top(position);
  return frame !== undefined && kinds.includes(frame)
    ? { ...position, frames: position.frames.slice(0, -1), prev: 'value' }
    : { ...position, prev: 'value' };
};

const OPERATORS: ReadonlySet<string> = new Set(['<', '>', '<=', '>=', '=', '<>', '!=', '=~']);
const DASHES: ReadonlySet<string> = new Set(['-', '->', '<-']);

/** A piece of punctuation: the brackets that open and close what they hold, and what each other piece says of what comes after it. */
function punctuationAt(position: Position, text: string): Position {
  const frame = top(position);
  switch (text) {
    case '(':
      return push(
        position,
        position.prev === 'callee'
          ? 'call'
          : position.prev === 'pathCall'
            ? 'path'
            : atPattern(position)
              ? 'node'
              : 'group',
      );
    case '[':
      return push(position, atPattern(position) && position.prev === 'dash' ? 'rel' : 'list');
    case '{':
      return push(position, 'map');
    case ')':
      return pop(position, ['node', 'call', 'path', 'group']);
    case ']':
      return pop(position, ['rel', 'list']);
    case '}':
      return pop(position, ['map']);
    case ':':
      return {
        ...position,
        prev: frame === 'node' || frame === 'rel' || frame === 'map' ? 'colon' : 'operator',
      };
    case '|':
      return { ...position, prev: frame === 'rel' ? 'pipe' : 'operator' };
    case ',':
      return { ...position, prev: 'operator', sawOperator: false };
    case '.':
      return { ...position, prev: 'dot' };
    case ';':
      return START;
    case '*':
      return { ...position, prev: frame === 'rel' ? 'operator' : 'value' };
    default:
      if (DASHES.has(text) && atPattern(position)) {
        return { ...position, prev: 'dash' };
      }

      return {
        ...position,
        prev: 'operator',
        sawOperator: position.sawOperator || OPERATORS.has(text),
      };
  }
}

/** What a piece is, and where the statement is after it. */
export function advance(position: Position, piece: Piece): Step {
  switch (piece.kind) {
    case 'comment':
      return { role: 'comment', position };
    case 'invalid':
      return { role: 'plain', position };
    case 'string':
      return { role: 'string', position: { ...position, prev: 'value' } };
    case 'number':
      return { role: 'number', position: { ...position, prev: 'value' } };
    case 'param':
      return { role: 'parameter', position: { ...position, prev: 'value' } };
    case 'name':
      return (
        nameAt(position, piece.next) ?? {
          role: 'variable',
          position: { ...position, prev: 'value' },
        }
      );
    case 'word':
      return wordAt(position, piece.text, piece.next);
    case 'punct':
      return { role: 'operator', position: punctuationAt(position, piece.text) };
  }
}

/** Whether two positions are the same, so that the editor stops reading lines after an edit as soon as one ends as it ended before. */
export const samePosition = (a: Position, b: Position): boolean =>
  a.clause === b.clause &&
  a.prev === b.prev &&
  a.sawOperator === b.sawOperator &&
  a.frames.length === b.frames.length &&
  a.frames.every((frame, index) => frame === b.frames[index]);

/** The words that may follow a value, by the clause it ends in, outside any brackets and apart from a condition (whose words depend on whether it has an operator). */
const AFTER_VALUE: Partial<Record<Clause, readonly string[]>> = {
  asOf: ['MATCH', 'CALL'],
  match: ['WHERE', 'RETURN'],
  call: ['YIELD', 'RETURN'],
  yield: ['AS', 'WHERE', 'RETURN'],
  return: ['AS', 'ORDER BY', 'LIMIT'],
  order: ['ASC', 'DESC', 'LIMIT'],
};

/** The words the grammar may expect, as keywords, after a position: what a completion offers, and what a word is read as. */
export function keywordsAfter(position: Position): readonly string[] {
  const { clause, prev } = position;
  if (prev === 'start' || (prev === 'clause' && (clause === 'start' || clause === 'explained'))) {
    return ['MATCH', 'CALL', 'AS OF'];
  }

  if (prev === 'order') {
    return ['BY'];
  }

  if (prev === 'starts') {
    return ['WITH'];
  }

  if (prev === 'is') {
    return ['NULL', 'NOT NULL'];
  }

  if (prev === 'isNot') {
    return ['NULL'];
  }

  if (clause === 'asOfAs') {
    return ['OF'];
  }

  if (prev === 'clause' && clause === 'return' && position.frames.length === 0) {
    return ['DISTINCT'];
  }

  if (position.frames.length > 0) {
    return prev === 'value' && inCondition(position) ? ['AND'] : [];
  }

  if (prev !== 'value') {
    return [];
  }

  if (clause === 'where' || clause === 'yieldWhere') {
    return position.sawOperator
      ? ['AND', 'RETURN']
      : ['STARTS WITH', 'IN', 'IS NULL', 'IS NOT NULL'];
  }

  return AFTER_VALUE[clause] ?? [];
}
