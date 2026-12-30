// What a nested table does that a flat one does not: the keys of its rows, the focused row's place while the row is not mounted, and keeping
// the rows in view where they are when rows above them come, go, open or close.
import { useLayoutEffect, useRef, type RefObject } from 'react';
import { press, toggled } from '../../tree/tree';
import type { NestEntry } from './useNestRows';
import { bringIntoView, controlsOf, focusAcross, rowAt } from './useRowArrows';
import type { DataTableNest } from './types';

/** The keys of a table's rows. */
export type RowKeys = {
  /** A key on a focused row. */
  readonly onKey: (event: KeyboardEvent, row: HTMLTableRowElement) => void;
  /** A key on the region, which holds the focus while the focused row is not mounted. */
  readonly onRegionKey: (event: KeyboardEvent) => void;
  /** The focus is on its way to the region: no one pressed or tabbed there. */
  readonly parking: boolean;
  /** The click that is being heard was made by Enter, and is no press on the row. */
  readonly entering: boolean;
  /** Focuses the row in a place, as the arrows do. */
  readonly focusRow: (index: number) => void;
  /** Gives the focus to the region, and scrolls nothing. */
  readonly park: () => void;
};

/** The input a heading draws in the place of its name. */
const NAME_FIELD = '[data-ov-part="heading-field"] input';
/** How long after the last move of the person's the view is taken to be at rest, in ms. */
const REST = 200;
/** The keys that scroll a region or move along its rows. */
const PAGING = new Set(['PageUp', 'PageDown', 'ArrowUp', 'ArrowDown', 'Home', 'End']);

type Line = Pick<NestEntry<unknown>, 'id' | 'parent' | 'up'>;

/** Where the person is: a row, the control of it that had the focus (-1: the row itself) and where it stood. */
type Place = {
  readonly line: Line;
  readonly index: number;
  readonly control: number;
  /** The control is the name field of a heading. */
  readonly field?: boolean;
};

/** The place of what is focused or pressed in a row; undefined for anything else. */
function placeOf(
  region: Element,
  target: Element | null,
  entries: readonly Line[] | undefined,
): Place | undefined {
  const row =
    target !== null && region.contains(target)
      ? target.closest<HTMLTableRowElement>('tr[data-ov-nest]')
      : null;
  const index = Number(row?.getAttribute('data-ov-index'));
  const line = entries?.[index];
  if (row === null || line === undefined) {
    return undefined;
  }

  // A name field that goes leaves the focus to its heading, and not to the control that then has its place.
  const field = target!.closest('[data-ov-part="heading-field"]') !== null;
  return {
    line,
    index,
    control: field ? -1 : controlsOf(row).indexOf(target as HTMLElement),
    field,
  };
}

const same = (a: Line | undefined, b: Line | undefined) =>
  a?.id === b?.id && a?.parent === b?.parent;
const indexOfLine = (lines: readonly Line[], line: Line): number =>
  lines.findIndex((candidate) => same(candidate, line));

/**
 * THE RULE OF THE VIEW. What the reader looks at stays where it is. If the rows in view that are still there kept their order, the first of
 * them is held where it was. If a sort changed their order, the view moves only as far as more than half of them went, else not at all; one
 * single survivor moves nothing. None left (their group closed): the nearest row that held them. While the person scrolls (wheel, touch,
 * paging or arrow keys, scrollbar) nothing is written and nothing is owed: what they see when they stop is the new place.
 *
 * Answers where the region must be scrolled to for that, or undefined to leave it.
 */
