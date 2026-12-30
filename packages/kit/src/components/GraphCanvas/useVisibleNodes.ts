import { useCallback, useLayoutEffect, useRef, type RefObject } from 'react';
import type { GraphRect, GraphSceneNode, GraphSize } from './engine';
import { compare } from './model';
import type { GraphViewport } from './types';

type Card = GraphSceneNode & { readonly box: GraphRect };
type Report = (ids: readonly string[]) => void;

/** What the hook keeps for one watched canvas. */
type Watch = {
  /** Compare the camera as painted with the drawn boxes now. Allocates and reports nothing while the answer is unchanged. */
  readonly sample: () => void;
  /** The scene's nodes and the canvas size, as committed. Samples. */
  readonly update: (nodes: readonly GraphSceneNode[], size: GraphSize) => void;
  /** Release what was reported and stop watching. */
  readonly disconnect: () => void;
};

/** What a consumer holds before anything is reported and after a release. One frozen instance, so a store sees no change. */
const NONE: readonly string[] = Object.freeze([]);

// The browser reports each percent of the canvas that scrolls into or out of a clipping ancestor, so the clip never goes stale.
const SHARES = [Number.EPSILON, ...Array.from({ length: 100 }, (_, index) => (index + 1) / 100)];

// The card itself can own docked leaves. Neither those leaves nor the originals behind a fold own a visible card.
function isCard(node: GraphSceneNode): node is Card {
  return (
    node.form === 'card' &&
    node.state === 'present' &&
    node.box !== undefined &&
    node.members === undefined
  );
}

/** One watch for the canvas, not one per card. The camera can change without a React commit. */
function observe(element: HTMLElement, painted: RefObject<GraphViewport>, report: Report): Watch {
  const owner = element.ownerDocument;
  const supported = typeof IntersectionObserver !== 'undefined';
  let closed = false;
  // Without an IntersectionObserver (a test) the canvas is taken to be on screen.
  let exposed = !supported;
  let clip: GraphRect | undefined;
  let size: GraphSize | undefined;
  let source: readonly GraphSceneNode[] | undefined;
  let cards: readonly Card[] = [];
  let last = NONE;

  const release = () => {
    if (last.length > 0) {
      last = NONE;
      report(last);
    }
  };

  const sample = () => {
    if (
      closed ||
      !exposed ||
      size === undefined ||
      owner.hidden ||
      owner.visibilityState === 'hidden'
    ) {
      release();
      return;
    }

    // Strict intersection: sharing only an edge with the screen does not expose a chip. Compare in
    // screen pixels, using the pose actually painted (which can be clamped), not the requested gesture.
    const { x, y, k } = painted.current;
    const left = clip?.x0 ?? 0;
    const top = clip?.y0 ?? 0;
    const right = clip === undefined ? size.width : Math.min(size.width, clip.x1);
    const bottom = clip === undefined ? size.height : Math.min(size.height, clip.y1);
    let next: string[] | undefined;
    let count = 0;
    for (const { id, box } of cards) {
      if (
        x + k * box.x1 <= left ||
        x + k * box.x0 >= right ||
        y + k * box.y1 <= top ||
        y + k * box.y0 >= bottom
      ) {
        continue;
      }

      if (next === undefined && last[count] !== id) {
        next = last.slice(0, count);
      }

      next?.push(id);
      count += 1;
    }

    if (count === 0) {
      release();
      return;
    }

    // A pan that keeps the same cards on screen allocates no list and reports nothing.
    if (next !== undefined || count !== last.length) {
      last = next ?? last.slice(0, count);
      report(last);
    }
  };

  const intersection = supported
    ? new IntersectionObserver(
        (entries) => {
          const entry = entries.at(-1)!;
          exposed = entry.isIntersecting && entry.intersectionRatio > 0;
          clip = undefined;
          if (exposed && entry.intersectionRatio < 1) {
            const { boundingClientRect: box, intersectionRect: visible } = entry;
            clip = {
              x0: visible.left - box.left,
              y0: visible.top - box.top,
              x1: visible.right - box.left,
              y1: visible.bottom - box.top,
            };
          }

          sample();
        },
        { threshold: SHARES },
      )
    : undefined;
  intersection?.observe(element);
  owner.addEventListener('visibilitychange', sample);
  return {
    sample,
    update(nodes, nextSize) {
      if (nodes !== source) {
        cards = nodes.filter(isCard).sort((a, b) => compare(a.id, b.id));
        source = nodes;
      }

      size = nextSize;
      sample();
    },
    disconnect() {
      // A queued intersection callback can still arrive after disconnect.
      closed = true;
      owner.removeEventListener('visibilitychange', sample);
      intersection?.disconnect();
      release();
    },
  };
}

/**
 * Report, in id order, the present originals whose cards are on screen in a live flow: from the boxes the scene drew and the camera pose actually painted, not the settled pose and not the
 * mounted overscan. Folded members and docked leaves own no card, so they never appear. The list is reported when it changes and released (`[]`) when the canvas stops being watched:
 * no nodes (a list, rings, a history, a zoom below full detail that draws no chip), no callback, no size, a hidden document or a canvas that is not on screen, and on unmount.
 *
 * Call it after the commit that installs the camera pose, and call the returned notifier after each preview paint: a pan changes the answer without a React commit.
 * The function passed as `report` may change on every render; it is the same consumer. The consumer owns demand limits and timing: nothing is capped or delayed here.
 */
export function useVisibleNodes(
  nodes: readonly GraphSceneNode[] | undefined,
  size: GraphSize,
  painted: RefObject<GraphViewport>,
  viewport: GraphViewport,
  report: Report | undefined,
  box: RefObject<HTMLElement | null>,
): () => void {
  const watch = useRef<Watch | undefined>(undefined);
  const consumer = useRef(report);
  const watching = nodes !== undefined && report !== undefined && size.width > 0 && size.height > 0;
  // Installed before any watch samples, so this commit's function hears the first report. A watch released
  // in the same commit still reaches the function that heard its set: cleanups run before every setup.
  useLayoutEffect(() => {
    consumer.current = report;
  });
  useLayoutEffect(() => {
    const element = box.current;
    if (!watching || element === null) {
      return undefined;
    }

    const subscription = observe(element, painted, (ids) => {
      consumer.current?.(ids);
    });
    watch.current = subscription;
    return () => {
      watch.current = undefined;
      subscription.disconnect();
    };
  }, [watching, box, painted]);
  useLayoutEffect(() => {
    if (nodes !== undefined) {
      watch.current?.update(nodes, size);
    }
  }, [nodes, size, viewport, watching, box, painted]);
  return useCallback(() => {
    watch.current?.sample();
  }, []);
}
