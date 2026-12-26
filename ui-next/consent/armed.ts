import { useEffect, useState } from 'react';

// The command that approves does nothing for this long after the person has the window in front: an Enter or a click that was already on its way when it appeared lands on a command that is not armed yet.
const ARMING_MS = 500;

/** Whether the command that approves is armed: once, when the page has been visible and had the focus for a moment without a break. The host shows the window only after the page is drawn, so the first draw says nothing of what a person sees. */
export function useArmed(): boolean {
  const [isArmed, setArmed] = useState(false);
  useEffect(() => {
    if (isArmed) {
      return undefined;
    }

    let timer: ReturnType<typeof setTimeout> | undefined;
    const look = () => {
      const isSeen = document.visibilityState === 'visible' && document.hasFocus();
      if (!isSeen) {
        clearTimeout(timer);
        timer = undefined;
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
  }, [isArmed]);

  return isArmed;
}