function heldTop(
  before: readonly Line[],
  after: readonly Line[],
  top: number,
  rowHeight: number,
  height: number,
): number | undefined {
  const first = Math.floor(top / rowHeight);
  const view = before.slice(first, first + Math.ceil(height / rowHeight));
  if (view.length === 0 || same(after[first], view[0])) {
    return undefined;
  }

  const wanted = new Map(view.map((line, offset) => [line.id, offset]));
  const moved = new Map<number, number>();
  let found = 0;
  let inOrder = true;
  let previous = -1;
  // How far the first of the survivors, in the order they were in, went.
  let earliest = Number.POSITIVE_INFINITY;
  let firstBy = 0;
  for (let index = 0; index < after.length; index++) {
    const offset = wanted.get(after[index]!.id);
    if (offset !== undefined && same(after[index], view[offset])) {
      const by = index - first - offset;
      moved.set(by, (moved.get(by) ?? 0) + 1);
      found++;
      inOrder &&= offset > previous;
      previous = offset;
      if (offset < earliest) {
        earliest = offset;
        firstBy = by;
      }
    }
  }

  if (found === 0) {
    for (let line = view[0]!.up; line !== undefined; line = line.up) {
      const at = indexOfLine(after, line);
      if (at >= 0) {
        return at * rowHeight;
      }
    }

    return undefined;
  }

  if (found === 1) {
    return undefined;
  }

  let by = inOrder ? firstBy : 0;
  for (const [distance, count] of inOrder ? [] : moved) {
    if (count * 2 > found) {
      by = distance;
    }
  }

  return by === 0 ? undefined : top + by * rowHeight;
}

