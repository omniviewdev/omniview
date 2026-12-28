import { describe, expect, it } from 'vitest';
import { createBurst } from './openLimits';

describe('createBurst', () => {
  it('lets the limit through in any window, says the first refusal of a burst once, and lets takes go again when the window has passed', () => {
    let now = 0;
    const take = createBurst(2, 1000, () => now);

    expect([take(), take()]).toEqual([
      { allowed: true, first: false },
      { allowed: true, first: false },
    ]);
    expect([take(), take()]).toEqual([
      { allowed: false, first: true },
      { allowed: false, first: false },
    ]);
    now = 999;
    expect(take()).toEqual({ allowed: false, first: false });
    now = 1000;
    expect(take()).toEqual({ allowed: true, first: false });
  });
});
