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
import type { Group, MarkdownDocument, Snapshot } from '../engine/document';
import { FEWEST_WINDOWED, LONGEST_SLICE, MOST_IN_SLICE } from '../engine/limits';
import { page } from '../engine/page';
import { endOf, offsetIn, scrollerOf, scrollTarget, viewSize } from './scroller';

/** The view until it has a size: more than a page shows. */
const FALLBACK = 1000;
/** Without an event for this long, the scrolling has ended. */
const SETTLED = 150;
/** A key scrolls within this long, or something else took it. */
const ANSWERED = 500;

/** The groups whose height is read in the frame that mounts them. */
const MEASURED_AT_ONCE = 12;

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

const textOf = ({ items, notes = [] }: Group) =>
  items.reduce(
    (size, item) =>
      size +
      (item.kind === 'region' ? item.members : [item]).reduce(
        (sum, { text }) => sum + text.length,
        0,
      ),
    notes.length,
  );

type Arrived = {
  /** The document these are of. */
  readonly of: number;
  /** The groups that have been mounted. */
  readonly groups: number;
  /** The characters that the next ones may have. */
  readonly room: number;
  /** They have more elements than a page is to hold. */
  readonly isFull: boolean;
};

function sliceEnd(groups: readonly Group[], { groups: from, room }: Arrived): number {
  let left = room;
  for (let at = from; at < groups.length; at += 1) {
    left -= textOf(groups[at]!);
    if (left < 0) {
      return Math.max(at, from + 1);
    }
  }

  return groups.length;
}

/** The document of a text. While other documents of the page are read, it is still that of the text before. */
export function useReading(document: MarkdownDocument, source: string, live: boolean): Snapshot {
  'use no memo'; // Whether there is room is another answer in each step.
  const [turn, again] = useState(0);
  const hasRoom = document.hasRoomFor(source);
  useEffect(
    () =>
      hasRoom
        ? undefined
        : page.next(() => {
            again((times) => times + 1);
          }),
    // Each turn can come to a page that is busy again.
    [document, source, hasRoom, turn],
  );
  useEffect(
    () =>
      document.watch(() => {
        again((times) => times + 1);
      }),
    [document],
  );
  return hasRoom ? document.read(source, live) : document.snapshot;
}

/**
 * How many groups of a document that is not windowed are mounted, and whether it has to be windowed after all. What is behind the first
 * screen follows in slices, in renders that give way to whatever else the page has to do. After each one the elements that are really there
 * are counted: what a text is drawn with is only guessed before.
 */
export function useArrival(
  root: RefObject<HTMLElement | null>,
  { text, groups, isWindowed }: Snapshot,
): { readonly mounted: number; readonly isFull: boolean } {
  const [state, arrive] = useState<Arrived>({ of: -1, groups: 0, room: 0, isFull: false });
  const arrived = state.of === text ? state : undefined;
  const mounted = arrived === undefined ? groupsOfScreen(groups) : sliceEnd(groups, arrived);
  const isFull = isWindowed || arrived?.isFull === true;
  const before = arrived?.groups ?? 0;
  useEffect(() => {
    // What is added to the last group is not counted by itself: a group is soon followed by another one.
    if (isFull || mounted === before || root.current === null) {
      return undefined;
    }

    const elements = root.current.getElementsByTagName('*').length;
    // A small part beside a large one stays whole: nothing would be won.
    const isOver = page.mounts(root, elements) && elements >= FEWEST_WINDOWED;
    if (!isOver && mounted === groups.length && before === 0) {
      return undefined;
    }

    const size = groups.slice(0, mounted).reduce((sum, group) => sum + textOf(group), 1);
    const room = isOver ? 0 : Math.min(LONGEST_SLICE, (MOST_IN_SLICE * size) / elements);
    return page.next(() => {
      startTransition(() => {
        arrive({ of: text, groups: mounted, room, isFull: isOver });
      });
    });
  }, [root, text, groups, mounted, before, isFull]);
  useEffect(
    () => () => {
      page.leaves(root);
    },
    [root],
  );
  return { mounted, isFull };
}

type Engine = Virtualizer<Element, Element>;

type Goal = 'start' | 'end';

/** The way from where the page is to an end of it. A part of a pixel is none. */
function wayTo(scroller: Element, goal: Goal): number {
  const way = (goal === 'end' ? endOf(scroller) : 0) - scroller.scrollTop;
  return Math.abs(way) <= 1 ? 0 : way;
}

/** The end of the page that a key goes to, if it goes to one. In a field it moves in the text, and elsewhere it is another page's. */
function goalOf(
  { key, altKey, metaKey, shiftKey, target, defaultPrevented }: KeyboardEvent,
  scroller: Element,
): Goal | undefined {
  // The key scrolls what it was pressed in, or the only thing there is when nothing has the focus. With Shift it selects.
  if (
    defaultPrevented ||
    altKey ||
    shiftKey ||
    !(target instanceof HTMLElement) ||
    !(target.contains(scroller) || scroller.contains(target)) ||
    target.isContentEditable ||
    target.matches('input, select, textarea')
  ) {
    return undefined;
  }

  if (key === 'Home' || (metaKey && key === 'ArrowUp')) {
    return 'start';
  }

  return key === 'End' || (metaKey && key === 'ArrowDown') ? 'end' : undefined;
}

/** The engine of one document, and what it is asked beside the window itself. */
class Controls {
  /** The group that has the focus. */
  held = -1;

