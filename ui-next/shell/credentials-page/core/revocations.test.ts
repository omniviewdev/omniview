import { describe, expect, it } from 'vitest';

import {
  deleteRevocationsSaid,
  leasesOf,
  notRevoked,
  resetLossSaid,
  resetRevocationsSaid,
  REVOCATION_CAUSES,
  REVOCATIONS_SHOWN,
  revocationCauseLine,
  revocationFace,
  revocationLine,
  revocationNeedsAttention,
  revocationNotice,
  revocationReasonLine,
  revocationTally,
  revocationWords,
  stakesOf,
} from './revocations';
import type { RevocationFacts, RevocationReason, RevocationState } from './revocations';
import { localOf } from './text';

const STATES: readonly RevocationState[] = [
  'serving',
  'owed',
  'revoked',
  'unknown',
  'failed',
  'not-needed',
];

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

const MINUTE = 60_000;
const NOW = Date.UTC(2026, 11, 7, 10, 0, 0);
const at = (minutes: number): number => NOW + minutes * MINUTE;

/** A lease as the page keeps it: revoked, with no time known, until a test says otherwise. */
function lease(over: Partial<RevocationFacts> & { readonly id: string }): RevocationFacts {
  return {
    issuerPlugin: 'vault',
    issuer: 'tokens',
    credential: 'cr-1',
    label: 'deploy token',
    state: 'revoked',
    cause: 'withdrawn',
    reason: '',
    attempts: 0,
    ended: undefined,
    last: undefined,
    next: undefined,
    settled: undefined,
    notAfter: undefined,
    ...over,
  };
}

describe('the words of a revocation', () => {
  it.each(STATES)('has a word and a line for the state %s', (state) => {
    const words = revocationWords(state);
    expect(words.face.word).not.toBe('');
    expect(words.note).not.toBe('');
  });

  it("says each state in the words of the host's truth, and never draws a state it does not know as settled: an unknown revocation is information, never the healthy glyph", () => {
    expect(
      STATES.map((state) => [revocationWords(state).face.word, revocationWords(state).face.role]),
    ).toEqual([
      ['In use', 'healthy'],
      ['Revocation pending', 'progress'],
      ['Revoked', 'healthy'],
      ['Revocation unknown', 'info'],
      ['Revocation failed', 'error'],
      ['Ended by itself', 'stopped'],
    ]);
  });

  it.each(REASONS)('has a line for the reason %s', (reason) => {
    expect(revocationReasonLine(reason)).not.toBe('');
    expect(revocationReasonLine(reason)).not.toContain("can't name");
  });

  it('says why a lease whose record this version cannot read is not revoked, and calls such a lease Unreadable whatever state it was given', () => {
    expect(revocationReasonLine('unreadable')).toBe(
      "This version of Omniview can't read what it kept to revoke it by, so it can't try.",
    );
    expect(revocationFace({ state: 'failed', reason: 'unreadable' })).toEqual({
      role: 'error',
      word: 'Unreadable',
    });
    expect(revocationFace({ state: 'unknown', reason: 'unreadable' }).word).toBe('Unreadable');
    expect(revocationFace({ state: 'failed', reason: 'refused' }).word).toBe('Revocation failed');
  });

  it('says nothing where the host said nothing, and that it cannot name a reason or a state of a newer host', () => {
    expect(revocationReasonLine('')).toBe('');
    expect(revocationReasonLine('a-newer-reason')).toContain("can't name");
    expect(revocationWords('a-newer-state').face.word).toBe('Unknown');
    expect(revocationWords('constructor').face.word).toBe('Unknown');
    expect(revocationFace({ state: 'other', reason: '' }).word).toBe('Unknown');
  });

  it('says why the host stopped using a lease for every cause it has a word for, and nothing for a cause of a newer host', () => {
    for (const cause of REVOCATION_CAUSES) {
      expect(revocationCauseLine(cause)).not.toBe('');
    }

    expect(revocationCauseLine('other')).toBe('');
    expect(revocationCauseLine('toString')).toBe('');
  });

  it('asks a person to look at what is owed and at what was given up on, and at nothing else', () => {
    expect(STATES.filter(revocationNeedsAttention)).toEqual(['owed', 'failed']);
    expect(revocationNeedsAttention('a-newer-state')).toBe(false);
  });
});

