import type { BadgeProps, StatusSummaryItem } from '@omniviewdev/kit';
import { instantOfWire } from '@omniviewdev/runtime/api';
import { STATEMENT } from '../../words';
import type { GraphSnapshot } from '../model';
import type { Say } from '../present';
import { statementNotesOf } from '../query';
import { moreRowsOf, STATEMENT_SIZES, type More } from '../statement';
import { asOfOf, limitOf } from './clauses';

// Only the editor needs to read the statement to draw its toolbar and footer.
// The catalogue and examples in the rail must not load the language parser.

/** What the toolbar says of the time a statement names itself with an `AS OF`, in place of the control for the time: `written` is for what the page can’t read as a time (a parameter, a call), which it shows as the statement writes it. */
export type OwnTime = { readonly text: string; readonly written: boolean };

export function ownTimeOf(text: string, say: Say): OwnTime | undefined {
  const own = asOfOf(text);
  if (own === undefined) {
    return undefined;
  }

  const instant = own.literal === undefined ? undefined : instantOfWire(own.literal);
  if (instant !== undefined) {
    return { text: STATEMENT.at.shown(say.moment(instant)), written: false };
  }

  return /^now\(\s*\)$/iu.test(own.operand)
    ? { text: STATEMENT.at.live, written: false }
    : { text: own.text, written: true };
}

/** The line under the result, as the footer of the grid of a database tool is: what the answer holds and what can be done about it, and no sentence. */
export type StatementFooter = {
  /** The count of rows (`500+` when a bound cut them or the statement's own LIMIT held them), and a mark for each thing the answer may get wrong. */
  readonly start: readonly StatusSummaryItem[];
  /** The statement's own `LIMIT`, as it is written, whenever the statement that ran has one: a token that selects the clause in the editor. */
  readonly limit: string | undefined;
  /** The page size now chosen (the value of one of `sizes`) and the sizes there are. */
  readonly size: string;
  readonly sizes: ReadonlyArray<{ readonly value: string; readonly label: string }>;
  /** Load more: the next step of rows, or that the steps are used up. None when the rows are not what cut the answer: it is whole, or narrowing the statement is what shows more. */
  readonly more: More | undefined;
  /** The time the answer was read as of, and how long the read took. */
  readonly end: readonly StatusSummaryItem[];
};

/**
 * What the line under the result holds. The count says how many rows, with a `+` when more exist: when a bound of the history cut them (in the warning tone, with the name of the bound for its tip) or when the statement's own LIMIT held them (neutral: the LIMIT
 * is the person's own, and its token is beside the count). A mark follows for what the answer may get wrong, and none when it is complete: partly observed; maybe incomplete when it is not known to be complete and nothing says why; and, when a time of the answer is
 * only a bound (a resource or a relationship found after a gap, or a bare instant that the answer says is one), the tilde of a range with the number of rows that hold one. The time it read as of and how long it took are muted, at the other end. A mark is a glyph
 * with a name, and its sentence is for assistive technology. Nothing while no answer is shown.
 */
export function statementFooterOf(state: GraphSnapshot, say: Say): StatementFooter | undefined {
  const { view, sent, rows: size, rowLimit } = state.query;
  if (view.kind !== 'ready') {
    return undefined;
  }

  const { meta, rows } = view.envelope;
  const notes = statementNotesOf(state);
  const cut = notes.find((note) => note.id === 'cut');
  const partial = notes.find((note) => note.id === 'partial');
  const marks: BadgeProps[] = [];
  if (partial !== undefined) {
    marks.push({
      icon: 'circle-half',
      tone: 'warning',
      label: partial.title,
      description: partial.message,
    });
  }

  // Not known to be complete and nothing says why: a bound, a part that was not observed or the statement's own LIMIT each say what was left out already.
  if (!meta.complete && cut === undefined && partial === undefined && !meta.limitReached) {
    marks.push({ icon: 'circle-dashed', tone: 'warning', ...STATEMENT.marks.unsure });
  }

  // One mark for the times that are only bounds, with the number of rows that hold a resource or a relationship with one. A cell that is a bare instant can’t carry the mark, so the answer says so as a whole (`boundedInstants`): the mark then has no number
  // when no row is counted.
  const { boundedRows } = view.envelope;
  if (boundedRows > 0 || meta.boundedInstants) {
    const description = [
      boundedRows > 0 ? STATEMENT.marks.ranges.rows : '',
      meta.boundedInstants ? STATEMENT.marks.ranges.instants : '',
    ]
      .filter((sentence) => sentence !== '')
      .join(' ');
    marks.push({
      range: true,
      ...(boundedRows > 0 ? { count: boundedRows } : {}),
      label: STATEMENT.marks.ranges.label,
      description,
    });
  }

  // A bound's cut is the count itself, `500+` in the warning tone, with the name of the bound for a tip: a glyph beside it would say the same again.
  const count = STATEMENT.footerRows(rows.length, meta.truncated.length > 0 || meta.limitReached);
  const total: StatusSummaryItem = {
    ...count,
    ...(cut === undefined ? {} : { tone: 'warning' as const, detail: cut.title }),
  };
  const asOf = meta.asOf === '' ? undefined : say.moment(meta.asOf);
  const end: StatusSummaryItem[] = [];
  if (meta.live) {
    end.push({
      text: asOf === undefined ? STATEMENT.at.live : STATEMENT.readNow(asOf),
      tone: 'muted',
    });
  } else if (asOf !== undefined) {
    end.push({ text: STATEMENT.asOf(asOf), tone: 'muted' });
  }

  end.push({ text: STATEMENT.took(view.took), tone: 'muted' });
  return {
    start: [total, ...marks.map((badge): StatusSummaryItem => ({ badge }))],
    limit: sent === undefined || sent.explain ? undefined : limitOf(sent.text)?.text,
    size: String(size),
    sizes: STATEMENT_SIZES.filter((rows) => rowLimit === undefined || rows <= rowLimit).map(
      (rows) => ({ value: String(rows), label: STATEMENT.pageSize.option(rows) }),
    ),
    more: moreRowsOf(view, sent, rowLimit),
    end,
  };
}
