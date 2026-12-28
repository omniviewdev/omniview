import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dropBeyond, dropSlot, sortableStep, type Span } from './sortable';
import { sortableItem, useSortable } from './useSortable';
import type { SortableAxis } from './sortable';
import * as examples from './Sortable.examples';

// The engine is DOM and pointer events; jsdom lays nothing out, so each item is given the box a browser would give it.
const SIZE = 40;
const IDS = ['a', 'b', 'c', 'd'] as const;

/** The frames asked for and not yet run: a test runs them when the browser would. */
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
    const index = IDS.indexOf(this.getAttribute('data-ov-sortable-item') as (typeof IDS)[number]);
    if (this.getAttribute('data-testid') === 'list') {
      return new DOMRect(0, 0, SIZE, SIZE * IDS.length);
    }

    return index < 0 ? new DOMRect() : new DOMRect(0, index * SIZE, SIZE, SIZE);
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

type ListProps = {
  readonly onMove: (id: string, before: string | undefined) => void;
  readonly axis?: SortableAxis;
  readonly enabled?: boolean;
  readonly ids?: readonly string[];
  readonly order?: readonly string[];
  readonly onClick?: (id: string) => void;
};

function List({ onMove, axis = 'block', enabled, ids = IDS, order, onClick }: ListProps) {
  const ref = useSortable({ axis, onMove, enabled, order });
  return (
    <div ref={ref} data-testid="list" role="group" aria-label="Items">
      {ids.map((id) => (
        <button
          key={id}
          type="button"
          {...sortableItem(id)}
          onClick={() => {
            onClick?.(id);
          }}
        >
          {id}
        </button>
      ))}
    </div>
  );
}

const item = (name: string) => screen.getByRole('button', { name });
/** The `translate` an item was given, as the two lengths a browser reads it as (jsdom writes a bare 0 as 0px). */
const travelOf = (name: string) => item(name).style.translate.replace(/(^| )0(?= |$)/g, '$10px');
/** One event of the pointer. The frames asked for run after it, as the browser would run them between two events; `frames: false` leaves them pending, as it may between two that arrive together. */
const pointer = (
  type: string,
  target: Element | Window,
  init: PointerEventInit = {},
  { frames: run = true }: { frames?: boolean } = {},
) => {
  const event = new PointerEvent(type, {
    bubbles: true,
    cancelable: true,
    pointerId: 1,
    pointerType: 'mouse',
    isPrimary: true,
    button: 0,
    ...init,
  });
  act(() => {
    target.dispatchEvent(event);
    if (run) {
      flush();
    }
  });
  return event;
};

/** A press on the middle of an item, a move of the pointer to `y`, and the release there. */
const drag = (name: string, y: number, { release = true }: { release?: boolean } = {}) => {
  const from = IDS.indexOf(name as (typeof IDS)[number]) * SIZE + SIZE / 2;
  pointer('pointerdown', item(name), { clientX: 20, clientY: from });
  pointer('pointermove', window, { clientX: 20, clientY: y });
  if (release) {
    pointer('pointerup', window, { clientX: 20, clientY: y });
  }
};

describe('dropSlot', () => {
  const spans: readonly Span[] = IDS.map((id, index) => ({
    id,
    start: index * SIZE,
    end: index * SIZE + SIZE,
  }));

  it('is before the first item whose middle the pointer has not passed, and last past every middle', () => {
    expect(dropSlot(5, spans, 2)).toEqual({ before: 'a', edge: 0, stays: false });
    expect(dropSlot(65, spans, 0)).toEqual({ before: 'c', edge: 80, stays: false });
    expect(dropSlot(150, spans, 0)).toEqual({ before: undefined, edge: 160, stays: false });
  });

  it('stays where it is before itself and before the item after it', () => {
    expect(dropSlot(45, spans, 1).stays).toBe(true);
    expect(dropSlot(75, spans, 1).stays).toBe(true);
    expect(dropSlot(150, spans, 3).stays).toBe(true);
    expect(dropSlot(10, spans, 1).stays).toBe(false);
  });
});

