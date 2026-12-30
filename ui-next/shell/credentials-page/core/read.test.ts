import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import {
  bindAnswerOf,
  bindingsOf,
  credentialsOf,
  eventOf,
  EVENTS,
  pluginsOf,
  resetLossOf,
  revocationsOf,
  statusOf,
} from './read';

// What the page keeps of what the service answers: the members it names and no others, words as the host promised or `unknown`, text bounded and cleaned.

const SENTINEL = 'SENTINEL-sk_live_4242';

const wire = (over: Record<string, unknown> = {}): Record<string, unknown> => ({
  id: 'cr-1',
  type: 'core.bearer/v1',
  label: 'ci-token',
  created: '2026-12-01T09:30:00.000Z',
  updated: '2026-12-02T10:15:00.000Z',
  revision: 3,
  status: 'ready',
  kind: 'stored',
  ...over,
});

describe('nothing a credential holds can reach the page: the readers copy the members they name', () => {
  it('drops a member the host did not promise, at every level of a credential, a lease, a binding, a plugin and a status', () => {
    const credentials = credentialsOf([
      wire({
        material: SENTINEL,
        secret: SENTINEL,
        token: SENTINEL,
        issued: {
          issuerPlugin: 'p',
          issuer: 'i',
          secret: SENTINEL,
          issuerParameters: { role: SENTINEL },
          inputs: { login: 'cr-9' },
          parameters: { candidate: 'c', maxLeaseSeconds: 0, token: SENTINEL },
          lease: {
            state: 'active',
            failure: '',
            input: '',
            handle: SENTINEL,
            expires: '2026-12-01T10:00:00.000Z',
          },
        },
      }),
    ]);
    const bindings = bindingsOf([
      {
        connection: 'k',
        slot: 's',
        credential: 'cr-1',
        exists: true,
        status: 'ready',
        damaged: false,
        value: SENTINEL,
      },
    ]);
    const plugins = pluginsOf([{ id: 'p', name: 'P', running: true, lastError: SENTINEL }]);
    const status = statusOf({
      usable: false,
      reason: 'damaged',
      recovery: 'user',
      detail: SENTINEL,
    });
    expect(JSON.stringify({ credentials, bindings, plugins, status })).not.toContain(SENTINEL);
    expect(Object.keys(credentials[0] ?? {}).sort()).toEqual([
      'created',
      'id',
      'issued',
      'kind',
      'label',
      'revision',
      'status',
      'type',
      'updated',
    ]);
  });
});

describe('credentialsOf', () => {
  it('reads a credential, its times as instants, and the lease of an issued one', () => {
    const [stored, issued] = credentialsOf([
      wire(),
      wire({
        id: 'cr-2',
        kind: 'issued',
        revision: 0,
        issued: {
          issuerPlugin: 'delta-vault',
          issuer: 'tokens',
          parameters: { candidate: 'renewable', maxLeaseSeconds: 300 },
          inputs: {},
          lease: {
            state: 'renewing',
            expires: '2026-12-01T10:00:00.000Z',
            failure: 'unavailable',
            input: '',
          },
        },
      }),
    ]);
    expect(stored).toMatchObject({
      id: 'cr-1',
      type: 'core.bearer/v1',
      label: 'ci-token',
      revision: 3,
      status: 'ready',
      kind: 'stored',
      created: Date.UTC(2026, 11, 1, 9, 30),
      issued: undefined,
    });
    expect(issued?.issued).toEqual({
      issuerPlugin: 'delta-vault',
      issuer: 'tokens',
      candidate: 'renewable',
      maxLeaseSeconds: 300,
      inputs: [],
      lease: {
        state: 'renewing',
        expires: Date.UTC(2026, 11, 1, 10, 0),
        failure: 'unavailable',
        input: '',
      },
    });
  });

  it('reads the empty kind of a record nothing is known of as none, and a word of a newer host as unknown', () => {
    const [record, newer] = credentialsOf([
      wire({ id: 'a', kind: '', status: 'damaged' }),
      wire({
        id: 'b',
        kind: 'borrowed',
        status: 'frozen',
        issued: { lease: { state: 'dreaming', failure: 'mood' } },
        created: '0001-01-01T00:00:00.000Z',
      }),
    ]);
    expect(record).toMatchObject({ kind: 'none', status: 'damaged' });
    expect(newer).toMatchObject({ kind: 'unknown', status: 'unknown', created: undefined });
    expect(newer?.issued?.lease).toEqual({
      state: 'unknown',
      expires: undefined,
      failure: 'unknown',
      input: '',
    });
  });

  it('reads a list Go sent as null as empty, drops a record with no id, and lists a credential once', () => {
    expect(credentialsOf(null)).toEqual([]);
    expect(credentialsOf(undefined)).toEqual([]);
    expect(credentialsOf('nope')).toEqual([]);
    expect(
      credentialsOf([{ label: 'no id' }, wire(), wire({ label: 'again' })]).map(({ id, label }) => [
        id,
        label,
      ]),
    ).toEqual([['cr-1', 'ci-token']]);
  });

  it('bounds and cleans each text it keeps', () => {
    const [credential] = credentialsOf([
      wire({ label: `\u001b[1mbold\u001b[0m${'x'.repeat(5000)}`, type: 'core.\u202Ebearer/v1' }),
    ]);
    expect(credential?.label).toHaveLength(200);
    expect(credential?.label.startsWith('boldxxx')).toBe(true);
    expect(credential?.type).toBe('core.bearer/v1');
  });
});

