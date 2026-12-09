import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { PathTree, type PathTreeProps, type PathTreeRow } from './PathTree';
import * as examples from './PathTree.examples';

const tree = (rows: readonly PathTreeRow[], label = 'Locations') => <PathTree label={label} rows={rows} />;
const root = () => screen.getByRole('list', { name: 'Locations' });
const items = () => [...root().querySelectorAll<HTMLElement>('[data-ov-part="item"]')];
const rowOf = (item: HTMLElement) => item.querySelector<HTMLElement>(':scope > [data-ov-part="row"]');
const labelOf = (item: HTMLElement) => rowOf(item)?.querySelector('[data-ov-part="label"]')?.textContent;
const depthOf = (item: HTMLElement) => rowOf(item)?.style.getPropertyValue('--_depth');
/** The drawn rows, in reading order, as `depth label`. */
const outline = () => items().map((item) => `${depthOf(item)} ${labelOf(item)}`);

describe('PathTree structure', () => {
  it('is one list named by its label, with a nested list for what is under a path', () => {
    render(tree([{ path: '/etc/app' }, { path: '/etc/app/tls.crt' }]));
    expect(root().getAttribute('role')).toBe('list');
    const [top] = items();
    expect(top?.querySelectorAll(':scope > ul[role="list"]')).toHaveLength(1);
    expect(within(root()).getAllByRole('listitem')).toHaveLength(2);
  });

  it('draws one row for each path and one for each directory that has two ways on, with the depth of each', () => {
    render(tree([{ path: '/etc/app' }, { path: '/etc/ssl' }, { path: '/etc/app/tls.crt' }, { path: '/tmp' }]));
    expect(outline()).toEqual(['0 /etc', '1 app', '2 tls.crt', '1 ssl', '0 /tmp']);
  });

  it('folds directories that lead one way into the label of the path that ends the run', () => {
    render(tree([{ path: '/var/lib/data' }, { path: '/etc/app/conf/a.yaml' }]));
    expect(outline()).toEqual(['0 /var/lib/data', '0 /etc/app/conf/a.yaml']);
  });

  it('draws the root as the top of the tree when a path names it', () => {
    render(tree([{ path: '/' }, { path: '/etc' }, { path: '/etc/app' }]));
    expect(outline()).toEqual(['0 /', '1 etc', '2 app']);
  });

  it('draws nothing for no rows', () => {
    const { container } = render(tree([]));
    expect(container.firstChild).toBeNull();
  });

  it('marks a directory that no row names, and draws no slot for it', () => {
    render(tree([{ path: '/etc/app', lead: 'L', trail: 'T' }, { path: '/etc/ssl' }]));
    const [directory, app] = items();
    expect(directory ? rowOf(directory)?.getAttribute('data-ov-structural') : undefined).toBe('true');
    expect(directory ? rowOf(directory)?.querySelector('[data-ov-part="lead"], [data-ov-part="trail"]') : undefined).toBeNull();
    expect(app ? rowOf(app)?.hasAttribute('data-ov-structural') : undefined).toBe(false);
  });
});

describe('PathTree slots', () => {
  it('puts the lead before the path and the trail after it, in that order, and draws no slot that is not given', () => {
    render(
      tree([
        { path: '/a', lead: <span data-testid="lead">L</span>, trail: <span data-testid="trail">T</span> },
        { path: '/b' },
      ]),
    );
    const [first, second] = items();
    const parts = first ? [...(rowOf(first)?.children ?? [])].map((child) => child.getAttribute('data-ov-part')) : [];
    expect(parts).toEqual(['indent', 'lead', 'label', 'trail']);
    expect(second ? [...(rowOf(second)?.children ?? [])].map((child) => child.getAttribute('data-ov-part')) : []).toEqual(['indent', 'label']);
  });

  it('leaves what the slots hold interactive: a button in the trail is a button', () => {
    render(tree([{ path: '/a', trail: <button type="button">Open</button> }]));
    expect(screen.getByRole('button', { name: 'Open' })).toBeTruthy();
  });
});

