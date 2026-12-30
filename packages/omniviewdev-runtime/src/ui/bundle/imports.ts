// What a `System.register` bundle needs, read from its text without running any of it: the string literals in the dependency list of the
// registration SystemJS will link (`System.register(["react", "./chunk.js"], …)`). The text is a plugin's: it is scanned forward, a character at a
// time and with a bounded stack, and what is read from it is capped as it is read. No pattern is matched over it (a regular expression here sees one
// character, or a name of bounded length): the reader runs while the page waits, and no load timeout can interrupt it. SystemJS itself holds a bundle
// to what the host serves when it links it, so what is not a literal here is left to it.

const MAX_NAMES = 256;
const MAX_NAME_LENGTH = 512;
/** What 512 characters take at most as they are written (`\u{10FFFF}` for each). A longer literal is refused before it is copied. */
const MAX_LITERAL_LENGTH = 10 * MAX_NAME_LENGTH;
/** How many brackets may be open at once: far past what a build writes, or what an engine parses. */
const MAX_DEPTH = 10_000;
const HIDDEN = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u;
const UNREADABLE = "The bundle's dependency list cannot be read.";
const ESCAPE = /\\(?:x([\da-fA-F]{2})|u([\da-fA-F]{4})|u\{([\da-fA-F]+)\}|(\r\n|[\s\S]))/g;
/** The characters an escape may stand for itself. */
const ITSELF = '\'"`\\$';
const BREAKS = '\n\r\u2028\u2029';

/** Tested against one character. */
const SPACE = /\s/;
const WORD = /[\w$\u0080-\uffff]/;
/** The words a `/` after which begins a regular expression and not a division. Read with `=== true`: the word looked up is the bundle's. */
const EXPRESSION_FOLLOWS: Record<string, true> = {
  return: true,
  typeof: true,
  instanceof: true,
  in: true,
  of: true,
  new: true,
  delete: true,
  void: true,
  throw: true,
  case: true,
  do: true,
  else: true,
  yield: true,
  await: true,
};
/** The words whose parentheses a statement follows: a `/` after them begins a regular expression, and a `{` is no function's body. */
const HEADS: Record<string, true> = {
  if: true,
  for: true,
  while: true,
  with: true,
  switch: true,
  catch: true,
};
/** The token `System . register ( "name" ,` wants next after each of its own, by how many came before; `[` or a literal is told apart where it stands. */
const HEADER = ['', '.', 'register', '(', '', ','];

/** What an open bracket is: the `${` of a template, the `(` after a head word, a body that does not run where it stands, or one that holds an arrow's expression. */
const TEMPLATE = 1;
const HEAD = 2;
const BODY = 4;
const ARROW = 8;

/** How many characters a reading looked at: a test holds it to a small multiple of the text's length. */
export type ReadingWork = { visited: number };
type Text = { readonly source: string; readonly work: ReadingWork };
/** A token from `start` to `end`, inside `deferred` bodies; `outer` marks a bracket that closes one opened before the scan began. True stops the scan. */
type Visit = (start: number, end: number, deferred: number, outer: boolean) => boolean;

function charAt({ source, work }: Text, index: number): string {
  work.visited += 1;
  return source.charAt(index);
}

/** Past the quote that closes the string opened at `at`, or minus where its line ends without one. */
function stringEnd(text: Text, at: number): number {
  const quote = text.source.charAt(at);
  for (let index = at + 1; ; index += 1) {
    const char = charAt(text, index);
    if (char === quote) {
      return index + 1;
    }

    if (char === '\\') {
      // A `\` before CR LF continues the line past both.
      index += charAt(text, index + 1) === '\r' && charAt(text, index + 2) === '\n' ? 2 : 1;
    } else if (char === '' || char === '\n' || char === '\r') {
      return -index;
    }
  }
}

