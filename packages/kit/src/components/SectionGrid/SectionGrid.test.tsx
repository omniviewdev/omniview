import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { SectionGrid, type SectionGridProps, type SectionGridSection } from './SectionGrid';
import * as examples from './SectionGrid.examples';

const section = (id: string, span?: 'full'): SectionGridSection => ({
  id,
  content: <p>{id}</p>,
  ...(span === undefined ? {} : { span }),
});
const grid = (sections: readonly SectionGridSection[]) => (
  <SectionGrid sections={sections} data-testid="probe" />
);
const root = () => screen.getByTestId('probe');
/** The children of the grid, as a short outline: a run is the ids it holds, a section of its own is its id and `full`. */
const outline = () =>
  [...root().children].map((child) =>
    child.getAttribute('data-ov-part') === 'run'
      ? [...child.children].map((cell) => cell.getAttribute('data-ov-section'))
      : `${child.getAttribute('data-ov-section') ?? ''} ${child.getAttribute('data-ov-span') ?? ''}`.trim(),
  );

describe('SectionGrid', () => {
  it('draws the sections in the order they are given, each in a cell of its own that holds what the section is', () => {
    render(grid([section('a'), section('b'), section('c')]));
    expect(root().getAttribute('data-ov-part')).toBe('section-grid');
    expect(screen.getAllByRole('paragraph').map((paragraph) => paragraph.textContent)).toEqual([
      'a',
      'b',
      'c',
    ]);
    expect(root().querySelectorAll('[data-ov-part="section"]')).toHaveLength(3);
    expect(root().querySelector('[data-ov-section="b"]')?.textContent).toBe('b');
  });

  it('puts the sections that take one column side by side in a run, and a section that takes the whole row on a row of its own, between the runs', () => {
    render(
      grid([
        section('a'),
        section('b'),
        section('wide', 'full'),
        section('c'),
        section('d'),
        section('e'),
        section('last', 'full'),
      ]),
    );
    expect(outline()).toEqual([['a', 'b'], 'wide full', ['c', 'd', 'e'], 'last full']);
  });

  it('draws no run for no sections that take one column, and nothing for no sections', () => {
    const { container, rerender } = render(
      grid([section('wide', 'full'), section('also', 'full')]),
    );
    expect(outline()).toEqual(['wide full', 'also full']);
    rerender(grid([]));
    expect(root().children).toHaveLength(0);
    expect(container.querySelectorAll('[data-ov-part="run"]')).toHaveLength(0);
  });

  it('leaves out a section that has nothing to draw: no cell and no gap, so the sections around it close up, and a run with none left is no run', () => {
    render(
      grid([
        section('a'),
        { id: 'none', content: null },
        { id: 'no', content: false },
        { id: 'blank', content: '' },
        section('b'),
        section('wide', 'full'),
        { id: 'gone', content: null },
        section('c'),
      ]),
    );
    expect(outline()).toEqual([['a', 'b'], 'wide full', ['c']]);
    expect(root().querySelector('[data-ov-section="none"]')).toBeNull();
  });

  it('keeps what a section draws as it is: a part that draws nothing leaves its cell empty, which the stylesheet hides', () => {
    const Nothing = () => null;
    render(grid([section('a'), { id: 'nothing', content: <Nothing /> }, section('b')]));
    expect(root().querySelector('[data-ov-section="nothing"]')?.childNodes).toHaveLength(0);
  });

  it('passes data attributes through but owns the part, the children and the styling', () => {
    const Loose = SectionGrid as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        sections={[section('a')]}
        data-testid="probe"
        data-ov-part="overridden"
        className="restyled"
        style={{ width: 1 }}
        role="list"
      >
        extra
      </Loose>,
    );
    expect(root().getAttribute('data-ov-part')).toBe('section-grid');
    expect(root().getAttribute('class')).not.toContain('restyled');
    expect(root().hasAttribute('style')).toBe(false);
    expect(root().hasAttribute('role')).toBe(false);
    expect(root().textContent).toBe('a');
  });

  it('is typed closed', () => {
    // @ts-expect-error a grid needs its sections
    const none: SectionGridProps = {};
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: SectionGridProps = { sections: [], className: 'x' };
    // @ts-expect-error a section has an id
    const unkeyed: SectionGridProps = { sections: [{ content: 'x' }] };
    // @ts-expect-error a section takes one column or the whole row: there is no number of columns to ask for
    const two: SectionGridProps = { sections: [{ id: 'a', content: 'x', span: 2 }] };
    expect([none, styled, unkeyed, two]).toHaveLength(4);
  });
});

describe('the SectionGrid examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(container.querySelectorAll('[data-ov-part="section"]').length, name).toBeGreaterThan(
        0,
      );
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

const css = await readFile(path.join(import.meta.dirname, 'SectionGrid.module.css'), 'utf8');

describe('the SectionGrid stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('stacks the runs and the sections of a row of their own, 12 px apart, and lets the whole shrink with its place', () => {
    expect(declarationsOf(css, '.root')).toMatchObject({
      display: 'flex',
      'flex-direction': 'column',
      gap: 'var(--ov-spacing-12)',
      'min-inline-size': '0',
    });
  });

  it('shares the width of a run among its sections in two columns of 30 rem at the least, and in one where it holds less', () => {
    expect(declarationsOf(css, '.run')).toMatchObject({
      display: 'grid',
      'grid-template-columns':
        'repeat(auto-fit, minmax(max(min(100%, 30rem), (100% - var(--ov-spacing-12)) / 2), 1fr))',
      'align-items': 'stretch',
      gap: 'var(--ov-spacing-12)',
      'min-inline-size': '0',
    });
  });

  it('lets a cell shrink below what it holds, so that what it holds scrolls or clips by its own rules, and hides a cell that is empty and a run with no cell left', () => {
    expect(declarationsOf(css, '.section')['min-inline-size']).toBe('0');
    expect(declarationsOf(css, '.section:empty').display).toBe('none');
    expect(declarationsOf(css, '.run:not(:has(> .section:not(:empty)))').display).toBe('none');
  });
});
