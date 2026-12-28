import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { sortableItem, useSortable } from './useSortable';

// `ignore` names what is not a handle: a column header holds a grip with a drag of its own, and a press on it must not also drag the header. The engine is DOM and pointer events, and jsdom
// lays nothing out, so each item is given the box a browser would give it (Sortable.test.tsx does the same).
const SIZE = 40;
const IDS = ['a', 'b', 'c', 'd'] as const;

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
    if (this.getAttribute('data-testid') === 'list') {
      return new DOMRect(0, 0, SIZE, SIZE * IDS.length);
    }

    const index = IDS.indexOf(this.getAttribute('data-ov-sortable-item') as (typeof IDS)[number]);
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
  readonly ignore?: string;
  readonly onGrip?: (id: string) => void;
};

/** Four items, each with a grip (a button with a glyph in it) that stands for a control with a drag or a click of its own. */
function List({ onMove, ignore, onGrip }: ListProps) {
  const ref = useSortable({ axis: 'block', onMove, ignore });
  return (
    <div ref={ref} data-testid="list" role="group" aria-label="Items">
      {IDS.map((id) => (
        <div key={id} data-testid={id} {...sortableItem(id)}>
          <button
            type="button"
            data-grip=""
            onClick={() => {
              onGrip?.(id);
            }}
          >
            <svg data-testid={`glyph-${id}`} aria-hidden="true" />
            Grip {id}
          </button>
          <span>{id}</span>
        </div>
      ))}
    </div>
  );
}

const pointer = (type: string, target: Element | Window, init: PointerEventInit = {}) => {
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
    flush();
  });
  return event;
};

/** A press on `target` (inside item `id`), a move to `y` and the release there. */
const dragFrom = (target: Element, id: (typeof IDS)[number], y: number) => {
  const from = IDS.indexOf(id) * SIZE + SIZE / 2;
  pointer('pointerdown', target, { clientX: 20, clientY: from });
  pointer('pointermove', window, { clientX: 20, clientY: y });
  pointer('pointerup', window, { clientX: 20, clientY: y });
};

const grip = (id: string) => screen.getByRole('button', { name: `Grip ${id}` });
const list = () => screen.getByTestId('list');

describe('useSortable: ignore', () => {
  it('does not begin a drag on an element it names: 0 onMove, nothing marked, no marker layer', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} ignore="[data-grip]" />);

    const press = pointer('pointerdown', grip('a'), { clientX: 20, clientY: 20 });
    pointer('pointermove', window, { clientX: 20, clientY: 100 });
    expect(list().hasAttribute('data-ov-sorting')).toBe(false);
    expect(screen.getByTestId('a').hasAttribute('data-ov-sortable-dragging')).toBe(false);
    expect(document.querySelector('[popover]')).toBeNull();
    pointer('pointerup', window, { clientX: 20, clientY: 100 });

    expect(onMove).toHaveBeenCalledTimes(0);
    // The press is the grip's own: the engine neither prevents its default nor stops it.
    expect(press.defaultPrevented).toBe(false);
  });

  it('is the same gesture that drops an item when it begins elsewhere in the item, or when nothing is ignored', () => {
    const onMove = vi.fn();
    const { rerender } = render(<List onMove={onMove} ignore="[data-grip]" />);

    dragFrom(screen.getByText('a'), 'a', 100);
    expect(onMove).toHaveBeenCalledExactlyOnceWith('a', 'c');

    onMove.mockClear();
    rerender(<List onMove={onMove} />);
    dragFrom(grip('a'), 'a', 100);
    expect(onMove).toHaveBeenCalledExactlyOnceWith('a', 'c');
  });

  it('ignores what is inside an element it names, not only the element: the glyph in the grip', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} ignore="[data-grip]" />);

    dragFrom(screen.getByTestId('glyph-b'), 'b', 170);

    expect(onMove).toHaveBeenCalledTimes(0);
    expect(list().hasAttribute('data-ov-sorting')).toBe(false);
  });

  it('leaves the click of an ignored element alone: no drag began, so nothing is swallowed', () => {
    const onGrip = vi.fn();
    render(<List onMove={vi.fn()} ignore="[data-grip]" onGrip={onGrip} />);

    dragFrom(grip('c'), 'c', 2);
    fireEvent.click(grip('c'));

    expect(onGrip).toHaveBeenCalledExactlyOnceWith('c');
  });

  it('is about presses only: Alt with an arrow moves the item that has the focus even when it is the ignored element', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} ignore="[data-grip]" />);

    grip('b').focus();
    const event = new KeyboardEvent('keydown', {
      key: 'ArrowDown',
      altKey: true,
      bubbles: true,
      cancelable: true,
    });
    act(() => {
      grip('b').dispatchEvent(event);
      flush();
    });

    expect(event.defaultPrevented).toBe(true);
    expect(onMove).toHaveBeenCalledExactlyOnceWith('b', 'd');
  });
});
