import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { DATA_COLORS } from '../../theme/dataColor';
import { LinkProvider, type PageLinkTarget } from '../Link';
import { BarList, type BarListProps, type BarListRow } from './BarList';
import * as examples from './BarList.examples';

const FULLEST: BarListRow = { label: 'app-private-1b', value: 84, valueText: '84%', tone: 'error' };
const NEXT: BarListRow = { label: 'app-private-1a', value: 70, valueText: '70%', tone: 'warning' };
const ROWS: readonly BarListRow[] = [
  FULLEST,
  NEXT,
  { label: 'data-private-1a', value: 42, valueText: '42%', tone: 'success' },
];

const findings = (label: string, errors: number, warnings: number): BarListRow => ({
  label,
  valueText: `${String(errors)} · ${String(warnings)}`,
  parts: [
    { label: 'Errors', value: errors, tone: 'error' },
    { label: 'Warnings', value: warnings, tone: 'warning' },
  ],
});

const rows = () => screen.getAllByRole('listitem');
const sizes = () =>
  rows().map((row) =>
    row.querySelector<HTMLElement>('[data-ov-part="fill"]')?.style.getPropertyValue('--_size'),
  );

describe('BarList rows in parts', () => {
  const fills = (index: number) =>
    [...(rows()[index]?.querySelectorAll<HTMLElement>('[data-ov-part="fill"]') ?? [])].map(
      (fill) => [
        fill.getAttribute('data-ov-tone'),
        fill.style.getPropertyValue('--_start'),
        fill.style.getPropertyValue('--_size'),
      ],
    );

  it('draw the parts one after the other in their tones, each as long as its amount on the scale of the largest total', () => {
    render(<BarList label="Findings" rows={[findings('a', 2, 3), findings('b', 0, 1)]} />);
    expect(fills(0)).toEqual([
      ['error', '0', '40'],
      ['warning', '40', '60'],
    ]);
    expect(fills(1)).toEqual([['warning', '0', '20']]);
  });

  it("name the bar by each part's words and figure, tip each segment the same, and keep the figure at the end of the row", () => {
    render(<BarList label="Findings" rows={[findings('a', 2, 3)]} />);
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe('Errors 2, Warnings 3');
    expect(
      [...document.querySelectorAll('[data-ov-part="fill"]')].map((fill) =>
        fill.getAttribute('data-ov-tip'),
      ),
    ).toEqual(['Errors 2', 'Warnings 3']);
    expect(rows()[0]?.textContent).toBe('a2 · 3');
  });

  it('name a linked row by its label and its parts', () => {
    render(
      <LinkProvider handler={{ hrefOf: () => '#/member/a', onOpen: () => undefined }}>
        <BarList
          label="Findings"
          rows={[{ ...findings('a', 2, 3), to: { page: 'member', params: { id: 'a' } } }]}
        />
      </LinkProvider>,
    );
    expect(screen.getByRole('link').getAttribute('aria-label')).toBe('a Errors 2, Warnings 3');
  });

  it('name a row whose parts are none by its figure, the bar and the link', () => {
    render(
      <LinkProvider handler={{ hrefOf: () => '#/member/idle', onOpen: () => undefined }}>
        <BarList
          label="Findings"
          rows={[
            {
              label: 'idle',
              parts: [],
              valueText: '0 findings',
              to: { page: 'member', params: { id: 'idle' } },
            },
          ]}
        />
      </LinkProvider>,
    );
    expect(screen.getByRole('img').getAttribute('aria-label')).toBe('0 findings');
    expect(screen.getByRole('link').getAttribute('aria-label')).toBe('idle 0 findings');
  });

  it('are typed apart from rows of one amount', () => {
    // @ts-expect-error a row is one amount or its parts, never both
    const both: BarListRow = { label: 'a', value: 1, parts: [] };
    expect(both).toBeDefined();
  });
});

