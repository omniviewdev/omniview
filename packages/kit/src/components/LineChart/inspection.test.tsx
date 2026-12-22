import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { LineChart, type LineChartProps } from './LineChart';

const series = [{ id: 'a', label: 'Queue', tone: 'blue', points: [{ timeMs: 100, value: 1 }, { timeMs: 130, value: null }, { timeMs: 200, value: 2 }] }] as const;
const range = { startMs: 100, endMs: 200 };
const chart = (props: Partial<LineChartProps>) => <LineChart label="Work" series={series} range={range} {...props} />;
const point = { id: 'a', startMs: 130, label: 'Rollout', tone: 'info' } as const;
const items = [
  { ...point, id: 'before', startMs: 75, endMs: 100, label: 'Previous' },
  { ...point, id: 'left', startMs: 80, endMs: 120, label: 'Upgrade' },
  point, { ...point, id: 'b', label: 'Incident' },
  { ...point, id: 'right', startMs: 180, endMs: 250, label: 'Repair' },
  { ...point, id: 'end', startMs: 200, label: 'Final' },
];

it('clips crossing intervals to the actual plot and keeps coincident events independently selectable', () => {
  const onSelect = vi.fn();
  const draw = (selectedId: string | null) => chart({ annotations: { items, selectedId, onSelect } });
  const view = render(draw(null));
  expect(screen.queryByText('Previous')).toBeNull();
  const bands = () => [...document.querySelectorAll('[data-ov-part="annotations"] rect')].map(rect => [rect.getAttribute('x'), rect.getAttribute('width')]);
  expect(bands()).toEqual([['0', '200'], ['800', '200']]);
  const button = screen.getByRole('button', { name: 'Incident' });
  fireEvent.click(button);
  expect(onSelect).toHaveBeenCalledWith('b');
  view.rerender(draw('b'));
  expect(screen.getByRole('button', { pressed: true })).toBe(button);
  expect(screen.getByRole('button', { name: 'Rollout' })).toBeTruthy();
  expect(document.querySelector('[data-ov-part="annotations"] line')?.getAttribute('x1')).toBe('300');
  fireEvent.click(button);
  expect(onSelect).toHaveBeenLastCalledWith(null);
  view.rerender(draw('withdrawn'));
  expect(bands()).toHaveLength(2);
  expect(screen.queryByRole('button', { pressed: true })).toBeNull();
});

it('accepts exactly 32 marks, rejecting overflow and malformed sets without losing the chart', () => {
  const good = Array.from({ length: 32 }, (_, i) => ({ ...point, id: String(i) }));
  const draw = (marks: NonNullable<LineChartProps['annotations']>['items']) => chart({ annotations: { items: marks, selectedId: null, onSelect: vi.fn() } });
  const view = render(draw(good));
  expect(screen.getAllByRole('button')).toHaveLength(32);
  for (const bad of [[...good, point], [point, point], [{ ...point, id: ' ' }], [{ ...point, startMs: NaN }], [{ ...point, endMs: Infinity }], [{ ...point, endMs: 130 }], [{ ...point, endMs: 99 }]]) {
    view.rerender(draw(bad));
    expect(screen.getByText(/annotations/i)).toBeTruthy();
    expect(screen.queryByRole('button')).toBeNull();
    expect(screen.getByRole('img')).toBeTruthy();
  }
});

