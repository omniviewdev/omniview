import { useEffect, useState } from 'react';

// The command that approves does nothing for this long after the page is first drawn: an Enter or a click that was already on its way when the window appeared lands on a command that is not armed yet.
const ARMING_MS = 500;

/** Whether the command that approves is armed: once, a moment after the page is first drawn. */
export function useArmed(): boolean {
  const [isArmed, setArmed] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => {
      setArmed(true);
    }, ARMING_MS);
    return () => {
      clearTimeout(timer);
    };
  }, []);

  return isArmed;
}