describe('the leases of one credential', () => {
  it("are the ones made for it, in the host's order, and none for no credential", () => {
    const entries = [
      lease({ id: 'a', credential: 'cr-1' }),
      lease({ id: 'b', credential: 'cr-2' }),
      lease({ id: 'c', credential: 'cr-1' }),
    ];
    expect(leasesOf(entries, 'cr-1').map((entry) => entry.id)).toEqual(['a', 'c']);
    expect(leasesOf(entries, 'cr-3')).toEqual([]);
    expect(leasesOf([lease({ id: 'd', credential: '' })], '')).toEqual([]);
  });

  it('say, for a lease in use, only until when it can be valid', () => {
    const line = revocationLine(
      lease({ id: 'a', state: 'serving', ended: at(-5), notAfter: at(47) }),
    );
    expect(line.face).toEqual({ role: 'healthy', word: 'In use' });
    expect(line.times).toEqual([{ label: 'Valid until', at: at(47), note: '' }]);
    expect([line.tries, line.why]).toEqual(['', '']);
  });

  it('say, for a revocation that is owed, when the host stopped using the lease and why, when the issuer is asked next, until when it can be valid, how often it was asked and why it is not done', () => {
    const line = revocationLine(
      lease({
        id: 'a',
        state: 'owed',
        cause: 'replaced',
        reason: 'unreachable',
        attempts: 3,
        ended: at(-6),
        next: at(2),
        notAfter: at(54),
      }),
    );
    expect(line.face).toEqual({ role: 'progress', word: 'Revocation pending' });
    expect(line.times).toEqual([
      { label: 'Ended', at: at(-6), note: 'A newer one took over.' },
      { label: 'Next try', at: at(2), note: '' },
      { label: 'Valid until', at: at(54), note: '' },
    ]);
    expect(line.tries).toBe('3 tries');
    expect(line.why).toBe("The issuer can't be reached. Omniview tries again.");
    expect(revocationLine(lease({ id: 'b', state: 'owed', attempts: 1 })).tries).toBe('1 try');
    expect(revocationLine(lease({ id: 'c', state: 'owed', attempts: 0 })).tries).toBe('');
  });

  it('say, for a lease that is revoked, when it ended and when the issuer confirmed, and nothing of why or until when', () => {
    const line = revocationLine(
      lease({
        id: 'a',
        state: 'revoked',
        cause: 'recipe-deleted',
        ended: at(-70),
        settled: at(-69),
        notAfter: at(10),
        reason: 'refused',
      }),
    );
    expect(line.face.word).toBe('Revoked');
    expect(line.times).toEqual([
      { label: 'Ended', at: at(-70), note: 'You deleted the credential.' },
      { label: 'Revoked', at: at(-69), note: '' },
    ]);
    expect(line.why).toBe('');
  });

  it('say, for a revocation that is not known or that the host gave up on, until when the lease can be valid and why, which is what a person needs of one that cannot be revoked', () => {
    const unknown = revocationLine(
      lease({
        id: 'a',
        state: 'unknown',
        reason: 'issuer-cannot',
        ended: at(-12),
        notAfter: at(95),
      }),
    );
    expect(unknown.face).toEqual({ role: 'info', word: 'Revocation unknown' });
    expect(unknown.times.map((time) => time.label)).toEqual(['Ended', 'Valid until']);
    expect(unknown.why).toBe("The issuer can't end this kind of lease.");
    const failed = revocationLine(
      lease({ id: 'b', state: 'failed', reason: 'login-deleted', ended: at(-3), notAfter: at(30) }),
    );
    expect(failed.face).toEqual({ role: 'error', word: 'Revocation failed' });
    expect(failed.times.map((time) => time.label)).toEqual(['Ended', 'Valid until']);
    expect(failed.why).toBe('The login that the issuer signs in with was deleted.');
    const unreadable = revocationLine(
      lease({ id: 'c', state: 'failed', reason: 'unreadable', notAfter: at(20) }),
    );
    expect(unreadable.face.word).toBe('Unreadable');
    expect(unreadable.why).toContain("can't read what it kept");
  });

  it('say, for a lease that ended by itself, when it ended, and leave out every time the host did not give', () => {
    const line = revocationLine(
      lease({ id: 'a', state: 'not-needed', cause: 'expired', settled: at(-3), ended: at(-4) }),
    );
    expect(line.face).toEqual({ role: 'stopped', word: 'Ended by itself' });
    expect(line.times).toEqual([{ label: 'Ended', at: at(-3), note: 'It reached its expiry.' }]);
    expect(revocationLine(lease({ id: 'b', state: 'owed' })).times).toEqual([]);
    expect(revocationLine(lease({ id: 'c', state: 'other' })).face.word).toBe('Unknown');
  });

  it('tell the ones that are not drawn in full by their states, in one order, and say a state of a newer host as not known', () => {
    expect(REVOCATIONS_SHOWN).toBeGreaterThan(0);
    const rest = [
      lease({ id: 'a' }),
      lease({ id: 'b' }),
      lease({ id: 'c', state: 'not-needed' }),
      lease({ id: 'd', state: 'failed' }),
      lease({ id: 'e' }),
      lease({ id: 'f', state: 'other' }),
    ];
    expect(revocationTally(rest)).toBe('3 revoked, 1 not revoked, 1 ended by itself, 1 not known');
    expect(revocationTally([])).toBe('');
  });
});

