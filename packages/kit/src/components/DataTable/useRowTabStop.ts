import { useLayoutEffect, type RefObject } from 'react';
import { applyStop } from '../RovingGroup/roving';

// The controls of a table's rows as one Tab stop. A list of a hundred rows would else be some hundreds of stops, and nothing after it could be reached by Tab. It writes `tabindex` and nothing else, and React is told of none of it; the keys
// that move between the controls are `useRowArrows`.

const CONTROLS = 'td :is(a[href],button,input,select,textarea,[tabindex])';

export function useRowTabStop(regionRef: RefObject<HTMLElement | null>): void {
  useLayoutEffect(() => {
    const region = regionRef.current!;
    // The one that last had the focus; the first while it is out of the window.
    let stop: EventTarget | null = null;
    const settle = () => {
      const controls = [...region.querySelectorAll<HTMLElement>(CONTROLS)];
      applyStop(controls, Math.max(0, controls.indexOf(stop as HTMLElement)));
    };

    const onFocus = (event: FocusEvent) => {
      if ((event.target as HTMLElement).matches(CONTROLS)) {
        stop = event.target;
        settle();
      }
    };

    settle();
    const observer = new MutationObserver(settle);
    observer.observe(region, { childList: true, subtree: true });
    region.addEventListener('focusin', onFocus);
    return () => {
      observer.disconnect();
      region.removeEventListener('focusin', onFocus);
    };
  }, [regionRef]);
}
