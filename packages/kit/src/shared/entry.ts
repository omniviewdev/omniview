// A surface may contain hidden alternatives and independent overlay controls. Only
// its own controls are candidates.
function* ownControls(root: Element, selector: string): Generator<HTMLElement> {
  for (const target of root.querySelectorAll<HTMLElement>(selector)) {
    if (target.matches(':disabled') || target.closest('[inert], [hidden], [aria-hidden="true"]')) {
      continue;
    }

    const overlay = target.closest(
      'dialog, [role="dialog"], [role="alertdialog"], [role="menu"], [popover]',
    );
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
    if (
      root.ownerDocument.activeElement === target ||
      target.contains(root.ownerDocument.activeElement)
    ) {
      return true;
    }
  }

  return false;
}

/** On what code gave the focus where no key asked for it: it draws no ring (`styles/base.css`) until the next key. */
const QUIET = 'data-ov-entered';

function keyed(element: Element | null): boolean {
  try {
    return element?.matches(':focus-visible') === true;
  } catch {
    return false;
  }
}

/** What the person last used in a document, once it is asked: a key or the pointer. */
const lastUsed = new WeakMap<Document, 'key' | 'pointer' | undefined>();

function byHand(doc: Document): 'key' | 'pointer' | undefined {
  if (!lastUsed.has(doc)) {
    lastUsed.set(doc, undefined);
    doc.addEventListener('pointerdown', () => lastUsed.set(doc, 'pointer'), true);
    doc.addEventListener(
      'keydown',
      ({ key }) => {
        if (!MODIFIERS.has(key)) {
          lastUsed.set(doc, 'key');
        }
      },
      true,
    );
  }

  return lastUsed.get(doc);
}

/** The documents in which what has the focus is quiet, with what ends that. */
const quietIn = new WeakMap<Document, () => void>();
const MODIFIERS = new Set(['Alt', 'CapsLock', 'Control', 'Fn', 'Meta', 'Shift']);

/** Until a person uses a key or presses something, the focus stays quiet wherever code hands it on: to a field that is drawn again, or back to this one as the window comes to the front. */
function enterQuietly(element: Element): void {
  const doc = element.ownerDocument;
  quietIn.get(doc)?.();
  let quiet = element;
  const follow = ({ target }: FocusEvent) => {
    if (target instanceof Element && target !== quiet) {
      quiet.removeAttribute(QUIET);
      quiet = target;
      quiet.setAttribute(QUIET, '');
    }
  };

  const end = () => {
    quiet.removeAttribute(QUIET);
    doc.removeEventListener('focusin', follow, true);
    doc.removeEventListener('pointerdown', end, true);
    doc.removeEventListener('keydown', key, true);
    quietIn.delete(doc);
  };

  const key = (event: KeyboardEvent) => {
    if (!MODIFIERS.has(event.key)) {
      end();
    }
  };

  quietIn.set(doc, end);
  element.setAttribute(QUIET, '');
  doc.addEventListener('focusin', follow, true);
  doc.addEventListener('pointerdown', end, true);
  doc.addEventListener('keydown', key, true);
}

/** Enter a page now or when its content appears. Return the cleanup for the owning layout effect. Any user interaction cancels pending entry. */
export function requestEntry(root: Element): (() => void) | undefined {
  return requestFocus(root, focusEntry);
}

export function requestFocus(
  root: Element,
  enter: (surface: Element) => boolean,
): (() => void) | undefined {
  const doc = root.ownerDocument;
  // A press brought the person here: the field that waits for their words has a caret, and a ring only once they use a key.
  // A key that closed what had the focus leaves it with nobody: it was a key all the same.
  const { activeElement } = doc;
  const last = byHand(doc);
  const byKey =
    activeElement === null || activeElement === doc.body ? last === 'key' : keyed(activeElement);
  const go = () => {
    const there = enter(root);
    if (there && !byKey && doc.activeElement !== null) {
      enterQuietly(doc.activeElement);
    }

    return there;
  };

  if (go()) {
    return undefined;
  }

  const observer = new MutationObserver(() => {
    if (go()) {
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
    attributeFilter: [
      'disabled',
      'hidden',
      'inert',
      'aria-hidden',
      'aria-selected',
      'data-page-entry',
      'data-ov-entry-pending',
      'data-ov-collection-body',
    ],
  });
  return stop;
}

/**
 * The search field of a surface as a shortcut hint names it: the first candidate `focusSearch` tries. A candidate is a `SearchField` input (it carries `data-ov-search`) that is not disabled,
 * not inert or hidden by attribute, and not inside a nested dialog, menu or popover of the surface. It reads attributes only: no layout, no focus.
 */
export function searchTarget(root: Element): HTMLInputElement | null {
  const first = ownControls(root, 'input[data-ov-search]').next();
  return first.done === true ? null : (first.value as HTMLInputElement);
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
  return (
    tryFocus(root, '[data-page-entry]:not([data-page-entry="false"])') ||
    tryFocus(
      root,
      '[data-ov-search-lane] [data-ov-search], [data-ov-block="toolbar"] [data-ov-search]',
    ) ||
    tryFocus(root, '[role="tab"][aria-selected="true"]') ||
    tryFocus(
      root,
      '[data-ov-collection-body], [data-ov-part="graph-canvas"] [aria-roledescription="graph"][tabindex="0"]',
    ) ||
    tryFocus(
      root,
      '[data-ov-part="view-frame"]:not([data-ov-entry-pending]) > [data-ov-part="view-frame-body"][tabindex="0"]',
    )
  );
}
