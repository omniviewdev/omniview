import type { GraphHistoryStatementResult } from '@omniviewdev/runtime/models';
import type { Envelope } from './envelope';
import { answerOf } from './statement';

// How the kinds of a connection are joined, as the history says it of what it holds: the relationship and the kind at each end, with how many of it there are. The examples of the Advanced view are made from it, because a statement that starts from a
// kind that has no relationship of the one it asks for reads nothing, and the history reads a statement from at most a hundred resources of the kind it starts from, so it matters which end of a join it starts from. The page asks the history in
// the history's own language, with the procedure that its documentation names for it.

/** One way two kinds are joined: the relationship by its name, the kinds at its two ends as the history stores them (the end that holds the relationship first), and how many relationships of it there are now. */
export type Join = { readonly type: string; readonly from: string; readonly to: string; readonly count: number };

/** The statement that reads how kinds are joined. */
export const JOINS_STATEMENT = 'CALL graph.catalog({facet: \'edgeTypes\'}) YIELD type, src_kind, dst_kind, count RETURN type, src_kind, dst_kind, count';

/** The joins an answer holds, or none when it lacks a column of them: a row that is not one is left out. */
export function joinsOf(envelope: Envelope): readonly Join[] {
  const at = (name: string): number => envelope.columns.findIndex((column) => column.name === name);
  const [type, from, to, count] = [at('type'), at('src_kind'), at('dst_kind'), at('count')];
  if (type < 0 || from < 0 || to < 0 || count < 0) {
    return [];
  }

  const joins: Join[] = [];
  for (const row of envelope.rows) {
    const [kind, source, target, many] = [row[type], row[from], row[to], row[count]];
    if (kind?.tag === 'string' && source?.tag === 'string' && target?.tag === 'string' && many?.tag === 'int') {
      joins.push({ type: kind.text, from: source.text, to: target.text, count: Number(many.text) });
    }
  }

  return joins;
}

/** The joins the history answered, or none when it refused the statement, did not answer it, or answered in a form the page does not read. Never a failure: the examples are made without them. */
export function joinsFrom(result: GraphHistoryStatementResult): readonly Join[] {
  const view = answerOf(result, { text: JOINS_STATEMENT, at: '' }, 0);
  return view.kind === 'ready' ? joinsOf(view.envelope) : [];
}