describe('the credentials an issued credential reads, and how its lease failed', () => {
  const leased = (lease: Record<string, unknown>, inputs?: unknown): Record<string, unknown> =>
    wire({
      id: 'cr-2',
      kind: 'issued',
      issued: {
        issuerPlugin: 'delta-vault',
        issuer: 'tokens',
        parameters: { candidate: 'c', maxLeaseSeconds: 0 },
        ...(inputs === undefined ? {} : { inputs }),
        lease,
      },
    });

  it('reads the credentials an issued credential reads by the name of the input each fills, in the order of the names', () => {
    const [credential] = credentialsOf([
      leased({ state: 'active', failure: '' }, { zone: 'cr-3', login: 'cr-1' }),
    ]);
    expect(credential?.issued?.inputs).toEqual([
      { name: 'login', credential: 'cr-1' },
      { name: 'zone', credential: 'cr-3' },
    ]);
  });

  it('reads no input for an issued credential whose issuer declares none, for a list Go sent as null and for an input that is no id', () => {
    expect(credentialsOf([leased({ state: 'idle', failure: '' })])[0]?.issued?.inputs).toEqual([]);
    expect(
      credentialsOf([leased({ state: 'idle', failure: '' }, null)])[0]?.issued?.inputs,
    ).toEqual([]);
    expect(
      credentialsOf([
        leased(
          { state: 'idle', failure: '' },
          { a: 7, b: '', c: null, d: ['x'], e: { id: 'cr-1' } },
        ),
      ])[0]?.issued?.inputs,
    ).toEqual([]);
  });

  it('bounds the inputs it keeps, and cleans their names and ids as any text a plugin wrote', () => {
    const many = Object.fromEntries(
      Array.from({ length: 40 }, (_, index) => [
        `input-${String(index).padStart(2, '0')}`,
        `cr-${String(index)}`,
      ]),
    );
    expect(
      credentialsOf([leased({ state: 'idle', failure: '' }, many)])[0]?.issued?.inputs,
    ).toHaveLength(16);
    const [credential] = credentialsOf([
      leased(
        { state: 'idle', failure: '' },
        { '\u202Elog\u001b[31min': `cr-\u202E1${'x'.repeat(300)}` },
      ),
    ]);
    expect(credential?.issued?.inputs[0]?.name).toBe('login');
    expect(credential?.issued?.inputs[0]?.credential.length).toBeLessThanOrEqual(64);
    expect(credential?.issued?.inputs[0]?.credential).not.toMatch(/[\u202A-\u202E\u001b]/);
  });

  it('reads each word the host says a lease failed or stopped by, and the name of the input it is about', () => {
    const words = [
      'unavailable',
      'access-required',
      'not-configured',
      'sign-in',
      'refused',
      'rejected',
      'input-gone',
      'input-sign-in',
    ];
    const read = credentialsOf(
      words.map((word, index) => ({
        ...leased({
          state: 'needs-attention',
          failure: word,
          input: word.startsWith('input') ? 'login' : '',
        }),
        id: `cr-${String(index)}`,
      })),
    );
    expect(read.map((credential) => credential.issued?.lease.failure)).toEqual(words);
    expect(read.map((credential) => credential.issued?.lease.input)).toEqual([
      '',
      '',
      '',
      '',
      '',
      '',
      'login',
      'login',
    ]);
  });
});

