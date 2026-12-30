// The model of a stack of panes (`PaneStack`), as pure functions: how the height is divided, and what a moved edge makes of the weights.

/** What a stack says of a pane when it changes: its share against the others' and whether it is closed. No share: nobody sized the pane, and it is as high as what is in it, up to its default share. */
export type PaneStackState = { readonly weight?: number | undefined; readonly collapsed: boolean };
export type PaneSize = PaneStackState & {
  readonly id: string;
  /** The share of a pane that nobody sized. */
  readonly defaultWeight: number;
  /** The height of what is in the body. Absent: not known, and the pane takes its whole share. */
  readonly content?: number | undefined;
};

/** The least a body is drawn at: four rows of a tree in compact density. Less shows no place in it. */
export const PANE_MIN = 88;

/** The height of a header: the first is as high as a tool window's (`ToolHeader`). */
export const headerOf = (at: number): number => (at === 0 ? 41 : 32);

/** A drag released below two thirds of the minimum closes the pane, as one does the regions of the window. */
export const closes = (raw: number): boolean => raw < (PANE_MIN * 2) / 3;

const shareOf = ({ weight, defaultWeight }: PaneSize): number => weight ?? defaultWeight;

/** The most a body is given: what is in it, until a person sizes the pane. */
const mostOf = ({ weight, content }: PaneSize): number =>
  weight === undefined && content !== undefined ? Math.max(PANE_MIN, Math.ceil(content)) : Infinity;

/** What the headers leave of a stack this high. */
export const roomOf = (height: number, panes: readonly PaneSize[]): number =>
  Math.max(0, height - panes.reduce((sum, _pane, at) => sum + headerOf(at), 0));

/** Whether the headers and the least heights of the open bodies are higher than the stack, which then scrolls. */
export const overflows = (height: number, panes: readonly PaneSize[]): boolean =>
  panes.filter((pane) => !pane.collapsed).length * PANE_MIN > roomOf(height, panes);

/** The bodies that leave the division of the room, by id, with the height each has then: those under their least height, or those over what is in them, whichever are further out in all. */
function bounded(open: readonly PaneSize[], room: number): ReadonlyMap<string, number> {
  const total = open.reduce((sum, pane) => sum + shareOf(pane), 0);
  const all = open.map((pane) => {
    const size = (room * shareOf(pane)) / total;
    return { id: pane.id, size, bound: Math.min(mostOf(pane), Math.max(PANE_MIN, size)) };
  });
  const over = all.reduce((sum, { size, bound }) => sum + bound - size, 0);
  return new Map(
    all
      .filter(({ size, bound }) => (over >= 0 ? bound > size : bound < size))
      .map(({ id, bound }) => [id, bound]),
  );
}

const without = (open: readonly PaneSize[], out: ReadonlyMap<string, number>): PaneSize[] =>
  open.filter(({ id }) => !out.has(id));

/**
 * The height of each open body in a stack this high; the headers are always whole and a closed pane is not in the answer. The room is divided by the shares. A body that would be under its least height gets that, one that nobody sized gets no more
 * than what is in it, and the others divide the rest again; what nobody takes stays empty below the last pane. Where the least heights do not fit, every open body has its least height and the stack scrolls.
 */
export function resolvePanes(
  height: number,
  panes: readonly PaneSize[],
): ReadonlyMap<string, number> {
  let open = panes.filter((pane) => !pane.collapsed);
  if (overflows(height, panes)) {
    return new Map(open.map(({ id }) => [id, PANE_MIN]));
  }

  // As a flex line is resolved: of the bodies that are out of their bounds, the ones that are out on the side that matters more leave the division, until none is.
  const sizes = new Map<string, number>(open.map(({ id }) => [id, 0]));
  let room = roomOf(height, panes);
  for (let out = bounded(open, room); out.size > 0; out = bounded(open, room)) {
    for (const [id, bound] of out) {
      sizes.set(id, bound);
      room -= bound;
    }

    open = without(open, out);
  }

  // The bounds are rounded and not the sizes, so that the sizes add up to the height.
  const total = open.reduce((sum, pane) => sum + shareOf(pane), 0);
  let before = 0;
  for (const pane of open) {
    const share = shareOf(pane);
    sizes.set(
      pane.id,
      Math.round((room * (before + share)) / total) - Math.round((room * before) / total),
    );
    before += share;
  }

  return sizes;
}

/**
 * The panes after the edge between `above` and `below` was moved to where `above` is `size` px high, with `spare` px that no pane had: they go to the one below. Every open pane has a size of its own from then on, so nothing else moves. The shares of the
 * open panes keep their total, so a closed one keeps its share for when it opens again.
 */
export function movedPanes(
  panes: readonly PaneSize[],
  sizes: ReadonlyMap<string, number>,
  above: string,
  below: string,
  size: number,
  spare = 0,
): Readonly<Record<string, PaneStackState>> {
  const both = (sizes.get(above) ?? 0) + (sizes.get(below) ?? 0) + spare;
  const next = new Map([...sizes, [above, size], [below, both - size]]);
  const open = panes.filter((pane) => next.has(pane.id));
  const perPixel =
    open.reduce((sum, pane) => sum + shareOf(pane), 0) /
    open.reduce((sum, pane) => sum + (next.get(pane.id) ?? 0), 0);
  return Object.fromEntries(
    panes.map(({ id, weight, collapsed }) => {
      const drawn = next.get(id);
      return [
        id,
        {
          weight: drawn === undefined ? weight : Math.round(drawn * perPixel * 10_000) / 10_000,
          collapsed,
        },
      ];
    }),
  );
}

const scrolls = (element: Element): boolean =>
  ['auto', 'scroll'].includes(getComputedStyle(element).overflowY);

/** The first element in a body that scrolls, which has the height that the body gives it and says nothing of what is in it. */
function scrollerIn(element: Element): Element | undefined {
  for (const child of element.children) {
    const found = scrolls(child) ? child : scrollerIn(child);
    if (found !== undefined) {
      return found;
    }
  }

  return undefined;
}

/** What says how high the content of a body is: what is in the part that scrolls, and what stands beside that part. */
export function contentOf(body: Element): {
  readonly height: number;
  readonly parts: readonly Element[];
} {
  const scroller = scrollerIn(body);
  const beside = [...body.children].filter(
    (child) => scroller === undefined || !child.contains(scroller),
  );
  const parts = [...beside, ...(scroller?.children ?? [])];
  return {
    height: parts.reduce((sum, part) => sum + part.getBoundingClientRect().height, 0),
    parts,
  };
}
