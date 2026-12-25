import { createContext, useLayoutEffect, type RefObject } from 'react';

type Suspended = { readonly dialog: HTMLDialogElement; readonly focus: HTMLElement | null };

/** The layer a page is drawn in, for a part of the page that hides the rest of it (`HeldPage`). */
export const PageSurfaceContext = createContext<RefObject<Element | null>>({ current: null });

/** The dialogs of each surface that wait to be opened again. */
const left = new WeakMap<Element, readonly Suspended[]>();

/** Dialogs this file closed, whose `close` event is not the page's: to the page the dialog is still open. */
const quiet = new WeakSet<EventTarget>();

function onClose(event: Event) {
  if (event.target !== null && quiet.delete(event.target)) {
    event.stopImmediatePropagation();
  }
}

function close(dialog: HTMLDialogElement) {
  quiet.add(dialog);
  dialog.close();
}

/** Whether a dialog is in a part of the window that is not on screen. React's `Activity` hides with an inline `display`, and a page that is held or waits is `inert`. */
function isAway(dialog: Element): boolean {
  for (let at: Element | null = dialog; at !== null; at = at.parentElement) {
    if (at.hasAttribute('inert') || at.hasAttribute('hidden') || (at instanceof HTMLElement && at.style.display === 'none')) {
      return true;
    }
  }

  return false;
}

/** Takes modal dialogs of a surface out of the browser's top layer. They stay in the document with what was entered in them. */
function suspend(surface: Element, dialogs: readonly HTMLDialogElement[]) {
  if (dialogs.length === 0) {
    return;
  }

  const { activeElement, defaultView } = surface.ownerDocument;
  const focus = activeElement instanceof HTMLElement ? activeElement : null;
  // An outer dialog comes before the one it holds. Of two side by side, the one with the focus is on top.
  const open = [...dialogs.filter((dialog) => !dialog.contains(focus)), ...dialogs.filter((dialog) => dialog.contains(focus))];
  // The event comes in a later task. Adding the same listener again adds none.
  defaultView?.addEventListener('close', onClose, { capture: true });
  for (const dialog of [...open].reverse()) {
    close(dialog);
  }

  left.set(surface, [...(left.get(surface) ?? []), ...open.map((dialog) => ({ dialog, focus: dialog.contains(focus) ? focus : null }))]);
}

const modalsOf = (surface: Element) => [...surface.querySelectorAll<HTMLDialogElement>('dialog:modal')];

/** Suspends all of a surface. The ref is read now: where a part of the page asks, the element of the page is attached only after the part's first effect. */
function leave({ current }: RefObject<Element | null>) {
  if (current !== null) {
    suspend(current, modalsOf(current));
  }
}

/** Opens those that are on screen again, each above the one before it, and gives the focus back to the control that had it. */
function resume(surface: Element) {
  const waiting = (left.get(surface) ?? []).filter(({ dialog }) => dialog.isConnected);
  const back = waiting.filter(({ dialog }) => !isAway(dialog));
  left.set(surface, waiting.filter((suspended) => !back.includes(suspended)));
  // A dialog's own effect may have opened it already, an inner one before the one that holds it.
  for (const { dialog } of back.filter(({ dialog }) => dialog.open).reverse()) {
    close(dialog);
  }

  for (const { dialog } of back) {
    dialog.showModal();
  }

  back.at(-1)?.focus?.focus({ preventScroll: true });
}

/** Surfaces that are watched for a dialog that code of a hidden page opens: it waits as the others do. */
const watched = new WeakSet<Element>();

function watch(surface: Element) {
  if (!watched.has(surface)) {
    watched.add(surface);
    new MutationObserver(() => {
      suspend(surface, modalsOf(surface).filter(isAway));
    }).observe(surface, { subtree: true, attributes: true, attributeFilter: ['open'] });
  }
}

/**
 * A modal dialog holds the window only while the surface it was opened in is on screen. The browser makes everything else inert for a modal, also one that is not drawn (`display: none`), so a dialog in a hidden tab leaves a
 * window that answers nothing. The same goes for a page whose connection is held. It is suspended when its surface leaves the screen and is back when the surface is, with what was entered. This holds for every dialog, whichever kit version or element the page drew it with.
 * Menus and popovers are not modal: they make nothing inert.
 *
 * A layout effect's cleanup runs before the effects of the page that is shown next, which may take the focus or open a dialog.
 */
export function useSuspendedModals(surface: RefObject<Element | null>, shown: boolean) {
  useLayoutEffect(() => {
    if (surface.current !== null) {
      watch(surface.current);
      suspend(surface.current, modalsOf(surface.current).filter(isAway));
      if (shown) {
        resume(surface.current);
      }
    }

    return shown ? () => {
      leave(surface);
    } : undefined;
  }, [surface, shown]);
}
