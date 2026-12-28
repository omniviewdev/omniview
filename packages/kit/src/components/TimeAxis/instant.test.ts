import { describe, expect, it } from 'vitest';
import {
  clamp,
  dateFromInstant,
  instantFromDate,
  instantFromMillis,
  instantOf,
  justBefore,
  MICROS,
  parseInstant,
  roundTo,
} from './instant';
import { instantAt, pointerQuantum, xOf, type TimeScale } from './scale';

const TWO_53 = 2n ** 53n;
const INT64_MAX = 2n ** 63n - 1n;

describe('parseInstant', () => {
  it('reads decimal microseconds, with no sign, fraction or padding, up to the 64-bit limit', () => {
    expect(parseInstant('0')).toBe(0n);
    expect(parseInstant('1764931338000000')).toBe(1764931338000000n);
    expect(parseInstant(INT64_MAX.toString())).toBe(INT64_MAX);
    for (const bad of [
      '',
      ' 12',
      '12 ',
      '-5',
      '+5',
      '1.5',
      '1e6',
      '007',
      '0x10',
      'abc',
      (INT64_MAX + 1n).toString(),
      '99999999999999999999',
    ]) {
      expect(parseInstant(bad), bad).toBeUndefined();
    }
  });

  it('keeps every microsecond of a count past 2^53, which a number would round', () => {
    const odd = (TWO_53 + 1n).toString();
    expect(Number(odd)).toBe(Number(TWO_53));
    expect(parseInstant(odd)).toBe(TWO_53 + 1n);
    expect(instantOf((parseInstant(odd) ?? 0n) + 1n)).toBe((TWO_53 + 2n).toString());
  });

  it('writes an instant back as the same text, and never as a negative count', () => {
    expect(instantOf(parseInstant('9007199254740993') ?? 0n)).toBe('9007199254740993');
    expect(instantOf(-5n)).toBe('0');
  });
});

describe('justBefore', () => {
  it('is one microsecond earlier, exactly, even past 2^53', () => {
    expect(justBefore('1764931338000000')).toBe('1764931337999999');
    expect(justBefore((TWO_53 + 2n).toString())).toBe((TWO_53 + 1n).toString());
  });

  it('has nothing before the epoch, and nothing for text that is not an instant', () => {
    expect(justBefore('1')).toBe('0');
    expect(justBefore('0')).toBeUndefined();
    expect(justBefore('')).toBeUndefined();
    expect(justBefore('-5')).toBeUndefined();
  });
});

describe('instants and dates', () => {
  it('converts a Date to microseconds and back to the millisecond', () => {
    const date = new Date(Date.UTC(2026, 11, 2, 20, 20, 7, 123));
    const instant = instantFromDate(date);
    expect(instant).toBe(`${date.getTime()}000`);
    expect(dateFromInstant(instant).getTime()).toBe(date.getTime());
    expect(dateFromInstant('1764931338000999').getTime()).toBe(1764931338000);
  });

  it('refuses a date that is not an instant, and gives an invalid Date for text that is not one', () => {
    expect(() => instantFromDate(new Date(Number.NaN))).toThrow(RangeError);
    expect(() => instantFromDate(new Date(-1))).toThrow(RangeError);
    expect(Number.isNaN(dateFromInstant('soon').getTime())).toBe(true);
  });
});

describe('bigint arithmetic', () => {
  it('clamps and rounds counts past 2^53 without losing a microsecond', () => {
    expect(clamp(TWO_53 + 5n, TWO_53 + 1n, TWO_53 + 3n)).toBe(TWO_53 + 3n);
    expect(clamp(TWO_53 - 5n, TWO_53 + 1n, TWO_53 + 3n)).toBe(TWO_53 + 1n);
    expect(roundTo(TWO_53 + 1_400_000n, 1_000_000n)).toBe(9_007_199_256_000_000n);
    expect(roundTo(1_499_999n, 1_000_000n)).toBe(1_000_000n);
    expect(roundTo(1_500_000n, 1_000_000n)).toBe(2_000_000n);
    expect(roundTo(7n, 1n)).toBe(7n);
  });
});

