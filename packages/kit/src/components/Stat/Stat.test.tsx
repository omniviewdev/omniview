import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { Stat, StatStrip, type StatItem, type StatProps, type StatStripProps } from './Stat';
import * as examples from './Stat.examples';

const part = (root: ParentNode, name: string) =>
  root.querySelector<HTMLElement>(`[data-ov-part="${name}"]`);
const trend = (values: readonly number[]) => ({ label: 'Requests per second, last hour', values });

describe('Stat', () => {
  it('reads as its label, its value and unit, then its note', () => {
    const { container } = render(
      <Stat label="Memory reserved" value="18" unit="GiB" note="of 32 GiB" />,
    );
    expect(container.textContent).toBe('Memory reserved18GiBof 32 GiB');
    expect(part(container, 'label')?.textContent).toBe('Memory reserved');
    expect(part(container, 'value')?.textContent).toBe('18GiB');
    expect(part(container, 'unit')?.textContent).toBe('GiB');
    expect(part(container, 'note')?.textContent).toBe('of 32 GiB');
  });

  it('groups a number by thousands, keeps a text as given, and a zero is a value', () => {
    const { container, rerender } = render(<Stat label="Addresses" value={25814} />);
    expect(part(container, 'value')?.textContent).toBe('25,814');
    rerender(<Stat label="Accepted flows" value="9.2k" />);
    expect(part(container, 'value')?.textContent).toBe('9.2k');
    rerender(<Stat label="Blockers" value={0} />);
    expect(part(container, 'value')?.textContent).toBe('0');
  });

  it('draws a value that is absent, null or empty as the dash of a missing value named for it, without its unit or its tone', () => {
    for (const value of [undefined, null, '']) {
      const { container, unmount } = render(
        <Stat label="Rejected flows" value={value} unit="/s" tone="error" />,
      );
      expect(screen.getByRole('img', { name: 'No rejected flows' }).textContent).toBe('—');
      expect(part(container, 'unit')).toBeNull();
      expect(part(container, 'value')?.hasAttribute('data-ov-tone')).toBe(false);
      unmount();
    }
  });

  it('puts a tone on the value and on nothing else', () => {
    const { container } = render(
      <Stat label="Blockers" value={2} tone="error" note="must be fixed" />,
    );
    expect(part(container, 'value')?.getAttribute('data-ov-tone')).toBe('error');
    expect(container.querySelectorAll('[data-ov-tone]')).toHaveLength(1);
  });

  it('draws no note and no trend it was not given, and a trend as a sparkline named by what it spans, 96 px wide', () => {
    const { container, rerender } = render(<Stat label="Requests / s" value="1.2k" />);
    expect(part(container, 'note')).toBeNull();
    expect(part(container, 'sparkline')).toBeNull();
    rerender(
      <Stat
        label="Requests / s"
        value="1.2k"
        trend={{ ...trend([1, 2, 3]), tone: 'blue', max: 10 }}
      />,
    );
    const line = screen.getByRole('img', { name: 'Requests per second, last hour' });
    expect(line.getAttribute('data-ov-part')).toBe('sparkline');
    expect(line.getAttribute('data-ov-width')).toBe('96');
    expect(line.getAttribute('data-ov-tone')).toBe('blue');
  });
});

