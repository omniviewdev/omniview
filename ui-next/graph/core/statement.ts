import { parseInstant, type CodeEditorMarker } from '@omniviewdev/kit';
import type { GraphHistoryStatementResult } from '@omniviewdev/runtime/models';
import { markersOf } from './diagnostic';
import { ENVELOPE_VERSION, readEnvelope, type Envelope } from './envelope';
import type { Problem } from './problem';
import { isRecord } from './wire';

// What the Advanced view knows of a statement it ran: what it sent, and what came of it. The states are told apart so that none is drawn as another: a statement that was refused with a place in it, one the host would not run here (denied), one that
// failed, one that was cancelled, a time before the history starts, an answer the page cannot read (an envelope of a version it does not know, or one that is not what the seam says), and an answer that was read, which may be cut, partial or empty.

/** What was sent: the text, with every line break a line feed, and the instant it was asked to read as of (`''`: now). */
export type Sent = { readonly text: string; readonly at: string };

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
  | { readonly kind: 'version'; readonly version: number }
  /** The time the statement was asked to read as of is before the history starts, so there is nothing of it to read. */
  | { readonly kind: 'before-start'; readonly start: string }
  /** The statement was refused: what is wrong with it, and where, as the host says it. `markers` are that place in the text that was sent. */
  | { readonly kind: 'refused'; readonly message: string; readonly line: number; readonly column: number; readonly markers: readonly CodeEditorMarker[] }
  | { readonly kind: 'ready'; readonly envelope: Envelope; readonly took: number };

/** The result of a statement the host ran, as the page draws it. `took` is how long the call took, in milliseconds. */
export function answerOf(result: GraphHistoryStatementResult, sent: Sent, took: number): StatementView {
  if (result.diagnostic !== null) {
    const { message, line, column } = result.diagnostic;
    return { kind: 'refused', message, line, column, markers: markersOf(result.diagnostic, sent.text) };
  }

  if (result.envelopeVersion !== ENVELOPE_VERSION) {
    return { kind: 'version', version: result.envelopeVersion };
  }

  // The envelope says its own version too: an answer whose two versions differ is not one the page reads.
  const own = isRecord(result.envelope) ? result.envelope.version : undefined;
  if (own !== ENVELOPE_VERSION) {
    return typeof own === 'number' ? { kind: 'version', version: own } : { kind: 'unreadable' };
  }

  const envelope = readEnvelope(result.envelope);
  return envelope === undefined ? { kind: 'unreadable' } : { kind: 'ready', envelope, took };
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
      return at !== undefined && start !== undefined && at < start ? { kind: 'before-start', start: historyStart } : { kind: 'failed', problem };
    }

    case 'other':
      return { kind: 'failed', problem };
  }
}