describe('dropBeyond', () => {
  it('is before the item that follows the last one the container holds, the one dropped left out', () => {
    expect(dropBeyond(['a', 'b', 'c', 'd', 'e'], ['a', 'b'], 'a')).toBe('c');
    expect(dropBeyond(['a', 'b', 'c', 'd', 'e'], ['a', 'b', 'c'], 'b')).toBe('d');
  });

  it('is last when nothing follows it, when the container holds nothing and when its last item is not in the list', () => {
    expect(dropBeyond(['a', 'b'], ['a', 'b'], 'a')).toBeUndefined();
    expect(dropBeyond(['a', 'b', 'c'], ['x'], 'a')).toBeUndefined();
    expect(dropBeyond(['a'], [], 'a')).toBeUndefined();
  });
});

describe('sortableStep', () => {
  it('goes before the item it passes toward the start, and before the one after that toward the end', () => {
    expect(sortableStep(['a', 'b', 'c', 'd'], 'c', -1)).toEqual({ before: 'b' });
    expect(sortableStep(['a', 'b', 'c', 'd'], 'b', 1)).toEqual({ before: 'd' });
    expect(sortableStep(['a', 'b', 'c', 'd'], 'c', 1)).toEqual({ before: undefined });
  });

  it('has nowhere to go at an end', () => {
    expect(sortableStep(['a', 'b'], 'a', -1)).toBeUndefined();
    expect(sortableStep(['a', 'b'], 'b', 1)).toBeUndefined();
    expect(sortableStep(['a'], 'a', 1)).toBeUndefined();
    expect(sortableStep(['a'], 'z', 1)).toBeUndefined();
  });
});

