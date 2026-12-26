import { act, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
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
  fireEvent.click(screen.getByRole('button', { name: '2 more' }));
  const button = screen.getByRole('button', { name: 'Incident' });
  fireEvent.click(button);
  expect(onSelect).toHaveBeenCalledWith('b');
  view.rerender(draw('b'));
  expect(screen.getByRole('button', { pressed: true })).toBe(button);
  expect(screen.getByRole('button', { name: 'Rollout' })).toBeTruthy();
  expect(document.querySelector('[data-ov-part="annotations"] line')?.getAttribute('x1')).toBe('300');
  expect(screen.getByRole('button', { name: 'Rollout' }).hasAttribute('data-ov-hidden')).toBe(true);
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
  expect(document.querySelectorAll('[data-ov-part="annotations"] line')).toHaveLength(32);
  for (const bad of [[...good, point], [point, point], [{ ...point, id: ' ' }], [{ ...point, startMs: NaN }], [{ ...point, endMs: Infinity }], [{ ...point, endMs: 130 }], [{ ...point, endMs: 99 }]]) {
    view.rerender(draw(bad));
    expect(screen.getByText(/Events are not shown/)).toBeTruthy();
    expect(screen.queryByRole('button')).toBeNull();
    expect(screen.getByRole('img')).toBeTruthy();
  }
});

it('keeps the labels of many events to the latest three and the chosen one, with the others behind a button', () => {
  const many = Array.from({ length: 6 }, (_, i) => ({ ...point, id: String(i), startMs: 110 + i, label: `Event ${String(i)}` })).reverse();
  const onSelect = vi.fn();
  const draw = (count: number, selectedId: string | null = null) => chart({ annotations: { items: many.slice(-count), selectedId, onSelect } });
  const names = () => screen.getAllByRole('button').map(button => button.textContent);
  const view = render(draw(4));
  expect(names()).toEqual(['Event 3', 'Event 2', 'Event 1', 'Event 0']);

  view.rerender(draw(6));
  expect(names()).toEqual(['Event 5', 'Event 4', 'Event 3', '3 more']);
  // Every line is drawn: only the words are folded.
  expect(document.querySelectorAll('[data-ov-part="annotations"] line')).toHaveLength(6);
  view.rerender(draw(6, '0'));
  expect(names()).toEqual(['Event 5', 'Event 4', 'Event 3', 'Event 0', '2 more']);

  const more = screen.getByRole('button', { name: '2 more', expanded: false });
  fireEvent.click(more);
  expect(names()).toEqual(['Event 5', 'Event 4', 'Event 3', 'Event 2', 'Event 1', 'Event 0', 'Show fewer']);
  expect(more.getAttribute('aria-expanded')).toBe('true');
  expect(onSelect).not.toHaveBeenCalled();
  // New data leaves the set open.
  view.rerender(draw(5));
  expect(names()).toHaveLength(6);

  // The label that was pressed last stays when it is let go, and with it the focus.
  view.rerender(draw(6, '0'));
  fireEvent.click(more);
  const old = screen.getByRole('button', { name: 'Event 0' });
  old.focus();
  fireEvent.click(old);
  view.rerender(draw(6));
  expect(names()).toEqual(['Event 5', 'Event 4', 'Event 3', 'Event 0', '2 more']);
  expect(document.activeElement).toBe(old);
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
});

it('keeps input, focus and the plot gutter when the inspected time is withdrawn or not chosen yet', () => {
  const onChange = vi.fn();
  const draw = (timeMs: number | null, readings = stops) => chart({ inspection: { summary: 'Queue', stops: readings, timeMs, onChange } });
  const view = render(draw(130));
  const slider = screen.getByRole('slider');
  slider.focus();
  view.rerender(draw(130, [stops[0]!, stops[2]!]));
  expect(document.activeElement).toBe(slider);
  expect(slider.getAttribute('aria-valuetext')).toBe('No reading selected');
  expect(document.querySelector('[data-ov-part="guide"]')).toBeNull();
  // The first arrow restores the nearest reading and does not skip it.
  fireEvent.keyDown(slider, { key: 'ArrowRight' });
  expect(onChange).toHaveBeenLastCalledWith(100);
  view.rerender(draw(null));
  fireEvent.keyDown(slider, { key: 'ArrowLeft' });
  expect(onChange).toHaveBeenLastCalledWith(200);
  expect(slider.closest('[data-ov-inspection]')).not.toBeNull();
});