describe('what the page says is not revoked yet', () => {
  it('is a revocation that is owed, and one the host gave up on, but not one that ended by itself before it could be revoked, nor one in use, revoked or not known', () => {
    const states: ReadonlyArray<readonly [Partial<RevocationFacts>, boolean]> = [
      [{ state: 'owed' }, true],
      [{ state: 'failed', reason: 'refused' }, true],
      [{ state: 'failed', reason: 'unreadable' }, true],
      [{ state: 'failed', reason: 'expired-first' }, false],
      [{ state: 'serving' }, false],
      [{ state: 'revoked' }, false],
      [{ state: 'unknown', reason: 'issuer-cannot' }, false],
      [{ state: 'not-needed' }, false],
      [{ state: 'other' }, false],
    ];
    for (const [over, open] of states) {
      expect([JSON.stringify(over), notRevoked(lease({ id: 'a', ...over }))]).toEqual([
        JSON.stringify(over),
        open,
      ]);
    }
  });

  it('is no notice when nothing is, and a notice that counts what waits and what could not be revoked', () => {
    expect(
      revocationNotice([
        lease({ id: 'a' }),
        lease({ id: 'b', state: 'unknown', reason: 'no-state' }),
      ]),
    ).toBeUndefined();
    expect(revocationNotice([])).toBeUndefined();
    const waiting = revocationNotice([lease({ id: 'a', state: 'owed' })]);
    expect(waiting).toMatchObject({
      tone: 'info',
      title: '1 lease is not revoked yet.',
      line: '1 waiting.',
    });
    const both = revocationNotice([
      lease({ id: 'a', state: 'owed' }),
      lease({ id: 'b', state: 'owed' }),
      lease({ id: 'c', state: 'failed', reason: 'refused' }),
      lease({ id: 'd' }),
    ]);
    expect(both).toMatchObject({
      tone: 'warning',
      title: '3 leases are not revoked yet.',
      line: '2 waiting, 1 could not be revoked.',
    });
    expect(both?.entries.map((entry) => entry.id)).toEqual(['a', 'b', 'c']);
    expect(
      revocationNotice([lease({ id: 'a', state: 'failed', reason: 'issuer-removed' })]),
    ).toMatchObject({
      tone: 'warning',
      title: '1 lease is not revoked yet.',
      line: '1 could not be revoked.',
    });
  });
});

