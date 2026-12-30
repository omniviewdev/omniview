// The arrows move between the controls of a table's rows.
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MenuHost } from '../Menu';
import { SensitiveValue } from '../SensitiveValue';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableRowButtons } from './types';

afterEach(cleanup);
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});

type Item = { readonly key: string; readonly name: string };
const rows: readonly Item[] = ['alpha', 'beta', 'gamma'].map((name) => ({ key: name, name }));
const columns: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    cell: (row) => <a href={`#${row.name}`}>{row.name}</a>,
    text: (row) => row.name,
  },
];
const getRowKey = (row: Item) => row.key;
const opened = vi.fn(() => [
  { kind: 'action' as const, id: 'open', label: 'Open', onSelect: () => undefined },
]);

function table(rowButtons?: DataTableRowButtons<Item>) {
  opened.mockClear();
  render(
    <MenuHost menus={{ rows: opened }}>
      <button type="button">Before</button>
      <DataTable
        label="Items"
        rows={rows}
        getRowKey={getRowKey}
        columns={columns}
        rowMenu="rows"
        rowMenuLabel={(row) => `Actions for ${row.name}`}
        rowButtons={rowButtons}
        selection={{
          selected: new Set(),
          onToggle: () => undefined,
          label: (row) => `Select ${row.name}`,
        }}
      />
      <button type="button">After</button>
    </MenuHost>,
  );
}

const focused = () =>
  document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.textContent;
const key = async (name: string) => {
  await userEvent.keyboard(`{${name}}`);
  return focused();
};

describe('the controls of the rows', () => {
  it('are moved between with the arrows, Home and End', async () => {
    table();
    screen.getByRole('checkbox', { name: 'Select alpha' }).focus();

    expect([
      await key('ArrowRight'),
      await key('ArrowRight'),
      await key('ArrowRight'),
      await key('ArrowDown'),
      await key('ArrowLeft'),
      await key('ArrowUp'),
      await key('End'),
      await key('Home'),
    ]).toEqual([
      'alpha',
      'Actions for alpha',
      'Actions for alpha',
      'Actions for beta',
      'beta',
      'alpha',
      'Actions for alpha',
      'Select alpha',
    ]);
    // ArrowDown on the button that opens a row's menu moves; it opens with Enter or Space.
    expect(opened).not.toHaveBeenCalled();
  });

  it('keep no key that moves nothing, so that what stands around the table hears it, and open no menu at the last row', async () => {
    table();
    const heard: string[] = [];
    const listen = (event: KeyboardEvent) => {
      if (!event.defaultPrevented) {
        heard.push(event.key);
      }
    };

    document.body.addEventListener('keydown', listen);
    // The key alone, as the table hears it: a browser's own answer to it (a caret, a scroll) is not this test's.
    const press = (role: 'link' | 'button' | 'checkbox', name: string, ...keys: string[]) => {
      const control = screen.getByRole(role, { name });
      control.focus();
      for (const pressed of keys) {
        fireEvent.keyDown(control, { key: pressed });
        expect(document.activeElement, `${pressed} on ${name}`).toBe(control);
      }
    };

    press('link', 'alpha', 'ArrowUp');
    press('checkbox', 'Select alpha', 'ArrowLeft', 'Home');
    press('link', 'gamma', 'ArrowDown');
    press('button', 'Actions for alpha', 'ArrowRight', 'End');
    expect(heard).toEqual(['ArrowUp', 'ArrowLeft', 'Home', 'ArrowDown', 'ArrowRight', 'End']);

    heard.length = 0;
    press('button', 'Actions for gamma', 'ArrowDown');
    press('button', 'Actions for alpha', 'ArrowUp');
    expect(opened).not.toHaveBeenCalled();
    expect(heard).toEqual([]);
    document.body.removeEventListener('keydown', listen);
  });

  it('include the row buttons: along the row to each, and up or down to the same button of the next one', async () => {
    const onPress = vi.fn();
    table({
      items: [
        { id: 'logs', label: 'Logs' },
        { id: 'shell', label: 'Shell' },
      ],
      rowName: (row) => row.name,
      onPress,
    });
    screen.getByRole('link', { name: 'alpha' }).focus();

    expect([
      await key('ArrowRight'),
      await key('ArrowRight'),
      await key('ArrowDown'),
      await key('ArrowRight'),
      await key('ArrowUp'),
    ]).toEqual([
      'Logs for alpha',
      'Shell for alpha',
      'Shell for beta',
      'Actions for beta',
      'Actions for alpha',
    ]);
    await key('ArrowLeft');
    await key('Enter');
    expect(onPress).toHaveBeenCalledExactlyOnceWith(rows[0], 'shell', expect.anything());
  });

  it('are reached over a row that has none: the heading of a part of the list', async () => {
    const parts: ReadonlyArray<DataTableColumn<Item>> = [
      {
        id: 'name',
        header: 'Name',
        fit: 'id',
        cell: (row) => (row.key === 'heading' ? row.name : <a href={`#${row.name}`}>{row.name}</a>),
        text: (row) => row.name,
      },
    ];
    render(
      <DataTable
        label="Items"
        rows={[
          { key: 'x', name: 'first' },
          { key: 'heading', name: 'Later' },
          { key: 'y', name: 'last' },
        ]}
        getRowKey={getRowKey}
        columns={parts}
      />,
    );
    screen.getByRole('link', { name: 'first' }).focus();
    expect([await key('ArrowDown'), await key('ArrowUp')]).toEqual(['last', 'first']);
  });

  it('reach the Hide, the value and the Copy of a shown value', async () => {
    const value: ReadonlyArray<DataTableColumn<Item>> = [
      {
        id: 'value',
        header: 'Value',
        fit: 'flex',
        text: () => 'hidden',
        cell: (row) => (
          <SensitiveValue label={row.name} resetKey={row.key} reveal={async () => 's3cret'} />
        ),
      },
    ];
    render(<DataTable label="Secrets" rows={rows} getRowKey={getRowKey} columns={value} />);
    await userEvent.click(screen.getByRole('button', { name: 'Reveal alpha' }));
    (await screen.findByRole('button', { name: 'Hide alpha' })).focus();

    expect([await key('ArrowRight'), await key('ArrowRight')]).toEqual(['alpha', 'Copy alpha']);
    expect(document.querySelectorAll('tbody [tabindex="0"]')).toHaveLength(1);
  });
});