it('prints the reading outside the plot', () => {
  render(chart({ inspection: { summary: 'Queue', stops, timeMs: 100, onChange: vi.fn() } }));
  const reading = screen.getByText('Zero');
  expect(reading.closest('[data-ov-part="plot"]')).toBeNull();
});

it('keeps the room of the tallest reading at every instant, and takes the main button only', () => {
  const onChange = vi.fn();
  const texts = [{ timeMs: 100, text: 'A long reading on one line' }, { timeMs: 130, text: 'One\nTwo' }, { timeMs: 200, text: 'Three\nFour' }];
  const draw = (timeMs: number | null) => chart({ inspection: { summary: 'Queue', stops: texts, timeMs, onChange } });
  const view = render(draw(100));
  const room = () => document.querySelector('[data-ov-part="reading"] [data-ov-room]')?.textContent;
  expect(room()).toBe('Three\nFour');
  view.rerender(draw(null));
  expect(room()).toBe('Three\nFour');
  expect(document.querySelector('[data-ov-part="reading"]')?.children).toHaveLength(1);
  fireEvent.pointerDown(screen.getByRole('slider'), { button: 2, clientX: 5 });
  expect(onChange).not.toHaveBeenCalled();
});

it('paints events over the guide and gives each of three simultaneous events its own dashes', () => {
  const three = ['x', 'y', 'z'].map(id => ({ ...point, id, label: id }));
  render(chart({ annotations: { items: three, selectedId: null, onSelect: vi.fn() }, inspection: { summary: 'Queue', stops, timeMs: 130, onChange: vi.fn() } }));
  const layer = document.querySelector('[data-ov-part="annotations"]')!;
  expect(screen.getByRole('slider').compareDocumentPosition(layer) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(new Set([...layer.querySelectorAll('line')].map(line => line.getAttribute('stroke-dashoffset'))).size).toBe(3);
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
  fireEvent.pointerLeave(slider, { pointerType: 'touch' });
  expect(onChange).toHaveBeenCalledExactlyOnceWith(200);
});

it('selects on a tap but not on the press that may start a scroll, and lets a hovered time go with the pointer', () => {
  const onChange = vi.fn();
  render(chart({ inspection: { summary: 'Queue', stops, timeMs: 100, onChange } }));
  const slider = screen.getByRole('slider');
  vi.spyOn(slider, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 100, 120));
  const frame = vi.spyOn(window, 'requestAnimationFrame');
  fireEvent.pointerDown(slider, { clientX: 98, clientY: 90, pointerType: 'touch' });
  fireEvent.pointerMove(slider, { clientX: 96, clientY: 80, pointerType: 'touch' });
  expect(frame).not.toHaveBeenCalled();
  frame.mockRestore();
  fireEvent.pointerCancel(slider, { pointerType: 'touch' });
  fireEvent.pointerLeave(slider, { pointerType: 'touch' });
  expect(onChange).not.toHaveBeenCalled();
  fireEvent.pointerMove(slider, { clientX: 98, pointerType: 'mouse' });
  fireEvent.pointerLeave(slider, { clientX: 120, pointerType: 'mouse' });
  expect(onChange).toHaveBeenCalledExactlyOnceWith(null);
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
  for (const [init, time] of [
    [{ key: 'ArrowLeft' }, 719], [{ key: 'ArrowRight', shiftKey: true }, 730], [{ key: 'ArrowDown', shiftKey: true }, 710],
    [{ key: 'PageUp' }, 864], [{ key: 'PageDown' }, 576],
  ] as const) {
    fireEvent.keyDown(screen.getByRole('slider'), init);
    expect(onChange).toHaveBeenLastCalledWith(time);
  }

  view.rerender(draw([]));
  expect(screen.queryByRole('slider')).toBeNull();
  expect(screen.queryByText(/Readings are not shown/)).toBeNull();
  for (const invalid of [all.toReversed(), [...all, { timeMs: Infinity, text: 'Outside' }], [...all, all[0]!], [{ timeMs: 0, text: ' ' }]]) {
    view.rerender(draw(invalid));
    expect(screen.queryByRole('slider')).toBeNull();
    expect(screen.queryByText('Stop 720')).toBeNull();
    expect(screen.getByText(/Readings are not shown/)).toBeTruthy();
    expect(screen.getByRole('img')).toBeTruthy();
  }
});

