import styles from './Sortable.module.css';

// The pointer's and the keyboard's way to reorder a list of items (the engine of `useSortable`). The items are the elements of a container that carry `data-ov-sortable-item="<id>"`
// (`sortableItem`); the order is the DOM's. A press on an item that travels 6 px is a drag, and a drag costs next to nothing: the DOM keeps its order for the whole drag and the order is
// committed once, on the release, through `onMove`. The items are measured once, when the drag begins, so a pointer move reads nothing from the layout; ONE animation-frame callback writes the
// dragged item's `translate` (it follows the pointer along the axis) and the marker's (the place a release would drop it), each with ONE style write. The marker is a popover, which the top
// layer holds over everything without a z-index. A press that begins on something the caller named `ignore` (the resize grip of a header, which has a drag of its own) is not a press: it is left to the element it is on. The container carries `data-ov-sorting` and the item dragged `data-ov-sortable-dragging` for as long as the drag runs, for the stylesheets of
// whoever draws them. Escape (before anything below it), the window's blur, a cancelled pointer and the list being turned off put everything back as it was; a release that leaves the item where it is, and a drop
// that finds the list changed since the drag began, call nothing. The drop is where the pointer is let go, worked out at the release from the pointer's own coordinates: a browser need not run a frame between a move and the release.

/** Which way the items run in their container: `block` is a column (the pointer's `y`), `inline` a row (its `x`). */
export type SortableAxis = 'block' | 'inline';

export type SortableOptions = {
  readonly axis: SortableAxis;
  /**
   * An item was dropped before another, or last. `before` is the id of the item it now stands before, and `undefined` when it is the last. Called once, on the release of a drag and for
   * a key that moves an item, and never for a move that leaves the order as it is. The caller changes its own order: the list is not reordered by this.
   */
  readonly onMove: (id: string, before: string | undefined) => void;
  /** `false`: no drag and no keys. Absent: on. */
  readonly enabled?: boolean | undefined;
  /**
   * The whole list, in order, when the container holds only the first items of it: the rest is not drawn (the entries of an overflow menu stand after the ones on the rail). `before` then names an item of the whole list: a key moves an item
   * one place along it, which can take the item out of the container, and an item dropped past the last one the container holds goes before the one that follows that item here, and is last only when nothing does. Absent: the items of the container are the list.
   */
  readonly order?: readonly string[] | undefined;
  /**
   * A CSS selector for what is not a handle: a press whose target is an element that matches it, or is inside one (inside the container), never starts a drag, though the target is inside an item. The press is that element's own and nothing here stops its event, so a control
   * with a drag or a click of its own (the grip that resizes a column header, a button that fits it) works as it does outside a sortable. A key is not a press: Alt with the arrows still moves the item. Absent: every press on an item can begin a drag.
   */
  readonly ignore?: string | undefined;
  /**
   * `false`: no key moves an item, and Alt with the arrows is left alone, neither taken nor answered, for whoever listens above the list: for a list whose items hold controls with keys of their own and whose keyboard way to move them is somewhere
   * else (a table's headers: the column chooser moves the columns). A drag is as it is. Absent: the keys are on.
   */
  readonly keys?: boolean | undefined;
};

/** The attribute that makes an element an item: its value is the item's id, unique in the container. */
export const ITEM_ATTRIBUTE = 'data-ov-sortable-item';
const ITEM = `[${ITEM_ATTRIBUTE}]`;
const SORTING = 'data-ov-sorting';
const DRAGGING = 'data-ov-sortable-dragging';
/** How far a press must travel to be a drag, in pixels. */
const THRESHOLD = 6;

/** Where an item is on the axis: its two edges, in the coordinates of the pointer, and its id. */
export type Span = { readonly id: string; readonly start: number; readonly end: number };

/** Where a drop at `pointer` lands: the item it goes before (none: last), the coordinate the marker stands at, and whether that is where the dragged item already is. */
export type Slot = {
  readonly before: string | undefined;
  readonly edge: number;
  readonly stays: boolean;
};

/**
 * Where a drop at `pointer` lands among `spans`, in the order of the list: before the first item whose middle the pointer has not passed. `from` is the index of the item dragged. The marker
 * stands on the start of the item it goes before, or on the end of the last item. A drop before the item dragged and a drop before the one after it are both where it already is.
 */
