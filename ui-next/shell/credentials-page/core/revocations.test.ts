import { describe, expect, it } from 'vitest';

import { revocationNeedsAttention, revocationReasonLine, revocationWords } from './revocations';
import type { RevocationReason, RevocationState } from './revocations';

const STATES: readonly RevocationState[] = ['serving', 'owed', 'revoked', 'unknown', 'failed', 'not-needed'];

const REASONS: ReadonlyArray<Exclude<RevocationReason, ''>> = [
  'unreachable',
  'plugin-not-running',
  'sign-in',
  'access',
  'not-now',
  'store-locked',
  'issuer-cannot',
  'no-state',
  'attempt-unknown',
  'issuer-removed',
  'login-deleted',
  'refused',
  'expired-first',
  'unreadable',
];

describe('the words of a revocation', () => {
  it.each(STATES)('has a word and a line for the state %s', (state) => {
    const words = revocationWords(state);
    expect(words.face.word).not.toBe('');
    expect(words.note).not.toBe('');
  });

  it.each(REASONS)('has a line for the reason %s', (reason) => {
    expect(revocationReasonLine(reason)).not.toBe('');
    expect(revocationReasonLine(reason)).not.toContain('can\'t name');
  });

  it('says why a lease whose record this version cannot read is not revoked', () => {
    expect(revocationReasonLine('unreadable')).toBe('This version of Omniview can\'t read what it kept to revoke it by, so it can\'t try.');
  });

  it('says nothing where the host said nothing, and that it cannot name a reason or a state of a newer host', () => {
    expect(revocationReasonLine('')).toBe('');
    expect(revocationReasonLine('a-newer-reason')).toContain('can\'t name');
    expect(revocationWords('a-newer-state').face.word).toBe('Unknown');
  });

  it('asks a person to look at what is owed and at what was given up on, and at nothing else', () => {
    expect(STATES.filter(revocationNeedsAttention)).toEqual(['owed', 'failed']);
    expect(revocationNeedsAttention('a-newer-state')).toBe(false);
  });
});