describe('PathTree tips', () => {
  it('says the whole path where the label is only its end, and nothing where the label is the whole path', () => {
    render(tree([{ path: '/etc/app' }, { path: '/etc/app/tls.crt' }, { path: '/tmp' }]));
    const [app, file, tmp] = items();
    expect(app ? rowOf(app)?.querySelector('[data-ov-part="label"] [data-ov-tip]') : undefined).toBeNull();
    expect(file ? rowOf(file)?.querySelector('[data-ov-part="label"] [data-ov-tip], [data-ov-part="label"][data-ov-tip]')?.getAttribute('data-ov-tip') : undefined).toBe('/etc/app/tls.crt');
    expect(tmp ? rowOf(tmp)?.querySelector('[data-ov-tip]') : undefined).toBeNull();
  });

  it('adds the tip of the row under the path, on a line of its own, and the path stays first', () => {
    render(tree([{ path: '/etc/app' }, { path: '/etc/app/tls.crt', tip: 'Not updated while running' }, { path: '/tmp', tip: 'Held in memory' }]));
    const [, file, tmp] = items();
    expect(file ? rowOf(file)?.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip') : undefined).toBe('/etc/app/tls.crt\nNot updated while running');
    expect(tmp ? rowOf(tmp)?.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip') : undefined).toBe('/tmp\nHeld in memory');
  });

  it('puts the whole path in the tip of a folded label', () => {
    render(tree([{ path: '/var/lib/data' }, { path: '/var/lib/data/x/y' }]));
    const [folded] = items();
    expect(folded ? labelOf(folded) : undefined).toBe('/var/lib/data');
    const [, child] = items();
    expect(child ? rowOf(child)?.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip') : undefined).toBe('/var/lib/data/x/y');
  });
});

describe('PathTree names', () => {
  it('reads a path once, whole, as its label: a long one is cut by its looks, not in its text', () => {
    const long = '/var/lib/containers/storage/overlay-layers/layer-7d8c6f49b-x7k2m';
    render(tree([{ path: long }]));
    const [item] = items();
    expect(item ? labelOf(item) : undefined).toBe(long);
  });
});

describe('PathTree props', () => {
  it('passes data attributes through but owns the list, its name, the children and the styling', () => {
    const Loose = PathTree as unknown as (props: Record<string, unknown>) => ReactElement;
    render(<Loose label="Locations" rows={[{ path: '/a' }]} data-testid="probe" data-ov-part="overridden" role="tree" aria-label="Other" className="restyled" style={{ width: 1 }} tabIndex={0}>extra</Loose>);
    const list = screen.getByTestId('probe');
    expect(list.getAttribute('role')).toBe('list');
    expect(list.getAttribute('aria-label')).toBe('Locations');
    expect(list.getAttribute('data-ov-part')).toBe('path-tree');
    expect(list.getAttribute('class')).not.toContain('restyled');
    expect(list.hasAttribute('style')).toBe(false);
    expect(list.hasAttribute('tabindex')).toBe(false);
    expect(list.textContent).toBe('/a');
  });

  it('is typed closed', () => {
    // @ts-expect-error the tree needs its accessible name
    const noLabel: PathTreeProps = { rows: [] };
    // @ts-expect-error a row needs its path
    const noPath: PathTreeProps = { label: 'a', rows: [{ trail: 'x' }] };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: PathTreeProps = { label: 'a', rows: [], className: 'x' };
    expect([noLabel, noPath, styled]).toHaveLength(3);
  });
});

describe('the PathTree examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('list').length, name).toBeGreaterThan(0);
      const result = await axe.run(container, { rules: { 'color-contrast': { enabled: false }, region: { enabled: false } } });
      expect(result.violations.map((violation) => `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`), name).toEqual([]);
      unmount();
    }
  });
});

const css = await readFile(path.join(import.meta.dirname, 'PathTree.module.css'), 'utf8');

describe('the PathTree stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('indents each level by 16 px and draws a guide in each level of the indent, in the subtle edge colour, on both sides of writing', () => {
    expect(declarationsOf(css, '.root')['--_step']).toBe('16px');
    expect(declarationsOf(css, '.indent')['inline-size']).toBe('calc(var(--_depth, 0) * var(--_step))');
    const guides = declarationsOf(css, '.row::before');
    expect(guides['inline-size']).toBe('calc(var(--_depth, 0) * var(--_step))');
    expect(guides['inset-block']).toBe('0');
    expect(guides['background-image']).toMatch(/^repeating-linear-gradient\(/u);
    expect(guides['background-image']).toContain('var(--ov-border-subtle)');
    expect(guides['background-image']).toContain('var(--_direction)');
    expect(declarationsOf(css, '.root:dir(rtl)')['--_direction']).toBe('to left');
  });

  it('gives a row the height of a row of a list at the density in force, sets its words on one baseline, and hovers it as a list does', () => {
    expect(declarationsOf(css, '.row')).toMatchObject({ 'min-block-size': 'var(--ov-row-height)', 'padding-block': 'var(--ov-row-pad) calc(var(--ov-row-pad) - 1px)', 'align-items': 'baseline' });
    expect(declarationsOf(css, '.row:hover')['background-color']).toBe('var(--ov-hover-row)');
    expect(declarationsOf(css, '.lead')['align-self']).toBe('center');
  });

  it('ends a row with its trail: the label takes what is left and gives way, the slots keep their size', () => {
    expect(declarationsOf(css, '.label')).toMatchObject({ flex: '1 1 auto', 'min-inline-size': '0' });
    expect(declarationsOf(css, '.trail').flex).toBe('none');
    expect(declarationsOf(css, '.lead').flex).toBe('none');
  });
});
