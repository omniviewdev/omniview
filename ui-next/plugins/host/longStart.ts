import { useEffect, useState } from 'react';

/** How long a start is under way before a person is offered to cancel it: most end sooner, and the second press of a double one must not end what the first began. */
const LONG_START_MS = 2_000;

/** Whether `starting` has held that long. */
export function useLongStart(starting: boolean): boolean {
  const [isLong, setLong] = useState(false);
  if (!starting && isLong) {
    setLong(false);
  }

  useEffect(() => {
    if (!starting) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setLong(true);
    }, LONG_START_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [starting]);
  return starting && isLong;
}
