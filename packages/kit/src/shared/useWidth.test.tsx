import { act, render } from '@testing-library/react';
import { StrictMode, useRef } from 'react';
import { renderToString } from 'react-dom/server';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useWidth } from './useMeasure';

// The page's observer, told by hand, and what it watches.
let tell: ResizeObserverCallback | undefined;
const watched = new Set<Element>();
/** By element: the width the browser would say. */
const widths = new WeakMap<Element, number>();

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', function stub(callback: ResizeObserverCallback) {
    tell = callback;
    return {
      observe: (element: Element) => {
        watched.add(element);
      },
      unobserve: (element: Element) => watched.delete(element),
      disconnect: () => {
        watched.clear();
      },
    };
  });
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(function (this: Element) {
    return widths.get(this) ?? Number(this.getAttribute('data-width') ?? 0);
  });
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  watched.clear();
  tell = undefined;
});

const resize = () => {
  act(() => {
    tell?.([], Object.create(null));
  });
};

function Measured({ box, width }: { readonly box?: string | undefined; readonly width?: number }) {
  const ref = useRef<HTMLDivElement>(null);
  const measured = useWidth(ref, 640);
  return (
    <>
      {box === undefined ? null : <div key={box} ref={ref} data-box={box} data-width={width} />}
      <output>{measured}</output>
    </>
  );
}

const said = (container: Element) => container.querySelector('output')!.textContent;
const box = (container: Element) => container.querySelector('[data-box]')!;

describe('useWidth', () => {
  it('says the fallback until the element is laid out, then its width, and never 0', () => {
    const { container } = render(<Measured box="a" />);
    expect(said(container)).toBe('640');
    widths.set(box(container), 300);
    resize();
    expect(said(container)).toBe('300');
    // Hidden: it has no size, which is no width.
    widths.set(box(container), 0);
    resize();
    expect(said(container)).toBe('300');
  });

  it('has the new width on the page before the frame is painted', async () => {
    const { container } = render(<Measured box="a" width={900} />);
    vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', false);
    widths.set(box(container), 420);
    tell?.([], Object.create(null));
    await Promise.resolve();
    expect(said(container)).toBe('420');
  });

  it('follows an element that appears later, and the one that takes its place', () => {
    const { container, rerender } = render(<Measured />);
    expect(said(container)).toBe('640');
    rerender(<Measured box="a" width={500} />);
    expect(said(container)).toBe('500');
    const first = box(container);
    rerender(<Measured box="b" width={200} />);
    expect(said(container)).toBe('200');
    expect([...watched]).toEqual([box(container)]);
    expect(watched.has(first)).toBe(false);
    // Gone: the last width stands and nothing is watched.
    rerender(<Measured />);
    expect(said(container)).toBe('200');
    expect(watched.size).toBe(0);
  });

  it('leaves nothing watched when it unmounts, and follows under StrictMode', () => {
    const { container, unmount } = render(
      <StrictMode>
        <Measured box="a" width={500} />
      </StrictMode>,
    );
    widths.set(box(container), 350);
    resize();
    expect(said(container)).toBe('350');
    unmount();
    expect(watched.size).toBe(0);
  });

  it('renders the fallback on a server', () => {
    expect(renderToString(<Measured box="a" width={500} />)).toContain('<output>640</output>');
  });
});
