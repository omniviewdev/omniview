// The one resize engine of the new UI (ch16 S99 to S102): the drag and keys of a separator that sizes one region along one axis. The shell's bottom panel (its top edge, axis `y`) and sidebar (its inline end,
// axis `x`) are two uses of it, and the edge between two panes of a `PaneStack`, which divides one length between two regions (`other`, `apply`), is the third. What it costs is the point (docs/ui-next/optimisations.md HLT-34, HLT-35, MNR-K3, MNR-X4, the old app's `ResizableSplitPane`):
//   - the splitter writes no state and causes no React render of its own on a pointer move: the position is recorded, and ONE animation-frame callback writes ONE style, the region element's own size
//     along the axis (`block-size` or `inline-size`). Never a custom property (it would restyle every descendant) and never the document root's (it restyles the whole page: the old drawer's cost was
//     about 20 ms a toggle). What the new size costs is the layout's and its observers': the sidebar's drag narrows the page, and a kit `DataTable` there measures its width with a ResizeObserver and
//     renders itself (not its rows) to plan its columns again, once a frame.
//   - nothing is measured per frame: the size and the limits are read once, when the pointer goes down, and the size is arithmetic on the pointer.
//   - the model is committed once, on release; the inline size is given back to the stylesheet once React has drawn the committed size (`release`, from a layout effect).
//   - a region whose collapsed form is other content (the sidebar) is told when the drag crosses the collapse line (`onPreview`): once a crossing, never once a move or a frame. That render is the owner's.
//   - Escape and a cancelled pointer put the size back as it was.
// Framework-free apart from the DOM it writes, so it is tested without React.

export type SplitterAxis = 'x' | 'y';

/** The region's size now and what it may be, read once when the pointer goes down and once more on release (the window may have changed while the pointer was down). */
export type SplitterMeasure = { readonly size: number; readonly min: number; readonly max: number };

/** What a release asks of the model: a size within the limits, or collapse. */
export type SplitterChange = { readonly size: number } | { readonly collapse: true };

/** The region's model, as the splitter sees it. Plain functions: the splitter knows no store. */
export type SplitterModel = {
  readonly measure: () => SplitterMeasure;
  /** Whether a release at this raw size (not yet clamped) collapses the region. Absent: nothing collapses it. */
  readonly collapses?: ((raw: number) => boolean) | undefined;
  /** The size drawn while the pointer is below the collapse line, so that the region snaps to its collapsed form as the drag goes (the sidebar's column). Absent: the minimum is drawn, and the release collapses.
   * With it, a drag that went below the line comes back above it only `COLLAPSE_BAND` px past it, so a pointer resting on the line does not swap the form each frame. */
  readonly collapsedSize?: number | undefined;
  /** The region on the separator's other side, for a separator that divides one length between two: what is under ITS collapse line, in this region's sizes. Absent: only this region collapses. */
  readonly other?:
    | {
        readonly collapses: (raw: number) => boolean;
        /** This region's size while the other is drawn closed: all there is. */
        readonly size: () => number;
        /** The release: as `commit`. */
        readonly collapse: () => boolean;
      }
    | undefined;
  /** The release: whether the model changed. When it did, React draws the new size and the inline size is given back then (`release`); when it did not, at once. */
  readonly commit: (change: SplitterChange) => boolean;
  /** A key on the separator, without modifiers: whether it was the separator's (it is then prevented). */
  readonly key: (key: string, shift: boolean) => boolean;
  /** Back to the default (a double click). */
  readonly reset: () => void;
};

export type SplitterOptions = {
  readonly axis: SplitterAxis;
  /**
   * Which way the pointer grows the region: `1` when the separator is the region's end edge along the axis (the sidebar's right edge: moving right grows it), `-1` when it is its start edge (the panel's
   * top edge: moving up grows it).
   */
  readonly grow: 1 | -1;
  /** The region element: the one thing a drag writes to. */
  readonly target: () => HTMLElement | null;
  readonly model: SplitterModel;
  /** Draws a size of the drag instead of the region element's own size (the tracks of a stack, which hold two regions); `null` gives back what stood before the drag. It writes one style. */
  readonly apply?: ((size: number | null) => void) | undefined;
  /** Called once a release has collapsed the region, while the separator that was pressed is still drawn. */
  readonly onCollapse?: (() => void) | undefined;
  /**
   * Which form a drag draws, told each time it crosses the collapse line, BEFORE that frame's size is written, so the owner can still read the old form's layout without forcing it at the new size: `true` the collapsed one, `false` the expanded one. `null` drops the form told: at once when the drag
   * ends without changing the model, else from `release`, which the owner calls once it has drawn the model.
   */
  readonly onPreview?: ((collapsed: boolean | null) => void) | undefined;
};