describe('bindingsOf', () => {
  it('reads a binding, a dangling one and a damaged record of the list of every connection (no connection, no slot, no credential)', () => {
    expect(
      bindingsOf([
        {
          connection: 'production',
          slot: 'api',
          credential: 'cr-1',
          exists: true,
          status: 'ready',
          damaged: false,
        },
        {
          connection: 'legacy',
          slot: 'api',
          credential: 'cr-9',
          exists: false,
          status: '',
          damaged: false,
        },
        { connection: '', slot: '', credential: '', exists: false, status: '', damaged: true },
      ]),
    ).toEqual([
      { connection: 'production', slot: 'api', credential: 'cr-1', exists: true, damaged: false },
      { connection: 'legacy', slot: 'api', credential: 'cr-9', exists: false, damaged: false },
      { connection: '', slot: '', credential: '', exists: false, damaged: true },
    ]);
    expect(bindingsOf(null)).toEqual([]);
  });

  it("keeps a connection's key as it came, so that it matches the window's own, and keeps none that is not text or is absurdly long", () => {
    const odd = 'conn \u0001 key';
    expect(
      bindingsOf([{ connection: odd }, { connection: 7 }, { connection: 'k'.repeat(600) }]).map(
        (binding) => binding.connection,
      ),
    ).toEqual([odd, '', '']);
  });
});

describe('pluginsOf and statusOf', () => {
  it("names a plugin by its manifest's name, or by its id where the manifest names none, once each", () => {
    expect(
      pluginsOf([
        { id: 'a', name: 'Alpha', running: true },
        { id: 'b', name: '', running: false },
        { id: 'a', name: 'Again', running: true },
        { name: 'no id' },
      ]),
    ).toEqual([
      { id: 'a', name: 'Alpha', running: true },
      { id: 'b', name: 'b', running: false },
    ]);
    expect(pluginsOf(null)).toEqual([]);
  });

  it("keeps what the manifest says of a plugin's mark: the glyph it names and the address the host serves its image at, and nothing for either it does not say", () => {
    expect(
      pluginsOf([
        { id: 'a', name: 'A', running: true, icon: 'LuVault', iconUrl: '/_/plugins/a/icon?v=1' },
        { id: 'b', name: 'B', running: true, icon: '', iconUrl: '' },
        { id: 'c', name: 'C', running: true, iconUrl: 7 },
      ]),
    ).toEqual([
      { id: 'a', name: 'A', running: true, icon: 'LuVault', iconUrl: '/_/plugins/a/icon?v=1' },
      { id: 'b', name: 'B', running: true },
      { id: 'c', name: 'C', running: true },
    ]);
  });

  it('reads whether the store is usable, why not and what ends it; a recovery of a newer host is unknown', () => {
    expect(statusOf({ usable: true, reason: '', recovery: 'none' })).toEqual({
      usable: true,
      reason: '',
      recovery: 'none',
    });
    expect(statusOf({ usable: false, reason: 'custody-locked', recovery: 'retry' })).toEqual({
      usable: false,
      reason: 'custody-locked',
      recovery: 'retry',
    });
    expect(statusOf({ usable: false, reason: 'x', recovery: 'wait' }).recovery).toBe('unknown');
    expect(statusOf(null)).toEqual({ usable: false, reason: '', recovery: 'unknown' });
    expect(
      statusOf({
        usable: false,
        reason: 'key-missing',
        recovery: 'user',
        advice: 'Start the earlier keyring.',
      }),
    ).toEqual({
      usable: false,
      reason: 'key-missing',
      recovery: 'user',
      advice: 'Start the earlier keyring.',
    });
  });
});

