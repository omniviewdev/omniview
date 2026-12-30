import { describe, expect, it } from 'vitest';
import { formatUnit } from './formatUnit';
import { UNITS } from './vocabulary';
import type { UnitId } from './vocabulary';

const KIB = 1024;

/** One row for each unit of the generated registry: the test below fails for a unit the registry gains and this table lacks. */
const BY_UNIT: Readonly<Record<UnitId, ReadonlyArray<readonly [value: number, text: string]>>> = {
  none: [
    [0, '0'],
    [7, '7'],
    [1234.567, '1,234.57'],
    [-2, '-2'],
  ],
  count: [
    [0, '0'],
    [1_234_567, '1,234,567'],
    [0.5, '0.5'],
  ],
  cores: [
    [0, '0 m'],
    [0.0005, '0.5 m'],
    [0.25, '250 m'],
    [0.9996, '999.6 m'],
    [0.99996, '1 core'],
    [1, '1 core'],
    [1.5, '1.5 cores'],
    [12.25, '12.25 cores'],
    [64, '64 cores'],
  ],
  bytes: [
    [0, '0 B'],
    [1023, '1,023 B'],
    [KIB, '1 KiB'],
    [1000 * KIB ** 2, '1,000 MiB'],
    [32 * KIB ** 3, '32 GiB'],
    [2.5 * KIB ** 4, '2.5 TiB'],
  ],
  seconds: [
    [0, '0 ms'],
    [0.0005, '0.5 ms'],
    [0.25, '250 ms'],
    [7, '7 s'],
    [59.96, '1 min'],
    [150, '2.5 min'],
    [5400, '1.5 h'],
    [3 * 86_400, '3 d'],
    [400 * 86_400, '400 d'],
  ],
  ratio: [
    [0, '0%'],
    [0.375, '37.5%'],
    [1, '100%'],
    [1.5, '150%'],
  ],
  percent: [
    [0, '0%'],
    [42.5, '42.5%'],
    [100, '100%'],
  ],
  bytes_per_second: [
    [0, '0 B/s'],
    [1.5 * KIB, '2 KiB/s'],
    [1.25 * KIB ** 3, '1.3 GiB/s'],
  ],
  count_per_second: [
    [0, '0/s'],
    [1200, '1,200/s'],
    [0.25, '0.25/s'],
  ],
};

