import { useEffect, useEffectEvent, useRef, type ReactElement, type RefObject } from 'react';
import type { HoverCardContent } from '../HoverCard';
import { CARD_ATTRIBUTE } from '../HoverCard/card';
import { useHoverCardTarget } from '../HoverCard/HoverCard';
import { CLIP_ATTRIBUTE, TIP_ATTRIBUTE } from '../TooltipHost/tip';
import type {
  GraphPoint,
  GraphRect,
  GraphScene,
  GraphSceneEdge,
  GraphSceneNode,
  GraphSize,
} from './engine';
import styles from './GraphSceneView.module.css';
import { EDGE_SLOP, type GraphTarget } from './hit';
import { edgeAtZoom, type GraphZoom } from './levels';
import type { GraphViewport } from './types';
import { toScreen } from './viewport';

// The hover card of a flow: what the part says about a node or a connection when the person rests on it, and the one place that says when. The window's `HoverCardHost` draws the card and
// owns its delay, its grace, Escape and the pointer on the card itself; this part only tells it which item the person is on. Nodes and connections are far too many to be a trigger each, so
// one empty element, the anchor, stands for whichever is current: it takes the item's key and its place, and the host asks for the content when the rest has lasted. Nothing is asked of the
// caller before that, however far the pointer or the keyboard travels.

type Kind = 'node' | 'edge';
type Target = { readonly kind: Kind; readonly id: string };
/** How the item was reached: by the pointer (a drawn target, or what an engine reports), or by the keyboard's ring. */
type Entry = 'pointer' | 'focus';

/** What the anchor stands for, from the first moment of a rest until it ends. */
type Episode = {
  readonly target: Target;
  readonly entry: Entry;
  /** Where the pointer met a line, in the drawing's pixels; a line the keyboard or an engine reached is anchored at its word. */
  readonly point: GraphPoint | undefined;
  /** The place the card hangs from, in the drawing's pixels. */
  readonly rect: GraphRect;
  readonly viewport: GraphViewport;
};

type GraphHoverProps = {
  /** The drawing's box: the pointer is read on it, and the anchor lies in it. */
  readonly box: RefObject<HTMLDivElement | null>;
  readonly scene: GraphScene;
  /** The settled pose the scene is drawn at. A change of it ends what rested under the pointer. */
  readonly viewport: GraphViewport;
  readonly size: GraphSize;
  /** `undefined` for rings, which have no hover card. */
  readonly zoom: GraphZoom | undefined;
  /** The node, and the connection, the keyboard's ring is on; none while the canvas does not show it. */
  readonly focusedId: string | undefined;
  readonly focusedEdgeId: string | undefined;
  /** What the part's own geometry says is under the pointer. Used for an engine, which draws nothing the pointer can name; the baseline's cards and lines name themselves. */
  readonly hovered: GraphTarget | undefined;
  readonly engine: boolean;
  /** Which line is under a point of the box, for the line whose stroke the pointer met: the strokes of lines that run close together overlap. */
  readonly nearestEdge?: ((point: GraphPoint, stroke: string) => string) | undefined;
  /** One caller's authority for what a card says. A new function is a new authority: whatever waited or showed under the old one is gone. */
  readonly renderNodeHover: ((id: string) => HoverCardContent | undefined) | undefined;
  readonly renderEdgeHover: ((id: string) => HoverCardContent | undefined) | undefined;
};

/**
 * The originals a flow draws as themselves that have something to say now: a present one, and one that is only referred to or that the caller may not read (`unknown`), whose card is its kind and nothing more. A stack or a summary stands for several, and a node that is gone,
 * last seen or not shown yet has nothing live to say. A preview opens nothing: whether a node can be opened is `live`, and is not this.
 * The same test marks a card on the screen (`data-ov-graph-node`) and decides whether a rest on it asks the caller, so the two cannot disagree.
 */
export function canPreviewNode({
  state,
  form,
  members,
}: Pick<GraphSceneNode, 'state' | 'form' | 'members'>): boolean {
  return (
    (state === 'present' || state === 'unknown') &&
    members === undefined &&
    (form === 'card' || form === 'pill' || form === 'dot')
  );
}

