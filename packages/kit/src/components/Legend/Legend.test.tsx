import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { DATA_COLORS } from '../../theme/dataColor';
import { Legend, type LegendProps } from './Legend';
import * as examples from './Legend.examples';

const items = () => screen.getAllByRole('listitem');

describe('Legend content', () => {
  it('is a list of items, each a mark and its words, named by its label when it has one', () => {
    const { rerender } = render(
      <Legend
        items={[
          { label: 'Ingress', tone: 'blue' },
          { label: 'Egress', tone: 'green' },
        ]}
      />,
    );
    expect(screen.getByRole('list').hasAttribute('aria-label')).toBe(false);
    expect(items().map((item) => item.textContent)).toEqual(['Ingress', 'Egress']);
    rerender(<Legend label="Traffic" items={[{ label: 'Ingress', tone: 'blue' }]} />);
    expect(screen.getByRole('list', { name: 'Traffic' })).toBeTruthy();
  });

  it('prints a figure after the words: a number grouped by thousands, a text as given, nothing when there is none', () => {
    render(
      <Legend
        items={[
          { label: 'Requests', value: 12345 },
          { label: 'Fargate', value: '62 tasks' },
          { label: 'Zero', value: 0 },
          { label: 'Bare' },
          { label: 'Blank', value: '' },
        ]}
      />,
    );
    const figures = items().map(
      (item) => item.querySelector('[data-ov-part="value"]')?.textContent ?? null,
    );
    expect(figures).toEqual(['12,345', '62 tasks', '0', null, null]);
  });

  it("hides the marks from assistive technology, so an item is read as its words; the tone and the shape are the mark's, square and neutral by default", () => {
    render(
      <Legend items={[{ label: 'Plain' }, { label: 'Forecast', tone: 'amber', mark: 'dashed' }]} />,
    );
    const [plain, forecast] = items().map((item) =>
      item.querySelector<HTMLElement>('[data-ov-part="mark"]'),
    );
    expect(plain?.getAttribute('aria-hidden')).toBe('true');
    expect(plain?.getAttribute('data-ov-mark')).toBe('square');
    expect(plain?.getAttribute('data-ov-tone')).toBe('neutral');
    expect(forecast?.getAttribute('data-ov-mark')).toBe('dashed');
    expect(forecast?.getAttribute('data-ov-tone')).toBe('amber');
    expect(
      items().map((item) => item.querySelector('[data-ov-part="label"]')?.textContent),
    ).toEqual(['Plain', 'Forecast']);
  });

  it('lays its items in a row by default, or in a column', () => {
    const { rerender } = render(<Legend items={[{ label: 'A' }]} />);
    expect(screen.getByRole('list').getAttribute('data-ov-layout')).toBe('row');
    rerender(<Legend items={[{ label: 'A' }]} layout="column" />);
    expect(screen.getByRole('list').getAttribute('data-ov-layout')).toBe('column');
  });

  it('on one line, tips the words that may be cut on the whole item, where the keyboard finds them too', () => {
    const key = [{ label: 'Known issues', value: 2 }];
    const { rerender } = render(<Legend layout="line" items={key} />);
    expect(screen.getByRole('list').getAttribute('data-ov-layout')).toBe('line');
    expect(items()[0]?.getAttribute('data-ov-tip')).toBe('Known issues');
    rerender(<Legend layout="line" items={key} onSelect={() => undefined} />);
    expect(screen.getByRole('button').getAttribute('data-ov-tip')).toBe('Known issues');
    expect(items()[0]?.hasAttribute('data-ov-tip')).toBe(false);
    rerender(<Legend items={key} />);
    expect(items()[0]?.hasAttribute('data-ov-tip')).toBe(false);
  });

  it('keeps the focus on its item when one before it leaves, also with two of one name', () => {
    const key = ['New', 'Fixed', 'Fixed', 'Removed'].map((label) => ({ label }));
    const { rerender } = render(<Legend items={key} onSelect={() => undefined} />);
    const last = screen.getByRole('button', { name: 'Removed' });
    last.focus();
    rerender(<Legend items={key.slice(1)} onSelect={() => undefined} />);
    expect(document.activeElement).toBe(last);
    expect(last.textContent).toBe('Removed');
    expect(screen.getAllByRole('button')).toHaveLength(3);
  });

  it('is not interactive without onSelect; with it each item is a toggle that reports its id, or its label', () => {
    const pressed: string[] = [];
    const { rerender } = render(
      <Legend
        items={[
          { id: 'new', label: 'New', value: 26 },
          { label: 'Fixed', value: 5 },
        ]}
      />,
    );
    expect(screen.queryAllByRole('button')).toEqual([]);
    rerender(
      <Legend
        items={[
          { id: 'new', label: 'New', value: 26 },
          { label: 'Fixed', value: 5 },
        ]}
        selected="new"
        onSelect={(id) => {
          pressed.push(id);
        }}
      />,
    );
    const buttons = screen.getAllByRole('button');
    expect(buttons.map((button) => button.getAttribute('aria-pressed'))).toEqual(['true', 'false']);
    expect(items().map((item) => item.getAttribute('data-ov-dimmed'))).toEqual([null, 'true']);
    for (const button of buttons) {
      fireEvent.click(button);
    }

    expect(pressed).toEqual(['new', 'Fixed']);
  });

  it('dims nothing when the chosen id names no item', () => {
    render(<Legend items={[{ label: 'New' }]} selected="gone" onSelect={() => undefined} />);
    expect(items()[0]?.hasAttribute('data-ov-dimmed')).toBe(false);
    expect(screen.getByRole('button').getAttribute('aria-pressed')).toBe('false');
  });

  it('draws nothing without an item', () => {
    const { container } = render(<Legend items={[]} label="Empty" />);
    expect(container.innerHTML).toBe('');
  });
});

