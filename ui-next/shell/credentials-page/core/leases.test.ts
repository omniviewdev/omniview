import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import {
  capWords,
  failureNeedsPerson,
  failureWords,
  leaseNeedsAttention,
  leaseWords,
} from './leases';
import type { LeaseFailure, LeaseState } from './types';

// Where the lease of an issued credential stands, in the host's words: one word and glyph for each state, and the state is the host's, never computed here.

const STATES: readonly LeaseState[] = [
  'idle',
  'issuing',
  'active',
  'renewing',
  'expired',
  'needs-attention',
  'issuer-unavailable',
];

describe('leaseWords', () => {
  it('has a role and a word for each state the host has, and a different word for each, so that two states are never told apart by a glyph alone, and a short line only for the states that have something to explain', () => {
    const faces = STATES.map((state) => leaseWords(state));
    expect(faces.map(({ face }) => face.word)).toEqual([
      'Idle',
      'Requesting',
      'Active',
      'Renewing',
      'Expired',
      'Needs attention',
      'Issuer unavailable',
    ]);
    expect(new Set(faces.map(({ face }) => face.word)).size).toBe(STATES.length);
    expect(faces.map(({ face }) => face.role)).toEqual([
      'stopped',
      'progress',
      'healthy',
      'progress',
      'error',
      'attention',
      'attention',
    ]);
    expect(faces.map(({ note }) => note !== '')).toEqual([
      false,
      false,
      false,
      false,
      true,
      true,
      true,
    ]);
    for (const { note } of faces) {
      expect(note.length).toBeLessThanOrEqual(48);
    }
  });

  it('says what a state this version does not know is, in a word of its own', () => {
    expect(leaseWords('unknown').face).toEqual({ role: 'info', word: 'Unknown' });
  });

  it("answers a state that is a name an object inherits with the unknown word, not with the object's own member", () => {
    expect(leaseWords('constructor' as LeaseState).face.word).toBe('Unknown');
    expect(leaseWords('__proto__' as LeaseState).face.word).toBe('Unknown');
  });
});

describe('leaseNeedsAttention', () => {
  it('is the states in which the host stopped asking, cannot ask, or the lease ended', () => {
    expect(STATES.filter(leaseNeedsAttention)).toEqual([
      'expired',
      'needs-attention',
      'issuer-unavailable',
    ]);
  });
});

describe('failureWords', () => {
  const FAILURES: readonly LeaseFailure[] = [
    'unavailable',
    'access-required',
    'not-configured',
    'sign-in',
    'refused',
    'rejected',
    'input-gone',
    'input-sign-in',
  ];

  it('words each way the last attempt failed, in a word and one line, and says nothing of an attempt that did not fail', () => {
    expect(failureWords('none')).toBeUndefined();
    expect(
      FAILURES.map((failure) => failureWords(failure, 'Input \u201clogin\u201d')?.label),
    ).toEqual([
      'Unavailable',
      'Access required',
      'Not configured',
      'Sign-in needed',
      'Refused',
      'Rejected',
      'Input deleted',
      "Input can't be used",
    ]);
    for (const failure of FAILURES) {
      const words = failureWords(failure, 'Input \u201clogin\u201d');
      expect(words?.line.length).toBeGreaterThan(0);
      expect(words?.line.length).toBeLessThanOrEqual(64);
    }
  });

  it('names the input an input failure is about, and says the one thing that helps: a login the service rejected is rejected and is replaced, and the keychain is no part of it', () => {
    expect(failureWords('input-gone', '\u201cvault login\u201d')?.line).toBe(
      '\u201cvault login\u201d was deleted. Make a new issued credential.',
    );
    expect(failureWords('input-sign-in', '\u201cvault login\u201d', true)?.line).toBe(
      '\u201cvault login\u201d was rejected. Replace it.',
    );
    expect(failureWords('input-sign-in', '\u201cvault login\u201d')?.line).toBe(
      "\u201cvault login\u201d can't be used now. Omniview tries again.",
    );
    expect(failureWords('input-sign-in')?.line).toBe(
      "An input can't be used now. Omniview tries again.",
    );
    for (const rejected of [true, false]) {
      expect(failureWords('input-sign-in', 'Input \u201clogin\u201d', rejected)?.line).not.toMatch(
        /keychain/i,
      );
    }

    expect(failureWords('sign-in')?.line).toBe('Sign in to the issuer. Omniview then asks again.');
  });

  it("has words for every failure the host says, read from the host's source, and none of them says Unknown", () => {
    const source = readFileSync(
      path.join(
        path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../..'),
        'backend/pkg/plugin/credential_issued.go',
      ),
      'utf8',
    );
    const hostWords = [...source.matchAll(/IssuedFailure\w+ IssuedFailure = "([a-z-]*)"/g)]
      .map((match) => match[1] ?? '')
      .filter((word) => word !== '');
    expect(hostWords.length).toBeGreaterThanOrEqual(FAILURES.length);
    for (const word of hostWords) {
      const words = failureWords(word as LeaseFailure);
      expect({ word, named: words !== undefined && words.label !== 'Other' }).toEqual({
        word,
        named: true,
      });
      expect(`${words?.label} ${words?.line}`).not.toMatch(/unknown/i);
    }
  });

  it('says a failure of a newer host as one it cannot name, and not as Unknown', () => {
    expect(failureWords('unknown')).toEqual({
      label: 'Other',
      line: "The issuer reported a failure this version can't name.",
    });
  });
});

describe('failureNeedsPerson', () => {
  it('is the failures that need a person or a new credential, and not the ones the host tries again by itself, nor one this version cannot name', () => {
    expect(
      (
        [
          'unavailable',
          'access-required',
          'not-configured',
          'sign-in',
          'refused',
          'rejected',
          'input-gone',
          'input-sign-in',
          'none',
          'unknown',
        ] as const
      ).filter(failureNeedsPerson),
    ).toEqual([
      'access-required',
      'not-configured',
      'sign-in',
      'refused',
      'rejected',
      'input-gone',
      'input-sign-in',
    ]);
  });
});

describe('capWords', () => {
  it("says 0 as the host's default of an hour, and the rest in the largest whole unit", () => {
    expect([0, 2, 90, 300, 3600, 7200, 86_400].map(capWords)).toEqual([
      '1 hour (host default)',
      '2 seconds',
      '90 seconds',
      '5 minutes',
      '1 hour',
      '2 hours',
      '24 hours',
    ]);
  });
});
