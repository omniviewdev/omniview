// A focused row that goes leaves the focus on the row that took its place, not on the page.
import { act, cleanup, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn } from './types';

afterEach(cleanup);
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});

type Item = { readonly key: string };
const columns: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    cell: (row) => <a href={`#${row.key}`}>{row.key}</a>,
    text: (row) => row.key,
  },
];
const getRowKey = (row: Item) => row.key;

function table() {
  let keep: (keys: readonly string[]) => void = vi.fn();
  function Items() {
    const [rows, setRows] = useState<readonly Item[]>(
      ['alpha', 'beta', 'gamma'].map((key) => ({ key })),
    );
    keep = (keys) => {
      setRows(keys.map((key) => ({ key })));
    };

    return <DataTable label="Items" rows={rows} getRowKey={getRowKey} columns={columns} />;
  }

  render(<Items />);
  return (keys: readonly string[]) => {
    act(() => {
      keep(keys);
    });
  };
}

const focused = () => document.activeElement?.textContent;

describe('the focus of a row that goes', () => {
  it('goes to the row that took its place, and to the one before it where it was the last', () => {
    const keep = table();
    screen.getByRole('link', { name: 'beta' }).focus();

    keep(['alpha', 'gamma']);
    const after = focused();
    keep(['alpha']);

    expect([after, focused()]).toEqual(['gamma', 'alpha']);
  });

  it('is left alone where the person has gone elsewhere', () => {
    const keep = table();
    const link = screen.getByRole('link', { name: 'beta' });
    link.focus();
    link.blur();
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }));

    keep(['alpha', 'gamma']);

    expect(document.activeElement).toBe(document.body);
  });
});
