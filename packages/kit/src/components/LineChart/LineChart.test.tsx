import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { DATA_COLORS } from '../../theme/dataColor';
import { LineChart, type LineChartPoint, type LineChartProps } from './LineChart';
import * as examples from './LineChart.examples';

const HOUR = 3_600_000;
const START = Date.UTC(2026, 11, 14, 0, 0);
const at = (hours: number, value: number | null): LineChartPoint => ({
  timeMs: START + hours * HOUR,
  value,
});
const OUT = [at(0, 0.3), at(6, 2), at(12, null), at(18, 3.4), at(24, 1.2)];
const IN = [at(0, 1), at(6, 1.5), at(18, 0.5), at(24, 0.8)];
const megabytes = (value: number) => `${String(value)} MB/s`;

const texts = (part: string) =>
  [...document.querySelectorAll(`[data-ov-part="${part}"]`)].map((node) => node.textContent);
const day = (props: Partial<LineChartProps> = {}) => (
  <LineChart
    label="Egress, last 24 hours"
    format={megabytes}
    zone="utc"
    series={[
      { id: 'out', label: 'Bytes out', tone: 'blue', area: true, points: OUT },
      { id: 'in', label: 'Bytes in', tone: 'cyan', dashed: true, points: IN },
    ]}
    {...props}
  />
);

