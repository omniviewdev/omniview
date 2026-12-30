import { createContext, useInsertionEffect, useLayoutEffect, useRef, type RefObject } from 'react';

type Holder = { mounted: boolean };

type Suspended = { readonly dialog: HTMLDialogElement; readonly focus: HTMLElement | null };

/** The layer a page is drawn in, for a part of the page that hides the rest of it (`HeldPage`). */
export const PageSurfaceContext = createContext<RefObject<Element | null>>({ current: null });

/** The dialogs of each surface that wait to be opened again. */
const left = new WeakMap<Element, readonly Suspended[]>();

/** Who keeps a surface off the screen: its tab, and a part of the page that hides the rest. Its dialogs are back only when nobody does. Kept by the ref, as a part may hold before the element is there. */
const holders = new WeakMap<RefObject<Element | null>, Set<Holder>>();

function holdersOf(surface: RefObject<Element | null>): Set<Holder> {
  const known = holders.get(surface) ?? new Set();
  holders.set(surface, known);
  return known;
}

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
    if (
      at.hasAttribute('inert') ||
      at.hasAttribute('hidden') ||
      (at instanceof HTMLElement && at.style.display === 'none')
    ) {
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
  const open = [
    ...dialogs.filter((dialog) => !dialog.contains(focus)),
    ...dialogs.filter((dialog) => dialog.contains(focus)),
  ];
  // The event comes in a later task. Adding the same listener again adds none.
  defaultView?.addEventListener('close', onClose, { capture: true });
  for (const dialog of [...open].reverse()) {
    close(dialog);
  }

  // One that opened itself again meanwhile waits already, with the focus the person left.
  const waiting = left.get(surface) ?? [];
  left.set(surface, [
    ...waiting,
    ...open
      .filter((dialog) => !waiting.some((other) => other.dialog === dialog))
      .map((dialog) => ({ dialog, focus: dialog.contains(focus) ? focus : null })),
  ]);
}

const modalsOf = (surface: Element) => [
  ...surface.querySelectorAll<HTMLDialogElement>('dialog:modal'),
];

/** A surface somebody keeps off the screen has no modal dialog; another has none in a part that is hidden. */
function settle(surface: RefObject<Element | null>) {
  const { current } = surface;
  if (current === null) {
    return;
  }

  if (holdersOf(surface).size > 0) {
    suspend(current, modalsOf(current));
  } else {
    suspend(current, modalsOf(current).filter(isAway));
    resume(current);
  }
}

/** Opens those that are on screen again, each above the one before it, and gives the focus back to the control that had it. */
function resume(surface: Element) {
  const waiting = (left.get(surface) ?? []).filter(({ dialog }) => dialog.isConnected);
  const back = waiting.filter(({ dialog }) => !isAway(dialog));
  left.set(
    surface,
    waiting.filter((suspended) => !back.includes(suspended)),
  );
  // A dialog's own effect may have opened it already, an inner one before the one that holds it.
  for (const { dialog } of back.filter(({ dialog }) => dialog.open).reverse()) {
    close(dialog);
  }

  for (const { dialog } of back) {
    dialog.showModal();
  }

  back.at(-1)?.focus?.focus({ preventScroll: true });
}

/** What watches a surface for a dialog that opens while its page is not on screen: it waits as the others do. */
const watched = new WeakMap<
  RefObject<Element | null>,
  { readonly element: Element; readonly observer: MutationObserver }
>();

/** How many parts use each surface: its watch goes with the last of them. */
const users = new WeakMap<RefObject<Element | null>, number>();

function watch(surface: RefObject<Element | null>) {
  const { current } = surface;
  if (current !== null && watched.get(surface)?.element !== current) {
    watched.get(surface)?.observer.disconnect();
    const observer = new MutationObserver(() => {
      suspend(
        current,
        modalsOf(current).filter((dialog) => holdersOf(surface).size > 0 || isAway(dialog)),
      );
    });
    observer.observe(current, { subtree: true, attributes: true, attributeFilter: ['open'] });
    watched.set(surface, { element: current, observer });
  }
}

/** A part that used the surface is gone. */
function leave(surface: RefObject<Element | null>) {
  const rest = (users.get(surface) ?? 1) - 1;
  users.set(surface, rest);
  if (rest === 0) {
    watched.get(surface)?.observer.disconnect();
    watched.delete(surface);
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
  const holder = useRef<Holder>({ mounted: false });
  // `Activity` runs the cleanups of layout effects when it hides, but not those of insertion effects: only these tell that the part is gone, and holds nothing any more.
  useInsertionEffect(() => {
    const self = holder.current;
    self.mounted = true;
    users.set(surface, (users.get(surface) ?? 0) + 1);
    return () => {
      self.mounted = false;
      leave(surface);
      holdersOf(surface).delete(self);
      queueMicrotask(() => {
        settle(surface);
      });
    };
  }, [surface]);

  useLayoutEffect(() => {
    const self = holder.current;
    if (shown) {
      holdersOf(surface).delete(self);
    } else {
      holdersOf(surface).add(self);
    }

    watch(surface);
    settle(surface);
    return () => {
      if (self.mounted) {
        holdersOf(surface).add(self);
        settle(surface);
      }
    };
  }, [surface, shown]);
}
