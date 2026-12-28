import { localOf } from './text';
import type { Face, ResetLoss } from './types';
import { entryOf } from './words';

// Where the lease of an issuer that revokes stands in the host's journal, in words. The state and the reason are the host's fixed words and nothing the issuer said: the page never computes a state from a clock, and a word of a newer host that this page has no words
// for is said as unknown. The page keeps what the host listed (`ListCredentialRevocations`), reads it again when the host says an entry moved, and says what stands where for one credential (the detail), for the page (what is not revoked yet) and for what a delete or
// a reset is about to leave. It keeps no handle and nothing the issuer gave to find a lease by: the host sends none.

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

/** Why the host stopped using a lease, by the host's word. */
export const REVOCATION_CAUSES = [
  'withdrawn',
  'replaced',
  'rejected',
  'idle',
  'recipe-deleted',
  'consumer-removed',
  'issuer-removed',
  'login-deleted',
  'store-reset',
  'shutdown',
  'restart',
  'discarded',
  'expired',
] as const;

/** One lease of an issuer that revokes, as the page keeps it: ids, the label the person gave the credential (all there is to name one that was deleted by), the host's fixed words (`other` for one of a newer host) and instants in milliseconds. */
export type RevocationFacts = {
  /** The issue that made the lease: it names the entry. */
  readonly id: string;
  readonly issuerPlugin: string;
  readonly issuer: string;
  /** The credential the lease was made for. It may be deleted since: the label is then all that names it. */
  readonly credential: string;
  readonly label: string;
  readonly state: RevocationState | 'other';
  readonly cause: (typeof REVOCATION_CAUSES)[number] | 'other';
  readonly reason: Exclude<RevocationReason, ''> | '' | 'other';
  /** How many times the issuer was asked to revoke it. */
  readonly attempts: number;
  /** When the host stopped using it. */
  readonly ended: number | undefined;
  readonly last: number | undefined;
  /** When the issuer is asked next, while a revocation is owed. */
  readonly next: number | undefined;
  /** When the entry reached its final state. */
  readonly settled: number | undefined;
  /** The latest instant the lease can be valid at the service. */
  readonly notAfter: number | undefined;
};

type RevocationWords = { readonly face: Face; readonly note: string };

const STATES: Readonly<Record<RevocationState, RevocationWords>> = {
  serving: {
    face: { role: 'healthy', word: 'In use' },
    note: 'Omniview asks the issuer to revoke it when it stops using it.',
  },
  owed: {
    face: { role: 'progress', word: 'Revocation pending' },
    note: 'Not confirmed yet. Omniview asks again until it is.',
  },
  revoked: {
    face: { role: 'healthy', word: 'Revoked' },
    note: 'The issuer confirmed that it ended.',
  },
  unknown: {
    face: { role: 'info', word: 'Revocation unknown' },
    note: "Omniview can't say whether the issuer ended it.",
  },
  failed: {
    face: { role: 'error', word: 'Revocation failed' },
    note: 'Omniview stopped trying to revoke it.',
  },
  'not-needed': {
    face: { role: 'stopped', word: 'Ended by itself' },
    note: 'It reached its expiry, so there was nothing to revoke.',
  },
};

const UNKNOWN_STATE: RevocationWords = { face: { role: 'info', word: 'Unknown' }, note: '' };

/** The glyph's role and word of a state, and one short line that says what it means. A state of a newer host is `Unknown`. */
export function revocationWords(state: string): RevocationWords {
  return entryOf(STATES, state) ?? UNKNOWN_STATE;
}

/** What is said of a lease whose record this host cannot read, whatever state it was given: nothing can be tried for it. */
const UNREADABLE: Face = { role: 'error', word: 'Unreadable' };

/** The face of a lease: its state's, except that one the host cannot read what it kept of is `Unreadable`. */
export const revocationFace = (entry: Pick<RevocationFacts, 'state' | 'reason'>): Face =>
  entry.reason === 'unreadable' ? UNREADABLE : revocationWords(entry.state).face;