describe('BarList', () => {
  it('is a list named by its label, a row for each, read as its label and its figure: the track is hidden from assistive technology', () => {
    render(<BarList label="Address pressure" rows={ROWS} max={100} />);
    expect(screen.getByRole('list', { name: 'Address pressure' })).toBeTruthy();
    expect(rows().map((row) => row.textContent)).toEqual([
      'app-private-1b84%',
      'app-private-1a70%',
      'data-private-1a42%',
    ]);
    for (const row of rows()) {
      expect(row.querySelector('[data-ov-part="track"]')?.getAttribute('aria-hidden')).toBe('true');
    }
  });

  it('draws each amount as its share of max, and the largest amount fills the track when there is no max', () => {
    const { rerender } = render(<BarList label="Address pressure" rows={ROWS} max={100} />);
    expect(sizes()).toEqual(['84', '70', '42']);
    rerender(<BarList label="Address pressure" rows={ROWS} />);
    expect(sizes()).toEqual(['100', '83.333', '50']);
  });

  it('keeps an amount beyond the scale on the track, and draws an empty track for one that is not a number or below zero', () => {
    render(
      <BarList
        label="Use"
        max={100}
        rows={[
          { label: 'over', value: 140 },
          { label: 'below', value: -5 },
          { label: 'broken', value: Number.NaN, valueText: 'unknown' },
        ]}
      />,
    );
    expect(sizes()).toEqual(['100', '0', '0']);
  });

  it('draws an empty track for every row when nothing is above zero', () => {
    render(
      <BarList
        label="Use"
        rows={[
          { label: 'idle', value: 0 },
          { label: 'unknown', value: Number.NaN, valueText: '—' },
        ]}
      />,
    );
    expect(sizes()).toEqual(['0', '0']);
  });

  it('prints the amount grouped by thousands when the caller gives no figure', () => {
    render(<BarList label="Requests by rule" rows={[{ label: 'default', value: 12840 }]} />);
    expect(rows().map((row) => row.querySelector('[data-ov-part="value"]')?.textContent)).toEqual([
      '12,840',
    ]);
  });

  it('gives each fill its tone, and each label its whole text as the tip', () => {
    render(<BarList label="Address pressure" rows={ROWS} max={100} />);
    expect(
      rows().map((row) => row.querySelector('[data-ov-part="fill"]')?.getAttribute('data-ov-tone')),
    ).toEqual(['error', 'warning', 'success']);
    expect(
      rows().map((row) => row.querySelector('[data-ov-part="label"]')?.getAttribute('data-ov-tip')),
    ).toEqual(['app-private-1b', 'app-private-1a', 'data-private-1a']);
  });

  it('sets its labels in the code face when they are identifiers', () => {
    const { rerender } = render(<BarList label="Address pressure" rows={ROWS} />);
    expect(screen.getByRole('list').hasAttribute('data-ov-mono')).toBe(false);
    rerender(<BarList label="Address pressure" rows={ROWS} mono />);
    expect(screen.getByRole('list').getAttribute('data-ov-mono')).toBe('true');
  });

  it('makes a row with a destination one link: its label, bar and figure, one Tab stop that opens the destination', () => {
    const onOpen = vi.fn();
    const handler = {
      hrefOf: (target: PageLinkTarget) => `#/${target.page}/${target.params?.id ?? ''}`,
      onOpen,
    };
    render(
      <LinkProvider handler={handler}>
        <BarList
          label="Address pressure"
          max={100}
          rows={[{ ...FULLEST, to: { page: 'segment', params: { id: 'app-private-1b' } } }, NEXT]}
        />
      </LinkProvider>,
    );
    const link = screen.getByRole('link', { name: 'app-private-1b 84%' });
    expect(link.getAttribute('href')).toBe('#/segment/app-private-1b');
    expect(link.querySelector('[data-ov-part="track"]')).not.toBeNull();
    expect(screen.getAllByRole('link')).toHaveLength(1);
    fireEvent.click(link);
    expect(onOpen).toHaveBeenCalledWith(
      { page: 'segment', params: { id: 'app-private-1b' } },
      expect.objectContaining({ type: 'click' }),
    );
  });

  it('draws nothing without a row', () => {
    const { container } = render(<BarList label="Address pressure" rows={[]} />);
    expect(container.innerHTML).toBe('');
  });
});

