import { STALE_GRACE_MS, type PageHeaderProps } from '@omniviewdev/kit';
import { useEffect, useState } from 'react';

/**
 * What a screen reader is told when the header's stale mark appears: the mark is a glyph, and a glyph that shows up is not announced. The label is said once, as the grace ends and the mark appears with it, in the page's status region (which is always mounted, so that its text
 * is announced), and it is cleared when the list is current again, so that the next stale period says it again. Empty before the grace ends, and for a list that is not stale.
 */
export function useStaleAnnouncement(stale: PageHeaderProps['stale']): string {
  const active = stale !== undefined;
  const grace = stale?.graceMs ?? STALE_GRACE_MS;
  const [elapsed, setElapsed] = useState(false);
  useEffect(() => {
    if (!active) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setElapsed(true);
    }, grace);
    return () => {
      clearTimeout(timer);
      setElapsed(false);
    };
  }, [active, grace]);

  return elapsed && stale !== undefined ? stale.label : '';
}
