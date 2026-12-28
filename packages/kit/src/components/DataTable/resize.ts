// A person sizes a column by dragging the end edge of its header, or with the keys of the handle that stands there (T-30, MNR-T10).
//
// A drag does not go through React. Each animation frame the planner is run again over the inputs the last commit drew from, with the dragged column
// at the width the pointer is at (a width of the person's: counted with the fixed columns, its kind kept, so that the pins are planned from it), and what
// changed is written to the DOM by hand: the `<col>`s and the `<table>` get a `style.width`, which an inline width the stylesheet's `--_width` does not
// beat. That is the cheapest live resize that was measured (P-B, `docs/ui-next/baseline/columns/COLUMNS-CAMPAIGN.md`: 0.06 ms of style a move, where a
// custom property that the table's whole subtree inherits costs 14 to 18 times that), and no row renders. No pin offset is written: the pinned columns
// are the selection column and the identity, and the identity is held to the width at which they stay pinned. At the release the owner is told the width,
// once; the first commit after it takes the hand-written widths back, and the commit draws the same numbers.
//
// What the controller knows of the table it reads from `facts`, which the table writes in a layout effect: a drag reads what the last commit drew, and a
// render never reads the controller (the React Compiler memoizes a render by its inputs, so a read of state that changes in a handler would be stale: T-10).
import { readChoices, sized, type ColumnChooserColumn } from '../ColumnChooser/columnChoices';
import { CELL_INSET, EDGE_INSET } from '../TableFit/fitColumns';
import { planFit, type FitInput, type FitPlan } from '../TableFit/planFit';
import type { DataTableLayout } from './types';

/** The attribute of a handle (`TableHeader` draws it): its value is the id of the column the handle sizes. */
const HANDLE_ATTRIBUTE = 'data-ov-resize';
const HANDLE = `[${HANDLE_ATTRIBUTE}]`;

/** What a handle says of its keys and of a double click, as the mock's handle does. */
export const RESIZE_HINT =
  'Left and Right adjust width by 8 pixels. Shift changes by 32 pixels. Enter, Home or a double click fits the column to its content. Delete or Backspace returns it to its automatic width.';

/** The widest the person makes a column, in px. */
export const MAX_WIDTH = 800;
/** What an arrow key moves the end edge by, in px; with Shift. */
const STEP = 8;
const BIG_STEP = 32;

/** What the table drew with at the last commit, and who is told when the person changes a width. */
export type ResizeFacts = {
  /** The columns the table declares, those the layout hides included: a width is told with the whole choice of columns, which is read from them. */
  readonly declared: readonly ColumnChooserColumn[];
  /** The columns drawn, in order: the selection column, when there is one, is not among them. */
  readonly columns: ReadonlyArray<{ readonly id: string; readonly header: string }>;
  /** The slots before `columns` in the plan: the selection column. */
  readonly lead: number;
  /** The planner's inputs, one for each slot. */
  readonly inputs: readonly FitInput[];
  readonly plan: FitPlan;
  /** The width the columns share, in px. */
  readonly available: number;
  readonly layout: DataTableLayout | undefined;
  readonly onChange: (next: DataTableLayout) => void;
  /** The live region of the table, where a key says what it did. */
  readonly status: Element | null;
};

/** The plan with the column in `slot` at `width`: a width of the person's, which is counted with the fixed columns whatever the kind and leaves the kind for the pins. */
export function planWith(
  inputs: readonly FitInput[],
  slot: number,
  width: number,
  available: number,
): FitPlan {
  return planFit(
    inputs.map((input, index) =>
      index === slot
        ? { ...input, natural: width, min: width, read: width, full: width, user: true }
        : input,
    ),
    available,
  );
}

/** The width the column in `slot` would be drawn at with `width` as the person's: more than `width` when it is the one that fills the table. */
const drawnAt = ({ inputs, available }: ResizeFacts, slot: number, width: number) =>
  planWith(inputs, slot, width, available).widths[slot];

export type WidthLimits = {
  /** The narrowest the column goes: what it needs, its floor, so that a header is never cut; for a column that is pinned, no narrower than the width at which the pins it has would change. */
  readonly floor: number;
  readonly ceiling: number;
};

