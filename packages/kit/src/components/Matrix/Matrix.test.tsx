import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import { useState, type ReactElement } from 'react';
import { describe, expect, expectTypeOf, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { DATA_COLORS } from '../../theme/dataColor';
import { LinkProvider, type LinkHandler } from '../Link';
import { Matrix, type MatrixHeader, type MatrixMark, type MatrixProps } from './Matrix';
import * as examples from './Matrix.examples';

const ROWS: readonly MatrixHeader[] = [
  { id: 'api', label: 'api' },
  { id: 'worker', label: 'worker' },
];
const COLUMNS: readonly MatrixHeader[] = [
  { id: 'config', label: 'config' },
  { id: 'tls', label: 'tls' },
  { id: 'queue', label: 'queue' },
];

type Cell = MatrixProps['cell'];

it('keeps denied regions visible but out of inspection and clears the previous detail', () => {
  render(<examples.Comparison />);
  const control = screen.getByRole('combobox', { name: 'Inspect region' });
  const denied = screen.getByRole('row', { name: /ap-south-1/ });
  expect(within(denied).getAllByRole('img', { name: 'Access denied' })).toHaveLength(3);
  expect(screen.getByRole('img', { name: /eu-central-1, .*: none/ }).textContent).toBe('—');
  expect(within(control).queryByRole('option', { name: 'ap-south-1' })).toBeNull();
  expect(screen.getByRole('cell', { name: /eu-west-1, .*: not applicable/ })).toBeDefined();
  expect(screen.getByRole('img', { name: 'No observation' })).toBeDefined();

  fireEvent.change(control, { target: { value: 'east' } });
  const detail = screen.getByRole('status');
  expect(detail.textContent).toContain('14:12');
  fireEvent.change(control, { target: { value: 'west' } });
  expect(detail.textContent).toContain('Ireland');
  expect(detail.textContent).not.toContain('14:12');
  fireEvent.change(control, { target: { value: '' } });
  expect(detail.textContent).toBe('');
});

it('lets the names of column groups stop where the pinned names really end, however wide they become', () => {
  let width = 212;
  let resized: () => void = () => undefined;
  const disconnect = vi.fn();
  // Only the corner is told of: the names in the cells watch themselves for another reason.
  vi.stubGlobal(
    'ResizeObserver',
    class {
      #corner = false;
      readonly #told: () => void;
      constructor(told: () => void) {
        this.#told = told;
      }

      observe(seen: HTMLElement) {
        if (seen.dataset.ovPart === 'corner') {
          this.#corner = true;
          resized = this.#told;
        }
      }

      unobserve = () => undefined;

      disconnect() {
        if (this.#corner) {
          disconnect();
        }
      }
    },
  );
  const measured = vi
    .spyOn(HTMLElement.prototype, 'getBoundingClientRect')
    .mockImplementation(function (this: HTMLElement) {
      return new DOMRect(0, 0, this.dataset.ovPart === 'corner' ? width : 0, 0);
    });
  try {
    const { container, unmount } = render(<examples.ColumnGroupsWholeTable />);
    const pinned = () =>
      container
        .querySelector<HTMLElement>('[data-ov-part="column-group"]')
        ?.style.getPropertyValue('--_pinned');
    expect(pinned()).toBe('212px');
    width = 340;
    act(resized);
    expect(pinned()).toBe('340px');
    unmount();
    expect(disconnect).toHaveBeenCalledOnce();
  } finally {
    measured.mockRestore();
    vi.unstubAllGlobals();
  }
});

describe('Matrix header hues', () => {
  it('draw a swatch in the hue of the row or the column before its name, for the eye only', () => {
    render(
      <Matrix
        label="Association and propagation"
        corner="Attachments"
        rows={[
          { id: 'a', label: 'prod-main', hue: 'purple' },
          { id: 'b', label: 'dev-main' },
        ]}
        columns={[
          { id: 'p', label: 'prod-rt', hue: 'blue' },
          { id: 'n', label: 'nonprod-rt', hue: 'amber' },
          { id: 'e', label: 'egress-rt' },
        ]}
        cell={() => null}
      />,
    );
    const swatches = [...document.querySelectorAll('[data-ov-part="swatch"]')];
    expect(
      swatches.map((swatch) => [
        swatch.closest('[data-ov-part="row-name"], [data-ov-part="heading"]')?.textContent,
        swatch.getAttribute('data-ov-tone'),
        swatch.getAttribute('aria-hidden'),
      ]),
    ).toEqual([
      ['prod-rt', 'blue', 'true'],
      ['nonprod-rt', 'amber', 'true'],
      ['prod-main', 'purple', 'true'],
    ]);
  });

  it('paint each hue as its data colour', async () => {
    const sheet = await readFile(path.join(import.meta.dirname, 'Matrix.module.css'), 'utf8');
    for (const hue of DATA_COLORS) {
      expect(declarationsOf(sheet, `.swatch[data-ov-tone='${hue}']`)['--_hue'], hue).toBe(
        `var(--ov-data-${hue})`,
      );
    }
  });
});
const none: Cell = () => null;
const matrix = (props: Partial<MatrixProps> = {}) => (
  <Matrix label="Usage" corner="Units" rows={ROWS} columns={COLUMNS} cell={none} {...props} />
);
const grid = () => screen.getByRole('table', { name: 'Usage' });
const cellOf = (row: string, column: string) => {
  const table = grid();
  const rowIndex = [...table.querySelectorAll('tbody tr')].findIndex(
    (tr) => tr.querySelector('th')?.textContent === row,
  );
  const columnIndex = [...table.querySelectorAll('thead th')].findIndex(
    (th) => th.textContent === column,
  );
  return (
    table.querySelectorAll('tbody tr')[rowIndex]?.querySelectorAll('td')[columnIndex - 1] ?? null
  );
};

describe('Matrix structure', () => {
  it('is a table named by its label, in a region that a keyboard can scroll, with the corner, the columns and the rows as headers', () => {
    render(matrix());
    const region = screen.getByRole('region', { name: 'Usage' });
    expect(region.getAttribute('tabindex')).toBe('0');
    expect(within(region).getByRole('table', { name: 'Usage' })).toBe(grid());
    expect(screen.getAllByRole('columnheader').map((header) => header.textContent)).toEqual([
      'Units',
      'config',
      'tls',
      'queue',
    ]);
    expect(screen.getAllByRole('rowheader').map((header) => header.textContent)).toEqual([
      'api',
      'worker',
    ]);
    expect(
      screen.getAllByRole('columnheader').every((header) => header.getAttribute('scope') === 'col'),
    ).toBe(true);
    expect(
      screen.getAllByRole('rowheader').every((header) => header.getAttribute('scope') === 'row'),
    ).toBe(true);
  });

  it('draws the rows and the columns in the order they are given, with one cell where each row and column cross', () => {
    render(matrix({ rows: [...ROWS].reverse(), columns: [...COLUMNS].reverse() }));
    expect(screen.getAllByRole('rowheader').map((header) => header.textContent)).toEqual([
      'worker',
      'api',
    ]);
    expect(screen.getAllByRole('columnheader').map((header) => header.textContent)).toEqual([
      'Units',
      'queue',
      'tls',
      'config',
    ]);
    expect(grid().querySelectorAll('tbody td')).toHaveLength(6);
  });

  it('draws nothing when there is no row or no column to cross', () => {
    const { container, rerender } = render(matrix({ rows: [] }));
    expect(container.firstChild).toBeNull();
    rerender(matrix({ columns: [] }));
    expect(container.firstChild).toBeNull();
  });

  it('keeps the focused scope control in the leading header even when groups appear or the scope has no rows or columns', () => {
    const grouped = ROWS.map((row) => ({ ...row, group: { id: 'run', label: 'Runtime' } }));
    function Scope() {
      const [all, setAll] = useState(false);
      const toggle = () => {
        setAll(!all);
      };

      return matrix({
        corner: '',
        rows: all ? grouped : [],
        columns: all ? COLUMNS : [],
        cornerControl: (
          <button type="button" onClick={toggle}>
            All units
          </button>
        ),
      });
    }

    render(<Scope />);
    const button = within(screen.getByRole('columnheader', { name: 'Target' })).getByRole(
      'button',
      { name: 'All units' },
    );
    expect(screen.getAllByRole('row')).toHaveLength(1);
    button.focus();
    fireEvent.click(button);
    expect(screen.getAllByRole('row')).toHaveLength(1 + ROWS.length);
    expect(document.activeElement).toBe(button);
    expect(within(screen.getByRole('columnheader', { name: 'Group' })).getByRole('button')).toBe(
      button,
    );
    fireEvent.click(button);
    expect(screen.getAllByRole('row')).toHaveLength(1);
    expect(document.activeElement).toBe(button);
  });

  it('keeps real headers and scope available while loading without resolving or announcing invented rows', () => {
    const cell = vi.fn<Cell>(() => null);
    const control = <button type="button">Scope</button>;
    const { rerender } = render(matrix({ pending: true, rows: [], cornerControl: control, cell }));
    const button = screen.getByRole('button', { name: 'Scope' });
    expect(screen.getByRole('status').textContent).toBe('Loading Usage');
    expect(screen.getByRole('columnheader', { name: 'tls' })).toBeTruthy();
    expect(screen.queryAllByRole('cell')).toHaveLength(0);
    expect(cell).not.toHaveBeenCalled();
    rerender(matrix({ pending: true, cornerControl: control, cell }));
    expect(screen.queryByRole('status')).toBeNull();
    expect(screen.getByRole('button', { name: 'Scope' })).toBe(button);
    expect(screen.getAllByRole('rowheader')).toHaveLength(ROWS.length);
  });
});

describe('Matrix cells', () => {
  it('asks for the mark of every pair once, by the ids of the row and the column, one row after another', () => {
    const cell = vi.fn<Cell>(() => null);
    render(matrix({ cell }));
    expect(cell.mock.calls).toEqual([
      ['api', 'config'],
      ['api', 'tls'],
      ['api', 'queue'],
      ['worker', 'config'],
      ['worker', 'tls'],
      ['worker', 'queue'],
    ]);
  });

  it('distinguishes an impossible intersection from an unmarked one without making the unavailable cell interactive', () => {
    render(
      matrix({
        cell: (row, column) => (row === 'worker' && column === 'tls' ? Matrix.notApplicable : null),
      }),
    );
    const unavailable = screen.getByRole('cell', { name: 'worker, tls: not applicable' });
    expect(unavailable.textContent).toBe('');
    expect(unavailable.tabIndex).toBe(-1);
    expect(within(unavailable).queryByRole('button')).toBeNull();
    expect(
      within(cellOf('api', 'tls') as HTMLElement).getByRole('img', { name: 'api, tls: none' })
        .textContent,
    ).toBe('—');
  });

  it('draws a mark as an image named by its label, with its glyph and its text, in the tone it has', () => {
    const mark: MatrixMark = {
      label: 'Read as a variable, 3 times',
      icon: 'code',
      text: '3',
      tone: 'success',
    };
    render(matrix({ cell: (row, column) => (row === 'api' && column === 'tls' ? mark : null) }));
    const drawn = within(cellOf('api', 'tls') as HTMLElement).getByRole('img', {
      name: 'Read as a variable, 3 times',
    });
    expect(drawn.getAttribute('data-ov-part')).toBe('mark');
    expect(drawn.getAttribute('data-ov-tone')).toBe('success');
    expect(drawn.getAttribute('data-ov-tip')).toBe('Read as a variable, 3 times');
    expect(drawn.querySelector('[data-ov-glyph="code"]')).not.toBeNull();
    expect(drawn.textContent).toBe('3');
  });

  it('draws a mark that has only a glyph, or only a text', () => {
    render(
      matrix({
        cell: (row, column) =>
          row === 'api'
            ? column === 'config'
              ? { label: 'Glyph only', icon: 'lock' }
              : column === 'tls'
                ? { label: 'Text only', text: 'ro' }
                : null
            : null,
      }),
    );
    const glyph = screen.getByRole('img', { name: 'Glyph only' });
    expect(glyph.querySelector('svg')).not.toBeNull();
    expect(glyph.textContent).toBe('');
    const text = screen.getByRole('img', { name: 'Text only' });
    expect(text.querySelector('svg')).toBeNull();
    expect(text.textContent).toBe('ro');
  });

  it('draws a dash for a pair with no mark, named by the pair, never a zero or an empty box', () => {
    render(matrix());
    const dash = within(cellOf('worker', 'queue') as HTMLElement).getByRole('img', {
      name: 'worker, queue: none',
    });
    expect(dash.textContent).toBe('—');
    expect(grid().querySelectorAll('tbody [data-ov-part="mark"]')).toHaveLength(0);
  });

  it('draws several marks of one pair as one group named by the pair', () => {
    render(
      matrix({
        cell: (row, column) =>
          row === 'api' && column === 'config'
            ? [
                { label: 'Variable', icon: 'code' },
                { label: 'File', icon: 'file-cog' },
              ]
            : null,
      }),
    );
    const group = within(cellOf('api', 'config') as HTMLElement).getByRole('group', {
      name: 'api, config',
    });
    expect(
      within(group)
        .getAllByRole('img')
        .map((mark) => mark.getAttribute('aria-label')),
    ).toEqual(['Variable', 'File']);
  });

  it('draws three marks of a pair and, for more, a count of the rest, with the words of each of them in its tip', () => {
    const marks: readonly MatrixMark[] = ['One', 'Two', 'Three', 'Four', 'Five'].map((label) => ({
      label,
      text: label.slice(0, 1),
    }));
    render(
      matrix({ cell: (row, column) => (row === 'api' && column === 'config' ? marks : null) }),
    );
    const group = within(cellOf('api', 'config') as HTMLElement).getByRole('group', {
      name: 'api, config',
    });
    expect(group.querySelectorAll('[data-ov-part="mark"]')).toHaveLength(3);
    const more = group.querySelector<HTMLElement>('[data-ov-part="more"]');
    expect(more?.textContent).toBe('+2');
    expect(more?.getAttribute('data-ov-tip')).toBe('Four\nFive');
    expect(more?.getAttribute('aria-label')).toBe('2 more: Four, Five');
  });

  it('draws a dash for an empty list of marks, as for none', () => {
    render(matrix({ cell: () => [] }));
    expect(grid().querySelectorAll('tbody [data-ov-part="mark"]')).toHaveLength(0);
    expect(screen.getAllByRole('img', { name: /: none$/u })).toHaveLength(6);
  });
});

describe('Matrix headers', () => {
  it('turns the column names upright when one is longer than twelve characters, and keeps them level when none is', () => {
    const { rerender } = render(matrix());
    expect(grid().getAttribute('data-ov-vertical')).toBeNull();
    rerender(matrix({ columns: [...COLUMNS, { id: 'long', label: 'database-credentials' }] }));
    expect(grid().getAttribute('data-ov-vertical')).toBe('true');
    rerender(matrix({ columns: [{ id: 'edge', label: '123456789012' }] }));
    expect(grid().getAttribute('data-ov-vertical')).toBeNull();
  });

  it('preserves the same named rows and columns and their relationships when switching from stretch to intrinsic sizing', () => {
    const columns = [
      { id: 'get', label: 'get' },
      { id: 'clear', label: 'deletecollection' },
    ];
    const available: MatrixMark = { label: 'worker can clear', icon: 'check' };
    const props: Partial<MatrixProps> = {
      layout: 'expanded',
      columns,
      cell: (row, column) => (row === 'worker' && column === 'clear' ? available : null),
    };
    const { rerender } = render(matrix(props));
    const headers = screen.getAllByRole('columnheader');
    const mark = screen.getByRole('img', { name: available.label });
    rerender(matrix({ ...props, columnSizing: 'content' }));
    expect(screen.getAllByRole('columnheader')).toEqual(headers);
    expect(headers.map((th) => th.textContent)).toEqual(['Units', 'get', 'deletecollection']);
    expect(
      within(cellOf('worker', 'deletecollection') as HTMLElement).getByRole('img', {
        name: available.label,
      }),
    ).toBe(mark);
    expect(screen.getAllByRole('cell')).toHaveLength(ROWS.length * columns.length);
  });

  it('says a column name that is turned upright whole in its tip', () => {
    render(matrix({ columns: [{ id: 'long', label: 'database-credentials' }] }));
    expect(
      screen
        .getByRole('columnheader', { name: 'database-credentials' })
        .querySelector('[data-ov-tip]')
        ?.getAttribute('data-ov-tip'),
    ).toBe('database-credentials');
  });

  it('cuts an upright column name in its middle, so that the end of a name that begins like its sibling stays whole, and says the name whole, once', () => {
    render(
      matrix({
        columns: [
          { id: 'templates', label: 'nightly-report-templates' },
          { id: 'datasets', label: 'nightly-report-datasets' },
        ],
      }),
    );
    const drawn = (name: string) =>
      screen
        .getByRole('columnheader', { name })
        .querySelector('[data-ov-part="heading-text"] [data-ov-shape="split"]');
    const halves = (name: string) =>
      [...(drawn(name)?.querySelectorAll('[data-ov-text]') ?? [])].map(
        (half) => half.getAttribute('data-ov-text') ?? '',
      );
    const [startOfTemplates, endOfTemplates] = halves('nightly-report-templates');
    const [startOfDatasets, endOfDatasets] = halves('nightly-report-datasets');
    expect(`${startOfTemplates}${endOfTemplates}`).toBe('nightly-report-templates');
    expect(`${startOfDatasets}${endOfDatasets}`).toBe('nightly-report-datasets');
    expect(endOfTemplates).not.toBe(endOfDatasets);
    expect(endOfTemplates?.length).toBeGreaterThanOrEqual(6);
    expect(drawn('nightly-report-templates')?.getAttribute('data-ov-full')).toBe(
      'nightly-report-templates',
    );
    expect(
      screen
        .getByRole('columnheader', { name: 'nightly-report-templates' })
        .querySelector('[data-ov-part="heading-text"]')?.textContent,
    ).toBe('nightly-report-templates');
  });

  it('keeps a short name in an upright matrix whole and level in its line, and cuts a linked one in the middle inside its link', () => {
    const handler: LinkHandler = { hrefOf: (target) => `#/${target.page}`, onOpen: vi.fn() };
    render(
      <LinkProvider handler={handler}>
        {matrix({
          columns: [
            { id: 'queue', label: 'queue' },
            { id: 'templates', label: 'nightly-report-templates', to: { page: 'sources' } },
          ],
        })}
      </LinkProvider>,
    );
    expect(
      screen
        .getByRole('columnheader', { name: 'queue' })
        .querySelector('[data-ov-part="heading-text"] > [data-ov-shape="plain"]')?.textContent,
    ).toBe('queue');
    const link = screen.getByRole('link', { name: 'nightly-report-templates' });
    expect(link.closest('[data-ov-part="heading-text"]')).not.toBeNull();
    expect(link.querySelector('[data-ov-shape="split"]')?.getAttribute('data-ov-full')).toBe(
      'nightly-report-templates',
    );
  });

  it('gives each contiguous group a spanning header, even when a group recurs after another, with the target column aligned across all rows', () => {
    const red = { id: 'red', label: 'Red' };
    const blue = { id: 'blue', label: 'Blue' };
    render(
      matrix({
        corner: '',
        rows: [
          { id: 'one', label: 'one', group: red },
          { id: 'two', label: 'two', group: red },
          { id: 'three', label: 'three', group: blue },
          { id: 'four', label: 'four', group: red },
          { id: 'last', label: 'last' },
        ],
      }),
    );
    expect(screen.getAllByRole('columnheader').slice(0, 2)).toEqual([
      screen.getByRole('columnheader', { name: 'Group' }),
      screen.getByRole('columnheader', { name: 'Target' }),
    ]);
    const reds = screen.getAllByRole('rowheader', { name: 'Red' });
    expect(reds.map((header) => header.getAttribute('rowspan'))).toEqual(['2', '1']);
    expect(reds[0]?.getAttribute('scope')).toBe('rowgroup');
    expect(reds[0]?.closest('tbody')).toBe(
      screen.getByRole('rowheader', { name: 'two' }).closest('tbody'),
    );
    expect(reds[0]?.closest('tbody')).not.toBe(
      screen.getByRole('rowheader', { name: 'three' }).closest('tbody'),
    );
    expect(screen.getByRole('rowheader', { name: 'Ungrouped' }).closest('tr')).toBe(
      screen.getByRole('rowheader', { name: 'last' }).closest('tr'),
    );
  });

  it('puts a header of its columns over each run of columns with one group, and counts both lines of heads', () => {
    const red = { id: 'red', label: 'Red' };
    const blue = { id: 'blue', label: 'Blue' };
    render(
      matrix({
        viewport: { maxRows: 4 },
        columns: [
          { id: 'one', label: 'one', group: red },
          { id: 'two', label: 'two', group: red },
          { id: 'three', label: 'three', group: blue },
          { id: 'last', label: 'last' },
        ],
      }),
    );
    const groups = ['Red', 'Blue', 'Ungrouped'].map((name) =>
      screen.getByRole('columnheader', { name }),
    );
    expect(
      groups.map((header) => [header.getAttribute('scope'), header.getAttribute('colspan')]),
    ).toEqual([
      ['colgroup', '2'],
      ['colgroup', '1'],
      ['colgroup', '1'],
    ]);
    const table = screen.getByRole('table');
    expect([...table.querySelectorAll('colgroup')].map((group) => group.span)).toEqual([
      1, 2, 1, 1,
    ]);
    expect(table.getAttribute('aria-rowcount')).toBe('4');
    expect(
      screen.getByRole('rowheader', { name: 'api' }).closest('tr')?.getAttribute('aria-rowindex'),
    ).toBe('3');
    // The line of the groups and the line of the names, and the corner over both.
    expect(table.querySelectorAll('thead tr')).toHaveLength(2);
    expect(table.querySelector('[data-ov-part="corner"]')?.getAttribute('rowspan')).toBe('2');
    // A line stands before every group but the first, in the heads and in the cells.
    expect([
      ...table.querySelectorAll('tbody [data-ov-part="cell"][data-ov-group-start]'),
    ]).toHaveLength(4);
  });

  it('keeps one line of heads and no group of columns where no column has one', () => {
    render(matrix({}));
    expect(document.querySelectorAll('thead tr')).toHaveLength(1);
    expect(document.querySelector('colgroup, [data-ov-group-start]')).toBeNull();
  });

  it('folds by stable group id without resolving hidden cells, retains its button and reveals the current rows on expansion', () => {
    const group = { id: 'red', label: 'Red' };
    const rows = ROWS.map((r) => ({ ...r, group }));
    const cell = vi.fn<Cell>(() => null);
    const onToggle = vi.fn<(id: string) => void>();
    const open = { collapsed: new Set<string>(), onToggle };
    const closed = { collapsed: new Set(['red']), onToggle };
    const { rerender } = render(matrix({ rows, cell, groupDisclosure: open }));
    const button = screen.getByRole('button', { name: 'Red', expanded: true });
    button.focus();
    fireEvent.click(button);
    expect(onToggle).toHaveBeenCalledWith('red');
    cell.mockClear();
    rerender(matrix({ rows: rows.slice(1), cell, groupDisclosure: closed }));
    expect(document.activeElement).toBe(
      screen.getByRole('button', { name: 'Red', expanded: false }),
    );
    expect(screen.queryByRole('rowheader', { name: 'api' })).toBeNull();
    expect(cell).not.toHaveBeenCalled();
    rerender(matrix({ rows, cell, groupDisclosure: open }));
    expect(screen.getByRole('button', { name: 'Red', expanded: true })).toBe(button);
    expect(screen.getByRole('rowheader', { name: 'worker' })).toBeTruthy();
  });

  it('bounds resolution to the first mounted window and requests a short loaded tail once per continuation', () => {
    const many = Array.from({ length: 450 }, (_, id) => ({
      id: String(id),
      label: `Item ${String(id)}`,
    }));
    const cell = vi.fn<Cell>(() => null);
    const onEndReached = vi.fn<() => void>();
    const viewport = { maxRows: 8, endKey: 'first', onEndReached };
    const { rerender } = render(matrix({ rows: many, viewport, cell }));
    expect(screen.getByRole('rowheader', { name: 'Item 0' })).toBeTruthy();
    expect(grid().getAttribute('aria-rowcount')).toBe('451');
    expect(cell.mock.calls.every(([id]) => Number(id) < 24)).toBe(true);
    expect(onEndReached).not.toHaveBeenCalled();
    rerender(matrix({ viewport, cell }));
    rerender(matrix({ viewport: { ...viewport }, cell }));
    expect(onEndReached).toHaveBeenCalledTimes(1);
    rerender(matrix({ viewport: { ...viewport, endKey: 'second' }, cell }));
    expect(onEndReached).toHaveBeenCalledTimes(2);
  });

  it('refreshes visible relations when the resolver changes and the header axes stay the same', () => {
    const viewport = { maxRows: 4 };
    const { rerender } = render(
      matrix({
        viewport,
        cell: (row, column) =>
          row === 'api' && column === 'tls' ? { label: 'Old relation' } : null,
      }),
    );
    expect(screen.getByRole('img', { name: 'Old relation' })).toBeTruthy();
    rerender(
      matrix({
        viewport,
        cell: (row, column) =>
          row === 'api' && column === 'tls' ? { label: 'New relation' } : null,
      }),
    );
    expect(screen.queryByRole('img', { name: 'Old relation' })).toBeNull();
    expect(screen.getByRole('img', { name: 'New relation' })).toBeTruthy();
  });

  it('reports input row indices rather than folded offsets so that a visible group can fetch its next members', () => {
    const closed = { id: 'closed', label: 'Closed' };
    const open = { id: 'open', label: 'Open' };
    const rows = Array.from({ length: 65 }, (_, index) => ({
      id: String(index),
      label: String(index),
      group: index < 60 ? closed : open,
    }));
    const onRangeChange = vi.fn<(start: number, end: number) => void>();
    render(
      matrix({
        rows,
        groupDisclosure: { collapsed: new Set(['closed']), onToggle: vi.fn() },
        viewport: { maxRows: 8, onRangeChange },
      }),
    );
    expect(onRangeChange).toHaveBeenCalledWith(0, 65);
    expect(screen.queryByRole('rowheader', { name: '59' })).toBeNull();
    expect(screen.getByRole('rowheader', { name: '64' })).toBeTruthy();
  });

  it('exposes an identity-only window and reports newly opened rows inside unchanged raw bounds', () => {
    const rows = [
      ...ROWS.map((row) => ({ ...row, group: { id: 'batch', label: 'Batch' } })),
      { id: 'last', label: 'Last' },
    ];
    const onRangeChange = vi.fn<(start: number, end: number) => void>();
    const cell = vi.fn<Cell>(() => null);
    const view = (collapsed: ReadonlySet<string>) =>
      matrix({
        rows,
        columns: [],
        cell,
        groupDisclosure: { collapsed, onToggle: vi.fn() },
        viewport: { maxRows: 5, onRangeChange },
      });
    const { rerender } = render(view(new Set(['batch'])));
    expect(screen.getByRole('button', { name: 'Batch' }).getAttribute('aria-expanded')).toBe(
      'false',
    );
    expect(screen.getByRole('rowheader', { name: 'Last' })).toBeTruthy();
    expect(screen.queryByRole('rowheader', { name: 'worker' })).toBeNull();
    expect(onRangeChange).toHaveBeenCalledWith(0, rows.length);
    onRangeChange.mockClear();
    rerender(view(new Set()));
    expect(screen.getByRole('rowheader', { name: 'worker' })).toBeTruthy();
    expect(onRangeChange).toHaveBeenCalledWith(0, rows.length);
    expect(cell).not.toHaveBeenCalled();
  });

  it('keeps delayed status with its own table and never exposes the sizing example as data or a control', () => {
    const column = { id: 'items', label: 'Items', markSample: [{ icon: true, text: '999' }] };
    const props = {
      viewport: { maxRows: 4 },
      columns: [column],
      cell: () => ({ icon: 'check' as const, label: 'Available' }),
    };
    const view = (placement: 'header' | 'tail' | undefined) =>
      matrix({
        ...props,
        activity: placement && {
          placement,
          label: placement === 'tail' ? 'Loading more results' : 'Updating results',
        },
      });
    const { rerender } = render(view('header'));
    const region = screen.getByRole('region', { name: 'Usage' });
    region.focus();
    expect(within(region).getByRole('status', { name: 'Updating results' })).toBeTruthy();
    expect(screen.getByRole('columnheader', { name: 'Items' })).toBeTruthy();
    expect(screen.queryByRole('img', { name: '999' })).toBeNull();
    rerender(view('tail'));
    expect(within(region).getByRole('status', { name: 'Loading more results' })).toBeTruthy();
    expect(within(region).getAllByRole('img', { name: 'Available' })).toHaveLength(ROWS.length);
    rerender(view(undefined));
    expect(within(region).queryByRole('status')).toBeNull();
    expect(document.activeElement).toBe(region);
  });

  it('seeds an allocated viewport with a bounded window and preserves its focused frame when matching rows disappear', () => {
    const rows = Array.from({ length: 400 }, (_, i) => ({
      id: String(i),
      label: `Part ${String(i)}`,
    }));
    const viewport = { height: 'fill' } as const;
    expectTypeOf<{ height: 'fill'; maxRows: number }>().not.toExtend<
      NonNullable<MatrixProps['viewport']>
    >();
    const cell = vi.fn<Cell>(() => null);
    const { rerender } = render(matrix({ viewport, rows, cell }));
    const frame = screen.getByRole('region', { name: 'Usage' });
    frame.focus();
    expect(screen.getByRole('rowheader', { name: 'Part 0' })).toBeTruthy();
    expect(cell.mock.calls.every(([id]) => Number(id) < 24)).toBe(true);
    rerender(matrix({ viewport, rows: [], cell }));
    expect(document.activeElement).toBe(frame);
    expect(within(frame).getByRole('table').getAttribute('aria-rowcount')).toBe('1');
    expect(within(frame).queryByRole('rowheader')).toBeNull();
  });

  it('rearms a reused cursor on a new snapshot without replacing the focused header control', () => {
    const more = vi.fn<() => void>();
    const range = vi.fn<(start: number, end: number) => void>();
    const view = (resetKey: string, enabled: boolean) =>
      matrix({
        cornerControl: <button type="button">Choose scope</button>,
        viewport: {
          maxRows: 5,
          resetKey,
          endKey: 'same-cursor',
          onRangeChange: enabled ? range : undefined,
          onEndReached: enabled ? more : undefined,
        },
      });
    const { rerender } = render(view('a', true));
    const control = screen.getByRole('button', { name: 'Choose scope' });
    control.focus();
    rerender(view('b', false));
    rerender(view('a', true));
    expect(more).toHaveBeenCalledTimes(2);
    expect(range).toHaveBeenCalledTimes(2);
    expect(document.activeElement).toBe(control);
  });

  it('is one Tab stop whose marks the arrows move between, also across the groups of rows', () => {
    const grouped = [
      ['api', 'a'],
      ['worker', 'a'],
      ['cache', 'b'],
      ['queue', 'b'],
    ].map(([id, group]) => ({ id: id!, label: id!, group: { id: group!, label: group! } }));
    const holes = new Set(['worker tls', 'cache config', 'cache tls', 'cache queue']);
    render(
      matrix({
        rows: grouped,
        cell: (row, column) =>
          holes.has(`${row} ${column}`)
            ? null
            : {
                label: `${row} ${column}`,
                icon: 'check',
                details: { label: 'Used by', values: [row] },
              },
      }),
    );
    const stops = () =>
      screen
        .getAllByRole('button')
        .filter((button) => button.tabIndex === 0)
        .map((button) => button.getAttribute('aria-label'));
    const press = (key: string, more = {}) => {
      fireEvent.keyDown(document.activeElement!, { key, ...more });
      return document.activeElement?.getAttribute('aria-label');
    };

    expect(stops()).toEqual(['api config']);
    act(() => {
      screen.getByRole('button', { name: 'api config' }).focus();
    });
    expect(press('ArrowRight')).toBe('api tls');
    expect(stops()).toEqual(['api tls']);
    // The next row has nothing there, and the first of the other group nothing at all. The column is kept.
    expect(press('ArrowDown')).toBe('worker config');
    expect(press('ArrowDown')).toBe('queue tls');
    expect(press('ArrowDown')).toBe('queue tls');
    expect(press('End')).toBe('queue queue');
    expect(press('Home')).toBe('queue config');
    expect(press('ArrowRight', { metaKey: true })).toBe('queue config');
    expect(stops()).toEqual(['queue config']);
  });

  it('leaves alone what a table in open details holds, and keeps the focus when their row goes', async () => {
    const mark: MatrixMark = {
      label: 'Grant',
      detailContent: {
        label: 'Grant details',
        render: () => (
          <table>
            <tbody>
              <tr>
                <td>
                  <button type="button">First</button>
                </td>
                <td>
                  <button type="button">Second</button>
                </td>
              </tr>
            </tbody>
          </table>
        ),
      },
    };
    const cell: Cell = (row) => (row === 'worker' ? mark : null);
    const { rerender } = render(matrix({ rows: ROWS, columns: [COLUMNS[0]!], cell }));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Grant' }));
    });
    const [first, second] = ['First', 'Second'].map((name) => screen.getByRole('button', { name }));
    expect([first!.tabIndex, second!.tabIndex]).toEqual([0, 0]);
    act(() => {
      first!.focus();
    });
    fireEvent.keyDown(first!, { key: 'ArrowRight' });
    expect(document.activeElement).toBe(first);
    await act(async () => {
      rerender(matrix({ rows: [ROWS[0]!], columns: [COLUMNS[0]!], cell }));
    });
    expect(document.activeElement).toBe(screen.getByRole('region'));
  });

  it('is done with details that closed, and takes no focus when their row goes later', async () => {
    const shown =
      (content: boolean): Cell =>
      (row) =>
        row === 'worker'
          ? {
              label: 'Grant',
              detailContent: {
                label: 'Grant details',
                render: () => (content ? <button type="button">Inner</button> : null),
              },
            }
          : null;
    const { rerender } = render(matrix({ rows: ROWS, columns: [COLUMNS[0]!], cell: shown(true) }));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Grant' }));
    });
    act(() => {
      screen.getByRole('button', { name: 'Inner' }).focus();
    });
    await act(async () => {
      rerender(matrix({ rows: ROWS, columns: [COLUMNS[0]!], cell: shown(false) }));
    });
    expect(document.activeElement).toBe(document.body);
    await act(async () => {
      rerender(matrix({ rows: [ROWS[0]!], columns: [COLUMNS[0]!], cell: shown(false) }));
    });
    expect(document.activeElement).toBe(document.body);
  });

  it('goes from the name of a folded group to the first column', () => {
    const rows = [
      ['api', 'a'],
      ['worker', 'b'],
    ].map(([id, group]) => ({ id: id!, label: id!, group: { id: group!, label: group! } }));
    render(
      matrix({
        rows,
        groupDisclosure: { collapsed: new Set(['a']), onToggle: vi.fn() },
        cell: (row, column) => ({
          label: `${row} ${column}`,
          icon: 'check',
          details: { label: 'Used by', values: [row] },
        }),
      }),
    );
    const [name] = grid().querySelectorAll<HTMLElement>('tbody button');
    act(() => {
      name!.focus();
    });
    fireEvent.keyDown(name!, { key: 'ArrowDown' });
    const next = document.activeElement!;
    if (next.closest('th') !== null) {
      fireEvent.keyDown(next, { key: 'ArrowRight' });
    }

    expect(document.activeElement?.getAttribute('aria-label')).toBe('worker config');
  });

  it('keeps the focus when the row that has it goes, and takes none that was elsewhere', async () => {
    const cell: Cell = (row) => ({
      label: `mark ${row}`,
      icon: 'check',
      details: { label: 'Used by', values: [row] },
    });
    const { rerender } = render(matrix({ rows: ROWS, columns: [COLUMNS[0]!], cell }));
    act(() => {
      screen.getByRole('button', { name: 'mark worker' }).focus();
    });
    await act(async () => {
      // Chromium says so before it takes the element out.
      fireEvent.focusOut(screen.getByRole('button', { name: 'mark worker' }));
      rerender(matrix({ rows: [ROWS[0]!], columns: [COLUMNS[0]!], cell }));
    });
    expect(document.activeElement).toBe(screen.getByRole('region'));
    expect(screen.getByRole('button', { name: 'mark api' }).tabIndex).toBe(0);
    act(() => {
      screen.getByRole('button', { name: 'mark api' }).focus();
      screen.getByRole('button', { name: 'mark api' }).blur();
    });
    await act(async () => {
      rerender(matrix({ rows: [ROWS[1]!], columns: [COLUMNS[0]!], cell }));
    });
    expect(document.activeElement).toBe(document.body);
  });

  it('previews only the selected relation without taking focus; a press opens its scrollable dialog and Escape returns to the same mark', () => {
    expectTypeOf<NonNullable<MatrixMark['details']>['values']>().toEqualTypeOf<readonly string[]>();
    const names = ['nightly-reporting', 'on-demand'];
    const limited: MatrixMark = {
      label: 'Read in two profiles',
      icon: 'key-round',
      text: '2',
      details: { label: 'Profiles', values: names },
    };
    render(
      matrix({
        cell: (row, column) =>
          row === 'api' && column === 'tls' ? limited : { label: 'Read', icon: 'check' },
      }),
    );
    const button = within(cellOf('api', 'tls') as HTMLElement).getByRole('button', {
      name: limited.label,
    });
    expect(screen.getAllByRole('button')).toHaveLength(1);
    expect(screen.queryByText(/nightly-reporting/u)).toBeNull();
    fireEvent.pointerEnter(button, { pointerType: 'mouse' });
    const preview = screen.getByRole('dialog', { name: 'Profiles' });
    expect(within(preview).getByText('nightly-reporting on-demand').textContent).toBe(
      names.join('\n'),
    );
    expect(document.activeElement).not.toBe(preview);
    fireEvent.keyDown(document.body, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
    fireEvent.focus(button);
    expect(screen.getByRole('dialog', { name: 'Profiles' }).id).toBe(
      button.getAttribute('aria-controls'),
    );
    fireEvent.click(button);
    expect(document.activeElement).toBe(screen.getByRole('dialog', { name: 'Profiles' }));
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it('keeps the details of a fourth mark reachable, and keeps a pinned detail open while the pointer crosses another mark', () => {
    const first: MatrixMark = {
      label: 'First',
      icon: 'key-round',
      details: { label: 'First profiles', values: ['nightly'] },
    };
    const last: MatrixMark = {
      label: 'Last',
      icon: 'key-round',
      details: { label: 'Last profiles', values: ['weekly'] },
    };
    render(
      matrix({
        cell: (row, column) =>
          row === 'api' && column === 'tls'
            ? [first, { label: 'Two', text: '2' }, { label: 'Three', text: '3' }, last]
            : null,
      }),
    );
    const trigger = screen.getByRole('button', { name: 'Last' });
    fireEvent.click(trigger);
    fireEvent.pointerOver(screen.getByRole('button', { name: 'First' }), { pointerType: 'mouse' });
    expect(screen.getAllByRole('dialog')).toEqual([
      screen.getByRole('dialog', { name: 'Last profiles' }),
    ]);
    expect(screen.getByRole('dialog', { name: 'Last profiles' }).textContent).toContain('weekly');
  });

  it('keeps structured details open while a control has focus without stealing focus', () => {
    vi.useFakeTimers();
    try {
      const mark: MatrixMark = {
        label: 'Grant',
        detailContent: { label: 'Grant details', render: () => <input aria-label="Grant note" /> },
      };
      const other: MatrixMark = {
        label: 'Other grant',
        details: { label: 'Other details', values: ['weekly'] },
      };
      render(
        matrix({
          cell: (row, column) => (row === 'api' && column === 'tls' ? [mark, other] : null),
        }),
      );
      const trigger = screen.getByRole('button', { name: 'Grant' });
      expect(screen.queryByRole('textbox', { name: 'Grant note' })).toBeNull();
      fireEvent.pointerEnter(trigger, { pointerType: 'mouse' });
      const dialog = screen.getByRole('dialog', { name: 'Grant details' });
      const input = within(dialog).getByRole('textbox', { name: 'Grant note' });
      fireEvent.pointerLeave(trigger, { pointerType: 'mouse' });
      act(() => {
        input.focus();
      });
      fireEvent.pointerLeave(dialog, { pointerType: 'mouse' });
      fireEvent.pointerOver(screen.getByRole('button', { name: 'Other grant' }), {
        pointerType: 'mouse',
      });
      act(() => {
        vi.advanceTimersByTime(201);
      });
      expect(document.activeElement).toBe(input);
      expect(screen.getAllByRole('dialog')).toEqual([dialog]);
      fireEvent.keyDown(input, { key: 'Escape' });
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(document.activeElement).toBe(trigger);
    } finally {
      vi.useRealTimers();
    }
  });

  it('makes a header a link to where it goes, and leaves one with no destination as text', () => {
    const handler: LinkHandler = {
      hrefOf: (target) => `#/${target.page}/${target.params?.name ?? ''}`,
      onOpen: vi.fn(),
    };
    render(
      <LinkProvider handler={handler}>
        {matrix({
          rows: [
            { id: 'api', label: 'api', to: { page: 'units', params: { name: 'api' } } },
            { id: 'worker', label: 'worker' },
          ],
          columns: [
            { id: 'config', label: 'config', to: { page: 'sources', params: { name: 'config' } } },
            { id: 'tls', label: 'tls' },
          ],
        })}
      </LinkProvider>,
    );
    expect(screen.getByRole('link', { name: 'api' }).getAttribute('href')).toBe('#/units/api');
    expect(screen.getByRole('link', { name: 'config' }).getAttribute('href')).toBe(
      '#/sources/config',
    );
    expect(screen.getAllByRole('link')).toHaveLength(2);
    expect(screen.getByRole('rowheader', { name: 'worker' }).querySelector('a')).toBeNull();
  });

  it('draws the glyph of a header that has a visual, before its name', () => {
    render(
      matrix({
        rows: [
          { id: 'api', label: 'api', visual: { fallback: 'server' } },
          { id: 'worker', label: 'worker' },
        ],
      }),
    );
    expect(
      screen.getByRole('rowheader', { name: 'api' }).querySelector('[data-ov-glyph="server"]'),
    ).not.toBeNull();
    expect(screen.getByRole('rowheader', { name: 'worker' }).querySelector('svg')).toBeNull();
  });

  it('draws a column name as its glyph and its text, two pieces of the heading, the glyph first, level or upright', () => {
    const columns: readonly MatrixHeader[] = [
      { id: 'config', label: 'config', visual: { fallback: 'server' } },
      { id: 'tls', label: 'tls' },
    ];
    const { rerender } = render(matrix({ columns }));
    const pieces = () =>
      [
        ...screen
          .getByRole('columnheader', { name: 'config' })
          .querySelectorAll('[data-ov-part="heading"] > *'),
      ].map((piece) => piece.getAttribute('data-ov-part'));
    expect(pieces()).toEqual(['glyph', 'heading-text']);
    expect(
      screen
        .getByRole('columnheader', { name: 'config' })
        .querySelector('[data-ov-part="heading-text"]')?.textContent,
    ).toBe('config');
    expect(
      screen
        .getByRole('columnheader', { name: 'tls' })
        .querySelector('[data-ov-part="heading"] > [data-ov-part="heading-text"]')?.textContent,
    ).toBe('tls');
    expect(
      screen.getByRole('columnheader', { name: 'tls' }).querySelector('[data-ov-part="glyph"]'),
    ).toBeNull();
    rerender(
      matrix({
        columns: [
          { id: 'config', label: 'config', visual: { fallback: 'server' } },
          { id: 'long', label: 'database-credentials' },
        ],
      }),
    );
    expect(grid().getAttribute('data-ov-vertical')).toBe('true');
    expect(pieces()).toEqual(['glyph', 'heading-text']);
  });

  it('keeps a link in the text of a heading, so that the glyph is no part of the link', () => {
    const handler: LinkHandler = { hrefOf: (target) => `#/${target.page}`, onOpen: vi.fn() };
    render(
      <LinkProvider handler={handler}>
        {matrix({
          columns: [
            {
              id: 'config',
              label: 'config',
              to: { page: 'sources' },
              visual: { fallback: 'server' },
            },
          ],
        })}
      </LinkProvider>,
    );
    const heading = screen
      .getByRole('columnheader', { name: 'config' })
      .querySelector('[data-ov-part="heading"]');
    expect(heading?.querySelector('[data-ov-part="heading-text"] > a')?.textContent).toBe('config');
    expect(heading?.querySelector('[data-ov-part="glyph"] a')).toBeNull();
  });
});

describe('Matrix props', () => {
  it('passes data attributes through but owns the role, the name, the children and the styling', () => {
    const Loose = Matrix as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="Usage"
        corner="Units"
        rows={ROWS}
        columns={COLUMNS}
        cell={none}
        data-testid="probe"
        data-ov-part="overridden"
        role="grid"
        aria-label="Other"
        className="restyled"
        style={{ width: 1 }}
        tabIndex={3}
      >
        extra
      </Loose>,
    );
    const region = screen.getByTestId('probe');
    expect(region.getAttribute('role')).toBe('region');
    expect(region.getAttribute('aria-label')).toBe('Usage');
    expect(region.getAttribute('data-ov-part')).toBe('matrix');
    expect(region.getAttribute('class')).not.toContain('restyled');
    expect(region.hasAttribute('style')).toBe(false);
    expect(region.getAttribute('tabindex')).toBe('0');
    expect(region.textContent).not.toContain('extra');
  });

  it('is typed closed', () => {
    // @ts-expect-error the matrix needs its accessible name
    const noLabel: MatrixProps = { corner: 'a', rows: [], columns: [], cell: none };
    // @ts-expect-error the corner names what the rows are
    const noCorner: MatrixProps = { label: 'a', rows: [], columns: [], cell: none };
    // @ts-expect-error a mark needs its words
    const noWords: MatrixMark = { icon: 'lock' };
    // @ts-expect-error a mark's tone comes from a closed set
    const tone: MatrixMark = { label: 'a', tone: 'purple' };
    const styled: MatrixProps = {
      label: 'a',
      corner: 'a',
      rows: [],
      columns: [],
      cell: none,
      // @ts-expect-error a consumer cannot restyle a kit part
      style: { width: 1 },
    };
    expect([noLabel, noCorner, noWords, tone, styled]).toHaveLength(5);
  });
});

