// The pieces a statement is made of, as the history's own lexer reads them and as `names.ts` reads them for the page: a word starts with a letter or `_` and goes on with letters, digits and `_`; a name in backticks holds any character, a backtick written
// twice; a string is in single or double quotes with a backslash to escape the next character; a comment is `//` to the end of the line or `/* */`; a number is digits, a decimal part and an exponent; a parameter is `$` and its name. The pieces are read from
// the whole text, or from one line that starts inside a token the line before it left open (a comment, a string, a name): the editor reads a line at a time. Nothing here knows a keyword: whether a word is one is the grammar's to say (`grammar.ts`). All pure.

export type LexKind =
  | 'word'
  | 'name'
  | 'string'
  | 'number'
  | 'param'
  | 'comment'
  | 'punct'
  | 'invalid';

/** A piece of the text: where it is, as offsets of UTF-16 units, and whether the text ends before the piece does (a string, a name or a block comment that is never closed). */
export type LexToken = {
  readonly kind: LexKind;
  readonly start: number;
  readonly end: number;
  readonly open: boolean;
};

/** What the text starts inside: nothing, or a token the text before it left open. */
export type LexMode = 'root' | 'comment' | 'single' | 'double' | 'name';

const SPACE = /\s+/uy;
const WORD = /[\p{L}_][\p{L}\p{Nd}_]*/uy;
const NUMBER = /[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?/uy;
// Unlike a word, a parameter name uses ASCII letters and digits only, and underscore.
const PARAMETER = /\$[A-Za-z0-9_]*/uy;

/** The pieces of punctuation that are two characters, which no one of its characters says alone. */
const PAIRS: ReadonlySet<string> = new Set(['<>', '<=', '>=', '!=', '=~', '..', '->', '<-']);
const SINGLES = '()[]{},:|*+-/%^;.<>=';

const matchAt = (pattern: RegExp, text: string, index: number): string | undefined => {
  pattern.lastIndex = index;
  return pattern.exec(text)?.[0];
};

/** Where the string whose text starts at `from` ends: just after its closing quote, or at the end of the text when it has none. */
function endOfString(
  text: string,
  from: number,
  quote: string,
): { readonly end: number; readonly closed: boolean } {
  let index = from;
  while (index < text.length) {
    const char = text.charAt(index);
    index += char === '\\' ? 2 : 1;
    if (char === quote) {
      return { end: index, closed: true };
    }
  }

  return { end: text.length, closed: false };
}

/** Where the name whose text starts at `from` ends: just after its closing backtick (two in a row are one that belongs to the name), or at the end of the text when it has none. */
function endOfName(text: string, from: number): { readonly end: number; readonly closed: boolean } {
  let index = from;
  while (index < text.length) {
    const close = text.indexOf('`', index);
    if (close < 0) {
      break;
    }

    if (text.charAt(close + 1) !== '`') {
      return { end: close + 1, closed: true };
    }

    index = close + 2;
  }

  return { end: text.length, closed: false };
}

/** Where the block comment whose text starts at `from` ends. */
function endOfComment(
  text: string,
  from: number,
): { readonly end: number; readonly closed: boolean } {
  const close = text.indexOf('*/', from);
  return close < 0 ? { end: text.length, closed: false } : { end: close + 2, closed: true };
}

/** The token a text that starts inside one continues, and what it is left in. */
function continued(
  text: string,
  mode: Exclude<LexMode, 'root'>,
): { readonly kind: LexKind; readonly end: number; readonly closed: boolean } {
  switch (mode) {
    case 'comment':
      return { kind: 'comment', ...endOfComment(text, 0) };
    case 'name':
      return { kind: 'name', ...endOfName(text, 0) };
    case 'single':
    case 'double':
      return { kind: 'string', ...endOfString(text, 0, mode === 'double' ? '"' : "'") };
  }
}

/**
 * The pieces of `text` and what it ends inside. A text that starts inside a token (`mode`: the line before it left a comment, a string or a name open) begins with the rest of that token. Spaces are no piece; a character the language has no use for is an
 * `invalid` piece, so that it stays where it is and a statement is read past it.
 */
export function lex(
  text: string,
  mode: LexMode = 'root',
): { readonly tokens: readonly LexToken[]; readonly mode: LexMode } {
  const tokens: LexToken[] = [];
  let index = 0;
  if (mode !== 'root') {
    const found = continued(text, mode);
    if (found.end > 0) {
      tokens.push({ kind: found.kind, start: 0, end: found.end, open: !found.closed });
    }

    if (!found.closed) {
      return { tokens, mode };
    }

    index = found.end;
  }

  while (index < text.length) {
    const space = matchAt(SPACE, text, index);
    if (space !== undefined) {
      index += space.length;
      continue;
    }

    const start = index;
    const char = text.charAt(index);
    const pair = text.slice(index, index + 2);
    if (pair === '//') {
      const found = text.slice(index).search(/[\r\n]/u);
      index = found < 0 ? text.length : index + found;
      tokens.push({ kind: 'comment', start, end: index, open: false });
      continue;
    }

    if (pair === '/*') {
      const found = endOfComment(text, index + 2);
      index = found.end;
      tokens.push({ kind: 'comment', start, end: index, open: !found.closed });
      if (!found.closed) {
        return { tokens, mode: 'comment' };
      }

      continue;
    }

    if (char === "'" || char === '"') {
      const found = endOfString(text, index + 1, char);
      index = found.end;
      tokens.push({ kind: 'string', start, end: index, open: !found.closed });
      if (!found.closed) {
        return { tokens, mode: char === '"' ? 'double' : 'single' };
      }

      continue;
    }

    if (char === '`') {
      const found = endOfName(text, index + 1);
      index = found.end;
      tokens.push({ kind: 'name', start, end: index, open: !found.closed });
      if (!found.closed) {
        return { tokens, mode: 'name' };
      }

      continue;
    }

    const word = matchAt(WORD, text, index);
    if (word !== undefined) {
      index += word.length;
      tokens.push({ kind: 'word', start, end: index, open: false });
      continue;
    }

    const number = matchAt(NUMBER, text, index);
    if (number !== undefined) {
      index += number.length;
      tokens.push({ kind: 'number', start, end: index, open: false });
      continue;
    }

    const parameter = matchAt(PARAMETER, text, index);
    if (parameter !== undefined) {
      index += parameter.length;
      tokens.push({ kind: 'param', start, end: index, open: false });
      continue;
    }

    const length = PAIRS.has(pair) ? 2 : 1;
    index += length;
    tokens.push({
      kind: length === 2 || SINGLES.includes(char) ? 'punct' : 'invalid',
      start,
      end: index,
      open: false,
    });
  }

  return { tokens, mode: 'root' };
}

/** The next significant token in either direction, or the index just outside the sequence. */
export function adjacent(pieces: readonly LexToken[], index: number, step: 1 | -1): number {
  let next = index + step;
  while (pieces[next]?.kind === 'comment') {
    next += step;
  }

  return next;
}

/** The token after a name, skipping comments. Formatting has the whole draft;
 * the line tokenizer can only look as far as the end of its line. */
export function nextOf(text: string, pieces: readonly LexToken[], index: number): string {
  const kind = pieces[index]?.kind;
  if (kind !== 'word' && kind !== 'name') {
    return '';
  }

  const piece = pieces[adjacent(pieces, index, 1)];
  return piece === undefined ? '' : text.slice(piece.start, piece.end);
}

/** The name a word or a name in backticks stands for: a word as written, a name without its backticks and with each pair of them one. */
export function nameOf(text: string, token: LexToken): string {
  if (token.kind !== 'name') {
    return text.slice(token.start, token.end);
  }

  const inner = text.slice(token.start + 1, token.open ? token.end : token.end - 1);
  return inner.replaceAll('``', '`');
}
