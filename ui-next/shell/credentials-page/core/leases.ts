import type { FailureWords, Face, LeaseFacts, LeaseFailure, LeaseState } from './types';
import { entryOf } from './words';

// Where the lease of an issued credential stands, in words. The state word is ALWAYS the host's: the page never computes a state from the clock, so a lease whose expiry has passed keeps the word the host last said until the host says
// another (`credential/lease_changed` is told when a lease reaches its expiry). The page adds only the countdown to the expiry (the kit's shared age clock), which is a fact about a time and not a state.

type LeaseWords = { readonly face: Face; readonly note: string };

const WORDS: Readonly<Record<LeaseState, LeaseWords>> = {
  idle: { face: { role: 'stopped', word: 'Idle' }, note: '' },
  issuing: { face: { role: 'progress', word: 'Requesting' }, note: '' },
  active: { face: { role: 'healthy', word: 'Active' }, note: '' },
  renewing: { face: { role: 'progress', word: 'Renewing' }, note: '' },
  expired: {
    face: { role: 'error', word: 'Expired' },
    note: 'The lease ended and no other exists yet.',
  },
  'needs-attention': {
    face: { role: 'attention', word: 'Needs attention' },
    note: 'Omniview stopped asking the issuer.',
  },
  'issuer-unavailable': {
    face: { role: 'attention', word: 'Issuer unavailable' },
    note: "The issuer can't be asked.",
  },
};

const UNKNOWN: LeaseWords = { face: { role: 'info', word: 'Unknown' }, note: '' };

/** The state of a lease: its glyph's role and word, and one short line where the state has something to explain. A state of a newer host is `Unknown`. */
export function leaseWords(state: LeaseFacts['state']): LeaseWords {
  return entryOf(WORDS, state) ?? UNKNOWN;
}

/** The states in which the host stopped asking, or cannot, or the lease ended: what a person looks at first. */
export const leaseNeedsAttention = (state: LeaseFacts['state']): boolean =>
  state === 'needs-attention' || state === 'issuer-unavailable' || state === 'expired';

type FailureText = {
  readonly label: string;
  readonly line: (about: string, rejected: boolean) => string;
};

/** Each way the host says the last attempt failed, or why it stopped asking: a word, and the line that says what is at fault and the one thing that helps. `about` names the input an input failure is about, and `rejected` whether the service its credential is for rejected it. */
const FAILURES: Readonly<Record<LeaseFailure, FailureText>> = {
  unavailable: {
    label: 'Unavailable',
    line: () => 'The issuer failed or did not answer. Omniview tries again.',
  },
  'access-required': {
    label: 'Access required',
    line: () => 'The issuer needs access granted elsewhere. Omniview tries again.',
  },
  'not-configured': {
    label: 'Not configured',
    line: () => 'The issuer no longer has this candidate. Make a new one.',
  },
  'sign-in': {
    label: 'Sign-in needed',
    line: () => 'Sign in to the issuer. Omniview then asks again.',
  },
  refused: { label: 'Refused', line: () => 'The issuer refused it for good. Make a new one.' },
  rejected: {
    label: 'Rejected',
    line: () => 'The target rejected the lease and its replacement. Ask again.',
  },
  'input-gone': {
    label: 'Input deleted',
    line: (about) => `${about} was deleted. Make a new issued credential.`,
  },
  'input-sign-in': {
    label: "Input can't be used",
    line: (about, rejected) =>
      rejected
        ? `${about} was rejected. Replace it.`
        : `${about} can't be used now. Omniview tries again.`,
  },
};

/** What a failure this version has no words for says: that there is a failure, and that the page cannot name it. */
const OTHER: FailureWords = {
  label: 'Other',
  line: "The issuer reported a failure this version can't name.",
};

/** What an input failure says of an input the page cannot name. */
const SOME_INPUT = 'An input';

/**
 * How the last attempt to make or renew a lease failed, or why the host stopped asking, in the host's fixed words and none of what the issuer said, or nothing when it did not fail. `about` is what an input failure is about, as a noun phrase
 * (`Input "login"`, or the credential's label when the page lists it), and `rejected` whether the service that credential is for rejected it: the host says one word, `input-sign-in`, for that and for a locked store, which the page tells apart (a locked
 * store is a state of the whole page, and a credential that needs attention is a rejected one).
 */
export function failureWords(
  failure: LeaseFacts['failure'],
  about: string = SOME_INPUT,
  rejected = false,
): FailureWords | undefined {
  if (failure === 'none') {
    return undefined;
  }

  const words = entryOf(FAILURES, failure);
  return words === undefined ? OTHER : { label: words.label, line: words.line(about, rejected) };
}

/** The failures that need a person, or a new credential: the issuer wants access or a sign-in, or refused for good, or the target or an input is at fault. The others (`unavailable`) the host tries again by itself; one this version cannot name says nothing of it. */
const NEEDS_PERSON: Readonly<Record<LeaseFailure, boolean>> = {
  unavailable: false,
  'access-required': true,
  'not-configured': true,
  'sign-in': true,
  refused: true,
  rejected: true,
  'input-gone': true,
  'input-sign-in': true,
};

export const failureNeedsPerson = (failure: LeaseFacts['failure']): boolean =>
  entryOf(NEEDS_PERSON, failure) === true;

/** The most seconds a lease may be capped to, and what the host uses where the cap is 0 (`credentialhost.MaxLeaseTTL`, the default of an hour). */
const HOUR = 3600;

/** The longest a lease may live, in words: 0 is the host's default of an hour. */
export function capWords(seconds: number): string {
  if (seconds === 0) {
    return '1 hour (host default)';
  }

  const counted = (count: number, unit: string): string =>
    `${String(count)} ${unit}${count === 1 ? '' : 's'}`;
  if (seconds % HOUR === 0) {
    return counted(seconds / HOUR, 'hour');
  }

  return seconds % 60 === 0 ? counted(seconds / 60, 'minute') : counted(seconds, 'second');
}
