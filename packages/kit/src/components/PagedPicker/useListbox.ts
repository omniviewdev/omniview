import { useRef, useState, type KeyboardEvent, type RefObject, type UIEvent } from 'react';
import { windowOf, type RowWindow } from '../../log/window';
import { heightOf, useMeasure } from '../../shared/useMeasure';

/** Rows mounted beyond the rows in view on each side, and the step the window moves in (the log list's own values, `log/logViewModel.ts`): React draws a new window once per step, not once per row. */
const OVERSCAN = 8;
const STEP = 4;
/** The height of the list until it has been measured: more than the list ever shows, so that no row that may be in view is left out. */
const VIEWPORT_FALLBACK = 320;

const clientHeightOf = (element: Element): number => element.clientHeight;

type ListboxOptions = {
  /** The keys of the rows that can be chosen, in order: the list's rows, and nothing the list says of them (it is loading, it failed): that is outside the listbox. */
  readonly keys: readonly string[];
  /** What a row is, in px, until the stylesheet's is read from the probe. */
  readonly rowFallback: number;
  /** The reader chose the row at this place with a key. */
  readonly onToggle: (index: number) => void;
};

export type Listbox = {
  /** The rows to mount: from `start` up to, and not including, `end`, of the `keys.length` rows. */
  readonly window: RowWindow;
  readonly rowHeight: number;
  /** The place of the active row among the keys; -1 for a list with no row. */
  readonly active: number;
  /** The active row is the one that was moved to, and the first until one is. */
  readonly setActive: (index: number) => void;
  readonly onScroll: (event: UIEvent<HTMLDivElement>) => void;
  readonly onKeyDown: (event: KeyboardEvent<HTMLDivElement>) => void;
  /** Back to the top, with the first row active: a new query. */
  readonly reset: () => void;
  /** The first and the last row in view, and how far into the first the list is scrolled. */
  readonly look: () => { readonly first: number; readonly last: number; readonly offset: number };
  /** Scrolls so that the row at `index` is `offset` px above the top of the list. */
  readonly keep: (index: number, offset: number) => void;
};

/**
 * The arithmetic list of a picker, over two elements the caller draws and holds the refs of: `list`, the element that scrolls and holds the focus, and `probe`, a box as tall as a row, from the stylesheet. The refs are
 * the caller's, so that what the hook gives back is plain values that a render may read. The list's rows: which of the rows are mounted (every row is one height, so the window is arithmetic and does not depend on how many there are: `log/window.ts`), which row is active, and the keys of a
 * listbox with an active descendant. The focus stays on the list and the active row is what the focus is on. The active row is named by its key and not by its place, so a list that is read again keeps it; when the read
 * drops the row, the row that is where it was becomes the active one.
 */
export function useListbox(
  listRef: RefObject<HTMLDivElement | null>,
  probeRef: RefObject<HTMLDivElement | null>,
  { keys, rowFallback, onToggle }: ListboxOptions,
): Listbox {
  const rowHeight = useMeasure(probeRef, heightOf, rowFallback);
  const viewport = useMeasure(listRef, clientHeightOf, VIEWPORT_FALLBACK);
  const [scrollTop, setScrollTop] = useState(0);
  /** The active row, by its key, and the place it was last seen at: when a re-read drops the row, the list goes on from that place. */
  const [activeAt, setActiveAt] = useState<{ readonly key: string; readonly index: number }>();
  /** Where the list really is: the state only changes when the window does. */
  const top = useRef(0);

  const count = keys.length;
  const found = activeAt === undefined ? -1 : keys.indexOf(activeAt.key);
  // The active row is the one its key names. A row that a re-read dropped has no place in the list: the row that is where it was (the last, when the list is shorter) is the active one from then on, and the next key
  // moves from there.
  const active =
    keys.length === 0
      ? -1
      : activeAt === undefined
        ? 0
        : found >= 0
          ? found
          : Math.min(activeAt.index, keys.length - 1);
  const activeKey = keys[active];
  if (
    activeAt !== undefined &&
    activeKey !== undefined &&
    (activeKey !== activeAt.key || active !== activeAt.index)
  ) {
    setActiveAt({ key: activeKey, index: active });
  }

  const range = windowOf({ count, rowHeight, viewport, scrollTop, overscan: OVERSCAN, step: STEP });

  const scrollTo = (next: number) => {
    top.current = next;
    setScrollTop(next);
    if (listRef.current !== null) {
      listRef.current.scrollTop = next;
    }
  };

  const moveTo = (index: number) => {
    const to = Math.max(0, Math.min(keys.length - 1, index));
    const key = keys[to];
    if (key === undefined) {
      return;
    }

    setActiveAt({ key, index: to });
    // The row is brought into view, by the least that does it.
    const above = to * rowHeight;
    const below = above + rowHeight;
    if (above < top.current) {
      scrollTo(above);
    } else if (below > top.current + viewport) {
      scrollTo(below - viewport);
    }
  };

  const onScroll = (event: UIEvent<HTMLDivElement>) => {
    const next = event.currentTarget.scrollTop;
    top.current = next;
    const moved = windowOf({
      count,
      rowHeight,
      viewport,
      scrollTop: next,
      overscan: OVERSCAN,
      step: STEP,
    });
    if (moved.start !== range.start || moved.end !== range.end) {
      setScrollTop(next);
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    // The keys of a button inside the list are the button's, and a chord, a composition and a key with Shift are not the list's.
    if (
      event.target !== event.currentTarget ||
      event.nativeEvent.isComposing ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey
    ) {
      return;
    }

    const screenful = Math.max(1, Math.floor(viewport / rowHeight) - 1);
    switch (event.key) {
      case 'ArrowDown':
        moveTo(active + 1);
        break;
      case 'ArrowUp':
        moveTo(active - 1);
        break;
      case 'PageDown':
        moveTo(active + screenful);
        break;
      case 'PageUp':
        moveTo(active - screenful);
        break;
      case 'Home':
        moveTo(0);
        break;
      case 'End':
        moveTo(keys.length - 1);
        break;
      case ' ':
      case 'Enter':
        if (!event.repeat && active >= 0) {
          onToggle(active);
        }

        break;
      default:
        return;
    }

    event.preventDefault();
  };

  return {
    window: range,
    rowHeight,
    active,
    setActive: (index) => {
      const key = keys[index];
      if (key !== undefined) {
        setActiveAt({ key, index });
      }
    },
    onScroll,
    onKeyDown,
    reset: () => {
      setActiveAt(undefined);
      scrollTo(0);
    },
    look: () => {
      const first = Math.floor(top.current / rowHeight);
      return {
        first,
        last: Math.max(first, Math.ceil((top.current + viewport) / rowHeight) - 1),
        offset: top.current - first * rowHeight,
      };
    },
    keep: (index, offset) => {
      scrollTo(Math.max(0, index * rowHeight + offset));
    },
  };
}
