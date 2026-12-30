import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { platform, platformClock } from '../testing/platform';
import type { GraphPageDeps } from './view/GraphPage';

// The Graph page is made over the platform's clock and timers when its body loads (`body.ts`), and the page calls them as members of the objects it was given (`deps.clock.tick()`, `deps.timers.after(...)`). A function of the platform that is stored as such a member is
// refused by a browser, which calls it on the wrong object, and not by the Node functions a test would run: so these run over functions that refuse what a browser refuses.

const made = vi.hoisted((): { deps: unknown } => ({ deps: undefined }));

vi.mock('./view/GraphPage', () => ({
  createGraphBody: (deps: unknown) => {
    made.deps = deps;
    return () => null;
  },
}));

describe('what the Graph page is made over', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    vi.stubGlobal('setTimeout', platform('setTimeout', globalThis.setTimeout));
    vi.stubGlobal('clearTimeout', platform('clearTimeout', globalThis.clearTimeout));
    vi.stubGlobal(
      'performance',
      platformClock(() => 42),
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  it('reads the clock, and sets and takes back a timer, through the members of the objects it is given', async () => {
    await import('./body');
    const { clock, timers } = made.deps as GraphPageDeps;

    expect(clock.tick()).toBe(42);
    expect(clock.now()).toBeGreaterThan(0);

    const run = vi.fn();
    timers.after(1000, run);
    vi.advanceTimersByTime(999);
    expect(run).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(run).toHaveBeenCalledTimes(1);

    const stop = timers.after(1000, run);
    stop();
    vi.advanceTimersByTime(5000);
    expect(run, 'a timer that was taken back does not run').toHaveBeenCalledTimes(1);
  });
});
