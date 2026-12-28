import { describe, expect, it } from 'vitest';
import {
  adjacentChange,
  bucketMinutesFor,
  changeDensityOf,
  changeTimes,
  isRangePresetValue,
  observedBandsOf,
  presetInForce,
  presetRange,
  presetsForRecord,
  undatedChangeTimes,
  type AxisChangePage,
  type AxisCoverage,
} from './axisData';
import { MICROS } from './instant';

const HOUR = MICROS.hour;
const DAY = MICROS.day;
const NOW = 1_800_000_000_000_000n;

describe('the range a preset shows', () => {
  it('ends at now, and starts a day or a week before it', () => {
    expect(presetRange('24h', NOW, undefined)).toEqual({
      from: String(NOW - DAY),
      to: String(NOW),
    });
    expect(presetRange('7d', NOW, undefined)).toEqual({
      from: String(NOW - 7n * DAY),
      to: String(NOW),
    });
  });

  it('starts a small fixed lead-in before the record for all of it: a fiftieth of its age, the same share of the strip for a record of any age', () => {
    expect(presetRange('all', NOW, NOW - 30n * DAY).from).toBe(
      String(NOW - 30n * DAY - (30n * DAY) / 50n),
    );
    expect(presetRange('all', NOW, NOW - 10n * MICROS.minute).from).toBe(
      String(NOW - 10n * MICROS.minute - (10n * MICROS.minute) / 50n),
    );
    expect(presetRange('all', NOW, undefined).from).toBe(String(NOW - DAY));
    for (const age of [10n * MICROS.minute, 3n * DAY, 400n * DAY]) {
      const { from } = presetRange('all', NOW, NOW - age);
      const share = Number(age) / Number(NOW - BigInt(from));
      expect(share).toBeGreaterThan(0.97);
      expect(share).toBeLessThan(0.99);
    }
  });

  it('shows a record younger than the preset from its start, whichever preset is chosen: the smaller of the preset and the age', () => {
    const start = NOW - 10n * MICROS.minute;
    for (const preset of ['24h', '7d', 'all'] as const) {
      expect(presetRange(preset, NOW, start)).toEqual({
        from: String(start - (10n * MICROS.minute) / 50n),
        to: String(NOW),
      });
    }

    // A record older than the preset does not narrow it.
    expect(presetRange('24h', NOW, NOW - 3n * DAY).from).toBe(String(NOW - DAY));
    expect(presetRange('7d', NOW, NOW - 3n * DAY).from).toBe(
      String(NOW - 3n * DAY - (3n * DAY) / 50n),
    );
  });

  it('is never shorter than a few minutes, though the record began a moment ago', () => {
    expect(presetRange('all', NOW, NOW - 20n * MICROS.second).from).toBe(
      String(NOW - 5n * MICROS.minute),
    );
  });

  it('never starts before the epoch', () => {
    expect(presetRange('7d', 3n * DAY, undefined).from).toBe('0');
  });
});

