import { focusPage } from '../panel/focus';

// Where the focus goes when the palette closes (ch05 "Escape closes command search and restores invoker"; ch16 S144). The palette takes the keyboard when it opens, so the element that had it is
// remembered at that moment and given it back when the palette closes. When that element is gone (a tab a command closed, a control that was removed) or cannot take the focus, the page takes
// it: an action never leaves the focus on the body. The Search control focuses itself when it is pressed (a Mac browser does not focus a button it was clicked on), so the element that
// opened the palette is the one that had the focus in every engine. A focus that was sent somewhere while the palette closed (a command that opens the panel puts it there) stays where it was sent.

export type Remembered = { readonly element: HTMLElement | null };

/** What has the focus now, if it is an element the user can come back to: not the body, which is where the focus is when nothing has it. */
export function rememberFocus(): Remembered {
  const { activeElement } = document;
  return { element: activeElement instanceof HTMLElement && activeElement !== document.body && activeElement !== document.documentElement ? activeElement : null };
}

const ARRIVAL_FOCUS = 'data-shell-arrival-focus';

function clearArrivalFocus(this: HTMLElement): void {
  this.removeAttribute(ARRIVAL_FOCUS);
  this.removeEventListener('blur', clearArrivalFocus);
  this.removeEventListener('focus', clearArrivalFocus);
}

/**
 * Gives lost focus back to the remembered element, or to the page when that element cannot take focus. It leaves an intentional transfer to another element alone.
 * When the palette reuses an open tab, restore its tabpanel without the arrival outline, keeping the next Tab in the same keyboard order.
 */
export function restoreFocus({ element }: Remembered, reusedTab = false): void {
  const { activeElement } = document;
  const quietArrival = reusedTab && element?.matches('[data-shell-region="island"] [role="tabpanel"]') === true;
  if (activeElement !== null && activeElement !== document.body && activeElement !== document.documentElement && !(quietArrival && activeElement === element)) {
    return;
  }

  if (element?.isConnected === true) {
    if (quietArrival) {
      if (element.hasAttribute(ARRIVAL_FOCUS)) {
        clearArrivalFocus.call(element);
      }

      element.setAttribute(ARRIVAL_FOCUS, '');
    }

    if (activeElement !== element) {
      element.focus({ preventScroll: true });
    }

    if (document.activeElement === element) {
      if (quietArrival) {
        element.addEventListener('blur', clearArrivalFocus);
        // A kept panel can be hidden without a blur. Its next focus must show the regular indicator.
        element.addEventListener('focus', clearArrivalFocus);
      }

      return;
    }

    if (quietArrival) {
      element.removeAttribute(ARRIVAL_FOCUS);
    }
  }

  focusPage();
}
