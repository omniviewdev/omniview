import { useEffect, useState } from 'react';

// No answer counts for this long after the person has the window in front: a key or a click that was already on its way when it appeared, or that only brought it to the front, answers nothing.
const ARMING_MS = 700;

/**
 * Whether the question takes an answer. It takes a yes when the page has been visible and had the focus for that moment without a break (`isArmed`). A no is held back only
 * while that moment runs (`isHeld`): a page without the focus gets no key and no click that was on its way elsewhere, and may never get it (a window that was not made key,
 * a press by an assistive technology), so a no held back there would leave a person who could not say no. Each time the page loses the focus the moment begins anew,
 * and so it does when `lines` changes: a line that comes without a press moves the buttons. A page may have the focus and never be told: a press that finds it so begins
 * the moment.
 *
 * `refusedNos` counts the noes that the host took none of yet, as its window had only just appeared: each holds the answers back for the moment too, so that the press
 * does not look taken.
 */
export function useArmed(lines: string, refusedNos = 0): { readonly isArmed: boolean; readonly isHeld: boolean } {
  const [state, setState] = useState<{ readonly lines: string; readonly guard: 'away' | 'held' | 'armed' }>({ lines, guard: 'held' });
  const [waitedOut, setWaitedOut] = useState(0);
  useEffect(() => {
    if (refusedNos === 0) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setWaitedOut(refusedNos);
    }, ARMING_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [refusedNos]);
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    // The window is shown before the page is told that it has the focus: until a moment has passed without that word, the page draws its answers as waiting.
    let untold: ReturnType<typeof setTimeout> | undefined;
    const look = () => {
      if (document.visibilityState !== 'visible' || !document.hasFocus()) {
        clearTimeout(timer);
        timer = undefined;
        if (untold === undefined) {
          setState({ lines, guard: 'away' });
        }
      } else if (timer === undefined) {
        clearTimeout(untold);
        untold = undefined;
        setState({ lines, guard: 'held' });
        timer = setTimeout(() => {
          setState({ lines, guard: 'armed' });
        }, ARMING_MS);
      }
    };

    // A press is looked at after the question has judged it (these listeners stand outside its own), so the press that finds the focus is not held back by it.
    const events = ['focus', 'blur', 'click', 'keyup'] as const;
    untold = setTimeout(() => {
      untold = undefined;
      look();
    }, ARMING_MS);
    look();
    for (const event of events) {
      window.addEventListener(event, look);
    }

    document.addEventListener('visibilitychange', look);
    return () => {
      clearTimeout(timer);
      clearTimeout(untold);
      for (const event of events) {
        window.removeEventListener(event, look);
      }

      document.removeEventListener('visibilitychange', look);
    };
  }, [lines]);

  // A new line is drawn before the effect looks again: an armed question is held from that draw on.
  const guard = state.lines === lines || state.guard !== 'armed' ? state.guard : 'held';
  const isRefused = refusedNos > waitedOut;
  return { isArmed: guard === 'armed' && !isRefused, isHeld: guard === 'held' || isRefused };
}