function samePins(a: readonly boolean[], b: readonly boolean[]): boolean {
  return a.length === b.length && a.every((pinned, index) => pinned === b[index]);
}

/**
 * The width nearest `edge` that `holds` all the way from `here`, where it holds: found by halving, as the sums the planner pins by only grow with the width, so the widths at which it holds are one run and `here` is in it.
 */
function reach(holds: (width: number) => boolean, here: number, edge: number): number {
  if (holds(edge)) {
    return edge;
  }

  let inside = here;
  let outside = edge;
  while (Math.abs(outside - inside) > 1) {
    const middle = Math.floor((inside + outside) / 2);
    if (holds(middle)) {
      inside = middle;
    } else {
      outside = middle;
    }
  }

  return inside;
}

/**
 * How narrow and how wide the column in `slot` goes. A column that is pinned (the identity, and what is pinned with it) is held to the widths at which the planner still pins what it pins now: a group that takes too
 * much of the container is dropped whole (`planFit`: half of it, and the 96 px the rest keeps), and the identity would stop sticking where the person drags it. And the other way: what is declared before the identity is
 * pinned with it only while the two stay within half of the container, so a narrower identity can be pinned with more than a wide one, and the pins would change as it narrows. Those widths are found with the planner itself,
 * and hold whatever the rules of the planner are: from the width the column has now (a width at which the pins hold) each end is searched outward, not from the floor, which may not hold them at all.
 */
export function widthLimits(
  { inputs, plan, available }: Pick<ResizeFacts, 'inputs' | 'plan' | 'available'>,
  slot: number,
): WidthLimits {
  const floor = inputs[slot]?.floor ?? 0;
  if (!plan.pinned[slot]) {
    return { floor, ceiling: MAX_WIDTH };
  }

  // The pins are those the planner draws at the width the column has, which is the plan the first frame of a drag draws: the one the commit drew, but for a pixel where a sum is at a limit.
  const here = Math.min(MAX_WIDTH, Math.max(floor, plan.widths[slot] ?? floor));
  const pins = planWith(inputs, slot, here, available).pinned;
  const holds = (width: number) => samePins(planWith(inputs, slot, width, available).pinned, pins);
  return { floor: reach(holds, here, floor), ceiling: reach(holds, here, MAX_WIDTH) };
}

const within = ({ floor, ceiling }: WidthLimits, width: number) =>
  Math.max(floor, Math.min(ceiling, width));

/** What a cell draws that takes room and has no text to measure instead: a glyph, an image, a control's box, an empty box (a dot, a half of a name the stylesheet draws). */
const LEAF = 'svg, img, input, canvas, span:empty';

/** Where the content of a node is, in px: the edges it is drawn between, and what it needs past `right` to be whole. */
type Extent = { readonly left: number; readonly right: number; readonly more: number };

const extentOf = (rect: DOMRect): Extent | null =>
  rect.width > 0 || rect.height > 0 ? { left: rect.left, right: rect.right, more: 0 } : null;

/**
 * What the content of `element` needs, whatever width its column has now. A box that holds other things is as wide as they are, not as wide as it was stretched. What a box cuts (a text past its end, an empty box that scrolls) is
 * added to what stands after it, so that a mark or a `+N` keeps its width and its gap. A box of 1 px is a word that is visually hidden and takes no room. A meter fills whatever it is given, so it counts at the least its track
 * takes, with its value beside it.
 */