/** A connection of its own that is present and drawn at this zoom. A merged line stands for several originals, so none of them is its preview. */
export function canPreviewEdge(edge: GraphSceneEdge, zoom: GraphZoom): boolean {
  return edge.state === 'present' && (edge.path.count ?? 1) === 1 && edgeAtZoom(edge, zoom);
}

/** What the drawing marks as a target: the cards and dots (`data-ov-graph-node`) and the stroke and word of a line (`data-ov-graph-edge`). */
const ITEM = '[data-ov-graph-node], [data-ov-graph-edge]';
const SPEAKER = `[${TIP_ATTRIBUTE}], [${CLIP_ATTRIBUTE}]`;

const keyOf = ({ kind, id }: Target): string => `${kind}:${id}`;

function pick(
  target: Element,
  box: Element,
  nearest: (stroke: string) => string,
): { readonly target: Target; readonly item: Element } | undefined {
  const item = target.closest(ITEM);
  if (item === null || !box.contains(item)) {
    return undefined;
  }

  const node = item.getAttribute('data-ov-graph-node');
  const line = item.getAttribute('data-ov-graph-edge');
  const id = node ?? (line !== null && item.localName === 'path' ? nearest(line) : line);
  return id === null || id === ''
    ? undefined
    : { target: { kind: node === null ? 'edge' : 'node', id }, item };
}

/** As the tooltip host measures it: the element clips its overflow and its content is wider or taller than its box by more than the pixel a layout rounds. */
function cut(element: Element): boolean {
  const style = getComputedStyle(element);
  const overflow = style.overflowX === '' ? style.overflow : style.overflowX;
  return (
    /hidden|clip|scroll|auto/.test(overflow) &&
    (element.scrollWidth > element.clientWidth + 1 ||
      element.scrollHeight > element.clientHeight + 1)
  );
}

/**
 * Whether a part of an item has a tip of the tooltip host's now: a chip, a count. The host owns the rest there (the full text, after the same delay),
 * so the card waits for the pointer to go on and the two never open together. The nearest trigger decides, as it does for the host.
 */
function tipped(target: Element, item: Element): boolean {
  const trigger = target.closest(SPEAKER);
  if (trigger === null || trigger === item || !item.contains(trigger)) {
    return false;
  }

  const own = trigger.getAttribute(TIP_ATTRIBUTE);
  return own !== null && own.trim() !== ''
    ? true
    : trigger.hasAttribute(CLIP_ATTRIBUTE) && cut(trigger);
}

function onScreen(viewport: GraphViewport, { x0, y0, x1, y1 }: GraphRect): GraphRect {
  const from = toScreen(viewport, { x: x0, y: y0 });
  const to = toScreen(viewport, { x: x1, y: y1 });
  return { x0: from.x, y0: from.y, x1: to.x, y1: to.y };
}

/** The body of a node: the card or pill is its whole box; a dot's box also holds the room for its label. */
function bodyOf(node: GraphSceneNode): GraphRect {
  if (node.form === 'dot' || node.box === undefined) {
    return {
      x0: node.x - node.radius,
      y0: node.y - node.radius,
      x1: node.x + node.radius,
      y1: node.y + node.radius,
    };
  }

  return node.box;
}

/** Where the card hangs from, or `undefined` when the scene has nothing to preview there now: the item is gone, is no longer a present original, or is not drawn at this zoom. */
function placeOf(
  target: Target,
  point: GraphPoint | undefined,
  scene: GraphScene,
  viewport: GraphViewport,
  zoom: GraphZoom | undefined,
): GraphRect | undefined {
  if (zoom === undefined) {
    return undefined;
  }

  if (target.kind === 'node') {
    const node = scene.nodes.find((candidate) => candidate.id === target.id);
    return node === undefined || !canPreviewNode(node)
      ? undefined
      : onScreen(viewport, bodyOf(node));
  }

  const edge = scene.edges.find((candidate) => candidate.id === target.id);
  if (edge === undefined || !canPreviewEdge(edge, zoom)) {
    return undefined;
  }

  const at = point ?? toScreen(viewport, edge.labelAt);
  return { x0: at.x - EDGE_SLOP, y0: at.y - EDGE_SLOP, x1: at.x + EDGE_SLOP, y1: at.y + EDGE_SLOP };
}

