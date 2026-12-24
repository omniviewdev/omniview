import { useLayoutEffect, type RefObject } from 'react';

/**
 * Keeps the keyboard in the right region when the control that had the focus inside it is removed. A record replaced in place may have no control where the old one had it (its primary command), and the browser then drops the focus to the document while the
 * region stays: the person loses their place. The focus goes to the region's own element, as it does when the region opens. Only a focus that the region held and that the removal displaced is given: one that was outside the region (the usual replacement, made from the page)
 * or that the person had already left (a click on the blank page) is left where it is. No two engines tell a removal alike (one fires a blur before it, another none), so the control that has the focus is followed (`focusin`) and a MutationObserver says when it left the
 * document; a `focusout` that is no removal, a control still on the page that no longer has the focus, makes the region forget it.
 */
export function useKeptFocus(region: RefObject<HTMLElement | null>): void {
  useLayoutEffect(() => {
    const aside = region.current;
    if (aside === null) {
      return undefined;
    }

    let held: EventTarget | null = null;
    const entered = (event: FocusEvent) => {
      held = event.target;
    };

    const left = () => {
      queueMicrotask(() => {
        if (held instanceof Node && held.isConnected && document.activeElement !== held) {
          held = null;
        }
      });
    };

    const watcher = new MutationObserver(() => {
      if (held instanceof Node && !held.isConnected) {
        held = null;
        if (document.activeElement === document.body || document.activeElement === null) {
          aside.focus({ preventScroll: true });
        }
      }
    });

    aside.addEventListener('focusin', entered);
    aside.addEventListener('focusout', left);
    watcher.observe(aside, { childList: true, subtree: true });
    return () => {
      aside.removeEventListener('focusin', entered);
      aside.removeEventListener('focusout', left);
      watcher.disconnect();
    };
  }, [region]);
}