/** Past the `/` that closes the regular expression begun at `at`, or minus where its line ends without one. */
function regexEnd(text: Text, at: number): number {
  let inClass = false;
  for (let index = at + 1; ; index += 1) {
    let char = charAt(text, index);
    const escaped = char === '\\';
    if (escaped) {
      index += 1;
      char = charAt(text, index);
    }

    if (char === '' || BREAKS.includes(char)) {
      return -index;
    }

    if (!escaped && char === '/' && !inClass) {
      return index + 1;
    }

    if (!escaped && (char === '[' || char === ']')) {
      inClass = char === '[';
    }
  }
}

/** Past the `` ` `` or the `${` that ends the template text from `at`, or 0 when neither does. */
function templateEnd(text: Text, at: number): number {
  for (let index = at; ; index += 1) {
    const char = charAt(text, index);
    if (char === '' || char === '`') {
      return char === '' ? 0 : index + 1;
    }

    if (char === '\\') {
      index += 1;
    } else if (char === '$' && charAt(text, index + 1) === '{') {
      return index + 2;
    }
  }
}

/** Past the comment at `at`, or 0 when none begins there. */
function commentEnd(text: Text, at: number): number {
  const second = charAt(text, at + 1);
  if (second !== '/' && second !== '*') {
    return 0;
  }

  let index = at + 2;
  if (second === '/') {
    for (
      let char = charAt(text, index);
      char !== '' && !BREAKS.includes(char);
      char = charAt(text, index)
    ) {
      index += 1;
    }

    return index;
  }

  for (let char = charAt(text, index); char !== ''; char = charAt(text, index)) {
    index += 1;
    if (char === '*' && charAt(text, index) === '/') {
      return index + 1;
    }
  }

  return index;
}

/**
 * The tokens of the text from `from`, comments and spaces left out. It tells code from comments, strings, templates and regular expressions, and a
 * bracket that only groups from the body of a function, an arrow or a class; it does not otherwise parse. The cursor goes forward. A string or a
 * regular expression that does not close on its line is looked for once a line, so no character is read more than a few times.
 */
function walk(text: Text, from: number, visit: Visit): void {
  const { source } = text;
  // One frame for the text itself, then one for each open bracket.
  const open = [0];
  let deferred = 0;
  let divides = false;
  // The last token where the next one's meaning depends on it: a word, `.`, `=>`, or `params` for the `)` of a parameter list.
  let last = '';
  let classAt = 0;
  const unclosed: Record<string, number> = { '"': 0, "'": 0, '/': 0 };

  const push = (frame: number) => {
    if (open.length > MAX_DEPTH) {
      throw new Error(UNREADABLE);
    }

    open.push(frame);
    deferred += frame & BODY ? 1 : 0;
  };
  const pop = (): number => {
    const frame = open.length > 1 ? (open.pop() ?? 0) : 0;
    deferred -= (frame & BODY ? 1 : 0) + (frame & ARROW ? 1 : 0);
    classAt = classAt > open.length ? 0 : classAt;
    return frame;
  };

  for (let at = from; at < source.length;) {
    const char = charAt(text, at);
    if (SPACE.test(char)) {
      at += 1;
      continue;
    }

    const comment = char === '/' ? commentEnd(text, at) : 0;
    if (comment > 0) {
      at = comment;
      continue;
    }

    const top = open.length - 1;
    // An arrow's body with no brace runs to the `,` or `;` that ends it, or to the bracket that holds it.
    if (last === '=>' && char !== '{' && !((open[top] ?? 0) & ARROW)) {
      open[top] = (open[top] ?? 0) | ARROW;
      deferred += 1;
    }

    if ((char === ',' || char === ';') && (open[top] ?? 0) & ARROW) {
      open[top] = (open[top] ?? 0) & ~ARROW;
      deferred -= 1;
    }

    if ((char === ',' || char === ';' || char === ':' || char === '=') && classAt === open.length) {
      classAt = 0;
    }

    let end = at + 1;
    let level = deferred;
    let outer = false;
    let next = '';
    if (WORD.test(char)) {
      while (WORD.test(charAt(text, end)) && !SPACE.test(source.charAt(end))) {
        end += 1;
      }

      const word = end - at <= 'instanceof'.length ? source.slice(at, end) : '';
      const property = last === '.';
      divides = property || EXPRESSION_FOLLOWS[word] !== true;
      // `for await (` is still a head.
      next = property ? '' : last === 'for' && word === 'await' ? last : word;
      classAt = next === 'class' ? open.length : classAt;
    } else if (char === '"' || char === "'") {
      if (at >= (unclosed[char] ?? 0)) {
        const closed: number = stringEnd(text, at);
        end = closed > 0 ? closed : end;
        unclosed[char] = closed > 0 ? 0 : -closed;
      }

      divides = true;
    } else if (char === '`' || (char === '}' && (open[top] ?? 0) & TEMPLATE)) {
      if (char === '}') {
        pop();
      }

      end = templateEnd(text, at + 1);
      if (end === 0) {
        return;
      }

      divides = source.charAt(end - 1) === '`';
      if (!divides) {
        push(TEMPLATE);
      }
    } else if (char === '/') {
      const closed: number = divides || at < (unclosed[char] ?? 0) ? 0 : regexEnd(text, at);
      end = closed > 0 ? closed : end;
      unclosed[char] = closed < 0 ? -closed : (unclosed[char] ?? 0);
      divides = closed > 0;
    } else if (char === '(' || char === '[' || char === '{') {
      const body = char === '{' && (last === 'params' || last === '=>' || classAt === open.length);
      classAt = char === '{' && classAt === open.length ? 0 : classAt;
      push(char === '(' && HEADS[last] === true ? HEAD : body ? BODY : 0);
      divides = false;
    } else if (char === ')' || char === ']' || char === '}') {
      outer = open.length === 1;
      const head = (pop() & HEAD) !== 0;
      level = deferred;
      divides = char !== '}' && !head;
      next = char === ')' && !head ? 'params' : '';
    } else {
      const second = charAt(text, end);
      if (char === '=' && second === '>') {
        next = '=>';
        end += 1;
        divides = false;
      } else if ((char === '+' || char === '-') && second === char) {
        // `a++ / 2` divides.
        end += 1;
        divides = true;
      } else if (char === '.' && second === '.' && charAt(text, end + 1) === '.') {
        end += 2;
        divides = false;
      } else {
        next = char === '.' ? char : '';
        divides = false;
      }
    }

    last = next;
    if (visit(at, end, level, outer)) {
      return;
    }

    at = end;
  }
}

