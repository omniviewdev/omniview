import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { PathTree, type PathTreeColumn, type PathTreeProps, type PathTreeRow } from './PathTree';
import * as examples from './PathTree.examples';

const COLUMNS: readonly PathTreeColumn[] = [
  { id: 'source', label: 'Source' },
  { id: 'access', label: 'Access' },
];

const tree = (
  rows: readonly PathTreeRow[],
  columns?: readonly PathTreeColumn[],
  label = 'Locations',
) => <PathTree label={label} rows={rows} {...(columns === undefined ? {} : { columns })} />;
const root = () => screen.getByRole('list', { name: 'Locations' });
const items = () => [...root().querySelectorAll<HTMLElement>('[data-ov-part="item"]')];
const rowOf = (item: HTMLElement | undefined) =>
  item?.querySelector<HTMLElement>(':scope > [data-ov-part="row"]');
const labelOf = (item: HTMLElement) =>
  rowOf(item)?.querySelector('[data-ov-part="label"]')?.textContent;
/** The drawn lines, in reading order, as `depth name`. */
const outline = () =>
  items().map((item) => `${item.style.getPropertyValue('--_depth')} ${labelOf(item)}`);

describe('PathTree structure', () => {
  it('is one list named by its label, with a nested list for what is under a path', () => {
    render(tree([{ path: '/etc/app' }, { path: '/etc/app/tls.crt' }]));
    expect(root().getAttribute('role')).toBe('list');
    const [etc] = items();
    expect(etc?.querySelectorAll(':scope > ul[role="list"]')).toHaveLength(1);
    expect(within(root()).getAllByRole('listitem')).toHaveLength(3);
  });

  it('draws a line for each segment of a path, the name of the segment and nothing of the path above it, with its depth', () => {
    render(
      tree([
        { path: '/etc/app' },
        { path: '/etc/ssl' },
        { path: '/etc/app/tls.crt' },
        { path: '/tmp' },
      ]),
    );
    expect(outline()).toEqual(['0 etc', '1 app', '2 tls.crt', '1 ssl', '0 tmp']);
  });

  it('draws a run of directories that lead one way as a line for each of them: nothing is folded into one label', () => {
    render(tree([{ path: '/var/lib/data' }, { path: '/etc/app/conf/a.yaml' }]));
    expect(outline()).toEqual(['0 var', '1 lib', '2 data', '0 etc', '1 app', '2 conf', '3 a.yaml']);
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
    render(
      tree(
        [{ path: '/etc/app', type: 'T', cells: { source: 'S' } }, { path: '/etc/ssl' }],
        COLUMNS,
      ),
    );
    const [directory, app] = items();
    expect(directory ? rowOf(directory)?.getAttribute('data-ov-structural') : undefined).toBe(
      'true',
    );
    expect(
      directory
        ? rowOf(directory)?.querySelector('[data-ov-part="type"], [data-ov-part="cell"]')
        : undefined,
    ).toBeNull();
    expect(app ? rowOf(app)?.hasAttribute('data-ov-structural') : undefined).toBe(false);
  });

  it('draws every row that names a path, one after another, and what is under the path hangs from the last of them', () => {
    render(
      tree([
        { path: '/data', type: 'first' },
        { path: '/data/x' },
        { path: '/data', type: 'second' },
      ]),
    );
    expect(outline()).toEqual(['0 data', '0 data', '1 x']);
    const [first, second] = items();
    expect(first?.querySelector(':scope > ul')).toBeNull();
    expect(second?.querySelector(':scope > ul')).not.toBeNull();
  });
});

