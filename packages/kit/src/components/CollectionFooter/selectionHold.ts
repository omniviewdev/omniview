import { useLayoutEffect, useRef, type FocusEvent, type RefObject } from 'react';

/** The part of a collection's footer that the end of a selection takes away with it, and so the place focus can be lost from. */
const SELECTION = '[data-ov-selection]';

export type SelectionHold = {
  /** The selection part that holds the focus (Clear selection, or the commands), or none. It stays set when the focused control leaves the page. */
  readonly held: RefObject<Element | null>;
  readonly onFocus: (event: FocusEvent<HTMLElement>) => void;
  readonly onBlur: (event: FocusEvent<HTMLElement>) => void;
};

/**
 * Follows where the focus is inside `root`: on one of the selection's controls, which the end of the selection takes away with it. When `holding` turns false
 * while the focus was held and nothing took it, `lost` is told, with `root`, where the focus has to go. `report` false lets go of the hold without telling
 * (another owner of the same controls tells); it is for a root that is not the footer's own lane.
 */
export function useSelectionHold(
  root: RefObject<HTMLElement | null>,
  holding: boolean,
  lost: ((root: HTMLElement) => void) | undefined,
  report = true,
): SelectionHold {
  const held = useRef<Element | null>(null);
  // The callback of the selection that is held: the caller may drop `selection` altogether to end it, and the handoff still belongs to the selection that ended.
  const latest = useRef(lost);
  const onFocus = (event: FocusEvent<HTMLElement>) => {
    held.current = (event.target as Element).closest(SELECTION);
  };

  const onBlur = (event: FocusEvent<HTMLElement>) => {
    // Focus that went into the menu a control of the selection opened is still the selection's: ending it takes the control and the menu away together.
    if (
      event.target.getAttribute('aria-expanded') === 'true' &&
      event.relatedTarget?.closest('[data-ov-menu-popup]') != null
    ) {
      return;
    }

    if (event.relatedTarget !== null) {
      held.current = null;
      return;
    }

    // A blur with nowhere to go is a click on nothing, or the control leaving the page with the selection: only the first lets go of the hold.
    const target = event.target as Element;
    queueMicrotask(() => {
      if (target.isConnected) {
        held.current = null;
      }
    });
  };

  useLayoutEffect(() => {
    if (holding) {
      latest.current = lost;
      return;
    }

    const had = held.current !== null;
    held.current = null;
    const active = document.activeElement;
    if (had && report && root.current !== null && (active === null || active === document.body)) {
      latest.current?.(root.current);
    }
  }, [holding, lost, report, root]);

  return { held, onFocus, onBlur };
}
