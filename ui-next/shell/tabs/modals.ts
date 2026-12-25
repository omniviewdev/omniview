import { useLayoutEffect, type RefObject } from 'react';

type Suspended = { readonly dialog: HTMLDialogElement; readonly focus: HTMLElement | null };

/** What a surface that is not on screen will open again. */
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

/** Takes the modal dialogs of a surface out of the browser's top layer. They stay in the document with what was entered in them. */
function suspend(surface: Element): Suspended[] {
  const { activeElement, defaultView } = surface.ownerDocument;
  const focus = activeElement instanceof HTMLElement ? activeElement : null;
  // An outer dialog comes before the one it holds. Of two side by side, the one with the focus is on top.
  const dialogs = [...surface.querySelectorAll<HTMLDialogElement>('dialog:modal')];
  const open = [...dialogs.filter((dialog) => !dialog.contains(focus)), ...dialogs.filter((dialog) => dialog.contains(focus))];
  if (open.length > 0) {
    // The event comes in a later task. Adding the same listener again adds none.
    defaultView?.addEventListener('close', onClose, { capture: true });
  }

  for (const dialog of [...open].reverse()) {
    close(dialog);
  }

  return open.map((dialog) => ({ dialog, focus: dialog.contains(focus) ? focus : null }));
}

/** Opens them again, each above the one before it, and gives the focus back to the control that had it. */
function resume(suspended: readonly Suspended[]) {
  const kept = suspended.filter(({ dialog }) => dialog.isConnected);
  // A dialog's own effect may have opened it already, an inner one before the one that holds it.
  for (const { dialog } of kept.filter(({ dialog }) => dialog.open).reverse()) {
    close(dialog);
  }

  for (const { dialog } of kept) {
    dialog.showModal();
  }

  kept.at(-1)?.focus?.focus({ preventScroll: true });
}

/**
 * A modal dialog holds the window only while the surface it was opened in is on screen. The browser makes everything else inert for a modal, also one that is not drawn (`display: none`), so a dialog in a hidden tab leaves a
 * window that answers nothing. It is suspended when its surface leaves the screen and is back when the surface is, with what was entered. This holds for every dialog, whichever kit version or element the page drew it with.
 * Menus and popovers are not modal: they make nothing inert.
 *
 * A layout effect's cleanup runs before the effects of the page that is shown next, which may take the focus or open a dialog.
 */
export function useSuspendedModals(surface: RefObject<Element | null>, shown: boolean) {
  useLayoutEffect(() => {
    const element = surface.current;
    if (!shown || element === null) {
      return undefined;
    }

    resume(left.get(element) ?? []);
    left.delete(element);
    return () => {
      left.set(element, suspend(element));
    };
  }, [surface, shown]);
}