const REASONS: Readonly<Record<Exclude<RevocationReason, ''>, string>> = {
  unreachable: "The issuer can't be reached. Omniview tries again.",
  'plugin-not-running': "The issuer's plugin isn't running. Omniview asks as soon as it starts.",
  'sign-in':
    'The issuer needs you to sign in again. Replace the login it uses and Omniview asks at once.',
  access: 'The issuer needs access granted elsewhere. Omniview tries again.',
  'not-now': "The issuer can't do it now. Omniview tries again.",
  'store-locked': 'The credential store is locked. Omniview asks when it opens.',
  'issuer-cannot': "The issuer can't end this kind of lease.",
  'no-state': 'The issuer gave nothing to end it by.',
  'attempt-unknown':
    'A request to the issuer may have made a lease that Omniview never learned of.',
  'issuer-removed': "The issuer's plugin was removed.",
  'login-deleted': 'The login that the issuer signs in with was deleted.',
  refused: 'The issuer refused to revoke it.',
  'expired-first': 'It ended on its own before Omniview could revoke it.',
  unreadable: "This version of Omniview can't read what it kept to revoke it by, so it can't try.",
};

/** What a reason of a newer host says: that there is one, and that the page cannot name it. */
const OTHER_REASON = "This version can't name the reason.";

/** The line that says why a lease stands where it does, or nothing where the host said nothing. */
export function revocationReasonLine(reason: string): string {
  return reason === '' ? '' : (entryOf(REASONS, reason) ?? OTHER_REASON);
}

const CAUSES: Readonly<Record<(typeof REVOCATION_CAUSES)[number], string>> = {
  withdrawn: 'You cleared the last connection that used it.',
  replaced: 'A newer one took over.',
  rejected: 'The service rejected it.',
  idle: 'Nothing used it for a while.',
  'recipe-deleted': 'You deleted the credential.',
  'consumer-removed': 'The plugin that used it was removed.',
  'issuer-removed': "The issuer's plugin was removed.",
  'login-deleted': 'The login it was made with was deleted.',
  'store-reset': 'The credential store was reset.',
  shutdown: 'You quit Omniview.',
  restart: 'Omniview was not shut down cleanly.',
  discarded: 'It was made and never used.',
  expired: 'It reached its expiry.',
};

/** Why the host stopped using a lease, in one sentence; nothing for a cause of a newer host, or where the lease is still in use. */
export const revocationCauseLine = (cause: string): string => entryOf(CAUSES, cause) ?? '';

/** The states that need a person to look: a revocation that is owed, and one that was given up on. */
export const revocationNeedsAttention = (state: string): boolean =>
  state === 'owed' || state === 'failed';

/** What the page says of the leases that are revoked besides the words of each state: the detail's section, what it says where the read failed, the notice's command and the sheet that command opens. */
export const REVOKING = Object.freeze({
  section: 'Revocation',
  earlier: 'Earlier',
  unread: "Revocations couldn't be read, so this may be out of date.",
  show: 'Show',
  credential: 'Credential',
  deleted: 'Deleted credential',
  sheet: {
    title: 'Not revoked yet',
    meta: 'Leases that Omniview owes a revocation for, or could not revoke',
    none: 'Nothing is waiting to be revoked now.',
    close: 'Close',
  },
});

// ---------------------------------------------------------------------------------------------------------------------------
// One credential: the leases it made, as the detail draws them.

/** The leases that were made for a credential, in the host's order (newest first). */
export const leasesOf = (
  entries: readonly RevocationFacts[],
  credential: string,
): readonly RevocationFacts[] =>
  credential === '' ? [] : entries.filter((entry) => entry.credential === credential);

/** A time a lease's line gives: what it is, when, and, for the instant the host stopped using the lease, why. */
export type RevocationTime = { readonly label: string; readonly at: number; readonly note: string };

/** What the detail says of one lease: its face, the instants that matter in the state it stands in, how many times the issuer was asked, and why it stands there. */
export type RevocationLine = {
  readonly key: string;
  readonly face: Face;
  readonly times: readonly RevocationTime[];
  readonly tries: string;
  readonly why: string;
};

const timeOf = (label: string, at: number | undefined, note = ''): readonly RevocationTime[] =>
  at === undefined ? [] : [{ label, at, note }];

/**
 * What a lease says: only the instants that are true of the state it stands in. A lease in use says until when it can be valid; one that is owed says when the host stopped using it, when the issuer is asked next and until when it can be valid; one that is revoked says when
 * the issuer confirmed; one that is not known or was given up on says until when it can be valid, which is what a person needs of a lease that cannot be revoked; one that ended by itself says when.
 */
