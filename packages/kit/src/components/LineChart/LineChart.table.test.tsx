// The readings of a chart as a table: the same instants, values and words as the drawing, and nothing sampled. jsdom has no layout, so the region's size is stubbed.
import { fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, beforeAll, expect, it, vi } from 'vitest';
import { LineChart, type LineChartProps } from './LineChart';
import { timeWords } from './timeWords';

const size = { clientHeight: 600, clientWidth: 800 };
const restore: Array<() => void> = [];
beforeAll(() => {
  for (const [name, value] of Object.entries(size)) {
    const before = Object.getOwnPropertyDescriptor(HTMLElement.prototype, name);
    Object.defineProperty(HTMLElement.prototype, name, {
      configurable: true,
      get(this: HTMLElement) {
        return this.getAttribute('role') === 'region' ? value : 0;
      },
    });
    restore.push(() => {
      if (before) {
        Object.defineProperty(HTMLElement.prototype, name, before);
      } else {
        Reflect.deleteProperty(HTMLElement.prototype, name);
      }
    });
  }
});
afterAll(() => {
  for (const undo of restore) {
    undo();
  }
});

const MINUTE = 60_000;
const START = Date.UTC(2026, 11, 14, 11);
const at = (minute: number) => START + minute * MINUTE;
const series = [
  {
    id: 'p50',
    label: 'p50',
    tone: 'blue',
    points: [
      { timeMs: at(0), value: 0 },
      { timeMs: at(1), value: null },
      { timeMs: at(3), value: 30 },
    ],
  },
  {
    id: 'p99',
    label: 'p99',
    tone: 'purple',
    points: [
      { timeMs: at(-1), value: 1 },
      { timeMs: at(0), value: 90 },
      { timeMs: at(2), value: 70 },
      { timeMs: at(9), value: 5 },
    ],
  },
] as const;
const chart = (props: Partial<LineChartProps> = {}) => (
  <LineChart
    label="Latency"
    zone="utc"
    view="table"
    series={series}
    range={{ startMs: at(0), endMs: at(5) }}
    format={(value) => `${String(value)} ms`}
    {...props}
  />
);
const rows = () =>
  screen
    .getAllByRole('row')
    .slice(1)
    .map((row) =>
      within(row)
        .getAllByRole('cell')
        .map((cell) => cell.textContent),
    );

it('shows every instant of the window with its values, and tells a zero, a gap and an instant with no sample apart', () => {
  render(chart());
  expect(screen.getByRole('region', { name: 'Latency' })).toBeTruthy();
  expect(screen.getAllByRole('columnheader').map((head) => head.textContent)).toEqual([
    'Time',
    'p50',
    'p99',
  ]);
  expect(rows()).toEqual([
    ['Dec 14, 11:00', '0 ms', '90 ms'],
    ['Dec 14, 11:01', '—', '—'],
    ['Dec 14, 11:02', '—', '70 ms'],
    ['Dec 14, 11:03', '30 ms', '—'],
  ]);
  // The tip says to the eye what the name says to a reader.
  expect(screen.getByRole('img', { name: 'No data' }).getAttribute('data-ov-tip')).toBe('No data');
  expect(screen.getAllByRole('img', { name: 'No sample at this time' })).toHaveLength(3);
  expect(document.querySelector('[data-ov-part="plot"]')).toBeNull();
});

it('sorts by a value with the missing ones last, and by time again', () => {
  render(chart());
  fireEvent.click(screen.getByRole('button', { name: 'p99' }));
  expect(rows().map((row) => row[2])).toEqual(['70 ms', '90 ms', '—', '—']);
  fireEvent.click(screen.getByRole('button', { name: 'Time' }));
  expect(rows()[0]?.[0]).toBe('Dec 14, 11:00');
});

it('prints seconds when an instant needs them, so that no two rows read the same', () => {
  render(
    chart({
      series: [
        {
          ...series[0],
          points: [
            { timeMs: at(0), value: 1 },
            { timeMs: at(0) + 15_000, value: 2 },
          ],
        },
      ],
    }),
  );
  expect(rows().map((row) => row[0])).toEqual(['Dec 14, 11:00:00', 'Dec 14, 11:00:15']);
});

const times = (zone: string, instants: readonly number[]) =>
  instants.map(timeWords(instants, zone).text);