/** What the handle's element listens to. A pointer event of the DOM or of React: only these members are read. */
export type PointerLike = {
  readonly preventDefault: () => void;
  readonly button: number;
  readonly isPrimary: boolean;
  readonly pointerId: number;
  readonly clientX: number;
  readonly clientY: number;
  readonly currentTarget: {
    setPointerCapture?: ((id: number) => void) | undefined;
    readonly focus: (options?: FocusOptions) => void;
    readonly toggleAttribute: (name: string, force: boolean) => void;
  };
};

export type PointerMoveLike = Pick<PointerLike, 'pointerId' | 'clientX' | 'clientY'>;

export type KeyLike = {
  readonly key: string;
  readonly shiftKey: boolean;
  readonly altKey: boolean;
  readonly ctrlKey: boolean;
  readonly metaKey: boolean;
  readonly isComposing?: boolean | undefined;
  readonly preventDefault: () => void;
};

export type Splitter = {
  readonly pointerDown: (event: PointerLike) => void;
  readonly pointerMove: (event: PointerMoveLike) => void;
  readonly pointerUp: (event: PointerMoveLike) => void;
  /** The pointer was cancelled or capture was lost: the drag ends as it was. */
  readonly cancel: () => void;
  readonly key: (event: KeyLike) => void;
  readonly reset: () => void;
  /** Whether a drag is running: while it is, the inline size is the drag's. */
  readonly dragging: () => boolean;
  /** Hands the size back to the stylesheet: removes the inline size a drag wrote, and drops the form it told (`onPreview`), unless a drag is running (both are the drag's then). */
  readonly release: () => void;
  /** Ends a drag that is still running, as a cancel, and drops the listener it holds. */
  readonly dispose: () => void;
};

type Drag = {
  readonly pointerId: number;
  /** The separator that was pressed: it carries `data-dragging`, so that its own line shows and no other drag's does. */
  readonly handle: PointerLike['currentTarget'];
  readonly start: number;
  readonly size: number;
  readonly min: number;
  readonly max: number;
  raw: number;
  applied: number;
  /** Whether what is drawn is below the collapse line: at first, whether the region was collapsed. */
  below: boolean;
  /** Whether the region on the other side is drawn closed. */
  beyond: boolean;
  dirty: boolean;
  frame: number;
};

/** The element the drag's attribute is written on: the shell's window, found from the region. Never `<html>`, where an attribute restyles the page. */
const windowOf = (element: HTMLElement): HTMLElement | null =>
  element.closest<HTMLElement>('[data-shell-part="window"]');

/** How far past the collapse line a drag that is below it must go to come back above it, where the collapsed form is drawn as the drag goes (`collapsedSize`). */
const COLLAPSE_BAND = 8;
const DRAGGING = 'data-dragging';