describe('PathTree names and types', () => {
  it('puts the name first and the type after it, and the facts after both, in that order', () => {
    render(
      tree(
        [
          {
            path: '/etc/app',
            type: <span data-testid="type">T</span>,
            cells: { source: <span data-testid="source">S</span> },
          },
        ],
        COLUMNS,
      ),
    );
    const row = screen.getByTestId('type').closest('[data-ov-part="row"]');
    expect([...(row?.children ?? [])].map((child) => child.getAttribute('data-ov-part'))).toEqual([
      'name',
      'cell',
    ]);
    const name = row?.querySelector('[data-ov-part="name"]');
    expect([...(name?.children ?? [])].map((child) => child.getAttribute('data-ov-part'))).toEqual([
      'indent',
      'gutter',
      'label',
      'type',
    ]);
  });

  it('draws no type that is not given, and no cell', () => {
    render(
      tree(
        [
          { path: '/a' },
          { path: '/b', type: '' },
          { path: '/c', type: false, cells: { source: null } },
        ],
        COLUMNS,
      ),
    );
    expect(root().querySelector('[data-ov-part="type"], [data-ov-part="cell"]')).toBeNull();
  });

  it('reads a name once, whole: a long one is cut by its looks, not in its text', () => {
    const long = 'layer-7d8c6f49b-x7k2m-with-a-name-that-goes-on-and-on.yaml';
    render(tree([{ path: `/var/lib/${long}` }]));
    expect(items().map((item) => labelOf(item))).toEqual(['var', 'lib', long]);
  });

  it('says the whole path in the tip of a name, and nothing for the root, whose name is its path', () => {
    render(tree([{ path: '/' }, { path: '/etc' }, { path: '/etc/app/tls.crt' }]));
    const tips = items().map((item) =>
      rowOf(item)
        ?.querySelector('[data-ov-part="label"] [data-ov-tip], [data-ov-part="label"][data-ov-tip]')
        ?.getAttribute('data-ov-tip'),
    );
    expect(tips).toEqual([undefined, '/etc', '/etc/app', '/etc/app/tls.crt']);
  });

  it('adds the tip of the row under the path, on a line of its own, and the path stays first', () => {
    render(
      tree([
        { path: '/etc/app', tip: 'Not updated while running' },
        { path: '/tmp', tip: 'Held in memory' },
      ]),
    );
    const tips = items().map((item) =>
      rowOf(item)
        ?.querySelector('[data-ov-part="label"] [data-ov-tip]')
        ?.getAttribute('data-ov-tip'),
    );
    expect(tips).toEqual(['/etc', '/etc/app\nNot updated while running', '/tmp\nHeld in memory']);
  });

  it('leaves what the slots hold interactive: a button in the type or in a cell is a button of its own, and no part of the toggle of its line', () => {
    render(
      tree(
        [
          {
            path: '/a',
            type: <button type="button">Kind</button>,
            cells: { source: <button type="button">Open</button> },
          },
          { path: '/a/b' },
        ],
        COLUMNS,
      ),
    );
    const toggle = screen.getByRole('button', { name: 'a' });
    expect(toggle.querySelector('button')).toBeNull();
    expect(toggle.contains(screen.getByRole('button', { name: 'Kind' }))).toBe(false);
    expect(toggle.contains(screen.getByRole('button', { name: 'Open' }))).toBe(false);
  });
});

