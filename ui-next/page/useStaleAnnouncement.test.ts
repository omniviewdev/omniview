import { STALE_GRACE_MS, type PageHeaderProps } from '@omniviewdev/kit';
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useStaleAnnouncement } from './useStaleAnnouncement';

const LABEL = 'Items may be out of date. Showing the last results received. Refresh to update.';
const STALE = { label: LABEL };

const advance = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('what a screen reader is told when the stale mark appears', () => {
  it('is nothing for a list that is not stale, and sets no timer', () => {
    const { result } = renderHook(() => useStaleAnnouncement(undefined));
    expect(result.current).toBe('');
    expect(vi.getTimerCount()).toBe(0);
  });

  it('is the label once the grace has ended, and not a moment before', () => {
    const { result } = renderHook(() => useStaleAnnouncement(STALE));
    advance(STALE_GRACE_MS - 1);
    expect(result.current).toBe('');
    advance(1);
    expect(result.current).toBe(LABEL);
    advance(STALE_GRACE_MS * 3);
    expect(result.current).toBe(LABEL);
  });

  it('is cleared as soon as the list is current again, so that the next stale period says it again, and a period that ends within the grace says nothing', () => {
    const initial: { readonly stale: PageHeaderProps['stale'] } = { stale: STALE };
    const { result, rerender } = renderHook(({ stale }) => useStaleAnnouncement(stale), {
      initialProps: initial,
    });
    advance(STALE_GRACE_MS - 1);
    rerender({ stale: undefined });
    advance(STALE_GRACE_MS * 2);
    expect(result.current).toBe('');
    expect(vi.getTimerCount()).toBe(0);

    rerender({ stale: STALE });
    advance(STALE_GRACE_MS);
    expect(result.current).toBe(LABEL);
    rerender({ stale: undefined });
    expect(result.current).toBe('');
    rerender({ stale: STALE });
    expect(result.current).toBe('');
    advance(STALE_GRACE_MS);
    expect(result.current).toBe(LABEL);
  });

  it('keeps its count through a change of words, as the mark does, and follows the grace the page gives the mark', () => {
    const { result, rerender } = renderHook(({ stale }) => useStaleAnnouncement(stale), {
      initialProps: { stale: { label: 'Items are out of date.', graceMs: 2000 } },
    });
    advance(1500);
    rerender({ stale: { label: 'Items are still out of date.', graceMs: 2000 } });
    advance(499);
    expect(result.current).toBe('');
    advance(1);
    expect(result.current).toBe('Items are still out of date.');
  });

  it('sets no timer once the grace has ended, and none is left when the page goes', () => {
    const { unmount } = renderHook(() => useStaleAnnouncement(STALE));
    expect(vi.getTimerCount()).toBe(1);
    advance(STALE_GRACE_MS);
    expect(vi.getTimerCount()).toBe(0);
    unmount();

    const going = renderHook(() => useStaleAnnouncement(STALE));
    going.unmount();
    expect(vi.getTimerCount()).toBe(0);
  });
});
