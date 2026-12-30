import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import { Profiler, useState, type ComponentType } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { DataTable } from '../DataTable';
import type { DataTableColumn, DataTableLayout } from '../DataTable';
import { ColumnChooser, type ColumnChooserProps } from './ColumnChooser';
import type { ColumnChooserColumn } from './columnChoices';
import * as examples from './ColumnChooser.examples';

// The panel is DOM, a roving group and a sortable list: jsdom lays nothing out, so each row is given the box a browser would give it, and the frames and the pointer are the test's.
const ROW = 24;

let frames = new Map<number, FrameRequestCallback>();
let next = 0;
const flush = () => {
  const due = [...frames.values()];
  frames = new Map();
  for (const callback of due) {
    callback(0);
  }
};

beforeEach(() => {
  frames = new Map();
  next = 0;
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    next += 1;
    frames.set(next, callback);
    return next;
  });
  vi.stubGlobal('cancelAnimationFrame', (id: number) => {
    frames.delete(id);
  });
  if (typeof window.PointerEvent === 'undefined') {
    vi.stubGlobal(
      'PointerEvent',
      class extends MouseEvent {
        readonly pointerId: number;
        readonly pointerType: string;
        readonly isPrimary: boolean;
        constructor(type: string, init: PointerEventInit = {}) {
          super(type, init);
          this.pointerId = init.pointerId ?? 1;
          this.pointerType = init.pointerType ?? 'mouse';
          this.isPrimary = init.isPrimary ?? true;
        }
      },
    );
  }

  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function boxOf(
    this: HTMLElement,
  ) {
    if (this.tagName === 'LI') {
      return new DOMRect(
        0,
        [...(this.parentElement?.children ?? [])].indexOf(this) * ROW,
        300,
        ROW,
      );
    }

    return this.tagName === 'UL'
      ? new DOMRect(0, 0, 300, this.children.length * ROW)
      : new DOMRect();
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const columns: readonly ColumnChooserColumn[] = [
  { id: 'kind', header: 'Kind', fit: 'fixed' },
  { id: 'name', header: 'Name', fit: 'id' },
  { id: 'ready', header: 'Ready', fit: 'fixed' },
  { id: 'status', header: 'Status', fit: 'flex' },
  { id: 'node', header: 'Node', fit: 'flex', defaultHidden: true },
  { id: 'age', header: 'Age', fit: 'fixed' },
  { id: 'actions', header: 'Actions', fit: 'fixed', hideHeader: true },
];

type ChooserProps = {
  readonly list?: readonly ColumnChooserColumn[];
  readonly start?: DataTableLayout | undefined;
  readonly onChange?: (next: DataTableLayout) => void;
  readonly available?: ColumnChooserProps['available'];
  readonly disabledReason?: string;
};

/** What a page writes: it keeps the layout the chooser says and gives it back. */
function Chooser({ list = columns, start, onChange, available, disabledReason }: ChooserProps) {
  const [layout, setLayout] = useState<DataTableLayout | undefined>(start);
  return (
    <ColumnChooser
      label="Columns"
      columns={list}
      available={available}
      disabledReason={disabledReason}
      layout={layout}
      onLayoutChange={(change) => {
        onChange?.(change);
        setLayout(change);
      }}
    />
  );
}

const trigger = () => screen.getByRole('button', { name: 'Columns' });
const open = () => {
  fireEvent.click(trigger());
};

const dialog = () => screen.getByRole('dialog', { name: 'Columns' });
const box = (name: string) => within(dialog()).getByRole<HTMLInputElement>('checkbox', { name });
const row = (id: string) => dialog().querySelector<HTMLElement>(`li[data-ov-column="${id}"]`);
const rowIds = () =>
  [...dialog().querySelectorAll('li[data-ov-column]')].map((one) =>
    one.getAttribute('data-ov-column'),
  );
const reset = () => within(dialog()).getByRole('button', { name: 'Reset columns' });
const resetWidths = () => within(dialog()).getByRole('button', { name: 'Reset column widths' });

const key = (target: Element, init: KeyboardEventInit) => {
  const event = new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init });
  act(() => {
    target.dispatchEvent(event);
    flush();
  });
  return event;
};

/** One event of the pointer, and the frames it asked for run after it. */
const pointer = (type: string, target: Element | Window, init: PointerEventInit = {}) => {
  act(() => {
    target.dispatchEvent(
      new PointerEvent(type, {
        bubbles: true,
        cancelable: true,
        pointerId: 1,
        pointerType: 'mouse',
        isPrimary: true,
        button: 0,
        ...init,
      }),
    );
    flush();
  });
};

describe('ColumnChooser: closed', () => {
  it('is one button named by its label, with the columns glyph before the word, and holds no list', () => {
    render(<Chooser />);

    const button = trigger();
    expect(button.tagName).toBe('BUTTON');
    expect(button.getAttribute('type')).toBe('button');
    expect(button.tabIndex).toBe(0);
    expect(button.getAttribute('aria-haspopup')).toBe('dialog');
    expect(button.getAttribute('aria-expanded')).toBe('false');
    expect(button.textContent).toBe('Columns');
    expect(button.querySelector('svg[data-ov-glyph="columns"]')).not.toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
  });

  it('reads no column while it is closed, and reads them when it opens: the list is made only for an open panel', () => {
    let reads = 0;
    const watched = new Proxy([...columns], {
      get(target, property, receiver) {
        reads += 1;
        return Reflect.get(target, property, receiver) as unknown;
      },
    });
    render(<Chooser list={watched} />);
    expect(reads).toBe(0);

    open();
    expect(reads).toBeGreaterThan(0);
  });

  it('keeps its props closed: data attributes reach the trigger and nothing else does', () => {
    const loose: Record<string, unknown> = {
      label: 'Columns',
      columns,
      onLayoutChange: () => undefined,
      className: 'restyled',
      style: { color: 'red' },
      id: 'x',
      title: 'hint',
      'data-testid': 'probe',
    };
    render(<ColumnChooser {...(loose as ColumnChooserProps)} />);

    const button = screen.getByTestId('probe');
    expect(button).toBe(trigger());
    expect(button.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'title']) {
      expect(button.hasAttribute(attribute), attribute).toBe(false);
    }

    const withClass: ColumnChooserProps = {
      label: 'Columns',
      columns,
      onLayoutChange: () => undefined,
      // @ts-expect-error className is not a prop of a kit part
      className: 'x',
    };
    const withStyle: ColumnChooserProps = {
      label: 'Columns',
      columns,
      onLayoutChange: () => undefined,
      // @ts-expect-error style is not a prop of a kit part
      style: { color: 'red' },
    };
    expect([withClass, withStyle]).toHaveLength(2);
  });
});

