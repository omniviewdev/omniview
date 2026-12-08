import { describe, expect, it } from 'vitest';
import { capWords, failureWords, leaseNeedsAttention, leaseWords } from './leases';
import type { LeaseState } from './types';

// Where the lease of an issued credential stands, in the host's words: one word and glyph for each state, and the state is the host's, never computed here.

const STATES: readonly LeaseState[] = ['idle', 'issuing', 'active', 'renewing', 'expired', 'needs-attention', 'issuer-unavailable'];

describe('leaseWords', () => {
  it('has a role and a word for each state the host has, and a different word for each, so that two states are never told apart by a glyph alone, and a short line only for the states that have something to explain', () => {
    const faces = STATES.map((state) => leaseWords(state));
    expect(faces.map(({ face }) => face.word)).toEqual(['Idle', 'Requesting', 'Active', 'Renewing', 'Expired', 'Needs attention', 'Issuer unavailable']);
    expect(new Set(faces.map(({ face }) => face.word)).size).toBe(STATES.length);
    expect(faces.map(({ face }) => face.role)).toEqual(['stopped', 'progress', 'healthy', 'progress', 'error', 'attention', 'attention']);
    expect(faces.map(({ note }) => note !== '')).toEqual([false, false, false, false, true, true, true]);
    for (const { note } of faces) {
      expect(note.length).toBeLessThanOrEqual(48);
    }
  });

  it('says what a state this version does not know is, in a word of its own', () => {
    expect(leaseWords('unknown').face).toEqual({ role: 'info', word: 'Unknown' });
  });

  it('answers a state that is a name an object inherits with the unknown word, not with the object\'s own member', () => {
    expect(leaseWords('constructor' as LeaseState).face.word).toBe('Unknown');
    expect(leaseWords('__proto__' as LeaseState).face.word).toBe('Unknown');
  });
});

describe('leaseNeedsAttention', () => {
  it('is the states in which the host stopped asking, cannot ask, or the lease ended', () => {
    expect(STATES.filter(leaseNeedsAttention)).toEqual(['expired', 'needs-attention', 'issuer-unavailable']);
  });
});

describe('failureWords', () => {
  it('words each way the last attempt failed, in a word, and says nothing of an attempt that did not fail', () => {
    expect(failureWords('none')).toBeUndefined();
    expect(failureWords('unavailable')?.label).toBe('Unavailable');
    expect(failureWords('access-required')?.label).toBe('Access required');
    expect(failureWords('not-configured')?.label).toBe('Not configured');
    expect(failureWords('unknown')?.label).toBe('Unknown');
  });
});

describe('capWords', () => {
  it('says 0 as the host\'s default of an hour, and the rest in the largest whole unit', () => {
    expect([0, 2, 90, 300, 3600, 7200, 86_400].map(capWords)).toEqual(['1 hour (host default)', '2 seconds', '90 seconds', '5 minutes', '1 hour', '2 hours', '24 hours']);
  });
});