/** The anchor takes the key of the item and its place: the host reads both when the rest has lasted. */
function put(element: HTMLElement, target: Target, rect: GraphRect) {
  element.setAttribute(CARD_ATTRIBUTE, keyOf(target));
  element.style.left = `${String(rect.x0)}px`;
  element.style.top = `${String(rect.y0)}px`;
  element.style.width = `${String(rect.x1 - rect.x0)}px`;
  element.style.height = `${String(rect.y1 - rect.y0)}px`;
}

/** A card's name and second line have no tip where the canvas has hover cards. Where the caller has none for a node, the rest itself shows whichever of them is cut. */
function cutText(box: Element | null, id: string): HoverCardContent | undefined {
  for (const card of box?.querySelectorAll('[data-ov-graph-node]') ?? []) {
    if (card.getAttribute('data-ov-graph-node') === id) {
      const name = card.querySelector('[data-ov-name]');
      const full = name?.getAttribute('data-ov-name') ?? '';
      const named =
        name !== null && (name.textContent !== full || name.scrollWidth > name.clientWidth);
      const line = card.querySelector('[data-ov-line]');
      const text = line !== null && line.scrollWidth > line.clientWidth ? line.textContent : '';
      if (!named && text === '') {
        return undefined;
      }

      return {
        label: named ? full : text,
        content: (
          <>
            {named ? <p>{full}</p> : null}
            {text === '' ? null : <p>{text}</p>}
          </>
        ),
      };
    }
  }

  return undefined;
}

function pointOf(box: Element, { clientX, clientY }: PointerEvent): GraphPoint {
  const { left, top } = box.getBoundingClientRect();
  return { x: clientX - left, y: clientY - top };
}

/**
 * The hover card of a `flow`: rest the pointer on a node or a line for 500 ms, or let the keyboard's ring (and `C`, for a line) stay on one, and the window's `HoverCardHost` shows what
 * `renderNodeHover` or `renderEdgeHover` says of that exact original; nothing is asked before that, so moving along many items asks for none of them. It is one empty, inert element in the
 * drawing's box and no listener on a card or a line: the cards and lines are marked in the drawing (`data-ov-graph-node`, `data-ov-graph-edge`), and the box's own pointer events say which
 * is under the pointer. An engine draws nothing to mark, so `hovered`, which the part works out with its own geometry, stands in for the pointer.
 *
 * A rest on a part with a tip of its own (a chip) is the tooltip's. Anything that moves the picture, a press, a wheel or pinch, a change of the pose or of the item's place, ends a rest
 * of the pointer; the keyboard's rest waits again where the picture came to rest. The item leaving the scene, no longer being a present original, a new authority (`renderNodeHover` or `renderEdgeHover`
 * is another function), the page being hidden and unmounting all close the card too. Without a `HoverCardHost` above it, there is no card.
 */
