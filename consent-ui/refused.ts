import { useEffect, useState } from 'react';

// As long as the host takes no answer after its window appeared or was brought to the front.
const HELD_MS = 700;

/**
 * Whether a no is still held back because the host took none of it: `refusedNos` counts those it refused, as its window had only just appeared. The question holds
 * its no back for the moment and shows it, so that the press does not look taken.
 */
export function useRefusedNo(refusedNos = 0): boolean {
  const [waitedOut, setWaitedOut] = useState(0);
  useEffect(() => {
    if (refusedNos === 0) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setWaitedOut(refusedNos);
    }, HELD_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [refusedNos]);

  return refusedNos > waitedOut;
}
