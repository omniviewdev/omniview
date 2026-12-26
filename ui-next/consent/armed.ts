import { useEffect, useState } from 'react';

// No answer counts for this long after the person has the window in front: a key or a click that was already on its way when it appeared, or that only brought it to the front, answers nothing.
const ARMING_MS = 700;

/**
 * Whether the question takes an answer. It takes a yes when the page has been visible and had the focus for that moment without a break (`isArmed`). A no is held back only
 * while that moment runs (`isHeld`): a page without the focus gets no key and no click that was on its way elsewhere, and may never get it (a window that was not made key,
 * a press by an assistive technology), so a no held back there would leave a person who could not say no. Each time the page loses the focus the moment begins anew.
 * A page may have the focus and never be told: a press that finds it so begins the moment.
 *
 * `refusedNos` counts the noes that the host took none of yet, as its window had only just appeared: each holds the answers back for the moment too, so that the press
 * does not look taken.
 */
export function useArmed(refusedNos = 0): { readonly isArmed: boolean; readonly isHeld: boolean } {
  const [guard, setGuard] = useState<'away' | 'held' | 'armed'>('away');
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
    const look = () => {
      if (document.visibilityState !== 'visible' || !document.hasFocus()) {
        clearTimeout(timer);
        timer = undefined;
        setGuard('away');
      } else if (timer === undefined) {
        setGuard('held');
        timer = setTimeout(() => {
          setGuard('armed');
        }, ARMING_MS);
      }
    };

    // A press is looked at after the question has judged it (these listeners stand outside its own), so the press that finds the focus is not held back by it.
    const events = ['focus', 'blur', 'click', 'keyup'] as const;
    look();
    for (const event of events) {
      window.addEventListener(event, look);
    }

    document.addEventListener('visibilitychange', look);
    return () => {
      clearTimeout(timer);
      for (const event of events) {
        window.removeEventListener(event, look);
      }

      document.removeEventListener('visibilitychange', look);
    };
  }, []);

  const isRefused = refusedNos > waitedOut;
  return { isArmed: guard === 'armed' && !isRefused, isHeld: guard === 'held' || isRefused };
}
