import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { useLongWork } from './useLongWork';

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

it('says nothing of a change that ends as it is about to be said, also where nothing is drawn between the two', async () => {
  const tell = vi.fn();
  const { result } = renderHook(() => useLongWork(tell));
  const answer = Promise.withResolvers<undefined>();
  act(() => {
    result.current.during('Removing 9…', async () => answer.promise);
  });
  await act(async () => {
    answer.resolve(undefined);
    // The end is heard, and the timer is due before anything is drawn.
    for (let turn = 0; turn < 10; turn += 1) {
      await Promise.resolve();
    }

    vi.advanceTimersByTime(600);
  });
  expect(result.current).toMatchObject({ isBusy: false, said: undefined });
  expect(tell).not.toHaveBeenCalled();
});

it('says the next change after its own half second', async () => {
  const tell = vi.fn();
  const { result } = renderHook(() => useLongWork(tell));
  const pending = async (): Promise<undefined> => new Promise(() => undefined);
  await act(async () => {
    result.current.during('One…', async () => Promise.resolve());
  });
  act(() => {
    result.current.during('Two…', pending);
    vi.advanceTimersByTime(400);
  });
  expect(result.current.said).toBeUndefined();
  act(() => {
    vi.advanceTimersByTime(600);
  });
  expect(result.current.said).toBe('Two…');
  expect(tell).toHaveBeenCalledExactlyOnceWith('Two…');
});