describe('resetLossOf: what a reset says that it could not revoke', () => {
  it('reads how many leases and until when the last can be valid, and, apart from them, the leases that could never be revoked, and nothing where the answer says none or says nothing', () => {
    expect(
      resetLossOf({
        usable: true,
        reason: '',
        recovery: 'none',
        unrevoked: 2,
        unrevokedUntil: '2031-04-05T06:07:08Z',
      }),
    ).toEqual({
      count: 2,
      until: Date.UTC(2031, 3, 5, 6, 7, 8),
      unrevocable: 0,
      unrevocableUntil: undefined,
    });
    expect(resetLossOf({ usable: true, reason: '', recovery: 'none', unrevoked: 1 })).toEqual({
      count: 1,
      until: undefined,
      unrevocable: 0,
      unrevocableUntil: undefined,
    });
    expect(
      resetLossOf({
        usable: true,
        reason: '',
        recovery: 'none',
        unrevoked: 1,
        unrevokedUntil: null,
      }),
    ).toEqual({ count: 1, until: undefined, unrevocable: 0, unrevocableUntil: undefined });
    expect(
      resetLossOf({
        usable: true,
        reason: '',
        recovery: 'none',
        unrevocable: 3,
        unrevocableUntil: '2031-04-05T07:07:08Z',
      }),
    ).toEqual({
      count: 0,
      until: undefined,
      unrevocable: 3,
      unrevocableUntil: Date.UTC(2031, 3, 5, 7, 7, 8),
    });
    expect(resetLossOf({ usable: true, reason: '', recovery: 'none' })).toBeUndefined();
    expect(resetLossOf({ unrevoked: 0, unrevokedUntil: '2031-04-05T06:07:08Z' })).toBeUndefined();
    expect(resetLossOf({ unrevoked: -3 })).toBeUndefined();
    expect(resetLossOf({ unrevoked: '2' })).toBeUndefined();
    expect(
      resetLossOf({ unrevocable: 0, unrevocableUntil: '2031-04-05T07:07:08Z' }),
    ).toBeUndefined();
    expect(resetLossOf(null)).toBeUndefined();
  });
});

describe('eventOf: the six events of the host', () => {
  it('reads a change of a credential, where a lease stands, a change of a binding, the new state of the store, an entry of the leases that are revoked and a reset', () => {
    expect(
      eventOf(EVENTS.changed, { pluginID: 'p', credentialID: 'c', change: 'deleted' }),
    ).toEqual({ kind: 'changed', credential: 'c', change: 'deleted' });
    expect(eventOf(EVENTS.lease, { pluginID: 'p', credentialID: 'c' })).toEqual({
      kind: 'lease',
      plugin: 'p',
      credential: 'c',
    });
    expect(
      eventOf(EVENTS.binding, { pluginID: 'p', connectionID: 'k', slot: 's', change: 'set' }),
    ).toEqual({ kind: 'binding', plugin: 'p', connection: 'k', slot: 's', change: 'set' });
    expect(eventOf(EVENTS.status, { usable: false, reason: 'damaged', recovery: 'user' })).toEqual({
      kind: 'status',
      status: { usable: false, reason: 'damaged', recovery: 'user' },
    });
    expect(
      eventOf(EVENTS.status, {
        usable: false,
        reason: 'no-custody',
        recovery: 'retry',
        advice: 'Start a keyring.',
      }),
    ).toEqual({
      kind: 'status',
      status: {
        usable: false,
        reason: 'no-custody',
        recovery: 'retry',
        advice: 'Start a keyring.',
      },
    });
    expect(eventOf(EVENTS.revocation, { id: 'op-1' })).toEqual({ kind: 'revocation', id: 'op-1' });
    expect(eventOf(EVENTS.reset, undefined)).toEqual({ kind: 'reset' });
  });

  it('ignores a message that names no credential (or, for the events of a plugin, no plugin) and a name it does not know, and reads nothing but ids and words from a payload', () => {
    expect(eventOf(EVENTS.changed, {})).toBeUndefined();
    expect(eventOf(EVENTS.changed, { pluginID: 'p' })).toBeUndefined();
    expect(
      eventOf(EVENTS.binding, { connectionID: 'k', slot: 's', change: 'set' }),
    ).toBeUndefined();
    expect(eventOf(EVENTS.lease, null)).toBeUndefined();
    expect(eventOf(EVENTS.revocation, {})).toBeUndefined();
    expect(eventOf(EVENTS.revocation, { id: 7 })).toBeUndefined();
    expect(eventOf('credential/other', { pluginID: 'p' })).toBeUndefined();
    expect(
      JSON.stringify(
        eventOf(EVENTS.changed, {
          pluginID: 'p',
          credentialID: 'c',
          change: 'created',
          label: SENTINEL,
          handle: SENTINEL,
        }),
      ),
    ).not.toContain(SENTINEL);
    expect(
      JSON.stringify(
        eventOf(EVENTS.revocation, {
          id: 'op-1',
          label: SENTINEL,
          handle: SENTINEL,
          state: SENTINEL,
        }),
      ),
    ).not.toContain(SENTINEL);
  });

  it("names the host's events as the Go source spells them", () => {
    const events = readFileSync(
      path.join(
        path.dirname(fileURLToPath(import.meta.url)),
        '../../../../backend/pkg/plugin/credential_service_events.go',
      ),
      'utf8',
    );
    for (const name of Object.values(EVENTS)) {
      expect(events).toContain(`"${name}"`);
    }
  });
});