it('tells a repeated hour, two years and parts of a second apart', () => {
  const change = Date.UTC(2026, 10, 1, 5, 30);
  expect(times('America/New_York', [change, change + 60 * MINUTE])).toEqual([
    'Nov 1, 01:30 EDT',
    'Nov 1, 01:30 EST',
  ]);
  expect(times('UTC', [Date.UTC(2025, 11, 14), Date.UTC(2026, 11, 14)])).toEqual([
    'Dec 14, 2025',
    'Dec 14, 2026',
  ]);
  expect(times('UTC', [START, START + 250])).toEqual([
    'Dec 14, 11:00:00.000',
    'Dec 14, 11:00:00.250',
  ]);
  // One reading at midnight is not a daily figure.
  expect(times('UTC', [Date.UTC(2026, 11, 14)])).toEqual(['Dec 14, 00:00']);
  // Havana's clock change repeats midnight itself; the words of its zone are the engine's.
  const midnights = times('America/Havana', [Date.UTC(2026, 10, 1, 4), Date.UTC(2026, 10, 1, 5)]);
  expect(midnights.every((text) => text.startsWith('Nov 1, 00:00 '))).toBe(true);
  expect(new Set(midnights).size).toBe(2);
  // Local midnights on both sides of a clock change are still dates.
  expect(times('America/New_York', [Date.UTC(2026, 10, 1, 4), Date.UTC(2026, 10, 2, 5)])).toEqual([
    'Nov 1',
    'Nov 2',
  ]);
});

it('keeps the sort through an empty answer and the chart, and names a table with no instant', () => {
  const view = render(chart());
  fireEvent.click(screen.getByRole('button', { name: 'p99' }));
  view.rerender(chart({ series: [{ ...series[0], points: [] }] }));
  expect(screen.getByRole('img', { name: 'Latency: no data' })).toBeTruthy();
  view.rerender(chart({ view: 'chart' }));
  view.rerender(chart());
  expect(screen.getByRole('columnheader', { name: 'p99' }).getAttribute('aria-sort')).toBe(
    'ascending',
  );
});

it('prints dates alone for daily readings', () => {
  const day = Date.UTC(2026, 11, 13);
  render(
    chart({
      range: undefined,
      series: [
        {
          ...series[0],
          points: [
            { timeMs: day, value: 1 },
            { timeMs: day + 1440 * MINUTE, value: 2 },
          ],
        },
      ],
    }),
  );
  expect(rows().map((row) => row[0])).toEqual(['Dec 13', 'Dec 14']);
  expect(screen.getByRole('columnheader', { name: 'Date' })).toBeTruthy();
});

it('keeps thresholds and the events of the window in words, with no control that has nothing to act on', () => {
  const event = { id: 'a', startMs: at(2), label: 'Rollout', tone: 'warning' } as const;
  render(
    chart({
      thresholds: [{ value: 80, label: 'Objective 80 ms' }],
      annotations: {
        items: [event, { ...event, id: 'b', startMs: at(8), label: 'Later' }],
        selectedId: null,
        onSelect: vi.fn(),
      },
      inspection: {
        summary: 'Latency',
        stops: [{ timeMs: at(0), text: '11:00' }],
        timeMs: at(0),
        onChange: vi.fn(),
      },
    }),
  );
  expect(screen.getByText('Objective 80 ms')).toBeTruthy();
  expect(screen.getByText('11:02 Rollout')).toBeTruthy();
  expect(screen.queryByText('11:08 Later')).toBeNull();
  expect(screen.queryByRole('button', { name: '11:02 Rollout' })).toBeNull();
  expect(screen.queryByRole('slider')).toBeNull();
});

it('says so when the window holds no instant, and draws the chart again on request', () => {
  const view = render(chart({ series: [{ ...series[0], points: [] }] }));
  expect(screen.getByText('No data')).toBeTruthy();
  view.rerender(chart({ view: 'chart' }));
  expect(screen.getByRole('img', { name: /^Latency: p50 latest 30 ms/ })).toBeTruthy();
  expect(screen.queryByRole('region')).toBeNull();
});

it('takes the line of the key the chart draws for its series, so that the switch moves nothing below it', () => {
  const heightOf = (props: Partial<LineChartProps> = {}) => {
    const view = render(chart(props));
    const height = Number.parseFloat(
      view.container
        .querySelector<HTMLElement>('[style*="--_max-height"]')
        ?.style.getPropertyValue('--_max-height') ?? '',
    );
    view.unmount();
    return height;
  };

  const one = heightOf({ series: [series[0]] });
  expect(heightOf() - one).toBe(24);
  expect(heightOf({ legend: false })).toBe(one);
  expect(heightOf({ legend: true, series: [series[0]] }) - one).toBe(24);
  // The limits have a line of their own under the table.
  expect(heightOf({ thresholds: [{ value: 80, label: 'Objective 80 ms' }] })).toBe(one);
});
