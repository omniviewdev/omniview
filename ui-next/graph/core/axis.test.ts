import type { GraphHistoryPopulationCoverage } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { address, changes, coverageResult } from '../testing';
import { bandsOf, bucketMinutesFor, changeAt, changeTimes, densityOf, presetInForce, presetsFor, rangeOf, undatedChangeTimes, unitsOf } from './axis';
import { MICROS } from './instant';

const HOUR = MICROS.hour;
const DAY = MICROS.day;
const NOW = 1_800_000_000_000_000n;

describe('the range a preset shows', () => {
  it('ends at now, and starts a day or a week before it', () => {
    expect(rangeOf('24h', NOW, undefined)).toEqual({ from: String(NOW - DAY), to: String(NOW) });
    expect(rangeOf('7d', NOW, undefined)).toEqual({ from: String(NOW - 7n * DAY), to: String(NOW) });
  });

  it('starts a small lead-in before the history for all of it', () => {
    expect(rangeOf('all', NOW, NOW - 30n * DAY).from).toBe(String(NOW - 31n * DAY));
    expect(rangeOf('all', NOW, NOW - 10n * MICROS.minute).from).toBe(String(NOW - 11n * MICROS.minute));
    expect(rangeOf('all', NOW, undefined).from).toBe(String(NOW - DAY));
  });

  it('shows a history younger than the preset from its start, whichever preset is chosen: the smaller of the preset and the age', () => {
    const start = NOW - 10n * MICROS.minute;
    for (const preset of ['24h', '7d', 'all'] as const) {
      expect(rangeOf(preset, NOW, start)).toEqual({ from: String(start - MICROS.minute), to: String(NOW) });
    }

    // A history older than the preset does not narrow it.
    expect(rangeOf('24h', NOW, NOW - 3n * DAY).from).toBe(String(NOW - DAY));
    expect(rangeOf('7d', NOW, NOW - 3n * DAY).from).toBe(String(NOW - 3n * DAY - (3n * DAY) / 20n));
  });

  it('is never shorter than a few minutes, though the history began a moment ago', () => {
    expect(rangeOf('all', NOW, NOW - 20n * MICROS.second).from).toBe(String(NOW - 5n * MICROS.minute));
  });

  it('never starts before the epoch', () => {
    expect(rangeOf('7d', 3n * DAY, undefined).from).toBe('0');
  });
});

describe('the presets offered', () => {
  it('are the ones that show something the others do not, by the age of the history', () => {
    expect(presetsFor(NOW, undefined)).toEqual(['24h', '7d', 'all']);
    expect(presetsFor(NOW, NOW - 10n * MICROS.minute)).toEqual(['all']);
    expect(presetsFor(NOW, NOW - 3n * DAY)).toEqual(['24h', 'all']);
    expect(presetsFor(NOW, NOW - 30n * DAY)).toEqual(['24h', '7d', 'all']);
  });

  it('put the preset the person chose in force where it is offered, and all of the history where it is not', () => {
    expect(presetInForce('7d', ['24h', '7d', 'all'])).toBe('7d');
    expect(presetInForce('7d', ['all'])).toBe('all');
    expect(presetInForce('all', ['all'])).toBe('all');
  });
});

describe('the width of a bar', () => {
  // The rule: the shortest of a quarter hour, an hour, four hours, twelve, a day and a week that keeps a range to about 200 bars.
  it('is a quarter of an hour for a day, an hour for a week, four hours for a month, twelve for a quarter and weeks for a year', () => {
    expect(bucketMinutesFor(DAY)).toBe(15);
    expect(bucketMinutesFor(7n * DAY)).toBe(60);
    expect(bucketMinutesFor(30n * DAY)).toBe(240);
    expect(bucketMinutesFor(90n * DAY)).toBe(720);
    expect(bucketMinutesFor(365n * DAY)).toBe(10_080);
    expect(bucketMinutesFor(11n * MICROS.minute)).toBe(1);
    expect(bucketMinutesFor(12n * HOUR)).toBe(5);
  });

  it('is never more than a week, however long the history', () => {
    expect(bucketMinutesFor(100_000n * DAY)).toBe(10_080);
  });

  it('keeps every preset’s range to no more than about 200 bars', () => {
    for (const span of [HOUR, DAY, 7n * DAY, 14n * DAY, 30n * DAY, 90n * DAY]) {
      expect(Number(span / MICROS.minute) / bucketMinutesFor(span)).toBeLessThanOrEqual(200);
    }
  });
});

