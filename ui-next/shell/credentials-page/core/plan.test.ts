import { describe, expect, it } from 'vitest';
import {
  deletedAfterRead,
  endedLeases,
  holdingIssued,
  isNothing,
  nextLeaseEnd,
  NOTHING,
  undecidedIssuers,
  wantsAfter,
  type Occurrence,
  type Wants,
} from './plan';
import { keyOf } from './text';
import type { CredentialFacts, LeaseFacts, PluginFacts } from './types';

// What the page reads again, and when: an event adds to what is wanted, and a burst of them is one plan.

const apply = (events: readonly Occurrence[], from: Wants = NOTHING): Wants =>
  events.reduce(wantsAfter, from);
const plain = (wants: Wants) => ({
  ...wants,
  credentials: [...wants.credentials].sort(),
  bindings: [...wants.bindings].sort(),
});

describe('wantsAfter', () => {
  it('wants nothing at first', () => {
    expect(isNothing(NOTHING)).toBe(true);
  });

  it("reads everything when a credential was changed, whatever the change: a credential is the host's, and any plugin's list, and the bindings that name it, may be what it changed", () => {
    for (const change of ['created', 'replaced', 'renamed', 'needs-attention', 'deleted']) {
      expect(plain(apply([{ kind: 'changed', credential: 'c', change }]))).toEqual({
        ...plain(NOTHING),
        all: true,
      });
    }
  });

  it("reads the list of the leases that are revoked, and nothing else, when an entry of the host's journal moved: no plugin owns it, and a burst of them is one read", () => {
    expect(plain(apply([{ kind: 'revocation', id: 'op-1' }]))).toEqual({
      ...plain(NOTHING),
      revocations: true,
    });
    expect(isNothing(apply([{ kind: 'revocation', id: 'op-1' }]))).toBe(false);
    expect(
      plain(
        apply([
          { kind: 'revocation', id: 'op-1' },
          { kind: 'revocation', id: 'op-2' },
          { kind: 'revocation', id: 'op-1' },
        ]),
      ),
    ).toEqual({ ...plain(NOTHING), revocations: true });
    // What else is wanted is kept, and a read of everything holds the list among what it reads: it is the step's own, so the want stays for the one read that follows.
    expect(
      plain(
        apply([
          { kind: 'lease', plugin: 'p', credential: 'c' },
          { kind: 'revocation', id: 'op-1' },
        ]),
      ),
    ).toEqual({ ...plain(NOTHING), credentials: ['p'], revocations: true });
  });

  it('reads the credentials of a plugin whose lease moved, and its bindings when one of its bindings changed', () => {
    expect(plain(apply([{ kind: 'lease', plugin: 'p', credential: 'c' }]))).toEqual({
      ...plain(NOTHING),
      credentials: ['p'],
    });
    expect(
      plain(apply([{ kind: 'binding', plugin: 'p', connection: 'k', slot: 's', change: 'set' }])),
    ).toEqual({ ...plain(NOTHING), bindings: ['p'] });
  });

  it('makes a burst of events one plan: each plugin once, however many events there were', () => {
    const burst: Occurrence[] = [];
    for (let at = 0; at < 50; at += 1) {
      burst.push({ kind: 'lease', plugin: at % 2 === 0 ? 'a' : 'b', credential: `c${String(at)}` });
    }

    expect(plain(apply(burst))).toEqual({ ...plain(NOTHING), credentials: ['a', 'b'] });
  });

  it('reads everything after a reset, the inventory when it changed, and the status (which never prompts) when the events connection came back', () => {
    expect(apply([{ kind: 'reset' }]).reset).toBe(true);
    expect(apply([{ kind: 'inventory' }]).inventory).toBe(true);
    expect(apply([{ kind: 'reconnect' }])).toMatchObject({
      status: true,
      all: false,
      reset: false,
    });
  });

  it('reads everything when the window is shown again, as one plan with whatever was already wanted', () => {
    expect(apply([{ kind: 'shown' }])).toMatchObject({
      all: true,
      status: false,
      reset: false,
      inventory: false,
    });
    expect(
      plain(
        apply([
          { kind: 'lease', plugin: 'p', credential: 'c' },
          { kind: 'shown' },
          { kind: 'shown' },
        ]),
      ),
    ).toMatchObject({ all: true, credentials: ['p'] });
  });

  it('wants nothing for the new state of the store: the event carries it, and the store acts on it', () => {
    expect(
      isNothing(
        apply([{ kind: 'status', status: { usable: true, reason: '', recovery: 'none' } }]),
      ),
    ).toBe(true);
  });

  it('adds to what is wanted without changing what it was given', () => {
    const before = apply([{ kind: 'lease', plugin: 'a', credential: 'c' }]);
    const after = wantsAfter(before, { kind: 'lease', plugin: 'b', credential: 'c' });
    expect([...before.credentials]).toEqual(['a']);
    expect([...after.credentials]).toEqual(['a', 'b']);
    expect(isNothing(after)).toBe(false);
  });
});

