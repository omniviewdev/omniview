import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { TimeAxis, type TimeAxisProps } from './TimeAxis';

const SECOND = 1_000_000n;
const HOUR = 3_600n * SECOND;
const DAY = 24n * HOUR;
const FROM = BigInt(Date.UTC(2026, 10, 1)) * 1000n;
const TO = FROM + 10n * DAY;
const text = (count: bigint) => count.toString();
const WIDTH = 1000;
/** The pixel of an instant on a 1000 px strip over the test range. */
const xOf = (count: bigint) => Number(((count - FROM) * BigInt(WIDTH)) / (TO - FROM));

const observed = (from: bigint, to: bigint) => ({
  kind: 'observed' as const,
  span: { from: text(from), to: text(to) },
});
const gap = (from: bigint, to: bigint, reason: string) => ({
  kind: 'not-observed' as const,
  span: { from: text(from), to: text(to) },
  reason,
});
const BANDS = [
  observed(FROM, FROM + 4n * DAY),
  gap(FROM + 4n * DAY, FROM + 6n * DAY, 'closed'),
  observed(FROM + 6n * DAY, TO),
];
const ALL = [observed(FROM, TO)];
/** Halfway through the gap, on a whole pixel of the 1000 px strip. */
const IN_GAP = FROM + (11n * DAY) / 2n;

const base = (over: Partial<TimeAxisProps> = {}): TimeAxisProps => ({
  label: 'Time axis',
  range: { from: text(FROM), to: text(TO) },
  bands: BANDS,
  bucketMinutes: 60,
  value: text(FROM + 5n * DAY),
  now: text(TO),
  zone: 'utc',
  timeZone: 'UTC',
  onCommit: () => undefined,
  ...over,
});

const slider = () => screen.getByRole('slider');
const scrub = () => document.querySelector<HTMLElement>('[data-ov-part="scrub"]')!;
const pointer = { button: 0, pointerId: 1, isPrimary: true, clientY: 50 };
const press = (target: Element, at: bigint) =>
  fireEvent.pointerDown(target, { ...pointer, clientX: xOf(at) });
const move = (at: bigint) => fireEvent.pointerMove(scrub(), { ...pointer, clientX: xOf(at) });
const release = (at: bigint) => fireEvent.pointerUp(scrub(), { ...pointer, clientX: xOf(at) });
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

