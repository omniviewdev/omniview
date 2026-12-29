import { describe, expect, it } from 'vitest';
import { coverageAt, gapsBetween, gapTotals, normalizeBands, recordStart } from './coverage';
import type { TimeBand } from './types';

const t = (n: number) => String(BigInt(n) * 1_000_000n);
const span = (from: number, to: number) => ({ from: t(from), to: t(to) });
const big = (n: number) => BigInt(n) * 1_000_000n;

const bands: readonly TimeBand[] = [
  { kind: 'before-start', span: span(0, 100), note: 'The record begins here.' },
  { kind: 'observed', span: span(100, 300) },
  { kind: 'not-observed', span: span(300, 400), reason: 'The application was closed.' },
  { kind: 'observed', span: span(400, 600) },
  { kind: 'partial', span: span(600, 700), note: 'Some kinds were not watched.' },
  { kind: 'not-observed', span: span(700, 800), reason: 'The connection was lost.' },
  { kind: 'observed', span: span(800, 1000) },
];

describe('normalizeBands', () => {
  it('clips to the range, puts the bands in time order and drops what it cannot place', () => {
    const read = normalizeBands(
      [
        { kind: 'observed', span: span(500, 900) },
        { kind: 'not-observed', span: span(100, 200), reason: 'x' },
        { kind: 'observed', span: { from: 'soon', to: t(9) } },
        { kind: 'observed', span: span(900, 900) },
        { kind: 'observed', span: span(2000, 3000) },
      ],
      big(150),
      big(800),
    );
    expect(read.map((band) => [band.kind, band.from, band.to])).toEqual([
      ['not-observed', big(150), big(200)],
      ['observed', big(500), big(800)],
    ]);
    expect(read[0]).toMatchObject({ start: big(100), end: big(200), text: 'x' });
  });
});

describe('coverageAt', () => {
  const read = normalizeBands(bands, big(0), big(1000));
  const at = (n: number) => coverageAt(read, big(n), big(1000));

  it('names what is known at an instant, with the bounds of its band', () => {
    expect(at(50)).toEqual({
      state: 'before-start',
      span: span(0, 100),
      note: 'The record begins here.',
    });
    expect(at(200)).toEqual({ state: 'observed' });
    expect(at(650)).toEqual({
      state: 'partial',
      span: span(600, 700),
      note: 'Some kinds were not watched.',
    });
  });

  it('reports a gap with its reason and the last instant before it that was watched', () => {
    expect(at(350)).toEqual({
      state: 'not-observed',
      span: span(300, 400),
      reason: 'The application was closed.',
      lastKnown: t(300),
    });
  });

  it('gives a band its start and the next band its end, and the end of the range to the band that ends there', () => {
    expect(at(300).state).toBe('not-observed');
    expect(at(400).state).toBe('observed');
    expect(at(1000).state).toBe('observed');
    expect(coverageAt(read, big(1001), big(1000)).state).toBe('unknown');
  });

  it('lets the band that trusts the time least win when bands overlap', () => {
    const overlapping = normalizeBands(
      [
        { kind: 'observed', span: span(0, 100) },
        { kind: 'partial', span: span(20, 80), note: 'p' },
        { kind: 'not-observed', span: span(40, 60), reason: 'g' },
      ],
      big(0),
      big(100),
    );
    expect(coverageAt(overlapping, big(10), big(100)).state).toBe('observed');
    expect(coverageAt(overlapping, big(30), big(100)).state).toBe('partial');
    expect(coverageAt(overlapping, big(50), big(100)).state).toBe('not-observed');
  });

  it('says unknown, never observed, where no band speaks and when there are no bands at all', () => {
    const sparse = normalizeBands([{ kind: 'observed', span: span(0, 10) }], big(0), big(100));
    expect(coverageAt(sparse, big(50), big(100))).toEqual({ state: 'unknown' });
    expect(coverageAt(undefined, big(50), big(100))).toEqual({ state: 'unknown' });
  });
});

describe('what the bands add up to', () => {
  const read = normalizeBands(bands, big(0), big(1000));

  it('finds where the record begins', () => {
    expect(recordStart(read)).toBe(big(100));
    expect(
      recordStart(normalizeBands([{ kind: 'observed', span: span(0, 10) }], big(0), big(100))),
    ).toBeUndefined();
    expect(recordStart(undefined)).toBeUndefined();
  });

  it('counts the gaps between two instants, in either order, partial ones included', () => {
    expect(gapsBetween(read, big(0), big(1000))).toBe(2);
    expect(gapsBetween(read, big(1000), big(0))).toBe(2);
    expect(gapsBetween(read, big(310), big(350))).toBe(1);
    expect(gapsBetween(read, big(400), big(700))).toBe(0);
    expect(gapsBetween(undefined, big(0), big(10))).toBe(0);
  });

  it('adds the time of the gaps once even where two gaps overlap', () => {
    expect(gapTotals(read)).toEqual({ count: 2, total: big(200) });
    const overlapping = normalizeBands(
      [
        { kind: 'not-observed', span: span(0, 100), reason: 'a' },
        { kind: 'not-observed', span: span(50, 150), reason: 'b' },
      ],
      big(0),
      big(1000),
    );
    expect(gapTotals(overlapping)).toEqual({ count: 2, total: big(150) });
    expect(gapTotals(undefined)).toEqual({ count: 0, total: 0n });
  });
});