describe('the bars of the changes', () => {
  const range = { from: String(NOW - DAY), to: String(NOW) };

  it('count the changes in each bucket that starts inside the range, in order, and say every one is dated', () => {
    const quarter = 15n * MICROS.minute;
    const start = ((NOW - 3n * HOUR) / quarter) * quarter;
    const times = [start + 1n, start + 2n, start + quarter + 5n, NOW - DAY - 1n, NOW + 1n];
    expect(densityOf(times, range, 15)).toEqual([
      { from: String(start), count: 2, dated: true },
      { from: String(start + quarter), count: 1, dated: true },
    ]);
  });

  it('count a change the host found after a gap apart, at the start of its gap, as not dated', () => {
    const quarter = 15n * MICROS.minute;
    const range = { from: '0', to: String(90n * MICROS.minute) };
    expect(densityOf([5n], range, 15, [quarter + 1n, quarter + 9n])).toEqual([
      { from: '0', count: 1, dated: true },
      { from: String(quarter), count: 2, dated: false },
    ]);
  });

  it('are none for a range that is not two instants', () => {
    expect(densityOf([1n], { from: 'x', to: 'y' }, 15)).toEqual([]);
  });
});

describe('the changes a read holds', () => {
  it('are the instants of its nodes and its relationships, in order and once each', () => {
    const page = changes(['30', '10', '20', '10']);
    const withEdge = { ...page, edges: [{ kind: 'added' as const, at: '25', atGap: '', source: page.nodes[0].resource, target: page.nodes[0].resource, type: 'owns', label: '' }] };
    expect(changeTimes([withEdge, changes(['40', 'not an instant'])])).toEqual([10n, 20n, 25n, 30n, 40n]);
  });

  it('leave a change the host found after a gap out of the instants, and put it at the start of its gap instead', () => {
    const page = changes(['30', '10'], '', '5');
    expect(changeTimes([page, changes(['20'])])).toEqual([20n]);
    expect(undatedChangeTimes([page, changes(['20'])])).toEqual([5n, 5n]);
  });

  it('give the change before and the change after an instant, and nothing past either end', () => {
    const times = [10n, 20n, 30n];
    expect(changeAt(times, '20', 'previous')).toBe('10');
    expect(changeAt(times, '20', 'next')).toBe('30');
    expect(changeAt(times, '25', 'previous')).toBe('20');
    expect(changeAt(times, '25', 'next')).toBe('30');
    expect(changeAt(times, '10', 'previous')).toBeUndefined();
    expect(changeAt(times, '30', 'next')).toBeUndefined();
    expect(changeAt([], '5', 'next')).toBeUndefined();
    expect(changeAt(times, 'x', 'next')).toBeUndefined();
  });
});

describe('the populations in view', () => {
  it('are each type and scope once, with the scope in order of dimension', () => {
    const { units, cut } = unitsOf([
      address('widgets', 'a', [['region', 'x']]),
      address('widgets', 'b', [['region', 'x']]),
      address('widgets', 'c', [['region', 'y']]),
      address('sprockets', 'd'),
    ]);
    expect(cut).toBe(false);
    expect(units).toEqual([
      { type: 'widgets', scope: [{ dimension: 'region', value: 'x' }] },
      { type: 'widgets', scope: [{ dimension: 'region', value: 'y' }] },
      { type: 'sprockets', scope: [] },
    ]);
  });

  it('say when more than a read can name were left out', () => {
    const many = Array.from({ length: 5 }, (_, index) => address('widgets', 'w', [['region', String(index)]]));
    expect(unitsOf(many, 3).cut).toBe(true);
    expect(unitsOf(many, 3).units).toHaveLength(3);
  });
});

