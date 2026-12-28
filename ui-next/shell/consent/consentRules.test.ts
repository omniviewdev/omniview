import { describe, expect, it } from 'vitest';
import { consentDue, consentRecordOf, RECHECK_MS, type ConsentRecord } from './consentRules';

const NOW = Date.UTC(2026, 11, 20, 12, 0, 0);

const fresh: ConsentRecord = {
  level: 'local',
  locked: false,
  promptAllowed: true,
  answeredVersion: 0,
  currentVersion: 1,
  changed: '',
  promptedAt: 0,
  promptCount: 0,
};
const record = (over: Partial<ConsentRecord>): ConsentRecord => ({ ...fresh, ...over });

describe('when the consent sheet is due', () => {
  it('is due on the first run at local', () => {
    expect(consentDue(fresh, NOW)).toBe('first');
  });

  it('is never due at off, under a lock or when the policy turns it off', () => {
    expect(consentDue(record({ level: 'off' }), NOW)).toBeUndefined();
    expect(consentDue(record({ locked: true, level: 'crash' }), NOW)).toBeUndefined();
    expect(consentDue(record({ promptAllowed: false }), NOW)).toBeUndefined();
    expect(
      consentDue(record({ level: 'off', answeredVersion: 1, currentVersion: 2 }), NOW),
    ).toBeUndefined();
    expect(
      consentDue(
        record({ promptAllowed: false, answeredVersion: 1, currentVersion: 2, level: 'all' }),
        NOW,
      ),
    ).toBeUndefined();
  });

  it('after Not now comes back once after 14 days, then never', () => {
    const dismissed = NOW - 1000;
    expect(consentDue(record({ promptCount: 1, promptedAt: dismissed }), NOW)).toBeUndefined();
    expect(
      consentDue(record({ promptCount: 1, promptedAt: NOW - RECHECK_MS + 1 }), NOW),
    ).toBeUndefined();
    expect(consentDue(record({ promptCount: 1, promptedAt: NOW - RECHECK_MS }), NOW)).toBe('again');
    expect(
      consentDue(record({ promptCount: 2, promptedAt: NOW - 10 * RECHECK_MS }), NOW),
    ).toBeUndefined();
  });

  it('an answer at the current version is final', () => {
    expect(consentDue(record({ answeredVersion: 1, level: 'all' }), NOW)).toBeUndefined();
  });

  it('a newer catalogue asks people above local again, and people at local never', () => {
    for (const level of ['crash', 'error', 'all']) {
      expect(
        consentDue(record({ answeredVersion: 1, currentVersion: 2, level, changed: 'New.' }), NOW),
      ).toBe('changed');
    }

    expect(
      consentDue(record({ answeredVersion: 1, currentVersion: 2, level: 'local' }), NOW),
    ).toBeUndefined();
  });
});

describe('the host record', () => {
  it('reads what the host sends and nothing that is not one', () => {
    expect(consentRecordOf({ ...fresh })).toEqual(fresh);
    expect(consentRecordOf(undefined)).toBeUndefined();
    expect(consentRecordOf({ ...fresh, promptCount: '1' })).toBeUndefined();
    expect(consentRecordOf({ ...fresh, locked: undefined })).toBeUndefined();
  });
});