it('reads every instant from the series when only the time is shared, in the words of the table, and keeps the summary of the values', () => {
  const at = (minute: number) => Date.UTC(2026, 11, 14, 11, minute);
  const two = [
    { id: 'in', label: 'In', tone: 'blue', points: [{ timeMs: at(0), value: 0 }, { timeMs: at(1), value: null }, { timeMs: at(2), value: 4 }] },
    { id: 'out', label: 'Out', tone: 'cyan', points: [{ timeMs: at(0), value: 7 }, { timeMs: at(1), value: 8 }] },
  ] as const;
  const onChange = vi.fn();
  const draw = (timeMs: number | null) => chart({ series: two, range: undefined, zone: 'utc', format: (value) => `${String(value)} MB`, inspection: { timeMs, onChange } });
  const view = render(draw(null));
  expect(screen.getByRole('img', { name: 'Work: In latest 4 MB, lowest 0 MB, highest 4 MB; Out latest 8 MB, lowest 7 MB, highest 8 MB' })).toBeTruthy();
  expect(document.querySelector('[data-ov-part="column"]')).toBeNull();
  const texts = [0, 1, 2].map((minute) => {
    view.rerender(draw(at(minute)));
    return screen.getByRole('slider').getAttribute('aria-valuetext');
  });
  // A zero, a gap that is reported and an instant one series has no sample at are three things.
  expect(texts).toEqual(['Dec 14, 11:00 · In 0 MB · Out 7 MB', 'Dec 14, 11:01 · In no data · Out 8 MB', 'Dec 14, 11:02 · In 4 MB']);
  fireEvent.keyDown(screen.getByRole('slider'), { key: 'Home' });
  expect(onChange).toHaveBeenLastCalledWith(at(0));
});

/** Two linked charts whose time the test holds, as a page does. */
function Pair() {
  const [timeMs, onChange] = useState<number | null>(null);
  return <>{chart({ inspection: { stops, timeMs, onChange } })}{chart({ inspection: { stops, timeMs, onChange } })}<button type="button">Elsewhere</button></>;
}