describe('formatUnit', () => {
  it('has rows for exactly the units of the registry', () => {
    expect(Object.keys(BY_UNIT).sort()).toEqual(UNITS.map((unit) => unit.id).sort());
  });

  describe.each(UNITS.map((unit) => unit.id))('%s', (unit) => {
    it.each(BY_UNIT[unit])('says %d as %s', (value, text) => {
      expect(formatUnit(value, unit)).toBe(text);
    });
  });

  it('gives an empty text for a value that is not a finite number, in every unit', () => {
    for (const { id } of UNITS) {
      expect(formatUnit(Number.NaN, id)).toBe('');
      expect(formatUnit(Infinity, id)).toBe('');
      expect(formatUnit(-Infinity, id)).toBe('');
    }
  });

  it('gives an empty text for a unit that is not in the registry', () => {
    expect(formatUnit(1, 'furlongs' as UnitId)).toBe('');
  });

  it('says a negative amount with its sign and never a negative zero', () => {
    expect(formatUnit(-1.5 * KIB, 'bytes')).toBe('-2 KiB');
    expect(formatUnit(-0.4, 'bytes')).toBe('0 B');
    expect(formatUnit(-0.04, 'percent')).toBe('0%');
    expect(formatUnit(-90, 'seconds')).toBe('-1.5 min');
  });

  describe('bytes: the sizes the design mock draws', () => {
    // The mock's rule, written out here as the oracle for the whole ladder (bytes, whole KiB and MiB grouped, a decimal of GiB and TiB).
    // The one difference is a size of 1,000 GiB or more: the mock leaves its decimal ungrouped (`1023.5 GiB`), this formatter groups it
    // as it does every other number (`1,023.5 GiB`); the oracle groups it too.
    const mock = (bytes: number): string => {
      const grouped = (value: number) => Math.round(value).toLocaleString('en-US');
      const decimal = (value: number) =>
        Number(value.toFixed(1)).toLocaleString('en-US', { maximumFractionDigits: 1 });
      if (bytes >= KIB ** 4) {
        return `${decimal(bytes / KIB ** 4)} TiB`;
      }

      if (bytes >= KIB ** 3) {
        return `${decimal(bytes / KIB ** 3)} GiB`;
      }

      if (bytes >= KIB ** 2) {
        return `${grouped(bytes / KIB ** 2)} MiB`;
      }

      return bytes >= KIB ? `${grouped(bytes / KIB)} KiB` : `${grouped(bytes)} B`;
    };

    it.each([
      [0, '0 B'],
      [12, '12 B'],
      [1023, '1,023 B'],
      [1024, '1 KiB'],
      [1337, '1 KiB'],
      [1536, '2 KiB'],
      [1024 ** 2, '1 MiB'],
      [1000 * 1024 ** 2, '1,000 MiB'],
      [1558 * 1024 ** 2, '1.5 GiB'],
      [32 * 1024 ** 3, '32 GiB'],
      [1.25 * 1024 ** 3, '1.3 GiB'],
      [2.5 * 1024 ** 4, '2.5 TiB'],
    ])('says %d as %s', (bytes, text) => {
      expect(formatUnit(bytes, 'bytes')).toBe(text);
    });

    it('groups a decimal size of 1,000 GiB or more', () => {
      expect(formatUnit(1023.5 * 1024 ** 3, 'bytes')).toBe('1,023.5 GiB');
    });

    it('keeps a size that rounds up to the next step in its own step, as the mock does', () => {
      expect(formatUnit(1024 ** 2 - 1, 'bytes')).toBe('1,024 KiB');
      expect(formatUnit(1024 ** 3 - 1, 'bytes')).toBe('1,024 MiB');
    });

    it('is the mock for every size of a ladder that crosses each step and each tie', () => {
      const sizes: number[] = [];
      for (let power = 0; power <= 42; power += 1) {
        for (const factor of [1, 1.5, 2.5, 3.25, 7, 99.5, 1023, 1023.5]) {
          sizes.push(Math.round(factor * 2 ** power));
        }
      }

      expect(sizes.filter((size) => formatUnit(size, 'bytes') !== mock(size))).toEqual([]);
    });
  });

  describe('precision', () => {
    it('sets the fraction digits a scaled value may show and drops trailing zeros', () => {
      expect(formatUnit(1.25 * KIB ** 3, 'bytes', { precision: 2 })).toBe('1.25 GiB');
      expect(formatUnit(1.5 * KIB ** 3, 'bytes', { precision: 3 })).toBe('1.5 GiB');
      expect(formatUnit(1.5 * KIB, 'bytes', { precision: 1 })).toBe('1.5 KiB');
      expect(formatUnit(1.25 * KIB ** 3, 'bytes', { precision: 0 })).toBe('1 GiB');
      expect(formatUnit(150, 'seconds', { precision: 0 })).toBe('3 min');
      expect(formatUnit(3.14159, 'count', { precision: 3 })).toBe('3.142');
      expect(formatUnit(0.4256, 'ratio', { precision: 2 })).toBe('42.56%');
    });

    it('keeps whole bytes whole', () => {
      expect(formatUnit(12, 'bytes', { precision: 3 })).toBe('12 B');
    });

    it('is cut to 0 to 20 digits, and ignored when it is not a number', () => {
      expect(formatUnit(2.5, 'count', { precision: -3 })).toBe('3');
      expect(formatUnit(0.5, 'count', { precision: 99 })).toBe('0.5');
      expect(formatUnit(2.456, 'count', { precision: Number.NaN })).toBe('2.46');
    });
  });
});