describe('the presets offered', () => {
  it('are the ones that show something the others do not, by the age of the record', () => {
    expect(presetsForRecord(NOW, undefined)).toEqual(['24h', '7d', 'all']);
    expect(presetsForRecord(NOW, NOW - 10n * MICROS.minute)).toEqual(['all']);
    expect(presetsForRecord(NOW, NOW - 3n * DAY)).toEqual(['24h', 'all']);
    expect(presetsForRecord(NOW, NOW - 30n * DAY)).toEqual(['24h', '7d', 'all']);
  });

  it('put the preset the person chose in force where it is offered, and all of the record where it is not', () => {
    expect(presetInForce('7d', ['24h', '7d', 'all'])).toBe('7d');
    expect(presetInForce('7d', ['all'])).toBe('all');
    expect(presetInForce('all', ['all'])).toBe('all');
  });

  it('are named by the three values of the strip, and by nothing else', () => {
    for (const value of ['24h', '7d', 'all']) {
      expect(isRangePresetValue(value), value).toBe(true);
    }

    for (const value of ['1h', '', 'ALL', undefined, 7]) {
      expect(isRangePresetValue(value), String(value)).toBe(false);
    }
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

  it('is never more than a week, however long the record', () => {
    expect(bucketMinutesFor(100_000n * DAY)).toBe(10_080);
  });

  it('keeps every preset’s range to no more than about 200 bars', () => {
    for (const span of [HOUR, DAY, 7n * DAY, 14n * DAY, 30n * DAY, 90n * DAY]) {
      expect(Number(span / MICROS.minute) / bucketMinutesFor(span)).toBeLessThanOrEqual(200);
    }
  });
});

/** A read of changes: a thing changed at each instant, and the instant a gap started at when the time is not known. */
const page = (at: readonly string[], gap = ''): AxisChangePage => ({
  nodes: at.map((instant) => ({ at: instant, atGap: gap })),
  edges: [],
});

describe('the bars of the changes', () => {
  const range = { from: String(NOW - DAY), to: String(NOW) };

  it('count the changes in each bucket that starts inside the range, in order, and say every one is dated', () => {
    const quarter = 15n * MICROS.minute;
    const start = ((NOW - 3n * HOUR) / quarter) * quarter;
    const times = [start + 1n, start + 2n, start + quarter + 5n, NOW - DAY - 1n, NOW + 1n];
    expect(changeDensityOf(times, range, 15)).toEqual([
      { from: String(start), count: 2, dated: true },
      { from: String(start + quarter), count: 1, dated: true },
    ]);
  });

  it('count a change found after a gap apart, at the start of its gap, as not dated', () => {
    const quarter = 15n * MICROS.minute;
    const short = { from: '0', to: String(90n * MICROS.minute) };
    expect(changeDensityOf([5n], short, 15, [quarter + 1n, quarter + 9n])).toEqual([
      { from: '0', count: 1, dated: true },
      { from: String(quarter), count: 2, dated: false },
    ]);
  });

  it('are none for a range that is not two instants', () => {
    expect(changeDensityOf([1n], { from: 'x', to: 'y' }, 15)).toEqual([]);
  });
});

describe('the changes a read holds', () => {
  it('are the instants of its things and its links, in order and once each', () => {
    const withLink: AxisChangePage = {
      nodes: page(['30', '10', '20', '10']).nodes,
      edges: [{ at: '25', atGap: '' }],
    };
    expect(changeTimes([withLink, page(['40', 'not an instant'])])).toEqual([
      10n,
      20n,
      25n,
      30n,
      40n,
    ]);
  });

  it('leave a change found after a gap out of the instants, and put it at the start of its gap instead', () => {
    const afterGap = page(['30', '10'], '5');
    expect(changeTimes([afterGap, page(['20'])])).toEqual([20n]);
    expect(undatedChangeTimes([afterGap, page(['20'])])).toEqual([5n, 5n]);
  });

  it('give the change before and the change after an instant, and nothing past either end', () => {
    const times = [10n, 20n, 30n];
    expect(adjacentChange(times, '20', 'previous')).toBe('10');
    expect(adjacentChange(times, '20', 'next')).toBe('30');
    expect(adjacentChange(times, '25', 'previous')).toBe('20');
    expect(adjacentChange(times, '25', 'next')).toBe('30');
    expect(adjacentChange(times, '10', 'previous')).toBeUndefined();
    expect(adjacentChange(times, '30', 'next')).toBeUndefined();
    expect(adjacentChange([], '5', 'next')).toBeUndefined();
    expect(adjacentChange(times, 'x', 'next')).toBeUndefined();
  });
});

describe('the stretches of the axis', () => {
  const kindName = (type: string): string =>
    ({ widgets: 'Widgets', sprockets: 'Sprockets' })[type] ?? type;
  const population = (
    type: string,
    gaps: ReadonlyArray<readonly [bigint, bigint]>,
  ): AxisCoverage['populations'][number] => ({
    population: { type },
    gaps: gaps.map(([from, to]) => ({ from: String(from), to: String(to) })),
  });
  const covering = (populations: AxisCoverage['populations'], truncated = false): AxisCoverage => ({
    populations,
    truncation: { truncated },
  });
  const range = { from: '0', to: '1000' };

  it('are one observed stretch when no population had a gap', () => {
    expect(
      observedBandsOf({
        coverage: covering([population('widgets', [])]),
        range,
        recordStart: 0n,
        kindName,
      }),
    ).toEqual([{ kind: 'observed', span: range }]);
  });

  it('mark the time before the record starts as its own stretch, and say nothing of it being observed', () => {
    expect(
      observedBandsOf({
        coverage: covering([population('widgets', [])]),
        range,
        recordStart: 400n,
        kindName,
      }),
    ).toEqual([
      { kind: 'before-start', span: { from: '0', to: '400' } },
      { kind: 'observed', span: { from: '400', to: '1000' } },
    ]);
  });

  it('is not observed where every population had a gap, and partly observed, naming the kinds, where only some did', () => {
    const bands = observedBandsOf({
      coverage: covering([
        population('widgets', [[200n, 500n]]),
        population('sprockets', [[400n, 700n]]),
      ]),
      range,
      recordStart: 0n,
      kindName,
    });
    expect(bands).toEqual([
      { kind: 'observed', span: { from: '0', to: '200' } },
      { kind: 'partial', span: { from: '200', to: '400' }, note: 'Widgets' },
      { kind: 'not-observed', span: { from: '400', to: '500' } },
      { kind: 'partial', span: { from: '500', to: '700' }, note: 'Sprockets' },
      { kind: 'observed', span: { from: '700', to: '1000' } },
    ]);
  });

  it('join stretches that are the same and clip a gap to the range and to the record', () => {
    const bands = observedBandsOf({
      coverage: covering([
        population('widgets', [
          [100n, 300n],
          [300n, 600n],
          [900n, 5000n],
        ]),
      ]),
      range,
      recordStart: 150n,
      kindName,
    });
    expect(bands).toEqual([
      { kind: 'before-start', span: { from: '0', to: '150' } },
      { kind: 'not-observed', span: { from: '150', to: '600' } },
      { kind: 'observed', span: { from: '600', to: '900' } },
      { kind: 'not-observed', span: { from: '900', to: '1000' } },
    ]);
  });

  it('count a population once however many gaps overlap', () => {
    const bands = observedBandsOf({
      coverage: covering([
        population('widgets', [
          [100n, 300n],
          [200n, 400n],
        ]),
        population('sprockets', []),
      ]),
      range,
      recordStart: 0n,
      kindName,
    });
    expect(bands?.map((band) => band.kind)).toEqual(['observed', 'partial', 'observed']);
  });

  it('draw nothing before the start of a range that lies wholly before the record', () => {
    expect(
      observedBandsOf({
        coverage: covering([population('widgets', [])]),
        range,
        recordStart: 5000n,
        kindName,
      }),
    ).toEqual([{ kind: 'before-start', span: range }]);
  });

  it('are not known when no population answered, when the read was cut, or when the range is not a range: unknown time is never drawn as observed', () => {
    expect(
      observedBandsOf({ coverage: covering([]), range, recordStart: 0n, kindName }),
    ).toBeUndefined();
    expect(
      observedBandsOf({
        coverage: covering([population('widgets', [])], true),
        range,
        recordStart: 0n,
        kindName,
      }),
    ).toBeUndefined();
    expect(
      observedBandsOf({
        coverage: covering([population('widgets', [])]),
        range: { from: '5', to: '5' },
        recordStart: 0n,
        kindName,
      }),
    ).toBeUndefined();
  });
});
