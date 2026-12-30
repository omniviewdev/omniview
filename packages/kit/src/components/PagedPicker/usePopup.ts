import {
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
  type RefObject,
} from 'react';
import { focusSearch } from '../../shared/entry';
import { fadeOut } from '../../shared/fadeOut';
import { MARGIN, placeMenu, type MenuPlacement } from '../Menu/placement';

export type PopupPlacement = MenuPlacement & { readonly width: number };

type PopupOptions = {
  /** The control the popup opens from: it is placed against it, and a press or a scroll of it is not "something else". */
  readonly anchor: RefObject<HTMLElement | null>;
  /** The width the popup wants, in px. It is as wide as its anchor when that is wider, and never wider than the window. */
  readonly width: number;
  /** Enter the search once placed, or the list or panel when there is no search. Previews do not take focus. */
  readonly focus?: boolean | undefined;
  readonly list?: RefObject<HTMLElement | null> | undefined;
  /** Something else was used: a press or the focus outside the popup and its anchor. The focus is where the reader put it. */
  readonly onAway: () => void;
  /** The popup is placed again when this changes: what it holds changed its height. */
  readonly layoutKey: unknown;
  /** The edge of the anchor the popup lines up with: its start (default) or its end. */
  readonly align?: 'start' | 'end' | undefined;
};

/**
 * What a popup of the kit does round its content: it goes into the top layer (so it works inside a dialog and is not cut by an ancestor), it is placed against its anchor with the menus' placement, and it goes when something else is
 * used. A popup in an engine without the Popover API is a fixed box. The popup is drawn only once it is placed: until then `placement` is undefined, and the focus goes in when it is not.
 */
export function usePopup({
  anchor,
  width,
  onAway,
  layoutKey,
  align = 'start',
  focus = true,
  list,
}: PopupOptions) {
  const popup = useRef<HTMLDivElement>(null);
  const [placement, setPlacement] = useState<PopupPlacement>();
  const away = useEffectEvent(onAway);

  // Into the top layer first, before anything is measured: a popup that is not shown has no box.
  useLayoutEffect(() => {
    const element = popup.current;
    if (
      element !== null &&
      element.isConnected &&
      element.hasAttribute('popover') &&
      !element.matches(':popover-open')
    ) {
      element.showPopover();
    }

    return () => {
      if (element !== null) {
        fadeOut(element);
      }
    };
  }, []);

  // Measured and placed: from what the anchor and the window are now, and from the popup's own height.
  const place = useEffectEvent(() => {
    const element = popup.current;
    const trigger = anchor.current;
    if (element === null || trigger === null) {
      return;
    }

    const doc = element.ownerDocument;
    const win = doc.defaultView;
    const viewport = doc.documentElement;
    const rect = trigger.getBoundingClientRect();
    const wide = Math.min(
      Math.max(width, Math.round(rect.width)),
      Math.max(0, viewport.clientWidth - 2 * MARGIN),
    );
    // The popup's own height is what is measured: the list inside it has a height that follows the window (its stylesheet), so it is never cut by a height this gives it.
    const placed = placeMenu(
      { kind: 'trigger', rect, align },
      { width: wide, height: element.getBoundingClientRect().height },
      { width: viewport.clientWidth, height: viewport.clientHeight },
      win?.getComputedStyle(element).direction === 'rtl',
    );
    const next: PopupPlacement = { ...placed, width: wide };
    setPlacement((previous) =>
      previous?.side === next.side &&
      previous.left === next.left &&
      previous.top === next.top &&
      previous.width === next.width
        ? previous
        : next,
    );
  });
  useLayoutEffect(() => {
    place();
  }, [anchor, width, layoutKey, align]);

  // The popup goes when something else is used: the focus is not taken back then, it is where the reader put it. When the page moves under it (a scroll that moves the anchor, the window changing size) it is placed
  // again and stays open: what the user was doing is not finished by that, and it is not applied.
  useEffect(() => {
    const element = popup.current;
    const trigger = anchor.current;
    if (element === null || trigger === null) {
      return undefined;
    }

    const doc = element.ownerDocument;
    const win = doc.defaultView;
    if (win === null) {
      return undefined;
    }

    const outside = (event: Event) => {
      const { target } = event;
      if (!(target instanceof Node && (element.contains(target) || trigger.contains(target)))) {
        away();
      }
    };

    const scroll = (event: Event) => {
      // The scroll of a list inside the popup moves nothing; a scroll of the page, or of what holds the anchor, moves the anchor.
      if (
        event.target === doc ||
        (event.target instanceof Node && event.target.contains(trigger))
      ) {
        place();
      }
    };

    const resize = () => {
      place();
    };

    win.addEventListener('pointerdown', outside, true);
    win.addEventListener('scroll', scroll, true);
    win.addEventListener('resize', resize);
    doc.addEventListener('focusin', outside);
    return () => {
      win.removeEventListener('pointerdown', outside, true);
      win.removeEventListener('scroll', scroll, true);
      win.removeEventListener('resize', resize);
      doc.removeEventListener('focusin', outside);
    };
  }, [anchor]);

  const placed = placement !== undefined;
  useLayoutEffect(() => {
    const element = popup.current;
    if (
      placed &&
      focus &&
      element &&
      !element.contains(element.ownerDocument.activeElement) &&
      !focusSearch(element)
    ) {
      (list?.current ?? element).focus({ preventScroll: true });
    }
  }, [placed, focus, list]);

  return { popup, placement };
}