export function useNestView<TRow>(
  regionRef: RefObject<HTMLElement | null>,
  entries: ReadonlyArray<NestEntry<TRow>> | undefined,
  {
    rowHeight,
    order,
    nest,
    activatable,
    opens,
    ticks,
  }: {
    readonly rowHeight: number;
    /** Names the sort: a new one is the person's own reorder, and the view stays where it is. */
    readonly order: string;
    readonly nest: DataTableNest<TRow> | undefined;
    readonly activatable: boolean;
    /** The row's name opens something. */
    readonly opens: (row: Element) => boolean;
    /** Space ticks a row (`useRowRange`) and is not Enter. */
    readonly ticks: boolean;
  },
): { readonly keysRef: RefObject<RowKeys | undefined>; readonly scrollTopRef: RefObject<number> } {
  const keysRef = useRef<RowKeys | undefined>(undefined);
  // Read from the scroll event: after a commit the region may already have been cut to a shorter list.
  const scrollTopRef = useRef(0);
  const last = useRef<
    { readonly entries: ReadonlyArray<NestEntry<TRow>>; readonly order: string } | undefined
  >(undefined);
  const place = useRef<Place | undefined>(undefined);
  // A row a key asked for that was not mounted: it takes the focus once the window has followed the scroll.
  const wanted = useRef<Line | undefined>(undefined);
  const parking = useRef(false);
  const entering = useRef(false);
  // The person is scrolling (a write would also stop a wheel or momentum scroll in WebKit), and the position the table last wrote itself, whose event is not theirs.
  const scrolling = useRef(false);
  const wrote = useRef(-1);
  // The row that held the focused one, which was closed away, until it is drawn and takes the focus.
  const returning = useRef<Line | undefined>(undefined);
  const nested = entries !== undefined;

  // The person's own scrolling, and where the focus of the person is.
  useLayoutEffect(() => {
    if (!nested) {
      return undefined;
    }

    const region = regionRef.current!;
    const doc = region.ownerDocument;
    const view = doc.defaultView!;
    let timer: ReturnType<typeof setTimeout> | undefined;
    // A finger or a button is down on what scrolls.
    let held = false;
    const rest = () => {
      clearTimeout(timer);
      timer = setTimeout(() => {
        if (!held) {
          scrolling.current = false;
        }
      }, REST);
    };

    const move = () => {
      scrolling.current = true;
      returning.current = undefined;
      rest();
    };

    const onMove = (event: Event) => {
      held = event.type === 'touchstart' || (held && event.type === 'wheel');
      wanted.current = undefined;
      move();
    };

    const onScroll = () => {
      if (region.scrollTop !== wrote.current) {
        move();
      }

      wrote.current = -1;
    };

    // The scrollbar is the region's own: a press on the region itself holds it.
    const onDown = (event: Event) => {
      if (event.target === region) {
        held = true;
        move();
      }
    };

    const onUp = () => {
      if (held) {
        held = false;
        rest();
      }
    };

    // A release can be lost (cancelled, the capture taken, the window left): each ends the press too. A blur of an element passes the
    // window on its way down and is not the window's.
    const onBlur = (event: Event) => {
      if (event.target === view) {
        onUp();
      }
    };

    const onKeyDown = (event: KeyboardEvent) => {
      if (PAGING.has(event.key) || (event.key === ' ' && event.target === region)) {
        move();
      }
    };

    // A focus the person takes out of the table is theirs: its place is forgotten. A row the table removes or moves says the same, so it
    // is asked once the change is in: the table has then put the focus back, or on the region.
    const onFocusOut = (event: FocusEvent) => {
      if (event.relatedTarget instanceof Node && region.contains(event.relatedTarget)) {
        return;
      }

      const target = event.target as Element;
      queueMicrotask(() => {
        if (target.isConnected && !region.contains(doc.activeElement)) {
          place.current = undefined;
          wanted.current = undefined;
          returning.current = undefined;
        }
      });
    };

    const note = (event: Event) => {
      const target = event.target as Element;
      const at = placeOf(region, target, last.current?.entries);
      if (at !== undefined) {
        place.current = at;
        wanted.current = undefined;
        returning.current = undefined;
      } else if (target !== region) {
        place.current = undefined;
        wanted.current = undefined;
      }
    };

    const listeners = [
      [region, 'wheel', onMove],
      [region, 'touchstart', onMove],
      [region, 'touchend', onMove],
      [region, 'touchcancel', onMove],
      [region, 'scroll', onScroll],
      [region, 'pointerdown', onDown],
      [doc, 'pointerup', onUp],
      [doc, 'pointercancel', onUp],
      [doc, 'lostpointercapture', onUp],
      [view, 'blur', onBlur],
      [region, 'keydown', onKeyDown],
      [region, 'focusout', onFocusOut],
      [doc, 'focusin', note],
      [doc, 'pointerdown', note],
    ] as const;
    // Capture: a key or a focus is heard before the table's own handlers act on it.
    for (const [target, type, listener] of listeners) {
      target.addEventListener(type, listener as EventListener, { capture: true, passive: true });
    }

    return () => {
      clearTimeout(timer);
      for (const [target, type, listener] of listeners) {
        target.removeEventListener(type, listener as EventListener, { capture: true });
      }

      scrolling.current = false;
      place.current = undefined;
    };
  }, [regionRef, nested]);

  useLayoutEffect(() => {
    const region = regionRef.current!;
    const before = last.current;
    last.current = entries === undefined ? undefined : { entries, order };
    if (entries === undefined || nest === undefined) {
      keysRef.current = undefined;
      return;
    }

    if (before?.order === order && before.entries !== entries && !scrolling.current) {
      // The region says where it is, but for a region that was cut to a shorter list: it says its new end.
      const cut = region.scrollTop >= region.scrollHeight - region.clientHeight - 1;
      const from = cut ? Math.max(region.scrollTop, scrollTopRef.current) : region.scrollTop;
      const top =
        from > 0
          ? heldTop(before.entries, entries, from, rowHeight, region.clientHeight)
          : undefined;
      if (top !== undefined) {
        region.scrollTop = top;
        wrote.current = region.scrollTop;
        scrollTopRef.current = region.scrollTop;
      }
    }

    // A row that moved among the others was given its focus back while the change was made, and was then looked up among the old rows.
    if (before !== undefined && before.entries !== entries) {
      place.current = placeOf(region, region.ownerDocument.activeElement, entries) ?? place.current;
    }

    const drawn = (index: number) => rowAt(region, index);
    const park = () => {
      parking.current = true;
      region.focus({ preventScroll: true });
      parking.current = false;
    };

    // Focuses the row, scrolling no further than brings it into view.
    const goTo = (index: number) => {
      const row = drawn(index);
      if (row !== null) {
        wanted.current = undefined;
        focusAcross(region, row);
        return;
      }

      const line = entries[index]!;
      wanted.current = line;
      place.current = { line, index, control: -1 };
      park();
      bringIntoView(region, index, rowHeight);
    };

    // The focus follows its place: a row that left the window leaves it on the region, one that is gone on the row that held it.
    const held = place.current;
    const { activeElement, body } = region.ownerDocument;
    if (wanted.current !== undefined) {
      const index = indexOfLine(entries, wanted.current);
      if (index < 0) {
        wanted.current = undefined;
      } else if (drawn(index) !== null) {
        goTo(index);
      }
    } else if (held !== undefined && (activeElement === body || activeElement === region)) {
      let index = indexOfLine(entries, held.line);
      let { control } = held;
      // Who was typing a name has asked for no other row: the region has the focus then, where Enter does nothing and the arrows go on from here.
      const typing = held.field === true && index < 0;
      if (index < 0) {
        control = -1;
        // The nearest row that held it and is drawn; else the nearest there is, which takes the focus once it is drawn.
        let nearest = -1;
        for (let line = held.line.up; line !== undefined && index < 0; line = line.up) {
          const at = indexOfLine(entries, line);
          nearest = nearest < 0 ? at : nearest;
          index = at >= 0 && drawn(at) !== null ? at : -1;
        }

        index = index < 0 ? nearest : index;
        if (!typing && activeElement === body && index >= 0 && drawn(index) === null) {
          returning.current = entries[index];
        }

        index = index < 0 ? Math.min(held.index, entries.length - 1) : index;
      }

      const line = entries[index];
      place.current = line === undefined ? undefined : { line, index, control };
      // Only a focus that this change took is given back: one that was parked stays where it is.
      if (activeElement === body) {
        const row = drawn(index);
        if (row === null || typing) {
          park();
        } else {
          // A name field that only moved with its heading is still there.
          const field = held.field === true ? row.querySelector<HTMLElement>(NAME_FIELD) : null;
          (field ?? (control < 0 ? row : (controlsOf(row)[control] ?? row))).focus({
            preventScroll: true,
          });
        }
      }
    }

    if (returning.current !== undefined && region.ownerDocument.activeElement === region) {
      const index = indexOfLine(entries, returning.current);
      const row = index < 0 ? null : drawn(index);
      if (row !== null) {
        returning.current = undefined;
        row.focus({ preventScroll: true });
      }
    }

    /** Does what `key` means on the row at `index`; false when the table has no use for it there. */
    const act = (key: string, index: number, row: HTMLTableRowElement | null): boolean => {
      const entry = entries[index]!;
      const step = (from: number, by: number) => {
        let to = from + by;
        while (entries[to]?.loading === true) {
          to += by;
        }

        if (entries[to] === undefined) {
          return false;
        }

        goTo(to);
        return true;
      };

      switch (key) {
        case 'ArrowUp':
          return step(index, -1);
        case 'ArrowDown':
          return step(index, 1);
        case 'Home':
          step(-1, 1);
          return true;
        case 'End':
          step(entries.length, -1);
          return true;
        case 'ArrowLeft':
        case 'ArrowRight': {
          // The tree's own rule, over the row, the one that holds it and the one after it: all it looks at.
          const near = [entry.up, entry, entries[index + 1]].filter((line) => line !== undefined);
          const result = press(near, nest.open, entry.id, key);
          if (result.open !== nest.open) {
            goTo(index);
            nest.onOpenChange(result.open);
          } else if (result.stop !== entry.id) {
            if (key === 'ArrowRight') {
              // A row whose children are on their way has none to go to.
              if (entries[index + 1]?.loading === false) {
                goTo(index + 1);
              }
            } else if (entry.up !== undefined) {
              goTo(indexOfLine(entries, entry.up));
            }
          }

          return true;
        }

        case 'Enter':
        case ' ':
          // On the region these are the browser's: nothing is activated that is not on screen.
          if (row === null || (ticks && key === ' ')) {
            return false;
          }

          if (activatable || opens(row)) {
            entering.current = true;
            row.click();
            entering.current = false;
          } else if (entry.expandable) {
            nest.onOpenChange(toggled(nest.open, entry.id));
          }

          return true;
        default:
          return false;
      }
    };

    const run = (event: KeyboardEvent, index: number, row: HTMLTableRowElement | null) => {
      if (entries[index] !== undefined && act(event.key, index, row)) {
        event.preventDefault();
        event.stopPropagation();
      }
    };

    keysRef.current = {
      onKey: (event, row) => {
        run(event, Number(row.getAttribute('data-ov-index')), row);
      },
      onRegionKey: (event) => {
        if (place.current === undefined) {
          return;
        }

        const index = indexOfLine(entries, place.current.line);
        // Tab goes to the person's row first, and from there through its controls.
        if (event.key === 'Tab' && index >= 0) {
          event.preventDefault();
          goTo(index);
          return;
        }

        run(event, index, null);
      },
      get parking() {
        return parking.current;
      },
      get entering() {
        return entering.current;
      },
      focusRow: goTo,
      park,
    };
  });

  return { keysRef, scrollTopRef };
}