describe('PathTree columns', () => {
  it('draws the cells of a row in the order of the columns, each in the place of its column, named by it', () => {
    render(tree([{ path: '/a', cells: { access: 'rw', source: 'disk' } }], COLUMNS));
    const cells = [...root().querySelectorAll<HTMLElement>('[data-ov-part="cell"]')];
    expect(cells.map((cell) => [cell.getAttribute('data-ov-column'), cell.textContent])).toEqual([
      ['source', 'disk'],
      ['access', 'rw'],
    ]);
    expect(cells.map((cell) => cell.style.getPropertyValue('--_at'))).toEqual(['2', '3']);
    expect(within(root()).getByRole('group', { name: 'Source' })).toBe(cells[0]);
    expect(within(root()).getByRole('group', { name: 'Access' })).toBe(cells[1]);
  });

  it('names the columns once, over their cells, for the eye only: no text of the tree, and none for a tree with no columns', () => {
    render(
      tree(
        [{ path: '/a', cells: { source: 'disk' } }],
        [
          { id: 'source', label: 'Source' },
          { id: 'access', label: 'Access', align: 'end' },
        ],
      ),
    );
    const [head] = root().children;
    expect(head?.getAttribute('aria-hidden')).toBe('true');
    const cells = [...(head?.children ?? [])] as HTMLElement[];
    expect(
      cells.map((cell) => [
        cell.getAttribute('data-ov-label'),
        cell.style.getPropertyValue('--_at'),
        cell.getAttribute('data-ov-align'),
      ]),
    ).toEqual([
      ['Source', '2', null],
      ['Access', '3', 'end'],
    ]);
    expect(root().textContent).toBe('adisk');
    render(tree([{ path: '/a' }], undefined, 'Plain'));
    expect(
      screen.getByRole('list', { name: 'Plain' }).querySelector('[data-ov-part="head"]'),
    ).toBeNull();
  });

  it('leaves the place of a column a row has nothing for, and keeps the others where their columns are', () => {
    render(tree([{ path: '/a', cells: { access: 'rw' } }], COLUMNS));
    const cells = [...root().querySelectorAll<HTMLElement>('[data-ov-part="cell"]')];
    expect(cells.map((cell) => cell.getAttribute('data-ov-column'))).toEqual(['access']);
    expect(cells[0]?.style.getPropertyValue('--_at')).toBe('3');
  });

  it('draws no cell for a name that is not a column, and sets the number of columns for a tree that has facts, and for none that has not', () => {
    render(tree([{ path: '/a', cells: { source: 'disk', stray: 'x' } }], COLUMNS));
    expect(root().textContent).toBe('adisk');
    expect(root().style.getPropertyValue('--_columns')).toBe('2');
    expect(root().getAttribute('data-ov-facts')).toBe('few');
    render(tree([{ path: '/b' }], undefined, 'Plain'));
    expect(screen.getByRole('list', { name: 'Plain' }).style.getPropertyValue('--_columns')).toBe(
      '0',
    );
    expect(screen.getByRole('list', { name: 'Plain' }).hasAttribute('data-ov-facts')).toBe(false);
  });

  it('says how many columns of facts a tree has in two measures, few (one or two) and many, which the stylesheet reads to know when the facts no longer fit beside the names', () => {
    render(
      tree(
        [{ path: '/a' }],
        [
          { id: 'a', label: 'A' },
          { id: 'b', label: 'B' },
          { id: 'c', label: 'C' },
        ],
        'Many',
      ),
    );
    expect(screen.getByRole('list', { name: 'Many' }).getAttribute('data-ov-facts')).toBe('many');
    expect(screen.getByRole('list', { name: 'Many' }).style.getPropertyValue('--_columns')).toBe(
      '3',
    );
  });

  it('says on a cell where its column wants it: at the end of the column, or at its start', () => {
    render(
      tree(
        [{ path: '/a', cells: { source: 'disk', access: 'rw' } }],
        [
          { id: 'source', label: 'Source' },
          { id: 'access', label: 'Access', align: 'end' },
        ],
      ),
    );
    const [source, access] = [...root().querySelectorAll<HTMLElement>('[data-ov-part="cell"]')];
    expect(source?.hasAttribute('data-ov-align')).toBe(false);
    expect(access?.getAttribute('data-ov-align')).toBe('end');
  });
});

