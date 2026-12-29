import { useLayoutEffect, type RefObject } from 'react';
import { applyStop } from '../RovingGroup/roving';

// The controls of a table's rows as one Tab stop. A list of a hundred rows would else be some hundreds of stops, and nothing after it could be reached by Tab. It writes `tabindex` and nothing else, and React is told of none of it; the keys
// that move between the controls are `useRowArrows`.

// The rows of a nested table take the focus too, and are of the same stop.
const CONTROLS = 'tbody tr[data-ov-nest], td :is(a[href],button,input,select,textarea,[tabindex])';

/**
 * `nested`: the stop is a row and its own controls, so that Tab goes through them and then leaves the table; the arrows move between rows.
 * While the focus is elsewhere the stop is in the table's current row (`DataTableProps.current`), if that row is mounted: a person who tabs in arrives at what is shown. Nothing is scrolled.
 */
export function useRowTabStop(regionRef: RefObject<HTMLElement | null>, nested: boolean): void {
  useLayoutEffect(() => {
    const region = regionRef.current!;
    // The one that last had the focus; the first while it is out of the window.
    let stop: EventTarget | null = null;
    const settle = () => {
      const controls = [...region.querySelectorAll<HTMLElement>(CONTROLS)];
      let at = controls.indexOf(stop as HTMLElement);
      const focused = region.ownerDocument.activeElement;
      const current =
        focused !== region && region.contains(focused)
          ? null
          : region.querySelector('tbody tr[aria-current]');
      if (current !== null && controls[at]?.closest('tr') !== current) {
        const there = controls.findIndex((control) => control.closest('tr') === current);
        at = there < 0 ? at : there;
      }

      at = Math.max(0, at);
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

    // The focus leaves the rows: what Tab comes back to is settled again.
    const onBlur = (event: FocusEvent) => {
      const next = event.relatedTarget as Node | null;
      if (next === null || next === region || !region.contains(next)) {
        settle();
      }
    };

    settle();
    const observer = new MutationObserver(settle);
    observer.observe(region, { childList: true, subtree: true, attributeFilter: ['aria-current'] });
    region.addEventListener('focusin', onFocus);
    region.addEventListener('focusout', onBlur);
    return () => {
      observer.disconnect();
      region.removeEventListener('focusin', onFocus);
      region.removeEventListener('focusout', onBlur);
    };
  }, [regionRef, nested]);
}