describe('TimeAxis: when a scrub is read', () => {
  it('previews every key at once and reads once, after 300 ms without another key', () => {
    const onCommit = vi.fn();
    const onPreview = vi.fn();
    render(<TimeAxis {...base({ onCommit, onPreview, bands: ALL })} />);
    for (let presses = 0; presses < 3; presses += 1) {
      fireEvent.keyDown(slider(), { key: 'ArrowRight' });
    }

    expect(onPreview).toHaveBeenCalledTimes(3);
    expect(onCommit).not.toHaveBeenCalled();
    expect(slider().getAttribute('aria-valuetext')).toContain('Nov 6, 03:00:00');
    tick(299);
    expect(onCommit).not.toHaveBeenCalled();
    tick(1);
    expect(onCommit.mock.calls).toEqual([
      ['value', text(FROM + 5n * DAY + 3n * HOUR), { state: 'observed' }],
    ]);
  });

  it('reads at once on Enter, and drops the preview on Escape without reading', () => {
    const onCommit = vi.fn();
    const onPreview = vi.fn();
    render(<TimeAxis {...base({ onCommit, onPreview, bands: ALL })} />);
    fireEvent.keyDown(slider(), { key: 'ArrowLeft' });
    fireEvent.keyDown(slider(), { key: 'Enter' });
    expect(onCommit.mock.calls).toEqual([
      ['value', text(FROM + 5n * DAY - HOUR), { state: 'observed' }],
    ]);
    onCommit.mockClear();
    fireEvent.keyDown(slider(), { key: 'ArrowLeft' });
    fireEvent.keyDown(slider(), { key: 'Escape' });
    expect(onPreview).toHaveBeenLastCalledWith(undefined, 'value', undefined);
    tick(1000);
    expect(onCommit).not.toHaveBeenCalled();
  });

  it('reads a pointer on release, never on a move, and after 300 ms while it is held and still', () => {
    const onCommit = vi.fn();
    render(<TimeAxis {...base({ onCommit })} />);
    press(scrub(), FROM + 7n * DAY);
    for (const day of [71n, 72n, 73n, 74n, 75n]) {
      move(FROM + (day * DAY) / 10n);
    }

    expect(onCommit).not.toHaveBeenCalled();
    tick(300);
    expect(onCommit.mock.calls).toEqual([
      ['value', text(FROM + (75n * DAY) / 10n), { state: 'observed' }],
    ]);
    // Released where it was already read: nothing more is read.
    release(FROM + (75n * DAY) / 10n);
    tick(1000);
    expect(onCommit).toHaveBeenCalledTimes(1);
  });

  it('reads the release of a drag once, and reads nothing for a press on the handle that goes nowhere', () => {
    const onCommit = vi.fn();
    render(<TimeAxis {...base({ onCommit })} />);
    press(slider(), FROM + 5n * DAY);
    release(FROM + 5n * DAY);
    expect(onCommit).not.toHaveBeenCalled();
    press(slider(), FROM + 5n * DAY);
    move(FROM + 8n * DAY);
    release(FROM + 8n * DAY);
    expect(onCommit.mock.calls).toEqual([['value', text(FROM + 8n * DAY), { state: 'observed' }]]);
  });

  it('reads nothing late after it is taken away', () => {
    const onCommit = vi.fn();
    const { unmount } = render(<TimeAxis {...base({ onCommit })} />);
    fireEvent.keyDown(slider(), { key: 'ArrowRight' });
    unmount();
    tick(1000);
    expect(onCommit).not.toHaveBeenCalled();
  });
});

describe('TimeAxis: the keyboard model', () => {
  const read = (
    key: string,
    modifiers: Partial<KeyboardEventInit> = {},
    over: Partial<TimeAxisProps> = {},
  ) => {
    const onCommit = vi.fn();
    const view = render(<TimeAxis {...base({ onCommit, ...over })} />);
    fireEvent.keyDown(slider(), { key, ...modifiers });
    tick(300);
    view.unmount();
    return onCommit.mock.calls[0]?.[1] as string | undefined;
  };

  it('moves one bucket with the arrows, ten with Shift, and a day with the Page keys (Page Up goes later)', () => {
    const middle = FROM + 5n * DAY;
    expect(read('ArrowRight')).toBe(text(middle + HOUR));
    expect(read('ArrowLeft', { shiftKey: true })).toBe(text(middle - 10n * HOUR));
    expect(read('PageUp')).toBe(text(middle + DAY));
    expect(read('PageDown')).toBe(text(middle - DAY));
  });

  it('goes to the start of the record on Home (where the before-start band ends) and to now on End', () => {
    const before = {
      kind: 'before-start' as const,
      span: { from: text(FROM), to: text(FROM + DAY) },
    };
    expect(read('Home', {}, { bands: [before, observed(FROM + DAY, TO)] })).toBe(text(FROM + DAY));
    expect(read('End')).toBe(text(TO));
  });

  it('jumps to the previous or next change with Alt and the arrows, from the caller’s own answer', () => {
    const changeAt = vi.fn((from: string, direction: 'previous' | 'next') =>
      direction === 'next' ? text(BigInt(from) + 17n * HOUR) : text(BigInt(from) - 31n * HOUR),
    );
    expect(read('ArrowLeft', { altKey: true }, { changeAt })).toBe(
      text(FROM + 5n * DAY - 31n * HOUR),
    );
    expect(read('ArrowRight', { altKey: true }, { changeAt })).toBe(
      text(FROM + 5n * DAY + 17n * HOUR),
    );
    expect(changeAt).toHaveBeenCalledWith(text(FROM + 5n * DAY), 'previous');
  });

  it('stops at the ends of the range', () => {
    expect(read('ArrowLeft', { shiftKey: true }, { value: text(FROM + 3n * HOUR) })).toBe(
      text(FROM),
    );
    expect(read('ArrowRight', {}, { value: text(TO) })).toBeUndefined();
    expect(read('PageDown', {}, { value: text(FROM) })).toBeUndefined();
  });

  it('leaves a chord with Control or Command and every other key to the browser', () => {
    expect(read('ArrowRight', { ctrlKey: true })).toBeUndefined();
    expect(read('Home', { metaKey: true })).toBeUndefined();
    expect(read('a')).toBeUndefined();
  });

  it('keeps counts past 2^53 to the microsecond', () => {
    const from = 2n ** 55n;
    const to = from + 10n * DAY;
    const odd = from + 5n * DAY + 7n;
    const onCommit = vi.fn();
    render(
      <TimeAxis
        {...base({
          range: { from: text(from), to: text(to) },
          bands: undefined,
          value: text(odd),
          now: text(to),
          onCommit,
        })}
      />,
    );
    fireEvent.keyDown(slider(), { key: 'ArrowRight' });
    tick(300);
    expect(onCommit.mock.calls[0]?.[1]).toBe(text(odd + HOUR));
    expect(BigInt(text(odd + HOUR)) - odd).toBe(HOUR);
  });
});

