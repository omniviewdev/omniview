// The parts of a grouped list: a heading over all columns, its box, boxes and menus drawn when they are needed, `Space` that ticks, a press that ticks, a name field in a heading, and a row that is brought into view.
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createRef, useState } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { LinkProvider } from '../Link';
import { MenuHost, useMenu } from '../Menu';
import { DataTable } from './DataTable';
import type {
  DataTableColumn,
  DataTableHandle,
  DataTableHeading,
  DataTableProps,
  DataTableSelection,
} from './types';

type Row = {
  readonly id: string;
  readonly folder?: true;
  readonly fixed?: true;
  readonly kids?: readonly Row[] | 'loading';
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

const opened = vi.fn();
const columns: ReadonlyArray<DataTableColumn<Row>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    cell: (row) => (
      <>
        <span>{row.id}</span>
        <button type="button" onClick={opened} aria-label={`Open ${row.id}`} />
      </>
    ),
  },
  { id: 'size', header: 'Size', fit: 'fixed', width: 80, cell: (row) => row.id.length },
];
const getRowKey = (row: Row) => row.id;
const children = (row: Row) => row.kids;
const heading = (row: Row): DataTableHeading | undefined =>
  row.folder
    ? { name: row.id, count: row.kids?.length, countLabel: `${row.kids?.length} rows` }
    : undefined;

const SHARED: Row = { id: 'shared' };
const ROWS: readonly Row[] = [
  { id: 'Lab', folder: true, kids: [{ id: 'a' }, SHARED, { id: 'locked', fixed: true }] },
  { id: 'Pay', folder: true, kids: [{ id: 'b' }, SHARED] },
  { id: 'Old', folder: true, kids: [{ id: 'c' }] },
];

type Extra = Partial<Omit<DataTableProps<Row>, 'selection' | 'nest'>> & {
  readonly select?: Partial<DataTableSelection<Row>>;
  readonly heading?: (row: Row) => DataTableHeading | undefined;
  readonly start?: readonly string[];
  readonly shut?: readonly string[];
};

const told = vi.fn();
const activated = vi.fn();
afterEach(() => {
  vi.clearAllMocks();
});

function List({ select, heading: own = heading, start = [], shut = ['Old'], ...extra }: Extra) {
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set(start));
  const rows = extra.rows ?? ROWS;
  const [open, setOpen] = useState<ReadonlySet<string>>(
    () => new Set(rows.map(getRowKey).filter((id) => !shut.includes(id))),
  );
  const put = (some: readonly Row[], on: boolean) => {
    told(some.map(getRowKey), on);
    setSelected((before) => {
      const next = new Set(before);
      for (const row of some) {
        next[on ? 'add' : 'delete'](row.id);
      }

      return next;
    });
  };

  return (
    <DataTable
      label="Items"
      getRowKey={getRowKey}
      columns={columns}
      onRowActivate={(row) => {
        activated(row.id);
      }}
      {...extra}
      rows={rows}
      nest={{ children, open, onOpenChange: setOpen, heading: own }}
      selection={{
        selected,
        label: (row) => `Select ${row.id}`,
        onToggle: (row) => {
          put([row], !selected.has(row.id));
        },
        onRange: put,
        selectable: (row) => row.fixed !== true,
        ...select,
      }}
    />
  );
}

const line = (name: string, at = 0) =>
  screen
    .getAllByRole('row')
    .filter((row) => row.querySelector('[data-ov-part="content"] span')?.textContent === name)[at]!;
const head = (name: string) =>
  screen
    .getAllByRole('row')
    .find((row) => row.querySelector('[data-ov-part="heading-name"]')?.textContent === name)!;
const box = (name: string, at = 0) =>
  screen.getAllByRole<HTMLInputElement>('checkbox', { name: `Select ${name}` })[at]!;
const ticked = () => [
  ...new Set(
    screen
      .getAllByRole<HTMLInputElement>('checkbox')
      .filter((one) => one.checked)
      .map((one) => one.getAttribute('aria-label')!.slice('Select '.length)),
  ),
];
const press = (key: string, init: KeyboardEventInit = {}) =>
  fireEvent.keyDown(document.activeElement!, { key, ...init });
