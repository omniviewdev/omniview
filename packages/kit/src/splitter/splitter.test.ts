// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createSplitter, type PointerLike } from './splitter';

// A separator that divides one length between two regions (a stack of panes), whose drag writes something else than one element's own size. What the engine does for one region is tested on the shell's two uses of it
// (ui-next/shell/splitter.test.ts).

let queue: Array<() => void> = [];

beforeEach(() => {
  queue = [];
  vi.stubGlobal('requestAnimationFrame', (run: () => void) => queue.push(run));
  vi.stubGlobal('cancelAnimationFrame', () => {
    queue = [];
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

/** Two regions of 500 px together, the one before the separator at 200; each may take 88 at least and closes under 59. */
function setup() {
  const element = document.createElement('div');
  const said: Array<number | string | null> = [];
  const splitter = createSplitter({
    axis: 'y',
    grow: 1,
    target: () => element,
    apply: (size) => said.push(size),
    model: {
      measure: () => ({ size: 200, min: 88, max: 412 }),
      collapses: (raw) => raw < 59,
      collapsedSize: 0,
      other: {
        collapses: (raw) => 500 - raw < 59,
        size: () => 500,
        collapse: () => said.push('other') > 0,
      },
      commit: (change) => said.push('size' in change ? `size ${String(change.size)}` : 'this') < 0,
      key: () => false,
      reset: () => undefined,
    },
  });
  const at = (clientY: number) => ({ pointerId: 1, clientX: 0, clientY });
  const press = (): void => {
    const event: PointerLike = {
      ...at(0),
      button: 0,
      isPrimary: true,
      preventDefault: () => undefined,
      currentTarget: { focus: () => undefined, toggleAttribute: () => undefined },
    };
    splitter.pointerDown(event);
  };

  const move = (clientY: number): void => {
    splitter.pointerMove(at(clientY));
    for (const run of queue.splice(0)) {
      run();
    }
  };

  return {
    element,
    said,
    splitter,
    press,
    move,
    release: (clientY: number) => {
      splitter.pointerUp(at(clientY));
    },
  };
}

describe('a separator between two regions', () => {
  it("draws through `apply` and never writes the element's own size", () => {
    const { element, said, press, move, release } = setup();
    press();
    move(50);
    expect(said).toEqual([250]);
    release(50);
    expect(said).toEqual([250, 'size 250', null]);
    expect(element.getAttribute('style')).toBeNull();
  });

  it('closes the region after it as it closes the one before it, and says which', () => {
    const after = setup();
    after.press();
    after.move(260);
    expect(after.said).toEqual([500]);
    after.release(260);
    expect(after.said).toEqual([500, 'other']);

    const before = setup();
    before.press();
    before.move(-160);
    before.release(-160);
    expect(before.said).toEqual([0, 'this', null]);
  });

  it('brings the region after it back only past the band', () => {
    const { said, press, move } = setup();
    press();
    move(260);
    move(236);
    expect(said).toEqual([500]);
    move(230);
    expect(said).toEqual([500, 412]);
  });

  it('gives the size back through `apply` on Escape', () => {
    const { said, press, move } = setup();
    press();
    move(50);
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    expect(said).toEqual([250, null]);
  });
});
