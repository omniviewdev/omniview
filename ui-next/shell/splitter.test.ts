import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { boot, tool } from './core/panel/testing';
import { panelSplitterModel } from './panel/useSplitter';
import {
  createSplitter,
  type KeyLike,
  type PointerLike,
  type SplitterAxis,
} from '@omniviewdev/kit/splitter';
import { sidebarSplitterModel } from './useSidebarSplitter';

// The splitter's cost is its point (docs/ui-next/optimisations.md HLT-34, HLT-35): a drag writes ONE style, the region element's own size along its axis, ONCE per frame, reads nothing per frame,
// never touches the document root, and commits the model once, on release. The tests run it without React, with a frame queue of their own, on both of its uses: the panel's top edge (`y`, Up grows)
// and the sidebar's inline end (`x`, Right grows, and a collapsed column of icons below the collapse line).

const VIEWPORT = 900;
// The panel's default for a window 900 px high: `min(400, max(240, 30%))`; the limits: 120 at least, the window minus 312 at most.
const DEFAULT = 270;
const MIN = 120;
const MAX = VIEWPORT - 312;

const WIDTH = 1440;
// The sidebar's default, and its limits in a window 1,440 px wide: 180 at least, min(480, 40%) at most.
const SIDEBAR = 244;
const SIDEBAR_MIN = 180;
const SIDEBAR_MAX = 480;

let queue: Array<{ readonly id: number; readonly run: () => void }> = [];
let ids = 0;

