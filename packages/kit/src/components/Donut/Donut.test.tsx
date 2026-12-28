import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { DATA_COLORS } from '../../theme/dataColor';
import { Donut, type DonutPart, type DonutProps } from './Donut';
import * as examples from './Donut.examples';

const HEALTH: readonly DonutPart[] = [
  { label: 'Healthy', value: 18, tone: 'success' },
  { label: 'Draining', value: 2, tone: 'warning' },
  { label: 'Unhealthy', value: 2, tone: 'error' },
];

const arcs = () => [...document.querySelectorAll('[data-ov-part="arc"]')];
const dash = (arc: Element | undefined) =>
  (arc?.getAttribute('stroke-dasharray') ?? '').split(' ').map(Number);
const offset = (arc: Element | undefined) => Number(arc?.getAttribute('stroke-dashoffset'));
/** The ring of the default size: 128 px across, 14 px thick. */
const CIRCUMFERENCE = 2 * Math.PI * ((128 - 14) / 2);

describe('Donut', () => {
  it("is one image named by its label, the words in its middle and each part's words, figure and share", () => {
    render(<Donut label="Targets by health" parts={HEALTH} center="18/22" centerNote="healthy" />);
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe(
      'Targets by health, 18/22 healthy: Healthy 18 (82%); Draining 2 (9%); Unhealthy 2 (9%)',
    );
    expect(arcs().map((arc) => arc.getAttribute('data-ov-tip'))).toEqual([
      'Healthy 18 (82%)',
      'Draining 2 (9%)',
      'Unhealthy 2 (9%)',
    ]);
  });

  it('draws the arcs one after the other clockwise from the top, each as long as its share of the ring less a 2 px gap, in its tone', () => {
    render(<Donut label="Targets by health" parts={HEALTH} />);
    const [first, second, third] = arcs();
    expect(arcs().map((arc) => arc.getAttribute('data-ov-tone'))).toEqual([
      'success',
      'warning',
      'error',
    ]);
    expect(dash(first)[0]).toBeCloseTo((18 / 22) * CIRCUMFERENCE - 2, 2);
    expect(dash(first).reduce((sum, length) => sum + length, 0)).toBeCloseTo(CIRCUMFERENCE, 2);
    expect(offset(first)).toBe(0);
    expect(offset(second)).toBeCloseTo(-(18 / 22) * CIRCUMFERENCE, 2);
    expect(offset(third)).toBeCloseTo(-(20 / 22) * CIRCUMFERENCE, 2);
    expect(first?.getAttribute('transform')).toBe('rotate(-90 64 64)');
  });

  it('draws one part as the whole ring, with no gap', () => {
    render(
      <Donut label="Targets by health" parts={[{ label: 'Healthy', value: 3, tone: 'success' }]} />,
    );
    expect(dash(arcs()[0])[0]).toBeCloseTo(CIRCUMFERENCE, 2);
  });

  it('draws no arc for a part of zero, less or no number, and keeps it in the key with its figure', () => {
    render(
      <Donut
        label="Findings"
        legend="column"
        parts={[
          { label: 'Critical', value: 0, tone: 'red' },
          { label: 'Broken', value: Number.NaN, valueText: 'unknown', tone: 'gray' },
          { label: 'High', value: 2, tone: 'amber' },
        ]}
      />,
    );
    expect(arcs().map((arc) => arc.getAttribute('data-ov-tone'))).toEqual(['amber']);
    expect(screen.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'Critical0',
      'Brokenunknown',
      'High2',
    ]);
  });

  it('draws the empty track, named by its label and its middle alone, when the parts add up to nothing', () => {
    render(
      <Donut
        label="Findings"
        parts={[{ label: 'High', value: 0, tone: 'amber' }]}
        center="0"
        centerNote="findings"
      />,
    );
    expect(arcs()).toEqual([]);
    expect(document.querySelector('[data-ov-part="track"]')).not.toBeNull();
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe('Findings, 0 findings');
  });

  it('prints the figure and the word in its middle, and nothing when it has neither', () => {
    const { rerender } = render(
      <Donut label="Targets" parts={HEALTH} center="18/22" centerNote="healthy" />,
    );
    expect(document.querySelector('[data-ov-part="center"]')?.textContent).toBe('18/22healthy');
    rerender(<Donut label="Targets" parts={HEALTH} />);
    expect(document.querySelector('[data-ov-part="center"]')).toBeNull();
  });

  it('draws its key beside it, under it or not at all, and sizes its ring from the closed scale', () => {
    const { rerender, container } = render(<Donut label="Targets" parts={HEALTH} />);
    expect(screen.queryByRole('list')).toBeNull();
    expect(
      container.querySelector('[data-ov-part="donut-figure"]')?.getAttribute('data-ov-size'),
    ).toBe('128');
    rerender(<Donut label="Targets" parts={HEALTH} legend="column" size={160} />);
    expect(screen.getByRole('list').getAttribute('data-ov-layout')).toBe('column');
    expect(container.firstElementChild?.getAttribute('data-ov-legend')).toBe('column');
    expect(arcs()[0]?.getAttribute('stroke-width')).toBe('16');
    rerender(<Donut label="Targets" parts={HEALTH} legend="row" size={96} />);
    expect(screen.getByRole('list').getAttribute('data-ov-layout')).toBe('row');
    expect(arcs()[0]?.getAttribute('stroke-width')).toBe('10');
  });
});

