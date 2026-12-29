import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules } from '../../../scripts/cssRules.ts';
import { shares, StackBar, type StackBarPart, type StackBarProps } from './StackBar';
import * as examples from './StackBar.examples';

const ZONES: readonly StackBarPart[] = [
  { label: 'zone-a', value: 7, tone: 'blue' },
  { label: 'zone-b', value: 6, tone: 'purple' },
  { label: 'zone-c', value: 5, tone: 'cyan' },
];

const bar = () => screen.getByRole('img');
const segments = () => [...bar().querySelectorAll<HTMLElement>('[data-ov-part="part"]')];
const size = (segment: HTMLElement | undefined) => segment?.style.getPropertyValue('--_size');

describe('StackBar shares', () => {
  it('are whole percents that add up to 100, what rounding down leaves going to the largest remainders', () => {
    expect(shares([7, 6, 5], 18)).toEqual([39, 33, 28]);
    expect(shares([1, 1, 1], 3)).toEqual([34, 33, 33]);
    expect(shares([62, 14, 8], 84)).toEqual([74, 17, 9]);
    expect(shares([999, 1], 1000)).toEqual([100, 0]);
    expect(shares([], 0)).toEqual([]);
  });
});

describe('StackBar', () => {
  it("is one image named by its label and each part's words, figure and share", () => {
    render(<StackBar label="Placement by zone" parts={ZONES} />);
    expect(bar().getAttribute('aria-label')).toBe(
      'Placement by zone: zone-a 7 (39%); zone-b 6 (33%); zone-c 5 (28%)',
    );
    expect(segments().map((segment) => segment.getAttribute('data-ov-tip'))).toEqual([
      'zone-a 7 (39%)',
      'zone-b 6 (33%)',
      'zone-c 5 (28%)',
    ]);
  });

  it('gives each segment its tone, and by default the parts fill the track in their proportions', () => {
    render(<StackBar label="Placement by zone" parts={ZONES} />);
    expect(segments().map((segment) => segment.getAttribute('data-ov-tone'))).toEqual([
      'blue',
      'purple',
      'cyan',
    ]);
    expect(segments().map(size)).toEqual(['38.889', '33.333', '27.778']);
  });

  it('leaves the rest of the track empty under a scale of its own, and still names the shares of what is there', () => {
    render(
      <StackBar
        label="Tasks of 12 desired"
        max={12}
        parts={[
          { label: 'Running', value: 9, tone: 'success' },
          { label: 'Pending', value: 2, tone: 'warning' },
        ]}
      />,
    );
    expect(segments().map(size)).toEqual(['75', '16.667']);
    expect(bar().getAttribute('aria-label')).toBe(
      'Tasks of 12 desired: Running 9 (82%); Pending 2 (18%)',
    );
  });

  it("speaks the figure in the caller's words, and a share too small to round to a percent as under one", () => {
    render(
      <StackBar
        label="Capacity mix"
        parts={[
          { label: 'On-demand', value: 999, valueText: '999 tasks', tone: 'blue' },
          { label: 'Spot', value: 1, valueText: '1 task', tone: 'purple' },
        ]}
      />,
    );
    expect(bar().getAttribute('aria-label')).toBe(
      'Capacity mix: On-demand 999 tasks (100%); Spot 1 task (<1%)',
    );
  });

  it('draws no segment for a part of zero, less or no number, and keeps it in the legend with its figure', () => {
    render(
      <StackBar
        label="Capacity mix"
        legend="row"
        parts={[
          { label: 'On-demand', value: 14, tone: 'blue' },
          { label: 'Spot', value: 0, tone: 'purple' },
          { label: 'Broken', value: Number.NaN, valueText: 'unknown', tone: 'red' },
          { label: 'Reserved', value: 6, tone: 'green' },
        ]}
      />,
    );
    expect(segments().map((segment) => segment.getAttribute('data-ov-tone'))).toEqual([
      'blue',
      'green',
    ]);
    expect(screen.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'On-demand14',
      'Spot0',
      'Brokenunknown',
      'Reserved6',
    ]);
  });

  it('draws an empty track named by its label alone when the parts add up to nothing', () => {
    render(<StackBar label="Capacity mix" parts={[{ label: 'Spot', value: 0, tone: 'purple' }]} />);
    expect(bar().getAttribute('aria-label')).toBe('Capacity mix');
    expect(segments()).toEqual([]);
  });

  it('draws its key under the bar only when asked, each item in the tone of its segment, on lines or in a column', () => {
    const { rerender } = render(<StackBar label="Placement by zone" parts={ZONES} />);
    expect(screen.queryByRole('list')).toBeNull();
    rerender(<StackBar label="Placement by zone" parts={ZONES} legend="column" />);
    const list = screen.getByRole('list');
    expect(list.getAttribute('data-ov-layout')).toBe('column');
    expect(
      [...list.querySelectorAll('[data-ov-part="mark"]')].map((mark) =>
        mark.getAttribute('data-ov-tone'),
      ),
    ).toEqual(['blue', 'purple', 'cyan']);
    expect(
      [...list.querySelectorAll('[data-ov-part="value"]')].map((value) => value.textContent),
    ).toEqual(['7', '6', '5']);
  });

  it('has the 12 px track by default and the 4 px one of a cell', () => {
    const { rerender, container } = render(<StackBar label="Placement by zone" parts={ZONES} />);
    expect(container.querySelector('[data-ov-part="meter"]')?.getAttribute('data-ov-size')).toBe(
      'standard',
    );
    rerender(<StackBar label="Placement by zone" parts={ZONES} size="micro" />);
    expect(container.querySelector('[data-ov-part="meter"]')?.getAttribute('data-ov-size')).toBe(
      'micro',
    );
  });
});

