import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { installPopover, teardown } from './notices/testing';
import { Rail } from './Rail';
import type { ShellRail, ShellRailEntry } from './registration';

// The rail as a person arranges it: the entries that fit, the overflow button's menu, the menu of an entry, the drag and the keys. jsdom lays nothing out, so the column is given the height a window would give it
// (through `clientHeight`, which `Rail` counts once, and a `ResizeObserver` the test fires), and each entry the box it would have. What only an engine can say (the geometry, the paint) is the probe's (probes/rail-probe.mjs).

const ENTRY = 40;
const entry = (id: string, extra: Partial<ShellRailEntry> = {}): ShellRailEntry => ({
  id,
  label: `Entry ${id}`,
  icon: 'box',
  ...extra,
});
const FIVE = ['a', 'b', 'c', 'd', 'e'].map((id) => entry(id));
const railOf = (entries: readonly ShellRailEntry[], extra: Partial<ShellRail> = {}): ShellRail => ({
  label: 'Plugins',
  moreLabel: 'More plugins',
  entries,
  current: 'b',
  ...extra,
});

let columnHeight = 0;
class Observer {
  static readonly live = new Set<Observer>();
  constructor(
    private readonly callback: (
      changes: ReadonlyArray<{ readonly contentRect: { readonly height: number } }>,
    ) => void,
  ) {
    Observer.live.add(this);
  }

  observe(): void {
    // The column is counted when the observer is attached, as a browser would report it.
  }

  unobserve(): void {
    /* what is watched here is never taken back */
  }

  disconnect(): void {
    Observer.live.delete(this);
  }

  fire(height: number): void {
    this.callback([{ contentRect: { height } }]);
  }
}

const resize = (height: number) => {
  columnHeight = height;
  act(() => {
    for (const observer of Observer.live) {
      observer.fire(height);
    }
  });
};

let frames = new Map<number, FrameRequestCallback>();
let issued = 0;
const flush = () => {
  const due = [...frames.values()];
  frames = new Map();
  for (const callback of due) {
    callback(0);
  }
};

beforeAll(installPopover);
afterAll(teardown);
beforeEach(() => {
  columnHeight = 0;
  frames = new Map();
  issued = 0;
  Observer.live.clear();
  vi.stubGlobal('ResizeObserver', Observer);
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    issued += 1;
    frames.set(issued, callback);
    return issued;
  });
  vi.stubGlobal('cancelAnimationFrame', (id: number) => {
    frames.delete(id);
  });
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(function height(
    this: HTMLElement,
  ) {
    return this.getAttribute('data-shell-part') === 'rail' ? columnHeight : 0;
  });
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function box(
    this: HTMLElement,
  ) {
    const id = this.getAttribute('data-ov-sortable-item');
    const index = id === null ? -1 : FIVE.findIndex((one) => one.id === id);
    if (this.getAttribute('data-shell-part') === 'rail') {
      return new DOMRect(5, 40, 40, 800);
    }

    return index < 0 ? new DOMRect() : new DOMRect(5, 40 + index * ENTRY, 40, ENTRY);
  });
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

type Handlers = {
  readonly onSelect?: (id: string) => void;
  readonly onSelectFooter?: (id: string) => void;
  readonly onMove?: (id: string, before: string | undefined) => void;
  readonly onHide?: (id: string, hidden: boolean) => void;
};

const view = (rail: ShellRail, handlers: Handlers = {}) => (
  <MenuHost>
    <Rail
      rail={rail}
      onSelect={handlers.onSelect}
      onSelectFooter={handlers.onSelectFooter}
      onMove={handlers.onMove}
      onHide={handlers.onHide}
    />
  </MenuHost>
);
const mount = (rail: ShellRail, handlers: Handlers = {}) => render(view(rail, handlers));
const group = () => screen.getByRole('group', { name: 'Plugins' });
const names = () =>
  within(group())
    .getAllByRole('button')
    .map((one) => one.getAttribute('aria-label'));
const button = (name: string) => within(group()).getByRole('button', { name });
const menuNames = () =>
  [...screen.getByRole('menu').querySelectorAll('[role^="menuitem"]')].map((one) =>
    one.getAttribute('aria-label'),
  );
const open = (name: string) => {
  fireEvent.click(button(name), { button: 0 });
};

