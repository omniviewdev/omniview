import { useLayoutEffect, type RefObject } from 'react';
import { applyStop } from '../RovingGroup/roving';

// The controls of a table's rows as one Tab stop. A list of a hundred rows would else be some hundreds of stops, and nothing after it could be reached by Tab. It writes `tabindex` and nothing else, and React is told of none of it; the keys
// that move between the controls are `useRowArrows`.

// The rows of a nested table take the focus too, and are of the same stop.
const CONTROLS = 'tbody tr[data-ov-nest], td :is(a[href],button,input,select,textarea,[tabindex])';

/**
 * `nested`: the stop is a row and its own controls, so that Tab goes through them and then leaves the table; the arrows move between rows.
 */
export function useRowTabStop(regionRef: RefObject<HTMLElement | null>, nested: boolean): void {
  useLayoutEffect(() => {
    const region = regionRef.current!;
    // The one that last had the focus; the first while it is out of the window.
    let stop: EventTarget | null = null;
    const settle = () => {
      const controls = [...region.querySelectorAll<HTMLElement>(CONTROLS)];
      const at = Math.max(0, controls.indexOf(stop as HTMLElement));
      if (!nested) {
        applyStop(controls, at);
        return;
      }

      const row = controls[at]?.closest('tr');
      for (const control of controls) {
        const want = control.closest('tr') === row ? '0' : '-1';
        if (control.getAttribute('tabindex') !== want) {
          control.setAttribute('tabindex', want);
        }
      }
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
  }, [regionRef, nested]);
}
