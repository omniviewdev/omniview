import type { GraphStatementResult } from '@omniviewdev/runtime/models';
import type { Envelope } from '@omniviewdev/runtime/api';
import { JOINS_STATEMENT } from './catalogStatements';
import { answerOf, LIST_ROWS, moreRowsOf } from './statement';

// How the kinds of a connection are joined, as the history says it of what it holds: the relationship and the kind at each end, which way the relationship reads, with how many of it there are. The map of the kinds is made of it, and so are the examples of the
// Query view, because a statement that starts from a kind that has no relationship of the one it asks for reads nothing, and the history reads a statement from at most a hundred resources of the kind it starts from, so it matters which end of a join it starts
// from. The page asks the history in the history's own language, with the procedure that its documentation names for it.

/**
 * One row of the answer: a relationship by its name, the kinds at its two ends as the history stores them (the end that holds the relationship first), and how many relationships of it there are now that are stored in one sense. `inverse` says which: `false`
 * when they were stored from the kind that holds the relationship to the kind it names, `true` when the other way, and it is `undefined` when the history stopped looking before it knew. `exact` is whether the count is how many there are and not a lower bound.
 * A pair of kinds has one row for each sense that its relationships are stored in, so up to three.
 */
export type Join = {
  readonly type: string;
  readonly from: string;
  readonly to: string;
  readonly inverse: boolean | undefined;
  readonly count: number;
  readonly exact: boolean;
};

/** The rows an answer holds, or `undefined` when it lacks a column of them (it is not an answer of this statement): a row that is not one is left out. */
export function joinsOf(envelope: Envelope): readonly Join[] | undefined {
  const at = (name: string): number => envelope.columns.findIndex((column) => column.name === name);
  const [type, from, to, inverse, count, exact] = [
    at('type'),
    at('src_kind'),
    at('dst_kind'),
    at('inverse'),
    at('count'),
    at('exact'),
  ];
  if (type < 0 || from < 0 || to < 0 || inverse < 0 || count < 0 || exact < 0) {
    return undefined;
  }

  const joins: Join[] = [];
  for (const row of envelope.rows) {
    const [kind, source, target, sense, many, whole] = [
      row[type],
      row[from],
      row[to],
      row[inverse],
      row[count],
      row[exact],
    ];
    if (
      kind?.tag === 'string' &&
      source?.tag === 'string' &&
      target?.tag === 'string' &&
      (sense?.tag === 'bool' || sense?.tag === 'null') &&
      many?.tag === 'int' &&
      whole?.tag === 'bool'
    ) {
      joins.push({
        type: kind.text,
        from: source.text,
        to: target.text,
        inverse: sense.tag === 'bool' ? sense.value : undefined,
        count: Number(many.text),
        exact: whole.value,
      });
    }
  }

  return joins;
}

/** What the history answered of how the kinds are joined: the rows, whether it stopped looking (`scan`) before it knew which way some of the relationships read, and whether the rows it was asked for are all that cut the list (`rowsCut`): more of them are there. */
export type JoinsRead = {
  readonly joins: readonly Join[];
  readonly cut: boolean;
  readonly rowsCut: boolean;
};

/** What the history answered to a read of `asked` rows, or `undefined` when it refused the statement, did not answer it, or answered in a form the page does not read: how the kinds are joined is then not known, which is not the same as none. */
export function readJoins(
  result: GraphStatementResult,
  asked: number = LIST_ROWS,
): JoinsRead | undefined {
  const sent = { text: JOINS_STATEMENT, at: '', rows: asked, explain: false };
  const view = answerOf(result, sent, 0);
  const joins = view.kind === 'ready' ? joinsOf(view.envelope) : undefined;
  return view.kind === 'ready' && joins !== undefined
    ? {
        joins,
        cut: view.envelope.meta.truncated.includes('scan'),
        rowsCut: moreRowsOf(view, sent, undefined) !== undefined,
      }
    : undefined;
}

/** A relationship between two kinds, whichever sense its relationships are stored in: the rows of the pair, and how many there are in all, which is a lower bound when the count of any row is. */
export type Pair = {
  readonly type: string;
  readonly from: string;
  readonly to: string;
  readonly count: number;
  readonly exact: boolean;
  readonly rows: readonly Join[];
};

/** The rows by pair of kinds and relationship, in the order a pair first comes. */
export function pairsOf(joins: readonly Join[]): readonly Pair[] {
  const held = new Map<string, Join[]>();
  for (const join of joins) {
    const key = JSON.stringify([join.type, join.from, join.to]);
    const rows = held.get(key);
    if (rows === undefined) {
      held.set(key, [join]);
    } else {
      rows.push(join);
    }
  }

  return [...held.values()].map((rows) => {
    const [first] = rows;
    return {
      type: first?.type ?? '',
      from: first?.from ?? '',
      to: first?.to ?? '',
      count: rows.reduce((sum, row) => sum + row.count, 0),
      exact: rows.every((row) => row.exact),
      rows,
    };
  });
}