function extent(element: Element, range: Range): Extent | null {
  const box = element.getBoundingClientRect();
  if (box.width > 0 && box.width <= 1 && box.height <= 1) {
    return null;
  }

  if (element.matches('[data-ov-part="meter"]')) {
    const track = element.querySelector('[data-ov-part="track"]');
    if (track !== null) {
      const value = element.querySelector('[data-ov-part="value"]')?.getBoundingClientRect();
      const least =
        Number.parseFloat(
          track.ownerDocument.defaultView?.getComputedStyle(track).minWidth ?? '',
        ) || 0;
      const beside =
        value === undefined ? 0 : value.left - track.getBoundingClientRect().right + value.width;
      return { left: box.left, right: box.left + least + beside, more: 0 };
    }
  }

  if (element.matches(LEAF)) {
    const drawn = extentOf(box);
    return drawn === null
      ? null
      : { ...drawn, more: Math.max(0, element.scrollWidth - element.clientWidth) };
  }

  const parts: Extent[] = [];
  for (const node of element.childNodes) {
    let part: Extent | null = null;
    if (node instanceof Element) {
      part = extent(node, range);
    } else if (node.nodeType === Node.TEXT_NODE && node.nodeValue?.trim() !== '') {
      range.selectNodeContents(node);
      part = extentOf(range.getBoundingClientRect());
    }

    if (part !== null) {
      parts.push(part);
    }
  }

  if (parts.length === 0) {
    return null;
  }

  let left = Infinity;
  let drawn = -Infinity;
  let needed = -Infinity;
  for (const part of parts) {
    let shift = 0;
    for (const before of parts) {
      // A px of slack: rects are fractional.
      if (before !== part && before.right <= part.left + 1) {
        shift += before.more;
      }
    }

    left = Math.min(left, part.left);
    drawn = Math.max(drawn, part.right);
    needed = Math.max(needed, part.right + part.more + shift);
  }

  // A cell is not cut at its own box: its content is measured against the column it is in.
  const right = box.width > 0 && element.tagName !== 'TD' ? Math.min(drawn, box.right) : drawn;
  return { left, right, more: needed - right };
}

/**
 * The width the content of the column in `slot` needs, in px: the widest of its mounted cells, each with the insets of the cell; 0 when there is nothing to measure. A cell aligned to the end needs its content's own width and both insets
 * (a line too long for it starts at its start edge); any other needs what is from its start edge to the end of its content, and the inset after it. The rows in view are what the person sees, as a grid fits a column to its rendered
 * cells. It is one pass of reads with no write between them, once for the gesture: no row renders and nothing is measured while the person drags or scrolls.
 */
function contentWidth(table: HTMLTableElement, slot: number, slots: number): number {
  const range = table.ownerDocument.createRange();
  const insetStart = slot === 0 ? EDGE_INSET : CELL_INSET;
  const insetEnd = slot === slots - 1 ? EDGE_INSET : CELL_INSET;
  let widest = 0;
  for (const row of table.querySelectorAll(':scope > tbody > tr[data-ov-index]')) {
    const cell = row.children[slot];
    const content = cell === undefined ? null : extent(cell, range);
    if (cell !== undefined && content !== null) {
      const end = content.right + content.more;
      widest = Math.max(
        widest,
        cell.getAttribute('data-ov-align') === 'end'
          ? end - content.left + insetStart + insetEnd
          : end - cell.getBoundingClientRect().left + insetEnd,
      );
    }
  }

  return Math.ceil(widest);
}

function slotOf(facts: ResizeFacts, id: string): number {
  const at = facts.columns.findIndex((column) => column.id === id);
  return at < 0 ? -1 : at + facts.lead;
}

/**
 * The layout with `width` for the column `id`, or with no width for it (it is sized by the table again). The other widths are kept, those of columns the table does not draw included. The order and the hidden list go with it, as the
 * chooser writes them: a width is never a place (`sized`).
 */
function widthsWith(facts: ResizeFacts, id: string, width: number | undefined): DataTableLayout {
  const widths: Record<string, number> = {};
  for (const [column, given] of Object.entries(facts.layout?.widths ?? {})) {
    if (column !== id) {
      widths[column] = given;
    }
  }

  if (width !== undefined) {
    widths[id] = width;
  }

  return sized(readChoices(facts.declared, facts.layout), facts.layout, widths);
}

/** A drag in progress: where it began, where the pointer is, and what has been written to the DOM. */
type Drag = {
  readonly id: string;
  readonly handle: HTMLElement;
  readonly colgroup: HTMLTableColElement | null;
  readonly pointerId: number;
  readonly startX: number;
  readonly startWidth: number;
  /** The facts the limits were worked out from: a commit in the middle of the drag that changes them has them worked out again. */
  basis: ResizeFacts;
  limits: WidthLimits;
  /** Where the pointer is, and the frame that will draw it (0: none). */
  x: number;
  frame: number;
  /** The width drawn last. */
  width: number;
  /** What was written to each `<col>` and to the table: what the screen shows is that, and where nothing was written, what the last commit drew. */
  readonly written: Array<number | undefined>;
  total: number | undefined;
};

