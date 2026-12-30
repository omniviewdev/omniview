import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { bindPlaceDrag } from './placeDrag';
import type { PlaceDrop } from './types';

// A row with two open folders of chips 100 px wide, a folded one, one that an app keeps, and a place in none: One [a b] 0 to 220, Two [c d] 300 to 520, Shut 600 to 700, Kept [k] 800 to 900, x at 1000.
const BOXES: Readonly<Record<string, readonly [number, number]>> = {
  one: [0, 220],
  a: [10, 110],
  b: [114, 214],
  two: [300, 520],
  c: [310, 410],
  d: [414, 514],
  shut: [600, 700],
  kept: [800, 900],
  k: [810, 890],
  x: [1000, 1100],
};
let frames: Array<() => void> = [];
let stop: () => void;
let onDrop: ReturnType<typeof vi.fn<(place: string, to: PlaceDrop) => void>>;

const at = (id: string) => document.getElementById(id)!;
const pointer = (type: string, x: number, y = 15): void => {
  const event = new MouseEvent(type, { bubbles: true, clientX: x, clientY: y, button: 0 });
  Object.assign(event, { pointerId: 1, isPrimary: true, pointerType: 'mouse' });
  (type === 'pointerdown' ? at(pressed) : window).dispatchEvent(event);
};
let pressed = 'a';
const flush = (): void => {
  const due = frames;
  frames = [];
  for (const frame of due) {
    frame();
  }
};
const drag = (id: string, ...xs: readonly number[]): void => {
  pressed = id;
  pointer('pointerdown', BOXES[id][0] + 50);
  for (const x of xs) {
    pointer('pointermove', x);
    flush();
  }
};
const marker = () => document.querySelector<HTMLElement>('[data-shell-part="tabMarker"]');

beforeEach(() => {
  frames = [];
  vi.stubGlobal('requestAnimationFrame', (run: () => void) => frames.push(run));
  vi.stubGlobal('cancelAnimationFrame', () => undefined);
  const chip = (id: string) => `<button id="${id}" data-place-id="${id}">${id}</button>`;
  document.body.innerHTML = `<div data-shell-part="window"><nav id="row">
    <div id="one" data-tray="one">${chip('a')}${chip('b')}</div>
    <div id="two" data-tray="two">${chip('c')}${chip('d')}</div>
    <div id="shut" data-tray="shut" data-folded=""></div>
    <div id="kept">${chip('k')}</div>${chip('x')}</nav></div>`;
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function box(
    this: Element,
  ) {
    const [left, right] = BOXES[this.id] ?? [0, 0];
    return new DOMRect(left, 0, right - left, 30);
  });
  onDrop = vi.fn();
  stop = bindPlaceDrag(at('row'), onDrop);
});
afterEach(() => {
  stop();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('a place that is dragged', () => {
  it.each([
    ['before the first of another folder', 'a', 320, 'two', { place: 'c', side: 'before' }],
    ['between two of another folder', 'a', 420, 'two', { place: 'c', side: 'after' }],
    ['to the end of another folder', 'a', 515, 'two', { place: 'd', side: 'after' }],
    ['to another place in its own folder', 'b', 15, 'one', { place: 'a', side: 'before' }],
    ['out of no folder into one', 'x', 420, 'two', { place: 'c', side: 'after' }],
    ['to the end of a folded one', 'a', 650, 'shut', undefined],
  ] as const)('goes %s', async (_words, id, x, folder, beside) => {
    drag(id, x);
    pointer('pointerup', x);
    // The folder has taken it: the row is drawn again.
    at('row').append(document.createElement('i'));
    await Promise.resolve();
    expect(onDrop.mock.calls).toEqual([
      [id, beside === undefined ? { folder } : { folder, beside }],
    ]);
    expect(
      document.querySelector(
        '[data-shell-part="tabDrag"], [data-drop], [data-dragging], [data-away], [data-yields], [style]',
      ),
    ).toBeNull();
  });

  it.each([
    ['on its own place', 'a', 60],
    ['between the folders', 'a', 260],
    ['in a folder that an app keeps', 'a', 850],
  ])('stays when it is dropped %s, and no line says otherwise', (_words, id, x) => {
    drag(id, 200, x);
    expect(marker()?.hidden).toBe(true);
    pointer('pointerup', x);
    expect(onDrop).not.toHaveBeenCalled();
  });

  it('stays on Escape, and when the window loses the pointer', () => {
    drag('a', 420);
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    pointer('pointerup', 420);
    drag('a', 420);
    window.dispatchEvent(new Event('blur'));
    pointer('pointerup', 420);
    expect(onDrop).not.toHaveBeenCalled();
  });

  it('rides along its own folder, where the others make room, and is a picture of its size held at the same point beyond it', () => {
    drag('a', 120);
    expect([at('a'), at('b')].map((chip) => chip.style.translate)).toEqual(['60px', '-104px']);
    expect(document.querySelector('[data-shell-part="tabGhost"]')).toBeNull();
    pointer('pointermove', 260);
    flush();
    const picture = document.querySelector<HTMLElement>('[data-shell-part="tabGhost"]');
    expect(picture?.style.translate).toBe('210px 0px');
    expect(picture?.style.inlineSize).toBe('100px');
    expect([at('a'), at('b')].map((chip) => chip.style.translate)).toEqual(['', '']);
  });

  it('lights up the folded folder under it, and that alone', () => {
    drag('a', 650);
    expect(at('shut').dataset.drop).toBe('');
    pointer('pointermove', 420);
    flush();
    expect(at('shut').dataset.drop).toBeUndefined();
    expect(marker()?.hidden).toBe(false);
  });

  it('is none for a press that hardly moves', () => {
    drag('a', 63);
    pointer('pointerup', 63);
    expect(onDrop).not.toHaveBeenCalled();
  });

  it('drops nothing where the place it stood beside has gone meanwhile', () => {
    drag('a', 420);
    at('two').remove();
    pointer('pointerup', 420);
    expect(onDrop).not.toHaveBeenCalled();
  });
});
