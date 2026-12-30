// How a statement writes and reads the names of kinds. A statement names a kind by its token, the name the history stores it under; the page shows a kind by a name of its own, the one its plugin gave it. A person who writes that name in a
// statement gets nothing matched, and nothing says why. This reads the labels of the node patterns of a statement, as the language reads them (words, names in backticks, strings and comments), and finds the ones that are such a name, so that the
// page can say what the token is and offer it. All pure.

import { compareText } from '../../shell/core/values';

/** A name in a statement: in backticks, so that a kind or a relationship with a character the language reads as its own (a slash, a dot, a dash) is read as the name it is. A backtick in the name is written twice. */
export const quoted = (name: string): string => `\`${name.replaceAll('`', '``')}\``;

/** A kind of the history: the token a statement names it by, and the name the page gives it (its token again when the plugin gives none). */
export type KindName = { readonly token: string; readonly name: string };

/** Where a label of a node pattern is written in the text: as offsets of UTF-16 units, with the backticks it may be written in. */
export type LabelPlace = { readonly label: string; readonly start: number; readonly end: number };

/** A piece of a statement as `tokensOf` reads it. */
export type Token = {
  readonly kind: 'name' | 'open' | 'colon' | 'other';
  readonly value: string;
  readonly start: number;
  readonly end: number;
};

// What the language's own lexer reads: a word starts with a letter or `_` and goes on with letters, digits and `_`; a name in backticks holds any character, a backtick written twice; a string is in single or double quotes with a backslash to
// escape the next character; a comment is `//` to the end of the line or `/* */`.
const SPACE = /\s+/uy;
const WORD = /[\p{L}_][\p{L}\p{Nd}_]*/uy;
const NUMBER = /[0-9][\p{L}\p{Nd}_.]*/uy;
const PARAMETER = /\$[A-Za-z0-9_]*/uy;

const matchAt = (pattern: RegExp, text: string, index: number): string | undefined => {
  pattern.lastIndex = index;
  return pattern.exec(text)?.[0];
};

/** The end of the string that starts at `start`: just after its closing quote, or the end of the text when it has none. */
function endOfString(text: string, start: number): number {
  const quote = text.charAt(start);
  let index = start + 1;
  while (index < text.length) {
    const char = text.charAt(index);
    index += char === '\\' ? 2 : 1;
    if (char === quote) {
      return index;
    }
  }

  return text.length;
}

/** The name in backticks that starts at `start`, decoded, and where it ends; none when it is never closed. */
function quotedAt(
  text: string,
  start: number,
): { readonly value: string; readonly end: number } | undefined {
  let value = '';
  let index = start + 1;
  while (index < text.length) {
    const close = text.indexOf('`', index);
    if (close < 0) {
      return undefined;
    }

    value += text.slice(index, close);
    if (text.charAt(close + 1) !== '`') {
      return { value, end: close + 1 };
    }

    value += '`';
    index = close + 2;
  }

  return undefined;
}

/** The pieces of a statement that matter to find the labels of its node patterns, in order: names (words and names in backticks), `(`, `:`, and every other piece as `other`, so that nothing is taken for next to what it is not. The editor's own reading of a statement (`language/`) agrees with it on every name, string and comment. */
export function tokensOf(text: string): readonly Token[] {
  const tokens: Token[] = [];
  let index = 0;
  while (index < text.length) {
    const space = matchAt(SPACE, text, index);
    if (space !== undefined) {
      index += space.length;
      continue;
    }

    const char = text.charAt(index);
    const pair = text.slice(index, index + 2);
    if (pair === '//') {
      const end = text.slice(index).search(/[\r\n]/u);
      index = end < 0 ? text.length : index + end;
      continue;
    }

    if (pair === '/*') {
      const end = text.indexOf('*/', index + 2);
      index = end < 0 ? text.length : end + 2;
      continue;
    }

    if (char === "'" || char === '"') {
      const end = endOfString(text, index);
      tokens.push({ kind: 'other', value: '', start: index, end });
      index = end;
      continue;
    }

    if (char === '`') {
      const name = quotedAt(text, index);
      const end = name?.end ?? text.length;
      tokens.push(
        name === undefined
          ? { kind: 'other', value: '', start: index, end }
          : { kind: 'name', value: name.value, start: index, end },
      );
      index = end;
      continue;
    }

    const word = matchAt(WORD, text, index);
    if (word !== undefined) {
      tokens.push({ kind: 'name', value: word, start: index, end: index + word.length });
      index += word.length;
      continue;
    }

    const other = matchAt(NUMBER, text, index) ?? matchAt(PARAMETER, text, index) ?? char;
    tokens.push({
      kind: char === '(' ? 'open' : char === ':' ? 'colon' : 'other',
      value: other,
      start: index,
      end: index + other.length,
    });
    index += other.length;
  }

  return tokens;
}