describe('a StackBar whose height is known', () => {
  it("keeps the track and the key's line while its parts are read, and says it is busy", () => {
    const { container, rerender } = render(
      <StackBar label="Changes" legend="line" parts={ZONES} pending data-testid="bar" />,
    );
    expect(screen.getByTestId('bar').getAttribute('aria-busy')).toBe('true');
    expect(bar().getAttribute('aria-label')).toBe('Changes');
    expect(segments()).toEqual([]);
    expect(container.querySelector('[data-ov-part="room"]')).not.toBeNull();
    rerender(<StackBar label="Changes" legend="line" parts={ZONES} data-testid="bar" />);
    expect(screen.getByTestId('bar').hasAttribute('aria-busy')).toBe(false);
    expect(container.querySelector('[data-ov-part="room"]')).toBeNull();
    expect(screen.getByRole('list').getAttribute('data-ov-layout')).toBe('line');
  });

  it("keeps the key's line where there are no parts, and only there", () => {
    const { container, rerender } = render(<StackBar label="Changes" legend="line" parts={[]} />);
    expect(container.querySelector('[data-ov-part="room"]')).not.toBeNull();
    rerender(<StackBar label="Changes" legend="row" parts={[]} />);
    expect(container.querySelector('[data-ov-part="room"]')).toBeNull();
  });

  it('hands the choice of a part to its key', () => {
    const pressed: string[] = [];
    render(
      <StackBar
        label="Changes"
        legend="line"
        parts={[
          { id: 'new', label: 'New', value: 2, tone: 'blue' },
          { label: 'Fixed', value: 1, tone: 'green' },
        ]}
        selected="Fixed"
        onSelect={(id) => {
          pressed.push(id);
        }}
      />,
    );
    const buttons = screen.getAllByRole('button');
    expect(buttons.map((button) => button.getAttribute('aria-pressed'))).toEqual(['false', 'true']);
    buttons[0]?.click();
    expect(pressed).toEqual(['new']);
  });
});

describe('StackBar props', () => {
  it('pass data attributes through but own the part name and the styling', () => {
    const Loose = StackBar as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="Mix"
        parts={ZONES}
        data-testid="probe"
        data-ov-part="overridden"
        role="button"
        className="restyled"
        style={{ width: 1 }}
      />,
    );
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('data-ov-part')).toBe('stack-bar');
    expect(root.hasAttribute('role')).toBe(false);
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
  });

  it('is typed closed', () => {
    // @ts-expect-error the bar needs its accessible name
    const noLabel: StackBarProps = { parts: [] };
    // @ts-expect-error parts are told apart by their tone, so each has one
    const untoned: StackBarProps = { label: 'a', parts: [{ label: 'b', value: 1 }] };
    // @ts-expect-error the size comes from a closed set
    const tall: StackBarProps = { label: 'a', parts: [], size: 'tall' };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: StackBarProps = { label: 'a', parts: [], style: { width: 1 } };
    expect([noLabel, untoned, tall, styled]).toHaveLength(4);
  });
});

describe('the StackBar examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('img').length, name).toBe(1);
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

const css = await readFile(path.join(import.meta.dirname, 'StackBar.module.css'), 'utf8');

describe('the StackBar stylesheet', () => {
  it('writes only into the component layer: the bar over its key, 6 px apart, as wide as its box', () => {
    const rules = cssRules(css);
    expect(rules.every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
    expect(rules.find((rule) => rule.selector === '.root')?.declarations).toMatchObject({
      display: 'flex',
      'flex-direction': 'column',
      gap: 'var(--ov-spacing-6)',
      'inline-size': '100%',
    });
  });

  it("holds one line of the key's text while it waits", () => {
    expect(cssRules(css).find((rule) => rule.selector === '.room')?.declarations).toMatchObject({
      'block-size': 'var(--ov-lh-16)',
    });
  });
});