  readonly #root: RefObject<HTMLElement | null>;
  readonly #range = createStepRangeExtractor(1);
  #answer: number[] = [];
  /** The groups that were measured in this frame as they were mounted. */
  #measured = 0;
  /** Where the engine believes the document to be. */
  #believed: number | undefined;
  /** The ends of the page since it was last still. Whoever goes to one of them goes to the end, also when it moves on the way. */
  #ends = new Set<number>();
  #engine: Engine | undefined;
  #scroller: Element | null = null;
  #look: (() => void) | undefined;
  /** Where the last key goes to. WebKit animates that, and stops when the position is corrected on the way. */
  #goal: Goal | undefined;
  /** Until when that has to begin. A later scroll has nothing to do with the key. */
  #due = 0;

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

  /**
   * Follows the height of a group from the moment it is mounted. The engine leaves that for the next frame while the document is scrolled,
   * and a higher group above the view would push the text away for as long.
   */
  readonly measure = (observe: (element: Element | null) => void, element: Element | null) => {
    observe(element);
    const engine = this.#engine;
    if (element !== null && engine?.isScrolling === true) {
      const index = engine.indexFromElement(element);
      const size = this.sizeOf(element, undefined, engine);
      if (this.#isBeforeReader({ index }, 0, engine)) {
        engine.resizeItem(index, size);
      }
    }
  };

  /** The height of a group. */
  readonly sizeOf = (
    element: Element,
    entry: ResizeObserverEntry | undefined,
    engine: Engine,
  ): number => {
    const known = () =>
      engine.measurementsCache[engine.indexFromElement(element)]?.size ?? FALLBACK;
    if (entry === undefined) {
      // A group that is lower than was thought makes room for another one, which is mounted at once. Many of them with nothing to show would
      // go on without an end, so that after some the rest waits for the next frame.
      if (this.#measured === 0) {
        requestAnimationFrame(() => {
          this.#measured = 0;
        });
      }

      this.#measured += 1;
      if (this.#measured > MEASURED_AT_ONCE) {
        return known();
      }
    }

    return measuredSize(element, entry, engine) || known();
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
    const page = root.ownerDocument;
    const pressed = (event: KeyboardEvent) => {
      const goal = goalOf(event, scroller);
      this.#goal = goal === undefined || wayTo(scroller, goal) === 0 ? undefined : goal;
      this.#due = performance.now() + ANSWERED;
    };

    const taken = () => {
      this.#goal = undefined;
    };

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
      if (performance.now() > this.#due) {
        this.#goal = undefined;
      }

      this.#due = Infinity;
      this.#ends.add(endOf(scroller));
      tell(true);
      clearTimeout(timer);
      timer = setTimeout(() => {
        this.#reachGoal(scroller);
        look();
      }, SETTLED);
    };

    const target = scrollTarget(scroller);
    this.#look = look;
    look();
    target.addEventListener('scroll', scrolled, { passive: true });
    page.addEventListener('keydown', pressed);
    page.addEventListener('wheel', taken, { capture: true, passive: true });
    page.addEventListener('pointerdown', taken, true);
    return () => {
      clearTimeout(timer);
      this.#look = undefined;
      target.removeEventListener('scroll', scrolled);
      page.removeEventListener('keydown', pressed);
      page.removeEventListener('wheel', taken, true);
      page.removeEventListener('pointerdown', taken, true);
      taken();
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

  /** Text was added, which is no reason to follow it. */
  readonly grow = () => {
    this.#goal = undefined;
    this.restart();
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
  readonly #isBeforeReader = (
    { index }: Pick<VirtualItem, 'index'>,
    _change: number,
    engine: Engine,
  ): boolean => {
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

  /** Goes the rest of the way after a scroll that ended before its goal. What is mounted there can have another height, so that the next look goes on. */
  #reachGoal(scroller: Element) {
    const goal = this.#goal;
    if (goal === undefined) {
      return;
    }

    const before = scroller.scrollTop;
    scroller.scrollTop += wayTo(scroller, goal);
    if (scroller.scrollTop === before) {
      this.#goal = undefined;
    }
  }
}

export function useWindow(
  root: RefObject<HTMLElement | null>,
  { groups, headings }: Snapshot,
  enabled: boolean,
  groupTakesFocus: (group: Group) => boolean,
  definitions: number,
) {
  const [controls] = useState(() => new Controls(root));
  const estimateSize = (index: number) => groups[index]?.height ?? 0;
  // What is known of a group holds while the text grows, until a link in it can lead somewhere else.
  const known = useMemo(
    () => ({ of: groupTakesFocus, definitions, headings, groups: new WeakMap<Group, boolean>() }),
    [groupTakesFocus, definitions, headings],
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
    measureElement: controls.sizeOf,
  });
  // Text that is added is no reason to follow it, only heights that were wrong.
  const drawn = useRef(groups);
  useLayoutEffect(() => {
    if (enabled && drawn.current === groups) {
      controls.keepEnd();
    } else if (enabled) {
      controls.grow();
    }

    drawn.current = groups;
  }, [controls, enabled, groups, totalSize]);
  useEffect(() => {
    if (enabled && root.current !== null) {
      page.mounts(root, root.current.getElementsByTagName('*').length);
    }
  }, [enabled, root, virtualItems]);
  const [measure] = useState(() => (element: Element | null) => {
    controls.measure(measureElement, element);
  });
  return { controls, enabled, items: virtualItems, totalSize, measure };
}

export type { Controls };