const NOW = Date.UTC(2026, 11, 7, 10, 0, 0);
const MINUTE = 60_000;

const lease = (over: Partial<LeaseFacts> = {}): LeaseFacts => ({
  state: 'active',
  expires: undefined,
  failure: 'none',
  input: '',
  ...over,
});
const stored = (id: string): CredentialFacts => ({
  id,
  type: 'core.bearer/v1',
  label: id,
  created: undefined,
  updated: undefined,
  revision: 1,
  status: 'ready',
  kind: 'stored',
  issued: undefined,
});
const issued = (id: string, over: Partial<LeaseFacts> = {}): CredentialFacts => ({
  ...stored(id),
  kind: 'issued',
  issued: {
    issuerPlugin: 'vault',
    issuer: 'tokens',
    candidate: 'fixed',
    maxLeaseSeconds: 0,
    inputs: [],
    lease: lease(over),
  },
});
const plugin = (id: string, credentials: readonly CredentialFacts[] | undefined): PluginFacts => ({
  id,
  name: id,
  running: true,
  credentials,
  bindings: undefined,
  damaged: [],
  problem: undefined,
});

/** A recipe that nothing asked a lease of, of the plugin `vault`, that reads these credentials of it. */
const reading = (id: string, ...inputs: readonly string[]): CredentialFacts => ({
  ...stored(id),
  kind: 'issued',
  issued: {
    issuerPlugin: 'vault',
    issuer: 'tokens',
    candidate: 'fixed',
    maxLeaseSeconds: 0,
    inputs: inputs.map((credential, at) => ({ name: `input-${String(at)}`, credential })),
    lease: lease({ state: 'idle' }),
  },
});

describe('holdingIssued', () => {
  it('names the plugins that hold a credential a plugin issues: where one stands depends on whether its issuer runs, which no event of the credentials says', () => {
    expect(
      holdingIssued([
        plugin('a', [stored('s'), issued('i')]),
        plugin('b', [stored('s')]),
        plugin('c', []),
        plugin('d', undefined),
        plugin('e', [issued('j')]),
      ]),
    ).toEqual(['a', 'e']);
  });
});

describe('nextLeaseEnd', () => {
  it('is the nearest end, after now, of the leases the page holds, and none when no lease it holds ends later', () => {
    const held = [
      plugin('a', [
        issued('x', { expires: NOW + 9 * MINUTE }),
        issued('y', { expires: NOW + 4 * MINUTE }),
      ]),
      plugin('b', [issued('z', { expires: NOW + 6 * MINUTE })]),
    ];
    expect(nextLeaseEnd(held, NOW)).toBe(NOW + 4 * MINUTE);
    expect(nextLeaseEnd(held, NOW + 5 * MINUTE)).toBe(NOW + 6 * MINUTE);
    expect(nextLeaseEnd(held, NOW + 9 * MINUTE)).toBeUndefined();
    expect(
      nextLeaseEnd([plugin('a', [stored('s'), issued('i')]), plugin('b', undefined)], NOW),
    ).toBeUndefined();
  });

  it('does not count an end that is now, or has passed: a lease the host still says is served after its end is not asked about again until another ends', () => {
    expect(nextLeaseEnd([plugin('a', [issued('x', { expires: NOW })])], NOW)).toBeUndefined();
    expect(
      nextLeaseEnd([plugin('a', [issued('x', { expires: NOW - MINUTE })])], NOW),
    ).toBeUndefined();
  });
});