export function dropSlot(pointer: number, spans: readonly Span[], from: number): Slot {
  const found = spans.findIndex(({ start, end }) => (start + end) / 2 >= pointer);
  const gap = found < 0 ? spans.length : found;
  const after = spans[gap];
  const edge = after === undefined ? (spans[spans.length - 1]?.end ?? 0) : after.start;
  return { before: after?.id, edge, stays: gap === from || gap === from + 1 };
}

/**
 * Where `id` goes when it is moved one place along `ids`: `step` is -1 toward the start and 1 toward the end. The answer is the item it then stands before (`before`: none when it is last), and nothing when the
 * item is already at that end or is not in `ids`. What a key does to the focused item, and what a menu's "move up" and "move down" ask, are this.
 */
export function sortableStep(
  ids: readonly string[],
  id: string,
  step: -1 | 1,
): { readonly before: string | undefined } | undefined {
  const from = ids.indexOf(id);
  const to = from + step;
  if (from < 0 || to < 0 || to >= ids.length) {
    return undefined;
  }

  // Toward the start it goes before the item it passes; toward the end, before the one after that (none: last).
  return { before: step === -1 ? ids[to] : ids[to + 1] };
}

/**
 * Where a drop after the last of `items` (the ones the container holds) lands along `order` (the whole list): before the item that follows that last one, the one dropped (`id`) left out, and last only when none does. A container that
 * holds the first of the list does not hold the rest, which stand after its items, so a drop past its last item is not a drop past them.
 */
export function dropBeyond(
  order: readonly string[],
  items: readonly string[],
  id: string,
): string | undefined {
  const last = items[items.length - 1];
  const rest = order.filter((one) => one !== id);
  const at = last === undefined ? -1 : rest.indexOf(last);
  return at < 0 ? undefined : rest[at + 1];
}

type Press = {
  readonly id: string;
  readonly item: HTMLElement;
  readonly pointerId: number;
  readonly start: number;
  readonly stop: AbortController;
  /** The pointer on the axis, now. */
  at: number;
  /** The pointer on the other axis, at the press. */
  cross: number;
};

type Drag = {
  readonly spans: readonly Span[];
  readonly from: number;
  readonly layer: HTMLElement;
  readonly marker: HTMLElement;
  /** Where the marker is placed on the cross axis, and how long it is: the container's. */
  readonly crossStart: number;
  readonly crossSize: number;
  /** How far the dragged item may travel on the axis either way. */
  readonly lower: number;
  readonly upper: number;
  readonly sign: 1 | -1;
  frame: number;
};

function itemsOf(container: HTMLElement): HTMLElement[] {
  return [...container.querySelectorAll<HTMLElement>(ITEM)];
}

function idOf(element: Element | null): string | undefined {
  return element instanceof HTMLElement
    ? (element.getAttribute(ITEM_ATTRIBUTE) ?? undefined)
    : undefined;
}

/** The first of `container` that holds an item: where a popover that must inherit the theme can go. */
function homeOf(container: HTMLElement): HTMLElement {
  return container.closest<HTMLElement>('[data-ov-theme]') ?? container.ownerDocument.body;
}

/**
 * Makes the items of `container` sortable, and returns the way to stop. `read` is asked for the options each time they are needed, so a caller's later options are the ones that apply.
 * A touch is left to scroll, a press that is not the primary button is not a drag, and an Alt press with the arrows of the axis moves the item that has the focus one place.
 */
