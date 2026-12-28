import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MenuHost, menuTrigger, useMenu, type MenuItem } from './index';

// A flyout is a menu button that opens beside its trigger, in a column of triggers (a collapsed navigation): WAI-ARIA's menu button keys, with the arrow that points away from the column in place of
// the vertical arrows (those are the column's), and a pointer that opens it by resting on the trigger and closes it by leaving the trigger and the menu, never one the person opened by a click or a key.

const items = (picked: (id: string) => void): readonly MenuItem[] => [
  {
    kind: 'action',
    id: 'items',
    label: 'Items',
    count: 42,
    onSelect: () => {
      picked('items');
    },
  },
  {
    kind: 'action',
    id: 'jobs',
    label: 'Jobs',
    onSelect: () => {
      picked('jobs');
    },
  },
];

function Column({ picked }: { readonly picked: (id: string) => void }) {
  const menu = useMenu((key) => (key === 'workloads' || key === 'network' ? items(picked) : null));
  return (
    <div>
      <button type="button" {...menuTrigger(menu, 'workloads', 'flyout')}>
        Workloads
      </button>
      <button type="button" {...menuTrigger(menu, 'network', 'flyout')}>
        Network
      </button>
    </div>
  );
}

function setup() {
  vi.spyOn(document.documentElement, 'clientWidth', 'get').mockReturnValue(800);
  vi.spyOn(document.documentElement, 'clientHeight', 'get').mockReturnValue(600);
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function measure(
    this: Element,
  ) {
    return this.getAttribute('role') === 'menu'
      ? new DOMRect(48, 0, 200, 120)
      : new DOMRect(0, 0, 40, 40);
  });
  const picked = vi.fn();
  render(
    <MenuHost>
      <Column picked={picked} />
    </MenuHost>,
  );
  return {
    picked,
    workloads: screen.getByRole('button', { name: 'Workloads' }),
    network: screen.getByRole('button', { name: 'Network' }),
  };
}

const over = (target: Element, x = 20, y = 20) =>
  fireEvent.pointerOver(target, { pointerType: 'mouse', clientX: x, clientY: y });
const leave = (target: Element) => fireEvent.pointerLeave(target, { pointerType: 'mouse' });

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('a flyout trigger', () => {
  it('is a menu button: aria-haspopup, and aria-expanded only while its menu is open', () => {
    const { workloads } = setup();
    expect(workloads.getAttribute('aria-haspopup')).toBe('menu');
    expect(workloads.hasAttribute('aria-expanded')).toBe(false);
    fireEvent.click(workloads, { detail: 0 });
    expect(workloads.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByRole('menu', { name: 'Workloads' })).toBeTruthy();
  });

  it('opens with the right arrow on its first item; the left arrow and Escape close it and give the focus back', () => {
    const { workloads } = setup();
    workloads.focus();
    fireEvent.keyDown(workloads, { key: 'ArrowRight' });
    expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: /Items/ }));
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'ArrowLeft' });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(workloads);

    fireEvent.keyDown(workloads, { key: 'ArrowRight' });
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(workloads);
  });

  it('leaves the vertical arrows to its column', () => {
    const { workloads } = setup();
    workloads.focus();
    fireEvent.keyDown(workloads, { key: 'ArrowDown' });
    fireEvent.keyDown(workloads, { key: 'ArrowUp' });
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('runs the chosen item after the menu closed and gave the focus back', () => {
    const { workloads, picked } = setup();
    workloads.focus();
    fireEvent.keyDown(workloads, { key: 'ArrowRight' });
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Enter' });
    expect(picked).toHaveBeenCalledWith('items');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(workloads);
  });
});