/** The end of a literal the token may be: a string, or a template with nothing to substitute. */
function isLiteral(source: string, start: number, end: number): boolean {
  const first = source.charAt(start);
  return (
    end - start > 1 &&
    (first === '"' || first === "'" || (first === '`' && source.charAt(end - 1) === '`'))
  );
}

/** Past the spaces from `at`. */
function pastSpaces(text: Text, at: number): number {
  let index = at;
  while (SPACE.test(charAt(text, index))) {
    index += 1;
  }

  return index;
}

/** Where the last text that can begin a registration is: a `System` of its own that a `.` or a comment follows. -1 when there is none. */
function lastSystem(text: Text): number {
  const { source, work } = text;
  let at = source.lastIndexOf('System');
  while (at >= 0) {
    const next = charAt(text, pastSpaces(text, at + 'System'.length));
    if ((next === '.' || next === '/') && !WORD.test(charAt(text, at - 1))) {
      break;
    }

    at = at > 0 ? source.lastIndexOf('System', at - 1) : -1;
  }

  work.visited += source.length - Math.max(at, 0);
  return at;
}

/**
 * Where the list SystemJS links begins: that of the first named registration the text runs, else of its last anonymous one (SystemJS 6.15.1,
 * `extras/named-register.js` `getRegister`, `system.js` `register`). Read from the text, the registrations in the fewest bodies are those it runs.
 */
