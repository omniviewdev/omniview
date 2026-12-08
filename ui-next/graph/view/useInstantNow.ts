import { useEffect, useState } from 'react';
import { instantFromMillis } from '@omniviewdev/kit';

/** The page's clock as an instant, read again every `ms`. It ticks coarsely, so the words that say how long ago something was change a few times a minute and nothing paints on every frame. */
export function useInstantNow(ms: number): string {
  const [now, setNow] = useState(() => instantFromMillis(Date.now()));
  useEffect(() => {
    const timer = setInterval(() => {
      setNow(instantFromMillis(Date.now()));
    }, ms);
    return () => {
      clearInterval(timer);
    };
  }, [ms]);
  return now;
}