beforeEach(() => {
  queue = [];
  ids = 0;
  vi.stubGlobal('requestAnimationFrame', (run: () => void) => {
    ids += 1;
    queue.push({ id: ids, run });
    return ids;
  });

  vi.stubGlobal('cancelAnimationFrame', (id: number) => {
    queue = queue.filter((one) => one.id !== id);
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.replaceChildren();
});

/** One frame: every callback asked for since the last one runs. */
function frame(): void {
  const due = queue;
  queue = [];
  for (const one of due) {
    one.run();
  }
}

/** A region in a shell window, whose own size along the axis records its writes in order: the cost to count (an empty string is the size given back to the stylesheet). */
function region(axis: SplitterAxis) {
  const shell = document.createElement('div');
  shell.dataset.shellPart = 'window';
  const element = document.createElement('section');
  shell.append(element);
  document.body.append(shell);
  const writes: string[] = [];
  let current = '';
  Object.defineProperty(element.style, axis === 'y' ? 'blockSize' : 'inlineSize', {
    configurable: true,
    get: () => current,
    set: (value: string) => {
      current = value;
      writes.push(value);
    },
  });
  return { shell, element, writes };
}

function setup() {
  const h = boot({ hostTools: [tool('logs', 'Logs', 20)] });
  h.store.show({ tool: 'logs' });
  const { shell, element, writes } = region('y');
  const splitter = createSplitter({
    axis: 'y',
    grow: -1,
    target: () => element,
    model: panelSplitterModel(h.store, () => VIEWPORT),
  });
  const commits = { count: 0 };
  h.store.subscribe(() => {
    commits.count += 1;
  });

  return { h, shell, element, writes, splitter, commits };
}

function sidebarSetup() {
  const h = boot();
  const { shell, element, writes } = region('x');
  const splitter = createSplitter({
    axis: 'x',
    grow: 1,
    target: () => element,
    model: sidebarSplitterModel(h.store, () => WIDTH),
  });
  const commits = { count: 0 };
  h.store.subscribe(() => {
    commits.count += 1;
  });

  return { h, shell, element, writes, splitter, commits };
}

/** The separator the presses are on. */
const separator = document.createElement('div');

type Press = PointerLike & { readonly cancelled: () => boolean; readonly focused: () => unknown[] };
const press = (clientX: number, clientY: number, extra: Partial<PointerLike> = {}): Press => {
  let cancelled = false;
  const focused: unknown[] = [];
  return {
    button: 0,
    isPrimary: true,
    pointerId: 1,
    clientX,
    clientY,
    preventDefault: () => (cancelled = true),
    currentTarget: {
      focus: (options) => focused.push(options),
      toggleAttribute: (name, force) => separator.toggleAttribute(name, force),
    },
    ...extra,
    cancelled: () => cancelled,
    focused: () => focused,
  };
};

/** A press on the panel's handle, at a height. */
const down = (clientY: number, extra: Partial<PointerLike> = {}): Press => press(0, clientY, extra);
/** A move of the pointer on the panel's handle, at a height. */
const toY = (clientY: number, pointerId = 1) => ({ pointerId, clientX: 0, clientY });
/** A move of the pointer on the sidebar's separator, at an inline position. */
const toX = (clientX: number, pointerId = 1) => ({ pointerId, clientX, clientY: 0 });

const key = (
  name: string,
  extra: Partial<KeyLike> = {},
): KeyLike & { readonly prevented: () => boolean } => {
  let prevented = false;
  return {
    key: name,
    shiftKey: false,
    altKey: false,
    ctrlKey: false,
    metaKey: false,
    preventDefault: () => (prevented = true),
    prevented: () => prevented,
    ...extra,
  };
};

describe('a drag in a window that changes height (CodeRabbit, splitter.ts:116)', () => {
  it('commits a size within the limits of the window it is released in', () => {
    const { h, element } = setup();
    h.store.resize({ size: 400 });
    let viewport = VIEWPORT;
    const splitter = createSplitter({
      axis: 'y',
      grow: -1,
      target: () => element,
      model: panelSplitterModel(h.store, () => viewport),
    });
    splitter.pointerDown(down(500));
    viewport = 800;
    splitter.pointerMove(toY(350));
    frame();
    splitter.pointerUp(toY(350));
    // 400 and 150 px up is 550, and a window 800 px high allows 800 - 312 = 488.
    expect(h.store.getSnapshot().height).toBe(488);
  });
});

describe('a drag', () => {
  it('writes one style per frame however many moves come in it, and nothing before the frame', () => {
    const { splitter, writes, commits } = setup();
    splitter.pointerDown(down(500));
    splitter.pointerMove(toY(480));
    splitter.pointerMove(toY(460));
    splitter.pointerMove(toY(440));
    expect(writes).toEqual([]);
    expect(queue).toHaveLength(1);
    frame();
    // The handle is the panel's top edge: the pointer moved up by 60 px, so the panel is 60 px taller.
    expect(writes).toEqual([`${String(DEFAULT + 60)}px`]);
    splitter.pointerMove(toY(400));
    frame();
    expect(writes).toEqual([`${String(DEFAULT + 60)}px`, `${String(DEFAULT + 100)}px`]);
    expect(commits.count).toBe(0);
  });

  it('writes nothing in a frame where the size did not change, and clamps to the limits', () => {
    const { splitter, writes } = setup();
    splitter.pointerDown(down(500));
    splitter.pointerMove(toY(0));
    frame();
    splitter.pointerMove(toY(-200));
    frame();
    splitter.pointerMove(toY(900));
    frame();
    expect(writes).toEqual([`${String(MAX)}px`, `${String(MIN)}px`]);
  });

  it('marks the shell window while it runs and never touches the document root', () => {
    const { splitter, shell } = setup();
    const root = document.documentElement;
    const before = root.getAttribute('style');
    splitter.pointerDown(down(500));
    expect(shell.dataset.resizing).toBe('y');
    expect(separator.hasAttribute('data-dragging')).toBe(true);
    splitter.pointerMove(toY(450));
    frame();
    expect(root.hasAttribute('data-resizing')).toBe(false);
    expect(root.getAttribute('style')).toBe(before);
    splitter.pointerUp(toY(450));
    expect(shell.hasAttribute('data-resizing')).toBe(false);
    expect(separator.hasAttribute('data-dragging')).toBe(false);
    expect(root.getAttribute('style')).toBe(before);
  });

  it('commits the model once, on release, and nothing while it moves', () => {
    const { h, splitter, commits } = setup();
    splitter.pointerDown(down(500));
    for (let at = 490; at >= 440; at -= 10) {
      splitter.pointerMove(toY(at));
      frame();
    }

    expect(commits.count).toBe(0);
    splitter.pointerUp(toY(440));
    expect(commits.count).toBe(1);
    expect(h.snapshot().height).toBe(DEFAULT + 60);
  });

  it('is put back as it was by Escape, and by a cancelled pointer: no commit, the size given back', () => {
    const { h, splitter, shell, writes, commits } = setup();
    splitter.pointerDown(down(500));
    splitter.pointerMove(toY(430));
    frame();
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    expect(splitter.dragging()).toBe(false);
    expect(writes.at(-1)).toBe('');
    expect(shell.hasAttribute('data-resizing')).toBe(false);
    expect(commits.count).toBe(0);
    expect(h.snapshot().height).toBeNull();

    splitter.pointerDown(down(500));
    splitter.pointerMove(toY(430));
    frame();
    splitter.cancel();
    expect(splitter.dragging()).toBe(false);
    expect(writes.at(-1)).toBe('');
    expect(commits.count).toBe(0);
  });

  it('released below the collapse line hides the panel and keeps the height it had', () => {
    const { h, splitter } = setup();
    splitter.pointerDown(down(500));
    splitter.pointerMove(toY(800));
    frame();
    splitter.pointerUp(toY(800));
    expect(h.snapshot().open).toBe(false);
    expect(h.snapshot().height).toBeNull();
  });

  it("ignores a secondary button, a non-primary pointer, another pointer's moves, and a second start", () => {
    const { splitter, writes } = setup();
    splitter.pointerDown(down(500, { button: 2 }));
    splitter.pointerDown(down(500, { isPrimary: false }));
    expect(splitter.dragging()).toBe(false);
    splitter.pointerDown(down(500));
    splitter.pointerDown(down(100, { pointerId: 2 }));
    splitter.pointerMove(toY(0, 2));
    frame();
    expect(writes).toEqual([]);
    splitter.pointerUp(toY(0, 2));
    expect(splitter.dragging()).toBe(true);
    splitter.dispose();
    expect(splitter.dragging()).toBe(false);
  });

  it('cancels an accepted press and focuses the handle by hand, so the first move selects no text; a press it rejects is left alone', () => {
    const { splitter } = setup();
    const accepted = down(500);
    splitter.pointerDown(accepted);
    expect(accepted.cancelled()).toBe(true);
    expect(accepted.focused()).toEqual([{ preventScroll: true }]);
    splitter.dispose();

    for (const extra of [{ button: 2 }, { isPrimary: false }]) {
      const rejected = down(500, extra);
      splitter.pointerDown(rejected);
      expect(rejected.cancelled()).toBe(false);
      expect(rejected.focused()).toEqual([]);
    }
  });

  it('a release with no movement commits nothing', () => {
    const { splitter, commits } = setup();
    splitter.pointerDown(down(500));
    splitter.pointerUp(toY(500));
    expect(commits.count).toBe(0);
  });
});

describe('the keys', () => {
  it('Up grows the panel by 16 px and Down shrinks it (the handle is its top edge), 64 with Shift', () => {
    const { h, splitter } = setup();
    const up = key('ArrowUp');
    splitter.key(up);
    expect(up.prevented()).toBe(true);
    expect(h.snapshot().height).toBe(DEFAULT + 16);
    splitter.key(key('ArrowDown', { shiftKey: true }));
    expect(h.snapshot().height).toBe(DEFAULT + 16 - 64);
  });

  it('Home goes to the minimum, End to the maximum, Enter back to the default', () => {
    const { h, splitter } = setup();
    splitter.key(key('Home'));
    expect(h.snapshot().height).toBe(MIN);
    splitter.key(key('End'));
    expect(h.snapshot().height).toBe(MAX);
    splitter.key(key('Enter'));
    expect(h.snapshot().height).toBeNull();
  });

  it('leaves a key it does not own, a chord with a modifier, and any key during a drag, alone', () => {
    const { h, splitter } = setup();
    const other = key('a');
    splitter.key(other);
    splitter.key(key('ArrowUp', { ctrlKey: true }));
    splitter.key(key('ArrowUp', { metaKey: true }));
    splitter.key(key('ArrowUp', { altKey: true }));
    expect(other.prevented()).toBe(false);
    expect(h.snapshot().height).toBeNull();
    splitter.pointerDown(down(500));
    splitter.key(key('ArrowUp'));
    expect(h.snapshot().height).toBeNull();
  });

  it('a double click (reset) goes back to the default', () => {
    const { h, splitter } = setup();
    splitter.key(key('ArrowUp'));
    expect(h.snapshot().height).toBe(DEFAULT + 16);
    splitter.reset();
    expect(h.snapshot().height).toBeNull();
  });
});

describe('giving the size back', () => {
  it('release removes the inline size unless a drag is running', () => {
    const { splitter, writes } = setup();
    splitter.release();
    expect(writes).toEqual(['']);
    splitter.pointerDown(down(500));
    splitter.pointerMove(toY(450));
    frame();
    splitter.release();
    expect(writes).toEqual(['', `${String(DEFAULT + 50)}px`]);
  });
});

describe("the sidebar's separator (axis x)", () => {
  it("writes the sidebar's own inline size once a frame, moving right grows it, marks the window x, and commits once on release", () => {
    const { h, shell, splitter, writes, commits } = sidebarSetup();
    splitter.pointerDown(press(300, 10));
    expect(shell.dataset.resizing).toBe('x');
    splitter.pointerMove(toX(320));
    splitter.pointerMove(toX(340));
    expect(writes).toEqual([]);
    frame();
    expect(writes).toEqual([`${String(SIDEBAR + 40)}px`]);
    expect(commits.count).toBe(0);
    splitter.pointerUp(toX(340));
    expect(commits.count).toBe(1);
    expect(h.snapshot().sidebar).toEqual({ width: SIDEBAR + 40, collapsed: false });
    expect(shell.hasAttribute('data-resizing')).toBe(false);
  });

  it('clamps to 180 px and to min(480, 40% of the window)', () => {
    const { splitter, writes } = sidebarSetup();
    splitter.pointerDown(press(300, 0));
    splitter.pointerMove(toX(1300));
    frame();
    splitter.pointerMove(toX(220));
    frame();
    expect(writes).toEqual([`${String(SIDEBAR_MAX)}px`, `${String(SIDEBAR_MIN)}px`]);
  });

  it('snaps to the 40 px column below the collapse line as the drag goes, and collapses it on release, keeping its width', () => {
    const { h, splitter, writes } = sidebarSetup();
    h.store.resizeSidebar({ size: 300 });
    splitter.pointerDown(press(300, 0));
    // 300 - 190 = 110, below two thirds of 180.
    splitter.pointerMove(toX(110));
    frame();
    expect(writes).toEqual(['40px']);
    splitter.pointerUp(toX(110));
    expect(h.snapshot().sidebar).toEqual({ width: 300, collapsed: true });
  });

  it('dragged out of the column, stays the column until the collapse line and the minimum after it, and expands on release', () => {
    const { h, splitter, writes } = sidebarSetup();
    h.store.toggleSidebar();
    splitter.pointerDown(press(40, 0));
    splitter.pointerMove(toX(100));
    frame();
    // From 40 px, still below 120: the column, which is what is drawn already, so nothing is written.
    expect(writes).toEqual([]);
    splitter.pointerMove(toX(130));
    frame();
    expect(writes).toEqual([`${String(SIDEBAR_MIN)}px`]);
    splitter.pointerUp(toX(130));
    expect(h.snapshot().sidebar).toEqual({ width: SIDEBAR_MIN, collapsed: false });
  });

  it('a collapsed sidebar dragged but released still below the line stays collapsed and gives the size back', () => {
    const { h, splitter, writes, commits } = sidebarSetup();
    h.store.toggleSidebar();
    const before = commits.count;
    splitter.pointerDown(press(40, 0));
    splitter.pointerMove(toX(100));
    frame();
    splitter.pointerUp(toX(100));
    expect(commits.count).toBe(before);
    expect(h.snapshot().sidebar.collapsed).toBe(true);
    expect(writes.at(-1)).toBe('');
  });

  it('Right grows it by 16 and Left shrinks it, Home and End go to the limits, Enter and a double click reset to 244', () => {
    const { h, splitter } = sidebarSetup();
    splitter.key(key('ArrowRight'));
    expect(h.snapshot().sidebar.width).toBe(SIDEBAR + 16);
    splitter.key(key('ArrowLeft', { shiftKey: true }));
    expect(h.snapshot().sidebar.width).toBe(SIDEBAR + 16 - 64);
    splitter.key(key('Home'));
    expect(h.snapshot().sidebar.width).toBe(SIDEBAR_MIN);
    splitter.key(key('End'));
    expect(h.snapshot().sidebar.width).toBe(SIDEBAR_MAX);
    splitter.key(key('Enter'));
    expect(h.snapshot().sidebar).toEqual({ width: null, collapsed: false });
    splitter.key(key('ArrowRight'));
    splitter.reset();
    expect(h.snapshot().sidebar).toEqual({ width: null, collapsed: false });
  });

  it('no key collapses it; on a collapsed separator Right expands it at its width, End at the most, Enter at the default, and Left does nothing', () => {
    const { h, splitter } = sidebarSetup();
    splitter.key(key('Home'));
    splitter.key(key('ArrowLeft'));
    expect(h.snapshot().sidebar).toEqual({ width: SIDEBAR_MIN, collapsed: false });

    h.store.toggleSidebar();
    const left = key('ArrowLeft');
    splitter.key(left);
    expect(left.prevented()).toBe(false);
    expect(h.snapshot().sidebar.collapsed).toBe(true);
    splitter.key(key('ArrowRight'));
    expect(h.snapshot().sidebar).toEqual({ width: SIDEBAR_MIN, collapsed: false });

    h.store.toggleSidebar();
    splitter.key(key('End'));
    expect(h.snapshot().sidebar).toEqual({ width: SIDEBAR_MAX, collapsed: false });

    h.store.toggleSidebar();
    splitter.key(key('Enter'));
    expect(h.snapshot().sidebar).toEqual({ width: null, collapsed: false });
  });
});

describe('telling the form a drag draws (onPreview)', () => {
  function previewSetup(collapsed = false) {
    const h = boot();
    if (collapsed) {
      h.store.toggleSidebar();
    }

    const { element, writes } = region('x');
    const told: Array<boolean | null> = [];
    const splitter = createSplitter({
      axis: 'x',
      grow: 1,
      target: () => element,
      model: sidebarSplitterModel(h.store, () => WIDTH),
      onPreview: (form) => told.push(form),
    });
    /** A move to this raw width (the press is on the separator at the sidebar's end), and its frame. */
    const start = collapsed ? 40 : SIDEBAR;
    splitter.pointerDown(press(start, 0));
    const to = (raw: number) => {
      splitter.pointerMove(toX(raw));
      frame();
    };

    return { h, splitter, told, to, writes };
  }

  it('is told once a crossing, in each direction, and never for a move on one side', () => {
    const { told, to } = previewSetup();
    to(200);
    expect(told).toEqual([]);
    to(110);
    to(90);
    expect(told).toEqual([true]);
    to(200);
    to(300);
    expect(told).toEqual([true, false]);
  });

  it('comes back above the line only past a band, so a pointer resting on it swaps nothing', () => {
    const { h, splitter, told, to } = previewSetup();
    to(119);
    to(120);
    to(119);
    to(127);
    expect(told).toEqual([true]);
    splitter.pointerUp(toX(127));
    expect(h.snapshot().sidebar.collapsed).toBe(true);
    // A release that commits leaves the form until the owner has drawn the model and calls `release`.
    expect(told).toEqual([true]);
    splitter.release();
    expect(told).toEqual([true, null]);
  });

  it('is told null by Escape, and by a release that changes nothing', () => {
    const cancelled = previewSetup();
    cancelled.to(110);
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    expect(cancelled.told).toEqual([true, null]);

    const unchanged = previewSetup(true);
    unchanged.to(200);
    unchanged.to(100);
    unchanged.splitter.pointerUp(toX(100));
    expect(unchanged.told).toEqual([false, true, null]);
  });

  it('is not told anything by a drag that never crosses, or by a region nothing collapses', () => {
    const { splitter, told } = previewSetup();
    splitter.cancel();
    expect(told).toEqual([]);

    const { element } = region('x');
    const onPreview = vi.fn();
    const fixed = createSplitter({
      axis: 'x',
      grow: 1,
      target: () => element,
      model: {
        measure: () => ({ size: 200, min: 100, max: 300 }),
        commit: () => false,
        key: () => false,
        reset: vi.fn(),
      },
      onPreview,
    });
    fixed.pointerDown(press(200, 0));
    fixed.pointerMove(toX(0));
    frame();
    fixed.pointerUp(toX(0));
    expect(onPreview).not.toHaveBeenCalled();
  });
});

describe('where a release after a crossing lands', () => {
  const release = (...raws: number[]) => {
    const { h, splitter } = sidebarSetup();
    splitter.pointerDown(press(SIDEBAR, 0));
    for (const raw of raws) {
      splitter.pointerMove(toX(raw));
      frame();
    }

    splitter.pointerUp(toX(raws.at(-1)!));
    return h.snapshot().sidebar;
  };

  it('stays collapsed at 127 and expands at 128 once below the line', () => {
    expect(release(100, 127).collapsed).toBe(true);
    expect(release(100, 128)).toEqual({ width: SIDEBAR_MIN, collapsed: false });
  });

  it('stays expanded at 120 when it was never below', () => {
    expect(release(120)).toEqual({ width: SIDEBAR_MIN, collapsed: false });
  });

  it('has no band on the panel: back above its line by less than one, it stays open', () => {
    const { h, splitter } = setup();
    splitter.pointerDown(down(500));
    // The raw height is 270 less the pointer's travel; the panel's line is 80.
    splitter.pointerMove(toY(700));
    frame();
    splitter.pointerMove(toY(688));
    frame();
    splitter.pointerUp(toY(688));
    expect(h.snapshot()).toMatchObject({ open: true, height: MIN });
  });

  it('is told each of three crossings, before the frame writes its size; Escape from a collapsed start drops the form', () => {
    const h = boot();
    h.store.toggleSidebar();
    const { element, writes } = region('x');
    const told: Array<readonly [boolean | null, number]> = [];
    const splitter = createSplitter({
      axis: 'x',
      grow: 1,
      target: () => element,
      model: sidebarSplitterModel(h.store, () => WIDTH),
      onPreview: (form) => told.push([form, writes.length]),
    });
    splitter.pointerDown(press(40, 0));
    for (const raw of [200, 100, 200]) {
      splitter.pointerMove(toX(raw));
      frame();
    }

    expect(told).toEqual([
      [false, 0],
      [true, 1],
      [false, 2],
    ]);
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    expect(told.at(-1)?.[0]).toBeNull();
    expect(h.snapshot().sidebar.collapsed).toBe(true);
    expect(writes.at(-1)).toBe('');
  });
});
