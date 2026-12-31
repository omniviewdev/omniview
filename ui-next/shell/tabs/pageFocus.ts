import { focusEntry, focusSearch, requestEntry } from '@omniviewdev/kit';
import { useLayoutEffect, useRef } from 'react';
import type { PanelStore } from '../core/panel';
import type { HistoryDirection, TabId, TabResult, TabsStore } from '../core/tabs';
import { focusOf, withinChordTarget } from '../chords/router';
import { clearBodyFocus } from '../panel/bodyFocus';
import { openLayers } from '../swipe';

const ISLAND = '[data-shell-region="island"]';

/** Explicit return from another region, including dismissal of the bottom panel. */
export function focusShownPage(island = document.querySelector<HTMLElement>(ISLAND)): boolean {
  if (!island) {
    return false;
  }

  for (const slot of island.querySelectorAll<HTMLElement>('[data-page-slot]')) {
    if (slot.style.display !== 'none') {
      const layer = slot.querySelector('[data-page-layer="shown"]');
      if (layer && focusEntry(layer)) {
        return true;
      }
    }
  }

  const empty = island.querySelector('[data-page-empty]');
  if (empty && focusEntry(empty)) {
    return true;
  }

  island.focus({ preventScroll: true });
  return island.ownerDocument.activeElement === island;
}

/** The page on screen: the shown layer of a visible keep-alive slot (hidden slots hold layers too), else the empty window's page. */
function shownLayer(island: HTMLElement | null): Element | null {
  for (const slot of island?.querySelectorAll<HTMLElement>('[data-page-slot]') ?? []) {
    if (slot.style.display !== 'none') {
      const layer = slot.querySelector('[data-page-layer="shown"]');
      if (layer) {
        return layer;
      }
    }
  }

  // The empty window's page (Home with no tab open) is not a tab's layer: it is what the island shows.
  return island?.querySelector('[data-page-empty]') ?? null;
}

/** Whether an element is in the page's region: a keyboard that is there already follows the page by itself (`usePageEntry`). */
export const inPage = (node: Element | null): boolean => node?.closest(ISLAND) != null;

/**
 * The person went to this page: a tab chord, a row of the palette. The keyboard goes in from wherever it was, a shell of the bottom panel included, and waits in the page's region while the page has nothing yet that takes the keys. A session
 * that was still to take the keyboard (`panel`) lets go of it: they left it. This is the difference from a page that ARRIVES by itself (`usePageEntry`), which takes the keyboard from navigation only and never from a shell.
 */
export function enterPage(
  panel: PanelStore | undefined,
  island = document.querySelector<HTMLElement>(ISLAND),
): void {
  if (panel !== undefined) {
    clearBodyFocus(panel);
  }

  if (island === null || inPage(document.activeElement)) {
    return;
  }

  const layer = shownLayer(island);
  island.focus({ preventScroll: true });
  if (layer !== null) {
    requestEntry(layer);
  }
}

const FIELD = 'input, textarea, select, [contenteditable]:not([contenteditable="false"])';

type Step = { readonly direction: HistoryDirection; readonly went: (result: TabResult) => void };
/** The steps of a tab whose field was just left, and where in its history the tab was then. */
type Leaving = {
  readonly store: TabsStore;
  readonly tab: TabId;
  readonly at: number | undefined;
  readonly steps: Step[];
};
let leaving: Leaving | undefined;

export const canStep = (store: TabsStore, direction: HistoryDirection): boolean =>
  direction === 'back' ? store.canBack() : store.canForward();

const placeIn = (store: TabsStore, tab: TabId): number | undefined =>
  store.getSnapshot().tabs[tab]?.history.index;

/**
 * Goes Back or Forward in the tab on screen as a click on the arrow does, for a way that comes with the cursor still in a field: the field is left first. One may save what was typed then, some only a task later (the
 * kit's `closeAfterBlur`), mark its tab as edited, or open a question, which is answered first. With nowhere to go the field is not left. A terminal has nothing to save, and keeps the keyboard.
 * In that task the person may do something else. The step is of the tab they left the field in: it does not go where that tab is gone or is at another page, and a second step waits behind it. `went` is told of a step that
 * was seen, not of one in a tab that is no longer on screen.
 */