describe('the Matrix examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('table').length, name).toBeGreaterThan(0);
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

const css = await readFile(path.join(import.meta.dirname, 'Matrix.module.css'), 'utf8');

describe('the Matrix stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('is as wide as its content and scrolls when its place is narrower, keeping the row names in view', () => {
    expect(declarationsOf(css, '.root')).toMatchObject({
      'max-inline-size': '100%',
      'overflow-x': 'auto',
    });
    expect(declarationsOf(css, '.table')['inline-size']).toBe('max-content');
    expect(declarationsOf(css, '.rowHeader').position).toBe('sticky');
    expect(declarationsOf(css, '.rowHeader')['background-color']).toBe(
      'var(--ov-surface-content-cover)',
    );
    expect(declarationsOf(css, '.corner')['background-color']).toBe(
      'var(--ov-surface-content-cover)',
    );
    expect(declarationsOf(css, '.corner').position).toBe('sticky');
  });

  it('turns an upright column name by writing mode, so that its text stays text, and turns nothing else: the glyph stays upright on the same axis as the text', () => {
    expect(declarationsOf(css, ".table[data-ov-vertical='true'] .headingText")).toMatchObject({
      'writing-mode': 'vertical-rl',
      transform: 'rotate(180deg)',
    });
    const glyphRules = cssRules(css).filter(({ selector }) =>
      /\.glyph(?![A-Za-z])/u.test(selector),
    );
    const headingRules = cssRules(css).filter(({ selector }) =>
      /\.heading(?![A-Za-z])/u.test(selector),
    );
    expect(glyphRules.length).toBeGreaterThan(0);
    expect(headingRules.length).toBeGreaterThan(0);
    expect(glyphRules.every(({ declarations }) => declarations.transform === undefined)).toBe(true);
    expect(
      headingRules.every(
        ({ declarations }) =>
          declarations['writing-mode'] === undefined && declarations.transform === undefined,
      ),
    ).toBe(true);
  });

  it('stacks an upright heading as a column that centres the glyph and the text on one axis, the glyph at the bottom over the marks, the text above it with room between them', () => {
    expect(declarationsOf(css, ".table[data-ov-vertical='true'] .heading")).toMatchObject({
      display: 'inline-flex',
      'flex-direction': 'column-reverse',
      'align-items': 'center',
      gap: 'var(--ov-spacing-8)',
    });
  });

  it('gives the columns room: a head and a cell are 8 px and 4 px from their edges, so that a column of one mark and one glyph are the same 32 px wide', () => {
    expect(declarationsOf(css, '.column')['padding-inline']).toBe('var(--ov-spacing-8)');
    expect(declarationsOf(css, '.cell')['padding-inline']).toBe('var(--ov-spacing-4)');
  });

  it('centres a mark in its column, keeps a row as high as a row of a list, and hovers it as a list does, over the fill of its cells', () => {
    expect(declarationsOf(css, '.cell')['text-align']).toBe('center');
    expect(declarationsOf(css, '.row > *')['block-size']).toBe('var(--ov-row-height)');
    expect(declarationsOf(css, '.row:hover > *')['background-image']).toContain(
      'var(--ov-hover-row)',
    );
    expect(declarationsOf(css, '.row:hover > *')['background-color']).toBeUndefined();
  });
});
