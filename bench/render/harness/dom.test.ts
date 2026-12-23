import { afterEach, describe, expect, it, vi } from 'vitest';

import { readLines, waitFor } from './dom';

// What a bench measures holds no work of the harness that outlives a wait, and no wait for a frame that nothing needs.

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('waitFor', () => {
  it('looks no more once a frame has found what it waits for', async () => {
    vi.useFakeTimers();
    let looks = 0;
    const found = waitFor(() => {
      looks += 1;
      return looks === 2;
    });
    vi.advanceTimersToNextFrame();
    await found;

    vi.advanceTimersToNextFrame();
    vi.advanceTimersToNextFrame();

    expect(looks).toBe(2);
  });
});

describe('readLines', () => {
  it('reads all that is held at once, and waits for no frame between batches', async () => {
    let held = 10_000;
    const frames = vi.spyOn(window, 'requestAnimationFrame');

    await readLines({
      read: (max) => {
        const batch = Math.min(max, held);
        held -= batch;
        return { lines: Array.from({ length: batch }) };
      },
    }, 10_000);

    expect(frames).not.toHaveBeenCalled();
  });
});
