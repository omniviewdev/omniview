import { act, render } from '@testing-library/react';
import { Activity, StrictMode, useEffect, useLayoutEffect, type ReactElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  PENDING_DELAY_MS,
  PENDING_MIN_VISIBLE_MS,
  SLOW_PENDING_MS,
  usePendingVisible,
} from './pending';

type Options = Parameters<typeof usePendingVisible>[1];

/** Draws the hook's answer and tells the test, in order, every answer that was drawn: one entry for each commit. */
function Probe({
  pending,
  options,
  seen,
}: {
  readonly pending: Parameters<typeof usePendingVisible>[0];
  readonly options?: Options;
  readonly seen: boolean[];
}): ReactElement {
  const visible = usePendingVisible(pending, options);
  useEffect(() => {
    seen.push(visible);
  });
  return <span data-visible={String(visible)} />;
}

const visibleNow = (container: HTMLElement) =>
  container.querySelector('span')?.getAttribute('data-visible') === 'true';

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('the pending convention', () => {
  it('is 250 ms before an indicator shows, 300 ms once it shows, and a second before a wait is called slow', () => {
    expect(PENDING_DELAY_MS).toBe(250);
    expect(PENDING_MIN_VISIBLE_MS).toBe(300);
    expect(SLOW_PENDING_MS).toBe(1000);
  });
});