export function revocationLine(entry: RevocationFacts): RevocationLine {
  const ended = timeOf('Ended', entry.ended, revocationCauseLine(entry.cause));
  const valid = timeOf('Valid until', entry.notAfter);
  let times: readonly RevocationTime[];
  switch (entry.state) {
    case 'serving':
      times = valid;
      break;
    case 'owed':
      times = [...ended, ...timeOf('Next try', entry.next), ...valid];
      break;
    case 'revoked':
      times = [...ended, ...timeOf('Revoked', entry.settled)];
      break;
    case 'not-needed':
      times = timeOf('Ended', entry.settled ?? entry.ended, revocationCauseLine(entry.cause));
      break;
    case 'unknown':
    case 'failed':
      times = [...ended, ...valid];
      break;
    case 'other':
      times = ended;
  }

  const tries =
    entry.state === 'owed' && entry.attempts > 0
      ? `${String(entry.attempts)} ${entry.attempts === 1 ? 'try' : 'tries'}`
      : '';
  const why =
    entry.state === 'owed' || entry.state === 'unknown' || entry.state === 'failed'
      ? revocationReasonLine(entry.reason)
      : '';
  return { key: entry.id, face: revocationFace(entry), times, tries, why };
}

/** The leases the detail draws in full: the newest, and the rest are told by their words. */
export const REVOCATIONS_SHOWN = 4;

const TALLY: Readonly<Record<RevocationState, string>> = {
  serving: 'in use',
  owed: 'pending',
  revoked: 'revoked',
  unknown: 'unknown',
  failed: 'not revoked',
  'not-needed': 'ended by itself',
};

/** What the leases that are not drawn in full come to, by state in the order of the table above: `18 revoked, 1 ended by itself`; nothing where there are none. */
export function revocationTally(entries: readonly RevocationFacts[]): string {
  const counts = (Object.keys(TALLY) as RevocationState[])
    .map((state) => ({ state, count: entries.filter((entry) => entry.state === state).length }))
    .filter(({ count }) => count > 0);
  const other = entries.filter((entry) => entryOf(TALLY, entry.state) === undefined).length;
  const parts = [
    ...counts.map(({ state, count }) => `${String(count)} ${TALLY[state]}`),
    ...(other === 0 ? [] : [`${String(other)} not known`]),
  ];
  return parts.join(', ');
}

// ---------------------------------------------------------------------------------------------------------------------------
// The page: what is not revoked yet.

/** The host gave up revoking the lease, and it did not end by itself before it could be revoked: the issuer may still hold it live. */
export const revocationFailedForGood = (entry: RevocationFacts): boolean =>
  entry.state === 'failed' && entry.reason !== 'expired-first';

/** What is not revoked yet: a revocation that is owed, and one the host gave up on (one that ended by itself before it could be revoked is over). */
export const notRevoked = (entry: RevocationFacts): boolean =>
  entry.state === 'owed' || revocationFailedForGood(entry);

export type RevocationNotice = {
  readonly tone: 'info' | 'warning';
  readonly title: string;
  readonly line: string;
  readonly entries: readonly RevocationFacts[];
};

const leases = (count: number): string => `${String(count)} ${count === 1 ? 'lease' : 'leases'}`;

/** The page's notice, or none where every lease is revoked, ended, in use or not known to need anything: how many are not revoked yet, and how they stand. The title is a sentence of its own, since the notice draws the line after it on the same row. A lease the host gave up on makes it a warning. */
export function revocationNotice(
  entries: readonly RevocationFacts[],
): RevocationNotice | undefined {
  const open = entries.filter(notRevoked);
  if (open.length === 0) {
    return undefined;
  }

  const pending = open.filter((entry) => entry.state === 'owed').length;
  const failed = open.length - pending;
  const parts = [
    ...(pending === 0 ? [] : [`${String(pending)} waiting`]),
    ...(failed === 0 ? [] : [`${String(failed)} could not be revoked`]),
  ];
  return {
    tone: failed === 0 ? 'info' : 'warning',
    title: `${leases(open.length)} ${open.length === 1 ? 'is' : 'are'} not revoked yet.`,
    line: `${parts.join(', ')}.`,
    entries: open,
  };
}

// ---------------------------------------------------------------------------------------------------------------------------
// A delete and a reset: what the host asks first, and what it cannot.

