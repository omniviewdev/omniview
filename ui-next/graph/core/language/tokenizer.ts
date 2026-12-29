import type { EditorToken, EditorTokenizer } from '@omniviewdev/kit';
import { advance, samePosition, START, type Position, type Role, type Step } from './grammar';
import { lex, nextOf, type LexMode } from './lexer';

// How the editor reads a statement, a line at a time. It is the lexer and the grammar's machine of the rest of this folder (`lexer.ts`, `grammar.ts`), run over a line from where the line before it left them, so that what is coloured is what the language reads,
// and the page's own reading of a statement (`names.ts`) and this agree on every word, name, string and comment. A line that starts inside a comment, a string or a name continues it, as what it was: the editor does not read the lines before it again.

/** What a line leaves to the next: what it ends inside (and what that token is), and where the statement is. */
export type LineState = {
  readonly mode: LexMode;
  readonly role: Role;
  readonly position: Position;
};

/** The name of the token that each role is drawn as. A role with no name (a character the language has no use for) is plain text. */
export const TOKEN_OF: Readonly<Partial<Record<Role, string>>> = {
  keyword: 'keyword',
  function: 'function',
  procedure: 'procedure',
  type: 'type',
  variable: 'variable',
  property: 'property',
  key: 'key',
  parameter: 'parameter',
  string: 'string',
  number: 'number',
  comment: 'comment',
  operator: 'operator',
};

/** The role of the theme that colours each token. Kinds and the types of relationships are the names the history keeps things under, and take the annotation colour: the theme's type colour is the colour of the text in every theme, so it would not set them apart. */
export const COLOUR_OF = {
  keyword: 'keyword',
  function: 'function',
  procedure: 'function',
  type: 'annotation',
  variable: 'variable',
  property: 'key',
  key: 'key',
  parameter: 'annotation',
  string: 'string',
  number: 'number',
  comment: 'comment',
  operator: 'operator',
} as const;

const OPENING: LineState = { mode: 'root', role: 'plain', position: START };

export const STATEMENT_TOKENIZER: EditorTokenizer<LineState> = {
  start: OPENING,
  tokenize(line, state) {
    const { tokens: pieces, mode } = lex(line, state.mode);
    const tokens: EditorToken[] = [];
    let position = state.position;
    let role = state.role;
    for (const [index, piece] of pieces.entries()) {
      // The first piece of a line that starts inside a token is the rest of it: it is what it was, and the statement is where the line before left it.
      const read: Step =
        index === 0 && state.mode !== 'root'
          ? { role: state.role, position }
          : advance(position, {
              kind: piece.kind,
              text: line.slice(piece.start, piece.end),
              next: nextOf(line, pieces, index),
            });
      position = read.position;
      role = read.role;
      const token = TOKEN_OF[read.role];
      if (token !== undefined) {
        tokens.push({ start: piece.start, end: piece.end, token });
      }
    }

    return { tokens, end: { mode, role: mode === 'root' ? 'plain' : role, position } };
  },
  same: (a, b) => a.mode === b.mode && a.role === b.role && samePosition(a.position, b.position),
};