describe('useSortable: the pointer', () => {
  it('drops an item before the item whose middle the pointer is before, once, on the release', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} />);
    drag('a', 100, { release: false });
    expect(onMove).not.toHaveBeenCalled();
    pointer('pointerup', window, { clientX: 20, clientY: 100 });
    expect(onMove).toHaveBeenCalledTimes(1);
    expect(onMove).toHaveBeenCalledWith('a', 'c');
  });

  it('drops an item last when the pointer is past the last middle, and first when it is before the first', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} />);
    drag('b', 170);
    expect(onMove).toHaveBeenLastCalledWith('b', undefined);
    drag('c', 2);
    expect(onMove).toHaveBeenLastCalledWith('c', 'a');
  });

  it('is not a drag before the pointer has travelled 6 px, and the press is a plain click', () => {
    const onMove = vi.fn();
    const onClick = vi.fn();
    render(<List onMove={onMove} onClick={onClick} />);
    drag('a', 20 + 5);
    fireEvent.click(item('a'));
    expect(onMove).not.toHaveBeenCalled();
    expect(onClick).toHaveBeenCalledWith('a');
    expect(document.querySelector('[data-ov-sorting]')).toBeNull();
  });

  it('calls nothing for a drop where the item already is: on itself, and before the item after it', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} />);
    drag('b', 52);
    drag('b', 70);
    expect(onMove).not.toHaveBeenCalled();
  });

  it('marks the container and the item for as long as the drag runs, moves the item with the pointer, and puts everything back', () => {
    render(<List onMove={vi.fn()} />);
    drag('a', 100, { release: false });
    const list = screen.getByTestId('list');
    expect(list.hasAttribute('data-ov-sorting')).toBe(true);
    expect(item('a').hasAttribute('data-ov-sortable-dragging')).toBe(true);
    expect(travelOf('a')).toBe('0px 80px');
    expect(item('b').hasAttribute('data-ov-sortable-dragging')).toBe(false);
    // The DOM keeps its order for the whole drag.
    expect(screen.getAllByRole('button').map((one) => one.textContent)).toEqual([
      'a',
      'b',
      'c',
      'd',
    ]);
    pointer('pointerup', window, { clientX: 20, clientY: 100 });
    expect(list.hasAttribute('data-ov-sorting')).toBe(false);
    expect(item('a').hasAttribute('data-ov-sortable-dragging')).toBe(false);
    expect(item('a').style.translate).toBe('');
  });

  it('keeps the item among the others: it does not travel past the first or the last', () => {
    render(<List onMove={vi.fn()} />);
    drag('b', 900, { release: false });
    expect(travelOf('b')).toBe('0px 80px');
    pointer('pointermove', window, { clientX: 20, clientY: -900 });
    expect(travelOf('b')).toBe('0px -40px');
    pointer('pointerup', window, { clientX: 20, clientY: -900 });
  });

  it('is cancelled by Escape, which nothing below it sees, by the window losing the focus and by a cancelled pointer', () => {
    const onMove = vi.fn();
    const below = vi.fn();
    window.addEventListener('keydown', below);
    render(<List onMove={onMove} />);

    drag('a', 100, { release: false });
    const escape = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
    act(() => {
      document.body.dispatchEvent(escape);
    });
    expect(escape.defaultPrevented).toBe(true);
    expect(below).not.toHaveBeenCalled();
    expect(item('a').hasAttribute('data-ov-sortable-dragging')).toBe(false);
    pointer('pointerup', window, { clientX: 20, clientY: 100 });

    drag('a', 100, { release: false });
    act(() => {
      window.dispatchEvent(new Event('blur'));
    });
    expect(item('a').hasAttribute('data-ov-sortable-dragging')).toBe(false);

    drag('a', 100, { release: false });
    pointer('pointercancel', window);
    expect(item('a').hasAttribute('data-ov-sortable-dragging')).toBe(false);
    pointer('pointerup', window, { clientX: 20, clientY: 100 });
    expect(onMove).not.toHaveBeenCalled();
    window.removeEventListener('keydown', below);
  });

  it('does not choose the item it was released over: the click that ends a drag is swallowed, and the next one is not', () => {
    const onClick = vi.fn();
    render(<List onMove={vi.fn()} onClick={onClick} />);
    drag('a', 100);
    fireEvent.click(item('a'));
    expect(onClick).not.toHaveBeenCalled();
    fireEvent.click(item('a'));
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('forgets a swallowed click that never came, so a later click is a click', () => {
    vi.useFakeTimers();
    const onClick = vi.fn();
    render(<List onMove={vi.fn()} onClick={onClick} />);
    drag('a', 100);
    vi.runAllTimers();
    fireEvent.click(item('b'));
    expect(onClick).toHaveBeenCalledWith('b');
    vi.useRealTimers();
  });

  it('calls nothing when the list changed while the item was dragged', () => {
    const onMove = vi.fn();
    const { rerender } = render(<List onMove={onMove} />);
    drag('a', 100, { release: false });
    rerender(<List onMove={onMove} ids={['a', 'b', 'd']} />);
    pointer('pointerup', window, { clientX: 20, clientY: 100 });
    expect(onMove).not.toHaveBeenCalled();
  });

  it('leaves alone a touch, a press that is not the primary button, one that is not the primary pointer, and a list that is off', () => {
    const onMove = vi.fn();
    const { rerender } = render(<List onMove={onMove} />);
    for (const init of [{ pointerType: 'touch' }, { button: 2 }, { isPrimary: false }]) {
      pointer('pointerdown', item('a'), { clientX: 20, clientY: 20, ...init });
      pointer('pointermove', window, { clientX: 20, clientY: 100 });
      expect(screen.getByTestId('list').hasAttribute('data-ov-sorting')).toBe(false);
      pointer('pointerup', window, { clientX: 20, clientY: 100 });
    }

    rerender(<List onMove={onMove} enabled={false} />);
    drag('a', 100);
    expect(onMove).not.toHaveBeenCalled();
  });

  it('asks the caller for the options each time, so the options of the last render are the ones that apply', () => {
    const first = vi.fn();
    const second = vi.fn();
    const { rerender } = render(<List onMove={first} />);
    rerender(<List onMove={second} />);
    drag('a', 170);
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledWith('a', undefined);
  });

  it('takes the pointer along the other axis for a row, and the marker leaves when the container does', () => {
    const onMove = vi.fn();
    const { unmount } = render(<List onMove={onMove} axis="inline" />);
    // Items 40 px wide here, laid out along x by the same boxes turned: the press is on `a`, the release is 100 px along.
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function boxOf(
      this: HTMLElement,
    ) {
      const index = IDS.indexOf(this.getAttribute('data-ov-sortable-item') as (typeof IDS)[number]);
      return index < 0
        ? new DOMRect(0, 0, SIZE * IDS.length, SIZE)
        : new DOMRect(index * SIZE, 0, SIZE, SIZE);
    });
    pointer('pointerdown', item('a'), { clientX: 20, clientY: 20 });
    pointer('pointermove', window, { clientX: 100, clientY: 22 });
    expect(travelOf('a')).toBe('80px');
    unmount();
    expect(document.querySelector('[popover]')).toBeNull();
  });

  it('drops where the pointer is let go when no frame has run since its last move: a browser need not run one between two input events', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} />);
    pointer('pointerdown', item('a'), { clientX: 20, clientY: 20 });
    pointer('pointermove', window, { clientX: 20, clientY: 150 }, { frames: false });
    expect(frames.size).toBe(1);
    pointer('pointerup', window, { clientX: 20, clientY: 150 }, { frames: false });
    expect(onMove).toHaveBeenCalledExactlyOnceWith('a', undefined);
    // The frame that was asked for goes with the drag: it has nothing to draw for an item that is not dragged any more.
    expect(frames.size).toBe(0);
  });

  it('drops at the coordinates of the release, which can be past the last move', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} />);
    pointer('pointerdown', item('a'), { clientX: 20, clientY: 20 });
    pointer('pointermove', window, { clientX: 20, clientY: 30 });
    pointer('pointerup', window, { clientX: 20, clientY: 100 });
    expect(onMove).toHaveBeenCalledExactlyOnceWith('a', 'c');
  });

  it('is a drag when the first the pointer does after the press is a release 6 px or more away: dropped there, and the click it ends is swallowed', () => {
    const onMove = vi.fn();
    const onClick = vi.fn();
    render(<List onMove={onMove} onClick={onClick} />);
    pointer('pointerdown', item('a'), { clientX: 20, clientY: 20 });
    pointer('pointerup', window, { clientX: 20, clientY: 100 });
    expect(onMove).toHaveBeenCalledExactlyOnceWith('a', 'c');
    fireEvent.click(item('a'));
    expect(onClick).not.toHaveBeenCalled();
    expect(document.querySelector('[popover]')).toBeNull();
  });

  it('does not drag a press that began while the list was on and is on no longer, and drops nothing for it', () => {
    const onMove = vi.fn();
    const { rerender } = render(<List onMove={onMove} />);
    pointer('pointerdown', item('a'), { clientX: 20, clientY: 20 });
    rerender(<List onMove={onMove} enabled={false} />);
    pointer('pointermove', window, { clientX: 20, clientY: 100 });
    expect(screen.getByTestId('list').hasAttribute('data-ov-sorting')).toBe(false);
    pointer('pointerup', window, { clientX: 20, clientY: 100 });
    expect(onMove).not.toHaveBeenCalled();
  });

  it('puts a drag back when the list is turned off while it runs, and drops nothing on the release', () => {
    const onMove = vi.fn();
    const { rerender } = render(<List onMove={onMove} />);
    drag('a', 100, { release: false });
    expect(screen.getByTestId('list').hasAttribute('data-ov-sorting')).toBe(true);
    rerender(<List onMove={onMove} enabled={false} />);
    pointer('pointermove', window, { clientX: 20, clientY: 110 });
    expect(screen.getByTestId('list').hasAttribute('data-ov-sorting')).toBe(false);
    expect(item('a').hasAttribute('data-ov-sortable-dragging')).toBe(false);
    expect(item('a').style.translate).toBe('');
    expect(document.querySelector('[popover]')).toBeNull();
    pointer('pointerup', window, { clientX: 20, clientY: 110 });
    expect(onMove).not.toHaveBeenCalled();
  });
});