describe('ColumnChooser: as a command of a column of tools', () => {
  it('is one square icon command named by its label, with no word drawn, and the labelled one stays the quiet row command', () => {
    const { unmount } = render(<Chooser />);
    expect(trigger()).toHaveProperty('dataset.ovSize', 'row');
    expect(trigger().hasAttribute('data-ov-shape')).toBe(false);
    unmount();

    render(
      <ColumnChooser label="Columns" iconOnly columns={columns} onLayoutChange={() => undefined} />,
    );
    const button = trigger();
    expect(button.tagName).toBe('BUTTON');
    expect(button.textContent).toBe('');
    expect(button.querySelector('svg[data-ov-glyph="columns"]')).not.toBeNull();
    expect(button).toHaveProperty('dataset.ovShape', 'icon');
    expect(button).toHaveProperty('dataset.ovSize', 'standard');
    expect(button.getAttribute('aria-haspopup')).toBe('dialog');
    expect(button.tabIndex).toBe(0);
  });

  it('opens the same panel, and gives the tooltip its caller wrote with the other data attributes', () => {
    render(
      <ColumnChooser
        label="Columns"
        iconOnly
        columns={columns}
        onLayoutChange={() => undefined}
        data-ov-tip="Columns"
      />,
    );
    expect(trigger().getAttribute('data-ov-tip')).toBe('Columns');

    open();
    expect(rowIds()).toEqual(['kind', 'name', 'ready', 'status', 'node', 'age']);
    expect(box('Node').checked).toBe(false);
  });
});

describe('ColumnChooser: the list', () => {
  it('lists every column, in the order the table keeps them, each a native checkbox named by its header and checked when the table draws it', () => {
    render(<Chooser />);
    open();

    expect(rowIds()).toEqual(['kind', 'name', 'ready', 'status', 'node', 'age']);
    expect(['Kind', 'Ready', 'Status', 'Node', 'Age'].map((name) => box(name).checked)).toEqual([
      true,
      true,
      true,
      false,
      true,
    ]);
    for (const one of within(dialog()).getAllByRole('checkbox')) {
      expect(one.tagName).toBe('INPUT');
    }

    // The list is a group named by the label; the row's commands are not a column anyone can choose.
    expect(within(dialog()).getByRole('group', { name: 'Columns' })).toBeTruthy();
    expect(within(dialog()).queryByText('Actions')).toBeNull();
  });

  it('draws the layout it is given: a column the person hid is unchecked, one they moved is where they put it', () => {
    render(
      <Chooser start={{ order: ['name', 'age', 'ready', 'status', 'node'], hidden: ['ready'] }} />,
    );
    open();

    expect(rowIds()).toEqual(['kind', 'name', 'age', 'ready', 'status', 'node']);
    expect(box('Ready').checked).toBe(false);
    expect(box('Node').checked).toBe(true);
  });

  it('gives the identity column no box and says it is required: nobody can hide the column that names the row', () => {
    render(<Chooser />);
    open();

    const identity = row('name');
    expect(identity).not.toBeNull();
    expect(within(identity!).queryByRole('checkbox')).toBeNull();
    expect(identity?.textContent).toBe('NameRequired');
    expect(identity?.hasAttribute('data-ov-sortable-item')).toBe(false);
  });

  it('is three Tab stops: the list, which is one, and the two resets; the arrows, Home and End move between the boxes, past a row that has none', () => {
    render(<Chooser />);
    open();

    const stops = [...dialog().querySelectorAll<HTMLElement>('input, button, [tabindex]')].filter(
      (one) => one.tabIndex === 0,
    );
    expect(stops).toEqual([box('Kind'), reset(), resetWidths()]);

    box('Kind').focus();
    fireEvent.keyDown(box('Kind'), { key: 'ArrowDown' });
    // The identity has no box: the next stop is Ready.
    expect(document.activeElement).toBe(box('Ready'));
    fireEvent.keyDown(box('Ready'), { key: 'End' });
    expect(document.activeElement).toBe(box('Age'));
    expect(box('Age').tabIndex).toBe(0);
    expect(box('Kind').tabIndex).toBe(-1);
    fireEvent.keyDown(box('Age'), { key: 'Home' });
    expect(document.activeElement).toBe(box('Kind'));
    fireEvent.keyDown(box('Kind'), { key: 'ArrowUp' });
    expect(document.activeElement).toBe(box('Kind'));
  });

  it('closes on Escape and gives the focus back to the button', () => {
    render(<Chooser />);
    open();

    fireEvent.keyDown(dialog(), { key: 'Escape' });

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(trigger());
  });
});