describe('PathTree opening and closing', () => {
  const toggleOf = (name: string) => screen.getByRole('button', { name });
  const NESTED = [
    { path: '/etc/app', type: 'T' },
    { path: '/etc/app/tls.crt' },
    { path: '/etc/ssl' },
    { path: '/tmp' },
  ] as const;

  it('gives a line with lines under it a toggle that holds its name, open to begin with, and a line with nothing under it none', () => {
    render(tree(NESTED));
    expect(
      screen
        .getAllByRole('button')
        .map((button) => [button.textContent, button.getAttribute('aria-expanded')]),
    ).toEqual([
      ['etc', 'true'],
      ['app', 'true'],
    ]);
    expect(rowOf(items()[3])?.querySelector('button')).toBeNull();
    expect(
      items().map(
        (item) =>
          item.querySelector(
            ':scope > [data-ov-part="row"] > [data-ov-part="name"] > [data-ov-part="gutter"]',
          ) !== null,
      ),
    ).toEqual([false, false, true, true, true]);
  });

  it('closes what is under a line when its toggle is pressed, opens it again, and says which in aria-expanded', () => {
    render(tree(NESTED));
    fireEvent.click(toggleOf('etc'));
    expect(outline()).toEqual(['0 etc', '0 tmp']);
    expect(toggleOf('etc').getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(toggleOf('etc'));
    expect(outline()).toEqual(['0 etc', '1 app', '2 tls.crt', '1 ssl', '0 tmp']);
    expect(toggleOf('etc').getAttribute('aria-expanded')).toBe('true');
  });

  it('closes a line without closing its neighbours, and keeps what was closed closed when the rows change', () => {
    const { rerender } = render(tree(NESTED));
    fireEvent.click(toggleOf('app'));
    expect(outline()).toEqual(['0 etc', '1 app', '1 ssl', '0 tmp']);
    rerender(tree([...NESTED, { path: '/var/lib' }]));
    expect(outline()).toEqual(['0 etc', '1 app', '1 ssl', '0 tmp', '0 var', '1 lib']);
    expect(toggleOf('app').getAttribute('aria-expanded')).toBe('false');
  });

  it('leaves the type and the cells of a line that is closed where they are', () => {
    render(
      tree(
        [{ path: '/etc/app', type: 'T', cells: { source: 'S' } }, { path: '/etc/app/x' }],
        COLUMNS,
      ),
    );
    fireEvent.click(toggleOf('app'));
    expect(rowOf(items()[1])?.textContent).toBe('appTS');
  });

  it('is a button of the keyboard: a Tab stop that a click, and so Enter and Space, presses', () => {
    render(tree(NESTED));
    for (const button of screen.getAllByRole('button')) {
      expect(button.tabIndex).toBe(0);
      expect(button.getAttribute('type')).toBe('button');
    }
  });

  it('draws what a row says is under it when it is opened, and not before: closed to begin with', () => {
    render(tree([{ path: '/etc/app', details: <p data-testid="keys">keys</p> }, { path: '/tmp' }]));
    expect(screen.queryByTestId('keys')).toBeNull();
    const toggle = toggleOf('app');
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(toggle);
    const panel = screen.getByTestId('keys').closest<HTMLElement>('[data-ov-part="details"]')!;
    expect(panel.id).toBe(toggle.getAttribute('aria-controls'));
    expect(panel.getAttribute('role')).toBe('group');
    expect(within(root()).getByRole('group', { name: 'app' })).toBe(panel);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    fireEvent.click(toggle);
    expect(screen.queryByTestId('keys')).toBeNull();
    expect(toggle.hasAttribute('aria-controls')).toBe(false);
  });

  it('draws the details of a row after its line and before the lines under it, at the depth of the row', () => {
    render(
      tree([
        { path: '/etc/app', details: <p data-testid="keys">keys</p> },
        { path: '/etc/app/tls.crt' },
      ]),
    );
    fireEvent.click(toggleOf('app'));
    const app = items()[1];
    expect([...(app?.children ?? [])].map((child) => child.getAttribute('data-ov-part'))).toEqual([
      'row',
      'details',
      'group',
    ]);
    expect(
      app
        ?.querySelector<HTMLElement>('[data-ov-part="details"]')
        ?.closest<HTMLElement>('[data-ov-part="item"]')
        ?.style.getPropertyValue('--_depth'),
    ).toBe('1');
  });

  it('gives a row that has both its lines and its details one toggle for them together', () => {
    render(
      tree([
        { path: '/etc/app', details: <p data-testid="keys">keys</p> },
        { path: '/etc/app/tls.crt' },
      ]),
    );
    expect(outline()).toEqual(['0 etc', '1 app']);
    fireEvent.click(toggleOf('app'));
    expect(outline()).toEqual(['0 etc', '1 app', '2 tls.crt']);
    expect(screen.getByTestId('keys')).toBeTruthy();
    expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual([
      'etc',
      'app',
    ]);
  });
});

describe('PathTree props', () => {
  it('passes data attributes through but owns the list, its name, the children and the styling', () => {
    const Loose = PathTree as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="Locations"
        rows={[{ path: '/a' }]}
        data-testid="probe"
        data-ov-part="overridden"
        role="tree"
        aria-label="Other"
        className="restyled"
        style={{ width: 1 }}
        tabIndex={0}
      >
        extra
      </Loose>,
    );
    const list = screen.getByTestId('probe');
    expect(list.getAttribute('role')).toBe('list');
    expect(list.getAttribute('aria-label')).toBe('Locations');
    expect(list.getAttribute('data-ov-part')).toBe('path-tree');
    expect(list.getAttribute('class')).not.toContain('restyled');
    expect(list.style.width).toBe('');
    expect(list.hasAttribute('tabindex')).toBe(false);
    expect(list.textContent).toBe('a');
  });

  it('is typed closed', () => {
    // @ts-expect-error the tree needs its accessible name
    const noLabel: PathTreeProps = { rows: [] };
    // @ts-expect-error a row needs its path
    const noPath: PathTreeProps = { label: 'a', rows: [{ type: 'x' }] };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: PathTreeProps = { label: 'a', rows: [], className: 'x' };
    // @ts-expect-error a column has a name that a reader hears
    const unnamed: PathTreeProps = { label: 'a', rows: [], columns: [{ id: 'source' }] };
    const middle: PathTreeProps = {
      label: 'a',
      rows: [],
      // @ts-expect-error a column lines its cells up at their start or at their end
      columns: [{ id: 'source', label: 'Source', align: 'center' }],
    };
    // @ts-expect-error the slot before the path is gone: the name comes first
    const lead: PathTreeProps = { label: 'a', rows: [{ path: '/a', lead: 'x' }] };
    // @ts-expect-error nor is the single slot at the end: the facts are cells of columns
    const trail: PathTreeProps = { label: 'a', rows: [{ path: '/a', trail: 'x' }] };
    expect([noLabel, noPath, styled, unnamed, middle, lead, trail]).toHaveLength(7);
  });
});

