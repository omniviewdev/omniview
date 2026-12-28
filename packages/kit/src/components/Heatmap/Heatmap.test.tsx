import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { DATA_COLORS } from '../../theme/dataColor';
import { Heatmap, type HeatmapCell, type HeatmapProps } from './Heatmap';
import * as examples from './Heatmap.examples';

const cells = () => [...document.querySelectorAll('[data-ov-part="cell"]')];
const steps = () => cells().map((cell) => cell.getAttribute('data-ov-step'));
const VALUES: readonly HeatmapCell[] = [0, 2, 5, 9, 10, null].map((value, index) => ({
  label: `Cell ${String(index)}: ${String(value)}`,
  value,
}));

describe('Heatmap', () => {
  it('is one image named by its label and the range of its values, a cell for each with its words as the tip', () => {
    render(<Heatmap label="Pushes by day" cells={VALUES} />);
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe('Pushes by day, 0 to 10');
    expect(cells().map((cell) => cell.getAttribute('data-ov-tip'))).toEqual(
      VALUES.map((cell) => cell.label),
    );
  });

  it('shades a value in one of five steps from the bottom of the ramp to its top, the bottom as the empty cell and no value as no data', () => {
    const { rerender } = render(
      <Heatmap
        label="Pushes"
        cells={[...VALUES, { label: 'absent' }, { label: 'not a number', value: Number.NaN }]}
      />,
    );
    expect(steps()).toEqual(['0', '1', '3', '5', '5', 'none', 'none', 'none']);
    rerender(<Heatmap label="Pushes" min={2} max={20} cells={VALUES} />);
    expect(steps()).toEqual(['0', '0', '1', '2', '3', 'none']);
  });

  it('colours a state cell by its tone, at full strength, off the ramp', () => {
    render(
      <Heatmap
        label="Runs"
        cells={[
          { label: 'Run 1: passed', tone: 'success' },
          { label: 'Run 2: failed', tone: 'error' },
        ]}
      />,
    );
    expect(
      cells().map((cell) => [cell.getAttribute('data-ov-tone'), cell.getAttribute('data-ov-step')]),
    ).toEqual([
      ['success', null],
      ['error', null],
    ]);
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe('Runs');
  });

  it('lays labelled rows on shared columns, names their shape, and puts the labels under their columns in a row after the last', () => {
    render(
      <Heatmap
        label="Requests by member and hour"
        rows={[
          {
            label: 'api',
            cells: [
              { label: 'a0', value: 1 },
              { label: 'a1', value: 4 },
              { label: 'a2', value: 2 },
            ],
          },
          {
            label: 'web',
            cells: [
              { label: 'w0', value: 3 },
              { label: 'w1', value: null },
              { label: 'w2', value: 0 },
            ],
          },
        ]}
        ticks={[
          { at: 0, label: '00:00' },
          { at: 2, label: '02:00' },
        ]}
      />,
    );
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe(
      'Requests by member and hour, 2 rows by 3 columns, 0 to 4',
    );
    expect(
      [...document.querySelectorAll('[data-ov-part="row-label"]')].map((node) => node.textContent),
    ).toEqual(['api', 'web']);
    expect(
      document
        .querySelector<HTMLElement>('[data-ov-part="grid"]')
        ?.style.getPropertyValue('--_columns'),
    ).toBe('3');
    expect(
      [...document.querySelectorAll<HTMLElement>('[data-ov-part="tick"]')].map((tick) => [
        tick.textContent,
        tick.style.getPropertyValue('--_row'),
        tick.style.getPropertyValue('--_at'),
      ]),
    ).toEqual([
      ['00:00', '3', '2'],
      ['02:00', '3', '4'],
    ]);
  });

  it('wraps flowing cells on lines of `columns`, and labels no column when the cells flow freely', () => {
    const many = Array.from({ length: 10 }, (_, index) => ({ label: String(index), value: index }));
    const { rerender } = render(
      <Heatmap label="Blocks" columns={4} cells={many} ticks={[{ at: 1, label: 'b' }]} />,
    );
    expect(
      document
        .querySelector<HTMLElement>('[data-ov-part="cells"]')
        ?.style.getPropertyValue('--_columns'),
    ).toBe('4');
    expect(
      document
        .querySelector<HTMLElement>('[data-ov-part="tick"]')
        ?.style.getPropertyValue('--_row'),
    ).toBe('4');
    rerender(<Heatmap label="Blocks" cells={many} ticks={[{ at: 1, label: 'b' }]} />);
    expect(document.querySelector('[data-ov-part="tick"]')).toBeNull();
  });

  it("draws the key of the ramp with its ends in the caller's words, its hue and its size", () => {
    render(
      <Heatmap
        label="Use"
        hue="green"
        size="tall"
        legend
        max={100}
        format={(value) => `${String(value)}%`}
        cells={VALUES}
      />,
    );
    const root = screen.getByRole('img');
    expect(root.getAttribute('data-ov-hue')).toBe('green');
    expect(root.getAttribute('data-ov-size')).toBe('tall');
    expect(document.querySelector('[data-ov-part="ramp"]')?.textContent).toBe('0%100%');
    expect(document.querySelectorAll('[data-ov-part="ramp"] [data-ov-step]')).toHaveLength(5);
  });
});