describe('Donut props', () => {
  it('pass data attributes through but own the part name and the styling', () => {
    const Loose = Donut as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="Targets"
        parts={HEALTH}
        data-testid="probe"
        data-ov-part="overridden"
        role="button"
        className="restyled"
        style={{ width: 1 }}
      />,
    );
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('data-ov-part')).toBe('donut');
    expect(root.hasAttribute('role')).toBe(false);
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
  });

  it('is typed closed', () => {
    // @ts-expect-error the donut needs its accessible name
    const noLabel: DonutProps = { parts: [] };
    // @ts-expect-error parts are told apart by their tone, so each has one
    const untoned: DonutProps = { label: 'a', parts: [{ label: 'b', value: 1 }] };
    // @ts-expect-error the size comes from a closed scale
    const size: DonutProps = { label: 'a', parts: [], size: 150 };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: DonutProps = { label: 'a', parts: [], style: { width: 1 } };
    expect([noLabel, untoned, size, styled]).toHaveLength(4);
  });
});

describe('the Donut examples', () => {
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

const css = await readFile(path.join(import.meta.dirname, 'Donut.module.css'), 'utf8');
const meterCss = await readFile(
  path.join(import.meta.dirname, '../Meter/Meter.module.css'),
  'utf8',
);

describe('the Donut stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it("draws the track on the progress track, an arc in the accent until a tone selects another, and the middle's figure in 18/24 semibold over a muted 12/16 word", () => {
    expect(declarationsOf(css, '.track')).toMatchObject({
      fill: 'none',
      stroke: 'var(--ov-progress-track)',
    });
    expect(declarationsOf(css, '.arc')).toMatchObject({
      '--_tone': 'var(--ov-accent)',
      stroke: 'var(--_tone)',
      fill: 'none',
    });
    expect(declarationsOf(css, '.value')).toMatchObject({
      'font-size': 'var(--ov-fs-18)',
      'line-height': 'var(--ov-lh-24)',
      'font-weight': '600',
      'font-variant-numeric': 'tabular-nums',
    });
    expect(declarationsOf(css, '.note')).toMatchObject({
      color: 'var(--ov-fg-muted)',
      'font-size': 'var(--ov-fs-12)',
    });
  });

  // A donut and a Meter of the same tone say the same thing, as do their keys: their paints are one colour.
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
      expect(declarationsOf(css, `.arc[data-ov-tone='${tone}']`)['--_tone'], tone).toBe(
        declarationsOf(meterCss, `.part[data-ov-tone='${tone}']`)['--_fill'],
      );
    }
  });
});
