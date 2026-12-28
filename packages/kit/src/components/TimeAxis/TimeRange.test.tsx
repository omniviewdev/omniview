import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { TimeRange, type TimeRangeProps } from './TimeRange';

const SECOND = 1_000_000n;
const HOUR = 3_600n * SECOND;
const DAY = 24n * HOUR;
const FROM = BigInt(Date.UTC(2026, 10, 1)) * 1000n;
const TO = FROM + 10n * DAY;
const WIDTH = 1000;
const text = (count: bigint) => count.toString();
const xOf = (count: bigint) => Number(((count - FROM) * BigInt(WIDTH)) / (TO - FROM));
const span = (from: bigint, to: bigint) => ({ from: text(from), to: text(to) });

const base = (over: Partial<TimeRangeProps> = {}): TimeRangeProps => ({
  label: 'History range',
  range: span(FROM, TO),
  bands: [{ kind: 'observed', span: span(FROM, TO) }],
  bucketMinutes: 60,
  window: span(FROM + 2n * DAY, FROM + 4n * DAY),
  now: text(TO),
  zone: 'utc',
  timeZone: 'UTC',
  onWindowCommit: () => undefined,
  ...over,
});

const start = () => screen.getByRole('slider', { name: 'Window start' });
const end = () => screen.getByRole('slider', { name: 'Window end' });
const scrub = () => document.querySelector<HTMLElement>('[data-ov-part="scrub"]')!;
const pointer = { button: 0, pointerId: 1, isPrimary: true, clientY: 50 };
const tick = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

beforeEach(() => {
  vi.useFakeTimers();
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
    x: 0,
    y: 0,
    left: 0,
    top: 0,
    right: WIDTH,
    bottom: 90,
    width: WIDTH,
    height: 90,
    toJSON: () => ({}),
  });
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('TimeRange', () => {
  it('has two grips, each its own Tab stop, and says the window in words with its zone', () => {
    render(<TimeRange {...base()} />);
    expect(screen.getAllByRole('slider').map((grip) => grip.getAttribute('aria-label'))).toEqual([
      'Window start',
      'Window end',
    ]);
    expect(screen.getAllByRole('slider').every((grip) => grip.tabIndex === 0)).toBe(true);
    expect(screen.getByText('Window')).toBeTruthy();
    expect(screen.getByText('Nov 3 to Nov 4 · 2 days · UTC')).toBeTruthy();
    expect(screen.getByRole('group', { name: 'History range' })).toBeTruthy();
  });

  it('moves the focused grip by a bucket and reads the window once it settles', () => {
    const onWindowCommit = vi.fn();
    render(<TimeRange {...base({ onWindowCommit })} />);
    fireEvent.keyDown(start(), { key: 'ArrowLeft' });
    fireEvent.keyDown(start(), { key: 'ArrowLeft' });
    expect(onWindowCommit).not.toHaveBeenCalled();
    tick(300);
    expect(onWindowCommit.mock.calls).toEqual([
      [span(FROM + 2n * DAY - 2n * HOUR, FROM + 4n * DAY)],
    ]);
    fireEvent.keyDown(end(), { key: 'PageUp' });
    tick(300);
    expect(onWindowCommit).toHaveBeenLastCalledWith(span(FROM + 2n * DAY, FROM + 5n * DAY));
  });

  it('never lets one grip pass the other, and keeps the window at least one step wide', () => {
    const onWindowCommit = vi.fn();
    render(
      <TimeRange
        {...base({ window: span(FROM + 2n * DAY, FROM + 2n * DAY + HOUR), onWindowCommit })}
      />,
    );
    fireEvent.keyDown(start(), { key: 'ArrowRight' });
    fireEvent.keyDown(end(), { key: 'ArrowLeft' });
    fireEvent.keyDown(start(), { key: 'End' });
    tick(300);
    expect(onWindowCommit).not.toHaveBeenCalled();
  });

  it('widens by one step each side on Alt with Up and narrows on Alt with Down, never below one step', () => {
    const onWindowCommit = vi.fn();
    const view = render(<TimeRange {...base({ onWindowCommit })} />);
    fireEvent.keyDown(start(), { key: 'ArrowUp', altKey: true });
    tick(300);
    expect(onWindowCommit).toHaveBeenLastCalledWith(
      span(FROM + 2n * DAY - HOUR, FROM + 4n * DAY + HOUR),
    );
    fireEvent.keyDown(end(), { key: 'ArrowDown', altKey: true });
    tick(300);
    expect(onWindowCommit).toHaveBeenLastCalledWith(
      span(FROM + 2n * DAY + HOUR, FROM + 4n * DAY - HOUR),
    );
    view.unmount();
    onWindowCommit.mockClear();
    render(
      <TimeRange
        {...base({ window: span(FROM + 2n * DAY, FROM + 2n * DAY + 2n * HOUR), onWindowCommit })}
      />,
    );
    fireEvent.keyDown(start(), { key: 'ArrowDown', altKey: true });
    tick(300);
    expect(onWindowCommit).not.toHaveBeenCalled();
  });

  it('takes the whole window by a press between the grips, keeping its length, and reads it on release', () => {
    const onWindowCommit = vi.fn();
    render(<TimeRange {...base({ onWindowCommit })} />);
    fireEvent.pointerDown(scrub(), { ...pointer, clientX: xOf(FROM + 3n * DAY) });
    fireEvent.pointerMove(scrub(), { ...pointer, clientX: xOf(FROM + 4n * DAY) });
    expect(onWindowCommit).not.toHaveBeenCalled();
    fireEvent.pointerUp(scrub(), { ...pointer, clientX: xOf(FROM + 4n * DAY) });
    expect(onWindowCommit.mock.calls).toEqual([[span(FROM + 3n * DAY, FROM + 5n * DAY)]]);
  });

  it('brings the nearer grip to a press outside the window', () => {
    const onWindowCommit = vi.fn();
    render(<TimeRange {...base({ onWindowCommit })} />);
    fireEvent.pointerDown(scrub(), { ...pointer, clientX: xOf(FROM + 8n * DAY) });
    fireEvent.pointerUp(scrub(), { ...pointer, clientX: xOf(FROM + 8n * DAY) });
    expect(onWindowCommit.mock.calls).toEqual([[span(FROM + 2n * DAY, FROM + 8n * DAY)]]);
  });

  it('drops a preview on Escape without reading, and tells the caller', () => {
    const onWindowCommit = vi.fn();
    const onWindowPreview = vi.fn();
    render(<TimeRange {...base({ onWindowCommit, onWindowPreview })} />);
    fireEvent.keyDown(end(), { key: 'ArrowRight' });
    expect(onWindowPreview).toHaveBeenLastCalledWith(span(FROM + 2n * DAY, FROM + 4n * DAY + HOUR));
    fireEvent.keyDown(end(), { key: 'Escape' });
    expect(onWindowPreview).toHaveBeenLastCalledWith(undefined);
    tick(1000);
    expect(onWindowCommit).not.toHaveBeenCalled();
  });

  it('takes the caller’s word for the readout, and says when a read is under way', () => {
    render(<TimeRange {...base({ title: 'Whole life', busy: true })} />);
    expect(screen.getByText('Whole life')).toBeTruthy();
    expect(
      within(screen.getByRole('group', { name: 'History range' })).getByText('Reading…'),
    ).toBeTruthy();
  });
});
