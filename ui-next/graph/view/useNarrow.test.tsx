import { act, cleanup, render } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useNarrow } from './useNarrow';

let width = 0;
const observers = new Set<() => void>();

function Lane({ limit }: { readonly limit: number }) {
  const [ref, narrow] = useNarrow<HTMLDivElement>(limit);
  return <div ref={ref} data-narrow={String(narrow)} />;
}

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => width);
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(callback: () => void) {
        observers.add(callback);
      }

      observe() {
        return undefined;
      }

      unobserve() {
        /* what is watched here is never taken back */
      }

      disconnect() {
        return undefined;
      }
    },
  );
});

afterEach(() => {
  cleanup();
  observers.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const resize = (next: number) => {
  width = next;
  act(() => {
    for (const callback of observers) {
      callback();
    }
  });
};

describe('whether an element is narrow', () => {
  it('is not narrow until it has a width, then follows the width through both sides of the limit and keeps the last reading when it has none', () => {
    width = 0;
    const { container } = render(<Lane limit={700} />);
    const lane = () => container.querySelector('div')!.getAttribute('data-narrow');
    expect(lane()).toBe('false');
    resize(600);
    expect(lane()).toBe('true');
    resize(700);
    expect(lane()).toBe('false');
    resize(699);
    expect(lane()).toBe('true');
    // A pane that is hidden has no width: that is no measure.
    resize(0);
    expect(lane()).toBe('true');
    resize(1000);
    expect(lane()).toBe('false');
  });

  it('measures before the first paint when there is a width at once', () => {
    width = 500;
    const { container } = render(<Lane limit={700} />);
    expect(container.querySelector('div')).toHaveAttribute('data-narrow', 'true');
  });
});
