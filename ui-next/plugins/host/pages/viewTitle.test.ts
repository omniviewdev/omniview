import { afterEach, describe, expect, it, vi } from 'vitest';
import { spaced } from './viewTitle';

describe('how often a view names its tab', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('passes the first on at once, then the last of what was said in a quarter of a second, and passes on what waits when stopped', () => {
    vi.useFakeTimers({ now: 10_000 });
    const apply = vi.fn();
    const speaker = spaced(apply);
    for (const title of ['one', 'two', 'three']) {
      speaker.say(title);
    }

    expect(apply.mock.calls).toEqual([['one']]);
    vi.advanceTimersByTime(250);
    expect(apply.mock.calls).toEqual([['one'], ['three']]);
    speaker.say('four');
    speaker.stop();
    expect(apply).toHaveBeenLastCalledWith('four');
    vi.advanceTimersByTime(1000);
    speaker.stop();
    expect(apply).toHaveBeenCalledTimes(3);
  });
});