export function bindSortable(container: HTMLElement, read: () => SortableOptions): () => void {
  let press: Press | undefined;
  let drag: Drag | undefined;
  let swallow: AbortController | undefined;

  // The one place a drag ends. With a release it commits the drop where the pointer is let go; without, the item stays where it was.
  function end(release: boolean): void {
    const pressed = press;
    const dragged = drag;
    press = undefined;
    drag = undefined;
    pressed?.stop.abort();
    if (pressed === undefined || dragged === undefined) {
      return;
    }

    cancelAnimationFrame(dragged.frame);
    dragged.layer.remove();
    pressed.item.removeAttribute(DRAGGING);
    pressed.item.style.removeProperty('translate');
    container.removeAttribute(SORTING);
    // The release of a drag is a click on the item it ends over: it is not a choice of it.
    swallow?.abort();
    swallow = new AbortController();
    const { signal } = swallow;
    const drop = (): void => {
      swallow?.abort();
    };

    container.addEventListener(
      'click',
      (event) => {
        event.stopPropagation();
        event.preventDefault();
        drop();
      },
      { capture: true, signal },
    );
    setTimeout(drop, 0);

    if (release) {
      // Where the pointer is let go, from the pointer's last place: the frame that draws the marker may not have run since the last move.
      const slot = dropSlot(pressed.at, dragged.spans, dragged.from);
      const ids = itemsOf(container).map((item) => idOf(item));
      const unchanged =
        ids.length === dragged.spans.length &&
        dragged.spans.every((span, index) => span.id === ids[index]);
      if (!slot.stays && unchanged) {
        const { order, onMove } = read();
        // The container knows only its own items: a drop past the last of them is before the first item of the list that it does not hold.
        onMove(
          pressed.id,
          slot.before ??
            (order === undefined
              ? undefined
              : dropBeyond(
                  order,
                  dragged.spans.map((span) => span.id),
                  pressed.id,
                )),
        );
      }
    }
  }

  function draw(pressed: Press, dragged: Drag): void {
    dragged.frame = 0;
    const { axis } = read();
    const span = dragged.spans[dragged.from];
    if (span === undefined) {
      return;
    }

    // The item follows the pointer along the axis, and stays among the others; the marker stands where a release would drop it.
    const travel = Math.min(Math.max(pressed.at - pressed.start, dragged.lower), dragged.upper);
    pressed.item.style.translate =
      axis === 'block'
        ? `0 ${String(travel * dragged.sign)}px`
        : `${String(travel * dragged.sign)}px 0`;
    const slot = dropSlot(pressed.at, dragged.spans, dragged.from);
    dragged.marker.hidden = slot.stays;
    const along = slot.edge * dragged.sign;
    dragged.marker.style.translate =
      axis === 'block'
        ? `${String(dragged.crossStart)}px ${String(along)}px`
        : `${String(along)}px ${String(dragged.crossStart)}px`;
  }

  function schedule(pressed: Press, dragged: Drag): void {
    dragged.frame = requestAnimationFrame(() => {
      draw(pressed, dragged);
    });
  }

  // The pointer has travelled far enough: the items are measured once, and the marker made.
  function begin(pressed: Press): Drag | undefined {
    const { axis } = read();
    const items = itemsOf(container);
    const from = items.indexOf(pressed.item);
    if (from < 0) {
      return undefined;
    }

    const rtl = axis === 'inline' && getComputedStyle(container).direction === 'rtl';
    const sign = rtl ? -1 : 1;
    const spans = items.map((item): Span => {
      const box = item.getBoundingClientRect();
      const [start, end] = axis === 'block' ? [box.top, box.bottom] : [box.left, box.right];
      return { id: idOf(item) ?? '', start: rtl ? -end : start, end: rtl ? -start : end };
    });
    const own = spans[from];
    const first = spans[0];
    const last = spans[spans.length - 1];
    if (own === undefined || first === undefined || last === undefined) {
      return undefined;
    }

    const box = container.getBoundingClientRect();
    const layer = container.ownerDocument.createElement('div');
    const marker = container.ownerDocument.createElement('div');
    layer.className = styles.layer ?? '';
    marker.className = styles.marker ?? '';
    marker.dataset.ovAxis = axis;
    marker.hidden = true;
    layer.setAttribute('popover', 'manual');
    layer.setAttribute('inert', '');
    layer.append(marker);
    homeOf(container).append(layer);
    layer.showPopover?.();
    if (axis === 'block') {
      marker.style.inlineSize = `${String(box.width)}px`;
    } else {
      marker.style.blockSize = `${String(box.height)}px`;
    }

    pressed.item.setAttribute(DRAGGING, '');
    container.setAttribute(SORTING, '');
    try {
      container.setPointerCapture(pressed.pointerId);
    } catch {
      // There is no such pointer to capture where the events are made up: the drag still follows the events it gets.
    }

    return {
      spans,
      from,
      layer,
      marker,
      crossStart: axis === 'block' ? box.left : box.top,
      crossSize: axis === 'block' ? box.width : box.height,
      lower: first.start - own.start,
      upper: last.end - own.end,
      sign,
      frame: 0,
    };
  }

  const onPointer = (event: PointerEvent): void => {
    const pressed = press;
    if (pressed?.pointerId !== event.pointerId) {
      return;
    }

    // A press goes on only while the list is on: one that the caller turned off after it began does not drag, and does not drop.
    const options = read();
    if (event.type === 'pointercancel' || options.enabled === false) {
      end(false);
      return;
    }

    const { axis } = options;
    const rtl = axis === 'inline' && getComputedStyle(container).direction === 'rtl';
    const along = axis === 'block' ? event.clientY : event.clientX;
    pressed.at = rtl ? -along : along;
    const across = axis === 'block' ? event.clientX : event.clientY;
    if (
      drag === undefined &&
      Math.hypot(pressed.at - pressed.start, across - pressed.cross) >= THRESHOLD
    ) {
      drag = begin(pressed);
      if (drag === undefined) {
        end(false);
        return;
      }
    }

    // The release is the last move, and the drop is decided at its coordinates, not by a frame that may not have run.
    if (event.type === 'pointerup') {
      end(true);
      return;
    }

    if (drag?.frame === 0) {
      schedule(pressed, drag);
    }
  };

  const onKey = (event: KeyboardEvent): void => {
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      end(false);
    }
  };

  const onPointerDown = (event: PointerEvent): void => {
    const options = read();
    const item = event.target instanceof Element ? event.target.closest<HTMLElement>(ITEM) : null;
    const id = idOf(item);
    // The primary button of a mouse or a pen, on an item. A touch scrolls what it is on.
    if (
      options.enabled === false ||
      item === null ||
      id === undefined ||
      !container.contains(item) ||
      event.button !== 0 ||
      !event.isPrimary ||
      event.pointerType === 'touch'
    ) {
      return;
    }

    // What the caller said is not a handle: the press is that element's own.
    const ignored =
      options.ignore === undefined || !(event.target instanceof Element)
        ? null
        : event.target.closest(options.ignore);
    if (ignored !== null && container.contains(ignored)) {
      return;
    }

    end(false);
    const rtl = options.axis === 'inline' && getComputedStyle(container).direction === 'rtl';
    const along = options.axis === 'block' ? event.clientY : event.clientX;
    const stop = new AbortController();
    const at = rtl ? -along : along;
    press = {
      id,
      item,
      pointerId: event.pointerId,
      start: at,
      at,
      cross: options.axis === 'block' ? event.clientX : event.clientY,
      stop,
    };
    const { signal } = stop;
    window.addEventListener('pointermove', onPointer, { signal });
    window.addEventListener('pointerup', onPointer, { signal });
    window.addEventListener('pointercancel', onPointer, { signal });
    window.addEventListener(
      'blur',
      () => {
        end(false);
      },
      { signal },
    );
    window.addEventListener('keydown', onKey, { signal, capture: true });
  };

  // Alt with the arrows of the axis moves the item that has the focus one place, and keeps the focus on it: the item that was moved may have been taken out of the document and put back.
  const onKeyDown = (event: KeyboardEvent): void => {
    const options = read();
    const item = event.target instanceof Element ? event.target.closest<HTMLElement>(ITEM) : null;
    const id = idOf(item);
    if (
      options.enabled === false ||
      options.keys === false ||
      id === undefined ||
      item === null ||
      !event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey ||
      event.defaultPrevented ||
      event.isComposing
    ) {
      return;
    }

    const rtl = options.axis === 'inline' && getComputedStyle(container).direction === 'rtl';
    const keys =
      options.axis === 'block'
        ? { back: 'ArrowUp', forward: 'ArrowDown' }
        : rtl
          ? { back: 'ArrowRight', forward: 'ArrowLeft' }
          : { back: 'ArrowLeft', forward: 'ArrowRight' };
    if (event.key !== keys.back && event.key !== keys.forward) {
      return;
    }

    // The key is the list's even at an end, where nothing moves.
    event.preventDefault();
    const ids = options.order ?? itemsOf(container).map((one) => idOf(one) ?? '');
    const moved = sortableStep(ids, id, event.key === keys.back ? -1 : 1);
    if (moved === undefined) {
      return;
    }

    options.onMove(id, moved.before);
    const owner = container.ownerDocument;
    requestAnimationFrame(() => {
      const again = itemsOf(container).find((one) => idOf(one) === id);
      if (again !== undefined && owner.activeElement !== again) {
        again.focus({ preventScroll: true });
      }
    });
  };

  container.addEventListener('pointerdown', onPointerDown);
  container.addEventListener('keydown', onKeyDown);
  return () => {
    end(false);
    swallow?.abort();
    container.removeEventListener('pointerdown', onPointerDown);
    container.removeEventListener('keydown', onKeyDown);
  };
}