describe('ColumnChooser: show and hide', () => {
  it('says the whole next layout once for each press, and the box follows what the page keeps', () => {
    const onChange = vi.fn();
    render(<Chooser onChange={onChange} />);
    open();

    fireEvent.click(box('Status'));
    // The first change writes every id the table drew or held back, so that Node, hidden by default, stays hidden.
    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: ['kind', 'name', 'ready', 'status', 'node', 'age'],
      hidden: ['status', 'node'],
    });
    expect(box('Status').checked).toBe(false);

    fireEvent.click(box('Node'));
    expect(onChange).toHaveBeenCalledTimes(2);
    expect(onChange).toHaveBeenLastCalledWith({
      order: ['kind', 'name', 'ready', 'status', 'node', 'age'],
      hidden: ['status'],
    });
    expect(box('Node').checked).toBe(true);
  });

  it('keeps the widths and says nothing for a press that changes nothing', () => {
    const onChange = vi.fn();
    render(<Chooser onChange={onChange} start={{ widths: { status: 200 } }} />);
    open();

    fireEvent.click(box('Age'));

    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: ['kind', 'name', 'ready', 'status', 'node', 'age'],
      hidden: ['node', 'age'],
      widths: { status: 200 },
    });
  });

  it('leaves a column the page requires without a box, wherever it is, and its row says so', () => {
    render(
      <Chooser
        list={columns.map((one) => (one.id === 'status' ? { ...one, required: true } : one))}
      />,
    );
    open();

    expect(within(dialog()).queryByRole('checkbox', { name: 'Status' })).toBeNull();
    expect(row('status')?.textContent).toBe('StatusRequired');
  });
});

describe('ColumnChooser: reorder', () => {
  it('moves a column one place with Alt and an arrow, says it once, and the focus stays on the row that moved', () => {
    const onChange = vi.fn();
    render(<Chooser onChange={onChange} />);
    open();
    box('Ready').focus();

    const event = key(box('Ready'), { key: 'ArrowDown', altKey: true });

    expect(event.defaultPrevented).toBe(true);
    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: ['kind', 'name', 'status', 'ready', 'node', 'age'],
      hidden: ['node'],
    });
    expect(rowIds()).toEqual(['kind', 'name', 'status', 'ready', 'node', 'age']);
    // The row moved in the DOM and the person who pressed the key is still on it, and the list's one Tab stop with them: Shift+Tab leaves the list, and does not go to the row that took its place.
    expect(document.activeElement).toBe(box('Ready'));
    expect(
      ['Kind', 'Ready', 'Status', 'Node', 'Age'].filter((name) => box(name).tabIndex === 0),
    ).toEqual(['Ready']);
    // The next arrow goes from there.
    fireEvent.keyDown(box('Ready'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(box('Node'));
  });

  it('moves the same row again with the same key, and the other way', () => {
    const onChange = vi.fn();
    render(<Chooser onChange={onChange} />);
    open();
    box('Age').focus();

    key(box('Age'), { key: 'ArrowUp', altKey: true });
    key(box('Age'), { key: 'ArrowUp', altKey: true });
    expect(rowIds()).toEqual(['kind', 'name', 'ready', 'age', 'status', 'node']);
    key(box('Age'), { key: 'ArrowDown', altKey: true });

    expect(onChange).toHaveBeenCalledTimes(3);
    expect(rowIds()).toEqual(['kind', 'name', 'ready', 'status', 'age', 'node']);
    expect(document.activeElement).toBe(box('Age'));
  });

  it('takes the key at the first column that can move, where nothing moves, and tells nobody: nothing passes the identity', () => {
    const onChange = vi.fn();
    render(<Chooser onChange={onChange} />);
    open();
    box('Ready').focus();

    expect(key(box('Ready'), { key: 'ArrowUp', altKey: true }).defaultPrevented).toBe(true);
    expect(key(box('Age'), { key: 'ArrowDown', altKey: true }).defaultPrevented).toBe(true);

    expect(onChange).not.toHaveBeenCalled();
    expect(rowIds()).toEqual(['kind', 'name', 'ready', 'status', 'node', 'age']);
  });

  it('does not move what is declared before the identity: its row is not an item, so it cannot be dragged or dropped on', () => {
    render(<Chooser />);
    open();

    expect(row('kind')?.hasAttribute('data-ov-sortable-item')).toBe(false);
    expect(row('name')?.hasAttribute('data-ov-sortable-item')).toBe(false);
    expect(
      ['ready', 'status', 'node', 'age'].map((id) =>
        row(id)?.getAttribute('data-ov-sortable-item'),
      ),
    ).toEqual(['ready', 'status', 'node', 'age']);
    key(box('Kind'), { key: 'ArrowDown', altKey: true });
    expect(rowIds()).toEqual(['kind', 'name', 'ready', 'status', 'node', 'age']);
  });

  it('drops a column before the row whose middle the pointer has not passed, says it once, and the press that began on its box does not change it', () => {
    const onChange = vi.fn();
    render(<Chooser onChange={onChange} />);
    open();

    // Age is the sixth row (24 px each): its middle is at 132. The release is over Ready, which spans 48 to 72, before its middle.
    pointer('pointerdown', box('Age'), { clientX: 20, clientY: 132 });
    pointer('pointermove', window, { clientX: 20, clientY: 50 });
    expect(dialog().querySelector('ul')?.hasAttribute('data-ov-sorting')).toBe(true);
    pointer('pointerup', window, { clientX: 20, clientY: 50 });
    // The click that ends a drag is not a choice of the box it ends over.
    fireEvent.click(box('Age'));

    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: ['kind', 'name', 'age', 'ready', 'status', 'node'],
      hidden: ['node'],
    });
    expect(box('Age').checked).toBe(true);
    expect(rowIds()).toEqual(['kind', 'name', 'age', 'ready', 'status', 'node']);
  });

  it('drops a column past the last row after it, and a press that does not travel is a plain click on the box', () => {
    const onChange = vi.fn();
    render(<Chooser onChange={onChange} />);
    open();

    pointer('pointerdown', box('Ready'), { clientX: 20, clientY: 60 });
    pointer('pointermove', window, { clientX: 20, clientY: 400 });
    pointer('pointerup', window, { clientX: 20, clientY: 400 });
    fireEvent.click(box('Ready'));
    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: ['kind', 'name', 'status', 'node', 'age', 'ready'],
      hidden: ['node'],
    });

    onChange.mockClear();
    pointer('pointerdown', box('Status'), { clientX: 20, clientY: 60 });
    pointer('pointerup', window, { clientX: 20, clientY: 62 });
    fireEvent.click(box('Status'));
    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: ['kind', 'name', 'status', 'node', 'age', 'ready'],
      hidden: ['status', 'node'],
    });
  });

  it('moves a row that has no box by its own row, which is a stop of the list and keeps the focus: a column the page requires still moves', () => {
    const onChange = vi.fn();
    render(
      <Chooser
        onChange={onChange}
        list={columns.map((one) => (one.id === 'status' ? { ...one, required: true } : one))}
      />,
    );
    open();

    const required = row('status')!;
    expect(required.hasAttribute('data-roving-item')).toBe(true);
    expect(required.hasAttribute('data-ov-sortable-item')).toBe(true);
    // It is a stop of the list, reached by the arrows from the box before it.
    box('Ready').focus();
    fireEvent.keyDown(box('Ready'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(required);

    key(required, { key: 'ArrowUp', altKey: true });

    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: ['kind', 'name', 'status', 'ready', 'node', 'age'],
      hidden: ['node'],
    });
    expect(document.activeElement).toBe(row('status'));
  });
});

