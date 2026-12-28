import type { RefObject } from 'react';
import { useChordRoute, withinChordTarget } from './chords/router';
import { isPageSearchKey, type Keymap } from './core/keymap/keymap';
import { cycle, escapeTarget } from './core/regions';
import { focusPageSearch, focusShownPage } from './tabs/pageFocus';

// The keyboard between the shell's regions (ch16 S12): F6 and Shift+F6 cycle them in reading order, Escape from any region but the page
// returns the focus to the page. Reading order is the DOM order, and the DOM says what is a region and where its focus goes:
//   data-shell-region="<id>"  a region that F6 visits
//   data-shell-focus          the element inside it (or itself) that takes the focus, set by whoever owns that element
// A region with no such element, or one that is hidden or inert, is not visited.
// The right region (LH4b) is the one region Escape does not leave: from inside it, Escape asks the region's owner to close it (the shell does not close it) and the focus goes where the region's own cleanup sends it.
// A key that a menu or a field inside took was prevented and never gets here; a dialog or a popover inside has its own Escape, which is not this one.
// The page's search key (`/`, fixed: `isPageSearchKey`, not a scheme row) shares the route: the router leaves a key with no modifier to a text field, a terminal and an editor, and to a dialog or a menu, so it only gets here from a part that takes no text.

const PAGE = 'island';
const INSPECTOR = 'inspector';

/** What a key asks of the window beyond a move of the focus. */
type Ask = 'close-inspector';

type Stop = { readonly id: string; readonly target: HTMLElement };

function stopsOf(root: HTMLElement): Stop[] {
  const stops: Stop[] = [];
  for (const region of root.querySelectorAll<HTMLElement>('[data-shell-region]')) {
    const id = region.dataset.shellRegion;
    const target = region.matches('[data-shell-focus]')
      ? region
      : region.querySelector<HTMLElement>('[data-shell-focus]');
    if (id !== undefined && target !== null && region.closest('[inert], [hidden]') === null) {
      stops.push({ id, target });
    }
  }

  return stops;
}

/** The region the focus sits in, or undefined when it sits outside the shell. */
function regionOf(root: HTMLElement, node: EventTarget | null): string | undefined {
  if (!(node instanceof Element)) {
    return undefined;
  }

  const region = node.closest<HTMLElement>('[data-shell-region]');
  return region !== null && root.contains(region) ? region.dataset.shellRegion : undefined;
}

function move(event: KeyboardEvent, target: HTMLElement | undefined): void {
  if (target !== undefined) {
    event.preventDefault();
    if (target.dataset.shellRegion === PAGE) {
      focusShownPage(target);
    } else {
      target.focus();
    }
  }
}

function onKeyDown(
  root: HTMLElement,
  event: KeyboardEvent,
  target: Element | null,
  keymap: Keymap,
): Ask | undefined {
  const command = keymap.route('regions', event)?.command;
  if (isPageSearchKey(event)) {
    // A fixed key (`isPageSearchKey`). It is taken only when the page has a field to go to: on a page with none the key is left alone, so an action a plugin bound to `/` (the `actions` route runs after this one) or the page's own handling still gets it. Where there is a field the host wins: this route runs first and prevents the default.
    if (focusPageSearch(target)) {
      event.preventDefault();
    }
  } else if (command === 'host.region.next' || command === 'host.region.previous') {
    const stops = stopsOf(root);
    const next = cycle(
      stops.map((stop) => stop.id),
      regionOf(root, event.target),
      command === 'host.region.previous' ? -1 : 1,
    );
    move(event, stops.find((stop) => stop.id === next)?.target);
  } else if (
    command === 'host.region.escape' &&
    !withinChordTarget(target, 'dialog, [role="dialog"], [popover]')
  ) {
    const region = regionOf(root, event.target);
    if (region === INSPECTOR) {
      event.preventDefault();
      return 'close-inspector';
    }

    const destination = escapeTarget(region, PAGE);
    move(event, stopsOf(root).find((stop) => stop.id === destination)?.target);
  }

  return undefined;
}

/**
 * F6 works from anywhere in the window, including from nothing focused (it enters
 * the first region). Escape in the right region asks its owner to close it.
 */
export function useRegionKeys(
  root: RefObject<HTMLElement | null>,
  closeInspector?: () => void,
): void {
  useChordRoute('regions', (event, { target, keymap }) => {
    const element = root.current;
    if (element !== null && onKeyDown(element, event, target, keymap) === 'close-inspector') {
      closeInspector?.();
    }
  });
}
