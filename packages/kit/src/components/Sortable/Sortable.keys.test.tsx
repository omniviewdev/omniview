import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { sortableItem, useSortable } from './useSortable';

// `keys: false` is for a list whose items hold controls with keys of their own and whose keyboard way to move them is somewhere else (a table's headers: the column chooser moves the
// columns): Alt with the arrows is then nobody's here, so it is neither taken nor answered, and whoever listens above the list gets it. A drag is the same as with the keys on. The engine is DOM
// and pointer events, and jsdom lays nothing out, so each item is given the box a browser would give it (Sortable.test.tsx does the same).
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
  readonly keys?: boolean;
};

/** Four items, each with a button in it that stands for a control with keys of its own. */
function List({ onMove, keys }: ListProps) {
  const ref = useSortable({ axis: 'block', onMove, keys });
  return (
    <div ref={ref} data-testid="list" role="group" aria-label="Items">
      {IDS.map((id) => (
        <div key={id} data-testid={id} {...sortableItem(id)}>
          <button type="button">Control {id}</button>
        </div>
      ))}
    </div>
  );
}

const control = (id: string) => screen.getByRole('button', { name: `Control ${id}` });

/** Alt with `key` on the control of item `id`, which has the focus. */
const press = (id: string, key: string) => {
  control(id).focus();
  const event = new KeyboardEvent('keydown', {
    key,
    altKey: true,
    bubbles: true,
    cancelable: true,
  });
  act(() => {
    control(id).dispatchEvent(event);
    flush();
  });
  return event;
};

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

describe('useSortable: keys', () => {
  it('false: Alt with the arrows of the axis moves nothing and is left alone, on an item and on a control in it', () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} keys={false} />);

    for (const id of IDS) {
      for (const key of ['ArrowUp', 'ArrowDown']) {
        const event = press(id, key);
        expect(event.defaultPrevented).toBe(false);
      }
    }

    expect(onMove).not.toHaveBeenCalled();
  });

  it("false: a drag still moves an item, and a click on its control is still the control's", () => {
    const onMove = vi.fn();
    render(<List onMove={onMove} keys={false} />);

    pointer('pointerdown', control('a'), { clientX: 20, clientY: 20 });
    pointer('pointermove', window, { clientX: 20, clientY: 100 });
    pointer('pointerup', window, { clientX: 20, clientY: 100 });

    expect(onMove).toHaveBeenCalledExactlyOnceWith('a', 'c');
  });

  it("is on when it is absent and when it is true: the same key moves the item and is the list's", () => {
    const onMove = vi.fn();
    const { rerender } = render(<List onMove={onMove} />);
    expect(press('b', 'ArrowDown').defaultPrevented).toBe(true);
    expect(onMove).toHaveBeenLastCalledWith('b', 'd');

    rerender(<List onMove={onMove} keys />);
    expect(press('c', 'ArrowUp').defaultPrevented).toBe(true);
    expect(onMove).toHaveBeenLastCalledWith('c', 'b');
    expect(onMove).toHaveBeenCalledTimes(2);
  });

  it('is read when the key is pressed: a list that turns its keys off stops taking them', () => {
    const onMove = vi.fn();
    const { rerender } = render(<List onMove={onMove} />);
    rerender(<List onMove={onMove} keys={false} />);
    expect(press('b', 'ArrowDown').defaultPrevented).toBe(false);
    expect(onMove).not.toHaveBeenCalled();
  });
});
