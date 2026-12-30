import { describe, expect, it } from 'vitest';

import { parseAmount, parseDuration, parseTime } from './amounts';
// The SDK's cases (`pkg/view/testdata`), so that `ov view check` and the page never say two things of one value.
import amounts from './testdata/amounts.json';
import durations from './testdata/durations.json';
import times from './testdata/times.json';

describe('the amounts of a view', () => {
  it.each(Object.entries(amounts.amounts))('reads %j', (text, value) => {
    expect(parseAmount(text, 'bytes')).toBe(value);
  });

  it.each(amounts.not)('does not read %j', (text) => {
    expect(parseAmount(text, 'cores')).toBeUndefined();
  });

  it.each(amounts.notInSeconds)(
    'does not read %j as seconds, where a suffix says two things',
    (text) => {
      expect(parseAmount(text, 'seconds')).toBeUndefined();
    },
  );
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
  it.each(Object.entries(times.milliseconds))('reads %j', (text, at) => {
    expect(parseTime(text)).toBe(at);
  });

  it.each(times.not)('does not read %j', (text) => {
    expect(parseTime(text)).toBeUndefined();
  });
});
