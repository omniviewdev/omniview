import { describe, expect, it } from 'vitest';
import { credentialNeedsPerson, needingPerson, needingWords } from './attention';
import { credentialsOf } from './read';
import type { RevocationFacts } from './revocations';
import { bindingsOf } from './read';
import type { CredentialFacts, StoreStatus } from './types';

// What the rail's entry counts: only what a person can end. The lists are read the way the page reads them, so that what is held is what the host sends.

const stored = (id: string, over: Record<string, unknown> = {}): Record<string, unknown> => ({
  id,
  type: 'core.bearer/v1',
  label: id,
  created: '2026-12-01T09:30:00.000Z',
  updated: '2026-12-01T09:30:00.000Z',
  revision: 1,
  status: 'ready',
  kind: 'stored',
  ...over,
});
const issuedWith = (id: string, state: string, failure = ''): Record<string, unknown> =>
  stored(id, {
    kind: 'issued',
    status: state === 'needs-attention' ? 'needs-attention' : 'ready',
    issued: {
      issuerPlugin: 'delta',
      issuer: 'tokens',
      parameters: { candidate: 'renewable', maxLeaseSeconds: 0 },
      lease: { state, failure },
    },
  });
const read = (...wire: Array<Record<string, unknown>>): readonly CredentialFacts[] =>
  credentialsOf(wire);
const needing = (wire: Array<Record<string, unknown>>): string[] =>
  read(...wire)
    .filter((credential) => credentialNeedsPerson(credential))
    .map((credential) => credential.id);

describe('what needs a person', () => {
  it('is a stored credential that is ready: nothing, and one the service rejected: it, until its material is replaced', () => {
    expect(needing([stored('ready')])).toEqual([]);
    expect(needing([stored('rejected', { status: 'needs-attention' })])).toEqual(['rejected']);
  });

  it('is a record the host cannot read or that fails authentication: nothing can be done with it but delete it', () => {
    expect(
      needing([
        stored('gone', { status: 'unreadable', kind: '' }),
        stored('torn', { status: 'damaged', kind: '' }),
      ]),
    ).toEqual(['gone', 'torn']);
  });

  it('is an issued credential whose lease the host stopped asking for, and one that failed in a way that needs a sign-in, an access, a new credential or a replaced input', () => {
    expect(needing([issuedWith('stopped', 'needs-attention')])).toEqual(['stopped']);
    for (const failure of [
      'access-required',
      'not-configured',
      'sign-in',
      'refused',
      'rejected',
      'input-gone',
      'input-sign-in',
    ]) {
      expect(needing([issuedWith(failure, 'issuer-unavailable', failure)]), failure).toEqual([
        failure,
      ]);
    }
  });

  it('is not an issued credential that is being made or renewed, one the host asks again, one whose lease ended or that is idle: those clear by themselves', () => {
    for (const state of ['idle', 'issuing', 'active', 'renewing', 'expired']) {
      expect(needing([issuedWith(state, state)]), state).toEqual([]);
    }

    expect(needing([issuedWith('retrying', 'issuer-unavailable', 'unavailable')])).toEqual([]);
    expect(needing([issuedWith('later', 'expired', 'unavailable')])).toEqual([]);
  });
});

describe('an issued credential that was never leased', () => {
  const never = (id: string, state: string, input: string): Record<string, unknown> =>
    stored(id, {
      kind: 'issued',
      status: 'ready',
      issued: {
        issuerPlugin: 'delta',
        issuer: 'tokens',
        parameters: { candidate: 'fixed', maxLeaseSeconds: 0 },
        inputs: { login: input },
        lease: { state, failure: '' },
      },
    });

  it('needs a person when its input credential is no longer held by the host, as the page words it (the host parks it only when it is first asked for a lease)', () => {
    const credentials = read(
      never('recipe', 'idle', 'cr-deleted'),
      never('away', 'issuer-unavailable', 'cr-deleted'),
    );
    const held = new Set(credentials.map(({ id }) => id));
    expect(
      credentials
        .filter((credential) => credentialNeedsPerson(credential, held))
        .map(({ id }) => id),
    ).toEqual(['recipe', 'away']);
    expect(
      needingPerson({
        credentials,
        revocations: [],
        status: { usable: true, reason: '', recovery: 'none' },
        bindings: [],
        approvals: 0,
      }),
    ).toBe(2);
  });

  it('does not while its input is held, or while the host has said nothing of a lease it is making', () => {
    const credentials = read(
      never('recipe', 'idle', 'cr-login'),
      stored('cr-login'),
      never('busy', 'issuing', 'cr-deleted'),
      never('active', 'active', 'cr-deleted'),
    );
    const held = new Set(credentials.map(({ id }) => id));
    expect(credentials.filter((credential) => credentialNeedsPerson(credential, held))).toEqual([]);
  });
});

