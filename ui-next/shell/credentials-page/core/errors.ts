import type { Failure } from './types';
import { BOUNDS, plain } from './text';
import {
  entryOf,
  GENERIC_FAILURE,
  REASON_CODES,
  REASONS,
  REMOVAL_LIST_CODE,
  REMOVAL_LIST_TEXT,
  TIMEOUT_CODE,
} from './words';

// What a refused read says, from the host's own envelope (`apperror.AppError`: a type, a stable code, a title and a sentence), which `parseAppError` reads from whatever a call rejects with. The service's refusals are fixed host text: no sentence
// of a refusal carries anything an issuer or a plugin said (`credential_service_errors.go`), so the sentence is shown as the host wrote it, through the text gate, and the CODE chooses what the page does: a store code means the store's state may have changed
// (the page reads it again), a deadline can be tried again, a cancelled read says nothing, and anything the host did not classify says one generic sentence, never a raw text.

/** The members of `parseAppError`'s answer that are read. */
export type Parsed = {
  readonly type: string;
  readonly code?: string | undefined;
  readonly detail: string;
};

const CANCELLED = 'omniview:cancelled';
const STORE_UNAVAILABLE = 'omniview:credential/store-unavailable';
const TIMEOUT = 'omniview:resource/timeout';

/** The host's sentence, cleaned and bounded: the envelope's, or the generic one where it has none. */
const sentenceOf = (error: Parsed): string =>
  plain(error.detail, BOUNDS.sentence) || GENERIC_FAILURE;

export function failureOf(error: Parsed): Failure {
  if (error.type === CANCELLED) {
    return { kind: 'cancelled' };
  }

  const code = error.code ?? '';
  const reason = entryOf(REASON_CODES, code);
  if (reason !== undefined) {
    // The envelope's sentence is the host's for THIS installation (a build with no keychain words the states that only a reset ends differently); the table is the status's, which carries no sentence, and stands in for an envelope with none.
    return {
      kind: 'store',
      reason,
      text:
        plain(error.detail, BOUNDS.sentence) || (entryOf(REASONS, reason)?.line ?? GENERIC_FAILURE),
    };
  }

  if (code === REMOVAL_LIST_CODE) {
    return {
      kind: 'store',
      reason: undefined,
      text: plain(error.detail, BOUNDS.sentence) || REMOVAL_LIST_TEXT,
    };
  }

  if (error.type === STORE_UNAVAILABLE) {
    return { kind: 'store', reason: undefined, text: sentenceOf(error) };
  }

  if (code === TIMEOUT_CODE || error.type === TIMEOUT) {
    return { kind: 'timeout', text: sentenceOf(error) };
  }

  return { kind: 'other', text: sentenceOf(error) };
}