const stops = [{ timeMs: 100, text: 'Zero' }, { timeMs: 130, text: 'Missing' }, { timeMs: 200, text: 'Reported' }];
it('uses controlled, unsampled readings and no derived summary; navigation keeps the static drawing', () => {
  const onChange = vi.fn();
  const format = vi.fn(String);
  const draw = (timeMs: number) => chart({ format, inspection: { summary: 'Partial coverage', stops, timeMs, onChange } });
  const view = render(draw(100));
  const slider = screen.getByRole('slider');
  expect(slider.closest('[role="img"]')).toBeNull();
  expect(screen.getByRole('img', { name: 'Work: Partial coverage' })).toBeTruthy();
  expect(document.querySelector('[data-ov-part="column"]')).toBeNull();
  format.mockClear();
  fireEvent.keyDown(slider, { key: 'ArrowRight' });
  expect(onChange).toHaveBeenLastCalledWith(130);
  expect(slider.getAttribute('aria-valuetext')).toBe('Zero');
  view.rerender(draw(130));
  expect(slider.getAttribute('aria-valuetext')).toBe('Missing');
  expect(format).not.toHaveBeenCalled();
  fireEvent.keyDown(slider, { key: 'End' });
  expect(onChange).toHaveBeenLastCalledWith(200);
  fireEvent.keyDown(slider, { key: 'Home' });
  expect(onChange).toHaveBeenLastCalledWith(100);
  view.rerender(draw(132));
  expect(screen.queryByText('Missing')).toBeNull();
});

it('keeps threshold context, preserves shortcuts and commits the last touch before pointer leave', () => {
  const onChange = vi.fn();
  render(chart({ thresholds: [{ label: 'Budget 10', value: 10 }], inspection: { summary: 'Queue', stops, timeMs: 100, onChange } }));
  expect(screen.getByRole('img', { name: 'Work: Queue; Budget 10' })).toBeTruthy();
  const slider = screen.getByRole('slider');
  fireEvent.keyDown(slider, { key: 'End', metaKey: true });
  fireEvent.keyDown(slider, { key: 'ArrowRight', isComposing: true });
  expect(onChange).not.toHaveBeenCalled();
  vi.spyOn(slider, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 100, 120));
  fireEvent.pointerMove(slider, { clientX: 30, pointerType: 'touch' });
  fireEvent.pointerUp(slider, { clientX: 98, pointerType: 'touch' });
  fireEvent.pointerLeave(slider);
  expect(onChange).toHaveBeenCalledExactlyOnceWith(200);
});

it('cancels queued work on a linked endpoint key and on withdrawal', () => {
  const onChange = vi.fn();
  const props = { inspection: { summary: 'Queue', stops, timeMs: 100, onChange } };
  const cancel = vi.spyOn(window, 'cancelAnimationFrame');
  try {
    const view = render(<>{chart(props)}{chart(props)}</>);
    const [first, second] = screen.getAllByRole('slider');
    fireEvent.pointerMove(first!, { clientX: 90 });
    fireEvent.pointerMove(first!, { clientX: 100 });
    fireEvent.keyDown(second!, { key: 'Home' });
    expect(cancel).toHaveBeenCalledTimes(1);
    expect(onChange).not.toHaveBeenCalled();
    fireEvent.pointerMove(first!, { clientX: 80 });
    view.unmount();
    expect(cancel).toHaveBeenCalledTimes(2);
  } finally {
    cancel.mockRestore();
  }
});

it('keeps stops beyond the tip sampling limit and ignores stale or unordered readings', () => {
  const onChange = vi.fn();
  const all = Array.from({ length: 1440 }, (_, i) => ({ timeMs: i, text: `Stop ${String(i)}` }));
  const draw = (readings: typeof all) => chart({ range: { startMs: 0, endMs: 1439 }, inspection: { summary: 'History', stops: readings, timeMs: 720, onChange } });
  const view = render(draw(all));
  fireEvent.keyDown(screen.getByRole('slider'), { key: 'ArrowLeft' });
  expect(onChange).toHaveBeenCalledWith(719);
  for (const invalid of [[], all.slice(0, 1), all.toReversed(), [...all, { timeMs: Infinity, text: 'Outside' }], [...all, all[0]!]]) {
    view.rerender(draw(invalid));
    expect(screen.queryByRole('slider')).toBeNull();
    expect(screen.queryByText('Stop 720')).toBeNull();
  }
});