function linkedList(text: Text): number | undefined {
  const { source } = text;
  // No registration begins past `stop`, so a bundle that has one at its head is not read further than that, however large it is.
  const stop = lastSystem(text);
  let linked: { list: number; level: number; named: boolean } | undefined;
  // How much of `System . register ( [`, or of `( "name" , [`, the last tokens were.
  let state = 0;
  let level = 0;
  if (stop >= 0) {
    walk(text, 0, (start, end, deferred) => {
      if (start > stop && state === 0) {
        return true;
      }

      const token = source.slice(start, Math.min(end, start + 'register'.length + 1));
      if ((state === 4 || state === 6) && token === '[') {
        if (
          linked === undefined ||
          level < linked.level ||
          (level === linked.level && !linked.named)
        ) {
          linked = { list: end, level, named: state === 6 };
        }

        state = 0;
      } else if (state === 4 && isLiteral(source, start, end)) {
        state = 5;
      } else if (token === HEADER[state]) {
        state += 1;
      } else if (token === 'System') {
        state = 1;
        level = deferred;
      } else {
        state = 0;
      }

      return false;
    });
  }

  return linked?.list;
}

/** Where the list of the first mention begins, code or not: what is read when the code registers nothing. */
function mentionedList(text: Text): number | undefined {
  const { source, work } = text;
  const mention = 'System.register(';
  let from = 0;
  for (let found = source.indexOf(mention); found >= 0; found = source.indexOf(mention, from)) {
    work.visited += found - from + mention.length;
    from = found + mention.length;
    let at = pastSpaces(text, from);
    const quote = charAt(text, at);
    if (quote === '"' || quote === "'") {
      // A later mention brings a quote of its own, so no two of these scans cover the same characters for long.
      let char: string;
      do {
        at += 1;
        char = charAt(text, at);
      } while (char !== quote && char !== '' && !BREAKS.includes(char));

      at = pastSpaces(text, at + 1);
      if (char !== quote || charAt(text, at) !== ',') {
        continue;
      }

      at = pastSpaces(text, at + 1);
    }

    if (charAt(text, at) === '[') {
      return at + 1;
    }
  }

  work.visited += source.length - from;
  return undefined;
}

/** What a literal's text stands for. Only the escapes a build writes are read; another is refused and not guessed at. */
function decoded(literal: string): string {
  return literal.replace(
    ESCAPE,
    (
      _,
      hex: string | undefined,
      unit: string | undefined,
      point: string | undefined,
      other: string | undefined,
    ) => {
      if (other !== undefined) {
        // A line continuation, which a build writes when it limits its line length, stands for nothing.
        if (other === '\r\n' || BREAKS.includes(other)) {
          return '';
        }

        if (ITSELF.includes(other)) {
          return other;
        }
      }

      const code = Number.parseInt(hex ?? unit ?? point ?? '', 16);
      if (Number.isNaN(code) || code > 0x10ffff) {
        throw new Error(UNREADABLE);
      }

      return String.fromCodePoint(code);
    },
  );
}

/**
 * The names written in the dependency list of the registration SystemJS links, or undefined when the text holds no whole list. What the list computes
 * (a variable, the parts of a joined string) is not a name of it: its literals are read and the rest is passed over. Throws for more than 256 names, a
 * name over 512 characters or with a control or format character, an escape that no build writes, a quote in the list that opens no literal, or more
 * than 10000 brackets open at once.
 */
export function readDependencies(
  source: string,
  work: ReadingWork = { visited: 0 },
): readonly string[] | undefined {
  const text = { source, work };
  const list = linkedList(text) ?? mentionedList(text);
  if (list === undefined) {
    return undefined;
  }

  const names: string[] = [];
  let closed = false;
  walk(text, list, (start, end, _, outer) => {
    if (outer) {
      closed = true;
      return true;
    }

    const first = source.charAt(start);
    if (isLiteral(source, start, end)) {
      if (names.length === MAX_NAMES || end - start - 2 > MAX_LITERAL_LENGTH) {
        throw new Error(UNREADABLE);
      }

      const name = decoded(source.slice(start + 1, end - 1));
      if (name.length > MAX_NAME_LENGTH || HIDDEN.test(name)) {
        throw new Error(UNREADABLE);
      }

      names.push(name);
    } else if (end - start === 1 && (first === '"' || first === "'")) {
      // A quote that opens no literal (a raw line break in a name, a text cut short): the bundle does not parse.
      throw new Error(UNREADABLE);
    }

    return false;
  });

  return closed ? names : undefined;
}