describe('BarList props', () => {
  it('pass data attributes through but own the role, the name, the part name and the styling', () => {
    const Loose = BarList as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="Pressure"
        rows={ROWS}
        data-testid="probe"
        data-ov-part="overridden"
        role="menu"
        aria-label="Other"
        className="restyled"
        style={{ width: 1 }}
      />,
    );
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('role')).toBe('list');
    expect(root.getAttribute('aria-label')).toBe('Pressure');
    expect(root.getAttribute('data-ov-part')).toBe('bar-list');
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
  });

  it('is typed closed', () => {
    // @ts-expect-error the list needs its accessible name
    const noLabel: BarListProps = { rows: [] };
    // @ts-expect-error a row says what it measures
    const unnamed: BarListProps = { label: 'a', rows: [{ value: 1 }] };
    // @ts-expect-error a tone is a state or a data hue, never a colour
    const colour: BarListProps = { label: 'a', rows: [{ label: 'b', value: 1, tone: '#ff0000' }] };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: BarListProps = { label: 'a', rows: [], style: { width: 1 } };
    expect([noLabel, unnamed, colour, styled]).toHaveLength(4);
  });
});

describe('the BarList examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('listitem').length, name).toBeGreaterThan(0);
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

const css = await readFile(path.join(import.meta.dirname, 'BarList.module.css'), 'utf8');
const meterCss = await readFile(
  path.join(import.meta.dirname, '../Meter/Meter.module.css'),
  'utf8',
);

describe('the BarList stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('shares its columns among the rows: labels as wide as the longest up to 40 % of the list, the track the rest, the figures as wide as the longest, 12 px apart', () => {
    expect(declarationsOf(css, '.root')).toMatchObject({
      display: 'grid',
      'grid-template-columns': 'fit-content(40%) minmax(60px, 1fr) auto',
      'column-gap': 'var(--ov-spacing-12)',
      'font-size': 'var(--ov-fs-12)',
      'line-height': 'var(--ov-lh-16)',
    });
    expect(declarationsOf(css, '.row')).toMatchObject({
      display: 'grid',
      'grid-column': '1 / -1',
      'grid-template-columns': 'subgrid',
      'padding-block': 'var(--ov-spacing-4)',
    });
    expect(declarationsOf(css, '.row > [data-ov-action]')).toMatchObject({
      display: 'grid',
      'grid-column': '1 / -1',
      'grid-template-columns': 'subgrid',
      color: 'inherit',
      'text-decoration': 'none',
    });
  });

  it('draws the track 8 px high on the progress track, its fill the accent until a tone selects another, and the figure muted at the end of its column', () => {
    expect(declarationsOf(css, '.track')).toMatchObject({
      'block-size': '8px',
      'border-radius': 'var(--ov-radius-mark)',
      'background-color': 'var(--ov-progress-track)',
      overflow: 'hidden',
    });
    expect(declarationsOf(css, '.fill')).toMatchObject({
      '--_fill': 'var(--ov-accent)',
      'inline-size': 'calc(var(--_size, 0) * 1%)',
      'background-color': 'var(--_fill)',
    });
    expect(declarationsOf(css, '.value')).toMatchObject({
      color: 'var(--ov-fg-muted)',
      'text-align': 'end',
      'font-variant-numeric': 'tabular-nums',
      'white-space': 'nowrap',
    });
    expect(declarationsOf(css, '.label')).toMatchObject({
      overflow: 'hidden',
      'text-overflow': 'ellipsis',
      'white-space': 'nowrap',
    });
  });

  // A bar of a list and a Meter of the same tone say the same thing: their fills are one colour.
  it('fills each tone as a Meter part of that tone is filled', () => {
    for (const tone of [
      'success',
      'warning',
      'error',
      'info',
      'muted',
      'neutral',
      ...DATA_COLORS,
    ]) {
      expect(declarationsOf(css, `.fill[data-ov-tone='${tone}']`)['--_fill'], tone).toBe(
        declarationsOf(meterCss, `.part[data-ov-tone='${tone}']`)['--_fill'],
      );
    }
  });
});
