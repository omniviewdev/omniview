import type { GraphStatementResult } from '@omniviewdev/runtime/models';
import type { Envelope } from '@omniviewdev/runtime/api';
import { answerOf, LIST_ROWS, moreRowsOf } from './statement';

// Which kinds carry which label keys, as the history says it of what it holds: the kind, the key, and how many resources of the kind carry it. The example of a label in the Query view is made from it, because a statement that filters by a label
// key reads resources and filters them after, and the history reads only the first of a numerous kind, so one that starts from no kind may read none that carries the key. The page asks the history in the history's own language, with the procedure
// that its documentation names for it, as it asks how the kinds are joined (`joins.ts`).

/** One label key a kind carries: the kind as the history stores it, the key, and how many resources of the kind carry it now. */
export type Carrier = { readonly kind: string; readonly key: string; readonly count: number };

/** What the history answered of which kinds carry which label keys, to a read of `asked` rows: the label keys, and whether the rows it was asked for are all that cut the list (`rowsCut`): more of them are there. */
export type CarriersRead = { readonly carriers: readonly Carrier[]; readonly rowsCut: boolean };

/** The statement that reads which kinds carry which label keys. */
export const CARRIERS_STATEMENT = 'CALL graph.catalog({facet: \'labelKeys\'}) YIELD kind, label, count RETURN kind, label, count';

/** The label keys the kinds carry, as an answer holds them, or `undefined` when it lacks a column of them (it is not an answer of this statement): a row that is not one is left out. */
export function carriersOf(envelope: Envelope): readonly Carrier[] | undefined {
  const at = (name: string): number => envelope.columns.findIndex((column) => column.name === name);
  const [kind, label, count] = [at('kind'), at('label'), at('count')];
  if (kind < 0 || label < 0 || count < 0) {
    return undefined;
  }

  const carriers: Carrier[] = [];
  for (const row of envelope.rows) {
    const [of, key, many] = [row[kind], row[label], row[count]];
    if (of?.tag === 'string' && key?.tag === 'string' && many?.tag === 'int') {
      carriers.push({ kind: of.text, key: key.text, count: Number(many.text) });
    }
  }

  return carriers;
}

/** The label keys the kinds carry, as the history answered, or `undefined` when it refused the statement, did not answer it, or answered in a form the page does not read: which keys the kinds carry is then not known, which is not the same as none. */
export function readCarriers(result: GraphStatementResult, asked: number = LIST_ROWS): CarriersRead | undefined {
  const sent = { text: CARRIERS_STATEMENT, at: '', rows: asked, explain: false };
  const view = answerOf(result, sent, 0);
  const carriers = view.kind === 'ready' ? carriersOf(view.envelope) : undefined;
  return view.kind === 'ready' && carriers !== undefined ? { carriers, rowsCut: moreRowsOf(view, sent, undefined) !== undefined } : undefined;
}

/** The label keys the kinds carry, as the history answered, or none when it refused the statement, did not answer it, or answered in a form the page does not read. Never a failure: the examples are made without them. */
export const carriersFrom = (result: GraphStatementResult): readonly Carrier[] => readCarriers(result)?.carriers ?? [];