describe('endedLeases', () => {
  it('names the plugins that hold a lease that ended by now, once each', () => {
    const held = [
      plugin('a', [issued('x', { expires: NOW - MINUTE }), issued('y', { expires: NOW })]),
      plugin('b', [issued('z', { expires: NOW + MINUTE })]),
      plugin('c', [stored('s'), issued('i')]),
    ];
    expect(endedLeases(held, NOW)).toEqual(['a']);
    expect(endedLeases(held, NOW + MINUTE)).toEqual(['a', 'b']);
    expect(endedLeases(held, NOW - 2 * MINUTE)).toEqual([]);
  });
});

describe('deletedAfterRead', () => {
  const held = [
    plugin('atlas', [reading('r', 'cr-here', 'cr-gone')]),
    plugin('vault', [stored('cr-here')]),
  ];

  it('adds what recipes read and the list just read does not hold, as the plugin and the id, and nothing that the list holds', () => {
    expect(deletedAfterRead(held, 'vault', new Set())).toEqual(
      new Set([keyOf('vault', 'cr-gone')]),
    );
  });

  it('keeps what was deleted already, and is the same set when the list adds nothing', () => {
    const known = new Set([keyOf('vault', 'cr-gone')]);
    expect(deletedAfterRead(held, 'vault', known)).toBe(known);
    const more = deletedAfterRead(
      [plugin('atlas', [reading('r', 'cr-gone', 'cr-other')]), plugin('vault', [])],
      'vault',
      known,
    );
    expect([...more].sort()).toEqual(
      [keyOf('vault', 'cr-gone'), keyOf('vault', 'cr-other')].sort(),
    );
  });

  it("says nothing for a list that was not the one read, for a plugin that was not read, and for a credential of a plugin that is not the recipe's issuer", () => {
    const none = new Set<string>();
    expect(deletedAfterRead(held, 'atlas', none)).toBe(none);
    expect(
      deletedAfterRead(
        [plugin('atlas', [reading('r', 'cr-gone')]), plugin('vault', undefined)],
        'vault',
        none,
      ),
    ).toBe(none);
    expect(
      deletedAfterRead(
        [plugin('atlas', [reading('r', 'cr-gone'), stored('cr-gone')]), plugin('vault', [])],
        'atlas',
        none,
      ),
    ).toBe(none);
  });
});

describe('undecidedIssuers', () => {
  it('names the plugin whose list does not hold what a recipe reads, when the page does not know it was deleted: a list read before the recipe cannot say', () => {
    expect(
      undecidedIssuers(
        [
          plugin('atlas', [reading('r', 'cr-here', 'cr-gone')]),
          plugin('vault', [stored('cr-here')]),
        ],
        new Set(),
      ),
    ).toEqual(new Set(['vault']));
  });

  it('names none once the credential is known to be deleted, nor for a credential the list holds, a plugin that was not read, or a recipe that reads nothing', () => {
    const gone = new Set([keyOf('vault', 'cr-gone')]);
    expect(
      undecidedIssuers([plugin('atlas', [reading('r', 'cr-gone')]), plugin('vault', [])], gone),
    ).toEqual(new Set());
    expect(
      undecidedIssuers(
        [plugin('atlas', [reading('r', 'cr-here')]), plugin('vault', [stored('cr-here')])],
        new Set(),
      ),
    ).toEqual(new Set());
    expect(
      undecidedIssuers(
        [plugin('atlas', [reading('r', 'cr-gone')]), plugin('vault', undefined)],
        new Set(),
      ),
    ).toEqual(new Set());
    expect(
      undecidedIssuers(
        [plugin('atlas', [reading('r'), stored('s')]), plugin('vault', [])],
        new Set(),
      ),
    ).toEqual(new Set());
  });

  it('names none for a plugin whose last read failed: a read that keeps failing would be asked for again and again', () => {
    const refusing: PluginFacts = {
      ...plugin('vault', []),
      problem: { kind: 'other', text: 'refused' },
    };
    expect(
      undecidedIssuers([plugin('atlas', [reading('r', 'cr-gone')]), refusing], new Set()),
    ).toEqual(new Set());
  });
});
