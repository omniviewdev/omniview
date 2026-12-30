// The chosen row: a press chooses, the arrows move the choice, Enter and a double click open.
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axe from 'axe-core';
import { createRef, useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DataTable } from './DataTable';
import type { DataTableColumn, DataTableHandle, DataTableProps } from './types';

afterEach(cleanup);
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 240 : 0;
  },
});

type Item = { readonly key: string; readonly note?: string };
const some = (count: number): readonly Item[] =>
  Array.from({ length: count }, (_, index) => ({ key: `item-${String(index)}` }));
const opened = vi.fn();
const columns: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    cell: ({ key }) => (
      <a
        href={`#${key}`}
        onClick={() => {
          opened(key);
        }}
      >
        {key}
      </a>
    ),
    text: ({ key }) => key,
  },
  {
    id: 'state',
    header: 'State',
    fit: 'fixed',
    width: 90,
    cell: ({ key, note }) => <span>{note ?? `state of ${key}`}</span>,
  },
  {
    id: 'address',
    header: 'Address',
    fit: 'fixed',
    width: 90,
    cell: ({ key }) => <span data-ov-selectable="">{`address of ${key}`}</span>,
  },
];

function Items({
  range = true,
  ticks = false,
  ...props
}: Partial<DataTableProps<Item>> & { readonly range?: boolean; readonly ticks?: boolean }) {
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  return (
    <>
      <button type="button">Before</button>
      <DataTable
        label="Items"
        rows={some(5)}
        getRowKey={({ key }) => key}
        columns={columns}
        selection={
          ticks
            ? {
                selected,
                label: ({ key }) => `Select ${key}`,
                onToggle: ({ key }) => {
                  setSelected((was) => {
                    const next = new Set(was);
                    if (!next.delete(key)) {
                      next.add(key);
                    }

                    return next;
                  });
                },
                onRange: range
                  ? (rows, on) => {
                      setSelected((was) => {
                        const next = new Set(was);
                        for (const { key } of rows) {
                          if (on) {
                            next.add(key);
                          } else {
                            next.delete(key);
                          }
                        }

                        return next;
                      });
                    }
                  : undefined,
              }
            : undefined
        }
        {...props}
      />
    </>
  );
}

const show = (props: Parameters<typeof Items>[0] = {}) => {
  opened.mockClear();
  return render(<Items {...props} />);
};

const region = () => screen.getByRole('region', { name: 'Items' });
const state = (index: number) => screen.getByText(`state of item-${String(index)}`);
/** The chosen row, as it is said. */
const chosen = () =>
  Array.from(document.querySelectorAll('tr[aria-selected="true"] a'), (name) => name.textContent);
const ticked = () =>
  screen
    .getAllByRole<HTMLInputElement>('checkbox')
    .filter(({ checked }) => checked)
    .map((box) => box.getAttribute('aria-label'));

describe('a press on a row', () => {
  it('chooses that row alone, gives it the focus, and opens nothing', async () => {
    show();
    await userEvent.click(state(1));
    expect(chosen()).toEqual(['item-1']);
    expect(document.activeElement).toBe(state(1).closest('tr'));
    await userEvent.click(state(3));
    expect(chosen()).toEqual(['item-3']);
    expect(screen.getAllByRole('row', { selected: true })).toEqual([state(3).closest('tr')]);
    expect(opened).not.toHaveBeenCalled();
  });

  it('on the name opens at once', async () => {
    show();
    await userEvent.click(screen.getByRole('link', { name: 'item-2' }));
    expect(opened).toHaveBeenCalledExactlyOnceWith('item-2');
    expect(chosen()).toEqual(['item-2']);
  });

  it('twice opens the row by its name, but where a word is selected by it', async () => {
    show();
    await userEvent.dblClick(screen.getByText('address of item-1'));
    expect(opened).not.toHaveBeenCalled();
    await userEvent.dblClick(state(1));
    expect(opened).toHaveBeenCalledExactlyOnceWith('item-1');
  });

  it('twice does what the owner says in place of the name', async () => {
    const onRowActivate = vi.fn();
    show({ onRowActivate });
    await userEvent.dblClick(state(1));
    expect(onRowActivate).toHaveBeenCalledOnce();
    expect(opened).not.toHaveBeenCalled();
  });

  it('chooses with the second button too, whose menu is that of the row', async () => {
    show();
    await userEvent.pointer({ keys: '[MouseRight]', target: state(2) });
    expect(chosen()).toEqual(['item-2']);
  });
});