describe('a lease that cannot be revoked by design', () => {
  it('is said as what it is, with no word of a failure, for both reasons the host gives (the issuer cannot end it, or gave nothing to end it by), and a real failure keeps its words', () => {
    const said = (...entries: Parameters<typeof stakesOf>[0]) =>
      deleteRevocationsSaid(false, stakesOf(entries, NOW)).map(({ text }) => text);
    expect(
      said(
        lease({ id: 'a', state: 'unknown', reason: 'issuer-cannot' }),
        lease({ id: 'b', state: 'unknown', reason: 'no-state' }),
      ),
    ).toEqual(["2 leases can't be revoked: this kind of lease ends at their expiry."]);
    expect(said(lease({ id: 'a', state: 'failed', reason: 'refused' }))).toEqual([
      '1 lease could not be revoked.',
    ]);
    expect(said(lease({ id: 'a', state: 'unknown', reason: 'unreachable' }))).toEqual([
      '1 lease could not be revoked.',
    ]);
  });
});

describe('what a delete and a reset leave', () => {
  const entries = [
    lease({ id: 'a', state: 'serving', notAfter: at(47) }),
    lease({ id: 'b', state: 'serving', notAfter: at(60) }),
    lease({ id: 'c', state: 'owed', notAfter: at(54) }),
    lease({ id: 'd', state: 'unknown', reason: 'issuer-cannot', notAfter: at(95) }),
    lease({ id: 'e', state: 'failed', reason: 'refused', notAfter: at(30) }),
    lease({ id: 'f', state: 'failed', reason: 'refused', notAfter: at(-5) }),
    lease({ id: 'g', state: 'revoked', notAfter: at(100) }),
    lease({ id: 'h', state: 'not-needed' }),
  ];

  it('counts what waits, what is in use and what could not be revoked and can still be valid, with the last instant of each', () => {
    expect(stakesOf(entries, NOW)).toEqual({
      waiting: 1,
      waitingUntil: at(54),
      inUse: 2,
      inUseUntil: at(60),
      unrevoked: 1,
      unrevokedUntil: at(30),
      unrevocable: 1,
      unrevocableUntil: at(95),
      until: at(95),
    });
    expect(stakesOf([], NOW)).toEqual({
      waiting: 0,
      waitingUntil: undefined,
      inUse: 0,
      inUseUntil: undefined,
      unrevoked: 0,
      unrevokedUntil: undefined,
      unrevocable: 0,
      unrevocableUntil: undefined,
      until: undefined,
    });
    // A lease whose last instant has passed is over, and is nothing to say.
    expect(stakesOf([lease({ id: 'a', state: 'failed', notAfter: at(-1) })], NOW).unrevoked).toBe(
      0,
    );
  });

  it('says of an issued credential that the host asks the issuer to revoke what it holds, and keeps asking for what is owed', () => {
    expect(deleteRevocationsSaid(true, stakesOf(entries.slice(0, 3), NOW))).toEqual([
      {
        tone: 'info',
        text: 'Omniview asks the issuer to revoke the lease it holds, once the credential is deleted.',
      },
      {
        tone: 'info',
        text: '1 lease is still waiting to be revoked. Omniview keeps asking after the credential is gone.',
      },
    ]);
    expect(
      deleteRevocationsSaid(
        true,
        stakesOf([lease({ id: 'a', state: 'owed' }), lease({ id: 'b', state: 'owed' })], NOW),
      ),
    ).toEqual([
      {
        tone: 'info',
        text: '2 leases are still waiting to be revoked. Omniview keeps asking after the credential is gone.',
      },
    ]);
    expect(deleteRevocationsSaid(true, stakesOf([lease({ id: 'a' })], NOW))).toEqual([]);
  });

  it('says of a credential that issuers sign in with that the host first ends the leases in use and the ones that are owed and asks the issuers to revoke them, that what is not revoked by then cannot be once it is gone, and until when it stays valid', () => {
    expect(deleteRevocationsSaid(false, stakesOf(entries, NOW))).toEqual([
      {
        tone: 'info',
        text: `Before it is deleted, Omniview ends 3 leases that are in use or waiting to be revoked and asks the issuers to revoke them, for up to 10 seconds. What is not revoked by then can't be once it is gone. They stay valid until ${localOf(at(60))} at the latest.`,
      },
      {
        tone: 'warning',
        text: `1 lease could not be revoked. It stays valid until ${localOf(at(30))} at the latest.`,
      },
      {
        tone: 'info',
        text: `1 lease can't be revoked: this kind of lease ends at its expiry. It stays valid until ${localOf(at(95))} at the latest.`,
      },
    ]);
    expect(
      deleteRevocationsSaid(
        false,
        stakesOf([lease({ id: 'a', state: 'serving', notAfter: at(5) })], NOW),
      ),
    ).toEqual([
      {
        tone: 'info',
        text: `Before it is deleted, Omniview ends 1 lease that is in use or waiting to be revoked and asks the issuers to revoke it, for up to 10 seconds. What is not revoked by then can't be once it is gone. It stays valid until ${localOf(at(5))} at the latest.`,
      },
    ]);
    // A lease that is owed alone is asked for as well, and is the one whose instant is told.
    expect(
      deleteRevocationsSaid(
        false,
        stakesOf([lease({ id: 'c', state: 'owed', notAfter: at(54) })], NOW),
      ),
    ).toEqual([
      {
        tone: 'info',
        text: `Before it is deleted, Omniview ends 1 lease that is in use or waiting to be revoked and asks the issuers to revoke it, for up to 10 seconds. What is not revoked by then can't be once it is gone. It stays valid until ${localOf(at(54))} at the latest.`,
      },
    ]);
    expect(
      deleteRevocationsSaid(
        false,
        stakesOf([lease({ id: 'a' }), lease({ id: 'b', state: 'not-needed' })], NOW),
      ),
    ).toEqual([]);
  });

  it('says of a reset that the host first ends the leases in use and the ones that are owed and asks the issuers to revoke them, for fifteen seconds, and that what is not revoked by then, or could not be, cannot be once the store is erased', () => {
    expect(resetRevocationsSaid(stakesOf(entries, NOW), true)).toEqual([
      {
        tone: 'info',
        text: `Before the store is erased, Omniview ends 3 leases that are in use or waiting to be revoked and asks the issuers to revoke them, for up to 15 seconds. What is not revoked by then can't be once the store is erased. They stay valid until ${localOf(at(60))} at the latest.`,
      },
      {
        tone: 'warning',
        text: `1 lease could not be revoked. It stays valid until ${localOf(at(30))} at the latest.`,
      },
      {
        tone: 'info',
        text: `1 lease can't be revoked: this kind of lease ends at its expiry. It stays valid until ${localOf(at(95))} at the latest.`,
      },
    ]);
    expect(resetRevocationsSaid(stakesOf([], NOW), true)).toEqual([]);
  });

  it('says of a reset where the store cannot be used, which is where it is offered, that the host may not be able to revoke the leases before the store is erased, and until when the last of them may be valid', () => {
    expect(resetRevocationsSaid(stakesOf(entries, NOW), false)).toEqual([
      {
        tone: 'warning',
        text: `The store can't be read, so Omniview may not be able to revoke 5 leases before it is erased. They may stay valid until ${localOf(at(95))} at the latest.`,
      },
    ]);
    expect(resetRevocationsSaid(stakesOf([lease({ id: 'a', state: 'owed' })], NOW), false)).toEqual(
      [
        {
          tone: 'warning',
          text: "The store can't be read, so Omniview may not be able to revoke 1 lease before it is erased.",
        },
      ],
    );
    expect(
      resetRevocationsSaid(
        stakesOf([lease({ id: 'a' }), lease({ id: 'b', state: 'not-needed' })], NOW),
        false,
      ),
    ).toEqual([]);
  });

  it('says nothing of the instant a lease can be valid until where the host did not say it', () => {
    expect(
      resetRevocationsSaid(stakesOf([lease({ id: 'a', state: 'serving' })], NOW), true),
    ).toEqual([
      {
        tone: 'info',
        text: "Before the store is erased, Omniview ends 1 lease that is in use or waiting to be revoked and asks the issuers to revoke it, for up to 15 seconds. What is not revoked by then can't be once the store is erased.",
      },
    ]);
    expect(
      deleteRevocationsSaid(false, stakesOf([lease({ id: 'a', state: 'unknown' })], NOW)),
    ).toEqual([{ tone: 'warning', text: '1 lease could not be revoked.' }]);
    expect(
      deleteRevocationsSaid(
        false,
        stakesOf([lease({ id: 'a', state: 'unknown', reason: 'issuer-cannot' })], NOW),
      ),
    ).toEqual([
      { tone: 'info', text: "1 lease can't be revoked: this kind of lease ends at its expiry." },
    ]);
  });
});