describe('needingPerson', () => {
  const lease = (over: Partial<RevocationFacts>): RevocationFacts => ({
    id: 'r',
    issuerPlugin: 'delta',
    issuer: 'tokens',
    credential: 'a',
    label: 'a',
    state: 'revoked',
    cause: 'withdrawn',
    reason: '',
    attempts: 1,
    ended: undefined,
    last: undefined,
    next: undefined,
    settled: undefined,
    notAfter: undefined,
    ...over,
  });
  const usable: StoreStatus = { usable: true, reason: '', recovery: 'none' };
  const nothing = {
    credentials: [],
    revocations: [],
    status: usable,
    bindings: [],
    approvals: 0,
  } as const;

  it('counts a record once however many lists hold it: the host lists an unreadable record for every plugin that shows it', () => {
    const twice = [
      ...read(stored('torn', { status: 'damaged', kind: '' })),
      ...read(stored('torn', { status: 'damaged', kind: '' })),
    ];
    expect(twice).toHaveLength(2);
    expect(needingPerson({ ...nothing, credentials: twice })).toBe(1);
  });

  it('adds the leases the host gave up revoking, which the issuer may still hold live, and no other state of a revocation', () => {
    expect(
      needingPerson({
        ...nothing,
        revocations: [
          lease({ state: 'failed', reason: 'refused' }),
          lease({ id: 's', state: 'failed', reason: 'unreachable' }),
        ],
      }),
    ).toBe(2);
    for (const state of ['serving', 'owed', 'revoked', 'unknown', 'not-needed', 'other'] as const) {
      expect(needingPerson({ ...nothing, revocations: [lease({ state })] }), state).toBe(0);
    }
  });

  it('leaves out a lease that ended by itself before it could be revoked: it is over', () => {
    expect(
      needingPerson({
        ...nothing,
        revocations: [lease({ state: 'failed', reason: 'expired-first' })],
      }),
    ).toBe(0);
  });

  it('adds the store once when only a reset ends its state, and not when it clears by itself or nothing is known', () => {
    expect(
      needingPerson({ ...nothing, status: { usable: false, reason: 'damaged', recovery: 'user' } }),
    ).toBe(1);
    expect(
      needingPerson({
        ...nothing,
        status: { usable: false, reason: 'custody-locked', recovery: 'retry' },
      }),
    ).toBe(0);
    expect(needingPerson({ ...nothing, status: undefined })).toBe(0);
  });

  it('adds the connections waiting for an approval, and adds everything up', () => {
    const credentials = read(
      stored('rejected', { status: 'needs-attention' }),
      issuedWith('stopped', 'needs-attention'),
      stored('fine'),
    );
    expect(
      needingPerson({
        credentials,
        revocations: [lease({ state: 'failed', reason: 'refused' })],
        status: { usable: false, reason: 'damaged', recovery: 'user' },
        bindings: [],
        approvals: 2,
      }),
    ).toBe(6);
  });

  it("adds each credential a plugin's bindings name and the host no longer has, once for each plugin, and each damaged record of bindings: the two kinds of row the page lists for a person", () => {
    const named = (plugin: string, ...wire: Array<Record<string, unknown>>) =>
      bindingsOf(wire).map((binding) => ({ ...binding, plugin }));
    const gone = {
      connection: 'a',
      slot: 'api',
      credential: 'cr-gone',
      exists: false,
      damaged: false,
    };
    const bindings = [
      ...named(
        'atlas',
        gone,
        { ...gone, connection: 'b' },
        { connection: 'c', slot: 'api', credential: 'cr-fine', exists: true, damaged: false },
        { connection: '', slot: '', credential: '', exists: false, damaged: true },
      ),
      ...named('borealis', gone),
    ];
    // Two connections of atlas name one missing credential (one row), borealis names it too (another row), and one record is damaged.
    expect(needingPerson({ ...nothing, bindings })).toBe(3);
    // A credential the host lists is not missing, whatever a binding's own word says of it.
    expect(needingPerson({ ...nothing, credentials: read(stored('cr-gone')), bindings })).toBe(1);
  });
});

describe('needingWords', () => {
  it("says the count in words that read after the entry's name, in the singular for one", () => {
    expect(needingWords(1)).toBe('1 needs your action');
    expect(needingWords(2)).toBe('2 need your action');
    expect(needingWords(12)).toBe('12 need your action');
  });
});