/** Only a leading, unquoted EXPLAIN is a command. The lexer has already skipped comments and whitespace. */
export function explainOf(text: string): boolean {
  if (!/explain/iu.test(text)) {
    return false;
  }

  const first = tokensOf(text)[0];
  return (
    first?.kind === 'name' && text[first.start] !== '`' && first.value.toUpperCase() === 'EXPLAIN'
  );
}

/** The labels of the node patterns of a statement, in order: `(variable:Label …)`, the variable and what follows the label being optional. The types of relationships, the keys of a map, a string and a comment are not labels. */
export function labelsIn(text: string): readonly LabelPlace[] {
  const tokens = tokensOf(text);
  const places: LabelPlace[] = [];
  tokens.forEach((token, index) => {
    if (token.kind !== 'open') {
      return;
    }

    const variable = tokens[index + 1]?.kind === 'name' ? 1 : 0;
    const colon = tokens[index + 1 + variable];
    const label = tokens[index + 2 + variable];
    if (colon?.kind === 'colon' && label?.kind === 'name') {
      places.push({ label: label.value, start: label.start, end: label.end });
    }
  });
  return places;
}

/** A label of a statement that is how the page names a kind and is no token of the history: what the statement says, the kinds the page gives that name (more than one when kinds share it, by token), and every place the label is written. */
export type KindHint = {
  readonly label: string;
  readonly kinds: readonly KindName[];
  readonly at: readonly LabelPlace[];
};

/**
 * The labels of the node patterns of a statement that equal, ignoring case, the name the page gives a kind, and are none of the tokens of the history: a token is what the history stores a kind under, and a label that is one is the history's own
 * word and is left alone, whatever else it equals. One hint for each label as it is written, in order of its first place.
 */
export function kindHintsOf(text: string, kinds: readonly KindName[]): readonly KindHint[] {
  const tokens = new Set(kinds.map((kind) => kind.token));
  const named = new Map<string, KindName[]>();
  for (const kind of kinds) {
    const key = kind.name.toLowerCase();
    const sharing = named.get(key) ?? [];
    if (!sharing.some((held) => held.token === kind.token)) {
      named.set(key, [...sharing, kind]);
    }
  }

  const hints = new Map<
    string,
    { readonly label: string; readonly kinds: readonly KindName[]; readonly at: LabelPlace[] }
  >();
  for (const place of labelsIn(text)) {
    const held = hints.get(place.label);
    if (held !== undefined) {
      held.at.push(place);
      continue;
    }

    const sharing = tokens.has(place.label) ? undefined : named.get(place.label.toLowerCase());
    if (sharing !== undefined) {
      hints.set(place.label, {
        label: place.label,
        kinds: [...sharing].sort((a, b) => compareText(a.token, b.token)),
        at: [place],
      });
    }
  }

  return [...hints.values()];
}

/** The text with the label of a hint written as the token of a kind, in each place the label is written. The text is the one the hint was found in. */
export function withToken(text: string, hint: KindHint, token: string): string {
  let written = '';
  let index = 0;
  for (const place of hint.at) {
    written += text.slice(index, place.start) + quoted(token);
    index = place.end;
  }

  return written + text.slice(index);
}