/** What a deletion or a reset is about, counted from the leases it concerns, at the instant `now`. */
export type RevocationStakes = {
  /** Revocations that are owed: the host asks the issuers for them first, for a while. */
  readonly waiting: number;
  /** The latest instant one of those can be valid at the service. */
  readonly waitingUntil: number | undefined;
  /** Leases in use: the host ends them and asks the issuers to revoke them first, for a while. */
  readonly inUse: number;
  /** The latest instant a lease in use can be valid at the service. */
  readonly inUseUntil: number | undefined;
  /** Leases the host could not revoke, or cannot say that it did, and that can still be valid. */
  readonly unrevoked: number;
  /** The latest instant one of those can be valid at the service. */
  readonly unrevokedUntil: number | undefined;
  /** Leases that cannot be revoked by design: the issuer cannot end this kind of lease (or gave nothing to end it by), so it ends at its expiry, and that is no failure. Not counted in `unrevoked`. */
  readonly unrevocable: number;
  /** The latest instant one of those can be valid at the service. */
  readonly unrevocableUntil: number | undefined;
  /** The latest instant any of these can be valid at the service. */
  readonly until: number | undefined;
};

const NO_STAKES: RevocationStakes = {
  waiting: 0,
  waitingUntil: undefined,
  inUse: 0,
  inUseUntil: undefined,
  unrevoked: 0,
  unrevokedUntil: undefined,
  unrevocable: 0,
  unrevocableUntil: undefined,
  until: undefined,
};

const latest = (before: number | undefined, at: number | undefined): number | undefined =>
  at !== undefined && (before === undefined || at > before) ? at : before;

/** Counts what stands at the host for these leases. A lease that cannot be valid any more (its last instant has passed) is nothing to say. */
export function stakesOf(entries: readonly RevocationFacts[], now: number): RevocationStakes {
  let stakes = NO_STAKES;
  for (const entry of entries) {
    const live = entry.notAfter === undefined || entry.notAfter > now;
    if (entry.state === 'owed') {
      stakes = {
        ...stakes,
        waiting: stakes.waiting + 1,
        waitingUntil: latest(stakes.waitingUntil, entry.notAfter),
        until: latest(stakes.until, entry.notAfter),
      };
    } else if (entry.state === 'serving') {
      stakes = {
        ...stakes,
        inUse: stakes.inUse + 1,
        inUseUntil: latest(stakes.inUseUntil, entry.notAfter),
        until: latest(stakes.until, entry.notAfter),
      };
    } else if (
      entry.state === 'unknown' &&
      (entry.reason === 'issuer-cannot' || entry.reason === 'no-state') &&
      live
    ) {
      stakes = {
        ...stakes,
        unrevocable: stakes.unrevocable + 1,
        unrevocableUntil: latest(stakes.unrevocableUntil, entry.notAfter),
        until: latest(stakes.until, entry.notAfter),
      };
    } else if ((entry.state === 'unknown' || entry.state === 'failed') && live) {
      stakes = {
        ...stakes,
        unrevoked: stakes.unrevoked + 1,
        unrevokedUntil: latest(stakes.unrevokedUntil, entry.notAfter),
        until: latest(stakes.until, entry.notAfter),
      };
    }
  }

  return stakes;
}

/** One thing the dialog says of the leases: a sentence, and whether it is what the person should weigh (`warning`) or what the host does about it (`info`). */
export type RevocationSaid = { readonly tone: 'info' | 'warning'; readonly text: string };

const until = (count: number, at: number | undefined, may = false): string =>
  at === undefined
    ? ''
    : ` ${count === 1 ? (may ? 'It may stay' : 'It stays') : may ? 'They may stay' : 'They stay'} valid until ${localOf(at)} at the latest.`;

/** What the host first does about the leases it holds that are in use or waiting, in a sentence: it ends them and asks the issuers to revoke them, for a while, and what is not revoked by then stays valid, with nobody left to revoke it. */
const askedSaid = (
  stakes: RevocationStakes,
  when: string,
  seconds: number,
  gone: string,
): RevocationSaid => {
  const asked = stakes.waiting + stakes.inUse;
  return {
    tone: 'info',
    text: `${when}, Omniview ends ${leases(asked)} ${asked === 1 ? 'that is' : 'that are'} in use or waiting to be revoked and asks the issuers to revoke ${asked === 1 ? 'it' : 'them'}, for up to ${String(seconds)} seconds. What is not revoked by then can't be once ${gone}.${until(asked, latest(stakes.inUseUntil, stakes.waitingUntil))}`,
  };
};

/**
 * What a reset that is done says of the leases that it could not revoke: how many were not confirmed revoked before the store was erased, which nothing records any more, and, apart from them, how many could never be revoked (the issuer cannot revoke them, or Omniview gave up on
 * them), which are not counted as lost and may stay valid until they expire. A reset that lost no revocation says the second alone, so that a count of none is not read as none that stays valid.
 */