describe('useSortable: the keyboard', () => {
  const press = (name: string, key: string, init: KeyboardEventInit = { altKey: true }) => {
    item(name).focus();
    const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init });
    act(() => {
      item(name).dispatchEvent(event);
      flush();
    });
    return event;
  };

  it("moves the item one place with Alt and the arrows of the axis, and the key is the list's", () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} />);
    expect(press('c', 'ArrowUp').defaultPrevented).toBe(true);
    expect(onMove).toHaveBeenLastCalledWith('c', 'b');
    press('b', 'ArrowDown');
    expect(onMove).toHaveBeenLastCalledWith('b', 'd');
    press('c', 'ArrowDown');
    expect(onMove).toHaveBeenLastCalledWith('c', undefined);
  });

  it('takes the key at an end, where nothing moves, and tells nobody', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} />);
    expect(press('a', 'ArrowUp').defaultPrevented).toBe(true);
    expect(press('d', 'ArrowDown').defaultPrevented).toBe(true);
    expect(onMove).not.toHaveBeenCalled();
  });

  it("is not the list's without Alt, with another modifier, or for a key of the other axis, and a list that is off has none", () => {
    const onMove = vi.fn();
    const { rerender } = render(<List onMove={onMove} />);
    expect(press('b', 'ArrowDown', {}).defaultPrevented).toBe(false);
    expect(press('b', 'ArrowDown', { altKey: true, shiftKey: true }).defaultPrevented).toBe(false);
    expect(press('b', 'ArrowDown', { altKey: true, ctrlKey: true }).defaultPrevented).toBe(false);
    expect(press('b', 'ArrowRight').defaultPrevented).toBe(false);
    rerender(<List onMove={onMove} enabled={false} />);
    expect(press('b', 'ArrowDown').defaultPrevented).toBe(false);
    expect(onMove).not.toHaveBeenCalled();
  });

  it('uses Left and Right for a row, swapped in a row that reads right to left, and keeps the focus on the item that moved', () => {
    const onMove = vi.fn();
    const { rerender } = render(<List onMove={onMove} axis="inline" />);
    press('b', 'ArrowRight');
    expect(onMove).toHaveBeenLastCalledWith('b', 'd');
    press('b', 'ArrowLeft');
    expect(onMove).toHaveBeenLastCalledWith('b', 'a');
    expect(document.activeElement).toBe(item('b'));

    screen.getByTestId('list').dir = 'rtl';
    rerender(<List onMove={onMove} axis="inline" />);
    press('b', 'ArrowLeft');
    expect(onMove).toHaveBeenLastCalledWith('b', 'd');
  });
});

