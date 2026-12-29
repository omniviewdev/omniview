import {
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from 'react';
import commandStyles from '../../shared/command.module.css';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { restoreFocus } from '../../shared/restoreFocus';
import { heightOf } from '../../shared/useMeasure';
import { useExpanded, type ExpandState } from '../Disclosure/useExpanded';
import { usePopup } from '../PagedPicker/usePopup';
import { tip } from '../TooltipHost/tip';
import styles from './Popover.module.css';

/** The widths of the panel: compact (146 px, a 120 px picture), narrow (280 px), standard (360 px) and wide (480 px). It is never wider than the window. */
export type PopoverWidth = 'compact' | 'narrow' | 'standard' | 'wide';

const WIDTHS: Readonly<Record<PopoverWidth, number>> = {
  compact: 146,
  narrow: 280,
  standard: 360,
  wide: 480,
};

export type PopoverProps = {
  /** Names the trigger and the panel: a name, not a sentence ("Profiling"). It is what a screen reader says of the trigger, whose face is for the eye. */
  readonly label: string;
  /** What the trigger says of its state to a screen reader: a short phrase ("capturing CPU, 2 clients"), said after the name. It is never drawn, and it is not the panel's name. With it the popover owns its tooltip, the name and then the state ("Profiling, capturing CPU, 2 clients"): a tip a caller gave is not used, and the tooltip host does not describe the trigger by it a second time. */
  readonly description?: string | undefined;
  /** What the trigger draws: glyphs and short values ("an Icon, 2"), set 4 px apart in a quiet 24 px button. */
  readonly face: ReactNode;
  /** The panel's width: compact, narrow, standard (default) or wide. */
  readonly width?: PopoverWidth | undefined;
  /** The edge of the trigger the panel lines up with: its start (default) or its end, for a trigger at the end of a lane. The panel opens below the trigger or above it, wherever there is room. */
  readonly align?: 'start' | 'end' | undefined;
  /** Work is under way (a capture, a transfer): the glyph that starts the face turns, where motion is allowed. Reduced motion stills it. It is for the eye only: `aria-busy` tells a screen reader to wait for the button, so it is not set; say the state in `description`. */
  readonly busy?: boolean | undefined;
  /** The trigger is the square icon command of a toolbar (28 px, the size of `IconButton`) and `face` is one glyph, where the default is the quiet 24 px row command that holds glyphs and short values. The name is `label` either way. */
  readonly iconOnly?: boolean | undefined;
  /** What the panel holds. It is drawn only while the panel is open, so a closed popover holds nothing. */
  readonly children?: ReactNode;
} & ExpandState &
  DataAttributes;

/**
 * A button that opens a panel of the caller's content, beside it and over the page: the status of something at a glance in the trigger's face, and its detail in the panel. The trigger is a native button (`aria-haspopup="dialog"`,
 * `aria-expanded`) in the face of a ghost command; the panel is a named `dialog` in the browser top layer, so no ancestor clips it, placed against the trigger with the menus' placement. It is not modal: nothing else is made
 * inert, and the panel goes when something else is used (a press or the focus elsewhere). The focus moves into it when it opens; Escape closes it and gives the focus back to the trigger. Controlled (`open` and `onOpenChange`) or
 * uncontrolled (`defaultOpen`). Props are closed: no `className`, no `style`; `data-*` goes to the trigger.
 * @category Overlays
 * @icon message-square
 */
export function Popover({
  label,
  description,
  face,
  width = 'standard',
  align = 'start',
  busy,
  iconOnly,
  children,
  open: controlled,
  defaultOpen,
  onOpenChange,
  ...rest
}: PopoverProps) {
  const { open, set, bodyId } = useExpanded({ open: controlled, defaultOpen, onOpenChange });
  const trigger = useRef<HTMLButtonElement>(null);
  const descriptionId = useId();
  // A controlled close can remove the focused panel without going through close().
  const returnOnClose = useRef(false);
  useLayoutEffect(() => {
    const button = trigger.current;
    if (!open && returnOnClose.current && button) {
      restoreFocus(button.ownerDocument, button);
    }

    returnOnClose.current = open;
  }, [open]);

  const close = (returnToTrigger: boolean) => {
    returnOnClose.current = returnToTrigger;
    if (returnToTrigger) {
      trigger.current?.focus({ preventScroll: true });
    }

    set(false);
  };

  return (
    <>
      <button
        {...dataAttributes(
          description === undefined ? rest : { ...rest, ...tip(`${label}, ${description}`) },
        )}
        ref={trigger}
        type="button"
        tabIndex={0}
        className={`${commandStyles.root} ${styles.trigger}`}
        data-ov-variant="ghost"
        data-ov-tone="neutral"
        data-ov-size={iconOnly === true ? 'standard' : 'row'}
        data-ov-shape={iconOnly === true ? 'icon' : undefined}
        data-ov-part="popover-trigger"
        data-ov-busy={busy === true ? 'true' : undefined}
        aria-label={label}
        aria-describedby={description === undefined ? undefined : descriptionId}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? bodyId : undefined}
        onClick={() => {
          if (open) {
            close(true);
          } else {
            set(true);
          }
        }}
        onKeyDown={(event) => {
          escape(event, open, close);
        }}
      >
        {face}
      </button>
      {description === undefined ? null : (
        <span id={descriptionId} hidden>
          {description}
        </span>
      )}
      {open ? (
        <PopoverPanel
          id={bodyId}
          label={label}
          anchor={trigger}
          width={WIDTHS[width]}
          align={align}
          onClose={close}
        >
          {children}
        </PopoverPanel>
      ) : null}
    </>
  );
}