export function GraphHover({
  box,
  scene,
  viewport,
  size,
  zoom,
  focusedId,
  focusedEdgeId,
  hovered,
  engine,
  nearestEdge,
  renderNodeHover,
  renderEdgeHover,
}: GraphHoverProps): ReactElement | null {
  const track = useHoverCardTarget();
  const anchor = useRef<HTMLSpanElement>(null);
  /** What the anchor stands for until the rest ends. */
  const episode = useRef<Episode | undefined>(undefined);
  /** The key of the item the pointer is on, so that moving inside it is not a new rest. */
  const over = useRef<string | undefined>(undefined);

  /** The rest is over and nothing of it stays: a waiting card never opens and an open one closes at once. */
  const stop = useEffectEvent(() => {
    const element = anchor.current;
    episode.current = undefined;
    over.current = undefined;
    if (element !== null) {
      track?.(element, 'cancel');
    }
  });

  /** The pointer left: the card has its grace, so that the pointer can cross to it, and a card that has not opened never does. */
  const leave = useEffectEvent(() => {
    over.current = undefined;
    const element = anchor.current;
    if (element !== null && episode.current?.entry === 'pointer') {
      track?.(element, 'leave');
    }
  });

  /**
   * The keyboard's ring went away. A press on the card takes the focus from the canvas and so takes the ring: the card is then the pointer's or the focus's, which the host keeps it for. The card has its grace,
   * as when the pointer leaves, and goes after it when neither is on it, and a card that has not opened never does.
   */
  const release = useEffectEvent(() => {
    const element = anchor.current;
    episode.current = undefined;
    if (element !== null) {
      track?.(element, 'leave');
    }
  });

  /** What the host asks, once, when a rest has lasted: the caller's content for the exact original, if it is still there to be seen. */
  const read = useEffectEvent((): HoverCardContent | undefined => {
    const current = episode.current;
    if (current === undefined) {
      return undefined;
    }

    const render = current.target.kind === 'node' ? renderNodeHover : renderEdgeHover;
    const rect = placeOf(current.target, current.point, scene, viewport, zoom);
    // A card is not opened for what the person cannot see; a drawing that has no size yet shows everything.
    const seen =
      rect !== undefined &&
      (size.width === 0 ||
        size.height === 0 ||
        (rect.x1 > 0 && rect.x0 < size.width && rect.y1 > 0 && rect.y0 < size.height));
    if (render === undefined || !seen) {
      return undefined;
    }

    return (
      render(current.target.id) ??
      (current.target.kind === 'node' ? cutText(box.current, current.target.id) : undefined)
    );
  });

  const begin = useEffectEvent((target: Target, entry: Entry, point: GraphPoint | undefined) => {
    const element = anchor.current;
    const render = target.kind === 'node' ? renderNodeHover : renderEdgeHover;
    if (track === undefined || element === null) {
      return;
    }

    const rect = render === undefined ? undefined : placeOf(target, point, scene, viewport, zoom);
    if (rect === undefined) {
      // Nothing to say of this item: the rest of the one before it is over.
      stop();
      return;
    }

    episode.current = { target, entry, point, rect, viewport };
    put(element, target, rect);
    // The host keeps the wait that is already for this item, and the episode is replaced when the picture moves under a rest that goes on: what it asks is the item's, from the latest episode. The anchor cannot take the
    // focus: when a card closes with it inside, it goes back to the canvas.
    track(element, { entry, resolve: () => read(), focusBack: box.current ?? undefined });
  });

  /** The scene or the pose changed under a rest: the item may be gone, or it may be somewhere else. */
  const refresh = useEffectEvent(() => {
    const current = episode.current;
    const element = anchor.current;
    if (current === undefined || element === null) {
      return;
    }

    const rect = placeOf(current.target, current.point, scene, viewport, zoom);
    if (rect === undefined) {
      stop();
      return;
    }

    const { rect: was, viewport: pose } = current;
    const unmoved =
      rect.x0 === was.x0 &&
      rect.y0 === was.y0 &&
      rect.x1 === was.x1 &&
      rect.y1 === was.y1 &&
      viewport.x === pose.x &&
      viewport.y === pose.y &&
      viewport.k === pose.k;
    if (unmoved) {
      return;
    }

    if (current.entry === 'pointer') {
      stop();
      return;
    }

    // Where the picture moved to is where the ring is: wait again there.
    episode.current = { ...current, rect, viewport };
    put(element, current.target, rect);
    track?.(element, 'restart');
  });

  const lineAt = useEffectEvent((event: PointerEvent, stroke: string): string =>
    box.current === null || nearestEdge === undefined
      ? stroke
      : nearestEdge(pointOf(box.current, event), stroke),
  );

  /** An engine reports the item under the pointer itself. */
  const follow = useEffectEvent(() => {
    if (hovered?.kind === 'node' || hovered?.kind === 'edge') {
      begin({ kind: hovered.kind, id: hovered.id }, 'pointer', undefined);
    } else {
      leave();
    }
  });

  // A new function is a new authority. This runs first, so that what the keyboard's effect starts below is the new authority's.
  useEffect(() => {
    stop();
  }, [renderNodeHover, renderEdgeHover, track]);

  useEffect(() => {
    const element = box.current;
    if (element === null || track === undefined) {
      return undefined;
    }

    const doc = element.ownerDocument;
    // Taken now: by the time this effect's cleanup runs for an unmount or a hidden page, React has let go of the ref.
    const owner = anchor.current;
    const onOver = (event: PointerEvent) => {
      const { target } = event;
      if (event.pointerType === 'touch' || !(target instanceof Element)) {
        return;
      }

      const hit = pick(target, element, (stroke) => lineAt(event, stroke));
      if (hit === undefined || tipped(target, hit.item)) {
        if (over.current !== undefined) {
          leave();
        }

        return;
      }

      const key = keyOf(hit.target);
      if (key !== over.current) {
        begin(
          hit.target,
          'pointer',
          hit.target.kind === 'edge' ? pointOf(element, event) : undefined,
        );
        over.current = key;
      }
    };

    // Along lines that run close together the nearest one changes without a word from the browser: the pointer stays on the stroke on top.
    const onMove = (event: PointerEvent) => {
      if (over.current?.startsWith('edge:') === true) {
        onOver(event);
      }
    };

    const onOut = (event: PointerEvent) => {
      if (event.pointerType === 'touch' || over.current === undefined) {
        return;
      }

      // Moving from one part of an item to another is not leaving it: the part under the pointer now says so itself.
      const next = event.relatedTarget;
      if (next instanceof Element) {
        const hit = pick(next, element, (stroke) => lineAt(event, stroke));
        if (hit !== undefined && keyOf(hit.target) === over.current && !tipped(next, hit.item)) {
          return;
        }
      }

      leave();
    };

    // The wheel and the pinch move the picture without a press, and a hidden page cannot be rested on.
    const onMotion = () => {
      stop();
    };

    const onVisibility = () => {
      if (doc.visibilityState === 'hidden') {
        stop();
      }
    };

    // An engine draws what the pointer cannot name: `hovered` says it, and a press is the host's own (it closes the card).
    if (!engine) {
      element.addEventListener('pointerover', onOver);
      element.addEventListener('pointerout', onOut);
      element.addEventListener('pointermove', onMove);
    }

    element.addEventListener('wheel', onMotion, { passive: true });
    element.addEventListener('gesturestart', onMotion, { passive: true });
    doc.addEventListener('visibilitychange', onVisibility);
    return () => {
      element.removeEventListener('pointerover', onOver);
      element.removeEventListener('pointerout', onOut);
      element.removeEventListener('pointermove', onMove);
      element.removeEventListener('wheel', onMotion);
      element.removeEventListener('gesturestart', onMotion);
      doc.removeEventListener('visibilitychange', onVisibility);
      episode.current = undefined;
      over.current = undefined;
      if (owner !== null) {
        track(owner, 'cancel');
      }
    };
  }, [box, track, engine]);

  // The keyboard rests on the ring's item, a line before the node it came from. Moving the ring only restarts the wait: the one it settles on is the one asked.
  useEffect(() => {
    if (focusedEdgeId !== undefined) {
      begin({ kind: 'edge', id: focusedEdgeId }, 'focus', undefined);
    } else if (focusedId !== undefined) {
      begin({ kind: 'node', id: focusedId }, 'focus', undefined);
    } else if (episode.current?.entry === 'focus') {
      release();
    }
  }, [focusedId, focusedEdgeId, track]);

  const hoveredKind = hovered?.kind;
  const hoveredId = hovered?.id;
  useEffect(() => {
    if (engine) {
      follow();
    }
  }, [engine, hoveredKind, hoveredId, track]);

  const { x, y, k } = viewport;
  useEffect(() => {
    refresh();
  }, [scene, x, y, k, zoom]);

  return track === undefined ? null : <span ref={anchor} className={styles.hoverAnchor} />;
}