const focusOn = (element: HTMLElement) => {
  act(() => {
    element.focus();
  });
};

describe('a heading', () => {
  it('is a row of one cell over all columns, with its level and whether it is open', () => {
    render(<List />);
    const row = head('Lab');
    const cells = within(row).getAllByRole('gridcell');
    expect(cells).toHaveLength(1);
    expect(cells[0]!.getAttribute('colspan')).toBe('3');
    expect(cells[0]!.getAttribute('aria-colspan')).toBe('3');
    expect(row.getAttribute('aria-level')).toBe('1');
    expect(row.getAttribute('aria-expanded')).toBe('true');
    expect(head('Old').getAttribute('aria-expanded')).toBe('false');
    expect(row.hasAttribute('aria-selected')).toBe(false);
    // The number is drawn, and said with what it counts.
    expect(row.textContent).toBe('Lab33 rows');
    expect(within(row).getByText('3').closest('[aria-hidden="true"]')).not.toBeNull();
  });

  it('folds by a press on its name, and is never activated', () => {
    render(<List />);
    fireEvent.click(screen.getByText('Lab'));
    expect(head('Lab').getAttribute('aria-expanded')).toBe('false');
    expect(activated).not.toHaveBeenCalled();
  });

  it('opens what its name names where that is a button or a link, and folds beside it', () => {
    const open = vi.fn();
    const onOpen = vi.fn();
    render(
      <LinkProvider handler={{ hrefOf: () => '#lab', onOpen }}>
        <List
          heading={(row) =>
            row.id === 'Lab'
              ? { name: 'Lab', onOpen: open }
              : row.folder
                ? { name: row.id, to: { page: row.id }, text: 'note' }
                : undefined
          }
        />
      </LinkProvider>,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Lab' }));
    fireEvent.click(screen.getByRole('link', { name: 'Pay' }));
    expect(open).toHaveBeenCalledOnce();
    expect(onOpen).toHaveBeenCalledOnce();
    expect(head('Lab').getAttribute('aria-expanded')).toBe('true');
    expect(head('Pay').getAttribute('aria-expanded')).toBe('true');
    fireEvent.click(within(head('Pay')).getByText('note'));
    expect(head('Pay').getAttribute('aria-expanded')).toBe('false');
  });

  it('folds with Enter, and takes the focus of a row in it that goes', () => {
    render(<List />);
    focusOn(line('a'));
    press('ArrowLeft');
    expect(document.activeElement).toBe(head('Lab'));
    focusOn(line('a'));
    fireEvent.click(head('Lab').querySelector('[data-ov-toggle]')!);
    expect(document.activeElement).toBe(head('Lab'));
    press('Enter');
    expect(head('Lab').getAttribute('aria-expanded')).toBe('true');
  });

  it('is passed by the arrows of a box from box to box, and takes the focus itself from another control', () => {
    render(<List />);
    focusOn(box('b'));
    press('ArrowUp');
    expect(document.activeElement).toBe(box('Pay'));
    press('ArrowDown');
    expect(document.activeElement).toBe(box('b'));
    focusOn(screen.getByRole('button', { name: 'Open b' }));
    press('ArrowUp');
    expect(document.activeElement).toBe(head('Pay'));
  });

  it('has nothing to fold while no row is in it', () => {
    render(<List rows={[{ id: 'Empty', folder: true, kids: [] }]} />);
    fireEvent.click(screen.getByText('Empty'));
    expect(head('Empty').hasAttribute('aria-expanded')).toBe(false);
    expect(screen.queryByRole('checkbox', { name: 'Select Empty' })).toBeNull();
  });
});

describe('the box of a heading', () => {
  it('says none, some or all of what can be ticked below it, and takes all of them', () => {
    render(<List />);
    expect(box('Lab').checked).toBe(false);
    expect(box('Lab').indeterminate).toBe(false);
    fireEvent.click(box('a'));
    expect(box('Lab').indeterminate).toBe(true);
    fireEvent.click(box('Lab'));
    expect(told).toHaveBeenLastCalledWith(['a', 'shared'], true);
    expect(box('Lab').checked).toBe(true);
    expect(box('Lab').indeterminate).toBe(false);
    fireEvent.click(box('Lab'));
    expect(told).toHaveBeenLastCalledWith(['a', 'shared'], false);
    expect(ticked()).toEqual([]);
  });

  it('takes the rows of a closed heading, and a row in two headings is ticked in both', () => {
    render(<List />);
    fireEvent.click(box('Old'));
    expect(told).toHaveBeenLastCalledWith(['c'], true);
    fireEvent.click(box('shared', 1));
    expect(box('shared', 0).checked).toBe(true);
    expect(box('Lab').indeterminate).toBe(true);
    expect(box('Pay').indeterminate).toBe(true);
  });

  it('tells a row once that stands twice below it, at any level', () => {
    render(
      <List
        rows={[
          {
            id: 'All',
            folder: true,
            kids: [
              { id: 'Sub', folder: true, kids: [SHARED] },
              SHARED,
              { id: 'z', kids: 'loading' },
            ],
          },
        ]}
      />,
    );
    fireEvent.click(box('All'));
    expect(told).toHaveBeenLastCalledWith(['shared', 'z'], true);
  });

  it('is not there where nothing below it can be ticked, nor is the box of such a row', () => {
    render(<List rows={[{ id: 'Kept', folder: true, kids: [{ id: 'locked', fixed: true }] }]} />);
    expect(screen.queryAllByRole('checkbox')).toEqual([]);
    expect(line('locked').getAttribute('aria-selected')).toBe('false');
    expect(line('locked').querySelectorAll('td')).toHaveLength(3);
  });

  it('does nothing while the selection is unavailable', () => {
    render(<List start={['a']} select={{ disabledReason: 'Out of date', keys: 'space' }} />);
    fireEvent.click(box('Lab'));
    expect(told).not.toHaveBeenCalled();
    expect(box('Lab').indeterminate).toBe(true);
    focusOn(line('b'));
    expect(press(' ')).toBe(false);
    expect(told).not.toHaveBeenCalled();
  });
});

describe('boxes and menus when they are needed', () => {
  it('keeps every box and button for the keyboard and assistive technology', async () => {
    const user = userEvent.setup();
    const { container } = render(
      <MenuHost>
        <List
          select={{ boxes: 'near' }}
          rowMenu="menu"
          rowMenuLabel={(row) => `Actions for ${row.id}`}
        />
      </MenuHost>,
    );
    const region = container.querySelector('[data-ov-scroll-region]')!;
    expect(region.getAttribute('data-ov-boxes')).toBe('near');
    expect(region.getAttribute('data-ov-menus')).toBe('near');
    expect(screen.getByRole('button', { name: 'Actions for a' })).toBeDefined();
    focusOn(line('a'));
    await user.tab();
    expect(document.activeElement).toBe(box('a'));
    await user.keyboard(' ');
    expect(ticked()).toEqual(['a']);
    expect(region.getAttribute('data-ov-boxes')).toBe('all');
  });

  it('ticks by a press beside the box', () => {
    render(<List select={{ boxes: 'near' }} />);
    fireEvent.click(box('a').closest('td')!);
    expect(ticked()).toEqual(['a']);
    expect(activated).not.toHaveBeenCalled();
  });
});

describe('the keys and the press that tick', () => {
  it('Space ticks and Enter opens, and the focus stays', () => {
    render(<List select={{ keys: 'space', press: 'row' }} />);
    focusOn(line('a'));
    expect(press(' ')).toBe(false);
    expect(ticked()).toEqual(['a']);
    expect(document.activeElement).toBe(line('a'));
    press(' ', { repeat: true });
    expect(ticked()).toEqual(['a']);
    press('Enter');
    expect(activated).toHaveBeenCalledWith('a');
    expect(ticked()).toEqual(['a']);
    focusOn(head('Pay'));
    press(' ');
    expect(told).toHaveBeenLastCalledWith(['b', 'shared'], true);
    expect(head('Pay').getAttribute('aria-expanded')).toBe('true');
  });

  it('Space opens without the choice', () => {
    render(<List />);
    focusOn(line('a'));
    press(' ');
    expect(activated).toHaveBeenCalledWith('a');
    expect(told).not.toHaveBeenCalled();
  });

  it('a press on a row ticks once something is selected, and not on a control in it', () => {
    render(<List select={{ press: 'row' }} />);
    fireEvent.doubleClick(screen.getByText('b'));
    expect(activated).toHaveBeenCalledWith('b');
    fireEvent.click(box('a'));
    fireEvent.click(screen.getByText('b'));
    expect(ticked()).toContain('b');
    fireEvent.click(screen.getByRole('button', { name: 'Open b' }));
    expect(opened).toHaveBeenCalledOnce();
    expect(ticked()).toContain('b');
    expect(activated).toHaveBeenCalledOnce();
    fireEvent.click(screen.getByText('Pay'));
    expect(head('Pay').getAttribute('aria-expanded')).toBe('false');
  });

  it('Shift with an arrow goes over a heading and leaves it out', () => {
    render(<List select={{ keys: 'space' }} />);
    focusOn(line('a'));
    press('ArrowDown', { shiftKey: true });
    expect(told).toHaveBeenLastCalledWith(['a', 'shared'], true);
    // A row that cannot be ticked and the heading are between.
    press('ArrowDown', { shiftKey: true });
    expect(document.activeElement).toBe(line('b'));
    expect(told).toHaveBeenLastCalledWith(['shared', 'b'], true);
    press('ArrowUp', { shiftKey: true });
    expect(document.activeElement).toBe(line('shared'));
    expect(told).toHaveBeenLastCalledWith(['b'], false);
    focusOn(head('Pay'));
    press('ArrowDown', { shiftKey: true });
    expect(document.activeElement).toBe(line('b'));
    expect(told).toHaveBeenLastCalledWith(['b'], true);
  });

  it('Shift with Space, and with a box, takes a range over a heading', () => {
    render(<List select={{ keys: 'space' }} />);
    focusOn(line('a'));
    press(' ');
    focusOn(line('b'));
    press(' ', { shiftKey: true });
    expect(told).toHaveBeenLastCalledWith(['a', 'shared', 'b'], true);
  });

  it('a range that holds both places of a row tells it once', () => {
    render(<List select={{ keys: 'space' }} />);
    focusOn(line('a'));
    press(' ');
    focusOn(line('shared', 1));
    press(' ', { shiftKey: true });
    expect(told).toHaveBeenLastCalledWith(['a', 'shared', 'b'], true);
  });

  it("a Shift press in a text field of a row stays the text's, and one on the row takes rows", () => {
    const typed: ReadonlyArray<DataTableColumn<Row>> = [
      { id: 'name', header: 'Name', fit: 'id', cell: (row) => <input aria-label={row.id} /> },
      { id: 'size', header: 'Size', fit: 'fixed', width: 80, cell: (row) => `size ${row.id}` },
    ];
    render(<List columns={typed} start={['a']} select={{ press: 'row' }} />);
    expect(
      fireEvent.mouseDown(screen.getByRole('textbox', { name: 'b' }), { shiftKey: true }),
    ).toBe(true);
    expect(fireEvent.mouseDown(screen.getByText('size b'), { shiftKey: true })).toBe(false);
  });

  it('a range that shrinks past the second place of a row keeps the first', () => {
    render(<List />);
    focusOn(line('shared'));
    press('ArrowDown', { shiftKey: true });
    press('ArrowDown', { shiftKey: true });
    expect(document.activeElement).toBe(line('shared', 1));
    press('ArrowUp', { shiftKey: true });
    expect(ticked()).toEqual(expect.arrayContaining(['shared', 'b']));
  });
});

describe('the name field of a heading', () => {
  const onConfirm = vi.fn();
  const onCancel = vi.fn();
  function Renamed({ error }: { readonly error?: string }) {
    const [value, onChange] = useState('Lab');
    const [on, setOn] = useState(true);
    return (
      <List
        heading={(row) =>
          row.folder
            ? {
                name: row.id,
                field:
                  on && row.id === 'Lab'
                    ? {
                        label: 'Folder name',
                        value,
                        onChange,
                        error,
                        onConfirm: () => {
                          onConfirm(value);
                          setOn(error !== undefined);
                        },
                        onCancel: () => {
                          onCancel();
                          setOn(false);
                        },
                      }
                    : undefined,
              }
            : undefined
        }
      />
    );
  }

  const field = () => screen.getByRole<HTMLInputElement>('textbox', { name: 'Folder name' });

  it('has the focus and its text selected, and Enter confirms and gives the focus to the heading', () => {
    const outside = vi.fn();
    render(
      // eslint-disable-next-line jsx-a11y/no-static-element-interactions -- it stands for the page around the table
      <div onKeyDown={outside}>
        <Renamed />
      </div>,
    );
    expect(document.activeElement).toBe(field());
    expect([field().selectionStart, field().selectionEnd]).toEqual([0, 3]);
    fireEvent.change(field(), { target: { value: 'Labs' } });
    press('ArrowDown');
    press(' ');
    expect(document.activeElement).toBe(field());
    press('Enter', { keyCode: 229 });
    expect(onConfirm).not.toHaveBeenCalled();
    press('Enter');
    expect(onConfirm).toHaveBeenCalledExactlyOnceWith('Labs');
    expect(outside.mock.calls.map(([event]) => event.key)).toEqual(['ArrowDown', ' ']);
    expect(document.activeElement).toBe(head('Lab'));
    expect(head('Lab').getAttribute('aria-expanded')).toBe('true');
  });

  it('Escape cancels', () => {
    render(<Renamed />);
    press('Escape');
    expect(onCancel).toHaveBeenCalledOnce();
    expect(onConfirm).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(head('Lab'));
  });

  /** What a pointer does to an element, as a browser tells it. */
  const pressOn = (element: Element) => {
    fireEvent.pointerDown(element);
    const kept = fireEvent.mouseDown(element);
    fireEvent.pointerUp(element);
    fireEvent.mouseUp(element);
    fireEvent.click(element, { detail: 1 });
    return kept;
  };

  it("a press elsewhere in the table confirms and does nothing else, and the next one is the row's", () => {
    render(<Renamed />);
    pressOn(field());
    expect(onConfirm).not.toHaveBeenCalled();
    expect(pressOn(screen.getByText('b'))).toBe(false);
    expect(onConfirm).toHaveBeenCalledOnce();
    expect(screen.queryByRole('textbox')).toBeNull();
    expect(activated).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(head('Lab'));
    fireEvent.doubleClick(screen.getByText('b'));
    expect(activated).toHaveBeenCalledExactlyOnceWith('b');
  });

  it('a press on a row leaves a refused name where it is, with the focus', () => {
    render(<Renamed error="Taken." />);
    for (const target of [screen.getByText('b'), box('a'), screen.getByText('Pay')]) {
      pressOn(target);
    }

    expect(onConfirm).toHaveBeenCalledOnce();
    expect(activated).not.toHaveBeenCalled();
    expect(ticked()).toEqual([]);
    expect(head('Pay').getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement).toBe(field());
  });

  it('a press on a row shows a refused name each time, also where the words stay the same', async () => {
    const shown: string[] = [];
    HTMLElement.prototype.scrollIntoView = function scrollIntoView(this: HTMLElement) {
      shown.push(this.tagName);
    };

    render(<Renamed error="Taken." />);
    pressOn(screen.getByText('b'));
    for (let time = 0; time < 2; time++) {
      await act(async () => Promise.resolve());
      shown.length = 0;
      act(() => {
        field().blur();
      });
      pressOn(screen.getByText('b'));
      await act(async () => Promise.resolve());
      expect(shown).toContain('INPUT');
      expect(document.activeElement).toBe(field());
    }

    Reflect.deleteProperty(HTMLElement.prototype, 'scrollIntoView');
  });

  it('text that is selected by a drag out of the field confirms nothing and folds nothing', () => {
    render(<Renamed />);
    const row = field().closest('tr')!;
    fireEvent.pointerDown(field());
    fireEvent.mouseDown(field());
    fireEvent.pointerUp(row);
    // The browser tells the click to what holds both ends of the drag.
    fireEvent.click(row, { detail: 1 });
    expect(onConfirm).not.toHaveBeenCalled();
    expect(row.getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement).toBe(field());
    pressOn(screen.getByText('b'));
    expect(onConfirm).toHaveBeenCalledOnce();
  });

  it('a click that no pointer made confirms too, and does nothing else', () => {
    render(<Renamed />);
    fireEvent.click(screen.getByText('b'));
    expect(onConfirm).toHaveBeenCalledOnce();
    expect(activated).not.toHaveBeenCalled();
    fireEvent.doubleClick(screen.getByText('b'));
    expect(activated).toHaveBeenCalledExactlyOnceWith('b');
  });

  it('a press outside of the table confirms and does what it does there', () => {
    const outside = vi.fn();
    render(
      <>
        <button type="button" onClick={outside}>
          Page
        </button>
        <Renamed />
      </>,
    );
    pressOn(screen.getByRole('button', { name: 'Page' }));
    expect(onConfirm).toHaveBeenCalledOnce();
    expect(outside).toHaveBeenCalledOnce();
  });

  it('a press on the words of the refusal is no press on the heading', () => {
    render(<Renamed error="Taken." />);
    expect(pressOn(screen.getByRole('alert'))).toBe(false);
    expect(field().closest('tr')!.getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement).toBe(field());
    expect(onConfirm).not.toHaveBeenCalled();
  });

  type Draft = Row & { readonly draft?: string };
  // One function for every state, which reads the row.
  const drafted = (row: Draft): DataTableHeading | undefined =>
    row.folder
      ? {
          name: row.id,
          field:
            row.draft === undefined
              ? undefined
              : {
                  label: 'Folder name',
                  value: row.draft,
                  onChange: () => undefined,
                  onConfirm,
                  onCancel,
                },
        }
      : undefined;
  const editing = (id: string | undefined, rows: readonly Row[] = ROWS): readonly Draft[] =>
    rows.map((row) => (row.id === id ? { ...row, draft: row.id } : row));

  it('has the focus each time a name is edited, where one function reads the row', () => {
    const { rerender } = render(<List rows={editing('Lab')} heading={drafted} />);
    expect(document.activeElement).toBe(field());
    rerender(<List rows={editing(undefined)} heading={drafted} />);
    expect(document.activeElement).toBe(head('Lab'));
    rerender(<List rows={editing('Lab')} heading={drafted} />);
    expect(document.activeElement).toBe(field());
    rerender(<List rows={editing('Pay')} heading={drafted} />);
    expect(document.activeElement).toBe(field());
    expect(field().value).toBe('Pay');
  });

  it('keeps the focus while its heading moves among the others', () => {
    const { rerender } = render(<List rows={editing('Lab')} heading={drafted} />);
    const input = field();
    rerender(<List rows={[...editing('Lab')].reverse()} heading={drafted} />);
    expect(field()).toBe(input);
    expect(document.activeElement).toBe(input);
  });

  it('gives the focus to no other row when its heading goes', () => {
    const { rerender } = render(<List rows={editing('Lab')} heading={drafted} />);
    rerender(<List rows={ROWS.slice(1)} heading={drafted} />);
    expect(document.activeElement).toBe(screen.getByRole('region'));
    press('Enter');
    expect(head('Pay').getAttribute('aria-expanded')).toBe('true');
    press('ArrowDown');
    expect(document.activeElement).toBe(line('b'));
  });

  it('gives the focus to no other row when its heading moved before it went', () => {
    const { rerender } = render(<List rows={editing('Lab')} heading={drafted} />);
    rerender(<List rows={[...editing('Lab')].reverse()} heading={drafted} />);
    expect(document.activeElement).toBe(field());
    rerender(<List rows={[...ROWS.slice(1)].reverse()} heading={drafted} />);
    expect(document.activeElement).toBe(screen.getByRole('region'));
  });

  it('stays while its heading is scrolled out of the window, on either side', () => {
    const kids = Array.from({ length: 2000 }, (_, at) => ({ id: `r${at}` }));
    const rows: readonly Row[] = [
      { id: 'Top', folder: true, kids },
      { id: 'End', folder: true, kids: [{ id: 'last' }] },
    ];
    const { rerender } = render(<List rows={editing('Top', rows)} heading={drafted} />);
    const region = screen.getByRole('region');
    const input = field();
    const scrollTo = (top: number) => {
      region.scrollTop = top;
      fireEvent.scroll(region);
    };

    const heights = () =>
      [...region.querySelectorAll('tbody > tr')].reduce(
        (sum, row) =>
          sum +
          (row.hasAttribute('data-ov-index')
            ? 24
            : Number.parseFloat(row.querySelector('td')!.style.getPropertyValue('--_height'))),
        0,
      );
    scrollTo(24_000);
    expect(line('r1000')).toBeDefined();
    expect(line('r500')).toBeUndefined();
    expect(field()).toBe(input);
    expect(document.activeElement).toBe(input);
    expect(heights()).toBe(2003 * 24);
    press('Escape');
    expect(onCancel).toHaveBeenCalledOnce();
    rerender(<List rows={rows} heading={drafted} />);
    expect(head('Top')).toBeUndefined();
    expect(heights()).toBe(2003 * 24);

    scrollTo(48_000);
    rerender(<List rows={editing('End', rows)} heading={drafted} />);
    expect(document.activeElement).toBe(field());
    scrollTo(0);
    expect(document.activeElement).toBe(field());
    expect(heights()).toBe(2003 * 24);
    pressOn(line('r2'));
    expect(onConfirm).toHaveBeenCalledOnce();
    expect(activated).not.toHaveBeenCalled();
  });

  it('says what is wrong with the name, and does not confirm the same name again by a press elsewhere', () => {
    render(<Renamed error="There is already a folder “Lab”." />);
    expect(screen.getByRole('alert').textContent).toBe('There is already a folder “Lab”.');
    expect(field().getAttribute('aria-invalid')).toBe('true');
    expect(field().getAttribute('aria-describedby')).toBe(screen.getByRole('alert').id);
    press('Enter');
    fireEvent.pointerDown(document.body);
    expect(onConfirm).toHaveBeenCalledOnce();
  });
});

describe('a row that is brought into view', () => {
  const many: readonly Row[] = [
    { id: 'All', folder: true, kids: Array.from({ length: 5000 }, (_, at) => ({ id: `r${at}` })) },
    { id: 'Shut', folder: true, kids: [{ id: 'hidden' }] },
  ];

  it('is found among 5,000 and takes the focus; one that is not shown answers false', () => {
    const handle = createRef<DataTableHandle>();
    render(<List rows={many} shut={['Shut']} handle={handle} />);
    const region = screen.getByRole('region');
    let answer: boolean | undefined;
    act(() => {
      answer = handle.current!.reveal('r4000');
    });
    expect(answer).toBe(true);
    expect(region.scrollTop).toBeGreaterThan(4000 * 24 - 600);
    expect(region.scrollTop).toBeLessThanOrEqual(4001 * 24);
    fireEvent.scroll(region);
    expect(line('r4000')).toBeDefined();
    expect(document.activeElement).toBe(document.body);
    act(() => {
      handle.current!.reveal('r10', { focus: true });
    });
    fireEvent.scroll(region);
    expect(document.activeElement).toBe(line('r10'));
    const { scrollTop } = region;
    expect(handle.current!.reveal('hidden')).toBe(false);
    expect(handle.current!.reveal('nowhere', { focus: true })).toBe(false);
    expect(region.scrollTop).toBe(scrollTop);
  });

  it('moves what holds the table too, and answers whether the row is in view', () => {
    const handle = createRef<DataTableHandle>();
    // A browser keeps the start clear of the pinned columns, and moves the table sideways for it.
    const into = vi.fn(() => {
      region.scrollLeft = 222;
    });
    HTMLElement.prototype.scrollIntoView = into;
    render(<List handle={handle} />);
    const region = screen.getByRole('region');
    region.scrollLeft = 500;
    expect(handle.current!.reveal('b')).toBe(true);
    expect(into).toHaveBeenCalledOnce();
    expect(region.scrollLeft).toBe(500);
    // The page could not be moved: the row stands under its end.
    const rect = vi
      .spyOn(HTMLElement.prototype, 'getBoundingClientRect')
      .mockImplementation(() => new DOMRect(0, window.innerHeight + 40, 100, 24));
    expect(handle.current!.reveal('b', { focus: true })).toBe(false);
    expect(region.contains(document.activeElement)).toBe(false);
    rect.mockRestore();
    Reflect.deleteProperty(HTMLElement.prototype, 'scrollIntoView');
  });

  it('works in a flat table, where the row takes the focus, and not a control in it', () => {
    const handle = createRef<DataTableHandle>();
    render(
      <DataTable
        label="Flat"
        rows={many[0]!.kids as readonly Row[]}
        getRowKey={getRowKey}
        columns={columns}
        handle={handle}
      />,
    );
    act(() => {
      expect(handle.current!.reveal('r3000', { focus: true })).toBe(true);
    });
    fireEvent.scroll(screen.getByRole('region'));
    expect(document.activeElement).toBe(
      screen.getByRole('button', { name: 'Open r3000' }).closest('tr'),
    );
  });
});

describe('which place of a row is meant', () => {
  it('its menu and the row that has the focus say the row that holds it', () => {
    const resolve = vi.fn((_key: string | undefined) => [
      { kind: 'action' as const, id: 'open', label: 'Open', onSelect: () => undefined },
    ]);
    const onRowFocus = vi.fn();
    function Page() {
      const menu = useMenu(resolve);
      return (
        <List
          rowMenu={menu}
          rowMenuKey={(row, parent) => `${parent?.id ?? ''}/${row.id}`}
          rowMenuLabel={(row, parent) => `Actions for ${row.id} in ${parent?.id ?? 'the list'}`}
          onRowFocus={(row, _key, parent) => {
            onRowFocus(row?.id, parent?.id);
          }}
        />
      );
    }

    render(
      <MenuHost>
        <Page />
      </MenuHost>,
    );
    const button = screen.getByRole('button', { name: 'Actions for shared in Pay' });
    fireEvent.click(button);
    expect(resolve.mock.lastCall![0]).toBe('Pay/shared');
    fireEvent.contextMenu(line('shared'));
    expect(resolve.mock.lastCall![0]).toBe('Lab/shared');
    expect(screen.getByRole('menu', { hidden: true }).getAttribute('aria-label')).toBe(
      'Actions for shared in Lab',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Actions for Pay in the list' }));
    expect(resolve.mock.lastCall![0]).toBe('/Pay');
    focusOn(line('shared', 1));
    expect(onRowFocus).toHaveBeenLastCalledWith('shared', 'Pay');
    focusOn(line('shared'));
    expect(onRowFocus).toHaveBeenLastCalledWith('shared', 'Lab');
    focusOn(head('Pay'));
    expect(onRowFocus).toHaveBeenLastCalledWith('Pay', undefined);
  });

  it('its focus stays where it was: one that leaves its heading leaves the focus there, though it stands under another', () => {
    const tree = (kids: readonly Row[]) => (
      <List
        rows={[
          { id: 'Lab', folder: true, kids },
          { id: 'Pay', folder: true, kids: [SHARED] },
        ]}
      />
    );
    const view = render(tree([SHARED, { id: 'a' }]));
    focusOn(line('shared'));
    view.rerender(tree([{ id: 'a' }]));
    expect(document.activeElement).toBe(head('Lab'));
  });
});