describe('ColumnChooser: reset', () => {
  it('forgets every stored width with its own command, and keeps what is drawn and in which order', () => {
    const onChange = vi.fn();
    render(
      <Chooser
        onChange={onChange}
        start={{
          order: ['kind', 'name', 'age', 'ready', 'status', 'node'],
          hidden: ['status'],
          widths: { status: 200, age: 70 },
        }}
      />,
    );
    open();
    fireEvent.click(resetWidths());
    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: ['kind', 'name', 'age', 'ready', 'status', 'node'],
      hidden: ['status'],
    });
    expect(resetWidths().getAttribute('aria-disabled')).toBe('true');
  });

  it('has no width to reset when none is stored', () => {
    const onChange = vi.fn();
    render(<Chooser onChange={onChange} start={{ widths: {} }} />);
    open();
    expect(resetWidths().getAttribute('aria-disabled')).toBe('true');
    fireEvent.click(resetWidths());
    expect(onChange).not.toHaveBeenCalled();
  });

  it('forgets what is drawn and in which order, keeps the widths, and says it once: the declared order is written with them, as a width is never a place', () => {
    const onChange = vi.fn();
    render(
      <Chooser
        onChange={onChange}
        start={{
          order: ['kind', 'name', 'age', 'ready', 'status', 'node'],
          hidden: ['status'],
          widths: { status: 200, age: 70 },
        }}
      />,
    );
    open();
    expect(reset().getAttribute('aria-disabled')).toBeNull();

    fireEvent.click(reset());

    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: ['kind', 'name', 'ready', 'status', 'node', 'age'],
      hidden: ['node'],
      widths: { status: 200, age: 70 },
    });
    expect(rowIds()).toEqual(['kind', 'name', 'ready', 'status', 'node', 'age']);
    expect(box('Status').checked).toBe(true);
    expect(box('Node').checked).toBe(false);
  });

  it('forgets the whole choice, and writes nothing else, when there is no width to keep', () => {
    const onChange = vi.fn();
    render(
      <Chooser
        onChange={onChange}
        start={{ order: ['kind', 'name', 'age', 'ready', 'status', 'node'], hidden: ['status'] }}
      />,
    );
    open();
    fireEvent.click(reset());
    expect(onChange).toHaveBeenCalledExactlyOnceWith({});
  });

  it('is unavailable while the layout says what the declarations say, though it names every column: that is what a width writes with it', () => {
    const onChange = vi.fn();
    render(
      <Chooser
        onChange={onChange}
        start={{
          order: ['kind', 'name', 'ready', 'status', 'node', 'age'],
          hidden: ['node'],
          widths: { status: 200 },
        }}
      />,
    );
    open();
    expect(reset().getAttribute('aria-disabled')).toBe('true');
    expect(
      document.getElementById(reset().getAttribute('aria-describedby') ?? '')?.textContent,
    ).toBe('The columns are as they are declared.');
    fireEvent.click(reset());
    expect(onChange).not.toHaveBeenCalled();
  });

  it('is unavailable, and says why, while there is nothing to reset: a width is not a choice of columns', () => {
    const onChange = vi.fn();
    render(<Chooser onChange={onChange} start={{ widths: { status: 200 } }} />);
    open();

    expect(reset().tabIndex).toBe(0);
    expect(reset().getAttribute('aria-disabled')).toBe('true');
    expect(
      document.getElementById(reset().getAttribute('aria-describedby') ?? '')?.textContent,
    ).toBe('The columns are as they are declared.');
    fireEvent.click(reset());
    expect(onChange).not.toHaveBeenCalled();
  });
});