export function createSplitter({
  axis,
  grow,
  target,
  model,
  apply,
  onCollapse,
  onPreview,
}: SplitterOptions): Splitter {
  let drag: Drag | null = null;
  /** Whether the owner holds a form `onPreview` told it. */
  let previewing = false;
  const property = axis === 'y' ? 'blockSize' : 'inlineSize';
  const at = (event: PointerMoveLike): number => (axis === 'y' ? event.clientY : event.clientX);
  const rawOf = (session: Drag, event: PointerMoveLike): number =>
    session.size + grow * (at(event) - session.start);
  const collapses = (raw: number): boolean => model.collapses?.(raw) === true;
  /** Draws a size, or gives the region's own back (`null`). */
  const draw = (element: HTMLElement, size: number | null): void => {
    if (apply !== undefined) {
      apply(size);
    } else {
      element.style[property] = size === null ? '' : `${String(size)}px`;
    }
  };

  const beyondLine = (session: Drag, raw: number): boolean =>
    model.other?.collapses(session.beyond ? raw + COLLAPSE_BAND : raw) === true;
  const belowLine = (session: Drag, raw: number): boolean =>
    collapses(session.below && model.collapsedSize !== undefined ? raw - COLLAPSE_BAND : raw);

  const onEscape = (event: KeyboardEvent): void => {
    if (event.key === 'Escape' && drag !== null) {
      event.preventDefault();
      event.stopPropagation();
      end(false, undefined);
    }
  };

  const write = (session: Drag): void => {
    session.frame = 0;
    if (!session.dirty) {
      return;
    }

    session.dirty = false;
    const below = belowLine(session, session.raw);
    session.beyond = beyondLine(session, session.raw);
    const size =
      below && model.collapsedSize !== undefined
        ? model.collapsedSize
        : session.beyond && model.other !== undefined
          ? model.other.size()
          : Math.min(session.max, Math.max(session.min, session.raw));
    const element = target();
    if (element === null) {
      return;
    }

    // Told first: the owner reads the old form before the new size dirties its layout. It draws the new form at once, and the size follows in the same frame.
    if (below !== session.below) {
      session.below = below;
      previewing = true;
      onPreview?.(below);
    }

    if (size !== session.applied) {
      session.applied = size;
      draw(element, size);
    }
  };

  const dropPreview = (): void => {
    if (previewing) {
      previewing = false;
      onPreview?.(null);
    }
  };

  function end(commit: boolean, raw: number | undefined): void {
    const session = drag;
    if (session === null) {
      return;
    }

    drag = null;
    cancelAnimationFrame(session.frame);
    session.handle.toggleAttribute(DRAGGING, false);
    window.removeEventListener('keydown', onEscape, true);
    const element = target();
    if (element !== null) {
      windowOf(element)?.removeAttribute('data-resizing');
    }

    const final = raw ?? session.raw;
    const moved = commit && final !== session.size;
    const collapsing = moved && belowLine(session, final);
    // The window may have changed while the pointer was down: the size committed is within the limits of the window it is released in, not of the one the drag began in.
    let changed = false;
    if (moved) {
      if (collapsing) {
        changed = model.commit({ collapse: true });
      } else if (model.other !== undefined && beyondLine(session, final)) {
        changed = model.other.collapse();
      } else {
        const now = model.measure();
        changed = model.commit({ size: Math.min(now.max, Math.max(now.min, final)) });
      }
    }

    if (collapsing && changed) {
      onCollapse?.();
    }

    // A commit that changed the model is drawn by React in a moment, and `release` hands the size back then; any other end gives it back here.
    if (element !== null && !changed) {
      draw(element, null);
    }

    if (!changed) {
      dropPreview();
    }
  }

  return {
    pointerDown: (event) => {
      const element = target();
      if (drag !== null || event.button !== 0 || !event.isPrimary || element === null) {
        return;
      }

      const { size, min, max } = model.measure();
      drag = {
        pointerId: event.pointerId,
        handle: event.currentTarget,
        start: at(event),
        size,
        min,
        max,
        raw: size,
        applied: size,
        below: collapses(size),
        beyond: false,
        dirty: false,
        frame: 0,
      };
      // WebKit starts a selection on the first move whatever `user-select` the handle has, so the press is cancelled; the focus a press gives is given by hand.
      event.preventDefault();
      event.currentTarget.focus({ preventScroll: true });
      try {
        event.currentTarget.setPointerCapture?.(event.pointerId);
      } catch {
        // A synthetic pointer cannot be captured: the drag still follows the events it gets.
      }

      event.currentTarget.toggleAttribute(DRAGGING, true);
      windowOf(element)?.setAttribute('data-resizing', axis);
      window.addEventListener('keydown', onEscape, true);
    },
    pointerMove: (event) => {
      const session = drag;
      if (session?.pointerId !== event.pointerId) {
        return;
      }

      session.raw = rawOf(session, event);
      session.dirty = true;
      if (session.frame === 0) {
        session.frame = requestAnimationFrame(() => {
          write(session);
        });
      }
    },
    pointerUp: (event) => {
      const session = drag;
      if (session !== null && event.pointerId === session.pointerId) {
        end(true, rawOf(session, event));
      }
    },
    cancel: () => {
      end(false, undefined);
    },
    key: (event) => {
      if (
        event.altKey ||
        event.ctrlKey ||
        event.metaKey ||
        event.isComposing === true ||
        drag !== null
      ) {
        return;
      }

      if (model.key(event.key, event.shiftKey)) {
        event.preventDefault();
      }
    },
    reset: () => {
      model.reset();
    },
    dragging: () => drag !== null,
    release: () => {
      const element = target();
      if (drag !== null) {
        return;
      }

      if (element !== null) {
        draw(element, null);
      }

      dropPreview();
    },
    dispose: () => {
      end(false, undefined);
    },
  };
}