describe('bindAnswerOf: what the host answered of a change of a binding', () => {
  it('reads the word for what became of the connection, whether it stopped first, and the error of a restart that failed as the host sent it', () => {
    const restart = {
      type: 'omniview:credential/store-unavailable',
      title: 'Credential unavailable',
      status: 424,
      code: 'CREDENTIAL_TARGET_MISMATCH',
      detail: 'x',
    };
    expect(bindAnswerOf({ result: 'restarted', stoppedMeanwhile: false, restart })).toEqual({
      result: 'restarted',
      stopped: false,
      restart,
    });
    expect(bindAnswerOf({ result: 'next-start', stoppedMeanwhile: true })).toEqual({
      result: 'next-start',
      stopped: true,
      restart: undefined,
    });
    expect(bindAnswerOf({ result: 'unchanged', stoppedMeanwhile: false, restart: null })).toEqual({
      result: 'unchanged',
      stopped: false,
      restart: undefined,
    });
  });

  it('says unknown for a word of a newer host and for an answer that is none, and drops any member it does not name', () => {
    expect(bindAnswerOf({ result: 'deferred', stoppedMeanwhile: false }).result).toBe('unknown');
    expect(bindAnswerOf(null)).toEqual({ result: 'unknown', stopped: false, restart: undefined });
    expect(bindAnswerOf('restarted')).toEqual({
      result: 'unknown',
      stopped: false,
      restart: undefined,
    });
    expect(
      JSON.stringify(
        bindAnswerOf({
          result: 'next-start',
          stoppedMeanwhile: false,
          credential: SENTINEL,
          material: SENTINEL,
        }),
      ),
    ).not.toContain(SENTINEL);
    expect(Object.keys(bindAnswerOf({ result: 'next-start', secret: SENTINEL })).sort()).toEqual([
      'restart',
      'result',
      'stopped',
    ]);
  });
});

const lease = (over: Record<string, unknown> = {}): Record<string, unknown> => ({
  id: 'op-1',
  issuerPlugin: 'delta-vault',
  issuer: 'tokens',
  consumer: 'atlas',
  credentialID: 'cr-1',
  label: 'deploy token',
  type: 'core.bearer/v1',
  state: 'owed',
  cause: 'replaced',
  reason: 'unreachable',
  attempts: 3,
  created: '2026-12-07T09:00:00Z',
  ended: '2026-12-07T09:30:00Z',
  last: '2026-12-07T09:41:00Z',
  next: '2026-12-07T09:45:00Z',
  settled: '0001-01-01T00:00:00Z',
  notAfter: '2026-12-07T10:30:00Z',
  ...over,
});

