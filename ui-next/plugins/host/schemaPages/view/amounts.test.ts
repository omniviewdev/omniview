import { describe, expect, it } from 'vitest';

import { parseAmount, parseDuration, parseTime } from './amounts';
// The SDK's cases (`pkg/view/testdata`), so that `ov view check` and the page never say two things of one value.
import amounts from './testdata/amounts.json';
import durations from './testdata/durations.json';

describe('the amounts of a view', () => {
  it.each(Object.entries(amounts.amounts))('reads %j', (text, value) => {
    expect(parseAmount(text, 'bytes')).toBe(value);
  });

  it.each(amounts.not)('does not read %j', (text) => {
    expect(parseAmount(text, 'cores')).toBeUndefined();
  });

  it.each(amounts.notInSeconds)('does not read %j as seconds, where a suffix says two things', (text) => {
    expect(parseAmount(text, 'seconds')).toBeUndefined();
  });
});

describe('the lengths of time of a view', () => {
  it.each(Object.entries(durations.seconds))('reads %j', (text, seconds) => {
    expect(parseDuration(text)).toBe(seconds);
  });

  it.each(durations.not)('does not read %j', (text) => {
    expect(parseDuration(text)).toBeUndefined();
  });

  it('reads no time longer than Go holds', () => {
    expect(parseDuration('9999999999h')).toBeUndefined();
  });
});

describe('the times of a view', () => {
  it('reads RFC 3339 alone', () => {
    expect(parseTime('2026-11-17T02:08:43Z')).toBe(Date.parse('2026-11-17T02:08:43Z'));
    expect(parseTime('2028-02-29T23:59:59.5+01:30')).toBe(Date.parse('2028-02-29T23:59:59.5+01:30'));
    for (const text of ['2026-11-17', '2026-11-17 02:08:43Z', '2026-11-17T02:08:43', '2026-11-17t02:08:43z', '2026-02-30T00:00:00Z', '2026-13-01T00:00:00Z', '2026-11-17T24:00:00Z', '1763345323']) {
      expect(parseTime(text), text).toBeUndefined();
    }
  });
});
