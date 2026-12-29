import { useMemo, useSyncExternalStore } from 'react';

const ATTRIBUTE = 'data-ov-motion';
const REDUCE = '(prefers-reduced-motion: reduce)';

/**
 * The kit's two reduced-motion gates, with the truth table that every part's own CSS and the duration tokens use: the app's setting (`data-ov-motion` on the document
 * root) stops motion when it says `reduced`, and says motion plays when it says `normal`; with neither, the system's preference decides.
 */
export function motionStopped(app: string | undefined, system: boolean): boolean {
  return app === 'reduced' || (app !== 'normal' && system);
}

/** Read now, from the two gates. A person who asks for reduced motion in either place has every step instant and every spinner static. */
export function reducedMotion(): boolean {
  const media = typeof matchMedia === 'function' ? matchMedia(REDUCE) : undefined;
  return motionStopped(document.documentElement.dataset.ovMotion, media?.matches === true);
}

const still = () => false;
const disabled = { getSnapshot: still, subscribe: () => still };

/** One subscription per canvas. A page that is hidden, or that is going away, plays nothing, as under a reduced-motion gate. */
function motionGate() {
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return disabled;
  }

  let away = false;
  return {
    getSnapshot: () =>
      !away && !document.hidden && document.visibilityState !== 'hidden' && !reducedMotion(),
    subscribe(changed: () => void) {
      const root =
        typeof MutationObserver === 'function' ? new MutationObserver(changed) : undefined;
      root?.observe(document.documentElement, { attributes: true, attributeFilter: [ATTRIBUTE] });
      const media = typeof matchMedia === 'function' ? matchMedia(REDUCE) : undefined;
      media?.addEventListener?.('change', changed);
      const hide = () => {
        away = true;
        changed();
      };

      const show = () => {
        away = false;
        changed();
      };

      document.addEventListener('visibilitychange', changed);
      window.addEventListener('pagehide', hide);
      window.addEventListener('pageshow', show);
      return () => {
        root?.disconnect();
        media?.removeEventListener?.('change', changed);
        document.removeEventListener('visibilitychange', changed);
        window.removeEventListener('pagehide', hide);
        window.removeEventListener('pageshow', show);
      };
    },
  };
}

/** Whether a canvas that is asked to animate may play now. Neither the app's setting nor the system's preference can opt back in for the other, except that the app's `normal` overrides the system's. A canvas that is not asked subscribes to nothing. */
export function useGraphMotionAllowed(animate: boolean): boolean {
  const gate = useMemo(() => (animate ? motionGate() : disabled), [animate]);
  return useSyncExternalStore(gate.subscribe, gate.getSnapshot, still);
}
