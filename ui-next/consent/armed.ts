import { useEffect, useState } from 'react';

// No answer counts for this long after the person has the window in front: a key or a click that was already on its way when it appeared, or that only brought it to the front, answers nothing.
const ARMING_MS = 700;

const isSeen = () => document.visibilityState === 'visible' && document.hasFocus();

/**
 * Whether a no counts that the person presses now. It is held back only in the moment after the page got the focus, as a yes is. A page that does not have the
 * focus gets no key and no click that was on its way elsewhere, and may never get it (a window that was not made key, a press by an assistive technology): a no
 * held back there left a person who could not say no.
 */
export const takesNo = (isArmed: boolean) => isArmed || !isSeen();

/** Whether the question takes a yes, and a no while it has the focus: when the page has been visible and had the focus for a moment without a break. Each time it loses one of the two that moment begins anew. */
export function useArmed(): boolean {
  const [isArmed, setArmed] = useState(false);
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const look = () => {
      if (!isSeen()) {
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