describe('TimeAxis: clamping and where a handle may rest', () => {
  it('keeps a pointer that is dragged past either end of the strip at that end', () => {
    const onCommit = vi.fn();
    render(<TimeAxis {...base({ onCommit })} />);
    press(scrub(), FROM + 5n * DAY);
    fireEvent.pointerMove(scrub(), { ...pointer, clientX: -300 });
    fireEvent.pointerUp(scrub(), { ...pointer, clientX: -300 });
    expect(onCommit.mock.calls[0]?.[1]).toBe(text(FROM));
    onCommit.mockClear();
    press(scrub(), FROM + 5n * DAY);
    fireEvent.pointerMove(scrub(), { ...pointer, clientX: 5000 });
    fireEvent.pointerUp(scrub(), { ...pointer, clientX: 5000 });
    expect(onCommit.mock.calls[0]?.[1]).toBe(text(TO));
  });

  it('lets a handle rest in a gap and reports it, with the last time that was watched', () => {
    const onCommit = vi.fn();
    render(<TimeAxis {...base({ onCommit })} />);
    press(scrub(), IN_GAP);
    release(IN_GAP);
    expect(onCommit).toHaveBeenCalledWith('value', text(IN_GAP), {
      state: 'not-observed',
      span: { from: text(FROM + 4n * DAY), to: text(FROM + 6n * DAY) },
      reason: 'closed',
      lastKnown: text(FROM + 4n * DAY),
    });
    expect(slider().getAttribute('aria-valuetext')).toContain('Not observed.');
  });

  it('moves a handle out of a gap the caller forbade, to the nearer edge, and out of it again by key', () => {
    const onCommit = vi.fn();
    render(<TimeAxis {...base({ onCommit, restIn: { gaps: false } })} />);
    press(scrub(), FROM + 4n * DAY + 6n * HOUR);
    release(FROM + 4n * DAY + 6n * HOUR);
    expect(onCommit.mock.calls[0]?.[1]).toBe(text(FROM + 4n * DAY - 1n));
    onCommit.mockClear();
    fireEvent.keyDown(slider(), { key: 'ArrowRight' });
    tick(300);
    expect(onCommit.mock.calls[0]).toEqual(['value', text(FROM + 6n * DAY), { state: 'observed' }]);
  });
});

