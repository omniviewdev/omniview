// The languages that Markdown fences are coloured in, as rules for `scan.ts`. A rule reads one token from its first character and never gives
// up a text that it has begun: a string that is not closed ends with its line or with the text. So the time is in proportion to the length
// whatever a stranger wrote, which the pattern sets of the usual highlighters do not promise. A rule that looks ahead is followed by one that
// takes at least what the first has read, and what a word means is decided by a function when the whole word is read.
import type { EditorSyntaxRole } from '../../CodeEditor/editorState';

export type Role = EditorSyntaxRole | 'added' | 'removed';
/** Says what a word is, from the text around it. */
export type WordRole = (word: string, text: string, start: number, end: number) => Role | undefined;
export type Rule = readonly [pattern: string, role: Role | WordRole | undefined];

// Each of these ends where it is, closed or not, so it never goes back: that is what lets a run of characters stand in a repeated group. A
// pattern that can fail behind such a group must take one character at a time.
const DOUBLE = String.raw`"(?:[^"\\\n]+|\\.)*"?`;
const SINGLE = String.raw`'(?:[^'\\\n]+|\\.)*'?`;
const DOUBLE_LINES = String.raw`"(?:[^"\\]+|\\[\s\S])*"?`;
const BACKTICK = '`(?:[^`\\\\]+|\\\\[\\s\\S])*`?';
const BLOCK_COMMENT = String.raw`\/\*(?:[^*]+|\*(?!\/))*(?:\*\/)?`;
const NUMBER = String.raw`\d(?:[eE][-+]?\d|[\w.])*`;
const NAME = String.raw`[A-Za-z_$][\w$]*`;
const OPERATOR = String.raw`[-+*/%=<>!&|^~?:]+`;
const TEMPLATE = String.raw`\{\{(?:[^}\n]|\}(?!\}))*(?:\}\})?`;
const VARIABLE = String.raw`\$(?:\w+|\{[^}\n]*\}?|[@*#?$!-])`;

const setOf = (words: string) => new Set(words.split(' '));

/** The word stands in front of an opening parenthesis. */
const isCall = (text: string, end: number) => text[end] === '(';

function wordsOf(keywords: string, types = '', ignoreCase = false): WordRole {
  const reserved = setOf(keywords);
  const known = setOf(types);
  return (word, text, _start, end) => {
    const key = ignoreCase ? word.toLowerCase() : word;
    if (reserved.has(key)) {
      return 'keyword';
    }

    if (known.has(key)) {
      return 'type';
    }

    if (isCall(text, end)) {
      return 'function';
    }

    return !ignoreCase && /^[A-Z]/.test(word) ? 'type' : undefined;
  };
}

const LITERAL = setOf('true false null yes no on off True False None ~');
const isNumber = /^[-+]?(?:0[xbo][\da-f_]+|\d[\d_]*(?:\.\d[\d_]*)?(?:e[-+]?\d+)?)$/i;
const numberOf: WordRole = (word) => (isNumber.test(word) ? 'number' : undefined);
/** A value that is written without quotes. */
const literalOf: WordRole = (word) =>
  LITERAL.has(word) ? 'keyword' : isNumber.test(word) ? 'number' : undefined;

const SHELL_KEYWORDS = setOf(
  'if then else elif fi for while until do done case esac in function select time return exit export local readonly declare unset source set',
);
/** The first word of a command, after a line end, a pipe or an opening. */
const shellWord: WordRole = (word, text, start) => {
  if (SHELL_KEYWORDS.has(word)) {
    return 'keyword';
  }

  let before = start - 1;
  while (text[before] === ' ' || text[before] === '\t') {
    before -= 1;
  }

  const last = text[before];
  const starts =
    last === undefined ||
    last === '|' ||
    last === ';' ||
    last === '(' ||
    last === '&' ||
    (last === '\n' && text[before - 1] !== '\\') ||
    // The prompt of a recorded session.
    ((last === '$' || last === '#') && before < start - 1);
  return starts && !text.startsWith('=', start + word.length)
    ? 'function'
    : literalOf(word, text, start, 0);
};

const shell: readonly Rule[] = [
  [String.raw`#[^\n]*`, 'comment'],
  [DOUBLE_LINES, 'string'],
  [String.raw`'[^']*'?`, 'string'],
  [VARIABLE, 'variable'],
  [String.raw`--?[A-Za-z][\w-]*`, 'annotation'],
  [String.raw`[\w./:@%+,~-][\w./:@%+,~#-]*`, shellWord],
  [String.raw`[|&;<>=]+`, 'operator'],
];