describe('the keys', () => {
  it('move the choice with the arrows, Home and End, and Enter opens', async () => {
    show();
    await userEvent.click(state(1));
    await userEvent.keyboard('{ArrowDown}{ArrowDown}');
    expect(chosen()).toEqual(['item-3']);
    await userEvent.keyboard('{ArrowUp}{Enter}');
    expect(opened).toHaveBeenCalledExactlyOnceWith('item-2');
    await userEvent.keyboard('{End}');
    expect(chosen()).toEqual(['item-4']);
    await userEvent.keyboard('{Home}');
    expect(chosen()).toEqual(['item-0']);
  });

  it('go over a row that only names the ones below it, and Tab and a press choose none', async () => {
    show({ isSection: ({ key }) => key === 'item-0' || key === 'item-3' });
    await userEvent.dblClick(state(0));
    expect(chosen()).toEqual([]);
    expect(opened).not.toHaveBeenCalled();
    expect(state(0).closest('tr')?.hasAttribute('tabindex')).toBe(false);
    await userEvent.click(state(2));
    await userEvent.keyboard('{ArrowDown}');
    expect(chosen()).toEqual(['item-4']);
    await userEvent.keyboard('{ArrowUp}');
    expect(chosen()).toEqual(['item-2']);
    await userEvent.keyboard('{Home}');
    expect(chosen()).toEqual(['item-1']);
    await userEvent.keyboard('{ArrowUp}');
    expect(chosen()).toEqual(['item-1']);
  });

  it('go from a row to its controls and back', async () => {
    show();
    await userEvent.click(state(1));
    await userEvent.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'item-1' }));
    await userEvent.keyboard('{ArrowLeft}');
    expect(document.activeElement).toBe(state(1).closest('tr'));
  });

  it('begin at the first row where the list has the focus and none is chosen', async () => {
    show();
    region().focus();
    expect(chosen()).toEqual([]);
    await userEvent.keyboard('{ArrowDown}');
    expect(chosen()).toEqual(['item-0']);
  });

  it('come to the chosen row with Tab, and leave the table with the next', async () => {
    show();
    await userEvent.click(state(2));
    screen.getByRole('button', { name: 'Before' }).focus();
    await userEvent.tab();
    await userEvent.tab();
    expect(document.activeElement).toBe(state(2).closest('tr'));
    await userEvent.tab();
    expect(region().contains(document.activeElement)).toBe(false);
    expect(chosen()).toEqual(['item-2']);
  });

  it('tick the chosen row with Space', async () => {
    show({ ticks: true });
    await userEvent.click(state(1));
    await userEvent.keyboard(' ');
    expect(ticked()).toEqual(['Select item-1']);
    await userEvent.keyboard('{ArrowDown}');
    expect([chosen(), ticked()]).toEqual([['item-2'], ['Select item-1']]);
  });
});

describe('several rows', () => {
  const press = async (key: 'Shift' | 'Meta', index: number) => {
    const user = userEvent.setup();
    await user.keyboard(`{${key}>}`);
    await user.click(state(index));
    await user.keyboard(`{/${key}}`);
  };

  it('are ticked from the chosen one to the one that Shift presses, which then is the chosen one', async () => {
    show({ ticks: true });
    await userEvent.click(state(1));
    await press('Shift', 3);
    expect(ticked()).toEqual(['Select item-1', 'Select item-2', 'Select item-3']);
    expect(chosen()).toEqual(['item-3']);
    expect(document.activeElement).toBe(state(3).closest('tr'));
    // It goes on from where it began.
    await press('Shift', 4);
    expect(ticked()).toHaveLength(4);
    expect(opened).not.toHaveBeenCalled();
  });

  it('are ticked one by one with Command, the chosen one with the first of them', async () => {
    show({ ticks: true });
    await userEvent.click(state(0));
    await press('Meta', 2);
    expect(ticked()).toEqual(['Select item-0', 'Select item-2']);
    await press('Meta', 4);
    expect(ticked()).toEqual(['Select item-0', 'Select item-2', 'Select item-4']);
    await press('Meta', 0);
    expect(ticked()).toEqual(['Select item-2', 'Select item-4']);
  });

  it('are none where rows are not ticked: the press chooses the one', async () => {
    show();
    await userEvent.click(state(0));
    await press('Shift', 2);
    await press('Meta', 3);
    expect(chosen()).toEqual(['item-3']);
    expect(screen.getAllByRole('row', { selected: true })).toHaveLength(1);
  });
});