describe('revocationsOf: the leases of the issuers that revoke', () => {
  it("reads each lease by the members it names: ids, the label the person gave, the host's words, a count and instants, the zero time as none", () => {
    expect(revocationsOf([lease()])).toEqual([
      {
        id: 'op-1',
        issuerPlugin: 'delta-vault',
        issuer: 'tokens',
        credential: 'cr-1',
        label: 'deploy token',
        state: 'owed',
        cause: 'replaced',
        reason: 'unreachable',
        attempts: 3,
        ended: Date.parse('2026-12-07T09:30:00Z'),
        last: Date.parse('2026-12-07T09:41:00Z'),
        next: Date.parse('2026-12-07T09:45:00Z'),
        settled: undefined,
        notAfter: Date.parse('2026-12-07T10:30:00Z'),
      },
    ]);
  });

  it('keeps the order the host sent, once each by the id of the issue that made the lease, and nothing for a record that has none', () => {
    const read = revocationsOf([
      lease({ id: 'b' }),
      lease({ id: 'a' }),
      lease({ id: 'b', label: 'again' }),
      lease({ id: '' }),
      lease({ id: 7 }),
      { state: 'owed' },
      null,
      'text',
    ]);
    expect(read.map((entry) => [entry.id, entry.label])).toEqual([
      ['b', 'deploy token'],
      ['a', 'deploy token'],
    ]);
    expect(revocationsOf(null)).toEqual([]);
    expect(revocationsOf({ id: 'a' })).toEqual([]);
    expect(revocationsOf([])).toEqual([]);
  });

  it('says other for a state, a cause and a reason of a newer host, none for no reason, and nothing for a count or a time that is not one', () => {
    const [odd] = revocationsOf([
      lease({
        state: 'paused',
        cause: 'moved',
        reason: 'sulking',
        attempts: -1,
        ended: 'yesterday',
        notAfter: 7,
      }),
    ]);
    expect(odd).toMatchObject({
      state: 'other',
      cause: 'other',
      reason: 'other',
      attempts: 0,
      ended: undefined,
      notAfter: undefined,
    });
    expect(revocationsOf([lease({ reason: '' })])[0]?.reason).toBe('');
    expect(revocationsOf([lease({ reason: undefined })])[0]?.reason).toBe('');
    expect(revocationsOf([lease({ state: 'constructor', reason: '__proto__' })])[0]).toMatchObject({
      state: 'other',
      reason: 'other',
    });
  });

  it("cleans and bounds the label, which is the host's record of what a person typed, and keeps no id that is absurdly long", () => {
    const [read] = revocationsOf([lease({ label: `deploy\u0001 token ${'x'.repeat(400)}` })]);
    expect(read?.label.length).toBeLessThanOrEqual(200);
    expect(read?.label).not.toContain('\u0001');
    expect(revocationsOf([lease({ id: 'o'.repeat(600) })])).toEqual([]);
    expect(revocationsOf([lease({ credentialID: 'c'.repeat(600) })])[0]?.credential).toBe('');
  });

  it('keeps at most as many as the page can say, and drops every member it does not name', () => {
    expect(
      revocationsOf(
        Array.from({ length: 600 }, (_, index) => lease({ id: `op-${String(index)}` })),
      ),
    ).toHaveLength(512);
    const read = revocationsOf([
      lease({
        handle: SENTINEL,
        state_bytes: SENTINEL,
        privateState: SENTINEL,
        secret: SENTINEL,
        login: SENTINEL,
      }),
    ]);
    expect(JSON.stringify(read)).not.toContain(SENTINEL);
    expect(JSON.stringify(read)).not.toContain('atlas');
    expect(Object.keys(read[0] ?? {}).sort()).toEqual([
      'attempts',
      'cause',
      'credential',
      'ended',
      'id',
      'issuer',
      'issuerPlugin',
      'label',
      'last',
      'next',
      'notAfter',
      'reason',
      'settled',
      'state',
    ]);
  });
});
