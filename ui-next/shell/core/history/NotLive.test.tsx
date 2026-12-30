import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import { NOT_LIVE, NotLiveMark } from './NotLive';

// The mark of a page that follows the history and is not told when it changes: the kit's stale mark, which appears once the page has been not live for the kit's grace and not before, and says nothing in words on the page.

const GRACE_MS = 10_000;
beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const mark = (): HTMLElement | null => screen.queryByRole('img', { name: NOT_LIVE });

describe('the mark of a page that is not live', () => {
  it('is drawn once the page has not been live for as long as the kit waits, and goes when it is live again', () => {
    const { container, rerender } = render(<NotLiveMark live={false} />);
    expect(
      mark(),
      'a page that has not been told for a moment is on its way to being told',
    ).toBeNull();
    act(() => {
      vi.advanceTimersByTime(GRACE_MS);
    });
    expect(mark()).not.toBeNull();
    expect(mark()?.getAttribute('data-ov-tip')).toBe(NOT_LIVE);
    expectNoProse(container);

    rerender(<NotLiveMark live />);
    expect(mark()).toBeNull();
  });

  it('is never drawn for a page that is told within the grace, so a page that is starting does not flash it', () => {
    const { rerender } = render(<NotLiveMark live={false} />);
    act(() => {
      vi.advanceTimersByTime(GRACE_MS - 1);
    });
    rerender(<NotLiveMark live />);
    act(() => {
      vi.advanceTimersByTime(GRACE_MS);
    });
    expect(mark()).toBeNull();
  });
});
