import { createContext, useContext, useEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import type { GraphPoint, GraphSceneNode } from './engine';

/** What the queue reads of a card: its id and where it is. */
export type MountCard = Pick<GraphSceneNode, 'id' | 'x' | 'y' | 'box'>;

/** When the next slice of cards mounts, and the clock that sizes it. A test passes its own; nothing here reads the wall clock directly. */
export type MountScheduler = {
  /** Runs `slice` once, in a task of its own after the next frame: input goes first, and each slice is painted in a frame of its own. Returns a cancel. */
  readonly task: (slice: () => void) => () => void;
  readonly now: () => number;
  /** Has the browser style and lay out what a slice added, so that its cost counts in the slice's time and the next frame has only to paint it. */
  readonly settle: () => void;
};

const browserScheduler: MountScheduler = {
  // In the task after a frame, not in the frame's callback: the slice then has the whole of the next frame's time, and the browser paints it before the next one.
  task: (slice) => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const frame = requestAnimationFrame(() => {
      timer = setTimeout(slice, 0);
    });
    return () => {
      cancelAnimationFrame(frame);
      clearTimeout(timer);
    };
  },
  now: () => performance.now(),
  settle: () => {
    if (typeof document !== 'undefined') {
      document.documentElement.getBoundingClientRect();
    }
  },
};

export const MountSchedulerContext = createContext<MountScheduler>(browserScheduler);

/** Cards a drawing mounts with its first commit. The others arrive in later tasks, nearest the middle of the screen first. */
export const FIRST_SLICE = 16;
/** New cards that mount with the update that brings them. More than this many arrive as a first drawing's do. */
export const UPDATE_SLICE = 32;
/** The page-thread time a later slice aims at, with the browser's style and layout of what it added. */
export const SLICE_MS = 5;
export const MIN_SLICE = 16;
export const MAX_SLICE = 512;

type Queue = {
  readonly cards: readonly MountCard[];
  readonly ids: ReadonlySet<string>;
  /** Every card is mounted; `mounted` is then not kept up to date. */
  readonly complete: boolean;
  readonly mounted: ReadonlySet<string>;
  /** Where the screen's middle was when the cards arrived: the nearest wait least. */
  readonly centre: GraphPoint;
};

function distance(node: MountCard, centre: GraphPoint): number {
  const { box } = node;
  const x = box === undefined ? node.x : (box.x0 + box.x1) / 2;
  const y = box === undefined ? node.y : (box.y0 + box.y1) / 2;
  return (x - centre.x) ** 2 + (y - centre.y) ** 2;
}

/** Adds the `count` waiting cards nearest `centre` to what is mounted. */
function grow(cards: readonly MountCard[], mounted: ReadonlySet<string>, count: number, centre: GraphPoint): { readonly mounted: ReadonlySet<string>; readonly complete: boolean } {
  const waiting: MountCard[] = [];
  for (const card of cards) {
    if (!mounted.has(card.id)) {
      waiting.push(card);
    }
  }

  if (waiting.length <= count) {
    return { mounted, complete: true };
  }

  const next = new Set(mounted);
  const order = waiting.map((card) => ({ id: card.id, d: distance(card, centre) })).sort((a, b) => a.d - b.d);
  for (let i = 0; i < count; i += 1) {
    next.add(order[i]!.id);
  }

  return { mounted: next, complete: false };
}

function arrive(previous: Queue | undefined, cards: readonly MountCard[], centre: GraphPoint, pinned: ReadonlyArray<string | undefined>, all: boolean): Queue {
  const ids = previous?.cards === cards ? previous.ids : new Set(cards.map((card) => card.id));
  if (all && previous !== undefined) {
    return { cards, ids, complete: true, mounted: ids, centre };
  }

  // The usual update of a drawing that is all there brings a few cards: they mount with it, and there is nothing to queue.
  if (previous?.complete === true) {
    let fresh = 0;
    for (const id of ids) {
      if (!previous.ids.has(id)) {
        fresh += 1;
      }
    }

    if (fresh <= UPDATE_SLICE) {
      return { cards, ids, complete: true, mounted: ids, centre };
    }
  }

  // What was already mounted stays mounted, so an update never takes a card away to put it back. What was waiting still waits.
  const mounted = new Set<string>();
  const fresh: string[] = [];
  for (const card of cards) {
    if (previous?.ids.has(card.id) !== true) {
      fresh.push(card.id);
    } else if (previous.complete || previous.mounted.has(card.id)) {
      mounted.add(card.id);
    }
  }

  // The keyboard's node, the selection and the pointer's card never wait.
  for (const id of pinned) {
    if (id !== undefined && ids.has(id)) {
      mounted.add(id);
    }
  }

  // A few new cards mount with the update that brings them. Many start a new first slice, nearest the middle.
  if (fresh.length <= UPDATE_SLICE) {
    for (const id of fresh) {
      mounted.add(id);
    }

    return { cards, ids, centre, ...grow(cards, mounted, 0, centre) };
  }

  return { cards, ids, centre, ...grow(cards, mounted, FIRST_SLICE, centre) };
}

/**
 * The cards of a drawing that are mounted now: every card (`undefined`), or a set that grows over later tasks until it holds them all.
 * Only the cards are sliced: the list, navigation, hit testing, fit and hover read the scene, never the mounted cards.
 * `all` mounts every card of a change at once: a change that animates plays from and to cards that are drawn. A first drawing has nothing to animate from.
 */
export function useMountedCards(cards: readonly MountCard[], centre: GraphPoint, pinned: ReadonlyArray<string | undefined>, all: boolean): ReadonlySet<string> | undefined {
  const scheduler = useContext(MountSchedulerContext);
  const [queue, setQueue] = useState<Queue>(() => arrive(undefined, cards, centre, pinned, all));
  let current = queue;
  if (queue.cards !== cards || (!queue.complete && pinned.some((id) => id !== undefined && queue.ids.has(id) && !queue.mounted.has(id)))) {
    current = arrive(queue, cards, centre, pinned, all);
    setQueue(current);
  }

  // How many cards the next slice adds, from what the last one cost. Read and written only in the scheduler's callback.
  const size = useRef(FIRST_SLICE);
  // The slice asked for and not run yet. A commit while it waits keeps it: a drawing that commits every frame still mounts its last card.
  const pending = useRef<(() => void) | undefined>(undefined);
  // The middle of the screen at the last commit, read when a slice runs: a pan while the cards mount brings the cards it uncovers first.
  const middle = useRef(centre);
  const complete = current.complete;
  useEffect(() => {
    middle.current = centre;
    if (complete) {
      pending.current?.();
      pending.current = undefined;
      return;
    }

    pending.current ??= scheduler.task(() => {
      pending.current = undefined;
      const count = size.current;
      const start = scheduler.now();
      flushSync(() => {
        setQueue((latest) => latest.complete ? latest : { ...latest, ...grow(latest.cards, latest.mounted, count, middle.current) });
      });
      scheduler.settle();
      const spent = scheduler.now() - start;
      if (spent > 0) {
        size.current = Math.max(MIN_SLICE, Math.min(MAX_SLICE, Math.floor((SLICE_MS * count) / spent)));
      }
    });
  });
  useEffect(() => () => {
    pending.current?.();
    pending.current = undefined;
  }, []);

  return current.complete ? undefined : current.mounted;
}