describe('resetLossSaid', () => {
  it('says how many leases could not be confirmed revoked before the store was erased, that nothing records them, and until when they may stay valid', () => {
    expect(
      resetLossSaid({ count: 2, until: at(60), unrevocable: 0, unrevocableUntil: undefined }),
    ).toBe(
      `2 leases could not be confirmed revoked before the store was erased, and nothing records them any more. They may stay valid until ${localOf(at(60))} at the latest.`,
    );
    expect(
      resetLossSaid({ count: 1, until: at(5), unrevocable: 0, unrevocableUntil: undefined }),
    ).toBe(
      `1 lease could not be confirmed revoked before the store was erased, and nothing records it any more. It may stay valid until ${localOf(at(5))} at the latest.`,
    );
    expect(
      resetLossSaid({ count: 3, until: undefined, unrevocable: 0, unrevocableUntil: undefined }),
    ).toBe(
      '3 leases could not be confirmed revoked before the store was erased, and nothing records them any more.',
    );
  });

  it('says, apart from them, the leases that could never be revoked, which are not counted as lost, and alone where no revocation was lost: a count of none is not read as none that stays valid', () => {
    expect(
      resetLossSaid({ count: 0, until: undefined, unrevocable: 2, unrevocableUntil: at(90) }),
    ).toBe(
      `2 leases that could never be revoked (the issuer cannot revoke them, or Omniview gave up on them) are not counted as lost, and may stay valid until they expire, ${localOf(at(90))} at the latest.`,
    );
    expect(
      resetLossSaid({ count: 0, until: undefined, unrevocable: 1, unrevocableUntil: undefined }),
    ).toBe(
      '1 lease that could never be revoked (the issuer cannot revoke it, or Omniview gave up on it) is not counted as lost, and may stay valid until it expires.',
    );
    expect(resetLossSaid({ count: 1, until: at(5), unrevocable: 1, unrevocableUntil: at(9) })).toBe(
      `1 lease could not be confirmed revoked before the store was erased, and nothing records it any more. It may stay valid until ${localOf(at(5))} at the latest. ` +
        `1 lease that could never be revoked (the issuer cannot revoke it, or Omniview gave up on it) is not counted as lost, and may stay valid until it expires, ${localOf(at(9))} at the latest.`,
    );
  });
});
