import type { EditorCompletion, EditorLanguageDefinition } from '@omniviewdev/kit';
import type { GraphSnapshot } from '../model';
import { completeStatement, TRIGGERS, type Vocabulary } from './complete';
import { COLOUR_OF, STATEMENT_TOKENIZER } from './tokenizer';

// The statement language of the Query view, for the kit's editor: how it is read and coloured (`tokenizer.ts`: the lexer and the grammar of this folder, which read a statement as the history does), and what is offered at the caret (`complete.ts`), made of what the
// view already holds. The kit knows no language: this is the definition it is given, and the function that answers it at each request.

/** The statement language, as the kit's `CodeEditor` takes a language: registered once by its id, so every editor of the page is given this one. */
export const STATEMENT_LANGUAGE: EditorLanguageDefinition = {
  id: 'graph-statement',
  tokenizer: STATEMENT_TOKENIZER,
  tokens: COLOUR_OF,
  comments: { line: '//', block: ['/*', '*/'] },
  brackets: [
    ['(', ')'],
    ['[', ']'],
    ['{', '}'],
  ],
  autoClosing: [
    { open: '(', close: ')', notIn: ['string', 'comment'] },
    { open: '[', close: ']', notIn: ['string', 'comment'] },
    { open: '{', close: '}', notIn: ['string', 'comment'] },
    { open: "'", close: "'", notIn: ['string', 'comment'] },
    { open: '"', close: '"', notIn: ['string', 'comment'] },
    { open: '`', close: '`', notIn: ['string', 'comment'] },
  ],
  word: /[\p{L}_][\p{L}\p{Nd}_]*/u,
  triggers: TRIGGERS,
  signatureTriggers: ['(', ','],
};

/** What a statement is written from, as the view holds it now: the kinds, relationships and label keys of the history, how they are joined and carried, and the two times the page knows. Read from the snapshot, with nothing asked of the history. */
export function vocabularyOf(state: GraphSnapshot): Vocabulary {
  const { query } = state;
  const catalog = query.catalog.kind === 'ready' ? query.catalog.catalog : undefined;
  return {
    kinds:
      catalog?.types.map((entry) => ({
        token: entry.name,
        name: state.kindName(entry.name),
        count: entry.count,
      })) ?? [],
    types: catalog?.relationships.map((entry) => ({ token: entry.name, count: entry.count })) ?? [],
    labelKeys: catalog?.labelKeys.map((entry) => ({ key: entry.name, count: entry.count })) ?? [],
    joins: query.joins,
    carriers: query.carriers,
    provider: query.provider,
    shown: state.request.at,
    start: state.access.kind === 'ready' ? state.access.historyStart : undefined,
  };
}

/** What the editor offers at the caret while the view is as `state` says. It is made when a person asks, so that the lists are sorted for the ones who ask and not for every change of the page. */
export const completionOf =
  (state: GraphSnapshot): EditorCompletion =>
  (request) =>
    completeStatement(vocabularyOf(state), request);

export type { Vocabulary } from './complete';
export { asOfOf, limitOf, type AsOfSpan, type ClauseSpan } from './clauses';
