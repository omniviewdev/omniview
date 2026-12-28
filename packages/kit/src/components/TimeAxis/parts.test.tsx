import { fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ChangeDensity } from './ChangeDensity';
import { ChangeStepper } from './ChangeStepper';
import { CoverageLegend } from './CoverageLegend';
import { CoverageTrack } from './CoverageTrack';
import { FollowLive } from './FollowLive';
import { HandleLabel } from './HandleLabel';
import { RangePresets } from './RangePresets';
import * as examples from './TimeAxis.examples';
import { TimeStrip } from './TimeStrip';
import { TimeTicks } from './TimeTicks';
import { ZoneToggle } from './ZoneToggle';

const DAY = 86_400_000_000n;
const FROM = BigInt(Date.UTC(2026, 10, 1)) * 1000n;
const range = { from: FROM.toString(), to: (FROM + 10n * DAY).toString() };

beforeEach(() => {
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
    x: 0,
    y: 0,
    left: 0,
    top: 0,
    right: 1000,
    bottom: 90,
    width: 1000,
    height: 90,
    toJSON: () => ({}),
  });
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe('the small parts', () => {
  it('RangePresets chooses a preset by button or by select, and names the control', () => {
    const onValueChange = vi.fn();
    const { rerender } = render(<RangePresets value="all" onValueChange={onValueChange} />);
    expect(screen.getByRole('radiogroup', { name: 'Range shown' })).toBeTruthy();
    expect(screen.getByRole('radio', { name: 'All' }).getAttribute('aria-checked')).toBe('true');
    fireEvent.click(screen.getByRole('radio', { name: '7 d' }));
    expect(onValueChange).toHaveBeenCalledWith('7d');
    rerender(<RangePresets value="all" onValueChange={onValueChange} select />);
    fireEvent.change(screen.getByRole('combobox', { name: 'Range shown' }), {
      target: { value: '24h' },
    });
    expect(onValueChange).toHaveBeenLastCalledWith('24h');
  });

  it('ZoneToggle names the zone on its button and chooses the other', () => {
    const onZoneChange = vi.fn();
    render(<ZoneToggle zone="local" onZoneChange={onZoneChange} localName="CST" />);
    expect(screen.getByRole('radio', { name: 'Local (CST)' }).getAttribute('aria-checked')).toBe(
      'true',
    );
    fireEvent.click(screen.getByRole('radio', { name: 'UTC' }));
    expect(onZoneChange).toHaveBeenCalledWith('utc');
  });

  it('ChangeStepper keeps a button that has nowhere to go in place and focusable, and does nothing for it', () => {
    const onPrevious = vi.fn();
    const onNext = vi.fn();
    render(
      <ChangeStepper
        onPrevious={onPrevious}
        onNext={onNext}
        previousDisabledReason="There is no earlier change."
      />,
    );
    const previous = screen.getByRole('button', { name: 'Previous change' });
    expect(previous.getAttribute('aria-disabled')).toBe('true');
    expect((previous as HTMLButtonElement).disabled).toBe(false);
    fireEvent.click(previous);
    fireEvent.click(screen.getByRole('button', { name: 'Next change' }));
    expect(onPrevious).not.toHaveBeenCalled();
    expect(onNext).toHaveBeenCalledOnce();
  });

  it('FollowLive is a pressed toggle, with the same name as a glyph alone', () => {
    const onFollowingChange = vi.fn();
    const { rerender } = render(<FollowLive following onFollowingChange={onFollowingChange} />);
    const button = screen.getByRole('button', { name: 'Follow live' });
    expect(button.getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(button);
    expect(onFollowingChange).toHaveBeenCalledWith(false);
    rerender(<FollowLive following={false} onFollowingChange={onFollowingChange} iconOnly />);
    expect(screen.getByRole('button', { name: 'Follow live' }).getAttribute('aria-pressed')).toBe(
      'false',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Follow live' }));
    expect(onFollowingChange).toHaveBeenLastCalledWith(true);
  });

  it('CoverageLegend names each pattern it is asked for, and its list button says whether the list shows', () => {
    const onToggleList = vi.fn();
    const { rerender } = render(
      <CoverageLegend
        entries={['observed', 'partial', 'undated-changes']}
        onToggleList={onToggleList}
        listId="facts"
      />,
    );
    expect(screen.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'Observed',
      'Partly observed',
      'Found after a gap, time unknown',
    ]);
    const button = screen.getByRole('button', { name: 'Show as a list' });
    expect(button.getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(button);
    expect(onToggleList).toHaveBeenCalledOnce();
    rerender(
      <CoverageLegend
        entries={['observed']}
        onToggleList={onToggleList}
        listShown
        listId="facts"
      />,
    );
    expect(
      screen.getByRole('button', { name: 'Hide the list' }).getAttribute('aria-controls'),
    ).toBe('facts');
  });

  it('HandleLabel says the time with its letter and its note', () => {
    render(
      <HandleLabel marker="B" tone="b" note="release to read">
        Dec 3, 16:05:30
      </HandleLabel>,
    );
    expect(screen.getByText('Dec 3, 16:05:30', { exact: false }).textContent).toBe(
      'BDec 3, 16:05:30(release to read)',
    );
  });
});

describe('the layers of a strip', () => {
  it('draw only inside a strip', () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    expect(() =>
      render(
        <svg>
          <CoverageTrack bands={[]} />
        </svg>,
      ),
    ).toThrow('inside a TimeStrip');
    error.mockRestore();
  });

  it('CoverageTrack draws each stretch by its own pattern, and gives a gap its tip', () => {
    const { container } = render(
      <TimeStrip range={range}>
        <CoverageTrack
          zone="utc"
          bands={[
            { kind: 'before-start', span: { from: range.from, to: (FROM + DAY).toString() } },
            {
              kind: 'observed',
              span: { from: (FROM + DAY).toString(), to: (FROM + 4n * DAY).toString() },
            },
            {
              kind: 'not-observed',
              span: { from: (FROM + 4n * DAY).toString(), to: (FROM + 6n * DAY).toString() },
              reason: 'The application was closed.',
            },
            {
              kind: 'partial',
              span: { from: (FROM + 6n * DAY).toString(), to: range.to },
              note: 'Some kinds could not be read.',
            },
          ]}
        />
      </TimeStrip>,
    );
    expect(
      [...container.querySelectorAll('[data-ov-band]')].map((rect) =>
        rect.getAttribute('data-ov-band'),
      ),
    ).toEqual(['before-start', 'not-observed', 'partial']);
    expect(
      container.querySelector('[data-ov-band="not-observed"]')?.getAttribute('data-ov-tip'),
    ).toBe('Not observed \u00b7 Nov 5, 00:00 \u2013 Nov 7, 00:00');
    expect(container.querySelector('[data-ov-band="partial"]')?.getAttribute('data-ov-tip')).toBe(
      'Partly observed: Some kinds could not be read. \u00b7 Nov 7, 00:00 \u2013 Nov 11, 00:00',
    );
    expect(
      container.querySelector('[data-ov-band="before-start"]')?.getAttribute('data-ov-tip'),
    ).toBe('Before history starts');
    expect(container.querySelector('[data-ov-band="before-start"]')?.getAttribute('fill')).toMatch(
      /^url\(#.+-before\)$/,
    );
    // No band carries a word of its own: the hatch and the tip say it. Where the record begins a tick says when, in its tip.
    expect(screen.queryByText('Not observed')).toBeNull();
    expect(screen.queryByText('Before history starts')).toBeNull();
    expect(container.querySelectorAll('text')).toHaveLength(0);
    expect(
      container.querySelector('[data-ov-part="start-tick"]')?.getAttribute('data-ov-tip'),
    ).toBe('History starts Nov 2, 00:00');
    expect(container.querySelector('line[stroke-dasharray]')).toBeNull();
  });

  it('CoverageTrack is a placeholder that says so when the coverage is not known', () => {
    render(
      <TimeStrip range={range}>
        <CoverageTrack bands={undefined} />
      </TimeStrip>,
    );
    expect(screen.getByText('Not read')).toBeTruthy();
  });

  it('ChangeDensity draws any number of buckets as two paths, and adds up buckets narrower than two pixels', () => {
    const buckets = Array.from({ length: 1200 }, (_, index) => ({
      from: (FROM + (BigInt(index) * 10n * DAY) / 1200n).toString(),
      count: (index % 7) + 1,
      dated: index % 50 !== 0,
    }));
    const { container } = render(
      <TimeStrip range={range}>
        <ChangeDensity
          buckets={buckets}
          bucketMinutes={Number((10n * DAY) / 1200n / 60_000_000n)}
        />
      </TimeStrip>,
    );
    const paths = [...container.querySelectorAll('[data-ov-part="change-density"] path')];
    expect(paths).toHaveLength(2);
    const bars = (paths[0]?.getAttribute('d') ?? '').split('M').length - 1;
    expect(bars).toBeLessThanOrEqual(500);
    expect(bars).toBeGreaterThan(100);
    expect(paths[1]?.getAttribute('fill')).toMatch(/^url\(#.+-undated\)$/);
  });

  it('TimeTicks chooses its granularity from the room, a day for ten days', () => {
    const { container } = render(
      <TimeStrip range={range}>
        <TimeTicks zone="utc" />
      </TimeStrip>,
    );
    expect(
      container.querySelector('[data-ov-part="time-ticks"]')?.getAttribute('data-ov-unit'),
    ).toBe('day');
    expect([...container.querySelectorAll('text')].map((label) => label.textContent)).toContain(
      'Mon 2',
    );
  });
});

describe('the examples', () => {
  for (const [name, Example] of Object.entries(examples)) {
    it(`renders ${name} with no accessibility violation`, async () => {
      const { container } = render(<Example />);
      expect(container.firstElementChild).toBeTruthy();
      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(
        result.violations.map(
          (violation) => `${violation.id}: ${violation.nodes[0]?.html.slice(0, 120)}`,
        ),
      ).toEqual([]);
    });
  }
});
