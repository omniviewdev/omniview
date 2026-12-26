import { useEffect, useState } from 'react';

// No answer counts for this long after the person has the window in front: a key or a click that was already on its way when it appeared, or that only brought it to the front, answers nothing.
const ARMING_MS = 700;

/** Whether the question takes an answer, yes or no: when the page has been visible and had the focus for a moment without a break. Each time it loses one of the two that moment begins anew. */
export function useArmed(): boolean {
  const [isArmed, setArmed] = useState(false);
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const look = () => {
      const isSeen = document.visibilityState === 'visible' && document.hasFocus();
      if (!isSeen) {
        clearTimeout(timer);
        timer = undefined;
        setArmed(false);
      } else {
        timer ??= setTimeout(() => {
          setArmed(true);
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
  }, []);

  return isArmed;
}