const yaml: readonly Rule[] = [
  [String.raw`#[^\n]*`, 'comment'],
  [TEMPLATE, 'annotation'],
  [String.raw`"(?:[^"\\\n]|\\.)*"(?=[ \t]*:(?:\s|$))`, 'key'],
  [String.raw`'[^'\n]*'(?=[ \t]*:(?:\s|$))`, 'key'],
  [DOUBLE_LINES, 'string'],
  [String.raw`'[^']*'?`, 'string'],
  [String.raw`[\w./$@-]+(?=[ \t]*:(?:\s|$))`, 'key'],
  [String.raw`(?:---|\.\.\.)(?=\s|$)`, 'operator'],
  [String.raw`[&*!][\w./!-]+`, 'annotation'],
  [String.raw`-(?=\s)|[|>][-+\d]*(?=[ \t]*(?:\n|$))`, 'operator'],
  [String.raw`[^\s#{}[\],:"'&*!](?:[^\s,\]}:]|:(?=\S))*`, literalOf],
];

const json: readonly Rule[] = [
  [String.raw`"(?:[^"\\\n]|\\.)*"(?=[ \t]*:)`, 'key'],
  [DOUBLE, 'string'],
  [String.raw`\/\/[^\n]*`, 'comment'],
  [BLOCK_COMMENT, 'comment'],
  [String.raw`-?${NUMBER}`, numberOf],
  [NAME, literalOf],
];

const script: readonly Rule[] = [
  [String.raw`\/\/[^\n]*`, 'comment'],
  [BLOCK_COMMENT, 'comment'],
  [BACKTICK, 'string'],
  [DOUBLE, 'string'],
  [SINGLE, 'string'],
  [String.raw`@[\w$]+`, 'annotation'],
  [NUMBER, numberOf],
  [
    NAME,
    wordsOf(
      'abstract as async await break case catch class const continue debugger declare default delete do else enum export extends false finally for from function get if implements import in instanceof interface is keyof let new null of private protected public readonly return satisfies set static super switch this throw true try type typeof undefined var void while with yield',
      'any bigint boolean never number object string symbol unknown',
    ),
  ],
  [OPERATOR, 'operator'],
];

const go: readonly Rule[] = [
  [String.raw`\/\/[^\n]*`, 'comment'],
  [BLOCK_COMMENT, 'comment'],
  ['`[^`]*`?', 'string'],
  [DOUBLE, 'string'],
  [SINGLE, 'string'],
  [NUMBER, numberOf],
  [
    NAME,
    wordsOf(
      'break case chan const continue default defer else fallthrough false for func go goto if import interface iota map nil package range return select struct switch true type var',
      'any bool byte comparable complex128 complex64 error float32 float64 int int16 int32 int64 int8 rune string uint uint16 uint32 uint64 uint8 uintptr',
    ),
  ],
  [OPERATOR, 'operator'],
];

const python: readonly Rule[] = [
  [String.raw`#[^\n]*`, 'comment'],
  [String.raw`[rRbBfFuU]{0,2}"""(?:[^"\\]|\\[\s\S]|"(?!""))*(?:""")?`, 'string'],
  [String.raw`[rRbBfFuU]{0,2}'''(?:[^'\\]|\\[\s\S]|'(?!''))*(?:''')?`, 'string'],
  [String.raw`[rRbBfFuU]{0,2}${DOUBLE}`, 'string'],
  [String.raw`[rRbBfFuU]{0,2}${SINGLE}`, 'string'],
  [String.raw`@[\w.]+`, 'annotation'],
  [NUMBER, numberOf],
  [
    NAME,
    wordsOf(
      'and as assert async await break case class continue def del elif else except False finally for from global if import in is lambda match None nonlocal not or pass raise return self True try while with yield',
      'bool bytes dict float int list object set str tuple',
    ),
  ],
  [OPERATOR, 'operator'],
];