export const resetLossSaid = (loss: ResetLoss): string => {
  const said: string[] = [];
  if (loss.count > 0) {
    said.push(
      `${leases(loss.count)} could not be confirmed revoked before the store was erased, and nothing records ${loss.count === 1 ? 'it' : 'them'} any more.${until(loss.count, loss.until, true)}`,
    );
  }

  if (loss.unrevocable > 0) {
    const them = loss.unrevocable === 1 ? 'it' : 'them';
    const last =
      loss.unrevocableUntil === undefined
        ? ''
        : `, ${localOf(loss.unrevocableUntil)} at the latest`;
    said.push(
      `${leases(loss.unrevocable)} that could never be revoked (the issuer cannot revoke ${them}, or Omniview gave up on ${them}) ${loss.unrevocable === 1 ? 'is' : 'are'} not counted as lost, and may stay valid until ${loss.unrevocable === 1 ? 'it expires' : 'they expire'}${last}.`,
    );
  }

  return said.join(' ');
};

/**
 * The leases that could not be revoked, said once for every dialog, and, apart from them and without the word of a failure, the ones that cannot be revoked by design (the issuer cannot end this kind of lease): they end at their expiry.
 */
const unrevokedSaid = (stakes: RevocationStakes): readonly RevocationSaid[] => [
  ...(stakes.unrevoked === 0
    ? []
    : [
        {
          tone: 'warning',
          text: `${leases(stakes.unrevoked)} could not be revoked.${until(stakes.unrevoked, stakes.unrevokedUntil)}`,
        } as const,
      ]),
  ...(stakes.unrevocable === 0
    ? []
    : [
        {
          tone: 'info',
          text: `${leases(stakes.unrevocable)} can't be revoked: this kind of lease ends at ${stakes.unrevocable === 1 ? 'its' : 'their'} expiry.${until(stakes.unrevocable, stakes.unrevocableUntil)}`,
        } as const,
      ]),
];

/**
 * What deleting a credential does about the leases that concern it. A credential a plugin issues: the host drops the lease it holds and asks the issuer to revoke it, and keeps asking for the ones that are owed. A credential that was entered, which issuers sign in
 * with: the host first ends the leases that were made with it, the ones in use and the ones that are owed, and asks the issuers to revoke them while it still exists, for ten seconds, and what is not revoked by then is revoked by nobody once it is gone, so it stays valid until it ends.
 */
export function deleteRevocationsSaid(
  issued: boolean,
  stakes: RevocationStakes,
): readonly RevocationSaid[] {
  const said: RevocationSaid[] = [];
  if (issued) {
    if (stakes.inUse > 0) {
      said.push({
        tone: 'info',
        text: 'Omniview asks the issuer to revoke the lease it holds, once the credential is deleted.',
      });
    }

    if (stakes.waiting > 0) {
      said.push({
        tone: 'info',
        text: `${leases(stakes.waiting)} ${stakes.waiting === 1 ? 'is' : 'are'} still waiting to be revoked. Omniview keeps asking after the credential is gone.`,
      });
    }
  } else if (stakes.waiting + stakes.inUse > 0) {
    said.push(askedSaid(stakes, 'Before it is deleted', 10, 'it is gone'));
  }

  return [...said, ...unrevokedSaid(stakes)];
}

/**
 * What resetting the store does about the leases. Where the store can be used the host first ends every lease that is in use and asks the issuers to revoke them and the ones that are owed, for fifteen seconds, and what stays is revoked by nobody, the logins that revoke it and the
 * journal of what is owed being erased with the store. Where it cannot (the only states a reset is offered in) the host cannot be sure to sign in to an issuer, so it may not revoke any: what is not revoked, ended or settled stays valid until it ends.
 */
export function resetRevocationsSaid(
  stakes: RevocationStakes,
  usable: boolean,
): readonly RevocationSaid[] {
  if (!usable) {
    const open = stakes.waiting + stakes.inUse + stakes.unrevoked + stakes.unrevocable;
    return open === 0
      ? []
      : [
          {
            tone: 'warning',
            text: `The store can't be read, so Omniview may not be able to revoke ${leases(open)} before it is erased.${until(open, stakes.until, true)}`,
          },
        ];
  }

  const said: RevocationSaid[] = [];
  if (stakes.waiting + stakes.inUse > 0) {
    said.push(askedSaid(stakes, 'Before the store is erased', 15, 'the store is erased'));
  }

  return [...said, ...unrevokedSaid(stakes)];
}
