import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { keepReading } from './readAgain';

/** A page that a test hides and shows. */
function pageOf() {
  let listener: (() => void) | undefined;
  const page = {
    hidden: false,
    addEventListener: (_: string, run: () => void) => {
      listener = run;
    },
    removeEventListener: () => {
      listener = undefined;
    },
  };
  return {
    page: page as unknown as Document,
    show: (shown: boolean) => {
      page.hidden = !shown;
      listener?.();
    },
  };
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('reading again while an answer is missing', () => {
  it('waits longer each time, up to a minute, also after a read that failed', async () => {
    const { page } = pageOf();
    const read = vi.fn<() => Promise<void>>().mockRejectedValue(new Error('no'));
    const stop = keepReading(read, page);
    const counts: number[] = [];
    for (const pause of [2000, 4000, 8000, 16_000, 32_000, 60_000, 60_000]) {
      await vi.advanceTimersByTimeAsync(pause - 1);
      counts.push(read.mock.calls.length);
      await vi.advanceTimersByTimeAsync(1);
    }

    expect(counts).toEqual([0, 1, 2, 3, 4, 5, 6]);
    stop();
    await vi.advanceTimersByTimeAsync(600_000);
    expect(read).toHaveBeenCalledTimes(7);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('begins no read while another runs, and none while the window is out of sight', async () => {
    const { page, show } = pageOf();
    let answer = (): void => undefined;
    const read = vi.fn(
      async () =>
        new Promise<void>((resolve) => {
          answer = resolve;
        }),
    );
    const stop = keepReading(read, page);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(read).toHaveBeenCalledTimes(1);
    show(false);
    answer();
    await vi.advanceTimersByTimeAsync(600_000);
    expect(read).toHaveBeenCalledTimes(1);
    show(true);
    await vi.advanceTimersByTimeAsync(4000);
    expect(read).toHaveBeenCalledTimes(2);
    stop();
  });
});