describe('LineChart', () => {
  it("is one image named by its label and each series' latest, lowest and highest value, and each threshold's words", () => {
    render(day({ thresholds: [{ value: 3, label: 'Budget 3 MB/s' }] }));
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe(
      'Egress, last 24 hours: Bytes out latest 1.2 MB/s, lowest 0.3 MB/s, highest 3.4 MB/s; Bytes in latest 0.8 MB/s, lowest 0.5 MB/s, highest 1.5 MB/s; Budget 3 MB/s',
    );
  });

  it('puts three or four round ticks on the value axis from zero to a round top, with the unit every tick repeats on the top one only', () => {
    render(day());
    expect(texts('value-tick')).toEqual(['0', '2', '4 MB/s']);
    const { container } = render(
      day({
        min: 0,
        max: 100,
        format: (value) => `${String(value)}%`,
        series: [{ id: 'cpu', label: 'CPU', tone: 'green', points: [at(0, 12), at(1, 30)] }],
      }),
    );
    expect(
      [...container.querySelectorAll('[data-ov-part="value-tick"]')].map(
        (node) => node.textContent,
      ),
    ).toEqual(['0', '50', '100%']);
  });

  it('puts the time ticks on round instants of the zone, with the date at a midnight', () => {
    render(day());
    expect(texts('time-tick')).toEqual(['Dec 14', '06:00', '12:00', '18:00', 'Dec 15']);
    expect(
      [...document.querySelectorAll('[data-ov-part="time-tick"]')].map((node) =>
        node.getAttribute('data-ov-edge'),
      ),
    ).toEqual(['start', null, null, null, 'end']);
  });

  it('breaks a line at a gap, draws a lone sample as a dot, and fills under each run of the series with an area', () => {
    render(
      day({
        series: [
          { id: 'out', label: 'Bytes out', tone: 'blue', area: true, points: OUT },
          { id: 'lone', label: 'Lone', tone: 'red', points: [at(0, null), at(6, 2), at(12, null)] },
        ],
      }),
    );
    const [out, lone] = [...document.querySelectorAll('[data-ov-part="line"]')].map(
      (line) => line.getAttribute('d') ?? '',
    );
    expect(out?.match(/M/g)).toHaveLength(2);
    expect(out?.startsWith('M0 925L250 500M750 150L1000 700')).toBe(true);
    expect(lone).toBe('M250 500h0');
    expect(document.querySelectorAll('[data-ov-part="area"]')).toHaveLength(1);
    expect(document.querySelector('[data-ov-part="area"]')?.getAttribute('d')).toBe(
      'M0 1000L0 925L250 500L250 1000ZM750 1000L750 150L1000 700L1000 1000Z',
    );
  });

  it('draws each series in its tone, a dashed one dashed, and a threshold as a dashed line with its words in its tone, the warning by default', () => {
    render(day({ thresholds: [{ value: 3, label: 'Budget 3 MB/s' }] }));
    expect(
      [...document.querySelectorAll('[data-ov-part="series"]')].map((group) =>
        group.getAttribute('data-ov-tone'),
      ),
    ).toEqual(['blue', 'cyan']);
    expect(
      [...document.querySelectorAll('[data-ov-part="line"]')].map((line) =>
        line.hasAttribute('data-ov-dashed'),
      ),
    ).toEqual([false, true]);
    const threshold = document.querySelector('[data-ov-part="threshold"]');
    expect(threshold?.getAttribute('y1')).toBe('250');
    expect(threshold?.parentElement?.getAttribute('data-ov-tone')).toBe('warning');
    expect(texts('threshold-label')).toEqual(['Budget 3 MB/s']);
  });

  it("gives each instant a tip with its time and every series' value there, a gap as no data", () => {
    render(day());
    const tips = [...document.querySelectorAll('[data-ov-part="column"]')].map((column) =>
      column.getAttribute('data-ov-tip'),
    );
    expect(tips).toEqual([
      'Dec 14, 00:00\nBytes out: 0.3 MB/s\nBytes in: 1 MB/s',
      'Dec 14, 06:00\nBytes out: 2 MB/s\nBytes in: 1.5 MB/s',
      'Dec 14, 12:00\nBytes out: no data',
      'Dec 14, 18:00\nBytes out: 3.4 MB/s\nBytes in: 0.5 MB/s',
      'Dec 15, 00:00\nBytes out: 1.2 MB/s\nBytes in: 0.8 MB/s',
    ]);
  });

  it("says there is no data when no series has a value, on the plot and in its name, which keeps each threshold's words", () => {
    const { rerender } = render(
      <LineChart
        label="Errors"
        range={{ startMs: START, endMs: START + HOUR }}
        series={[{ id: 'errors', label: 'Errors', tone: 'red', points: [at(0, null)] }]}
      />,
    );
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe('Errors: no data');
    expect(texts('empty')).toEqual(['No data']);
    expect(document.querySelectorAll('[data-ov-part="column"]')).toHaveLength(0);
    rerender(
      <LineChart
        label="Errors"
        legend={false}
        thresholds={[{ value: 80, label: 'Alarm 80%' }]}
        series={[{ id: 'errors', label: 'Errors', tone: 'red', points: [at(0, null)] }]}
      />,
    );
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe('Errors: no data; Alarm 80%');
  });

  it('says no times where it knows none: with no point and no window, and says those of a window that is empty', () => {
    const empty = [{ id: 'errors', label: 'Errors', tone: 'red', points: [] }] as const;
    const { rerender } = render(<LineChart label="Errors" zone="utc" series={empty} />);
    expect(texts('empty')).toEqual(['No data']);
    expect(document.querySelector('[data-ov-part="time-axis"]')?.textContent).toBe('');
    rerender(
      <LineChart
        label="Errors"
        zone="utc"
        range={{ startMs: START, endMs: START + HOUR }}
        series={empty}
      />,
    );
    expect(texts('time-tick').length).toBeGreaterThan(1);
  });

  it('finds the value axis from the values when a bound is not a finite number', () => {
    for (const bounds of [
      { min: Number.NaN },
      { max: Number.POSITIVE_INFINITY },
      { min: Number.NEGATIVE_INFINITY, max: Number.NaN },
    ]) {
      const { unmount } = render(day(bounds));
      expect(texts('value-tick')).toEqual(['0', '2', '4 MB/s']);
      unmount();
    }
  });

  it('keeps an explicit window shorter than a minute as it is', () => {
    render(
      <LineChart
        label="Latency"
        zone="utc"
        range={{ startMs: START, endMs: START + 1000 }}
        series={[
          {
            id: 'p99',
            label: 'p99',
            tone: 'blue',
            points: [
              { timeMs: START, value: 1 },
              { timeMs: START + 1000, value: 2 },
            ],
          },
        ]}
      />,
    );
    expect(document.querySelector('[data-ov-part="line"]')?.getAttribute('d')).toBe(
      'M0 500L1000 0',
    );
  });

  it('shows the key for two series or a threshold, with a line or a dashed mark for each, unless told otherwise', () => {
    const { rerender } = render(day());
    expect(
      screen
        .getAllByRole('listitem')
        .map((item) => [
          item.textContent,
          item.querySelector('[data-ov-mark]')?.getAttribute('data-ov-mark'),
        ]),
    ).toEqual([
      ['Bytes out', 'line'],
      ['Bytes in', 'dashed'],
    ]);
    rerender(day({ legend: false }));
    expect(screen.queryByRole('list')).toBeNull();
    rerender(
      <LineChart label="One" series={[{ id: 'a', label: 'A', tone: 'blue', points: OUT }]} />,
    );
    expect(screen.queryByRole('list')).toBeNull();
  });
});

