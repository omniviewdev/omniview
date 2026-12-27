import { focusEntry, focusSearch, requestEntry } from '@omniviewdev/kit';
import { useLayoutEffect, useRef } from 'react';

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

/** The regions that hold surfaces of their own, which `/` searches before the page when the focus is inside one. */
const OWN_SEARCH = '[data-shell-region="panel"], [data-shell-region="inspector"]';

/**
 * The search field a `/` asks for: the nearest surface around `from` that has one (the bottom panel, the right region), then the page on screen. Only the kit's `SearchField` counts (`focusSearch`). A page with no field
 * moves nothing, and the focus does not fall back to the page's frame: the key is for a field or for nothing. `from` is where the key was pressed; omit it for the page alone.
 */
export function focusPageSearch(from: Element | null = null, island = document.querySelector<HTMLElement>(ISLAND)): boolean {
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
    const cancel = () => {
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
      const navigation = active.closest(`${ISLAND}, [data-shell-region="sidebar"], [data-shell-region^="sidebar:"], [data-shell-region="rail"], [data-shell-region="topRow"]`);
      if (!navigation || layer.contains(active) || active.closest('dialog, [role="dialog"], [role="alertdialog"], [role="menu"], [popover]')) {
        return;
      }
    }

    return requestEntry(layer);
  }, [shown]);
  return ref;
}