describe('the scale', () => {
  const scaleOf = (from: bigint, to: bigint, width: number): TimeScale => ({ from, to, width });

  it('maps a span of 1000 microseconds just past 2^53 one microsecond to the pixel, and back', () => {
    const from = TWO_53 + 1n;
    const scale = scaleOf(from, from + 1000n, 1000);
    expect(xOf(scale, from)).toBe(0);
    expect(xOf(scale, from + 250n)).toBe(250);
    expect(xOf(scale, from + 1000n)).toBe(1000);
    expect(instantAt(scale, 0)).toBe(from);
    expect(instantAt(scale, 500)).toBe(from + 500n);
    expect(instantAt(scale, 999)).toBe(from + 999n);
  });

  it('holds at the end of the 64-bit range', () => {
    const scale = scaleOf(INT64_MAX - 807n, INT64_MAX, 807);
    expect(instantAt(scale, 807)).toBe(INT64_MAX);
    expect(xOf(scale, INT64_MAX - 7n)).toBe(800);
  });

  it('keeps an instant outside the range outside the strip, and a pointer outside the strip inside the range', () => {
    const scale = scaleOf(1_000_000n, 2_000_000n, 100);
    expect(xOf(scale, 500_000n)).toBeLessThan(0);
    expect(xOf(scale, 2_500_000n)).toBeGreaterThan(100);
    expect(instantAt(scale, -50)).toBe(1_000_000n);
    expect(instantAt(scale, 5000)).toBe(2_000_000n);
    expect(instantAt(scale, Number.NaN)).toBe(1_000_000n);
  });

  it('is zero for an empty span or a strip with no width, never a division by zero', () => {
    expect(xOf(scaleOf(5n, 5n, 100), 5n)).toBe(0);
    expect(xOf(scaleOf(5n, 10n, 0), 7n)).toBe(0);
    expect(instantAt(scaleOf(5n, 5n, 100), 40)).toBe(5n);
  });

  it('reads a time off the pointer to the second, unless a pixel is shorter than that', () => {
    const day = 86_400_000_000n;
    expect(pointerQuantum(scaleOf(0n, 17n * day, 1316))).toBe(1_000_000n);
    expect(pointerQuantum(scaleOf(0n, 60_000_000n, 600))).toBe(1_000n);
    expect(pointerQuantum(scaleOf(0n, 60_000n, 600))).toBe(1n);
  });
});

describe('instantFromMillis', () => {
  it('writes a clock reading as whole milliseconds, in microseconds, without a number holding the count', () => {
    expect(instantFromMillis(1_764_931_338_123)).toBe('1764931338123000');
    expect(instantFromMillis(1_764_931_338_123.9)).toBe('1764931338123000');
    expect(instantFromMillis(0)).toBe('0');
    expect(parseInstant(instantFromMillis(Date.UTC(2026, 11, 7, 17, 42, 18)))).toBe(
      1_796_665_338_000_000n,
    );
  });

  it('reads a reading before the epoch as the epoch, and refuses one that is not a number, as instantFromDate refuses an invalid date', () => {
    expect(instantFromMillis(-5)).toBe('0');
    expect(() => instantFromMillis(Number.NaN)).toThrow(RangeError);
    expect(() => instantFromMillis(Number.POSITIVE_INFINITY)).toThrow(RangeError);
  });

  it('agrees with instantFromDate for a date, and the unit table is the clock’s', () => {
    const date = new Date(Date.UTC(2026, 0, 2, 3, 4, 5, 678));
    expect(instantFromMillis(date.getTime())).toBe(instantFromDate(date));
    expect(MICROS.day).toBe(24n * MICROS.hour);
    expect(MICROS.hour).toBe(60n * MICROS.minute);
    expect(MICROS.minute).toBe(60n * MICROS.second);
    expect(MICROS.second).toBe(1000n * MICROS.millisecond);
  });
});