describe('the PathTree examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('list').length, name).toBeGreaterThan(0);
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

const css = await readFile(path.join(import.meta.dirname, 'PathTree.module.css'), 'utf8');

describe('the PathTree stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('is one grid whose tracks every line shares, so that the cells of a column line up whatever the depth of the line: the name takes what is left, a column is as wide as its widest cell', () => {
    expect(declarationsOf(css, '.root')).toMatchObject({
      display: 'grid',
      'grid-template-columns': 'minmax(0, 1fr)',
    });
    expect(declarationsOf(css, '.root[data-ov-facts]')['grid-template-columns']).toBe(
      'minmax(0, 1fr) repeat(var(--_columns, 1), auto)',
    );
    for (const selector of ['.item', '.group', '.row']) {
      expect(declarationsOf(css, selector), selector).toMatchObject({
        display: 'grid',
        'grid-column': '1 / -1',
        'grid-template-columns': 'subgrid',
      });
    }

    expect(declarationsOf(css, ".cell[data-ov-align='end']")['justify-self']).toBe('end');
  });

  it('indents each level by 16 px and draws matching guides and branches in both writing directions', () => {
    expect(declarationsOf(css, '.root')['--_step']).toBe('16px');
    expect(declarationsOf(css, '.indent')['inline-size']).toBe(
      'calc(var(--_depth, 0) * var(--_step))',
    );
    const guides = declarationsOf(css, '.group > .item::after');
    expect(guides['inset-inline-start']).toContain('var(--_depth, 0)');
    expect(guides['inset-block']).toBe('0');
    expect(guides['background-color']).toBe(
      declarationsOf(css, '.group .indent::after')['background-color'],
    );
  });

  it('gives a row the height of a row of a list at the density in force, sets its words on one baseline, and hovers it as a list does', () => {
    expect(declarationsOf(css, '.row')).toMatchObject({
      'min-block-size': 'var(--ov-row-height)',
      'padding-block': 'var(--ov-row-pad) calc(var(--ov-row-pad) - 1px)',
      'align-items': 'baseline',
    });
    expect(declarationsOf(css, '.row:hover')['background-color']).toBe('var(--ov-hover-row)');
  });

  it('puts the toggle where the line stands, a box of the width of a level, so that the names of lines of one depth start at one place whether they open or not', () => {
    expect(declarationsOf(css, '.gutter')).toMatchObject({
      'inline-size': 'var(--_step)',
      flex: 'none',
    });
    expect(declarationsOf(css, '.toggle')['min-inline-size']).toBe('0');
    expect(declarationsOf(css, '.toggle:focus-visible')).toMatchObject({
      outline: '2px solid var(--ov-focus-ring)',
      'outline-offset': '-2px',
    });
  });

  it('ends a line with its cells: the name takes what is left and gives way, the type and the cells keep their size', () => {
    expect(declarationsOf(css, '.label')).toMatchObject({
      flex: '0 1 auto',
      'min-inline-size': '0',
    });
    expect(declarationsOf(css, '.type').flex).toBe('none');
    expect(declarationsOf(css, '.name')).toMatchObject({
      'min-inline-size': '0',
      'grid-column': '1',
    });
  });

  it('puts the details after the line, as wide as the list, from the place of the name', () => {
    expect(declarationsOf(css, '.details')).toMatchObject({ 'grid-column': '1 / -1' });
    expect(declarationsOf(css, '.details')['padding-inline-start']).toContain('var(--_depth, 0)');
  });

  it('measures its own place, and where that is narrow it sets the cells of a line under its name instead of beside it, sooner for a tree with many columns', () => {
    expect(declarationsOf(css, '.frame')).toMatchObject({
      'container-type': 'inline-size',
      'min-inline-size': '0',
    });
    const narrow = cssRules(css).filter(({ context }) =>
      context.some((entry) => entry.startsWith('@container')),
    );
    expect(narrow.some(({ selector }) => selector.includes("[data-ov-facts='many']"))).toBe(true);
    expect(narrow.some(({ selector }) => selector.includes("[data-ov-facts='few']"))).toBe(true);
  });
});