export type Resize = {
  /** Listens on the table, for the handles in it. The facts are asked for when an event needs them; the returned function stops it all. */
  readonly bind: (table: HTMLTableElement, facts: () => ResizeFacts | null) => () => void;
  /** Called after every commit: the first one after a release takes the hand-written widths back, whether or not the plan changed. */
  readonly settle: () => void;
};

/** One controller for one table: not one for each header. */
export function createResize(): Resize {
  let bound: HTMLTableElement | null = null;
  /** A release told the owner a width, and the commit that draws it has not come. */
  let waiting = false;
  /** The frame that takes the written widths back when that commit does not come: the owner did not take the width. */
  let rescue = 0;
  /** What a drag in progress does when a commit has come (`settle` calls it): set while the table is bound. */
  let follow: (() => void) | null = null;

  const clear = () => {
    if (bound === null) {
      return;
    }

    bound.style.width = '';
    bound.removeAttribute('data-ov-drag-overflow');
    for (const col of bound.querySelector('colgroup')?.children ?? []) {
      (col as HTMLElement).style.width = '';
    }
  };

  const settle = () => {
    follow?.();
    if (!waiting) {
      return;
    }

    waiting = false;
    cancelAnimationFrame(rescue);
    rescue = 0;
    clear();
  };

  const bind = (table: HTMLTableElement, facts: () => ResizeFacts | null) => {
    let active: Drag | null = null;
    bound = table;

    /** The handle an event is for, when it is one of this table's own (a table inside a cell has handles of its own). */
    const handleOf = (
      event: Event,
    ): { readonly handle: HTMLElement; readonly id: string } | null => {
      const handle =
        event.target instanceof Element ? event.target.closest<HTMLElement>(HANDLE) : null;
      const id = handle?.getAttribute(HANDLE_ATTRIBUTE) ?? null;
      return handle === null || id === null || handle.closest('table') !== table
        ? null
        : { handle, id };
    };

    const say = (current: ResizeFacts, text: string) => {
      if (current.status !== null) {
        current.status.textContent = text;
      }
    };

    // ---- the pointer ----

    const paint = (drag: Drag, current: ResizeFacts, plan: FitPlan) => {
      const cols = drag.colgroup?.children;
      for (const [slot, width] of plan.widths.entries()) {
        const col = cols?.[slot] as HTMLElement | undefined;
        if (col !== undefined && width !== (drag.written[slot] ?? current.plan.widths[slot])) {
          col.style.width = `${width}px`;
          drag.written[slot] = width;
        }
      }

      if (plan.total !== (drag.total ?? current.plan.total)) {
        table.style.width = `${plan.total}px`;
        table.toggleAttribute('data-ov-drag-overflow', plan.total > current.available);
        drag.total = plan.total;
      }
    };

    const stop = () => {
      const drag = active;
      if (drag === null) {
        return;
      }

      active = null;
      if (drag.frame !== 0) {
        cancelAnimationFrame(drag.frame);
      }

      const { ownerDocument } = drag.handle;
      drag.handle.removeEventListener('pointermove', move);
      drag.handle.removeEventListener('pointerup', up);
      drag.handle.removeEventListener('pointercancel', abandon);
      ownerDocument.removeEventListener('keydown', escape, true);
      ownerDocument.removeEventListener('lostpointercapture', lost);
      if (drag.handle.hasPointerCapture(drag.pointerId)) {
        drag.handle.releasePointerCapture(drag.pointerId);
      }
    };

    /** The drag ends and the table is as the last commit drew it: Escape, a pointer the browser took back, a column that is gone. */
    function abandon() {
      stop();
      clear();
    }

    /** The pointer is no longer with the handle (the browser took it, or the handle left the page: the event is then the document's own), so nothing delivers the rest of the drag. */
    function lost(event: PointerEvent) {
      if (event.pointerId === active?.pointerId) {
        abandon();
      }
    }

    /** Draws `asked` held to the limits. False: there is no column to draw it in any more, and the drag is over. */
    const draw = (drag: Drag, asked: number): boolean => {
      const current = facts();
      const slot = current === null ? -1 : slotOf(current, drag.id);
      if (current === null || slot < 0) {
        abandon();
        return false;
      }

      // A commit changed what the plan is drawn from (the container's size, the rows, a column that came or went): the widths written by hand were written over the plan before it, and are no part of the plan after it, whose
      // slots may not be the same either. They are taken back, and the whole plan is drawn again whether or not the width of this column changed.
      const redraw = current !== drag.basis;
      if (redraw) {
        drag.basis = current;
        drag.limits = widthLimits(current, slot);
        clear();
        drag.written.length = 0;
        drag.total = undefined;
      }

      const width = within(drag.limits, asked);
      if (redraw || width !== drag.width) {
        paint(drag, current, planWith(current.inputs, slot, width, current.available));
        drag.width = width;
      }

      return true;
    };

    const widthAt = (drag: Drag, x: number) => Math.round(drag.startWidth + x - drag.startX);

    function move(event: PointerEvent) {
      const drag = active;
      if (drag?.pointerId !== event.pointerId) {
        return;
      }

      // The pointer can report faster than the screen draws: the frame draws where it is by then.
      drag.x = event.clientX;
      if (drag.frame === 0) {
        drag.frame = requestAnimationFrame(frame);
      }
    }

    function frame() {
      const drag = active;
      if (drag !== null) {
        drag.frame = 0;
        draw(drag, widthAt(drag, drag.x));
      }
    }

    function up(event: PointerEvent) {
      const drag = active;
      if (drag?.pointerId !== event.pointerId) {
        return;
      }

      drag.x = event.clientX;
      if (!draw(drag, widthAt(drag, drag.x))) {
        return;
      }

      const { id, width, startWidth } = drag;
      stop();
      const current = facts();
      // A press and a release, a drag that came back, or a column that fills the table and is drawn as it was: nothing to tell, and the table is as it was.
      if (
        current === null ||
        width === startWidth ||
        drawnAt(current, slotOf(current, id), width) === startWidth
      ) {
        clear();
        return;
      }

      // The owner is told once. The commit that comes of it draws these widths and takes the hand-written ones back; if it does not come, the next frame does.
      waiting = true;
      rescue = requestAnimationFrame(() => {
        rescue = 0;
        settle();
      });
      current.onChange(widthsWith(current, id, width));
    }

    function escape(event: KeyboardEvent) {
      if (event.key === 'Escape') {
        event.stopPropagation();
        abandon();
      }
    }

    const press = (event: PointerEvent) => {
      const target = handleOf(event);
      const current = facts();
      if (target === null || current === null || event.button !== 0 || !event.isPrimary) {
        return;
      }

      const slot = slotOf(current, target.id);
      const startWidth = current.plan.widths[slot];
      if (slot < 0 || startWidth === undefined) {
        return;
      }

      // A drag that never ended (its handle went away) and a release whose commit has not come are over.
      abandon();
      settle();
      const { handle } = target;
      // A handle cancels its press (base.css): in WebKit a drag selects the nearest selectable text whatever the handle's own `user-select` is. `click` and `dblclick` still come.
      event.preventDefault();
      handle.setPointerCapture(event.pointerId);
      active = {
        id: target.id,
        handle,
        colgroup: table.querySelector('colgroup'),
        pointerId: event.pointerId,
        startX: event.clientX,
        startWidth,
        basis: current,
        limits: widthLimits(current, slot),
        x: event.clientX,
        frame: 0,
        width: startWidth,
        written: [],
        total: undefined,
      };
      handle.addEventListener('pointermove', move);
      handle.addEventListener('pointerup', up);
      handle.addEventListener('pointercancel', abandon);
      handle.ownerDocument.addEventListener('keydown', escape, true);
      handle.ownerDocument.addEventListener('lostpointercapture', lost);
    };

    // A commit in the middle of a drag (it is told after every commit): a column that is gone, or a handle that left the page, ends it, and with it the widths written over the plan that is gone; otherwise the drag is drawn again from the commit.
    follow = () => {
      const drag = active;
      if (drag === null) {
        return;
      }

      const current = facts();
      if (current === null || !drag.handle.isConnected || slotOf(current, drag.id) < 0) {
        abandon();
      } else if (drag.frame === 0) {
        // The pointer may not move again: the next frame draws the plan of the commit with the column where the pointer is.
        drag.frame = requestAnimationFrame(frame);
      }
    };

    // ---- the keys ----

    const change = (current: ResizeFacts, id: string, width: number | undefined) => {
      current.onChange(widthsWith(current, id, width));
    };

    const nameOf = (current: ResizeFacts, id: string, slot: number) =>
      current.columns[slot - current.lead]?.header ?? id;

    /**
     * Gives the column `width` and says so. A column that fills the table is drawn wider than a width under that: such a width would change nothing on screen and lose the one the person gave, so it is not taken.
     */
    const give = (current: ResizeFacts, id: string, slot: number, width: number, said: string) => {
      const from = current.plan.widths[slot];
      if (width !== from && drawnAt(current, slot, width) === from) {
        say(
          current,
          `${nameOf(current, id, slot)} column fills the table at ${String(from)} pixels`,
        );
        return;
      }

      say(current, `${nameOf(current, id, slot)} column ${said} ${String(width)} pixels`);
      if (current.layout?.widths?.[id] !== width) {
        change(current, id, width);
      }
    };

    const nudge = (current: ResizeFacts, id: string, by: number) => {
      const slot = slotOf(current, id);
      const from = current.plan.widths[slot];
      if (slot < 0 || from === undefined) {
        return;
      }

      const width = within(widthLimits(current, slot), from + by);
      // At a limit the key changes nothing, and a column the table sizes stays so.
      if (width === from) {
        say(current, `${nameOf(current, id, slot)} column width ${String(width)} pixels`);
        return;
      }

      give(current, id, slot, width, 'width');
    };

    /**
     * The column is made as wide as its content: its header (its floor never cuts it) and the widest of its rendered cells, held to the limits a drag is held to. The width is the person's, as a drag's is; a second fit finds
     * the same width and tells nobody, as a double click on the divider of a list in Finder or of a sheet in Excel does. With no row mounted there is no content, and nothing changes.
     */
    const fit = (current: ResizeFacts, id: string) => {
      const slot = slotOf(current, id);
      if (slot < 0) {
        return;
      }

      const content = contentWidth(table, slot, current.inputs.length);
      if (content === 0) {
        say(current, `${nameOf(current, id, slot)} column has no content to fit`);
        return;
      }

      give(
        current,
        id,
        slot,
        within(widthLimits(current, slot), content),
        'fitted to its content,',
      );
    };

    /** The column goes back to the width the table gives it: the one the person set is forgotten. */
    const restore = (current: ResizeFacts, id: string) => {
      const slot = slotOf(current, id);
      if (slot < 0) {
        return;
      }

      say(current, `${nameOf(current, id, slot)} column width is automatic`);
      if (current.layout?.widths !== undefined && Object.hasOwn(current.layout.widths, id)) {
        change(current, id, undefined);
      }
    };

    const key = (event: KeyboardEvent) => {
      const target = handleOf(event);
      const current = facts();
      if (
        target === null ||
        current === null ||
        active !== null ||
        event.altKey ||
        event.ctrlKey ||
        event.metaKey
      ) {
        return;
      }

      if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
        // The arrow would scroll the region sideways.
        event.preventDefault();
        nudge(
          current,
          target.id,
          (event.key === 'ArrowRight' ? 1 : -1) * (event.shiftKey ? BIG_STEP : STEP),
        );
      } else if (event.key === 'Enter' || event.key === 'Home') {
        event.preventDefault();
        fit(current, target.id);
      } else if (event.key === 'Delete' || event.key === 'Backspace') {
        event.preventDefault();
        restore(current, target.id);
      }
    };

    const doubleClick = (event: MouseEvent) => {
      const target = handleOf(event);
      const current = facts();
      if (target !== null && current !== null) {
        fit(current, target.id);
      }
    };

    table.addEventListener('pointerdown', press);
    table.addEventListener('keydown', key);
    table.addEventListener('dblclick', doubleClick);
    return () => {
      table.removeEventListener('pointerdown', press);
      table.removeEventListener('keydown', key);
      table.removeEventListener('dblclick', doubleClick);
      abandon();
      follow = null;
      settle();
      bound = null;
    };
  };

  return { bind, settle };
}