/** Escape closes an open panel and gives the focus back to the trigger; the page does not hear it. */
function escape(event: KeyboardEvent, open: boolean, close: (restoreFocus: boolean) => void) {
  if (open && event.key === 'Escape' && !event.defaultPrevented && !event.nativeEvent.isComposing) {
    event.preventDefault();
    event.stopPropagation();
    close(true);
  }
}

export type PopoverPanelProps = {
  /** The panel's id: what its opener's `aria-controls` names. */
  readonly id: string;
  /** Names the panel (a `dialog`). */
  readonly label: string;
  /** The element the panel lines up with: its trigger, or any element that stands for what the panel is about. */
  readonly anchor: RefObject<HTMLElement | null>;
  /** The panel's width in pixels; it is never wider than the window. */
  readonly width: number;
  /** The edge of the anchor the panel lines up with: its start or its end. The panel opens below the anchor or above it, wherever there is room. */
  readonly align: 'start' | 'end';
  /** The panel asks to go: Escape (`true`: the focus goes back to the opener) or a press or the focus elsewhere (`false`: it has gone where the person put it). */
  readonly onClose: (restoreFocus: boolean) => void;
  /** The focus goes into the panel once it is placed. Default: yes. */
  readonly focus?: boolean | undefined;
  readonly onPointerEnter?: (() => void) | undefined;
  readonly onPointerLeave?: (() => void) | undefined;
  readonly children: ReactNode;
};

/**
 * The panel of a popover with no trigger of its own: in the top layer, placed against an element the caller names once it is measured, drawn only then. It is what a `Popover` opens, for a surface that opens from somewhere else, as the choice of a
 * menu does: the caller owns whether it is open, mounts it to open it and says what the person's Escape and a press elsewhere do (`onClose`). Props are closed: no `className`, no `style`.
 * @category Overlays
 * @icon message-square
 */
export function PopoverPanel({
  id,
  label,
  anchor,
  width,
  align,
  onClose,
  focus = true,
  onPointerEnter,
  onPointerLeave,
  children,
}: PopoverPanelProps) {
  // The place is made again when what the panel holds changes its height: one that opens above its trigger keeps its lower edge on it.
  const [height, setHeight] = useState(0);
  const { popup, placement } = usePopup({
    anchor,
    focus,
    width,
    align,
    onAway: () => {
      onClose(false);
    },
    layoutKey: height,
  });

  useLayoutEffect(() => {
    const element = popup.current;
    if (element === null || typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(() => {
      setHeight(heightOf(element));
    });
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, [popup]);

  return (
    <div
      ref={popup}
      id={id}
      role="dialog"
      aria-label={label}
      tabIndex={-1}
      className={styles.panel}
      data-ov-area="floating"
      // The popover API puts the panel in the top layer, above the page that holds its trigger. An engine without it draws a fixed box.
      popover={
        typeof HTMLElement !== 'undefined' &&
        typeof HTMLElement.prototype.showPopover === 'function'
          ? 'manual'
          : undefined
      }
      data-ov-part="popover"
      data-ov-side={placement?.side}
      data-ov-previewable={onPointerEnter === undefined ? undefined : ''}
      onPointerEnter={onPointerEnter}
      onPointerLeave={onPointerLeave}
      style={{
        '--_x': placement === undefined ? undefined : `${String(placement.left)}px`,
        '--_y': placement === undefined ? undefined : `${String(placement.top)}px`,
        '--_width': placement === undefined ? undefined : `${String(placement.width)}px`,
        '--_max':
          placement?.maxHeight === undefined ? undefined : `${String(placement.maxHeight)}px`,
      }}
      onKeyDown={(event) => {
        escape(event, true, onClose);
      }}
    >
      {children}
    </div>
  );
}
