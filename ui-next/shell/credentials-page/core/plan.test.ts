import { describe, expect, it } from 'vitest';
import { endedLeases, holdingIssued, isNothing, nextLeaseEnd, NOTHING, wantsAfter, type Occurrence, type Wants } from './plan';
import type { CredentialFacts, LeaseFacts, PluginFacts } from './types';

// What the page reads again, and when: an event adds to what is wanted, and a burst of them is one plan.

const apply = (events: readonly Occurrence[], from: Wants = NOTHING): Wants => events.reduce(wantsAfter, from);
const plain = (wants: Wants) => ({ ...wants, credentials: [...wants.credentials].sort(), bindings: [...wants.bindings].sort() });

describe('wantsAfter', () => {
  it('wants nothing at first', () => {
    expect(isNothing(NOTHING)).toBe(true);
  });

  it('reads the credentials of a plugin whose credential was made, replaced, renamed or marked as needing attention, and nothing else of it', () => {
    for (const change of ['created', 'replaced', 'renamed', 'needs-attention']) {
      expect(plain(apply([{ kind: 'changed', plugin: 'p', credential: 'c', change }]))).toEqual({ ...plain(NOTHING), credentials: ['p'] });
    }
  });

  it('reads the bindings of a plugin as well when a credential was deleted: a binding that names it is dangling now', () => {
    expect(plain(apply([{ kind: 'changed', plugin: 'p', credential: 'c', change: 'deleted' }]))).toEqual({ ...plain(NOTHING), credentials: ['p'], bindings: ['p'] });
  });

  it('reads the credentials of a plugin whose lease moved, and its bindings when one of its bindings changed', () => {
    expect(plain(apply([{ kind: 'lease', plugin: 'p', credential: 'c' }]))).toEqual({ ...plain(NOTHING), credentials: ['p'] });
    expect(plain(apply([{ kind: 'binding', plugin: 'p', connection: 'k', slot: 's', change: 'set' }]))).toEqual({ ...plain(NOTHING), bindings: ['p'] });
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
    expect(apply([{ kind: 'reconnect' }])).toMatchObject({ status: true, all: false, reset: false });
  });

  it('reads everything when the window is shown again, as one plan with whatever was already wanted', () => {
    expect(apply([{ kind: 'shown' }])).toMatchObject({ all: true, status: false, reset: false, inventory: false });
    expect(plain(apply([{ kind: 'lease', plugin: 'p', credential: 'c' }, { kind: 'shown' }, { kind: 'shown' }]))).toMatchObject({ all: true, credentials: ['p'] });
  });

  it('wants nothing for the new state of the store: the event carries it, and the store acts on it', () => {
    expect(isNothing(apply([{ kind: 'status', status: { usable: true, reason: '', recovery: 'none' } }]))).toBe(true);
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

const lease = (over: Partial<LeaseFacts> = {}): LeaseFacts => ({ state: 'active', expires: undefined, failure: 'none', input: '', ...over });
const stored = (id: string): CredentialFacts => ({ id, type: 'core.bearer/v1', label: id, created: undefined, updated: undefined, revision: 1, status: 'ready', kind: 'stored', issued: undefined });
const issued = (id: string, over: Partial<LeaseFacts> = {}): CredentialFacts => ({
  ...stored(id),
  kind: 'issued',
  issued: { issuerPlugin: 'vault', issuer: 'tokens', candidate: 'fixed', maxLeaseSeconds: 0, inputs: [], lease: lease(over) },
});
const plugin = (id: string, credentials: readonly CredentialFacts[] | undefined): PluginFacts => ({ id, name: id, running: true, credentials, bindings: undefined, damaged: [], problem: undefined });

describe('holdingIssued', () => {
  it('names the plugins that hold a credential a plugin issues: where one stands depends on whether its issuer runs, which no event of the credentials says', () => {
    expect(holdingIssued([plugin('a', [stored('s'), issued('i')]), plugin('b', [stored('s')]), plugin('c', []), plugin('d', undefined), plugin('e', [issued('j')])])).toEqual(['a', 'e']);
  });
});

describe('nextLeaseEnd', () => {
  it('is the nearest end, after now, of the leases the page holds, and none when no lease it holds ends later', () => {
    const held = [plugin('a', [issued('x', { expires: NOW + 9 * MINUTE }), issued('y', { expires: NOW + 4 * MINUTE })]), plugin('b', [issued('z', { expires: NOW + 6 * MINUTE })])];
    expect(nextLeaseEnd(held, NOW)).toBe(NOW + 4 * MINUTE);
    expect(nextLeaseEnd(held, NOW + 5 * MINUTE)).toBe(NOW + 6 * MINUTE);
    expect(nextLeaseEnd(held, NOW + 9 * MINUTE)).toBeUndefined();
    expect(nextLeaseEnd([plugin('a', [stored('s'), issued('i')]), plugin('b', undefined)], NOW)).toBeUndefined();
  });

  it('does not count an end that is now, or has passed: a lease the host still says is served after its end is not asked about again until another ends', () => {
    expect(nextLeaseEnd([plugin('a', [issued('x', { expires: NOW })])], NOW)).toBeUndefined();
    expect(nextLeaseEnd([plugin('a', [issued('x', { expires: NOW - MINUTE })])], NOW)).toBeUndefined();
  });
});

describe('endedLeases', () => {
  it('names the plugins that hold a lease that ended by now, once each', () => {
    const held = [plugin('a', [issued('x', { expires: NOW - MINUTE }), issued('y', { expires: NOW })]), plugin('b', [issued('z', { expires: NOW + MINUTE })]), plugin('c', [stored('s'), issued('i')])];
    expect(endedLeases(held, NOW)).toEqual(['a']);
    expect(endedLeases(held, NOW + MINUTE)).toEqual(['a', 'b']);
    expect(endedLeases(held, NOW - 2 * MINUTE)).toEqual([]);
  });
});
