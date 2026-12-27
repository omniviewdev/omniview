// A surface may contain hidden alternatives and independent overlay controls. Only
// its own controls are candidates.
function* ownControls(root: Element, selector: string): Generator<HTMLElement> {
  for (const target of root.querySelectorAll<HTMLElement>(selector)) {
    if (target.matches(':disabled') || target.closest('[inert], [hidden], [aria-hidden="true"]')) {
      continue;
    }

    const overlay = target.closest('dialog, [role="dialog"], [role="alertdialog"], [role="menu"], [popover]');
    if (overlay && overlay !== root && root.contains(overlay)) {
      continue;
    }

    yield target;
  }
}

// The browser makes the final visibility check.
export function tryFocus(root: Element, selector: string): boolean {
  for (const target of ownControls(root, selector)) {
    target.focus({ preventScroll: true });
    if (root.ownerDocument.activeElement === target || target.contains(root.ownerDocument.activeElement)) {
      return true;
    }
  }

  return false;
}

/** Enter a page now or when its content appears. Return the cleanup for the owning layout effect. Any user interaction cancels pending entry. */
export function requestEntry(root: Element): (() => void) | undefined {
  return requestFocus(root, focusEntry);
}

export function requestFocus(root: Element, enter: (surface: Element) => boolean): (() => void) | undefined {
  if (enter(root)) {
    return undefined;
  }

  const doc = root.ownerDocument;
  const observer = new MutationObserver(() => {
    if (enter(root)) {
      stop();
    }
  });
  function stop() {
    observer.disconnect();
    doc.removeEventListener('focusin', stop, true);
    doc.removeEventListener('pointerdown', stop, true);
    doc.removeEventListener('keydown', stop, true);
  }

  doc.addEventListener('focusin', stop, true);
  doc.addEventListener('pointerdown', stop, true);
  doc.addEventListener('keydown', stop, true);
  observer.observe(root, {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ['disabled', 'hidden', 'inert', 'aria-hidden', 'aria-selected', 'data-page-entry', 'data-ov-entry-pending', 'data-ov-collection-body'],
  });
  return stop;
}

/**
 * The search field of a surface as a shortcut hint names it: the first candidate `focusSearch` tries. A candidate is a `SearchField` input (it carries `data-ov-search`) that is not disabled,
 * not inert or hidden by attribute, and not inside a nested dialog, menu or popover of the surface. It reads attributes only: no layout, no focus.
 */
export function searchTarget(root: Element): HTMLInputElement | null {
  const first = ownControls(root, 'input[data-ov-search]').next();
  return first.done === true ? null : first.value as HTMLInputElement;
}

/**
 * Focus and select the search field of a surface: a popup, a sheet or a page. The field is the one `SearchField` draws (it carries `data-ov-search`), so a surface needs no code of its own to have one.
 * Fields inside a nested dialog, menu or popover of the surface are not the surface's. Returns false, and moves nothing, when the surface has none that can take the focus.
 */
export function focusSearch(root: Element): boolean {
  if (!tryFocus(root, 'input[data-ov-search]')) {
    return false;
  }

  (root.ownerDocument.activeElement as HTMLInputElement).select();
  return true;
}

/**
 * Move the keyboard into a page or panel, without scrolling it. Toolbars supply
 * their search field automatically. Mark a custom primary control with
 * `data-page-entry=""`. A section strip or scrollable view is the fallback;
 * unrelated inputs and action buttons are never inferred as entry targets.
 * Returns false when the surface has no available target.
 */
export function focusEntry(root: Element): boolean {
  return tryFocus(root, '[data-page-entry]:not([data-page-entry="false"])')
    || tryFocus(root, '[data-ov-search-lane] [data-ov-search], [data-ov-block="toolbar"] [data-ov-search]')
    // A page that draws no strip of tabs says so: its heading takes the place of the selected tab.
    || tryFocus(root, '[data-page-entry-heading] h1[tabindex="-1"]')
    || tryFocus(root, '[role="tab"][aria-selected="true"]')
    || tryFocus(root, '[data-ov-collection-body], [data-ov-part="graph-canvas"] [aria-roledescription="graph"][tabindex="0"]')
    || tryFocus(root, '[data-ov-part="view-frame"]:not([data-ov-entry-pending]) > [data-ov-part="view-frame-body"][tabindex="0"]');
}