describe('useSortable: a list that the container draws in part', () => {
  // The container draws a to d. The list has e and f too, which stand after them: an overflow menu holds them.
  const ORDER = ['a', 'b', 'c', 'd', 'e', 'f'];
  const press = (name: string, key: string) => {
    item(name).focus();
    const event = new KeyboardEvent('keydown', {
      key,
      bubbles: true,
      cancelable: true,
      altKey: true,
    });
    act(() => {
      item(name).dispatchEvent(event);
      flush();
    });
    return event;
  };

  it('moves the last item drawn one place along the whole list: past the first item that is not drawn', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} order={ORDER} />);
    press('d', 'ArrowDown');
    expect(onMove).toHaveBeenCalledExactlyOnceWith('d', 'f');
  });

  it("keeps the ends of the whole list: its first item has nowhere to go up, and the key is still the list's", () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} order={ORDER} />);
    expect(press('a', 'ArrowUp').defaultPrevented).toBe(true);
    expect(onMove).not.toHaveBeenCalled();
  });

  it('drops an item past the last one drawn before the item that follows it in the whole list, and last only when none does', () => {
    const onMove = vi.fn();
    const { rerender } = render(<List onMove={onMove} order={ORDER} />);
    drag('b', 170);
    expect(onMove).toHaveBeenLastCalledWith('b', 'e');
    rerender(<List onMove={onMove} order={[...IDS]} />);
    drag('b', 170);
    expect(onMove).toHaveBeenLastCalledWith('b', undefined);
  });

  it('calls nothing for the last item drawn when it is dropped past its own end: it is before the one that follows it already', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} order={ORDER} />);
    drag('d', 170);
    expect(onMove).not.toHaveBeenCalled();
  });
});