describe('Legend props', () => {
  it('pass data attributes through but own the role, the part name and the styling', () => {
    const Loose = Legend as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        items={[{ label: 'A' }]}
        data-testid="probe"
        data-ov-part="overridden"
        role="menu"
        className="restyled"
        style={{ width: 1 }}
        tabIndex={0}
      />,
    );
    const root = screen.getByTestId('probe');
    expect(root.tagName).toBe('UL');
    expect(root.getAttribute('role')).toBe('list');
    expect(root.getAttribute('data-ov-part')).toBe('legend');
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
    expect(root.hasAttribute('tabindex')).toBe(false);
  });

  it('is typed closed', () => {
    // @ts-expect-error every item names what its mark stands for
    const unnamed: LegendProps = { items: [{ tone: 'blue' }] };
    // @ts-expect-error a mark comes from a closed set of shapes
    const shape: LegendProps = { items: [{ label: 'a', mark: 'star' }] };
    // @ts-expect-error a tone is a state or a data hue, never a colour
    const colour: LegendProps = { items: [{ label: 'a', tone: '#ff0000' }] };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: LegendProps = { items: [], style: { width: 1 } };
    expect([unnamed, shape, colour, styled]).toHaveLength(4);
  });
});

describe('the Legend examples', () => {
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

const css = await readFile(path.join(import.meta.dirname, 'Legend.module.css'), 'utf8');
const meterCss = await readFile(
  path.join(import.meta.dirname, '../Meter/Meter.module.css'),
  'utf8',
);

describe('the Legend stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('keeps the colour of its marks under forced colours, as the plot it explains does', () => {
    expect(declarationsOf(css, '.mark')['forced-color-adjust']).toBe('none');
  });

  // A key and its chart are read together: the mark of a tone has to be the colour a Meter (a StackBar's track) fills that tone with.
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
      expect(declarationsOf(css, `.mark[data-ov-tone='${tone}']`)['--_tone'], tone).toBe(
        declarationsOf(meterCss, `.part[data-ov-tone='${tone}']`)['--_fill'],
      );
    }
  });
});