describe('a time that is held', () => {
  const sliders = () => screen.getAllByRole('slider');
  const said = () => sliders().map((slider) => slider.getAttribute('aria-valuetext'));
  const none = 'No reading selected';
  const move = (slider: HTMLElement, clientX: number, init = {}) => {
    fireEvent.pointerMove(slider, { clientX, pointerType: 'mouse', ...init });
    act(() => {
      vi.runAllTimers(); 
    });
  };

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['requestAnimationFrame', 'cancelAnimationFrame'] });
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 100, 120));
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('stays where it was clicked while the pointer crosses the charts, and follows it again once the focus is elsewhere', () => {
    render(<Pair />);
    const [first, second] = sliders();
    fireEvent.pointerDown(first!, { button: 0, buttons: 1, clientX: 30, pointerType: 'mouse' });
    expect(said()).toEqual(['Missing', 'Missing']);
    move(first!, 100);
    move(second!, 0);
    fireEvent.pointerLeave(second!, { pointerType: 'mouse' });
    expect(said()).toEqual(['Missing', 'Missing']);
    // A drag moves it all the same.
    move(first!, 100, { buttons: 1 });
    expect(said()).toEqual(['Reported', 'Reported']);
    screen.getByRole('button', { name: 'Elsewhere' }).focus();
    move(second!, 0);
    expect(said()).toEqual(['Zero', 'Zero']);
    fireEvent.pointerLeave(second!, { pointerType: 'mouse' });
    expect(said()).toEqual([none, none]);
  });

  it('is let go with Escape, which is left alone when there is nothing to let go', () => {
    render(<Pair />);
    const [first] = sliders();
    first!.focus();
    expect(fireEvent.keyDown(first!, { key: 'Escape' })).toBe(true);
    fireEvent.keyDown(first!, { key: 'Home' });
    move(first!, 100);
    expect(said()).toEqual(['Zero', 'Zero']);
    expect(fireEvent.keyDown(first!, { key: 'Escape' })).toBe(false);
    expect(said()).toEqual([none, none]);
    move(first!, 100);
    expect(said()).toEqual(['Reported', 'Reported']);
  });

  it('does not start a text selection, and follows a move that came before the last one was drawn', () => {
    const onChange = vi.fn();
    const draw = (timeMs: number) => chart({ inspection: { stops, timeMs, onChange } });
    const view = render(draw(100));
    const [slider] = sliders();
    expect(fireEvent.pointerDown(slider!, { button: 0, clientX: 0, pointerType: 'mouse' })).toBe(false);
    slider!.blur();
    fireEvent.pointerMove(slider!, { clientX: 98, pointerType: 'mouse' });
    view.rerender(draw(130));
    act(() => {
      vi.runAllTimers(); 
    });
    expect(onChange).toHaveBeenLastCalledWith(200);
  });
});

it('words only the readings it shows, and keeps the row of the reading when the data goes', () => {
  const format = vi.fn(String);
  const many = [{ ...series[0], points: Array.from({ length: 20_000 }, (_, i) => ({ timeMs: i, value: i })) }];
  const inspection = { timeMs: null, onChange: vi.fn() };
  const view = render(chart({ series: many, range: undefined, format, inspection }));
  expect(format.mock.calls.length).toBeLessThan(1000);
  view.rerender(chart({ series: [{ ...series[0], points: [] }], inspection }));
  expect(document.querySelector('[data-ov-part="reading"]')).not.toBeNull();
});

it('prints a threshold at the top of the axis under its line, clear of the reading', () => {
  render(chart({ max: 100, thresholds: [{ value: 100, label: 'Limit 100' }, { value: 50, label: 'Half' }] }));
  const under = (name: string) => screen.getAllByText(name).find((node) => node.dataset.ovPart === 'threshold-label')?.hasAttribute('data-ov-under');
  expect([under('Limit 100'), under('Half')]).toEqual([true, false]);
});

it('leaves no line of a series that has gone when two had one id, and prints whole milliseconds', () => {
  const one = { ...series[0], points: [{ timeMs: 100.45654, value: 1 }, { timeMs: 200, value: 2 }] };
  const inspection = { timeMs: 100.45654, onChange: vi.fn() };
  const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
  const view = render(chart({ zone: 'utc', series: [one, one, { ...one, id: 'b' }], inspection }));
  expect(screen.getByRole('slider').getAttribute('aria-valuetext')).toMatch(/^Jan 1, 00:00:00\.100 · /);
  view.rerender(chart({ series: [{ ...one, id: 'b' }], inspection }));
  expect(document.querySelectorAll('[data-ov-part="line"]')).toHaveLength(1);
  expect(error).not.toHaveBeenCalled();
  error.mockRestore();
});
