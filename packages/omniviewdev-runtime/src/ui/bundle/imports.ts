// What a `System.register` bundle needs, read from its text without running any of it: the string literals in the dependency list of the
// registration SystemJS will link (`System.register(["react", "./chunk.js"], …)`). The text is a plugin's: what is read from it is capped as it is
// read. SystemJS itself holds a bundle to what the host serves when it links it, so what is not a literal here is left to it.

const MAX_NAMES = 256;
const MAX_NAME_LENGTH = 512;
/** What 512 characters take at most as they are written (`\u{10FFFF}` for each). A longer literal is refused before it is copied. */
const MAX_LITERAL_LENGTH = 10 * MAX_NAME_LENGTH;
const HIDDEN = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u;
const UNREADABLE = 'The bundle\'s dependency list cannot be read.';

const TRIVIA = String.raw`(?:\s|\/\/[^\n\r\u2028\u2029]*|\/\*[^*]*\*+(?:[^/*][^*]*\*+)*\/)*`;
const STRING = String.raw`"[^"\\\n\r]*(?:\\[\s\S][^"\\\n\r]*)*"|'[^'\\\n\r]*(?:\\[\s\S][^'\\\n\r]*)*'`;
const CONSTANT_TEMPLATE = '`[^`\\\\$]*(?:(?:\\\\[\\s\\S]|\\$(?!\\{))[^`\\\\$]*)*`';