describe('TimeAxis: modes and states', () => {
  it('follows now: the readout is the live dot and the word, next is off, and the first move away reads a time, never live', () => {
    const onCommit = vi.fn();
    render(
      <TimeAxis
        {...base({
          value: 'live',
          liveDetail: 'Updated 3 s ago.',
          changeAt: () => undefined,
          onCommit,
        })}
      />,
    );
    expect(screen.getByText('Live')).toBeTruthy();
    // What the dot says is its name and its tip, one line (a tip is a name), and none is on the page.
    const dot = screen.getByRole('img', { name: 'Following now \u00b7 Updated 3 s ago.' });
    expect(dot.getAttribute('data-ov-tip')).toBe('Following now \u00b7 Updated 3 s ago.');
    expect(dot.getAttribute('data-ov-pulse')).toBe('true');
    expect(
      Array.from(document.querySelector('[data-ov-part="readout"]')?.children ?? [])
        .filter((part) => !part.hasAttribute('hidden'))
        .map((part) => part.textContent),
    ).toEqual(['', 'Live', '']);
    expect(screen.getByRole('button', { name: 'Next change' }).getAttribute('aria-disabled')).toBe(
      'true',
    );
    expect(screen.getByRole('button', { name: 'Follow live' }).getAttribute('aria-pressed')).toBe(
      'true',
    );
    fireEvent.keyDown(slider(), { key: 'ArrowLeft' });
    tick(300);
    expect(onCommit.mock.calls[0]?.[1]).toBe(text(TO - HOUR));
  });

  it('lets go of live to stay at now, and goes back to it', () => {
    const onCommit = vi.fn();
    const { rerender } = render(<TimeAxis {...base({ value: 'live', onCommit })} />);
    fireEvent.click(screen.getByRole('button', { name: 'Follow live' }));
    expect(onCommit).toHaveBeenLastCalledWith('value', text(TO), { state: 'observed' });
    rerender(<TimeAxis {...base({ value: text(FROM + DAY), onCommit })} />);
    fireEvent.click(screen.getByRole('button', { name: 'Follow live' }));
    expect(onCommit).toHaveBeenLastCalledWith('value', 'live', { state: 'observed' });
  });

  it('compares two times with two handles, reads the one that moved, and counts the gaps between', () => {
    const onCommit = vi.fn();
    render(
      <TimeAxis {...base({ value: text(FROM + DAY), compareWith: text(TO - DAY), onCommit })} />,
    );
    expect(screen.getAllByRole('slider')).toHaveLength(2);
    expect(screen.getByRole('slider', { name: 'Time A' })).toBeTruthy();
    expect(screen.getByText('Compare')).toBeTruthy();
    expect(screen.getByRole('img', { name: 'Gaps between: 1' })).toBeTruthy();
    fireEvent.keyDown(screen.getByRole('slider', { name: 'Time B' }), { key: 'ArrowLeft' });
    tick(300);
    expect(onCommit.mock.calls).toEqual([
      ['compareWith', text(TO - DAY - HOUR), { state: 'observed' }],
    ]);
  });

  it('draws nothing to move while it is off, and gives the reason and the action', () => {
    const onPress = vi.fn();
    render(
      <TimeAxis
        {...base({
          disabled: { reason: 'History is off', action: { label: 'Turn on history', onPress } },
        })}
      />,
    );
    expect(screen.queryByRole('slider')).toBeNull();
    // The reason is the name and the tip of the dimmed strip, and the readout says nothing.
    expect(screen.getByRole('img', { name: 'History is off' }).getAttribute('data-ov-tip')).toBe(
      'History is off',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Turn on history' }));
    expect(onPress).toHaveBeenCalledOnce();
  });

  it('says coverage is unknown, offers to read it again, and still lets the handle move', () => {
    const onRetry = vi.fn();
    const onCommit = vi.fn();
    render(<TimeAxis {...base({ bands: undefined, onRetry, onCommit })} />);
    expect(screen.getByText('5 d ago')).toBeTruthy();
    expect(screen.getByRole('img', { name: 'Coverage unknown' })).toBeTruthy();
    expect(screen.getByText('Not read')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledOnce();
    fireEvent.keyDown(slider(), { key: 'ArrowRight' });
    tick(300);
    expect(onCommit.mock.calls[0]?.[2]).toEqual({ state: 'unknown' });
  });

  it('says while it is reading, and while coverage is being read', () => {
    const { rerender, container } = render(<TimeAxis {...base({ busy: true })} />);
    expect(screen.getByText('Reading…')).toBeTruthy();
    expect(container.querySelector('[role="group"]')?.getAttribute('aria-busy')).toBe('true');
    rerender(<TimeAxis {...base({ bands: undefined, loading: true })} />);
    expect(screen.getAllByText('Reading…', { selector: 'text' })).toHaveLength(1);
    expect(container.querySelector('[data-ov-state="loading"]')).toBeTruthy();
  });

  it('shows only the readout when the caller hides the strip, and asks to show it again', () => {
    const onCollapsedChange = vi.fn();
    render(<TimeAxis {...base({ collapsed: true, onCollapsedChange })} />);
    expect(screen.queryByRole('slider')).toBeNull();
    expect(screen.getByText(/Nov 6, 00:00:00 UTC/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Show the time axis' }));
    expect(onCollapsedChange).toHaveBeenCalledWith(false);
  });

  it('says so, and draws no strip, for a range that is not a range', () => {
    render(<TimeAxis {...base({ range: { from: text(TO), to: text(FROM) } })} />);
    expect(screen.getByText('Unavailable')).toBeTruthy();
    expect(screen.queryByRole('slider')).toBeNull();
  });
});

describe('TimeAxis: the text of the strip', () => {
  it('names the control, reads the handle as a time in words, and describes the whole strip', () => {
    render(
      <TimeAxis
        {...base({
          density: [
            { from: text(FROM + DAY), count: 12 },
            { from: text(FROM + 2n * DAY), count: 3, dated: false },
          ],
          bands: [
            { kind: 'before-start', span: { from: text(FROM), to: text(FROM + DAY) } },
            ...BANDS.map((band) => ({ ...band })),
          ],
        })}
      />,
    );
    const group = screen.getByRole('group', { name: 'Time axis' });
    expect(slider().getAttribute('aria-valuetext')).toBe(
      'Nov 6, 00:00:00 UTC, Friday. Not observed. Last known: Nov 5, 00:00.',
    );
    expect(slider().getAttribute('aria-valuenow')).toBe('120');
    const description =
      document.getElementById(slider().getAttribute('aria-describedby') ?? '')?.textContent ?? '';
    expect(description).toContain('History starts Nov 2, 00:00.');
    expect(description).toContain('Not observed: Nov 5, 00:00 to Nov 7, 00:00 (2 d, closed).');
    expect(description).toContain('15 changes; most between Nov 2, 00:00 and 01:00.');
    expect(description).toContain('3 found after a gap, time unknown.');
    expect(group.getAttribute('aria-describedby')).toBe(slider().getAttribute('aria-describedby'));
  });

  it('tells a gap of less than a second in milliseconds, with its two ends to the second', () => {
    const start = FROM + 3n * DAY + 7n * 1_000_000n;
    render(
      <TimeAxis
        {...base({
          bands: [
            observed(FROM, start),
            gap(start, start + 321_000n, 'closed'),
            observed(start + 321_000n, TO),
          ],
        })}
      />,
    );
    const description =
      document.getElementById(slider().getAttribute('aria-describedby') ?? '')?.textContent ?? '';
    expect(description).toContain(
      'Not observed: Nov 4, 00:00:07 to Nov 4, 00:00:07 (321 ms, closed).',
    );
  });

  it('shows the same facts as a list when asked, and takes the list away again', () => {
    render(<TimeAxis {...base({ density: [{ from: text(FROM + DAY), count: 12 }] })} />);
    expect(screen.queryByRole('table')).toBeNull();
    const toggle = screen.getByRole('button', { name: 'Show as a list' });
    expect(toggle.getAttribute('aria-pressed')).toBe('false');
    fireEvent.click(toggle);
    const region = screen.getByRole('region', { name: 'The time axis as a list' });
    expect(toggle.getAttribute('aria-pressed')).toBe('true');
    expect(within(region).getAllByRole('table')).toHaveLength(2);
    expect(within(region).getByText('closed')).toBeTruthy();
    expect(within(region).getByText('12')).toBeTruthy();
    fireEvent.click(toggle);
    expect(screen.queryByRole('region', { name: 'The time axis as a list' })).toBeNull();
  });

  it('speaks after the time changes, not at the start and not while a handle is moved', () => {
    const { rerender } = render(<TimeAxis {...base()} />);
    const status = screen.getByRole('status');
    expect(status.textContent).toBe('');
    fireEvent.keyDown(slider(), { key: 'ArrowRight' });
    expect(status.textContent).toBe('');
    rerender(<TimeAxis {...base({ value: text(FROM + 5n * DAY + 3n * HOUR) })} />);
    expect(status.textContent).toBe(
      'Nov 6, 03:00:00 was not observed. Showing the last known state, from Nov 5, 00:00.',
    );
    rerender(<TimeAxis {...base({ value: text(FROM + DAY) })} />);
    expect(status.textContent).toBe('Showing Nov 2, 00:00:00.');
  });

  it('never reads a clock: the age comes from the now it was given', () => {
    render(<TimeAxis {...base({ value: text(FROM + 5n * DAY), now: text(TO) })} />);
    expect(screen.getByText(/5 d ago/)).toBeTruthy();
  });
});

describe('TimeAxis: what the readout and the handle say once', () => {
  const pills = () =>
    [...document.querySelectorAll('[data-ov-part="handle-label"]')].map((pill) => pill.textContent);
  const readout = () => document.querySelector<HTMLElement>('[data-ov-part="readout"]')!;
  const marks = () =>
    [...readout().querySelectorAll('[data-ov-part="badge"]')].map((badge) =>
      badge.getAttribute('aria-label'),
    );

  it('draws no pill over a handle at rest, because the readout says the time, and draws two for a preview: the time to read and the time that was read', () => {
    render(<TimeAxis {...base({ bands: ALL })} />);
    expect(pills()).toEqual([]);
    expect(readout().textContent).toContain('Nov 6, 00:00:00');
    fireEvent.keyDown(slider(), { key: 'ArrowRight' });
    expect(pills()).toEqual(['Nov 6, 01:00:00(Enter to read)', 'Nov 6, 00:00:00']);
    fireEvent.keyDown(slider(), { key: 'Escape' });
    expect(pills()).toEqual([]);
  });

  it('draws the pill of each handle of a comparison at rest: its readout says no time, so the pills are the only place the two times are written', () => {
    render(
      <TimeAxis
        {...base({ bands: ALL, value: text(FROM + 2n * DAY), compareWith: text(FROM + 6n * DAY) })}
      />,
    );
    expect(pills()).toEqual(['ANov 3, 00:00:00', 'BNov 7, 00:00:00']);
    expect(readout().textContent).not.toContain('Nov 3');
  });

  it('draws the mark of what is known about a time that was not observed, unless the page says it itself, and says it to assistive technology either way', () => {
    const { rerender } = render(<TimeAxis {...base({ value: text(IN_GAP) })} />);
    expect(marks()).toEqual(['Not observed']);
    rerender(<TimeAxis {...base({ value: text(IN_GAP), coverageMark: false })} />);
    expect(marks()).toEqual([]);
    expect(readout().textContent).toContain('Nov 6, 12:00:00');
    expect(slider().getAttribute('aria-valuetext')).toContain('Not observed');
  });

  it('leaves the mark of the gaps between the two times of a comparison alone: it is not the mark of one time', () => {
    render(
      <TimeAxis
        {...base({
          value: text(FROM + 2n * DAY),
          compareWith: text(FROM + 8n * DAY),
          coverageMark: false,
        })}
      />,
    );
    expect(marks()).toEqual(['Gaps between: 1']);
  });
});