describe('a flyout and the pointer', () => {
  it('opens when the pointer rests on the trigger for the hover delay, and leaves the focus where it was', () => {
    vi.useFakeTimers();
    const { workloads } = setup();
    over(workloads);
    act(() => {
      vi.advanceTimersByTime(249);
    });
    expect(screen.queryByRole('menu')).toBeNull();
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(screen.getByRole('menu', { name: 'Workloads' })).toBeTruthy();
    expect(document.activeElement).toBe(document.body);
  });

  it('closes after the pointer left the trigger for the close delay, unless the pointer reaches the menu first', () => {
    vi.useFakeTimers();
    const { workloads } = setup();
    over(workloads);
    act(() => {
      vi.advanceTimersByTime(250);
    });
    leave(workloads);
    fireEvent.pointerMove(screen.getByRole('menu'), {
      pointerType: 'mouse',
      clientX: 60,
      clientY: 20,
    });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByRole('menu')).toBeTruthy();

    fireEvent.pointerLeave(screen.getByRole('menu'), { pointerType: 'mouse' });
    act(() => {
      vi.advanceTimersByTime(299);
    });
    expect(screen.getByRole('menu')).toBeTruthy();
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('switches at once to another trigger the pointer moves to straight, and waits while the pointer heads for the open menu', () => {
    vi.useFakeTimers();
    const { workloads, network } = setup();
    over(workloads, 20, 20);
    act(() => {
      vi.advanceTimersByTime(250);
    });
    // Down the column: no move toward the menu, so the other trigger's menu opens at once.
    over(network, 20, 60);
    expect(screen.getByRole('menu', { name: 'Network' })).toBeTruthy();

    // Toward the menu's near edge (x 48, y 0 to 120), across the other trigger: the open menu stays for the delay.
    fireEvent.pointerMove(network, { pointerType: 'mouse', clientX: 10, clientY: 60 });
    over(workloads, 30, 50);
    expect(screen.getByRole('menu', { name: 'Network' })).toBeTruthy();
    fireEvent.pointerMove(screen.getByRole('menu'), {
      pointerType: 'mouse',
      clientX: 60,
      clientY: 50,
    });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByRole('menu', { name: 'Network' })).toBeTruthy();
  });

  it('keeps a menu the pointer opened once its trigger is clicked, and never closes one opened by a click', () => {
    vi.useFakeTimers();
    const { workloads } = setup();
    over(workloads);
    act(() => {
      vi.advanceTimersByTime(250);
    });
    fireEvent.click(workloads, { detail: 1 });
    leave(workloads);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByRole('menu', { name: 'Workloads' })).toBeTruthy();
    expect(screen.getByRole('menu').contains(document.activeElement)).toBe(true);
  });

  it('gives the focus back where it was when a menu the pointer opened closes or switches under a focused row', () => {
    vi.useFakeTimers();
    const { workloads, network } = setup();
    const outside = document.body.appendChild(document.createElement('input'));
    const rest = () => {
      over(workloads);
      act(() => {
        vi.advanceTimersByTime(250);
      });
      fireEvent.pointerMove(screen.getByRole('menuitem', { name: /Items/ }), {
        pointerType: 'mouse',
        clientX: 60,
        clientY: 20,
      });
      expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: /Items/ }));
    };

    outside.focus();
    rest();
    fireEvent.pointerLeave(screen.getByRole('menu'), { pointerType: 'mouse' });
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.activeElement).toBe(outside);

    leave(workloads);
    rest();
    over(network, 20, 60);
    expect(screen.getByRole('menu', { name: 'Network' })).toBeTruthy();
    expect(document.activeElement).toBe(outside);
    outside.remove();
  });

  it('keeps a menu the pointer opened once a key is used in it', () => {
    vi.useFakeTimers();
    const { workloads } = setup();
    over(workloads);
    act(() => {
      vi.advanceTimersByTime(250);
    });
    fireEvent.pointerMove(screen.getByRole('menuitem', { name: /Items/ }), {
      pointerType: 'mouse',
      clientX: 60,
      clientY: 20,
    });
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'ArrowDown' });
    fireEvent.pointerLeave(screen.getByRole('menu'), { pointerType: 'mouse' });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByRole('menu', { name: 'Workloads' })).toBeTruthy();
  });

  it('closes a menu the pointer opened on Escape wherever the focus is, and takes the key from the page', () => {
    vi.useFakeTimers();
    const taken = vi.fn();
    const route = (event: KeyboardEvent) => {
      taken(event.defaultPrevented);
    };

    // A page's route that listens on the document before the menu host does.
    document.addEventListener('keydown', route);
    const { workloads } = setup();
    const outside = document.body.appendChild(document.createElement('input'));
    outside.focus();
    over(workloads);
    act(() => {
      vi.advanceTimersByTime(250);
    });
    fireEvent.keyDown(outside, { key: 'Escape' });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(taken).toHaveBeenLastCalledWith(true);
    expect(document.activeElement).toBe(outside);
    document.removeEventListener('keydown', route);
    outside.remove();
  });

  it('does not open again under a pointer that has not left the trigger whose menu just closed', () => {
    vi.useFakeTimers();
    const { workloads } = setup();
    over(workloads);
    act(() => {
      vi.advanceTimersByTime(250);
    });
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
    expect(screen.queryByRole('menu')).toBeNull();
    fireEvent.pointerMove(workloads, { pointerType: 'mouse', clientX: 21, clientY: 21 });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.queryByRole('menu')).toBeNull();

    leave(workloads);
    over(workloads);
    act(() => {
      vi.advanceTimersByTime(250);
    });
    expect(screen.getByRole('menu', { name: 'Workloads' })).toBeTruthy();
  });

  it('never opens by a touch', () => {
    vi.useFakeTimers();
    const { workloads } = setup();
    fireEvent.pointerOver(workloads, { pointerType: 'touch', clientX: 20, clientY: 20 });
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.queryByRole('menu')).toBeNull();
  });
});
