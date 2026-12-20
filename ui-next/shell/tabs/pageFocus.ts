import { focusEntry, requestEntry } from '@omniviewdev/kit';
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

/** Activity reconnects layout effects on reveal. A staged layer waits for release, not just mount. */
export function usePageEntry(shown: boolean) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const layer = ref.current;
    if (!shown || !layer) {
      return;
    }

    const doc = layer.ownerDocument;
    const active = doc.activeElement;
    // Only navigation chrome, a departing page or an unclaimed keyboard may yield to a page.
    if (active && active !== doc.body) {
      const navigation = active.closest(`${ISLAND}, [data-shell-region="sidebar"], [data-shell-region="rail"], [data-shell-region="topRow"]`);
      if (!navigation || layer.contains(active) || active.closest('dialog, [role="dialog"], [role="alertdialog"], [role="menu"], [popover]')) {
        return;
      }
    }

    return requestEntry(layer);
  }, [shown]);
  return ref;
}