describe('the entries of the rail', () => {
  it('are buttons named for what they stand for, in the order the host gave them, in a named group that is one tab stop', () => {
    mount(railOf(FIVE));
    expect(names()).toEqual(['Entry a', 'Entry b', 'Entry c', 'Entry d', 'Entry e']);
    const stops = within(group())
      .getAllByRole('button')
      .filter((one) => one.getAttribute('tabindex') === '0');
    expect(stops.map((one) => one.getAttribute('aria-label'))).toEqual(['Entry b']);
  });

  it('say which one is shown with aria-current, and which one F6 lands on: that one', () => {
    mount(railOf(FIVE));
    expect(button('Entry b').getAttribute('aria-current')).toBe('true');
    expect(
      within(group())
        .getAllByRole('button')
        .filter((one) => one.hasAttribute('aria-current')),
    ).toHaveLength(1);
    const landing = document.querySelectorAll('[data-shell-part="rail"] [data-shell-focus]');
    expect([...landing].map((one) => one.getAttribute('aria-label'))).toEqual(['Entry b']);
  });

  it('are named in a tip that opens at once, with what is wrong under the name', () => {
    mount(
      railOf([
        entry('a', { label: 'Alpha, did not load', problem: 'The interface could not be read.' }),
        entry('b'),
      ]),
    );
    expect(button('Alpha, did not load').getAttribute('data-ov-tip')).toBe(
      'Alpha, did not load\nThe interface could not be read.',
    );
    expect(button('Alpha, did not load').getAttribute('data-ov-tip-delay')).toBe('0');
  });

  it('choose an entry when it is pressed, and tell nobody of the focus moving', () => {
    const onSelect = vi.fn();
    mount(railOf(FIVE), { onSelect });
    act(() => {
      button('Entry c').focus();
    });
    expect(onSelect).not.toHaveBeenCalled();
    fireEvent.click(button('Entry c'));
    expect(onSelect).toHaveBeenCalledExactlyOnceWith('c');
  });

  it('hold the tab stop and the landing on the first entry when none is current', () => {
    mount(railOf(FIVE, { current: undefined }));
    const landing = document.querySelectorAll('[data-shell-part="rail"] [data-shell-focus]');
    expect([...landing].map((one) => one.getAttribute('aria-label'))).toEqual(['Entry a']);
  });
});

const FOOT = [entry('x', { label: 'Page x', icon: 'key-round' }), entry('y', { label: 'Page y' })];
const footerOf = (entries: readonly ShellRailEntry[] = FOOT, current?: string): ShellRail =>
  railOf(FIVE, { footer: { label: 'Pages', entries, current } });
const foot = () => screen.getByRole('group', { name: 'Pages' });
const footButton = (name: string) => within(foot()).getByRole('button', { name });