/** `System.register(`, up to its first argument. */
const CALL = new RegExp(String.raw`System${TRIVIA}\.${TRIVIA}register${TRIVIA}\(${TRIVIA}`, 'y');
/** A module's name and the `[` of the list after it. */
const NAMED = new RegExp(String.raw`(?:${STRING}|${CONSTANT_TEMPLATE})${TRIVIA},${TRIVIA}\[`, 'y');
const SYSTEM = /(?<![\p{ID_Continue}$])System(?![\p{ID_Continue}$])/gu;
/** A registration wherever the text holds one, code or not: what is read when the code registers nothing. */
const MENTION = /System\.register\(\s*(?:(['"])(?:(?!\1).)*\1\s*,\s*)?\[/g;

const SPACE = /\s+|\/\/[^\n\r\u2028\u2029]*|\/\*[^*]*\*+(?:[^/*][^*]*\*+)*\/|\/\*[\s\S]*/y;
const STRING_AT = new RegExp(STRING, 'y');
const WORD_AT = /[\p{ID_Continue}$\u200c\u200d]+/uy;
/** The rest of a template from after its `` ` `` or the `}` of a substitution: to its end, or to the next substitution. */
const TEMPLATE_AT = /[^`\\$]*(?:(?:\\[\s\S]|\$(?!\{))[^`\\$]*)*(?:`|\$\{)/y;
const REGEX_AT = /\/(?:[^/\\[\n\r]|\\[^\n\r]|\[(?:[^\]\\\n\r]|\\[^\n\r])*\])+\//y;
/** The words a `/` after which begins a regular expression and not a division. */
const EXPRESSION_FOLLOWS = /(?:return|typeof|instanceof|in|of|new|delete|void|throw|case|do|else|yield|await)(?![\p{ID_Continue}$])/uy;
/** The words whose parentheses a statement follows, so a `/` after them begins a regular expression. */
const HEAD = /(?:if|while|for|with)(?![\p{ID_Continue}$])/uy;

const ESCAPE = /\\(?:x([\da-fA-F]{2})|u([\da-fA-F]{4})|u\{([\da-fA-F]+)\}|([\s\S]))/g;
/** The characters an escape may stand for itself. */
const ITSELF = '\'"`\\$';

/** Where the match of a sticky `pattern` at `at` ends, or 0 when it does not match there. */
function endOf(pattern: RegExp, source: string, at: number): number {
  pattern.lastIndex = at;
  return pattern.test(source) ? pattern.lastIndex : 0;
}

/**
 * The tokens of `source` from `from`, comments and spaces left out: where each starts and ends, and how many brackets it is inside (-1 for a bracket
 * that closes one opened before `from`). `visit` answers true to stop. It tells code from comments, strings, templates and regular expressions, and
 * does not otherwise parse.
 */
function walk(source: string, from: number, visit: (start: number, end: number, depth: number) => boolean): void {
  const open: string[] = [];
  let divides = false;
  let head = false;
  for (let at = from; at < source.length;) {
    const space = endOf(SPACE, source, at);
    if (space > 0) {
      at = space;
      continue;
    }

    const first = source.charAt(at);
    let depth = open.length;
    let end = at + 1;
    const word = endOf(WORD_AT, source, at);
    if (word > 0) {
      end = word;
      head = endOf(HEAD, source, at) === word;
      divides = endOf(EXPRESSION_FOLLOWS, source, at) !== word;
    } else {
      if (first === '"' || first === '\'') {
        end = endOf(STRING_AT, source, at) || end;
        divides = true;
      } else if (first === '`' || (first === '}' && open.at(-1) === '`')) {
        if (first === '}') {
          open.pop();
        }

        end = endOf(TEMPLATE_AT, source, at + 1);
        if (end === 0) {
          return;
        }

        divides = source[end - 1] === '`';
        if (!divides) {
          open.push('`');
        }

        if (first === '}' || !divides) {
          at = end;
          continue;
        }
      } else if (first === '/') {
        const regex: number = divides ? 0 : endOf(REGEX_AT, source, at);
        divides = regex > 0;
        end = regex || end;
      } else if (first === '(' || first === '[' || first === '{') {
        open.push(first === '(' && head ? 'head' : first);
        divides = false;
      } else if (first === ')' || first === ']' || first === '}') {
        const closed = open.pop();
        depth = closed === undefined ? -1 : open.length;
        divides = first !== '}' && closed !== 'head';
      } else {
        // `a++ / 2` divides; `a + /x/` does not.
        divides = (first === '+' || first === '-') && source[at - 1] === first;
      }

      head = false;
    }

    if (visit(at, end, depth)) {
      return;
    }

    at = end;
  }
}

/** The registration whose `System` is at `at`: where its list begins (after the `[`), and whether it names its module. */
function registrationAt(source: string, at: number): { list: number; named: boolean } | undefined {
  const argument = endOf(CALL, source, at);
  if (argument === 0) {
    return undefined;
  }

  if (source[argument] === '[') {
    return { list: argument + 1, named: false };
  }

  const list = endOf(NAMED, source, argument);
  return list === 0 ? undefined : { list, named: true };
}

/**
 * Where the list SystemJS links begins: that of the first named registration the text runs, else of its last anonymous one (SystemJS 6.15.1,
 * `extras/named-register.js` `getRegister`, `system.js` `register`). Read from the text, the registrations in the fewest brackets are those it runs.
 */
function listStart(source: string): number | undefined {
  // The scan ends at the last text that could be a registration, so a bundle that has one at its head is not read further than that.
  let last = -1;
  SYSTEM.lastIndex = 0;
  while (SYSTEM.test(source)) {
    const at = SYSTEM.lastIndex - 'System'.length;
    if (registrationAt(source, at) !== undefined) {
      last = at;
    }
  }

  let linked: { list: number; named: boolean } | undefined;
  let level = Number.POSITIVE_INFINITY;
  if (last >= 0) {
    walk(source, 0, (start, end, depth) => {
      if (depth <= level && end - start === 'System'.length && source.startsWith('System', start)) {
        const found = registrationAt(source, start);
        if (found !== undefined && (depth < level || linked?.named !== true)) {
          linked = found;
          level = depth;
        }
      }

      return start >= last;
    });
  }

  if (linked !== undefined) {
    return linked.list;
  }

  // `test` leaves the end of the match in `lastIndex` and copies none of it: a module's name can be any length.
  MENTION.lastIndex = 0;
  return MENTION.test(source) ? MENTION.lastIndex : undefined;
}

/** What a literal's text stands for. Only the escapes a build writes are read; another is refused and not guessed at. */
function decoded(literal: string): string {
  return literal.replace(ESCAPE, (_, hex: string | undefined, unit: string | undefined, point: string | undefined, itself: string | undefined) => {
    if (itself !== undefined && ITSELF.includes(itself)) {
      return itself;
    }

    const code = Number.parseInt(hex ?? unit ?? point ?? '', 16);
    if (Number.isNaN(code) || code > 0x10FFFF) {
      throw new Error(UNREADABLE);
    }

    return String.fromCodePoint(code);
  });
}

/**
 * The names written in the dependency list of the registration SystemJS links, or undefined when the text holds no whole list. What the list computes
 * (a variable, the parts of a joined string) is not a name of it: its literals are read and the rest is passed over. Throws for more than 256 names, a
 * name over 512 characters or with a control or format character, an escape that no build writes, or a quote in the list that opens no literal.
 */
export function readDependencies(source: string): readonly string[] | undefined {
  const list = listStart(source);
  if (list === undefined) {
    return undefined;
  }

  const names: string[] = [];
  let closed = false;
  walk(source, list, (start, end, depth) => {
    if (depth < 0) {
      closed = true;
      return true;
    }

    const quote = source[start];
    if (quote === '"' || quote === '\'' || quote === '`') {
      // A quote that opens no literal (a raw line break in a name, a text cut short): the bundle does not parse.
      if (end - start === 1 || names.length === MAX_NAMES || end - start - 2 > MAX_LITERAL_LENGTH) {
        throw new Error(UNREADABLE);
      }

      const name = decoded(source.slice(start + 1, end - 1));
      if (name.length > MAX_NAME_LENGTH || HIDDEN.test(name)) {
        throw new Error(UNREADABLE);
      }

      names.push(name);
    }

    return false;
  });

  return closed ? names : undefined;
}