describe('LineChart props', () => {
  it('pass data attributes through but own the part name and the styling', () => {
    const Loose = LineChart as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="A"
        series={[]}
        data-testid="probe"
        data-ov-part="overridden"
        className="restyled"
        style={{ width: 1 }}
      />,
    );
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('data-ov-part')).toBe('line-chart');
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
  });

  it('is typed closed', () => {
    // @ts-expect-error the chart needs its accessible name
    const noLabel: LineChartProps = { series: [] };
    // @ts-expect-error the height comes from a closed scale
    const height: LineChartProps = { label: 'a', series: [], height: 150 };
    // @ts-expect-error a series is told apart by its tone, so it has one
    const untoned: LineChartProps = { label: 'a', series: [{ id: 'a', label: 'a', points: [] }] };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: LineChartProps = { label: 'a', series: [], style: { width: 1 } };
    expect([noLabel, height, untoned, styled]).toHaveLength(4);
  });
});

describe('the LineChart examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('img').length, name).toBeGreaterThan(0);
      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(
        result.violations.map(
          (violation) =>
            `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
        ),
        name,
      ).toEqual([]);
      unmount();
    }
  });
});

const css = await readFile(path.join(import.meta.dirname, 'LineChart.module.css'), 'utf8');
const meterCss = await readFile(
  path.join(import.meta.dirname, '../Meter/Meter.module.css'),
  'utf8',
);

describe('the LineChart stylesheet', () => {
  it('writes only into the component layer, sets the axes in the axis colour and the grid in the grid colour', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
    expect(declarationsOf(css, '.chart')).toMatchObject({
      color: 'var(--ov-chart-axis)',
      'font-size': 'var(--ov-fs-12)',
      'font-variant-numeric': 'tabular-nums',
    });
    expect(declarationsOf(css, '.grid')).toMatchObject({ stroke: 'var(--ov-chart-grid)' });
    expect(declarationsOf(css, '.baseline')).toMatchObject({ stroke: 'var(--ov-chart-axis)' });
    expect(declarationsOf(css, '.line')).toMatchObject({ fill: 'none', stroke: 'var(--_tone)' });
    expect(declarationsOf(css, '.area')).toMatchObject({ fill: 'var(--_tone)' });
    // A sample beyond the axis or the window is cut a stroke's room outside the plot, never drawn over the axes or the key.
    expect(declarationsOf(css, '.drawing')).toMatchObject({
      'clip-path': 'inset(calc(-1 * var(--ov-spacing-4)))',
    });
  });

  it('paints each tone as a Meter part of that tone is filled', () => {
    for (const tone of [
      'success',
      'warning',
      'error',
      'info',
      'muted',
      'neutral',
      ...DATA_COLORS,
    ]) {
      expect(declarationsOf(css, `.series[data-ov-tone='${tone}']`)['--_tone'], tone).toBe(
        declarationsOf(meterCss, `.part[data-ov-tone='${tone}']`)['--_fill'],
      );
    }
  });
});