describe('usePendingVisible', () => {
  it('observes fast source transitions without committing and unsubscribes when the collection changes', () => {
    let busy = false;
    const listeners = new Set<() => void>();
    const source = {
      getSnapshot: () => busy,
      subscribe: (fn: () => void) => {
        listeners.add(fn);
        return () => {
          listeners.delete(fn);
        };
      },
    };
    const set = (next: boolean) => {
      busy = next;
      for (const fn of listeners) {
        fn();
      }
    };

    const seen: boolean[] = [];
    const { rerender } = render(
      <Probe pending={source} options={{ minVisibleMs: 0 }} seen={seen} />,
    );
    act(() => {
      set(true);
      vi.advanceTimersByTime(PENDING_DELAY_MS - 1);
      set(false);
      vi.advanceTimersByTime(PENDING_DELAY_MS);
    });
    expect(seen).toEqual([false]);
    act(() => {
      set(true);
      vi.advanceTimersByTime(PENDING_DELAY_MS);
    });
    expect(seen).toEqual([false, true]);
    rerender(<Probe pending={false} options={{ minVisibleMs: 0 }} seen={seen} />);
    const commits = seen.length;
    act(() => {
      set(false);
      set(true);
      vi.advanceTimersByTime(PENDING_DELAY_MS);
    });
    expect(seen).toHaveLength(commits);
    expect(seen.at(-1)).toBe(false);
  });

  it('shows nothing, and renders nothing more, for a wait shorter than the delay', () => {
    const seen: boolean[] = [];
    const { container, rerender } = render(<Probe pending={false} seen={seen} />);
    rerender(<Probe pending seen={seen} />);
    act(() => {
      vi.advanceTimersByTime(PENDING_DELAY_MS - 1);
    });
    rerender(<Probe pending={false} seen={seen} />);
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(visibleNow(container)).toBe(false);
    // three commits, all of the parent's own (idle, pending, idle): the hook caused none, and nothing was ever shown
    expect(seen).toEqual([false, false, false]);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('shows after the delay and hides once the wait ends and the minimum is spent: two commits of its own, for any long wait', () => {
    const seen: boolean[] = [];
    const { container, rerender } = render(<Probe pending={false} seen={seen} />);
    rerender(<Probe pending seen={seen} />);
    act(() => {
      vi.advanceTimersByTime(PENDING_DELAY_MS);
    });
    expect(visibleNow(container)).toBe(true);
    act(() => {
      vi.advanceTimersByTime(2000);
    });
    expect(visibleNow(container)).toBe(true);
    rerender(<Probe pending={false} seen={seen} />);
    act(() => {
      vi.runOnlyPendingTimers();
    });
    expect(visibleNow(container)).toBe(false);
    // idle, pending, [show], still pending (no commit while it waits), ended, [hide]: the hook's own commits are the two flips
    expect(seen.filter((value, index) => index > 0 && value !== seen[index - 1])).toHaveLength(2);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('shows no indicator over an answer that was drawn, though the delay runs out before the machine is free again', () => {
    // A busy machine: the delay is overdue as soon as the answer is committed. A parent's layout effect runs in that commit, ahead of every passive effect.
    function Busy({
      pending,
      seen,
    }: {
      readonly pending: boolean;
      readonly seen: boolean[];
    }): ReactElement {
      useLayoutEffect(() => {
        if (!pending) {
          vi.advanceTimersByTime(PENDING_DELAY_MS);
        }
      }, [pending]);
      return <Probe pending={pending} seen={seen} />;
    }

    const seen: boolean[] = [];
    const { rerender, container } = render(<Busy pending seen={seen} />);
    rerender(<Busy pending={false} seen={seen} />);
    expect(visibleNow(container)).toBe(false);
    expect(seen).not.toContain(true);
  });

  it('keeps a shown indicator for its minimum when the wait ends early, then hides it', () => {
    const { container, rerender } = render(<Probe pending={false} seen={[]} />);
    rerender(<Probe pending seen={[]} />);
    act(() => {
      vi.advanceTimersByTime(PENDING_DELAY_MS);
    });
    expect(visibleNow(container)).toBe(true);

    act(() => {
      vi.advanceTimersByTime(40);
    });
    rerender(<Probe pending={false} seen={[]} />);
    expect(visibleNow(container)).toBe(true);
    act(() => {
      vi.advanceTimersByTime(PENDING_MIN_VISIBLE_MS - 40 - 1);
    });
    expect(visibleNow(container)).toBe(true);
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(visibleNow(container)).toBe(false);
  });

  it('counts the minimum from the moment it showed, not from the end of the wait', () => {
    const { container, rerender } = render(<Probe pending={false} seen={[]} />);
    rerender(<Probe pending seen={[]} />);
    act(() => {
      vi.advanceTimersByTime(PENDING_DELAY_MS + PENDING_MIN_VISIBLE_MS + 10);
    });
    rerender(<Probe pending={false} seen={[]} />);
    act(() => {
      vi.advanceTimersByTime(0);
    });
    expect(visibleNow(container)).toBe(false);
  });

  it('stays shown, with no flicker, when the wait comes back while the minimum is held', () => {
    const seen: boolean[] = [];
    const { container, rerender } = render(<Probe pending={false} seen={seen} />);
    rerender(<Probe pending seen={seen} />);
    act(() => {
      vi.advanceTimersByTime(PENDING_DELAY_MS);
    });
    rerender(<Probe pending={false} seen={seen} />);
    act(() => {
      vi.advanceTimersByTime(50);
    });
    rerender(<Probe pending seen={seen} />);
    act(() => {
      vi.advanceTimersByTime(10_000);
    });
    expect(visibleNow(container)).toBe(true);
    expect(seen.slice(seen.indexOf(true))).not.toContain(false);
  });

  it('takes the delay and the minimum from the options: no minimum hides it with the wait, a longer delay waits longer', () => {
    const none: Options = { delayMs: 1000, minVisibleMs: 0 };
    const { container, rerender } = render(<Probe pending={false} options={none} seen={[]} />);
    rerender(<Probe pending options={none} seen={[]} />);
    act(() => {
      vi.advanceTimersByTime(999);
    });
    expect(visibleNow(container)).toBe(false);
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(visibleNow(container)).toBe(true);
    rerender(<Probe pending={false} options={none} seen={[]} />);
    // the very commit that ends the wait already draws nothing: there is no minimum to hold
    expect(visibleNow(container)).toBe(false);
  });

  it('starts no timer while idle, and none for a re-render of a wait that is already counted', () => {
    const { rerender } = render(<Probe pending={false} seen={[]} />);
    expect(vi.getTimerCount()).toBe(0);
    rerender(<Probe pending seen={[]} />);
    expect(vi.getTimerCount()).toBe(1);
    rerender(<Probe pending seen={[]} />);
    expect(vi.getTimerCount()).toBe(1);
  });

  it('clears its timer when it unmounts, while it waits and while it holds', () => {
    const waiting = render(<Probe pending seen={[]} />);
    expect(vi.getTimerCount()).toBe(1);
    waiting.unmount();
    expect(vi.getTimerCount()).toBe(0);

    const holding = render(<Probe pending seen={[]} />);
    act(() => {
      vi.advanceTimersByTime(PENDING_DELAY_MS);
    });
    holding.rerender(<Probe pending={false} seen={[]} />);
    expect(vi.getTimerCount()).toBe(1);
    holding.unmount();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('is the same in strict mode, which runs every effect twice', () => {
    const { container, rerender } = render(
      <StrictMode>
        <Probe pending seen={[]} />
      </StrictMode>,
    );
    act(() => {
      vi.advanceTimersByTime(PENDING_DELAY_MS - 1);
    });
    expect(visibleNow(container)).toBe(false);
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(visibleNow(container)).toBe(true);
    rerender(
      <StrictMode>
        <Probe pending={false} seen={[]} />
      </StrictMode>,
    );
    act(() => {
      vi.runOnlyPendingTimers();
    });
    expect(visibleNow(container)).toBe(false);
    expect(vi.getTimerCount()).toBe(0);
  });

  describe('in a tab that is hidden and shown again (Activity: its effects are cleaned up and run again, its state stays)', () => {
    type Mode = 'visible' | 'hidden';
    const tab = (mode: Mode, pending: boolean, options?: Options): ReactElement => (
      <Activity mode={mode}>
        <Probe pending={pending} options={options} seen={[]} />
      </Activity>
    );

    it('draws no indicator for a wait that ended while the tab was hidden: it does not stay on "Refreshing…" for good', () => {
      const { container, rerender } = render(tab('visible', false));
      rerender(tab('visible', true));
      act(() => {
        vi.advanceTimersByTime(PENDING_DELAY_MS);
      });
      expect(visibleNow(container)).toBe(true);

      rerender(tab('hidden', true));
      rerender(tab('hidden', false));
      act(() => {
        vi.runAllTimers();
      });
      rerender(tab('visible', false));
      act(() => {
        vi.runAllTimers();
      });

      expect(visibleNow(container)).toBe(false);
      expect(vi.getTimerCount()).toBe(0);
    });

    it('waits the delay again for a wait that is still running when the tab is shown: what was shown before it was hidden is not shown at once', () => {
      const { container, rerender } = render(tab('visible', false));
      rerender(tab('visible', true));
      act(() => {
        vi.advanceTimersByTime(PENDING_DELAY_MS);
      });
      expect(visibleNow(container)).toBe(true);

      rerender(tab('hidden', true));
      act(() => {
        vi.runAllTimers();
      });
      rerender(tab('visible', true));
      expect(visibleNow(container)).toBe(false);
      act(() => {
        vi.advanceTimersByTime(PENDING_DELAY_MS - 1);
      });
      expect(visibleNow(container)).toBe(false);
      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(visibleNow(container)).toBe(true);
    });

    it('with no minimum, the next wait after the tab returns shows after its delay, not at once', () => {
      const none: Options = { delayMs: 1000, minVisibleMs: 0 };
      const { container, rerender } = render(tab('visible', false, none));
      rerender(tab('visible', true, none));
      act(() => {
        vi.advanceTimersByTime(1000);
      });
      expect(visibleNow(container)).toBe(true);

      rerender(tab('hidden', true, none));
      rerender(tab('hidden', false, none));
      act(() => {
        vi.runAllTimers();
      });
      rerender(tab('visible', false, none));
      rerender(tab('visible', true, none));

      expect(visibleNow(container)).toBe(false);
      act(() => {
        vi.advanceTimersByTime(999);
      });
      expect(visibleNow(container)).toBe(false);
      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(visibleNow(container)).toBe(true);
    });
  });
});
