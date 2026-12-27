import type { MouseEvent } from 'react';

const CONTROL = 'a[href], button, input, select, textarea, label, summary, [role="button"], [role="link"], [role="checkbox"], [role="switch"], [role="menuitem"], [contenteditable="true"]';
/** The controls whose own answer to a press is the browser's: preventing it would undo a tick, or keep a link from opening. */
const ANSWERED = 'a[href], input, select, textarea, label, summary';

/**
 * Whether a press is that of the part that hears it, and not of a control that the part holds (a button in the meta of a row) or of what such a control drew elsewhere (its menu). A press on a control inside a link would also follow the
 * link's address, which is prevented here.
 */
export function ownPress(event: MouseEvent<HTMLElement>): boolean {
  const { target, currentTarget } = event;
  if (!(target instanceof Element) || !currentTarget.contains(target)) {
    return false;
  }

  const control = target.closest(CONTROL);
  if (control === null || control === currentTarget || !currentTarget.contains(control)) {
    return true;
  }

  if (currentTarget instanceof HTMLAnchorElement && !control.matches(ANSWERED)) {
    event.preventDefault();
  }

  return false;
}