// The a11y matrix of the examples: what a person who does not see the list meets in each one. Each is a real composition, a roving group of the kit's own controls under the hook, and not this file's list.
type Row = {
  readonly group: string;
  readonly axis: SortableAxis;
  readonly items: ReadonlyArray<readonly [name: string, id: string]>;
};
const MATRIX: Readonly<Record<string, Row>> = {
  Column: {
    group: 'Tools',
    axis: 'block',
    items: [
      ['Layers', 'layers'],
      ['Boxes', 'box'],
      ['Servers', 'server'],
      ['Globe', 'globe'],
      ['Network', 'network'],
    ],
  },
  Row: {
    group: 'Views',
    axis: 'inline',
    items: [
      ['Overview', 'Overview'],
      ['Details', 'Details'],
      ['History', 'History'],
      ['Events', 'Events'],
    ],
  },
};

describe('Sortable examples: the a11y matrix', () => {
  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(MATRIX).sort());
  });

  for (const [exampleName, row] of Object.entries(MATRIX)) {
    const Example = (examples as Record<string, () => ReactElement>)[exampleName];
    it(`${exampleName}: a group named ${row.group} of ${String(row.items.length)} buttons that are all items, one Tab stop, and Alt with the arrow of the axis moves the one that has the focus`, async () => {
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      const group = screen.getByRole('group', { name: row.group });
      const buttons = () => within(group).getAllByRole('button');
      const nameOf = (one: HTMLElement) => one.getAttribute('aria-label') ?? one.textContent;
      expect(buttons().map(nameOf)).toEqual(row.items.map(([name]) => name));
      // The control forwards the attribute that makes it an item: without it the hook has nothing to drag.
      expect(buttons().map((one) => one.getAttribute('data-ov-sortable-item'))).toEqual(
        row.items.map(([, id]) => id),
      );
      for (const one of buttons()) {
        expect(one.tagName).toBe('BUTTON');
        expect(one.getAttribute('type')).toBe('button');
      }

      // One Tab stop for the whole list.
      expect(buttons().filter((one) => one.tabIndex === 0)).toHaveLength(1);

      // The first item, moved one place with the key of the axis: the example draws the order it is told, and the focus stays on the item.
      const [first] = buttons();
      expect(first).toBeDefined();
      first?.focus();
      act(() => {
        first?.dispatchEvent(
          new KeyboardEvent('keydown', {
            key: row.axis === 'block' ? 'ArrowDown' : 'ArrowRight',
            altKey: true,
            bubbles: true,
            cancelable: true,
          }),
        );
        flush();
      });
      const [one, two, ...rest] = row.items;
      expect(buttons().map(nameOf)).toEqual([two, one, ...rest].map((entry) => entry?.[0]));
      expect(document.activeElement).toBe(buttons()[1]);

      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(
        result.violations.map(
          (violation) =>
            `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
        ),
      ).toEqual([]);
    });
  }
});
