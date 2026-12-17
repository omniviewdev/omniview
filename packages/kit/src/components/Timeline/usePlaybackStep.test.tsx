import { act, renderHook } from '@testing-library/react';
import { StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { usePlaybackStep } from './usePlaybackStep';

function tick(ms: number) {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}

describe('recorded step clock', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('holds on pause and changes speed without replaying the elapsed part of a step', () => {
    const onAdvance = vi.fn();
    const initialProps = { id: 'first', durationMs: 1250, playing: true, onAdvance };
    const { result, rerender } = renderHook(usePlaybackStep, { initialProps, wrapper: StrictMode });
    tick(500);
    rerender({ ...initialProps, playing: false });
    tick(5000);
    expect(result.current.progress()).toBeCloseTo(0.4);
    rerender({ ...initialProps, durationMs: 500 });
    tick(100);
    expect(result.current.progress()).toBeCloseTo(0.6);
    rerender({ ...initialProps, durationMs: 250 });
    tick(99);
    expect(onAdvance).not.toHaveBeenCalled();
    tick(1);
    expect(onAdvance).toHaveBeenCalledTimes(1);
    expect(result.current.progress()).toBe(1);
    rerender(initialProps);
    tick(2500);
    expect(onAdvance).toHaveBeenCalledTimes(1);
  });

  it('uses the latest action without resetting a step, but drops old callbacks on seek and unmount', () => {
    const onAdvance = vi.fn();
    const latest = vi.fn();
    const initialProps = { id: 1, durationMs: 1000, playing: true, onAdvance };
    const { result, rerender, unmount } = renderHook(usePlaybackStep, { initialProps });
    tick(700);
    rerender({ ...initialProps, id: 2 });
    expect(result.current.progress()).toBe(0);
    tick(400);
    const step = result.current;
    rerender({ ...initialProps, id: 2, onAdvance: latest });
    expect(result.current).toBe(step);
    tick(600);
    expect(latest).toHaveBeenCalledTimes(1);
    rerender(initialProps);
    unmount();
    tick(1200);
    expect(onAdvance).not.toHaveBeenCalled();
  });
});
