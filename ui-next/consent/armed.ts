import { useEffect, useState } from 'react';

// No answer counts for this long after the person has the window in front: a key or a click that was already on its way when it appeared, or that only brought it to the front, answers nothing.
const ARMING_MS = 700;

/** Whether the question takes an answer, yes or no: when the page has been visible and had the focus for a moment without a break. Each time it loses one of the two that moment begins anew,
 * and so it does when `lines` changes: a line that comes without a press moves the buttons. */
export function useArmed(lines: string): boolean {
  const [armedFor, setArmedFor] = useState<string>();
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const look = () => {
      const isSeen = document.visibilityState === 'visible' && document.hasFocus();
      if (!isSeen) {
        clearTimeout(timer);
        timer = undefined;
        setArmedFor(undefined);
      } else {
        timer ??= setTimeout(() => {
          setArmedFor(lines);
        }, ARMING_MS);
      }
    };

    look();
    window.addEventListener('focus', look);
    window.addEventListener('blur', look);
    document.addEventListener('visibilitychange', look);
    return () => {
      clearTimeout(timer);
      window.removeEventListener('focus', look);
      window.removeEventListener('blur', look);
      document.removeEventListener('visibilitychange', look);
    };
  }, [lines]);

  return armedFor === lines;
}
