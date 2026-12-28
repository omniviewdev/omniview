import { act, fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { DataTable } from '../DataTable';
import { OutcomeStrip } from './OutcomeStrip';
import { stripPaths, type OutcomeItem } from './paths';

const item = (
  label: string,
  value?: number,
  tone: OutcomeItem['tone'] = 'success',
): OutcomeItem => ({ label, tone, value });
const bars = (path: string) => path.split('M').slice(1);

describe('stripPaths', () => {
  it('puts the newest in the last place and keeps the empty ones', () => {
    const { tones, empty } = stripPaths([item('a', 1)], 4, 1);
    expect(bars(tones[0]![1])[0]).toMatch(/^15 /);
    expect(bars(empty)).toHaveLength(3);
  });

  it('draws the newest samples when there are more than places', () => {
    const { tones } = stripPaths([item('old', 1, 'error'), item('new', 1), item('newer', 1)], 2, 1);
    expect(tones.map(([tone]) => tone)).toEqual(['success']);
  });

  it('draws one path for a state however many samples it has', () => {
    const many = Array.from({ length: 60 }, (_, index) =>
      item(String(index), 1, index % 2 === 0 ? 'success' : 'error'),
    );
    expect(stripPaths(many, 60, 1).tones).toHaveLength(2);
  });

  it('tells a zero, a figure not recorded and no sample apart', () => {
    const zero = stripPaths([item('z', 0)], 1, 1).tones[0]![1];
    const unknown = stripPaths([item('u')], 1, 1).tones[0]![1];
    const none = stripPaths([], 1, 1);
    expect(zero).toBe('M0 16h4v-1h-4z');
    expect(bars(unknown)).toHaveLength(2);
    expect(none.tones).toEqual([]);
    expect(none.empty).not.toBe('');
    expect(stripPaths([item('tiny', 0.001)], 1, 1).tones[0]![1]).toBe('M0 16h4v-3h-4z');
  });

  it('scales by max and cuts at it', () => {
    expect(stripPaths([item('a', 200)], 1, 100).tones[0]![1]).toBe('M0 16h4v-11h-4z');
  });
});

describe('OutcomeStrip', () => {
  it('is one image whose name says how many samples and the latest', () => {
    render(
      <OutcomeStrip
        label="Runs"
        slots={4}
        items={[item('Run 1: passed', 1), item('Run 2: failed', 1, 'error')]}
      />,
    );
    expect(
      screen.getByRole('img', { name: 'Runs: 2 of 4: 1 failed, 1 passed, latest Run 2: failed' }),
    ).toBeTruthy();
  });

  it('counts the samples of each state in its name, failures first', () => {
    render(
      <OutcomeStrip
        label="Runs"
        slots={4}
        items={[item('a', 1, 'error'), item('b', 1, 'error'), item('c'), item('d', 1)]}
      />,
    );
    expect(
      screen.getByRole('img', {
        name: 'Runs: 4 of 4: 2 failed, 2 passed, 1 not recorded, latest d',
      }),
    ).toBeTruthy();
  });

  it('draws nothing without places, and has no NaN to say or draw', () => {
    const { container } = render(
      <OutcomeStrip label="Runs" slots={Number.NaN} items={[item('a', 1)]} />,
    );
    expect(screen.getByRole('img', { name: 'Runs: no samples' })).toBeTruthy();
    expect(container.querySelectorAll('path')).toHaveLength(0);
    expect(stripPaths([item('a', 1)], 1, Number.NaN).tones[0]![1]).toBe('M0 16h4v-11h-4z');
  });

  it('keeps a shown tip as new as its data', () => {
    const { rerender } = render(<OutcomeStrip label="Runs" slots={1} items={[item('waiting')]} />);
    const strip = screen.getByRole('img');
    fireEvent.pointerMove(strip, { clientX: 1 });
    rerender(<OutcomeStrip label="Runs" slots={1} items={[item('passed')]} />);
    expect(strip.querySelector('[data-ov-slot]:not([hidden])')?.getAttribute('data-ov-tip')).toBe(
      'passed',
    );
  });

  it('keeps the place the keys hold shown, with its words, when the mouse crosses the strip', () => {
    render(
      <OutcomeStrip
        label="Runs"
        slots={3}
        items={[item('one', 1), item('two', 1)]}
        onSelect={() => undefined}
      />,
    );
    const strip = screen.getByRole('slider');
    const shown = () =>
      strip.querySelector('[data-ov-slot]:not([hidden])')?.getAttribute('data-ov-tip');
    act(() => {
      strip.focus();
    });
    expect(shown()).toBe('two');
    fireEvent.keyDown(strip, { key: 'ArrowLeft' });
    fireEvent.pointerMove(strip, { clientX: 1 });
    fireEvent.pointerLeave(strip);
    expect(shown()).toBe('one');
    act(() => {
      strip.blur();
    });
    expect(shown()).toBeUndefined();
  });

  it('with onSelect is reached by keys: arrows move the place and Enter takes its sample', () => {
    const picked = vi.fn();
    render(
      <OutcomeStrip
        label="Runs"
        slots={3}
        items={[item('one', 1), item('two', 1)]}
        onSelect={picked}
      />,
    );
    const strip = screen.getByRole('slider', { name: /^Runs/ });
    expect(strip.getAttribute('aria-valuetext')).toBe('two');
    fireEvent.keyDown(strip, { key: 'ArrowLeft' });
    expect(strip.getAttribute('aria-valuetext')).toBe('one');
    fireEvent.keyDown(strip, { key: 'Enter' });
    expect(picked).toHaveBeenLastCalledWith(expect.objectContaining({ label: 'one' }), 0);
    fireEvent.click(strip, { clientX: 11 });
    expect(picked).toHaveBeenLastCalledWith(expect.objectContaining({ label: 'two' }), 1);
  });

  it('gives the sample under the pointer its tip, on an element made once', () => {
    render(<OutcomeStrip label="Runs" slots={3} items={[item('one', 1), item('two', 1)]} />);
    const strip = screen.getByRole('img');
    const tipAt = (clientX: number) => {
      fireEvent.pointerMove(strip, { clientX });
      return strip.querySelector('[data-ov-slot]:not([hidden])')?.getAttribute('data-ov-tip');
    };

    expect(tipAt(1)).toBe('No sample');
    expect(tipAt(6)).toBe('one');
    expect(tipAt(11)).toBe('two');
    expect(strip.querySelectorAll('[data-ov-slot]')).toHaveLength(2);
    fireEvent.pointerLeave(strip);
    expect(strip.querySelector('[data-ov-slot]:not([hidden])')).toBeNull();
  });
});

describe('a strip in a table', () => {
  it('keeps the arrows while it can move, and leaves them to the row at its first place', () => {
    render(
      <DataTable
        label="Items"
        rows={['a']}
        getRowKey={(row) => row}
        columns={[
          {
            id: 'name',
            header: 'Name',
            fit: 'id',
            cell: (row) => <button type="button">{row}</button>,
          },
          {
            id: 'runs',
            header: 'Runs',
            fit: 'fixed',
            width: 40,
            cell: () => (
              <OutcomeStrip
                label="Runs"
                slots={2}
                items={[item('one', 1), item('two', 1)]}
                onSelect={() => undefined}
              />
            ),
          },
        ]}
      />,
    );
    const strip = screen.getByRole('slider');
    strip.focus();
    fireEvent.keyDown(strip, { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(strip);
    fireEvent.keyDown(strip, { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'a' }));
  });
});