describe('StatStrip', () => {
  const REJECTED: StatItem = { label: 'Rejected flows / s', value: 412, tone: 'warning' };
  const TOTALS: readonly StatItem[] = [
    { label: 'Networks', value: 7, note: '32 segments' },
    { label: 'Address space in use', value: '37%' },
    REJECTED,
  ];

  it('is a group named by its label, holding a Stat for each item in order', () => {
    render(<StatStrip label="Network totals" items={TOTALS} />);
    const group = screen.getByRole('group', { name: 'Network totals' });
    expect(
      [...group.querySelectorAll('[data-ov-part="stat"]')].map(
        (stat) => part(stat, 'label')?.textContent,
      ),
    ).toEqual(['Networks', 'Address space in use', 'Rejected flows / s']);
    expect(part(group, 'value')?.textContent).toBe('7');
  });

  it('fits as many columns as there is room for by default, or as many as it is given', () => {
    const { rerender } = render(<StatStrip label="Totals" items={TOTALS} />);
    expect(screen.getByRole('group').hasAttribute('data-ov-columns')).toBe(false);
    rerender(<StatStrip label="Totals" items={TOTALS} columns={3} />);
    expect(screen.getByRole('group').getAttribute('data-ov-columns')).toBe('3');
  });

  it('draws trends only when every item has one of two samples or more, so the values of a row line up', () => {
    const all = TOTALS.map((item) => ({ ...item, trend: trend([1, 2, 3]) }));
    const { rerender } = render(<StatStrip label="Totals" items={all} />);
    expect(screen.getAllByRole('img', { name: 'Requests per second, last hour' })).toHaveLength(3);
    rerender(<StatStrip label="Totals" items={[...all.slice(0, 2), REJECTED]} />);
    expect(screen.queryAllByRole('img', { name: 'Requests per second, last hour' })).toHaveLength(
      0,
    );
    rerender(
      <StatStrip label="Totals" items={[...all.slice(0, 2), { ...REJECTED, trend: trend([4]) }]} />,
    );
    expect(screen.queryAllByRole('img', { name: 'Requests per second, last hour' })).toHaveLength(
      0,
    );
  });

  it('draws nothing without an item', () => {
    const { container } = render(<StatStrip label="Totals" items={[]} />);
    expect(container.innerHTML).toBe('');
  });
});

describe('Stat props', () => {
  it('pass data attributes through but own the part name and the styling', () => {
    const LooseStat = Stat as unknown as (props: Record<string, unknown>) => ReactElement;
    const LooseStrip = StatStrip as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <>
        <LooseStat
          label="A"
          value={1}
          data-testid="stat"
          data-ov-part="overridden"
          role="button"
          className="restyled"
          style={{ width: 1 }}
          tabIndex={0}
        />
        <LooseStrip
          label="B"
          items={[{ label: 'C', value: 2 }]}
          data-testid="strip"
          data-ov-part="overridden"
          role="list"
          aria-label="Other"
          className="restyled"
          style={{ width: 1 }}
        />
      </>,
    );
    const stat = screen.getByTestId('stat');
    expect(stat.getAttribute('data-ov-part')).toBe('stat');
    expect(stat.hasAttribute('role')).toBe(false);
    expect(stat.hasAttribute('tabindex')).toBe(false);
    const strip = screen.getByTestId('strip');
    expect(strip.getAttribute('data-ov-part')).toBe('stat-strip');
    expect(strip.getAttribute('role')).toBe('group');
    expect(strip.getAttribute('aria-label')).toBe('B');
    for (const root of [stat, strip]) {
      expect(root.getAttribute('class')).not.toContain('restyled');
      expect(root.hasAttribute('style')).toBe(false);
    }
  });

  it('is typed closed', () => {
    // @ts-expect-error a value says what it is
    const unnamed: StatProps = { value: 1 };
    // @ts-expect-error a tone is a state of the design, never a colour
    const colour: StatProps = { label: 'a', value: 1, tone: 'blue' };
    // @ts-expect-error a trend is samples, never a drawing of the caller's
    const drawing: StatProps = { label: 'a', value: 1, trend: { label: 'b', values: '1,2' } };
    // @ts-expect-error the strip needs its accessible name
    const noLabel: StatStripProps = { items: [] };
    // @ts-expect-error the columns come from a closed set
    const columns: StatStripProps = { label: 'a', items: [], columns: 7 };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: StatStripProps = { label: 'a', items: [], style: { width: 1 } };
    expect([unnamed, colour, drawing, noLabel, columns, styled]).toHaveLength(6);
  });
});

