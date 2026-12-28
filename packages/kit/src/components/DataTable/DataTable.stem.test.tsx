import { act, fireEvent, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

type Item = { readonly id: string; readonly name: string };
const ROWS: readonly Item[] = Array.from({ length: 200 }, (_, index) => ({
  id: String(index),
  name: index === 150 ? `omni-${'long'.repeat(20)}` : `omni-n${index}`,
}));
const read = vi.fn<(row: Item) => string>((row) => row.name);
const measured = vi.fn<(text: string) => void>();
const columns: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'fixed',
    width: 200,
    stem: 'omni-',
    text: read,
    cell: (row) => <MiddleEllipsis>{row.name}</MiddleEllipsis>,
  },
];
const getRowKey = (row: Item) => row.id;
const table = (rows: readonly Item[]) => (
  <DataTable label="T" rows={rows} getRowKey={getRowKey} columns={columns} maxHeight={240} />
);

// jsdom lays nothing out: a cell is 200 px, a character 7 px.
function sized() {
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) {
    return this.tagName === 'TD' ? 200 : 600;
  });
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(240);
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(() =>
    Object.assign(Object.create(null), {
      font: '',
      measureText: (text: string) => {
        measured(text);
        return { width: text.length * 7 };
      },
    }),
  );
}
const stems = (container: Element) =>
  [...container.querySelectorAll('[data-ov-stem]')].map((name) => name.hasAttribute('data-ov-cut'));

afterEach(() => {
  vi.restoreAllMocks();
  read.mockClear();
  measured.mockClear();
});

describe('the stems of a column that says its texts', () => {
  it('give way before anything is scrolled to, from the longest name among all rows, and do not change with a scroll', () => {
    sized();
    const view = render(table(ROWS));
    const first = stems(view.container);
    expect(first.length).toBeGreaterThan(0);
    expect(first).not.toContain(false);
    expect(view.container.querySelector('[data-ov-stem]')?.getAttribute('data-ov-tip')).toBe(
      'omni-n0',
    );

    read.mockClear();
    measured.mockClear();
    const region = view.container.querySelector('[role="region"]')!;
    act(() => {
      fireEvent.scroll(region, { target: { scrollTop: 3000 } });
    });
    expect(stems(view.container)).not.toContain(false);
    expect(measured).not.toHaveBeenCalled();
    expect(read).not.toHaveBeenCalled();
  });

  it('are judged again for other rows: none give way once the long name is gone', () => {
    sized();
    const view = render(table(ROWS));
    view.rerender(table(ROWS.filter((row) => row.id !== '150')));
    expect(stems(view.container)).not.toContain(true);
    expect(view.container.querySelector('[data-ov-stem]')?.hasAttribute('data-ov-tip')).toBe(false);
  });
});
