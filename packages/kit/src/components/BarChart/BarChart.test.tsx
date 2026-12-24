// Bars over time on the chart engine of LineChart: what a bucket draws, how it is named, and what the pointer takes. jsdom has no layout.
import { fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import { expect, it, vi } from 'vitest';
import { BarChart, type BarChartProps } from './BarChart';
import * as examples from './BarChart.examples';

const MINUTE = 60_000;
const START = Date.UTC(2026, 11, 14, 12);
const at = (minute: number, value: number | null) => ({ timeMs: START + minute * MINUTE, value });
const restarts = [{ id: 'r', label: 'Restarts', tone: 'blue', points: [at(0, 4), at(15, 0), at(30, null), at(60, 8)] }] as const;
const chart = (props: Partial<BarChartProps> = {}) => (
  <BarChart label="Restarts, 12:00 to 13:15" zone="utc" series={restarts} bucketMs={15 * MINUTE} {...props} />
);
/** The rectangles of a path of bars, as [left, right, top, bottom] in the drawing's 1000 units. */
const boxes = (part: string) => [...document.querySelectorAll(`[data-ov-part="${part}"]`)].flatMap((path) =>
  [...(path.getAttribute('d') ?? '').matchAll(/M([\d.]+) ([\d.]+)H([\d.]+)(?:V([\d.]+)H[\d.]+Z)?/g)].map(([, left, bottom, right, top]) => [Number(left), Number(right), Number(top ?? bottom), Number(bottom)]));
const texts = (part: string) => [...document.querySelectorAll(`[data-ov-part="${part}"]`)].map((node) => node.textContent);

it('draws a bar for a count, a mark on the baseline for zero, a band for a gap and nothing where no sample is', () => {
  render(chart());
  // Five buckets of 200 units; the fourth has no sample.
  expect(boxes('bar')).toEqual([[15, 185, 600, 1000], [815, 985, 200, 1000]]);
  expect(boxes('zero')).toEqual([[215, 385, 1000, 1000]]);
  expect(boxes('gap')).toEqual([[400, 600, 0, 1000]]);
  expect(texts('value-tick')).toEqual(['0', '5', '10']);
  expect(screen.getByRole('img', { name: 'Restarts, 12:00 to 13:15: Restarts latest 8, lowest 0, highest 8' })).toBeTruthy();
});

it('stacks its series on one another and scales the axis to the tallest stack, which a reported gap marks as not whole', () => {
  render(chart({ series: [
    { id: 'a', label: '4xx', tone: 'amber', points: [at(0, 3), at(15, 1)] },
    { id: 'b', label: '5xx', tone: 'red', points: [at(0, 1), at(15, null)] },
  ] }));
  expect(texts('value-tick')).toEqual(['0', '2', '4']);
  expect(boxes('bar')).toEqual([[37.5, 462.5, 250, 1000], [537.5, 962.5, 750, 1000], [37.5, 462.5, 0, 250]]);
  expect(boxes('gap')).toEqual([[500, 1000, 0, 1000]]);
  expect(screen.getAllByRole('listitem').map((item) => item.textContent)).toEqual(['4xx', '5xx']);
});

it('keeps whole numbers on the axis of a count, and a small count in sight', () => {
  const view = render(chart({ series: [{ ...restarts[0], points: [at(0, 1), at(15, 0)] }] }));
  expect(texts('value-tick')).toEqual(['0', '1', '2']);
  view.rerender(chart({ series: [{ ...restarts[0], points: [at(0, 1), at(15, 10_000)] }] }));
  const [small] = boxes('bar');
  expect(small![3]! - small![2]!).toBeGreaterThanOrEqual(10);
});

it('cuts a bucket at the edges of the window and leaves out one that is outside it', () => {
  const view = render(chart({ range: { startMs: START + 10 * MINUTE, endMs: START + 65 * MINUTE } }));
  const drawn = boxes('bar');
  expect(drawn).toHaveLength(2);
  expect(drawn[0]![0]).toBeGreaterThanOrEqual(0);
  expect(drawn[1]![1]).toBeLessThanOrEqual(1000);
  view.rerender(chart({ range: { startMs: START + 15 * MINUTE, endMs: START + 60 * MINUTE } }));
  expect(boxes('bar')).toEqual([]);
  expect(boxes('zero')).toHaveLength(1);
});

it('names a bucket by its span, in the tip, the cursor and the table alike', () => {
  const onChange = vi.fn();
  const view = render(chart());
  expect(document.querySelector('[data-ov-part="column"]')?.getAttribute('data-ov-tip')).toBe('Dec 14, 12:00–12:15\nRestarts: 4');
  view.rerender(chart({ inspection: { timeMs: START + 30 * MINUTE, onChange } }));
  expect(screen.getByRole('slider').getAttribute('aria-valuetext')).toBe('Dec 14, 12:30–12:45 · Restarts no data');
  view.rerender(chart({ view: 'table' }));
  // No layout, so no rows: the header says the time column.
  expect(screen.getByRole('region', { name: 'Restarts, 12:00 to 13:15' })).toBeTruthy();
});

it.each([
  ['a day', 24 * 60, [0, 1440], 'Dec 14 · Restarts 1'],
  ['a week', 7 * 24 * 60, [0, 7 * 1440], 'Dec 14–Dec 20 · Restarts 1'],
  ['an hour before midnight', 60, [23 * 60, 24 * 60], 'Dec 14, 23:00–Dec 15, 00:00 · Restarts 1'],
])('says the span of %s', (_, minutes, starts, words) => {
  const midnight = Date.UTC(2026, 11, 14);
  const points = starts.map((minute) => ({ timeMs: midnight + minute * MINUTE, value: 1 }));
  render(chart({ bucketMs: minutes * MINUTE, series: [{ ...restarts[0], points }], inspection: { timeMs: points[0]!.timeMs, onChange: vi.fn() } }));
  expect(screen.getByRole('slider').getAttribute('aria-valuetext')).toBe(words);
});

it('puts the date of a daily bar under its middle, and a time at its instant', () => {
  const ticks = () => [...document.querySelectorAll<HTMLElement>('[data-ov-part="time-tick"]')].map((tick) => [tick.textContent, tick.style.getPropertyValue('--_at')]);
  const midnight = Date.UTC(2026, 11, 14);
  const view = render(chart({ bucketMs: 1440 * MINUTE, series: [{ ...restarts[0], points: [0, 1, 2, 3].map((day) => ({ timeMs: midnight + day * 1440 * MINUTE, value: 1 })) }] }));
  expect(ticks()).toEqual([['Dec 14', '0.125'], ['Dec 15', '0.375'], ['Dec 16', '0.625'], ['Dec 17', '0.875']]);
  view.rerender(chart());
  expect(ticks()[0]).toEqual(['12:00', '0']);
});

it('takes the bucket under the pointer, not the nearest start, and lights the whole of it', () => {
  const onChange = vi.fn();
  render(chart({ inspection: { timeMs: START, onChange } }));
  const slider = screen.getByRole('slider');
  vi.spyOn(slider, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 100, 120));
  // 38 of 100 is late in the second bucket (20 to 40).
  fireEvent.pointerDown(slider, { button: 0, clientX: 38 });
  expect(onChange).toHaveBeenLastCalledWith(START + 15 * MINUTE);
  const guide = document.querySelector<HTMLElement>('[data-ov-part="guide"]')!;
  expect([guide.style.getPropertyValue('--_at'), guide.style.getPropertyValue('--_width')]).toEqual(['0', '0.2']);
});

it('says that there is no data when no bucket has a value', () => {
  render(chart({ series: [{ ...restarts[0], points: [at(0, null)] }] }));
  expect(screen.getByText('No data')).toBeTruthy();
  expect(boxes('bar')).toEqual([]);
});

it.each(Object.entries(examples))('has no accessibility violation in %s', async (_, Example) => {
  const { container } = render(<Example />);
  const { violations } = await axe.run(container, { rules: { 'color-contrast': { enabled: false } } });
  expect(violations).toEqual([]);
});