describe('the Stat examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(container.querySelectorAll('[data-ov-part="stat"]').length, name).toBeGreaterThan(0);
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

const css = await readFile(path.join(import.meta.dirname, 'Stat.module.css'), 'utf8');
/** The declarations of a rule outside any query, for a selector that a container query restyles too. */
const base = (selector: string) =>
  cssRules(css).find((rule) => rule.context.length === 1 && rule.selector === selector)
    ?.declarations;

describe('the Stat stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('is a column 4 px apart: the label and the note muted 12/16, the value 18/24 semibold in the figures of a table, its unit muted 12/16', () => {
    expect(declarationsOf(css, '.stat')).toMatchObject({
      display: 'flex',
      'flex-direction': 'column',
      gap: 'var(--ov-spacing-4)',
      'font-size': 'var(--ov-fs-12)',
      'line-height': 'var(--ov-lh-16)',
    });
    expect(declarationsOf(css, '.label')).toMatchObject({ color: 'var(--ov-fg-muted)' });
    expect(declarationsOf(css, '.note')).toMatchObject({ color: 'var(--ov-fg-muted)' });
    expect(declarationsOf(css, '.value')).toMatchObject({
      'font-size': 'var(--ov-fs-18)',
      'font-weight': '600',
      'line-height': 'var(--ov-lh-24)',
      'font-variant-numeric': 'tabular-nums',
      'align-items': 'baseline',
      gap: '0 var(--ov-spacing-4)',
    });
    expect(declarationsOf(css, '.unit')).toMatchObject({
      color: 'var(--ov-fg-muted)',
      'font-size': 'var(--ov-fs-12)',
      'font-weight': '400',
    });
  });

  it('colours a toned value with the state colours of the kit', () => {
    expect(declarationsOf(css, ".value[data-ov-tone='success']").color).toBe(
      'var(--ov-success-fg)',
    );
    expect(declarationsOf(css, ".value[data-ov-tone='warning']").color).toBe(
      'var(--ov-warning-fg)',
    );
    expect(declarationsOf(css, ".value[data-ov-tone='error']").color).toBe('var(--ov-error-fg)');
    expect(declarationsOf(css, ".value[data-ov-tone='info']").color).toBe('var(--ov-link)');
    expect(declarationsOf(css, ".value[data-ov-tone='muted']").color).toBe('var(--ov-fg-muted)');
  });

  it('lays a strip out in as many columns as fit at 140 px, 20 px apart and 12 px between rows; only a strip of fixed columns is a container', () => {
    expect(declarationsOf(css, '.grid')).toMatchObject({
      display: 'grid',
      'grid-template-columns': 'repeat(auto-fit, minmax(min(140px, 100%), 1fr))',
      gap: 'var(--ov-spacing-12) var(--ov-spacing-20)',
      'padding-block': 'var(--ov-spacing-8)',
    });
    expect(declarationsOf(css, '.strip[data-ov-columns]')['container-type']).toBe('inline-size');
    expect(
      cssRules(css)
        .filter((rule) => rule.declarations['container-type'] !== undefined)
        .map((rule) => rule.selector),
    ).toEqual(['.strip[data-ov-columns]']);
  });

  it('steps fixed columns down by the width of the strip: 6 and 5 to 3, 4 and 3 to 2, at the widths of the mock', () => {
    for (const columns of [2, 3, 4, 5, 6]) {
      expect(
        base(`.strip[data-ov-columns='${String(columns)}'] > .grid`)?.['grid-template-columns'],
      ).toBe(`repeat(${String(columns)}, minmax(0, 1fr))`);
    }

    expect(
      declarationsOf(css, ".strip[data-ov-columns='6'] > .grid", 'width < 940px')[
        'grid-template-columns'
      ],
    ).toBe('repeat(3, minmax(0, 1fr))');
    expect(
      declarationsOf(css, ".strip[data-ov-columns='5'] > .grid", 'width < 780px')[
        'grid-template-columns'
      ],
    ).toBe('repeat(3, minmax(0, 1fr))');
    expect(
      declarationsOf(css, ".strip[data-ov-columns='4'] > .grid", 'width < 620px')[
        'grid-template-columns'
      ],
    ).toBe('repeat(2, minmax(0, 1fr))');
    expect(
      declarationsOf(css, ".strip[data-ov-columns='3'] > .grid", 'width < 460px')[
        'grid-template-columns'
      ],
    ).toBe('repeat(2, minmax(0, 1fr))');
  });
});

it('says that a number is not known with the quiet sign, never as none', () => {
  render(
    <StatStrip
      label="Totals"
      items={[{ label: 'Nodes', state: 'unknown', reason: 'Not read yet' }]}
    />,
  );
  expect(screen.getByRole('img').getAttribute('aria-label')).toBe('Not known: Not read yet');
});
