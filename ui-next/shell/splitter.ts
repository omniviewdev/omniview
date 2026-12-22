// The shell's one resize primitive (ch16 S99 to S102): the drag and keys of a separator that sizes one region along one axis. The bottom panel's top edge (`panel/useSplitter.ts`, axis `y`) and the
// sidebar's inline end (`Sidebar.tsx`, axis `x`) are two uses of it. What it costs is the point (docs/ui-next/optimisations.md HLT-34, HLT-35, MNR-K3, MNR-X4, the old app's `ResizableSplitPane`):
//   - the splitter writes no state and causes no React render of its own on a pointer move: the position is recorded, and ONE animation-frame callback writes ONE style, the region element's own size
//     along the axis (`block-size` or `inline-size`). Never a custom property (it would restyle every descendant) and never the document root's (it restyles the whole page: the old drawer's cost was
//     about 20 ms a toggle). What the new size costs is the layout's and its observers': the sidebar's drag narrows the page, and a kit `DataTable` there measures its width with a ResizeObserver and
//     renders itself (not its rows) to plan its columns again, once a frame.
//   - nothing is measured per frame: the size and the limits are read once, when the pointer goes down, and the size is arithmetic on the pointer.
//   - the model is committed once, on release; the inline size is given back to the stylesheet once React has drawn the committed size (`release`, from a layout effect).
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
  /** The size drawn while the pointer is below the collapse line, so that the region snaps to its collapsed form as the drag goes (the sidebar's column). Absent: the minimum is drawn, and the release collapses. */
  readonly collapsedSize?: number | undefined;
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
  /** Called once a release has collapsed the region, while the separator that was pressed is still drawn. */
  readonly onCollapse?: (() => void) | undefined;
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
  /** Hands the size back to the stylesheet: removes the inline size a drag wrote, unless a drag is running (the inline size is the drag's then). */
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
  /** Whether the region was collapsed when the drag began (its size below the collapse line): crossing the line is what the preview attribute marks. */
  readonly startCollapsed: boolean;
  raw: number;
  applied: number;
  collapsing: boolean;
  dirty: boolean;
  frame: number;
};

/** The element the drag's attribute is written on: the shell's window, found from the region. Never `<html>`, where an attribute restyles the page. */
const windowOf = (element: HTMLElement): HTMLElement | null => element.closest<HTMLElement>('[data-shell-part="window"]');

/** The attribute a region carries while a drag holds it below the collapse line it started above: its stylesheet may hide what the collapsed size cannot show. */
const COLLAPSING = 'data-collapsing';
const DRAGGING = 'data-dragging';

export function createSplitter({ axis, grow, target, model, onCollapse }: SplitterOptions): Splitter {
  let drag: Drag | null = null;
  const property = axis === 'y' ? 'blockSize' : 'inlineSize';
  const at = (event: PointerMoveLike): number => (axis === 'y' ? event.clientY : event.clientX);
  const rawOf = (session: Drag, event: PointerMoveLike): number => session.size + grow * (at(event) - session.start);
  const collapses = (raw: number): boolean => model.collapses?.(raw) === true;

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
    const below = collapses(session.raw);
    const size = below && model.collapsedSize !== undefined ? model.collapsedSize : Math.min(session.max, Math.max(session.min, session.raw));
    const element = target();
    if (element === null) {
      return;
    }

    if (size !== session.applied) {
      session.applied = size;
      element.style[property] = `${String(size)}px`;
    }

    const collapsing = below && !session.startCollapsed;
    if (collapsing !== session.collapsing) {
      session.collapsing = collapsing;
      element.toggleAttribute(COLLAPSING, collapsing);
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
      if (session.collapsing) {
        element.removeAttribute(COLLAPSING);
      }
    }

    const final = raw ?? session.raw;
    const moved = commit && final !== session.size;
    const collapsing = moved && collapses(final);
    // The window may have changed while the pointer was down: the size committed is within the limits of the window it is released in, not of the one the drag began in.
    let changed = false;
    if (moved) {
      if (collapsing) {
        changed = model.commit({ collapse: true });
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
      element.style[property] = '';
    }
  }

  return {
    pointerDown: (event) => {
      const element = target();
      if (drag !== null || event.button !== 0 || !event.isPrimary || element === null) {
        return;
      }

      const { size, min, max } = model.measure();
      drag = { pointerId: event.pointerId, handle: event.currentTarget, start: at(event), size, min, max, startCollapsed: collapses(size), raw: size, applied: size, collapsing: false, dirty: false, frame: 0 };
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
      if (event.altKey || event.ctrlKey || event.metaKey || event.isComposing === true || drag !== null) {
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
      if (drag === null && element !== null) {
        element.style[property] = '';
      }
    },
    dispose: () => {
      end(false, undefined);
    },
  };
}
