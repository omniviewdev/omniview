import { useLayoutEffect, useRef } from 'react';
import type { PlaybackStep } from './usePlaybackStep';
import type { TimelineRow } from './Timeline';

/** The head travels on a full-width layer. The bar grows from the start; its fading tail shrinks from the far end. */
export function useTimelineTravel(
  clock: PlaybackStep | undefined,
  distance: number,
  rows: readonly TimelineRow[],
  live: boolean,
) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const root = ref.current;
    if (!root || !clock || !distance || !root.animate) {
      return;
    }

    const doc = root.ownerDocument;
    const media = doc.defaultView!.matchMedia('(prefers-reduced-motion: reduce)');
    const animations: Animation[] = [];
    function stop() {
      for (const animation of animations) {
        animation.cancel();
      }

      animations.length = 0;
    }

    const sync = () => {
      stop();
      const motion = doc.documentElement.getAttribute('data-ov-motion');
      if (motion === 'reduced' || (motion !== 'normal' && media.matches)) {
        return;
      }

      const elapsed = clock.progress() * clock.durationMs;
      if (!clock.playing && elapsed === 0) {
        return;
      }

      // Percentages track resize without reading layout. Start each effect at the same point, including
      // when opening a timing panel midway through an interval. No per-frame JS or React updates.
      for (const item of root.querySelectorAll<HTMLElement>('[data-ov-travel]')) {
        const kind = item.dataset.ovTravel;
        const ratio = item.style.getPropertyValue('--_ratio');
        const frames =
          kind === 'head'
            ? ['translateX(0%)', `translateX(${item.matches(':dir(rtl)') ? -distance : distance}%)`]
            : kind === 'bar'
              ? [`scaleX(${ratio})`, 'scaleX(1)']
              : ['scaleX(1)', `scaleX(${ratio})`];
        const animation = item.animate(
          { transform: frames },
          { duration: clock.durationMs, fill: 'both' },
        );
        if (!live || !clock.playing) {
          animation.pause();
        }

        animation.currentTime = elapsed;
        animations.push(animation);
      }
    };

    sync();
    const observer = new MutationObserver(sync);
    observer.observe(doc.documentElement, {
      attributes: true,
      attributeFilter: ['data-ov-motion'],
    });
    media.addEventListener('change', sync);
    return () => {
      observer.disconnect();
      media.removeEventListener('change', sync);
      stop();
    };
  }, [clock, distance, rows, live]);
  return ref;
}