describe('ColumnChooser: columns that are not offered', () => {
  const start: DataTableLayout = {
    order: ['kind', 'name', 'ready', 'status', 'node', 'age', 'gone', 'dropped'],
    hidden: ['node', 'dropped'],
  };

  it('lists an id the person chose that the table does not declare now under Unavailable, last, named by its id', () => {
    render(<Chooser start={start} />);
    open();

    const group = within(dialog()).getByRole('group', { name: 'Unavailable' });
    expect(group.tagName).toBe('FIELDSET');
    expect(within(group).getAllByRole('checkbox')).toEqual([box('gone'), box('dropped')]);
    expect(rowIds().slice(-2)).toEqual(['gone', 'dropped']);
  });

  it('can be hidden while it is drawn, and keeps its place in the order the layout holds', () => {
    const onChange = vi.fn();
    render(<Chooser start={start} onChange={onChange} />);
    open();

    expect(box('gone').checked).toBe(true);
    fireEvent.click(box('gone'));

    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: start.order,
      hidden: ['node', 'gone', 'dropped'],
    });
  });

  it('cannot be shown while it is not offered: its box is locked, says why, and a press changes nothing', () => {
    const onChange = vi.fn();
    render(<Chooser start={start} onChange={onChange} />);
    open();

    const locked = box('dropped');
    expect(locked.checked).toBe(false);
    expect(locked.getAttribute('aria-disabled')).toBe('true');
    expect(
      document.getElementById(locked.getAttribute('aria-describedby') ?? '')?.textContent,
    ).toBe('Not available now.');
    expect(locked.tabIndex === 0 || locked.tabIndex === -1).toBe(true);
    fireEvent.click(locked);
    expect(onChange).not.toHaveBeenCalled();
  });

  it('keeps such an id in the order it writes when the person changes something else', () => {
    const onChange = vi.fn();
    render(<Chooser start={start} onChange={onChange} />);
    open();

    key(box('Age'), { key: 'ArrowUp', altKey: true });

    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: ['kind', 'name', 'ready', 'status', 'age', 'node', 'gone', 'dropped'],
      hidden: start.hidden,
    });
  });
});

