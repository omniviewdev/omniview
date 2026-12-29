// Which groups of a long document are mounted. The engine is the kit's (TanStack Virtual through the snapshot adapter, as in the timeline):
// every group is measured, and a group above the view that turns out higher or lower than was thought moves the scroll position by as much,
// in the same frame. What is added here is that the element that scrolls is not this part's (`scroller.ts`), and that a group which holds the
// focus stays mounted wherever the view goes, with the nearest ones that the Tab key can go to from there and from the view.
import {
  measureElement as measuredSize,
  type Range,
  type VirtualItem,
  type Virtualizer,
} from '@tanstack/react-virtual';
import {
  startTransition,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from 'react';
import { createStepRangeExtractor } from '../../../table/useVirtualRows';
import { useVirtualizerSnapshot } from '../../../table/useVirtualizerSnapshot';
import type { Group, Snapshot } from '../engine/document';
import { endOf, offsetIn, scrollerOf, scrollTarget, viewSize } from './scroller';

/** The view until it has a size: more than a page shows. */
const FALLBACK = 1000;
/** Without an event for this long, the scrolling has ended. */
const SETTLED = 150;

/** The height that the first screen of a shorter document mounts. */
const FIRST_SCREEN = 1200;

function groupsOfScreen(groups: readonly Group[]): number {
  let height = 0;
  for (const [at, group] of groups.entries()) {
    height += group.height;
    if (height >= FIRST_SCREEN) {
      return at + 1;
    }
  }

  return groups.length;
}

/**
 * How many groups of a document that is not windowed are mounted. The ones past the first screen follow in a render that gives way to
 * whatever else the page has to do, so the first screen does not wait for them.
 */
export function useArrival({ text, groups }: Snapshot): number {
  const [arrived, arrive] = useState(-1);
  const first = groupsOfScreen(groups);
  const waits = first < groups.length && arrived !== text;
  useEffect(() => {
    if (waits) {
      startTransition(() => {
        arrive(text);
      });
    }
  }, [waits, text]);
  return waits ? first : groups.length;
}

type Engine = Virtualizer<Element, Element>;

/** The engine of one document, and what it is asked beside the window itself. */
class Controls {
  /** The group that has the focus. */
  held = -1;

  readonly #root: RefObject<HTMLElement | null>;
  readonly #range = createStepRangeExtractor(1);
  #answer: number[] = [];
  /** Where the engine believes the document to be. */
  #believed: number | undefined;
  /** The ends of the page since it was last still. Whoever goes to one of them goes to the end, also when it moves on the way. */
  #ends = new Set<number>();
  #engine: Engine | undefined;
  #scroller: Element | null = null;
  #look: (() => void) | undefined;

  constructor(root: RefObject<HTMLElement | null>) {
    this.#root = root;
  }

  readonly scroller = (): Element | null => {
    const root = this.#root.current;
    if (root === null || !root.isConnected) {
      return null;
    }

    if (this.#scroller?.contains(root) !== true) {
      this.#scroller = scrollerOf(root);
    }

    return this.#scroller;
  };

  /** Keeps the group that has the focus mounted, or none. */
  readonly hold = (group: number) => {
    this.held = group;
  };

  /** Reads the position again, after something that is no scrolling. */
  readonly look = () => {
    this.#look?.();
  };

  startOf(index: number): number {
    return this.#engine?.measurementsCache[index]?.start ?? 0;
  }

  readonly watchOffset = (
    engine: Engine,
    report: (offset: number, isScrolling: boolean) => void,
  ) => {
    const scroller = engine.scrollElement;
    const root = this.#root.current;
    this.#engine = engine;
    engine.shouldAdjustScrollPositionOnItemSizeChange = this.#isBeforeReader;
    if (scroller === null || root === null) {
      return undefined;
    }

    let timer: ReturnType<typeof setTimeout> | undefined;
    const tell = (isScrolling: boolean) => {
      this.#believed = offsetIn(scroller, root);
      report(this.#believed, isScrolling);
    };

    const look = () => {
      tell(false);
      this.keepEnd();
      this.restart();
    };

    const scrolled = () => {
      this.#ends.add(endOf(scroller));
      tell(true);
      clearTimeout(timer);
      timer = setTimeout(look, SETTLED);
    };

    const target = scrollTarget(scroller);
    this.#look = look;
    look();
    target.addEventListener('scroll', scrolled, { passive: true });
    return () => {
      clearTimeout(timer);
      this.#look = undefined;
      target.removeEventListener('scroll', scrolled);
    };
  };

  readonly watchSize = (
    engine: Engine,
    report: (size: { width: number; height: number }) => void,
  ) => {
    const scroller = engine.scrollElement;
    if (scroller === null) {
      return undefined;
    }

    // A tab that is hidden has no size, and is no reason to forget what was mounted in it.
    const measure = () => {
      const size = viewSize(scroller);
      report(size.height > 0 ? size : { ...size, height: FALLBACK });
    };

    measure();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    // In the next frame, for the reason that is given at the engine's options.
    let frame = 0;
    const observer = new ResizeObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(measure);
    });
    observer.observe(scroller);
    return () => {
      cancelAnimationFrame(frame);
      observer.disconnect();
    };
  };

  /**
   * Corrects the position by what the engine wants to change. The document can have been scrolled since the engine was told of it, and that is
   * not taken back.
   */
  readonly scrollTo = (
    offset: number,
    { adjustments = 0 }: { readonly adjustments?: number | undefined },
    engine: Engine,
  ) => {
    const scroller = engine.scrollElement;
    const root = this.#root.current;
    if (scroller !== null && root !== null) {
      const wanted = offset + adjustments;
      const change = wanted - (this.#believed ?? offsetIn(scroller, root));
      const before = scroller.scrollTop;
      scroller.scrollTop += change;
      // The page can be too short for all of it until the new heights are laid out. The engine asks for the rest then.
      const moved = scroller.scrollTop - before;
      this.#believed = wanted - (change - moved);
      // A scroll that the browser animates goes on to where it was going, by as much further.
      this.#ends = new Set([...this.#ends].map((end) => end + moved));
    }
  };

  /** The page is still, or is another one: only its end of now counts. */
  readonly restart = () => {
    this.#ends.clear();
    if (this.#scroller !== null) {
      this.#ends.add(endOf(this.#scroller));
    }
  };

  /** Goes on to the end when what stands before it turned out to be taller than was expected. */
  readonly keepEnd = () => {
    const scroller = this.#scroller;
    if (scroller === null) {
      return;
    }

    const at = scroller.scrollTop;
    const end = endOf(scroller);
    if (at < end - 1 && [...this.#ends].some((former) => Math.abs(at - former) <= 1)) {
      scroller.scrollTop = end;
    }

    this.#ends.add(end);
  };

  /** The groups to mount. `takesFocus` tells of a group whether the Tab key stops in it. */
  readonly extract = (range: Range, takesFocus: (index: number) => boolean): number[] => {
    const mounted = new Set(this.#range(range));
    const near = (from: number, step: 1 | -1) => {
      for (let index = from + step; index >= 0 && index < range.count; index += step) {
        if (takesFocus(index)) {
          mounted.add(index);
          return;
        }
      }
    };

    near(Math.min(...mounted), -1);
    near(Math.max(...mounted), 1);
    if (this.held >= 0 && this.held < range.count) {
      mounted.add(this.held);
      near(this.held, -1);
      near(this.held, 1);
    }

    // The same array for the same groups: that is what keeps a scroll within them from rendering.
    const answer = [...mounted].sort((one, other) => one - other);
    if (
      answer.length !== this.#answer.length ||
      answer.some((index, at) => index !== this.#answer[at])
    ) {
      this.#answer = answer;
    }

    return this.#answer;
  };

  /**
   * Whether something moves that was in view when a group turns out to have another height. What comes into view in the same moment has not been
   * seen elsewhere, and to correct the position for it would take back a part of a fast scroll, or stop one that the browser animates.
   */
  readonly #isBeforeReader = ({ index }: VirtualItem, _change: number, engine: Engine): boolean => {
    const scroller = engine.scrollElement;
    const root = this.#root.current;
    if (scroller === null || root === null) {
      return false;
    }

    const top = offsetIn(scroller, root);
    const bottom = top + scroller.clientHeight;
    const groups = engine.measurementsCache;
    const first = engine.getVirtualItemForOffset(top)?.index ?? 0;
    for (let at = Math.max(index + 1, first); at < groups.length; at += 1) {
      const group = groups[at]!;
      if (group.start >= bottom) {
        return false;
      }

      if (group.end > top && engine.itemSizeCache.has(group.key)) {
        return true;
      }
    }

    return false;
  };
}

export function useWindow(
  root: RefObject<HTMLElement | null>,
  { isWindowed: enabled, groups }: Snapshot,
  groupTakesFocus: (group: Group) => boolean,
  version: number,
) {
  const [controls] = useState(() => new Controls(root));
  const estimateSize = (index: number) => groups[index]?.height ?? 0;
  // What is known of a group holds while the text grows, until a name is defined or `groupTakesFocus` is another one.
  const known = useMemo(
    () => ({ of: groupTakesFocus, version, groups: new WeakMap<Group, boolean>() }),
    [groupTakesFocus, version],
  );
  const rangeExtractor = useMemo(
    () => (range: Range) =>
      controls.extract(range, (index) => {
        const group = groups[index];
        if (group === undefined) {
          return false;
        }

        const takes = known.groups.get(group) ?? known.of(group);
        known.groups.set(group, takes);
        return takes;
      }),
    [controls, groups, known],
  );
  const { virtualItems, totalSize, measureElement } = useVirtualizerSnapshot<Element, Element>({
    count: enabled ? groups.length : 0,
    // Without a window there is nothing to watch, and to ask for a size costs a layout.
    getScrollElement: enabled ? controls.scroller : () => null,
    estimateSize,
    getItemKey: (index) => groups[index]?.id ?? index,
    overscan: 1,
    // As in the table: a render inside the observer's callback changes what it observes, which WebKit reports as an error of the page. A
    // group is measured when it is mounted, in the same frame, so only a later change of its height waits.
    useAnimationFrameWithResizeObserver: true,
    initialRect: { width: 0, height: FALLBACK },
    rangeExtractor,
    observeElementOffset: controls.watchOffset,
    observeElementRect: controls.watchSize,
    scrollToFn: controls.scrollTo,
    measureElement: (element, entry, engine) =>
      measuredSize(element, entry, engine) ||
      (engine.measurementsCache[engine.indexFromElement(element)]?.size ?? FALLBACK),
  });
  // Text that is added is no reason to follow it, only heights that were wrong.
  const drawn = useRef(groups);
  useLayoutEffect(() => {
    if (enabled && drawn.current === groups) {
      controls.keepEnd();
    } else if (enabled) {
      controls.restart();
    }

    drawn.current = groups;
  }, [controls, enabled, groups, totalSize]);
  return { controls, enabled, items: virtualItems, totalSize, measure: measureElement };
}

export type { Controls };
