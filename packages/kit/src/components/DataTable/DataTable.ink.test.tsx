import { readFileSync } from 'node:fs';
import path from 'node:path';
import { cleanup, render } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { DataTable, type DataTableColumn } from './index';

type Item = { readonly id: string };
const column = (id: string, fit?: 'id' | 'fixed'): DataTableColumn<Item> => ({
  id,
  header: id,
  ...(fit === 'fixed' ? { fit, width: 80 } : { fit: fit ?? 'flex' }),
  cell: () => id,
});
const named = (columns: ReadonlyArray<DataTableColumn<Item>>) => {
  const { container } = render(
    <DataTable label="Items" columns={columns} rows={[{ id: 'one' }]} getRowKey={({ id }) => id} />,
  );
  return [...container.querySelectorAll('tbody td[data-ov-name]')].map((cell) => cell.textContent);
};

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get: function get(this: HTMLElement) {
      return this.getAttribute('role') === 'region' ? 600 : 0;
    },
  });
  HTMLCanvasElement.prototype.getContext = () => null;
});
afterEach(cleanup);

describe('the ink of a list', () => {
  it('has one name in a row: the first identity, or the first column where the table names none', () => {
    expect(named([column('state', 'fixed'), column('name', 'id'), column('image', 'id')])).toEqual([
      'name',
    ]);
    cleanup();
    expect(named([column('first'), column('second')])).toEqual(['first']);
  });

  it('is the text of the page for the name, and the second level for what stands beside it; a chosen row has one', () => {
    const css = readFileSync(path.join(import.meta.dirname, 'DataTable.module.css'), 'utf8');
    expect(declarationsOf(css, '.cell').color).toBe('var(--ov-fg-muted)');
    expect(declarationsOf(css, '.cell[data-ov-name]').color).toBe('var(--ov-fg)');
    const chosen = cssRules(css).find(({ selector }) =>
      selector.startsWith('.row[data-ov-chosen] > .cell,'),
    );
    expect(chosen?.declarations.color).toBe('var(--ov-fg)');
  });
});
