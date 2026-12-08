import { describe, expect, it } from 'vitest';
import { instantFromMillis, instantOf, MICROS, millisOf, parseInstant } from './instant';
import { agoLong, agoShort, momentText, zoneName } from './time';

// 2026-12-02 14:20:07 UTC, in instants.
const DEC_2 = instantFromMillis(Date.UTC(2026, 11, 2, 14, 20, 7));
const NOW = instantFromMillis(Date.UTC(2026, 11, 7, 17, 42, 18));

describe('an instant', () => {
  it('is decimal microseconds as text, and nothing else is one', () => {
    expect(parseInstant('0')).toBe(0n);
    expect(parseInstant('1764931338000000')).toBe(1_764_931_338_000_000n);
    for (const text of ['', '-1', '01', '1.5', ' 1', '1e6', 'now', '9223372036854775808']) {
      expect(parseInstant(text)).toBeUndefined();
    }

    expect(parseInstant('9223372036854775807')).toBe(9_223_372_036_854_775_807n);
  });

  it('is written from a count or from milliseconds without a number ever holding the count', () => {
    expect(instantOf(1_764_931_338_000_001n)).toBe('1764931338000001');
    expect(instantOf(-5n)).toBe('0');
    expect(instantFromMillis(1_764_931_338_123)).toBe('1764931338123000');
    expect(millisOf('1764931338123999')).toBe(1_764_931_338_123);
    expect(millisOf('nonsense')).toBeNaN();
    expect(MICROS.day).toBe(86_400_000_000n);
  });
});

describe('a moment in words', () => {
  it('is the month, the day and the clock to the second in the zone chosen', () => {
    expect(momentText(DEC_2, { zone: 'utc' }, NOW)).toBe('Dec 2, 14:20:07');
    expect(momentText(DEC_2, { zone: 'local', timeZone: 'America/Chicago' }, NOW)).toBe('Dec 2, 08:20:07');
    expect(momentText(DEC_2, { zone: 'utc' }, NOW, false)).toBe('Dec 2, 14:20');
  });

  it('says the year when it is not the year of now', () => {
    expect(momentText(DEC_2, { zone: 'utc' }, instantFromMillis(Date.UTC(2027, 0, 3)))).toBe('Dec 2, 2026, 14:20:07');
  });

  it('is empty for something that is not an instant, never a made-up date', () => {
    expect(momentText('nonsense', { zone: 'utc' }, NOW)).toBe('');
  });

  it('names the zone: UTC, or the short name the viewer’s zone has then', () => {
    expect(zoneName(DEC_2, { zone: 'utc' })).toBe('UTC');
    expect(zoneName(DEC_2, { zone: 'local', timeZone: 'America/Chicago' })).toBe('CST');
  });
});

describe('how long ago', () => {
  it('is short in a status line and spelled out in a sentence', () => {
    const at = (seconds: number): string => instantFromMillis(Date.UTC(2026, 11, 7, 12, 0, 0) - seconds * 1000);
    const now = instantFromMillis(Date.UTC(2026, 11, 7, 12, 0, 0));
    expect(agoShort(at(3), now)).toBe('3 s ago');
    expect(agoShort(at(150), now)).toBe('2 min ago');
    expect(agoShort(at(3 * 3600), now)).toBe('3 h ago');
    expect(agoShort(at(5 * 86_400), now)).toBe('5 d ago');
    expect(agoLong(at(5 * 86_400), now)).toBe('5 days ago');
    expect(agoLong(at(3600), now)).toBe('1 hour ago');
    expect(agoLong(at(0), now)).toBe('just now');
  });

  it('is nothing for a moment that has not come, or one that is not an instant', () => {
    expect(agoShort(NOW, DEC_2)).toBe('');
    expect(agoLong('x', DEC_2)).toBe('');
  });
});