describe('the rows under a choice', () => {
  it('may change and move: the choice stays with its row', async () => {
    const view = show();
    await userEvent.click(state(1));
    view.rerender(
      <Items
        rows={[{ key: 'new' }, ...some(5).toReversed()].map((row) => ({ ...row, note: 'x' }))}
      />,
    );
    expect(chosen()).toEqual(['item-1']);
    expect(document.activeElement?.querySelector('a')?.textContent).toBe('item-1');
    await userEvent.keyboard('{ArrowDown}');
    expect(chosen()).toEqual(['item-0']);
  });

  it('may lose the chosen one: the row in its place is chosen while the list has the focus', async () => {
    const view = show();
    await userEvent.click(state(1));
    view.rerender(<Items rows={some(5).filter(({ key }) => key !== 'item-1')} />);
    expect(chosen()).toEqual(['item-2']);
  });

  it('may scroll it away: the list keeps the focus, and the arrows go on from it', async () => {
    vi.spyOn(HTMLElement.prototype, 'scrollTop', 'get').mockImplementation(function top(
      this: HTMLElement,
    ) {
      return Number(this.dataset.top ?? 0);
    });
    vi.spyOn(HTMLElement.prototype, 'scrollTop', 'set').mockImplementation(function top(
      this: HTMLElement,
      to: number,
    ) {
      this.dataset.top = String(to);
      fireEvent.scroll(this);
    });
    show({ rows: some(10_000) });
    await userEvent.click(state(2));
    act(() => {
      region().scrollTop = 120_000;
    });
    await vi.waitFor(() => {
      expect(screen.queryByText('state of item-2')).toBeNull();
    });
    expect(document.activeElement).toBe(region());
    await userEvent.keyboard('{ArrowDown}');
    await vi.waitFor(() => {
      expect(document.activeElement).toBe(state(3).closest('tr'));
    });
    expect(chosen()).toEqual(['item-3']);
    vi.restoreAllMocks();
  });
});

it('follows the row that is shown beside the table, and says each to assistive technology', async () => {
  const view = show({ current: 'item-1', ticks: true });
  expect(chosen()).toEqual(['item-1']);
  await userEvent.click(state(3));
  expect(chosen()).toEqual(['item-3']);
  expect(state(1).closest('tr')?.getAttribute('data-ov-chosen')).toBe('quiet');
  const grid = screen.getByRole('grid', { name: 'Items' });
  const said = () => grid.querySelectorAll('tr[aria-selected="true"]');
  expect(said()).toHaveLength(1);
  await userEvent.click(screen.getByRole('checkbox', { name: 'Select item-0' }));
  // A tick is the box's to say, and its row has the fill of the chosen one.
  expect(said()).toHaveLength(1);
  expect(state(0).closest('tr')?.getAttribute('data-ov-chosen')).toBe('');
  view.rerender(<Items current="item-0" ticks />);
  expect(chosen()).toEqual(['item-0']);
  const { violations } = await axe.run(view.container, {
    rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
  });
  expect(violations.map(({ id }) => id)).toEqual([]);
});

it('is the row that is brought into view with the focus, which stays off the controls in it', () => {
  const handle = createRef<DataTableHandle>();
  show({ handle });
  act(() => {
    handle.current!.reveal('item-2', { focus: true });
  });
  expect(document.activeElement).toBe(state(2).closest('tr'));
  expect(chosen()).toEqual(['item-2']);
});