describe('Heatmap props', () => {
  it('pass data attributes through but own the role, the name and the styling', () => {
    const Loose = Heatmap as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="Use"
        cells={[]}
        data-testid="probe"
        data-ov-part="overridden"
        role="grid"
        className="restyled"
        style={{ width: 1 }}
      />,
    );
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('role')).toBe('img');
    expect(root.getAttribute('data-ov-part')).toBe('heatmap');
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
  });

  it('is typed closed', () => {
    // @ts-expect-error the cells flow or are in rows, never both
    const both: HeatmapProps = { label: 'a', cells: [], rows: [] };
    // @ts-expect-error labelled rows have their own columns
    const columns: HeatmapProps = { label: 'a', rows: [], columns: 4 };
    // @ts-expect-error the ramp is a data hue
    const hue: HeatmapProps = { label: 'a', cells: [], hue: 'success' };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: HeatmapProps = { label: 'a', cells: [], style: { width: 1 } };
    expect([both, columns, hue, styled]).toHaveLength(4);
  });
});

describe('the Heatmap examples', () => {
  it('makes each rollout state readable without hover, mounting details only while expanded', () => {
    render(<examples.Rollout />);
    const trigger = screen.getByRole('button', { name: /ready/u });
    expect(screen.queryByRole('list')).toBeNull();
    fireEvent.click(trigger);
    expect(screen.getAllByRole('listitem').map((item) => item.textContent)).toContain(
      'checkout-11: Failed',
    );
    expect(screen.getAllByRole('listitem')).toHaveLength(cells().length);
    fireEvent.click(trigger);
    expect(screen.queryByRole('list')).toBeNull();
  });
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

const css = await readFile(path.join(import.meta.dirname, 'Heatmap.module.css'), 'utf8');
const meterCss = await readFile(
  path.join(import.meta.dirname, '../Meter/Meter.module.css'),
  'utf8',
);

describe('the Heatmap stylesheet', () => {
  it('writes only into the component layer, with the empty cell on the progress track and no data as an outline', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
    expect(declarationsOf(css, '.cell')).toMatchObject({
      'background-color': 'var(--ov-progress-track)',
    });
    expect(declarationsOf(css, ".cell[data-ov-step='none']")).toMatchObject({
      border: '1px solid var(--ov-border-subtle)',
      'background-color': 'transparent',
    });
  });

  it('paints a state as a Meter part of that tone is filled, and the ramp in its data hue', () => {
    for (const tone of ['success', 'warning', 'error', 'info', 'muted', 'neutral']) {
      expect(declarationsOf(css, `.cell[data-ov-tone='${tone}']`)['background-color'], tone).toBe(
        declarationsOf(meterCss, `.part[data-ov-tone='${tone}']`)['--_fill'],
      );
    }

    for (const hue of DATA_COLORS) {
      expect(declarationsOf(css, `.root[data-ov-hue='${hue}']`)['--_hue'], hue).toBe(
        `var(--ov-data-${hue})`,
      );
    }
  });
});
