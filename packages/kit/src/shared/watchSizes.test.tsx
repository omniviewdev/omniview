import { afterEach, expect, it, vi } from 'vitest';
import { watchSizes } from './useMeasure';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// An element that is watched while a draw resizes it is one the browser cannot tell in that frame: the page error "ResizeObserver loop completed with undelivered notifications".
it('watches nothing while it is drawn for a new size, and all of it again from the next frame', () => {
  const watched = new Set<Element>();
  let tell = () => undefined as void;
  vi.stubGlobal('ResizeObserver', function stub(callback: () => void) {
    tell = callback;
    return {
      observe: (element: Element) => watched.add(element),
      disconnect: () => {
        watched.clear();
      },
    };
  });
  const frames: FrameRequestCallback[] = [];
  vi.stubGlobal('requestAnimationFrame', (each: FrameRequestCallback) => frames.push(each));
  vi.stubGlobal('cancelAnimationFrame', () => {
    frames.length = 0;
  });
  const next = () => {
    for (const each of frames.splice(0)) {
      each(0);
    }
  };

  const element = document.createElement('div');
  let width = 100;
  vi.spyOn(element, 'getBoundingClientRect').mockImplementation(() => new DOMRect(0, 0, width, 10));
  const read = vi.fn(() => {
    expect(watched.size).toBe(0);
    // What the draw does.
    width += 1;
  });
  const stop = watchSizes([element], read)!;
  next();
  expect(watched.has(element)).toBe(true);
  tell();
  expect(read).not.toHaveBeenCalled();
  width = 50;
  tell();
  expect(read).toHaveBeenCalledTimes(1);
  expect(watched.size).toBe(0);
  next();
  expect(watched.has(element)).toBe(true);
  stop();
  expect(watched.size).toBe(0);
});
