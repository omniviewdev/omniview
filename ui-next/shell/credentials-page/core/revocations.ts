import type { Face } from './types';
import { entryOf } from './words';

// Where the lease of an issuer that revokes stands in the host's journal, in words. The state and the reason are the host's fixed words and
// nothing the issuer said: the page never computes them, and a word of a newer host that this page has no words for is said as unknown.

/** Where a lease stands: in use, owed a revocation, revoked, not known, given up on, or ended by itself. */
export type RevocationState = 'serving' | 'owed' | 'revoked' | 'unknown' | 'failed' | 'not-needed';

/** Why a lease stands where it does, or nothing when there is nothing to say. */
export type RevocationReason =
  | ''
  | 'unreachable'
  | 'plugin-not-running'
  | 'sign-in'
  | 'access'
  | 'not-now'
  | 'store-locked'
  | 'issuer-cannot'
  | 'no-state'
  | 'attempt-unknown'
  | 'issuer-removed'
  | 'login-deleted'
  | 'refused'
  | 'expired-first'
  | 'unreadable';

type RevocationWords = { readonly face: Face; readonly note: string };

const STATES: Readonly<Record<RevocationState, RevocationWords>> = {
  serving: { face: { role: 'healthy', word: 'In use' }, note: 'Omniview will ask the issuer to revoke it when it stops using it.' },
  owed: { face: { role: 'progress', word: 'To revoke' }, note: 'Omniview owes the issuer a revocation and asks again until it is done.' },
  revoked: { face: { role: 'healthy', word: 'Revoked' }, note: 'The issuer confirmed that it ended.' },
  unknown: { face: { role: 'info', word: 'Not known' }, note: 'Omniview can\'t say whether the issuer ended it.' },
  failed: { face: { role: 'attention', word: 'Not revoked' }, note: 'Omniview stopped trying to revoke it.' },
  'not-needed': { face: { role: 'stopped', word: 'Ended' }, note: 'It reached its expiry on its own.' },
};

const UNKNOWN_STATE: RevocationWords = { face: { role: 'info', word: 'Unknown' }, note: '' };

/** The glyph's role and word of a state, and one short line that says what it means. A state of a newer host is `Unknown`. */
export function revocationWords(state: string): RevocationWords {
  return entryOf(STATES, state) ?? UNKNOWN_STATE;
}

const REASONS: Readonly<Record<Exclude<RevocationReason, ''>, string>> = {
  unreachable: 'The issuer can\'t be reached. Omniview tries again.',
  'plugin-not-running': 'The issuer\'s plugin isn\'t running. Omniview asks as soon as it starts.',
  'sign-in': 'The issuer needs you to sign in again. Replace the login it uses and Omniview asks at once.',
  access: 'The issuer needs access granted elsewhere. Omniview tries again.',
  'not-now': 'The issuer can\'t do it now. Omniview tries again.',
  'store-locked': 'The credential store is locked. Omniview asks when it opens.',
  'issuer-cannot': 'The issuer can\'t end this kind of lease.',
  'no-state': 'The issuer gave nothing to end it by.',
  'attempt-unknown': 'A request to the issuer may have made a lease that Omniview never learned of.',
  'issuer-removed': 'The issuer\'s plugin was removed.',
  'login-deleted': 'The login that the issuer signs in with was deleted.',
  refused: 'The issuer refused to revoke it.',
  'expired-first': 'It ended on its own before Omniview could revoke it.',
  unreadable: 'This version of Omniview can\'t read what it kept to revoke it by, so it can\'t try.',
};

/** What a reason of a newer host says: that there is one, and that the page cannot name it. */
const OTHER_REASON = 'This version can\'t name the reason.';

/** The line that says why a lease stands where it does, or nothing where the host said nothing. */
export function revocationReasonLine(reason: string): string {
  return reason === '' ? '' : (entryOf(REASONS, reason) ?? OTHER_REASON);
}

/** The states that need a person to look: a revocation that is owed, and one that was given up on. */
export const revocationNeedsAttention = (state: string): boolean => state === 'owed' || state === 'failed';
