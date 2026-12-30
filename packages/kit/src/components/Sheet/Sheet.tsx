import type { IdentityRef } from '../../shared/identityRef';
import { use, useId, useLayoutEffect, useRef, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { focusSearch, requestFocus, tryFocus } from '../../shared/entry';
import { restoreFocus } from '../../shared/restoreFocus';
import type { IconName } from '../Icon';
import { tokenVar } from '../../theme/tokenVar';
import { opener, tabStops, wrapTarget } from './focus';
import { SheetFrame, type SheetSize } from './SheetFrame';
import { SheetMark } from './SheetMark';
import { NoPageLine } from '../PageHeader/line';
import { fadeOut } from '../../shared/fadeOut';
import styles from './Sheet.module.css';

// Form entry excludes actions, toggles, locked controls and the editor's internal textareas.
const SETTABLE =
  ':is(textarea, select, [role="combobox"], [role="switch"], [role="radio"], input[type="checkbox"], input:not([type]), input[type="text"], input[type="number"], input[type="password"], input[type="email"], input[type="url"], input[type="tel"], input[type="search"])' +
  ':not([readonly], [aria-readonly="true"], [aria-disabled="true"], [tabindex="-1"], [data-ov-editor-input] *)';

/** Who the sheet that is closing gives the focus back to, until it has: a sheet that opens in its place inherits it. */
const owed = new WeakMap<Document, HTMLElement>();

export type SheetProps = {
  /** The visible title of the sheet and its accessible name. */
  readonly title: string;
  /** The user asks to close: Escape, or the Close control. The sheet never closes itself: mounting is opening, so the caller stops rendering it. */
  readonly onClose: () => void;
  /** Keep Close in the tab order but refuse Close and Escape until the operation can be dismissed. */
  readonly closeDisabledReason?: string | undefined;
  /** The body, under the header. In a dialog size it is padded 12 px, takes the caller's content as it flows and is the one thing that scrolls; in `settings` it fills the frame and clips, and whatever scrolls inside it scrolls itself. */
  readonly children: ReactNode;
  /** The frame: `narrow` (440 px), `standard` (640 px, the default) or `wide` (900 px), each as high as its content up to the window; or `settings`, up to 1280 x 800 px with space around it. */
  readonly size?: SheetSize | undefined;
  /** A glyph in a 20 px tile before the title. Decoration: the title names the dialog. */
  readonly icon?: IconName | undefined;
  /** A muted line under the title: what the dialog is about, in a few words. */
  readonly meta?: string | undefined;
  /** The connection that `meta` names: its tile stands before it. */
  readonly identity?: IdentityRef | undefined;
  /** Controls for the sheet as a whole (how its content is shown), at the end of the head, before Close. */
  readonly actions?: ReactNode;
  /** The actions of the dialog, a `FormActions`: under the body and outside it, so that they stay where they are while the body scrolls. */
  readonly footer?: ReactNode;
  /** From the moment it is true the frame's top edge stays where it stands, and what the sheet gains it gains downwards. */
  readonly holdTop?: boolean | undefined;
  /** The id of the element of the body that says what the dialog is for. It becomes `aria-describedby`: a screen reader reads it after the title when the dialog opens. */
  readonly describedBy?: string | undefined;
} & DataAttributes;

/**
 * A modal dialog in the window, over the page: a header (an icon when there is one, the title, a meta line when there is one, and Close at its end), a body the caller lays out, and a footer for the actions when there
 * is one. It is the browser's own modal, a native `dialog` opened with `showModal()`: in the top layer, so nothing needs a z-index, and the rest of the window inert. The dialog is itself the scrim and covers the whole
 * window, drawing nothing of its own; the frame inside it has a `size`: a `narrow`, `standard` (the default) or `wide` dialog as high as its content up to the window, whose body is the one scroller, or `settings`, the
 * preferred size of the Settings window, whose caller lays out its own scrollers.
 *
 * Naming: a `Sheet` is the modal dialog, and it keeps the name. The mock's `.sheet` is something else, the drawer at the right-hand side of the window; that is `InspectorPanel`, a separate part and never a variant of this one.
 *
 * Two layers: the content (the header, the body and the footer, `SheetFrame`) knows nothing of how it is presented, and the modal (the dialog element, Escape, Tab and the focus) is a thin layer around it. What goes in
 * the body and the footer must not lean on the modal either: no reliance on a dialog ancestor, a backdrop or the top layer, and a control that wants the focus takes it in its own effect.
 *
 * Mounting is opening and unmounting is closing, so the caller owns whether it is open and the sheet never closes itself: Escape and the Close control only ask (`onClose`). A press on the scrim asks nothing: a form
 * must not lose its draft to an accidental click, so only Escape and Close close it. Escape is the browser's `cancel` event on the dialog, never a key of the part's own, so a control that handled Escape itself (a field
 * with a draft, a select's open popup) never reaches the dialog. Tab wraps from the last control to the first and from the first to the last, found when the key is pressed.
 *
 * The control that opened the sheet gets the focus back when it closes, if it is still in the document and the focus is lost; the caller decides where it goes otherwise. It must hold the focus when it opens the
 * sheet (a Mac browser does not focus a button that was pressed, so the opener takes it itself). A search field takes focus on open. A form can instead name its current step with `data-ov-form` to enter its
 * first control in order that a person sets: a field, a switch, a checkbox or the chosen one of a set. Explicit `autoFocus` still wins; otherwise Close is the fallback. Props are closed: no `className`, no `style`; `data-*` passes through to the dialog.
 * @category Overlays
 */
export function Sheet({
  title,
  onClose,
  closeDisabledReason,
  children,
  size = 'standard',
  icon,
  meta,
  identity,
  actions,
  footer,
  describedBy,
  holdTop = false,
  ...rest
}: SheetProps) {
  const titleId = useId();
  const markId = useId();
  const mark = use(SheetMark);
  const dialog = useRef<HTMLDialogElement>(null);
  const step = rest['data-ov-form'];
  const provisionalClose = useRef(true);
  /** The element that had the focus when the sheet opened, kept once: React runs the effect again in StrictMode, and by then the dialog holds the focus. */
  const memory = useRef<{ readonly element: HTMLElement | null } | null>(null);

  // Mounting is opening: the element that has the focus is remembered, and the dialog goes modal unless it already is. A real engine moves the focus into the dialog as it opens; where nothing did, the first
  // control takes it. A child's own passive effect runs after this one, so a field that focuses itself wins. Leaving gives the focus back once the dialog is gone (a modal that is still there would keep the
  // rest of the window inert, and the cleanup runs before React removes the element).
  useLayoutEffect(() => {
    const element = dialog.current;
    if (element === null) {
      return undefined;
    }

    const doc = element.ownerDocument;
    // A sheet that takes another's place in one commit opens while nothing holds the focus, or while a field of its own does: it is owed to who the one that left owed it to.
    const found = opener(doc);
    const kept = memory.current ?? {
      element: found !== null && !element.contains(found) ? found : (owed.get(doc) ?? null),
    };
    memory.current = kept;
    const { element: remembered } = kept;
    if (!element.open) {
      element.showModal();
    }

    if (!element.contains(doc.activeElement)) {
      tabStops(element)[0]?.focus();
    }

    return () => {
      if (remembered !== null) {
        owed.set(doc, remembered);
      }

      fadeOut(element);
      queueMicrotask(() => {
        owed.delete(doc);
        restoreFocus(doc, remembered);
      });
    };
  }, []);

  // The sheet is centred, so that what it gains moves its head. A caller that is about to show more where a person's hand is, holds the top edge first: measured in the commit that says so, before it has grown.
  useLayoutEffect(() => {
    const frame = dialog.current?.querySelector<HTMLElement>('[data-ov-part="frame"]');
    // The settings window fills the page: it has no edge to hold.
    // A frame that hangs from its edge stays so, whatever is asked next, and follows the window like one that was just held.
    if (!frame || size === 'settings' || (!holdTop && frame.dataset.ovHeld === undefined)) {
      return undefined;
    }

    const hold = () => {
      if (frame.dataset.ovHeld === undefined) {
        const top = `${String(frame.getBoundingClientRect().top)}px`;
        frame.style.marginBlockStart = top;
        frame.style.maxBlockSize = `calc(100dvh - ${top} - ${tokenVar('--ov-spacing-12')})`;
        frame.dataset.ovHeld = '';
      }
    };

    // An edge measured in a window of another size can leave no room for the footer: the sheet is centred anew, and held from there.
    const again = () => {
      delete frame.dataset.ovHeld;
      frame.style.marginBlockStart = '';
      frame.style.maxBlockSize = '';
      hold();
    };

    hold();
    window.addEventListener('resize', again);
    return () => {
      window.removeEventListener('resize', again);
    };
  }, [holdTop, size]);

  // A step that replaces the focused field may enter the next one. Never redirect focus from a surviving control.
  useLayoutEffect(() => {
    const element = dialog.current;
    if (!element) {
      return undefined;
    }

    const doc = element.ownerDocument;
    const active = doc.activeElement;
    // What the engine or the sheet itself focused on open, Close or another control of the head, is not a move a person made.
    const initialHead =
      provisionalClose.current &&
      element.querySelector('[data-ov-part="header"]')?.contains(active) === true;
    if (
      active &&
      active !== doc.body &&
      active !== element &&
      active !== memory.current?.element &&
      !initialHead
    ) {
      return undefined;
    }

    const body = element.querySelector<HTMLElement>('[data-ov-part="body"]');
    if (!body) {
      return undefined;
    }

    if (step === undefined) {
      focusSearch(body);
      return undefined;
    }

    // A form that is still loading is entered when its first control is there, unless a person acted first.
    return requestFocus(body, (surface) => tryFocus(surface, SETTABLE));
  }, [step]);

  return (
    <dialog
      {...dataAttributes(rest)}
      ref={dialog}
      className={styles.scrim}
      aria-labelledby={titleId}
      aria-describedby={
        mark === undefined ? describedBy : [markId, describedBy].filter(Boolean).join(' ')
      }
      data-ov-part="sheet"
      onBlurCapture={() => {
        provisionalClose.current = false;
      }}
      onPointerDownCapture={() => {
        provisionalClose.current = false;
      }}
      onCancel={(event) => {
        // React bubbles cancel. Only the dialog that received Escape may answer the request.
        event.stopPropagation();
        event.preventDefault();
        if (closeDisabledReason === undefined) {
          onClose();
        }
      }}
      onKeyDown={(event) => {
        // The browser makes the rest of the window inert, but an engine may still let Tab go to its own chrome or to the document: the ends wrap. Option+Tab is the Mac's Tab through every control. A chord (Control or
        // Command with Tab) is not a move of the focus, a Tab that a control handled is that control's, and one that is part of a composition is the input method's.
        if (
          event.key !== 'Tab' ||
          event.defaultPrevented ||
          event.ctrlKey ||
          event.metaKey ||
          event.nativeEvent.isComposing
        ) {
          return;
        }

        const to = wrapTarget(event.currentTarget, event.shiftKey);
        if (to !== null) {
          event.preventDefault();
          to.focus();
        }
      }}
    >
      <SheetFrame
        titleId={titleId}
        title={title}
        size={size}
        icon={icon}
        meta={meta}
        identity={identity}
        markId={markId}
        mark={mark}
        actions={actions}
        footer={footer}
        onClose={onClose}
        closeDisabledReason={closeDisabledReason}
      >
        <NoPageLine>{children}</NoPageLine>
      </SheetFrame>
    </dialog>
  );
}
