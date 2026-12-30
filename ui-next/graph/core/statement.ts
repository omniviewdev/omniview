import { parseInstant, type CodeEditorMarker } from '@omniviewdev/kit';
import type { GraphDiagnostic, GraphStatementResult } from '@omniviewdev/runtime/models';
import { inWhole, markersOf, type Within } from './diagnostic';
import { ENVELOPE_VERSION, readEnvelope, type Envelope } from '@omniviewdev/runtime/api';
import type { Problem } from './problem';
import { isRecord } from '../../shell/core/values';

// What the Query view knows of a statement it ran: what it sent, and what came of it. The states are told apart so that none is drawn as another: a statement that was refused with a place in it, one the host would not run here (denied), one that
// failed, one that was cancelled, a time before the history starts, an answer the page cannot read (an envelope of a version it does not know, or one that is not what the seam says), and an answer that was read, which may be cut, partial or empty.

/**
 * Everything needed to repeat the same read with a different page size, independent of later edits. `within` is set when the statement is a part of the text in the editor (the statement at the caret, or a selection): `text` is the part, which is what the host
 * is sent, and `within` is the text it is part of, which is what an edit is told from and where a refusal is drawn. It is never sent.
 */
export type Sent = {
  readonly text: string;
  readonly at: string;
  readonly rows: number;
  readonly explain: boolean;
  readonly params?: Readonly<Record<string, unknown>>;
  readonly within?: Within;
};

/** Keep the original answer by reference: the grid resolves cells, Raw and Copy JSON show the actual wire document. */
export type StatementAnswer = {
  readonly kind: 'ready';
  readonly envelope: Envelope;
  readonly took: number;
  readonly result: Extract<GraphStatementResult, { readonly diagnostic: null }>;
};

export type StatementView =
  /** Nothing has been run in this tab. */
  | { readonly kind: 'idle' }
  | { readonly kind: 'running' }
  | { readonly kind: 'cancelled' }
  /** The host does not let this window run statements: a refusal of the class `FORBIDDEN`, and no other failure. */
  | { readonly kind: 'denied'; readonly problem: Problem }
  | { readonly kind: 'failed'; readonly problem: Problem }
  /** The history answered, and the page cannot read it: the envelope is not what the seam says. None of it is drawn. */
  | { readonly kind: 'unreadable' }
  /** The answer is of an envelope version this page does not know. */
  | { readonly kind: 'version' }
  /** The time the statement was asked to read as of is before the history starts, so there is nothing of it to read. */
  | { readonly kind: 'before-start'; readonly start: string }
  /** Where the refusal points in the statement and, for a bad binding, the field that needs a value. */
  | (GraphDiagnostic & {
      readonly kind: 'refused';
      readonly markers: readonly CodeEditorMarker[];
      readonly parameter?: string;
    })
  | StatementAnswer;

export function refusalOf(
  diagnostic: GraphDiagnostic,
  text: string,
  parameter?: string,
  within?: Within,
): Extract<StatementView, { kind: 'refused' }> {
  const placed = within === undefined ? diagnostic : inWhole(diagnostic, within);
  return {
    kind: 'refused',
    ...placed,
    markers: markersOf(placed, within?.text ?? text),
    parameter,
  };
}

/** The result of a statement the host ran, as the page draws it. `took` is how long the call took, in milliseconds. */
export function answerOf(result: GraphStatementResult, sent: Sent, took: number): StatementView {
  if (result.diagnostic !== null) {
    return refusalOf(result.diagnostic, sent.text, undefined, sent.within);
  }

  const own = isRecord(result.envelope) ? result.envelope.version : undefined;
  if (
    result.envelopeVersion !== ENVELOPE_VERSION ||
    (typeof own === 'number' && own !== ENVELOPE_VERSION)
  ) {
    return { kind: 'version' };
  }

  const envelope = readEnvelope(result.envelope);
  return envelope === undefined
    ? { kind: 'unreadable' }
    : { kind: 'ready', envelope, took, result };
}

/**
 * What a failed call is. Only a refusal of the class `FORBIDDEN` is a denial: any other failure is said as the failure it is, in the host's words, with the request's id. A call the host ended is cancelled. A statement that failed with "not found" while the
 * time it asked for is before the history starts has no history to read; any other "not found" is the host's own. An answer that breaks what the seam says is a failure of the host (`INTERNAL`), and the host words every `INTERNAL` alike, so it is the plain failure.
 */
export function failureOf(problem: Problem, sent: Sent, historyStart: string): StatementView {
  switch (problem.kind) {
    case 'forbidden':
      return { kind: 'denied', problem };
    case 'cancelled':
      return { kind: 'cancelled' };
    case 'not-found': {
      const at = parseInstant(sent.at);
      const start = parseInstant(historyStart);
      return at !== undefined && start !== undefined && at < start
        ? { kind: 'before-start', start: historyStart }
        : { kind: 'failed', problem };
    }

    case 'other':
      return { kind: 'failed', problem };
  }
}

/** The rows a statement is asked for, by the step the person chose: the size of the page of its result, and the rungs that Load more climbs. The last is the most the host returns (`graphhistory.MaxStatementRows`: 10 000). */
export const STATEMENT_SIZES = [100, 500, 1_000, 5_000, 10_000] as const;

/** Where a statement starts: 500 rows, which the table draws at once and the history reads in half the work of the 1 000 the page asked for before. */
export const STATEMENT_PAGE = 500;

/** The most rows the page asks for in the reads of its own that the examples are made from (how the kinds are joined, which carry which label keys): the host's own default. A statement of the person is asked for `STATEMENT_PAGE` rows, and more when they ask. Until an answer says that its caller has no budget of the hub's, these reads ask for `STATEMENT_PAGE` too, which a guest may be asked for, and a list that this cut is read again for `LIST_ROWS`, once. */
export const LIST_ROWS = 1_000;

/** What Load more does for the answer that is shown: it asks for the next step (`available`), or cannot (`maximum`: the answer was cut at the most the host returns). None when it has nothing to do: the answer is whole, or what cut it is not the number of rows. */
export type More =
  | { readonly kind: 'available'; readonly rows: number }
  | { readonly kind: 'maximum' };

/**
 * Whether the rows of the shown answer, and no other bound, are what cut it: the history says it cut the rows (`rows`, and no other cause beside it), the answer holds as many as it was asked for, and the statement's own `LIMIT` did not hold it back. Then more rows
 * exist, and asking for more shows them. When another bound cut it (the scan, the nodes, the depth), or a step of the statement stopped at its own limit with fewer rows than it was asked for, or the statement's `LIMIT` is what stopped it, more rows are not what
 * the person needs: narrowing the statement is, and nothing here offers more.
 */
export function moreRowsOf(
  view: StatementView,
  sent: Sent | undefined,
  rowLimit: number | undefined,
): More | undefined {
  if (view.kind !== 'ready' || sent === undefined) {
    return undefined;
  }

  const { meta, rows } = view.envelope;
  if (
    meta.truncated.length === 0 ||
    meta.truncated.some((cause) => cause !== 'rows') ||
    meta.limitReached ||
    rows.length < (meta.maxRows ?? sent.rows)
  ) {
    return undefined;
  }

  const next = STATEMENT_SIZES.find((size) => size > sent.rows);
  if (next !== undefined && rowLimit !== undefined && next > rowLimit) {
    return undefined;
  }

  return next === undefined ? { kind: 'maximum' } : { kind: 'available', rows: next };
}