const sql: readonly Rule[] = [
  [String.raw`--[^\n]*`, 'comment'],
  [BLOCK_COMMENT, 'comment'],
  [String.raw`'(?:[^']|'')*'?`, 'string'],
  [String.raw`"[^"\n]*"?`, 'variable'],
  ['`[^`\\n]*`?', 'variable'],
  [NUMBER, numberOf],
  [
    NAME,
    wordsOf(
      'add all alter and as asc begin between by cascade case check column commit constraint create cross database default delete desc distinct drop else end exists explain false foreign from full grant group having if in index inner insert into is join key left like limit not null offset on or order outer over partition primary references replace returning revoke right rollback schema select set table then to transaction trigger true truncate union unique update using values view when where window with',
      'bigint blob boolean bytea char date decimal double float int integer interval json jsonb numeric real serial smallint text time timestamp timestamptz uuid varchar',
      true,
    ),
  ],
  [OPERATOR, 'operator'],
];

const dockerfile: readonly Rule[] = [
  [String.raw`^[ \t]*#[^\n]*`, 'comment'],
  [
    String.raw`^[ \t]*(?:ADD|ARG|CMD|COPY|ENTRYPOINT|ENV|EXPOSE|FROM|HEALTHCHECK|LABEL|MAINTAINER|ONBUILD|RUN|SHELL|STOPSIGNAL|USER|VOLUME|WORKDIR|add|arg|cmd|copy|entrypoint|env|expose|from|healthcheck|label|run|user|volume|workdir)(?=\s)`,
    'keyword',
  ],
  [DOUBLE, 'string'],
  [SINGLE, 'string'],
  [VARIABLE, 'variable'],
  [String.raw`--[A-Za-z][\w-]*`, 'annotation'],
  [String.raw`[\w./:@%+,~-][\w./:@%+,~#-]*(?==)`, 'key'],
  [
    String.raw`[\w./:@%+,~-][\w./:@%+,~#-]*`,
    (word) => (word === 'AS' || word === 'as' ? 'keyword' : undefined),
  ],
  [String.raw`[|&;<>=\\]+`, 'operator'],
];

const hcl: readonly Rule[] = [
  [String.raw`#[^\n]*`, 'comment'],
  [String.raw`\/\/[^\n]*`, 'comment'],
  [BLOCK_COMMENT, 'comment'],
  [DOUBLE, 'string'],
  [NUMBER, numberOf],
  [String.raw`[A-Za-z_][\w-]*(?=[ \t]*=(?![=>]))`, 'key'],
  [
    String.raw`[A-Za-z_][\w-]*`,
    wordsOf(
      'backend check data dynamic else endfor endif false for if import in lifecycle locals module moved null output provider provisioner resource terraform true variable',
      'any bool list map number object set string tuple',
    ),
  ],
  [OPERATOR, 'operator'],
];

const settings: readonly Rule[] = [
  [String.raw`[#;][^\n]*`, 'comment'],
  [String.raw`^[ \t]*\[[^\]\n]*\]?\]?`, 'type'],
  [String.raw`(?:"[^"\n]*"|[\w./-]+)(?=[ \t]*=)`, 'key'],
  [String.raw`"""(?:[^"\\]|\\[\s\S]|"(?!""))*(?:""")?`, 'string'],
  [DOUBLE, 'string'],
  [String.raw`'[^'\n]*'?`, 'string'],
  [String.raw`[^\s=#;"',[\]{}][^\s,\]}]*`, literalOf],
  ['=', 'operator'],
];

const diff: readonly Rule[] = [
  [String.raw`^(?:diff|index|---|\+\+\+)(?=\s)[^\n]*`, 'comment'],
  [String.raw`^@@[^\n]*`, 'annotation'],
  [String.raw`^\+[^\n]*`, 'added'],
  [String.raw`^-[^\n]*`, 'removed'],
  [String.raw`[^\n]+`, undefined],
];

const LANGUAGES: ReadonlyArray<readonly [names: string, rules: readonly Rule[]]> = [
  ['sh bash shell zsh console shell-session shellsession', shell],
  ['yaml yml', yaml],
  ['json jsonc json5', json],
  ['js jsx mjs cjs ts tsx mts cts javascript typescript', script],
  ['go golang', go],
  ['py python python3', python],
  ['sql mysql postgres postgresql psql sqlite', sql],
  ['docker dockerfile containerfile', dockerfile],
  ['hcl tf terraform', hcl],
  ['toml ini conf cfg properties dotenv env', settings],
  ['diff patch', diff],
];

/** The rules of a language by any of its names, or undefined for one that is not known. */
export const rulesOf = (language: string): readonly Rule[] | undefined => {
  const name = language.toLowerCase();
  return LANGUAGES.find(([names]) => names.split(' ').includes(name))?.[1];
};