describe('the stretches of the axis', () => {
  const kindName = (type: string): string => ({ widgets: 'Widgets', sprockets: 'Sprockets' })[type] ?? type;
  const population = (type: string, gaps: ReadonlyArray<readonly [bigint, bigint]>): GraphHistoryPopulationCoverage => ({
    population: { environment: 'env', type, scope: '' },
    observedSince: '',
    gaps: gaps.map(([from, to]) => ({ from: String(from), to: String(to) })),
  });
  const range = { from: '0', to: '1000' };

  it('are one observed stretch when no population had a gap', () => {
    expect(bandsOf({ coverage: coverageResult([population('widgets', [])]), range, historyStart: 0n, kindName })).toEqual([{ kind: 'observed', span: range }]);
  });

  it('mark the time before the history starts as its own stretch, and say nothing of it being observed', () => {
    expect(bandsOf({ coverage: coverageResult([population('widgets', [])]), range, historyStart: 400n, kindName })).toEqual([
      { kind: 'before-start', span: { from: '0', to: '400' } },
      { kind: 'observed', span: { from: '400', to: '1000' } },
    ]);
  });

  it('is not observed where every population had a gap, and partly observed, naming the kinds, where only some did', () => {
    const bands = bandsOf({ coverage: coverageResult([population('widgets', [[200n, 500n]]), population('sprockets', [[400n, 700n]])]), range, historyStart: 0n, kindName });
    expect(bands).toEqual([
      { kind: 'observed', span: { from: '0', to: '200' } },
      { kind: 'partial', span: { from: '200', to: '400' }, note: 'Widgets' },
      { kind: 'not-observed', span: { from: '400', to: '500' } },
      { kind: 'partial', span: { from: '500', to: '700' }, note: 'Sprockets' },
      { kind: 'observed', span: { from: '700', to: '1000' } },
    ]);
  });

  it('join stretches that are the same and clip a gap to the range and to the history', () => {
    const bands = bandsOf({ coverage: coverageResult([population('widgets', [[100n, 300n], [300n, 600n], [900n, 5000n]])]), range, historyStart: 150n, kindName });
    expect(bands).toEqual([
      { kind: 'before-start', span: { from: '0', to: '150' } },
      { kind: 'not-observed', span: { from: '150', to: '600' } },
      { kind: 'observed', span: { from: '600', to: '900' } },
      { kind: 'not-observed', span: { from: '900', to: '1000' } },
    ]);
  });

  it('count a population once however many gaps overlap', () => {
    const bands = bandsOf({ coverage: coverageResult([population('widgets', [[100n, 300n], [200n, 400n]]), population('sprockets', [])]), range, historyStart: 0n, kindName });
    expect(bands?.map((band) => band.kind)).toEqual(['observed', 'partial', 'observed']);
  });

  it('draw nothing before the start of a range that lies wholly before the history', () => {
    expect(bandsOf({ coverage: coverageResult([population('widgets', [])]), range, historyStart: 5000n, kindName })).toEqual([{ kind: 'before-start', span: range }]);
  });

  it('are not known when no population answered, when the read was cut, or when the range is not a range: unknown time is never drawn as observed', () => {
    expect(bandsOf({ coverage: coverageResult([]), range, historyStart: 0n, kindName })).toBeUndefined();
    expect(bandsOf({ coverage: coverageResult([population('widgets', [])], true), range, historyStart: 0n, kindName })).toBeUndefined();
    expect(bandsOf({ coverage: coverageResult([population('widgets', [])]), range: { from: '5', to: '5' }, historyStart: 0n, kindName })).toBeUndefined();
  });
});
