import { useEffect, useRef, useState } from 'react';

/**
 * Gives `value`, and changes what it gives at most once every `ms`: a change inside that time waits for the end of it, and the latest value is what is given then. A value that comes (from `undefined`) or goes (to
 * `undefined`) is given at once, so a line of text that appears is said as it appears and one that goes is gone with its reason; only the changes from one value to another are held back. The first value is said when it is first given.
 */
export function useThrottled<T>(value: T | undefined, ms: number): T | undefined {
  const [given, setGiven] = useState(value);
  // When what is given was given: a change waits until `ms` after it.
  const since = useRef(0);
  useEffect(() => {
    since.current = performance.now();
  }, [given]);
  useEffect(() => {
    if (Object.is(given, value)) {
      return undefined;
    }

    // What the render gives while either is undefined is the value as it is; the timer brings `given` along, and makes it undefined when the value went.
    const wait =
      value === undefined || given === undefined
        ? 0
        : Math.max(0, since.current + ms - performance.now());
    const timer = setTimeout(() => {
      setGiven(value);
    }, wait);
    return () => {
      clearTimeout(timer);
    };
  }, [value, given, ms]);
  return value === undefined || given === undefined ? value : given;
}
