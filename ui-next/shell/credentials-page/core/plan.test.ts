import { describe, expect, it } from 'vitest';
import { isNothing, NOTHING, wantsAfter, type Occurrence, type Wants } from './plan';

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