describe('ColumnChooser: columns offered when it opens', () => {
  const offered: readonly ColumnChooserColumn[] = [
    { id: 'tags:team', header: 'team', group: 'Tags' },
    { id: 'tags:env', header: 'env', group: 'Tags' },
    { id: 'status', header: 'Status again', group: 'Tags' },
  ];

  it('is not asked while the panel is closed, once each time it opens, and not again for a press, a search or a render', () => {
    const available = vi.fn(() => offered);
    const { rerender } = render(<Chooser available={available} />);
    expect(available).not.toHaveBeenCalled();

    open();
    expect(available).toHaveBeenCalledTimes(1);
    fireEvent.click(box('Node'));
    rerender(<Chooser available={available} />);
    expect(available).toHaveBeenCalledTimes(1);

    fireEvent.keyDown(dialog(), { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(available).toHaveBeenCalledTimes(1);
    open();
    expect(available).toHaveBeenCalledTimes(2);
  });

  it("lists them under their group, after the columns the table declares and before the row's commands, unchecked, and does not list a column the table declares twice", () => {
    render(<Chooser available={() => offered} />);
    open();

    expect(rowIds()).toEqual([
      'kind',
      'name',
      'ready',
      'status',
      'node',
      'age',
      'tags:team',
      'tags:env',
    ]);
    const group = within(dialog()).getByRole('group', { name: 'Tags' });
    expect(within(group).getAllByRole('checkbox')).toEqual([box('team'), box('env')]);
    expect(box('team').checked).toBe(false);
    expect(box('env').checked).toBe(false);
    expect(within(dialog()).getAllByRole('checkbox', { name: 'Status' })).toHaveLength(1);
  });

  it('says a layout that names the column and shows it, once, when one is chosen, and the box follows', () => {
    const onChange = vi.fn();
    render(<Chooser available={() => offered} onChange={onChange} />);
    open();

    fireEvent.click(box('team'));

    // The offered columns the person has not chosen are not written: a list that offers hundreds of keys would write every one as hidden.
    expect(onChange).toHaveBeenCalledExactlyOnceWith({
      order: ['kind', 'name', 'ready', 'status', 'node', 'age', 'tags:team'],
      hidden: ['node'],
    });
    expect(box('team').checked).toBe(true);
    expect(box('env').checked).toBe(false);
  });

  it('writes the ones the layout named already, hidden or not, and says nothing for a move among columns that are not drawn', () => {
    const onChange = vi.fn();
    const start: DataTableLayout = {
      order: ['kind', 'name', 'ready', 'status', 'node', 'age', 'tags:team', 'tags:env'],
      hidden: ['node', 'tags:env'],
    };
    render(<Chooser available={() => offered} onChange={onChange} start={start} />);
    open();

    fireEvent.click(box('Ready'));
    expect(onChange).toHaveBeenLastCalledWith({
      order: start.order,
      hidden: ['ready', 'node', 'tags:env'],
    });
    onChange.mockClear();
    cleanup();

    render(<Chooser available={() => offered} onChange={onChange} />);
    open();
    key(box('env'), { key: 'ArrowUp', altKey: true });
    expect(onChange).not.toHaveBeenCalled();
  });

  it('keeps the column in its list once the table declares it, as one row', () => {
    const declared: readonly ColumnChooserColumn[] = [
      ...columns.slice(0, -1),
      { id: 'tags:team', header: 'team', defaultHidden: true, group: 'Tags' },
      ...columns.slice(-1),
    ];
    render(
      <Chooser
        list={declared}
        available={() => offered}
        start={{
          order: ['kind', 'name', 'ready', 'status', 'node', 'age', 'tags:team'],
          hidden: ['node'],
        }}
      />,
    );
    open();

    expect(rowIds().filter((id) => id === 'tags:team')).toHaveLength(1);
    expect(box('team').checked).toBe(true);
    expect(box('env').checked).toBe(false);
  });
});

describe('ColumnChooser: when the choice is locked', () => {
  const REASON = 'Column choices are loading';

  it("is still a Tab stop that opens, with the reason as the trigger's description", () => {
    render(<Chooser disabledReason={REASON} />);

    expect(trigger().tabIndex).toBe(0);
    expect(trigger().hasAttribute('disabled')).toBe(false);
    expect(trigger().getAttribute('aria-disabled')).toBeNull();
    open();
    expect(trigger().getAttribute('aria-expanded')).toBe('true');
    expect(rowIds()).toEqual(['kind', 'name', 'ready', 'status', 'node', 'age']);
    expect(
      document.getElementById(trigger().getAttribute('aria-describedby') ?? '')?.textContent,
    ).toBe(REASON);
  });

  it('draws every box aria-disabled with the reason as its description, prints the reason, and says nothing for a press, a key or a reset', () => {
    const onChange = vi.fn();
    render(
      <Chooser
        disabledReason={REASON}
        onChange={onChange}
        start={{ order: ['kind', 'name', 'age', 'ready', 'status', 'node'], hidden: ['status'] }}
      />,
    );
    open();

    for (const one of within(dialog()).getAllByRole('checkbox')) {
      expect(one.getAttribute('aria-disabled')).toBe('true');
      expect(document.getElementById(one.getAttribute('aria-describedby') ?? '')?.textContent).toBe(
        REASON,
      );
    }

    expect([...dialog().querySelectorAll('p')].map((one) => one.textContent)).toEqual([REASON]);
    expect(reset().getAttribute('aria-disabled')).toBe('true');
    expect(
      document.getElementById(reset().getAttribute('aria-describedby') ?? '')?.textContent,
    ).toBe(REASON);

    fireEvent.click(box('Ready'));
    fireEvent.click(box('Status'));
    fireEvent.click(reset());
    key(box('Ready'), { key: 'ArrowUp', altKey: true });
    expect(onChange).not.toHaveBeenCalled();
    expect(box('Status').checked).toBe(false);
    expect(rowIds()).toEqual(['kind', 'name', 'age', 'ready', 'status', 'node']);
  });

  it('lets no row be dragged: none is an item of the sortable list, and a drop says nothing', () => {
    const onChange = vi.fn();
    render(<Chooser disabledReason={REASON} onChange={onChange} />);
    open();

    expect(dialog().querySelectorAll('[data-ov-sortable-item]')).toHaveLength(0);
    pointer('pointerdown', box('Ready').closest('li')!, { clientY: 36 });
    pointer('pointermove', window, { clientY: 100 });
    pointer('pointerup', window, { clientY: 100 });
    expect(onChange).not.toHaveBeenCalled();
  });

  it('lists the columns that are offered, and does not show one', () => {
    const onChange = vi.fn();
    render(
      <Chooser
        disabledReason={REASON}
        onChange={onChange}
        available={() => [{ id: 'tags:team', header: 'team', group: 'Tags' }]}
      />,
    );
    open();

    expect(box('team').getAttribute('aria-disabled')).toBe('true');
    fireEvent.click(box('team'));
    expect(onChange).not.toHaveBeenCalled();
    expect(box('team').checked).toBe(false);
  });

  it('has no violation open', async () => {
    const { container } = render(
      <Chooser
        disabledReason={REASON}
        available={() => [{ id: 'tags:team', header: 'team', group: 'Tags' }]}
      />,
    );
    open();
    expect((await axe.run(container)).violations).toEqual([]);
  });
});

const WORDS = [
  'Alpha',
  'Bravo',
  'Charlie',
  'Delta',
  'Echo',
  'Foxtrot',
  'Golf',
  'Hotel',
  'India',
  'Juliet',
  'Kilo',
  'Lima',
  'Mike',
];
const many: readonly ColumnChooserColumn[] = [
  { id: 'name', header: 'Name', fit: 'id' },
  ...WORDS.map((word): ColumnChooserColumn => ({
    id: word.toLowerCase(),
    header: word,
    fit: 'flex',
  })),
];

describe('ColumnChooser: search', () => {
  const search = () => within(dialog()).getByRole('searchbox', { name: 'Search columns' });

  it('has none for 12 columns or fewer, and one for more', () => {
    const { unmount } = render(<Chooser list={many.slice(0, 12)} />);
    open();
    expect(within(dialog()).queryByRole('searchbox')).toBeNull();
    unmount();

    render(<Chooser list={many} />);
    open();
    expect(search()).toBeTruthy();
    // The field is the first Tab stop, then the list, then the reset.
    const stops = [...dialog().querySelectorAll<HTMLElement>('input, button, [tabindex]')].filter(
      (one) => one.tabIndex === 0,
    );
    expect(stops).toEqual([search(), box('Alpha'), reset(), resetWidths()]);
  });

  it('narrows the list by name, says how many are left, and starts empty each time the panel opens', () => {
    render(<Chooser list={many} />);
    open();
    expect(rowIds()).toHaveLength(14);

    fireEvent.change(search(), { target: { value: 'LI' } });

    expect(rowIds()).toEqual(['charlie', 'juliet', 'lima']);
    expect(within(dialog()).getByText('3 of 14')).toBeTruthy();
    fireEvent.change(search(), { target: { value: 'zzz' } });
    expect(rowIds()).toEqual([]);
    expect(within(dialog()).getByText('No matching columns.')).toBeTruthy();

    fireEvent.keyDown(dialog(), { key: 'Escape' });
    open();
    expect(search().getAttribute('value') ?? (search() as HTMLInputElement).value).toBe('');
    expect(rowIds()).toHaveLength(14);
  });

  it('clears with Escape, which does not close the panel while there is text, and closes it when there is none', () => {
    render(<Chooser list={many} />);
    open();
    fireEvent.change(search(), { target: { value: 'li' } });

    fireEvent.keyDown(search(), { key: 'Escape' });
    expect(rowIds()).toHaveLength(14);
    expect(dialog()).toBeTruthy();

    fireEvent.keyDown(search(), { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('matches the group of a column too, and a search does not change what the layout says', () => {
    const onChange = vi.fn();
    const grouped = many.map((one) => ({
      ...one,
      group: one.id === 'name' || one.id < 'g' ? 'Fields' : 'Tags',
    }));
    render(<Chooser list={grouped} onChange={onChange} />);
    open();

    fireEvent.change(search(), { target: { value: 'tag' } });

    expect(rowIds()).toEqual(['golf', 'hotel', 'india', 'juliet', 'kilo', 'lima', 'mike']);
    expect(within(dialog()).getByRole('group', { name: 'Tags' })).toBeTruthy();
    expect(within(dialog()).queryByRole('group', { name: 'Fields' })).toBeNull();
    expect(onChange).not.toHaveBeenCalled();
  });
});

describe('ColumnChooser: groups', () => {
  const grouped: readonly ColumnChooserColumn[] = [
    { id: 'name', header: 'Name', fit: 'id', group: 'Fields' },
    { id: 'a1', header: 'First field', fit: 'flex', group: 'Fields' },
    { id: 't1', header: 'First tag', fit: 'flex', group: 'Tags' },
    { id: 'a2', header: 'Second field', fit: 'flex', group: 'Fields' },
    { id: 't2', header: 'Second tag', fit: 'flex', group: 'Tags' },
    { id: 'plain', header: 'Plain', fit: 'flex' },
  ];

  it('lists the columns of a group under its heading, the ones with no group first, the groups in the order the columns declare them', () => {
    render(<Chooser list={grouped} />);
    open();

    const groups = within(dialog())
      .getAllByRole('group')
      .filter((one) => one.tagName === 'FIELDSET');
    expect(groups.map((one) => one.querySelector('legend')?.textContent)).toEqual([
      'Fields',
      'Tags',
    ]);
    expect(rowIds()).toEqual(['plain', 'name', 'a1', 'a2', 't1', 't2']);
  });

  it('moves a column among the columns of its group, past the columns of the others that stand between them', () => {
    const onChange = vi.fn();
    render(<Chooser list={grouped} onChange={onChange} />);
    open();

    // Declared: name, a1, t1, a2, t2, plain. In the group Fields, the second field is the one after the first.
    key(box('Second field'), { key: 'ArrowUp', altKey: true });
    expect(onChange).toHaveBeenLastCalledWith({
      order: ['name', 'a2', 'a1', 't1', 't2', 'plain'],
      hidden: [],
    });

    // The first tag is the first of its group, and the last of the group is where a drop at its end goes.
    key(box('First tag'), { key: 'ArrowDown', altKey: true });
    expect(onChange).toHaveBeenLastCalledWith({
      order: ['name', 'a2', 'a1', 't2', 't1', 'plain'],
      hidden: [],
    });
    expect(onChange).toHaveBeenCalledTimes(2);
  });
});

// The table is a sibling of the chooser, with the page between them: the chooser's own state (open, closed, a search typed) is not the page's, so it commits nothing outside it. A press that changes the layout is one change of
// the page: one `onLayoutChange` and one commit of the table.
describe('ColumnChooser: what it costs the table next to it', () => {
  type Item = { readonly key: string; readonly name: string };
  let cellCalls = 0;

  beforeAll(() => {
    // jsdom lays nothing out: the table's region is given the room it would have, and measures text with an estimate.
    Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
      configurable: true,
      get: function get(this: HTMLElement) {
        return this.getAttribute('role') === 'region' ? 795 : 0;
      },
    });
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
      configurable: true,
      get: function get(this: HTMLElement) {
        return this.getAttribute('role') === 'region' ? 1117 : 0;
      },
    });
    HTMLCanvasElement.prototype.getContext = () => null;
  });

  const cell = (row: Item) => {
    cellCalls += 1;
    return row.name;
  };

  const tableColumns: ReadonlyArray<DataTableColumn<Item>> = [
    { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell },
    ...WORDS.map((word, index): DataTableColumn<Item> => ({
      id: word.toLowerCase(),
      header: word,
      fit: 'flex',
      defaultHidden: index > 3 ? true : undefined,
      text: (row) => row.name,
      cell,
    })),
  ];
  const rows: readonly Item[] = Array.from({ length: 30 }, (_, index) => ({
    key: `row-${String(index)}`,
    name: `item-${String(index)}`,
  }));

  function Paired({
    onCommit,
    onLayout,
  }: {
    readonly onCommit: () => void;
    readonly onLayout: (next: DataTableLayout) => void;
  }) {
    const [layout, setLayout] = useState<DataTableLayout | undefined>(undefined);
    return (
      <>
        <ColumnChooser
          label="Columns"
          columns={tableColumns}
          layout={layout}
          onLayoutChange={(change) => {
            onLayout(change);
            setLayout(change);
          }}
        />
        <Profiler id="table" onRender={onCommit}>
          <DataTable
            label="Items"
            rows={rows}
            getRowKey={(row) => row.key}
            columns={tableColumns}
            layout={layout}
          />
        </Profiler>
      </>
    );
  }

  it('commits nothing of the table when it opens, when a search is typed and cleared, and when it closes', () => {
    let commits = 0;
    render(
      <Paired
        onCommit={() => {
          commits += 1;
        }}
        onLayout={() => undefined}
      />,
    );
    expect(cellCalls).toBeGreaterThan(0);
    commits = 0;
    cellCalls = 0;

    open();
    fireEvent.change(within(dialog()).getByRole('searchbox'), { target: { value: 'li' } });
    fireEvent.change(within(dialog()).getByRole('searchbox'), { target: { value: '' } });
    fireEvent.keyDown(dialog(), { key: 'Escape' });

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(commits).toBe(0);
    expect(cellCalls).toBe(0);
  });

  it('is one change of the page for each press: one layout, one commit of the table, and the table draws what the box showed', () => {
    let commits = 0;
    const onLayout = vi.fn();
    render(
      <Paired
        onCommit={() => {
          commits += 1;
        }}
        onLayout={onLayout}
      />,
    );
    const header = (name: string) => screen.queryByRole('columnheader', { name });
    expect(header('Bravo')).not.toBeNull();
    expect(header('Echo')).toBeNull();
    open();
    commits = 0;

    fireEvent.click(box('Bravo'));
    expect(onLayout).toHaveBeenCalledTimes(1);
    expect(commits).toBe(1);
    expect(header('Bravo')).toBeNull();

    fireEvent.click(box('Echo'));
    expect(onLayout).toHaveBeenCalledTimes(2);
    expect(commits).toBe(2);
    expect(header('Echo')).not.toBeNull();

    key(box('Delta'), { key: 'ArrowUp', altKey: true });
    expect(onLayout).toHaveBeenCalledTimes(3);
    expect(commits).toBe(3);
    expect(screen.getAllByRole('columnheader').map((one) => one.textContent)).toEqual([
      'Name',
      'Alpha',
      'Delta',
      'Charlie',
      'Echo',
    ]);
  });
});

describe('ColumnChooser: accessibility', () => {
  it('has no violation closed or open, with a search, groups and a column that is not offered', async () => {
    const grouped = many.map((one) => ({
      ...one,
      group: one.id === 'name' || one.id < 'g' ? 'Fields' : 'Tags',
    }));
    const { container } = render(
      <Chooser list={grouped} start={{ order: ['name', 'gone', 'alpha'], hidden: ['gone'] }} />,
    );
    expect((await axe.run(container)).violations).toEqual([]);

    open();
    expect((await axe.run(container)).violations).toEqual([]);
  });
});

// What each example shows, and what a person who does not see the list meets in it.
type Matrix = {
  readonly rows: readonly string[];
  readonly search: boolean;
  readonly groups: readonly string[];
  readonly reset: boolean;
};
const MATRIX: Readonly<Record<string, Matrix>> = {
  Default: {
    rows: ['name', 'group', 'created', 'state', 'attempts'],
    search: false,
    groups: [],
    reset: false,
  },
  Required: {
    rows: ['name', 'group', 'created', 'state', 'attempts'],
    search: false,
    groups: [],
    reset: false,
  },
  Customised: {
    rows: ['name', 'attempts', 'state', 'group', 'created'],
    search: false,
    groups: [],
    reset: true,
  },
  Unavailable: {
    rows: ['name', 'group', 'created', 'state', 'attempts', 'retired'],
    search: false,
    groups: ['Unavailable'],
    reset: true,
  },
  Offered: {
    rows: ['name', 'group', 'state', 'label:team', 'label:tier', 'label:region'],
    search: false,
    groups: ['Labels'],
    reset: false,
  },
  Locked: {
    rows: ['name', 'group', 'created', 'state', 'attempts'],
    search: false,
    groups: [],
    reset: false,
  },
  InToolColumn: {
    rows: ['name', 'group', 'created', 'state', 'attempts'],
    search: false,
    groups: [],
    reset: false,
  },
  Searchable: {
    rows: [
      'name',
      ...['owner', 'region', 'tier', 'phase', 'queue', 'runtime', 'build'].map(
        (id) => `field:${id}`,
      ),
      ...['team', 'env', 'cost-centre', 'release', 'canary', 'priority', 'tracker', 'on-call'].map(
        (id) => `tag:${id}`,
      ),
    ],
    search: true,
    groups: ['Fields', 'Tags'],
    reset: false,
  },
};

describe('ColumnChooser examples', () => {
  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(MATRIX).sort());
  });

  for (const [exampleName, expected] of Object.entries(MATRIX)) {
    it(`${exampleName}: a named button, a closed panel that opens to the rows it shows, and no violation`, async () => {
      const Example = (examples as Record<string, ComponentType>)[exampleName];
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(trigger().getAttribute('aria-expanded')).toBe('false');

      open();
      expect(rowIds()).toEqual(expected.rows);
      expect(within(dialog()).queryByRole('searchbox') !== null).toBe(expected.search);
      expect(
        within(dialog())
          .queryAllByRole('group')
          .filter((one) => one.tagName === 'FIELDSET')
          .map((one) => one.querySelector('legend')?.textContent),
      ).toEqual(expected.groups);
      expect(reset().getAttribute('aria-disabled') === null).toBe(expected.reset);
      expect((await axe.run(container)).violations).toEqual([]);
    });
  }
});

