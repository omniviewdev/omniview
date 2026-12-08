import type { Face, LeaseFacts, LeaseFailure, LeaseState } from './types';
import { entryOf } from './words';

// Where the lease of an issued credential stands, in words. The state word is ALWAYS the host's: the page never computes a state from the clock, so a lease whose expiry has passed keeps the word the host last said until the host says
// another (`credential/lease_changed` is told when a lease reaches its expiry). The page adds only the countdown to the expiry (the kit's shared age clock), which is a fact about a time and not a state.

type LeaseWords = { readonly face: Face; readonly note: string };

const WORDS: Readonly<Record<LeaseState, LeaseWords>> = {
  idle: { face: { role: 'stopped', word: 'Idle' }, note: '' },
  issuing: { face: { role: 'progress', word: 'Requesting' }, note: '' },
  active: { face: { role: 'healthy', word: 'Active' }, note: '' },
  renewing: { face: { role: 'progress', word: 'Renewing' }, note: '' },
  expired: { face: { role: 'error', word: 'Expired' }, note: 'The lease ended and no other exists yet.' },
  'needs-attention': { face: { role: 'attention', word: 'Needs attention' }, note: 'Omniview stopped asking the issuer.' },
  'issuer-unavailable': { face: { role: 'attention', word: 'Issuer unavailable' }, note: 'The issuer can\'t be asked.' },
};

const UNKNOWN: LeaseWords = { face: { role: 'info', word: 'Unknown' }, note: '' };

/** The state of a lease: its glyph's role and word, and one short line where the state has something to explain. A state of a newer host is `Unknown`. */
export function leaseWords(state: LeaseFacts['state']): LeaseWords {
  return entryOf(WORDS, state) ?? UNKNOWN;
}

/** The states in which the host stopped asking, or cannot, or the lease ended: what a person looks at first. */
export const leaseNeedsAttention = (state: LeaseFacts['state']): boolean => state === 'needs-attention' || state === 'issuer-unavailable' || state === 'expired';

type FailureWords = { readonly label: string };

const FAILURES: Readonly<Record<LeaseFailure, FailureWords>> = {
  unavailable: { label: 'Unavailable' },
  'access-required': { label: 'Access required' },
  'not-configured': { label: 'Not configured' },
};

/** How the last attempt to make or renew a lease failed, in the host's fixed words: nothing of what the issuer said. */
export function failureWords(failure: LeaseFacts['failure']): FailureWords | undefined {
  return failure === 'none' ? undefined : entryOf(FAILURES, failure) ?? { label: 'Unknown' };
}

/** The most seconds a lease may be capped to, and what the host uses where the cap is 0 (`credentialhost.MaxLeaseTTL`, the default of an hour). */
const HOUR = 3600;

/** The longest a lease may live, in words: 0 is the host's default of an hour. */
export function capWords(seconds: number): string {
  if (seconds === 0) {
    return '1 hour (host default)';
  }

  const counted = (count: number, unit: string): string => `${String(count)} ${unit}${count === 1 ? '' : 's'}`;
  if (seconds % HOUR === 0) {
    return counted(seconds / HOUR, 'hour');
  }

  return seconds % 60 === 0 ? counted(seconds / 60, 'minute') : counted(seconds, 'second');
}
