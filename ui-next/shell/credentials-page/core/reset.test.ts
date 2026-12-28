import { describe, expect, it } from 'vitest';
import { canReset, offersReset } from './reset';
import type { StoreStatus } from './types';

// When the page offers the reset. The reset erases every stored credential and binding of every plugin, so it is offered for exactly the states the host says only a person ends, and for nothing that clears by itself or that can be used.

const status = (
  usable: boolean,
  reason: string,
  recovery: StoreStatus['recovery'],
): StoreStatus => ({ usable, reason, recovery });

describe('offersReset', () => {
  it('offers it for every state that only a person ends, a build with no keychain included, whatever the reason', () => {
    for (const reason of [
      'key-missing',
      'kind-mismatch',
      'damaged',
      'unsupported-version',
      'owed-list-unreadable',
      'no-custody',
      'from-the-future',
    ]) {
      expect({ reason, offered: offersReset(status(false, reason, 'user')) }).toEqual({
        reason,
        offered: true,
      });
    }
  });

  it('offers it for no state that clears by itself, none that the host did not word, none that can be used, and none before the host has said', () => {
    for (const [reason, recovery] of [
      ['custody-locked', 'retry'],
      ['no-custody', 'retry'],
      ['io', 'retry'],
      ['unavailable', 'retry'],
      ['damaged', 'unknown'],
      ['damaged', 'none'],
    ] as const) {
      expect({ reason, recovery, offered: offersReset(status(false, reason, recovery)) }).toEqual({
        reason,
        recovery,
        offered: false,
      });
    }

    expect(offersReset(status(true, '', 'none'))).toBe(false);
    // A usable store is never offered one, whatever else the host's answer says.
    expect(offersReset(status(true, 'damaged', 'user'))).toBe(false);
    expect(offersReset(undefined)).toBe(false);
  });
});

describe('canReset', () => {
  it('is the states that only a reset ends, and any state at all once the reset a person confirmed failed, which may be owed still', () => {
    expect(canReset(status(false, 'damaged', 'user'), undefined)).toBe(true);
    expect(canReset(status(true, '', 'none'), 'failed')).toBe(true);
    expect(canReset(status(false, 'custody-locked', 'retry'), 'failed')).toBe(true);
    expect(canReset(undefined, 'failed')).toBe(true);
  });

  it('is not a store that can be used, or one that clears by itself, when no reset failed, whatever else a reset did', () => {
    expect(canReset(status(true, '', 'none'), undefined)).toBe(false);
    expect(canReset(status(true, '', 'none'), 'done')).toBe(false);
    expect(canReset(status(false, 'custody-locked', 'retry'), undefined)).toBe(false);
    expect(canReset(undefined, undefined)).toBe(false);
  });
});