describe("the heading of another owner's columns", () => {
  const mark = { icon: 'circle-dot', image: '/plugins/acme/icon.svg' } as const;
  const listed: readonly ColumnChooserColumn[] = [
    { id: 'name', header: 'Name', fit: 'id' },
    { id: 'age', header: 'Age', group: 'Fields' },
    { id: 'offer:acme/pool', header: 'Pool', group: 'Acme', mark, defaultHidden: true },
    { id: 'offer:acme/claim', header: 'Claim', group: 'Acme', mark, defaultHidden: true },
  ];
  const open = () => {
    render(<ColumnChooser label="Columns" columns={listed} onLayoutChange={() => undefined} />);
    fireEvent.click(screen.getByRole('button', { name: 'Columns' }));
  };

  it("draws the owner's mark once before the heading of its group, and none before another", () => {
    open();
    const group = screen.getByRole('group', { name: 'Acme' });
    const legend = group.querySelector('legend')!;
    expect(legend.textContent).toBe('Acme');
    expect(legend.querySelectorAll('[data-ov-size="16"]')).toHaveLength(1);
    expect(legend.querySelector('img')?.getAttribute('src')).toBe(mark.image);
    expect(
      screen.getByRole('group', { name: 'Fields' }).querySelector('legend [data-ov-size]'),
    ).toBeNull();
    // A column another adds is off until the person ticks it.
    expect(within(group).getByRole<HTMLInputElement>('checkbox', { name: 'Pool' }).checked).toBe(
      false,
    );
  });

  it('keeps the box of the mark when its image cannot be loaded', () => {
    open();
    const legend = screen.getByRole('group', { name: 'Acme' }).querySelector('legend')!;
    fireEvent.error(legend.querySelector('img')!);
    expect(legend.querySelector('[data-ov-size="16"] svg')).not.toBeNull();
    expect(legend.textContent).toBe('Acme');
  });
});
