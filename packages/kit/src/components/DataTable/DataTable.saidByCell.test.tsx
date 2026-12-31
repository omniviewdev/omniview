// A column of words that says neither its `text` nor what it sorts by: its width comes from the words its cells draw.
import { render } from '@testing-library/react';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { CellView, type Cell } from '../CellView';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

const LONG = 'snippets,backup,images,rootdir';
beforeAll(() => {
  for (const [side, size] of [
    ['clientHeight', 480],
    ['clientWidth', 1000],
  ] as const) {
    Object.defineProperty(HTMLElement.prototype, side, {
      configurable: true,
      get: function get(this: HTMLElement) {
        return this.getAttribute('role') === 'region' ? size : 0;
      },
    });
  }

  // jsdom has no canvas: the table measures text with its estimate of seven pixels a character.
  HTMLCanvasElement.prototype.getContext = () => null;
});

type Item = { readonly id: string };
const rows = (count: number): Item[] =>
  Array.from({ length: count }, (_, index) => ({ id: `item-${index}` }));
const name: DataTableColumn<Item> = {
  id: 'name',
  header: 'Name',
  fit: 'id',
  cell: (row) => row.id,
  text: (row) => row.id,
};
// Takes the room that is over, so that a column has what it needs and no more.
const notes: DataTableColumn<Item> = {
  id: 'notes',
  header: 'Notes',
  fit: 'flex',
  cell: () => '',
  text: () => 'n'.repeat(70),
};

function widthOf(column: Partial<DataTableColumn<Item>>, count = 3): number {
  const { container, unmount } = render(
    <DataTable
      label="Items"
      rows={rows(count)}
      getRowKey={(row) => row.id}
      columns={[
        name,
        { id: 'words', header: 'W', fit: 'flex', cell: () => '', ...column },
        notes,
        { ...notes, id: 'more', text: () => 'm'.repeat(20) },
      ]}
    />,
  );
  const width = Number.parseFloat(
    container.querySelectorAll('col')[1]!.style.getPropertyValue('--_width'),
  );
  unmount();
  return width;
}

const drawn = (value: Cell): Partial<DataTableColumn<Item>> => ({
  cell: () => <CellView cell={value} />,
});

describe('a column that says no text', () => {
  const said = widthOf({ cell: () => LONG, text: () => LONG });

  it.each([
    ['a string', { cell: () => LONG }],
    ['a text', drawn({ kind: 'text', text: LONG })],
    ['a reference', drawn({ kind: 'ref', text: LONG })],
    ['a state', drawn({ kind: 'status', label: LONG, role: 'healthy' })],
    ['tags', drawn({ kind: 'tags', items: LONG.split(',').map((text) => ({ text })) })],
  ] as ReadonlyArray<[string, Partial<DataTableColumn<Item>>]>)(
    'has the room its cells need when they draw %s',
    (_, column) => {
      expect(widthOf({})).toBeLessThan(said);
      expect(widthOf(column)).toBeGreaterThanOrEqual(said);
    },
  );

  it('counts the icon of a chip', () => {
    const chip = { text: LONG, icon: 'server' } as const;
    const { icon: _, ...bare } = chip;
    expect(widthOf(drawn({ kind: 'tags', items: [chip] }))).toBeGreaterThan(
      widthOf(drawn({ kind: 'tags', items: [bare] })) + 14,
    );
  });

  it('is not read cell by cell in a long list, and never when it says its text', () => {
    const cell = vi.fn(() => LONG);
    widthOf({ cell }, 5000);
    expect(cell.mock.calls.length).toBeLessThan(500);
    const text = vi.fn(() => LONG);
    cell.mockClear();
    widthOf({ cell, text }, 3);
    expect(cell).toHaveBeenCalledTimes(3);
  });

  it('stays as it is when a cell cannot be read, and draws the page all the same', () => {
    const failing = (row: Item) => {
      if (row.id === 'item-150') {
        throw new Error('row 150');
      }

      return LONG;
    };
    expect(widthOf({ cell: failing }, 200)).toBeGreaterThanOrEqual(said);
    // A plugin's own JavaScript is held to no type.
    const figure: Cell = JSON.parse('{ "kind": "text", "text": 5 }');
    expect(widthOf(drawn(figure))).toBeGreaterThan(0);
  });

  it('leaves a column of a width of its own as wide as it says', () => {
    const fixed = { fit: 'fixed', width: 90 } as const;
    expect(widthOf({ ...fixed, cell: () => LONG })).toBe(widthOf({ ...fixed, cell: () => '' }));
  });
});