export function stepHistory(
  store: TabsStore,
  direction: HistoryDirection,
  went: Step['went'] = () => undefined,
): void {
  const { active: tab } = store.getSnapshot();
  if (tab === null) {
    return;
  }

  if (leaving?.store === store && leaving.tab === tab) {
    leaving.steps.push({ direction, went });
    return;
  }

  if (!canStep(store, direction)) {
    return;
  }

  const field = focusOf(document);
  if (
    !(field instanceof HTMLElement) ||
    !field.matches(FIELD) ||
    withinChordTarget(field, '.xterm')
  ) {
    went(store[direction]());
    return;
  }

  const before = openLayers(document);
  field.blur();
  const mine: Leaving = { store, tab, at: placeIn(store, tab), steps: [{ direction, went }] };
  leaving = mine;
  setTimeout(() => {
    if (leaving === mine) {
      leaving = undefined;
    }

    const asked = openLayers(document).some((layer) => !before.includes(layer));
    if (asked || placeIn(store, tab) !== mine.at) {
      return;
    }

    // A tab that keeps its page opens the earlier one beside it, and the next step is in what is on screen then.
    let of = tab;
    for (const step of mine.steps) {
      const seen = store.getSnapshot().active === of;
      const result = store[step.direction](of);
      if (seen) {
        of = store.getSnapshot().active ?? of;
        step.went(result);
      }
    }
  });
}

/** The regions that hold surfaces of their own, which `/` searches before the page when the focus is inside one. */
const OWN_SEARCH = '[data-shell-region="panel"], [data-shell-region="inspector"]';

/**
 * The search field a `/` asks for: the nearest surface around `from` that has one (the bottom panel, the right region), then the page on screen. Only the kit's `SearchField` counts (`focusSearch`). A page with no field
 * moves nothing, and the focus does not fall back to the page's frame: the key is for a field or for nothing. `from` is where the key was pressed; omit it for the page alone.
 */
export function focusPageSearch(
  from: Element | null = null,
  island = document.querySelector<HTMLElement>(ISLAND),
): boolean {
  const own = from?.closest(OWN_SEARCH);
  if (own && focusSearch(own)) {
    return true;
  }

  const layer = shownLayer(island);
  return layer !== null && focusSearch(layer);
}

/** Whether the page on screen has a search field that `focusPageSearch` can reach: what a command's availability says. */
export function hasPageSearch(island = document.querySelector<HTMLElement>(ISLAND)): boolean {
  return shownLayer(island)?.querySelector('input[data-ov-search]') != null;
}

/** Activity reconnects layout effects on reveal. A staged layer waits for release, not just mount. */
export function usePageEntry(shown: boolean, staged = false) {
  const ref = useRef<HTMLDivElement>(null);
  const cancelled = useRef(false);
  useLayoutEffect(() => {
    const doc = ref.current?.ownerDocument;
    if (!staged || !doc) {
      return;
    }

    cancelled.current = false;
    const controller = new AbortController();
    const cancel = (event: Event) => {
      // The region itself is where the keyboard waits for a page the person went to (`enterPage`): it is not a move away from it.
      if (
        event.type === 'focusin' &&
        event.target instanceof Element &&
        event.target.matches(ISLAND)
      ) {
        return;
      }

      cancelled.current = true;
      controller.abort();
    };

    for (const event of ['focusin', 'pointerdown', 'keydown']) {
      doc.addEventListener(event, cancel, { capture: true, signal: controller.signal });
    }

    return () => {
      controller.abort();
    };
  }, [staged]);
  useLayoutEffect(() => {
    const layer = ref.current;
    if (!shown || !layer) {
      return;
    }

    if (cancelled.current) {
      cancelled.current = false;
      return;
    }

    const doc = layer.ownerDocument;
    const active = doc.activeElement;
    // Only navigation chrome, a departing page or an unclaimed keyboard may yield to a page.
    if (active && active !== doc.body) {
      const navigation = active.closest(
        `${ISLAND}, [data-shell-region="sidebar"], [data-shell-region^="sidebar:"], [data-shell-region="rail"], [data-shell-region="topRow"], [data-shell-region="tabRow"]`,
      );
      if (
        !navigation ||
        layer.contains(active) ||
        active.closest('dialog, [role="dialog"], [role="alertdialog"], [role="menu"], [popover]')
      ) {
        return;
      }
    }

    return requestEntry(layer);
  }, [shown]);
  return ref;
}
