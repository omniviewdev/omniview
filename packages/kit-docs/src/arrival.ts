import { useEffectEvent, useLayoutEffect } from 'react';
import { bringIntoView } from './bringIntoView';
import { takeFocusRequest, useLocation } from './router';

/** A page that was just opened starts at its top (or at its anchor), and takes the focus when a link brought the reader to it. */
export function useArrival() {
  const { hash } = useLocation();
  const arrive = useEffectEvent(() => {
    if (!hash) window.scrollTo({ top: 0, behavior: 'instant' });
    if (takeFocusRequest()) document.getElementById('page-title')?.focus({ preventScroll: true });
  });
  // Once, as the page opens: a later change of the hash is the page's own business.
  useLayoutEffect(() => arrive(), []);
}

/**
 * What the hash of the address names is brought into view once the page has it (`ready`), and kept there while the page settles: the
 * data of a page arrives after the page, and a table that grows would push the target away.
 */
export function useAnchor(ready: boolean) {
  const { hash } = useLocation();
  useLayoutEffect(() => {
    if (!ready || !hash) return;
    const element = document.getElementById(decodeURIComponent(hash.slice(1)));
    return element ? bringIntoView(element, 'start') : undefined;
  }, [ready, hash]);
}
