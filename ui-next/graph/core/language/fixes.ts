import { analyse, type Classified } from './context';

/** Add the same bound as the unfiltered example. Keep the terminator and any
 * trailing comment after the clause, and never change a limit already there. */
function addLimit(text: string): string | undefined {
  const { tokens } = analyse(text);
  const last = tokens.findLast(
    (token) => token.kind !== 'comment' && text.charAt(token.start) !== ';',
  );
  if (
    last === undefined ||
    (last.after.clause !== 'return' && last.after.clause !== 'order') ||
    last.after.prev !== 'value' ||
    last.after.frames.length !== 0
  ) {
    return undefined;
  }

  // A shortest path needs two identified endpoints. A row limit cannot supply either.
  if (
    tokens.some(
      (token) =>
        token.after.prev === 'pathCall' ||
        (token.start < last.start && text.charAt(token.start) === ';'),
    )
  ) {
    return undefined;
  }

  const gap = text.includes('\n') ? '\n' : ' ';
  return `${text.slice(0, last.end)}${gap}LIMIT 25${text.slice(last.end)}`;
}

/** Only an entire disjunction of equalities on one reference is an IN. Do not
 * guess precedence around AND, replace XOR, merge distinct paths, or lose comments. */
function asList(text: string, offset: number): string | undefined {
  const { tokens } = analyse(text);
  const word = (token: Classified | undefined) =>
    token === undefined ? '' : text.slice(token.start, token.end);
  const fault = tokens.find((token) => token.start === offset);
  if (
    fault?.kind !== 'word' ||
    word(fault).toUpperCase() !== 'OR' ||
    (fault.before.clause !== 'where' && fault.before.clause !== 'yieldWhere')
  ) {
    return undefined;
  }

  const depth = fault.before.frames.length;
  const open = tokens.findLastIndex(
    (token) =>
      token.start < offset &&
      (token.before.frames.length < depth || token.before.clause !== fault.before.clause),
  );
  const first = tokens[open + 1];
  if (first === undefined) {
    return undefined;
  }

  const values: string[] = [];
  let index = open + 1;
  let equal = 0;
  for (;;) {
    const start = index;
    while (tokens[index]?.kind === 'word' || tokens[index]?.kind === 'name') {
      index += 1;
      if (word(tokens[index]) !== '.') {
        break;
      }

      index += 1;
    }

    if (index === start || word(tokens[index]) !== '=' || word(tokens[index - 1]) === '.') {
      return undefined;
    }

    if (values.length === 0) {
      equal = index;
    } else {
      if (index - start !== equal - open - 1) {
        return undefined;
      }

      for (let at = start; at < index; at += 1) {
        if (word(tokens[at]) !== word(tokens[open + 1 + at - start])) {
          return undefined;
        }
      }
    }

    const value = tokens[index + 1];
    if (
      value === undefined ||
      value.open ||
      !(
        value.kind === 'string' ||
        value.kind === 'number' ||
        value.kind === 'param' ||
        /^(true|false)$/iu.test(word(value))
      )
    ) {
      return undefined;
    }

    values.push(word(value));
    index += 2;
    const next = tokens[index];
    if (
      next === undefined ||
      next.after.frames.length < depth ||
      next.after.clause !== fault.before.clause
    ) {
      if (values.length < 2 || value.end <= offset) {
        return undefined;
      }

      const end = tokens[equal - 1]?.end;
      return `${text.slice(0, end)} IN [${values.join(', ')}]${text.slice(value.end)}`;
    }

    if (next.kind !== 'word' || word(next).toUpperCase() !== 'OR') {
      return undefined;
    }

    index += 1;
  }
}

/** A replacement for the exact draft the provider checked. The caller offers
 * it as an undoable edit, never a run. */
export function fixOf(text: string, code: string, offset: number): string | undefined {
  switch (code) {
    case 'NO_ANCHOR':
      return addLimit(text);
    case 'UNSUPPORTED_OR':
      return asList(text, offset);
    default:
      return undefined;
  }
}