describe('the bottom group', () => {
  it('is a group of its own after the entries, named for what the host says, with its entries in the order given and one tab stop', () => {
    mount(footerOf());
    expect(
      within(foot())
        .getAllByRole('button')
        .map((one) => one.getAttribute('aria-label')),
    ).toEqual(['Page x', 'Page y']);
    expect(names()).toEqual(['Entry a', 'Entry b', 'Entry c', 'Entry d', 'Entry e']);
    expect(group().compareDocumentPosition(foot()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(
      within(foot())
        .getAllByRole('button')
        .filter((one) => one.getAttribute('tabindex') === '0'),
    ).toHaveLength(1);
    expect(
      within(group())
        .getAllByRole('button')
        .filter((one) => one.getAttribute('tabindex') === '0')
        .map((one) => one.getAttribute('aria-label')),
    ).toEqual(['Entry b']);
  });

  it('chooses with its own callback, naming the entry among its own: a plugin of the same id is not chosen', () => {
    const onSelect = vi.fn();
    const onSelectFooter = vi.fn();
    mount(railOf([entry('x')], { footer: { label: 'Pages', entries: FOOT, current: undefined } }), {
      onSelect,
      onSelectFooter,
    });
    fireEvent.click(footButton('Page x'));
    expect(onSelectFooter).toHaveBeenCalledExactlyOnceWith('x');
    expect(onSelect).not.toHaveBeenCalled();
  });

  it('says how many things behind a page need a person: a count in the corner of its mark, up to 9+, and in its name and tip, and nothing for a page with none', () => {
    const badged = [
      entry('x', { label: 'Page x', badge: { count: 3, label: '3 need your action' } }),
      entry('y', { label: 'Page y', badge: { count: 12, label: '12 need your action' } }),
      entry('z', { label: 'Page z' }),
    ];
    mount(railOf(FIVE, { footer: { label: 'Pages', entries: badged, current: undefined } }));
    expect(
      within(foot())
        .getAllByRole('button')
        .map((one) => one.getAttribute('aria-label')),
    ).toEqual(['Page x, 3 need your action', 'Page y, 12 need your action', 'Page z']);
    const counts = (name: string) =>
      footButton(name).querySelector('[data-ov-part="rail-count"]')?.textContent;
    expect(counts('Page x, 3 need your action')).toBe('3');
    expect(counts('Page y, 12 need your action')).toBe('9+');
    expect(counts('Page z')).toBeUndefined();
    expect(group().querySelector('[data-ov-part="rail-count"]')).toBeNull();
  });

  it('marks the page on screen with aria-current, and F6 lands on it and on no entry above', () => {
    mount(footerOf(FOOT, 'y'));
    expect(footButton('Page y').getAttribute('aria-current')).toBe('true');
    expect(footButton('Page x').hasAttribute('aria-current')).toBe(false);
    const landing = document.querySelectorAll('[data-shell-part="rail"] [data-shell-focus]');
    expect([...landing].map((one) => one.getAttribute('aria-label'))).toEqual(['Page y']);
  });

  it('leaves the landing on the entries when no page of the group is on screen', () => {
    mount(footerOf(FOOT, undefined));
    const landing = document.querySelectorAll('[data-shell-part="rail"] [data-shell-focus]');
    expect([...landing].map((one) => one.getAttribute('aria-label'))).toEqual(['Entry b']);
  });

  it('moves the focus by the arrows inside the group and does not leave it for the entries', () => {
    mount(footerOf());
    act(() => {
      footButton('Page x').focus();
    });
    fireEvent.keyDown(footButton('Page x'), { key: 'ArrowUp' });
    expect(document.activeElement).toBe(footButton('Page x'));
    fireEvent.keyDown(footButton('Page x'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(footButton('Page y'));
    fireEvent.keyDown(footButton('Page y'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(footButton('Page y'));
  });

  it('is named by a tip that opens at once, with its problem and its badge, as an entry is', () => {
    mount(
      footerOf([
        entry('x', { label: 'Page x', status: 'attention', problem: 'It needs a person.' }),
      ]),
    );
    expect(footButton('Page x').getAttribute('data-ov-tip')).toBe('Page x\nIt needs a person.');
    expect(footButton('Page x').getAttribute('data-ov-tip-delay')).toBe('0');
  });

  it('takes its room before the entries do: they give way to the overflow button, and the group is whole', () => {
    columnHeight = 4 * ENTRY;
    mount(footerOf([FOOT[0]]));
    expect(names()).toEqual(['Entry a', 'Entry b', 'More plugins']);
    expect(within(foot()).getAllByRole('button')).toHaveLength(1);
  });

  it('is not arranged: no menu of its own opens on a cell, and the cells are not draggable', () => {
    mount(footerOf(), { onMove: vi.fn(), onHide: vi.fn() });
    fireEvent.contextMenu(footButton('Page x'), { button: 2, clientX: 20, clientY: 700 });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(
      within(foot())
        .getAllByRole('button')
        .some((one) => one.hasAttribute('data-ov-sortable-item')),
    ).toBe(false);
    // The entries above keep their menu.
    fireEvent.contextMenu(button('Entry b'), { button: 2, clientX: 20, clientY: 80 });
    expect(menuNames()).toContain('Move up');
  });

  it('is not there for a rail that has none, or has none of its entries', () => {
    const { rerender } = mount(railOf(FIVE));
    expect(screen.queryByRole('group', { name: 'Pages' })).toBeNull();
    rerender(view(footerOf([])));
    expect(screen.queryByRole('group', { name: 'Pages' })).toBeNull();
  });
});

describe('the overflow button', () => {
  it('is not there while every entry fits, and the column is counted once, not drawn again for a size that holds the same number', () => {
    mount(railOf(FIVE));
    expect(screen.queryByRole('button', { name: 'More plugins' })).toBeNull();
    resize(ENTRY * 5);
    expect(names()).toHaveLength(5);
    resize(ENTRY * 5 + 30);
    expect(names()).toHaveLength(5);
  });

  it('takes the last cell when entries do not fit, and the menu it opens holds the entries that are not on the rail, in order', () => {
    columnHeight = ENTRY * 3;
    mount(railOf(FIVE));
    expect(names()).toEqual(['Entry a', 'Entry b', 'More plugins']);
    open('More plugins');
    expect(menuNames()).toEqual(['Entry c', 'Entry d', 'Entry e']);
  });

  it('is counted again when the column changes size: a taller window brings entries back, a lower one takes them away', () => {
    columnHeight = ENTRY * 3;
    mount(railOf(FIVE));
    resize(ENTRY * 4);
    expect(names()).toEqual(['Entry a', 'Entry b', 'Entry c', 'More plugins']);
    resize(ENTRY * 5);
    expect(names()).toEqual(['Entry a', 'Entry b', 'Entry c', 'Entry d', 'Entry e']);
    resize(ENTRY * 2);
    expect(names()).toEqual(['Entry a', 'More plugins']);
    resize(ENTRY - 1);
    expect(names()).toEqual(['More plugins']);
  });

  it('is named for what the host says, and for "More" when it says nothing', () => {
    columnHeight = ENTRY * 2;
    const { unmount } = mount(railOf(FIVE));
    expect(screen.getByRole('button', { name: 'More plugins' }).getAttribute('aria-haspopup')).toBe(
      'menu',
    );
    unmount();
    mount(railOf(FIVE, { moreLabel: undefined }));
    expect(screen.getByRole('button', { name: 'More' })).toBeDefined();
  });

  it('is aria-current, and holds the tab stop and the landing, while the entry that is shown is one of the entries in its menu', () => {
    columnHeight = ENTRY * 3;
    mount(railOf(FIVE, { current: 'd' }));
    const more = button('More plugins');
    expect(more.getAttribute('aria-current')).toBe('true');
    expect(more.getAttribute('tabindex')).toBe('0');
    expect([...document.querySelectorAll('[data-shell-part="rail"] [data-shell-focus]')]).toEqual([
      more,
    ]);
    expect(
      within(group())
        .getAllByRole('button')
        .filter((one) => one.hasAttribute('aria-current')),
    ).toHaveLength(1);
  });

  it('chooses an entry that is in its menu', () => {
    const onSelect = vi.fn();
    columnHeight = ENTRY * 3;
    mount(railOf(FIVE), { onSelect });
    open('More plugins');
    fireEvent.click(screen.getByRole('menuitem', { name: 'Entry d' }));
    expect(onSelect).toHaveBeenCalledExactlyOnceWith('d');
  });
});

describe('the entries that were taken off the rail', () => {
  const marked = [
    entry('a'),
    entry('b', { hidden: true }),
    entry('c'),
    entry('d', { hidden: true }),
    entry('e'),
  ];

  it('are not drawn on the rail and are in the menu of the overflow button, which is there although everything fits', () => {
    mount(railOf(marked, { current: 'a' }), { onHide: vi.fn() });
    expect(names()).toEqual(['Entry a', 'Entry c', 'Entry e', 'More plugins']);
    open('More plugins');
    expect(menuNames().slice(0, 2)).toEqual(['Entry b', 'Entry d']);
  });

  it('have a checkbox each in the menu, with every entry of the rail: unchecked, the entry is off the rail, and checking it puts it back', () => {
    const onHide = vi.fn();
    mount(railOf(marked, { current: 'a' }), { onHide });
    open('More plugins');
    const boxes = screen.getAllByRole('menuitemcheckbox');
    expect(
      boxes.map((one) => [one.getAttribute('aria-label'), one.getAttribute('aria-checked')]),
    ).toEqual([
      ['Entry a', 'true'],
      ['Entry b', 'false'],
      ['Entry c', 'true'],
      ['Entry d', 'false'],
      ['Entry e', 'true'],
    ]);
    fireEvent.click(screen.getByRole('menuitemcheckbox', { name: 'Entry b' }));
    expect(onHide).toHaveBeenLastCalledWith('b', false);
  });

  it('do not take the sidebar away: an entry that is shown and is off the rail makes the overflow button the current cell', () => {
    mount(railOf(marked, { current: 'b' }), { onHide: vi.fn() });
    expect(button('More plugins').getAttribute('aria-current')).toBe('true');
  });

  it('are in the menu as choices alone where the rail cannot be arranged: the person has no way to put them back there', () => {
    mount(railOf(marked, { current: 'a' }));
    open('More plugins');
    expect(menuNames()).toEqual(['Entry b', 'Entry d']);
    expect(screen.queryAllByRole('menuitemcheckbox')).toEqual([]);
  });
});

describe('the menu of an entry', () => {
  it('opens with a right click, moves the entry one place among the ones on the rail, and takes it off the rail', () => {
    const onMove = vi.fn();
    const onHide = vi.fn();
    mount(
      railOf([entry('a'), entry('b'), entry('c', { hidden: true }), entry('d')], { current: 'a' }),
      { onMove, onHide },
    );
    fireEvent.contextMenu(button('Entry b'), { button: 2, clientX: 20, clientY: 80 });
    expect(menuNames()).toEqual(['Move up', 'Move down', 'Hide from rail']);
    fireEvent.click(screen.getByRole('menuitem', { name: 'Move down' }));
    // On the rail: a, b, d. b goes before the end, past d; c, which is off the rail, is not counted.
    expect(onMove).toHaveBeenLastCalledWith('b', undefined);

    fireEvent.contextMenu(button('Entry b'), { button: 2, clientX: 20, clientY: 80 });
    fireEvent.click(screen.getByRole('menuitem', { name: 'Move up' }));
    expect(onMove).toHaveBeenLastCalledWith('b', 'a');

    fireEvent.contextMenu(button('Entry b'), { button: 2, clientX: 20, clientY: 80 });
    fireEvent.click(screen.getByRole('menuitem', { name: 'Hide from rail' }));
    expect(onHide).toHaveBeenLastCalledWith('b', true);
  });

  it('says that an entry at an end has no place to move to', () => {
    mount(railOf(FIVE, { current: 'a' }), { onMove: vi.fn(), onHide: vi.fn() });
    fireEvent.contextMenu(button('Entry a'), { button: 2, clientX: 20, clientY: 50 });
    expect(screen.getByRole('menuitem', { name: 'Move up' }).getAttribute('aria-disabled')).toBe(
      'true',
    );
    expect(
      screen.getByRole('menuitem', { name: 'Move down' }).getAttribute('aria-disabled'),
    ).not.toBe('true');
  });

  it('is not there where the rail cannot be arranged: no right click opens anything, and no entry is draggable', () => {
    mount(railOf(FIVE), {});
    const entries = within(group()).getAllByRole('button');
    for (const one of entries) {
      expect(one.hasAttribute('data-ov-menu')).toBe(false);
      expect(one.hasAttribute('data-ov-sortable-item')).toBe(false);
    }

    fireEvent.contextMenu(button('Entry b'), { button: 2 });
    expect(screen.queryByRole('menu')).toBeNull();
  });
});

describe('moving an entry', () => {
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

  const drag = (id: string, y: number) => {
    const from = 40 + FIVE.findIndex((one) => one.id === id) * ENTRY + ENTRY / 2;
    pointer('pointerdown', button(`Entry ${id}`), { clientX: 25, clientY: from });
    pointer('pointermove', window, { clientX: 25, clientY: y });
    pointer('pointerup', window, { clientX: 25, clientY: y });
  };

  it('is a drag of the entry along the column: dropped before the entry the pointer is above, once, and the entry that was released over is not chosen', () => {
    const onMove = vi.fn();
    const onSelect = vi.fn();
    mount(railOf(FIVE), { onMove, onSelect });
    drag('a', 40 + 3 * ENTRY + 5);
    expect(onMove).toHaveBeenCalledExactlyOnceWith('a', 'd');
    fireEvent.click(button('Entry a'));
    expect(onSelect).not.toHaveBeenCalled();
  });

  it('is a drop before the end for a pointer below the last entry, and none for a drop where the entry is', () => {
    const onMove = vi.fn();
    mount(railOf(FIVE), { onMove });
    drag('b', 40 + 5 * ENTRY + 30);
    expect(onMove).toHaveBeenLastCalledWith('b', undefined);
    onMove.mockClear();
    drag('c', 40 + 2 * ENTRY + 10);
    expect(onMove).not.toHaveBeenCalled();
  });

  it('is Alt and the arrows with the focus on an entry: one place, said to a screen reader, and the focus stays on the entry', () => {
    const onMove = vi.fn();
    mount(railOf(FIVE), { onMove });
    act(() => {
      button('Entry c').focus();
    });
    fireEvent.keyDown(button('Entry c'), { key: 'ArrowUp', altKey: true });
    expect(onMove).toHaveBeenLastCalledWith('c', 'b');
    expect(screen.getByRole('status').textContent).toBe('Entry c moved to place 2 of 5');
    fireEvent.keyDown(button('Entry c'), { key: 'ArrowDown', altKey: true });
    expect(onMove).toHaveBeenLastCalledWith('c', 'e');
    expect(screen.getByRole('status').textContent).toBe('Entry c moved to place 4 of 5');
    act(flush);
    expect(document.activeElement).toBe(button('Entry c'));
  });

  it('leaves the arrows without Alt to the group, which moves the focus and moves nothing', () => {
    const onMove = vi.fn();
    mount(railOf(FIVE), { onMove });
    act(() => {
      button('Entry b').focus();
    });
    fireEvent.keyDown(button('Entry b'), { key: 'ArrowDown' });
    expect(onMove).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(button('Entry c'));
  });

  it('counts the place among the entries that are on the rail, not among the ones that were taken off it', () => {
    const onMove = vi.fn();
    mount(
      railOf([entry('a'), entry('b', { hidden: true }), entry('c'), entry('d')], { current: 'a' }),
      { onMove, onHide: vi.fn() },
    );
    act(() => {
      button('Entry a').focus();
    });
    fireEvent.keyDown(button('Entry a'), { key: 'ArrowDown', altKey: true });
    expect(onMove).toHaveBeenLastCalledWith('a', 'd');
    expect(screen.getByRole('status').textContent).toBe('Entry a moved to place 2 of 3');
  });

  it('moves along the whole order, the entries of the overflow menu included: the last cell drawn is moved past the first entry that has no cell, and a drop past the cells goes before it', () => {
    const onMove = vi.fn();
    // Three slots: a and b are drawn, c to e are in the menu.
    columnHeight = ENTRY * 3;
    mount(railOf(FIVE), { onMove });
    act(() => {
      button('Entry b').focus();
    });
    fireEvent.keyDown(button('Entry b'), { key: 'ArrowDown', altKey: true });
    expect(onMove).toHaveBeenLastCalledWith('b', 'd');
    expect(screen.getByRole('status').textContent).toBe('Entry b moved to place 3 of 5');

    drag('a', 40 + 5 * ENTRY);
    expect(onMove).toHaveBeenLastCalledWith('a', 'c');
    expect(screen.getByRole('status').textContent).toBe('Entry a moved to place 2 of 5');
  });

  it('does not move the last cell drawn past its own end by a drop: it is before the first entry of the menu already', () => {
    const onMove = vi.fn();
    columnHeight = ENTRY * 3;
    mount(railOf(FIVE), { onMove });
    drag('b', 40 + 5 * ENTRY);
    expect(onMove).not.toHaveBeenCalled();
  });
});

describe('the menus of the rail while the entries change under them', () => {
  const handlers = { onMove: vi.fn(), onHide: vi.fn() };
  const three = [entry('a'), entry('b'), entry('c')];

  it('keep an open menu for the same entries drawn again, and dismiss it for another order: a Move up that was made for the old order is not made for the new', () => {
    const onMove = vi.fn();
    const { rerender } = mount(railOf(three, { current: 'a' }), { ...handlers, onMove });
    fireEvent.contextMenu(button('Entry c'), { button: 2, clientX: 20, clientY: 120 });
    expect(screen.getByRole('menu')).toBeDefined();

    rerender(
      view(
        railOf(
          three.map((one) => ({ ...one })),
          { current: 'a' },
        ),
        { ...handlers, onMove },
      ),
    );
    expect(screen.getByRole('menu')).toBeDefined();

    // Another window moved the entries: b, a, c. The menu of c was opened on a, b, c, where Move up is before b.
    rerender(
      view(railOf([three[1], three[0], three[2]] as ShellRailEntry[], { current: 'a' }), {
        ...handlers,
        onMove,
      }),
    );
    expect(screen.queryByRole('menu')).toBeNull();

    fireEvent.contextMenu(button('Entry c'), { button: 2, clientX: 20, clientY: 120 });
    fireEvent.click(screen.getByRole('menuitem', { name: 'Move up' }));
    expect(onMove).toHaveBeenCalledExactlyOnceWith('c', 'a');
  });

  it('dismiss the overflow menu when an entry is taken off the rail under it, and keep it when only a badge changed', () => {
    columnHeight = ENTRY * 2;
    const { rerender } = mount(railOf(three, { current: 'a' }), handlers);
    open('More plugins');
    expect(menuNames()).toEqual(['Entry b', 'Entry c', 'Entry a', 'Entry b', 'Entry c']);

    rerender(
      view(
        railOf(
          three.map((one) => ({ ...one, status: 'progress' as const })),
          { current: 'a' },
        ),
        handlers,
      ),
    );
    expect(screen.getByRole('menu')).toBeDefined();

    rerender(
      view(
        railOf([three[0], { ...three[1], hidden: true }, three[2]] as ShellRailEntry[], {
          current: 'a',
        }),
        handlers,
      ),
    );
    expect(screen.queryByRole('menu')).toBeNull();
  });
});

describe('the focus when a cell goes away', () => {
  const outside = () => {
    const one = document.createElement('button');
    one.textContent = 'Outside';
    document.body.append(one);
    return one;
  };

  const active = () =>
    document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.tagName;

  it('goes to the overflow button when the column has no room for the cell that had it any more', () => {
    columnHeight = ENTRY * 5;
    mount(railOf(FIVE));
    act(() => {
      button('Entry e').focus();
    });
    resize(ENTRY * 3);
    expect(names()).toEqual(['Entry a', 'Entry b', 'More plugins']);
    expect(active()).toBe('More plugins');
  });

  it('goes to the cell that stands for the rail when the entry is gone and there is no overflow button', () => {
    const three = [entry('a'), entry('b'), entry('c')];
    const { rerender } = mount(railOf(three, { current: 'a' }));
    act(() => {
      button('Entry c').focus();
    });
    rerender(view(railOf([three[0], three[1]] as ShellRailEntry[], { current: 'a' })));
    expect(active()).toBe('Entry a');
  });

  it('goes to the overflow button when the host took the entry that had it off the rail', () => {
    const three = [entry('a'), entry('b'), entry('c')];
    const handlers = { onHide: vi.fn() };
    const { rerender } = mount(railOf(three, { current: 'a' }), handlers);
    act(() => {
      button('Entry b').focus();
    });
    rerender(
      view(
        railOf([three[0], { ...three[1], hidden: true }, three[2]] as ShellRailEntry[], {
          current: 'a',
        }),
        handlers,
      ),
    );
    expect(active()).toBe('More plugins');
  });

  it('leaves a focus that is not on a cell of the rail where it is', () => {
    columnHeight = ENTRY * 5;
    mount(railOf(FIVE));
    const away = outside();
    act(() => {
      away.focus();
    });
    resize(ENTRY * 3);
    expect(document.activeElement).toBe(away);
    away.remove();
  });

  it('does not take back a focus that had left the cell before it went', () => {
    columnHeight = ENTRY * 5;
    mount(railOf(FIVE));
    act(() => {
      button('Entry e').focus();
    });
    act(() => {
      button('Entry e').blur();
    });
    resize(ENTRY * 3);
    expect(document.activeElement).toBe(document.body);
  });

  it('stays on the cell that is still there when the cells that went were not the one that had it', () => {
    columnHeight = ENTRY * 5;
    mount(railOf(FIVE));
    act(() => {
      button('Entry a').focus();
    });
    resize(ENTRY * 3);
    expect(active()).toBe('Entry a');
  });
});

describe('the rail with nothing to show', () => {
  it('is an empty track that no assistive technology reads, for a rail that is absent or has no entries', () => {
    const { container, rerender } = render(
      <Rail rail={undefined} onSelect={undefined} onMove={undefined} onHide={undefined} />,
    );
    expect(container.querySelector('[data-shell-part="rail"]')?.getAttribute('aria-hidden')).toBe(
      'true',
    );
    rerender(<Rail rail={railOf([])} onSelect={undefined} onMove={undefined} onHide={undefined} />);
    expect(container.querySelector('[data-shell-part="rail"]')?.getAttribute('aria-hidden')).toBe(
      'true',
    );
    expect(screen.queryAllByRole('button')).toEqual([]);
  });

  it('is only the overflow button when the column is too low for an entry', () => {
    columnHeight = ENTRY - 5;
    mount(railOf(FIVE));
    expect(names()).toEqual(['More plugins']);
  });
});
