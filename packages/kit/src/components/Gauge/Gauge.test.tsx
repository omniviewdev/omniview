import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { DATA_COLORS } from '../../theme/dataColor';
import { Gauge, type GaugeProps } from './Gauge';
import * as examples from './Gauge.examples';

const fill = () => document.querySelector('[data-ov-part="fill"]');
const reading = () => document.querySelector('[data-ov-part="reading"]')?.textContent;

describe('Gauge', () => {
  it('is one image named by its label, its value and its note, and prints the value and the note under the arch', () => {
    render(<Gauge label="CPU reservation" value={61} note="of 42 vCPU" />);
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe(
      'CPU reservation: 61% of 42 vCPU',
    );
    expect(reading()).toBe('61%of 42 vCPU');
  });

  it("draws the share of the scale over the empty arc, as a part of the arc's length", () => {
    const { rerender } = render(<Gauge label="Members" value={84} max={110} valueText="84" />);
    expect(fill()?.getAttribute('pathLength')).toBe('100');
    expect(fill()?.getAttribute('stroke-dasharray')).toBe('76.36 100');
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe('Members: 84');
    rerender(<Gauge label="Members" value={84} max={110} />);
    expect(reading()).toBe('76%');
  });

  it('fills the arc for an amount beyond the scale, and draws none at or below zero', () => {
    const { rerender } = render(<Gauge label="Disk" value={140} />);
    expect(fill()?.getAttribute('stroke-dasharray')).toBe('100 100');
    expect(reading()).toBe('100%');
    rerender(<Gauge label="Disk" value={0} />);
    expect(fill()).toBeNull();
    expect(reading()).toBe('0%');
    rerender(<Gauge label="Disk" value={-3} />);
    expect(fill()).toBeNull();
  });

  it('says there is no reading for an amount that is not a number: no arc and a muted dash, never a zero', () => {
    render(<Gauge label="CPU reservation" value={Number.NaN} note="not reported" />);
    expect(fill()).toBeNull();
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe(
      'CPU reservation: no reading not reported',
    );
    expect(reading()).toBe('—not reported');
    expect(document.querySelector('[data-ov-missing]')?.textContent).toBe('—');
  });

  it('paints the arc in its tone, the accent by default, and sizes it from the closed scale', () => {
    const { rerender, container } = render(<Gauge label="Disk" value={40} />);
    expect(fill()?.hasAttribute('data-ov-tone')).toBe(false);
    expect(container.firstElementChild?.getAttribute('data-ov-size')).toBe('160');
    expect(fill()?.getAttribute('stroke-width')).toBe('10');
    rerender(<Gauge label="Disk" value={40} tone="warning" size={120} />);
    expect(fill()?.getAttribute('data-ov-tone')).toBe('warning');
    expect(fill()?.getAttribute('stroke-width')).toBe('8');
    expect(fill()?.getAttribute('d')).toBe('M 8 60 A 52 52 0 0 1 112 60');
  });
});

describe('Gauge props', () => {
  it('pass data attributes through but own the role, the name, the part name and the styling', () => {
    const Loose = Gauge as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="Disk"
        value={4}
        data-testid="probe"
        data-ov-part="overridden"
        role="meter"
        aria-label="Other"
        className="restyled"
        style={{ width: 1 }}
      />,
    );
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('role')).toBe('img');
    expect(root.getAttribute('aria-label')).toBe('Disk: 4%');
    expect(root.getAttribute('data-ov-part')).toBe('gauge');
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
  });

  it('is typed closed', () => {
    // @ts-expect-error the gauge needs its accessible name
    const noLabel: GaugeProps = { value: 1 };
    // @ts-expect-error a gauge measures a number
    const noValue: GaugeProps = { label: 'a' };
    // @ts-expect-error the size comes from a closed scale
    const size: GaugeProps = { label: 'a', value: 1, size: 150 };
    // @ts-expect-error a tone is a state or a data hue, never a colour
    const colour: GaugeProps = { label: 'a', value: 1, tone: '#ff0000' };
    expect([noLabel, noValue, size, colour]).toHaveLength(4);
  });
});

describe('the Gauge examples', () => {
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

const css = await readFile(path.join(import.meta.dirname, 'Gauge.module.css'), 'utf8');
const meterCss = await readFile(
  path.join(import.meta.dirname, '../Meter/Meter.module.css'),
  'utf8',
);

describe('the Gauge stylesheet', () => {
  it('writes only into the component layer, with round ends on the progress track', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
    expect(declarationsOf(css, '.track')).toMatchObject({
      stroke: 'var(--ov-progress-track)',
      'stroke-linecap': 'round',
      fill: 'none',
    });
    expect(declarationsOf(css, '.fill')).toMatchObject({
      '--_tone': 'var(--ov-accent)',
      stroke: 'var(--_tone)',
      'stroke-linecap': 'round',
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
      expect(declarationsOf(css, `.fill[data-ov-tone='${tone}']`)['--_tone'], tone).toBe(
        declarationsOf(meterCss, `.part[data-ov-tone='${tone}']`)['--_fill'],
      );
    }
  });
});
