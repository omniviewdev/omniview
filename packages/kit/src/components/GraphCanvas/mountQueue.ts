import { createContext, useContext, useEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import type { GraphPoint, GraphSceneNode } from './engine';

/** What the queue reads of a card: its id and where it is. */
export type MountCard = Pick<GraphSceneNode, 'id' | 'x' | 'y' | 'box'>;

/** When the next slice of cards mounts, and the clock that sizes it. A test passes its own; nothing here reads the wall clock directly. */
export type MountScheduler = {
  /** Runs `slice` once, in a task of its own: after the next frame, or with `soon` before it, while that frame has time left. Input goes first. Returns a cancel. */
  readonly task: (slice: () => void, soon: boolean) => () => void;
  readonly now: () => number;
  /** Has the browser style and lay out what a slice added, so that its cost counts in the slice's time and the next frame has only to paint it. */
  readonly settle: () => void;
};

const browserScheduler: MountScheduler = {
  // In the task after a frame, not in the frame's callback: the slice then has the whole of the next frame's time, and the browser paints it before the next one.
  task: (slice, soon) => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    if (soon) {
      timer = setTimeout(slice, 0);
      return () => {
        clearTimeout(timer);
      };
    }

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
/** Frames that mount with the first slice of them. */
const FIRST_FRAMES = 1;
/** New cards that mount with the update that brings them. More than this many arrive as a first drawing's do. */
export const UPDATE_SLICE = 32;
/** The page-thread time a later slice aims at, with the browser's style and layout of what it added. */
export const SLICE_MS = 6;
/** The page-thread time of all the slices between two frames: a slow page mounts several short slices for each frame it paints. */
export const FRAME_SLICES_MS = 12;
export const MIN_SLICE = 4;
/** The cards that mount between two frames, at most. A page that lays them out quickly still has to paint them, in one task where the browser paints on the page's thread (WebKit). */
export const FRAME_CARDS = 64;

type Queue = {
  readonly cards: readonly MountCard[];
  readonly ids: ReadonlySet<string>;
  /** Every card is mounted; `mounted` is then not kept up to date. */
  readonly complete: boolean;
  readonly mounted: ReadonlySet<string>;
  /** The frames that are mounted while a first drawing still mounts its frames; nothing once all are. */
  readonly frames: ReadonlySet<string> | undefined;
  /** Where the screen's middle was when the cards arrived: the nearest wait least. */
  readonly centre: GraphPoint;
};

type Slices = {
  /** How many cards, and how many frames, the next slice adds, from what the last one cost. */
  readonly size: { cards: number; frames: number };
  /** What the slices since the last frame of the browser cost, and the cards they added. */
  used: number;
  added: number;
  running: boolean;
  /** Something was still waiting at the last commit. */
  waits: boolean;
  /** The middle of the screen at the last commit, read when a slice runs: a pan while the cards mount brings the cards it uncovers first. */
  centre: GraphPoint;
  /** The ids of the frames at the last commit. */
  frames: readonly string[];
  /** Cancels the slice asked for and not run yet. */
  cancel: (() => void) | undefined;
};

const NO_FRAMES: ReadonlySet<string> = new Set();

function distance(node: MountCard, centre: GraphPoint): number {
  const { box } = node;
  const x = box === undefined ? node.x : (box.x0 + box.x1) / 2;
  const y = box === undefined ? node.y : (box.y0 + box.y1) / 2;
  return (x - centre.x) ** 2 + (y - centre.y) ** 2;
}

/** Adds the `count` waiting cards nearest `centre` to what is mounted. */
function grow(
  cards: readonly MountCard[],
  mounted: ReadonlySet<string>,
  count: number,
  centre: GraphPoint,
): { readonly mounted: ReadonlySet<string>; readonly complete: boolean } {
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
  const order = waiting
    .map((card) => ({ id: card.id, d: distance(card, centre) }))
    .sort((a, b) => a.d - b.d);
  for (let i = 0; i < count; i += 1) {
    next.add(order[i]!.id);
  }

  return { mounted: next, complete: false };
}

function arrive(
  previous: Queue | undefined,
  cards: readonly MountCard[],
  centre: GraphPoint,
  pinned: ReadonlyArray<string | undefined>,
  all: boolean,
  framed: boolean,
): Queue {
  const ids = previous?.cards === cards ? previous.ids : new Set(cards.map((card) => card.id));
  if (all && previous !== undefined) {
    return { cards, ids, complete: true, mounted: ids, frames: undefined, centre };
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
      return { cards, ids, complete: true, mounted: ids, frames: previous.frames, centre };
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
  let count = FIRST_SLICE;
  if (fresh.length <= UPDATE_SLICE) {
    count = 0;
    for (const id of fresh) {
      mounted.add(id);
    }
  }

  const grown = grow(cards, mounted, count, centre);
  // The frames of a first drawing that is sliced come after its first cards.
  return {
    cards,
    ids,
    centre,
    frames:
      previous === undefined
        ? framed && !grown.complete
          ? NO_FRAMES
          : undefined
        : previous.frames,
    ...grown,
  };
}

/** The next slice: the frames that wait, and once they are there the cards. */
function advance(queue: Queue, { size, centre, frames }: Slices): Queue {
  if (queue.frames === undefined) {
    return { ...queue, ...grow(queue.cards, queue.mounted, size.cards, centre) };
  }

  const waiting = frames.filter((id) => !queue.frames!.has(id));
  return {
    ...queue,
    frames:
      waiting.length <= size.frames
        ? undefined
        : new Set([...queue.frames, ...waiting.slice(0, size.frames)]),
  };
}

/** What is mounted now, each `undefined` when it is everything. */
export type Mounted = {
  readonly cards: ReadonlySet<string> | undefined;
  readonly frames: ReadonlySet<string> | undefined;
};

/**
 * The cards of a drawing that are mounted now: every card, or a set that grows over later tasks until it holds them all.
 * Only the cards and the lines to them are sliced, and the frames of a first drawing (`frames`, their ids), which come after its first cards: the browser takes longer
 * to lay out the name of a frame than a card. The list, navigation, hit testing, fit and hover read the scene, never what is mounted.
 * `all` mounts every card of a change at once: a change that animates plays from and to cards that are drawn. A first drawing has nothing to animate from.
 */
export function useMounted(
  cards: readonly MountCard[],
  frames: readonly string[],
  centre: GraphPoint,
  pinned: ReadonlyArray<string | undefined>,
  all: boolean,
): Mounted {
  const scheduler = useContext(MountSchedulerContext);
  const [queue, setQueue] = useState<Queue>(() =>
    arrive(undefined, cards, centre, pinned, all, frames.length > 0),
  );
  let current = queue;
  if (
    queue.cards !== cards ||
    (!queue.complete &&
      pinned.some((id) => id !== undefined && queue.ids.has(id) && !queue.mounted.has(id)))
  ) {
    current = arrive(queue, cards, centre, pinned, all, frames.length > 0);
    setQueue(current);
  }

  // Read and written only in effects and in the scheduler's callback.
  const slices = useRef<Slices>({
    size: { cards: FIRST_SLICE, frames: FIRST_FRAMES },
    used: 0,
    added: 0,
    running: false,
    waits: false,
    centre,
    frames,
    cancel: undefined,
  });
  const done = current.complete && current.frames === undefined;
  useEffect(() => {
    const state = slices.current;
    state.centre = centre;
    state.frames = frames;
    state.waits = !done;
    if (done) {
      state.cancel?.();
      state.cancel = undefined;
      state.running = false;
      return;
    }

    const run = () => {
      let kind: keyof Slices['size'] = 'cards';
      const start = scheduler.now();
      state.running = true;
      state.cancel = undefined;
      flushSync(() => {
        setQueue((latest) => {
          kind = latest.frames === undefined ? 'cards' : 'frames';
          return advance(latest, state);
        });
      });
      const committed = scheduler.now() - start;
      if (!state.waits) {
        state.running = false;
        return;
      }

      // The browser's share is a task of its own: together the two are the longest thing a slice does.
      state.cancel = scheduler.task(() => {
        const from = scheduler.now();
        scheduler.settle();
        const spent = committed + scheduler.now() - from;
        state.used += spent;
        state.added += kind === 'cards' ? state.size.cards : 0;
        if (spent > 0) {
          state.size[kind] = Math.max(
            kind === 'cards' ? MIN_SLICE : 1,
            Math.min(FRAME_CARDS, Math.floor((SLICE_MS * state.size[kind]) / spent)),
          );
        }

        const soon =
          state.used + SLICE_MS <= FRAME_SLICES_MS && state.added + state.size.cards <= FRAME_CARDS;
        if (!soon) {
          state.used = 0;
          state.added = 0;
        }

        state.running = false;
        state.cancel = scheduler.task(run, soon);
      }, true);
    };

    // A slice asks for the next one itself, once it knows what it cost. A commit while one waits keeps it: a drawing that commits every frame still mounts its last card.
    if (!state.running && state.cancel === undefined) {
      state.used = 0;
      state.added = 0;
      state.cancel = scheduler.task(run, false);
    }
  });
  useEffect(() => {
    const state = slices.current;
    return () => {
      state.waits = false;
      state.running = false;
      state.cancel?.();
      state.cancel = undefined;
    };
  }, []);

  return { cards: current.complete ? undefined : current.mounted, frames: current.frames };
}
