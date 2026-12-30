import type {
  GraphPoint,
  GraphRect,
  GraphScene,
  GraphSceneEdge,
  GraphSceneNode,
  GraphScenePath,
  GraphSize,
} from './engine';
import { flowPillBox } from './geometry';
import { pathPolyline } from './path';
import type { GraphViewport } from './types';

export type GraphZoom = 'full' | 'compact' | 'overview';

/** Each break moves 0.05 away from the previous level. Test both on every change: a fit can skip a level. */
export function graphZoom(scale: number, previous?: GraphZoom): GraphZoom {
  const full = previous === undefined ? 0.6 : previous === 'full' ? 0.55 : 0.65;
  const compact = previous === undefined ? 0.3 : previous === 'overview' ? 0.35 : 0.25;
  return scale >= full ? 'full' : scale >= compact ? 'compact' : 'overview';
}

export function edgeAtZoom(edge: GraphSceneEdge, zoom: GraphZoom): boolean {
  return zoom !== 'overview' || edge.spine === true;
}

/** During a gesture the same three screens on each axis stay mounted. Limit only the preview, not the pose to settle and recull at. */
export function previewViewport(
  settled: GraphViewport,
  live: GraphViewport,
  { width, height }: GraphSize,
): GraphViewport {
  if (width === 0 || height === 0) {
    return live;
  }

  if (live.k === settled.k) {
    const x = Math.max(settled.x - width, Math.min(settled.x + width, live.x));
    const y = Math.max(settled.y - height, Math.min(settled.y + height, live.y));
    return x === live.x && y === live.y ? live : { x, y, k: live.k };
  }

  // In screen widths/heights the mounted interval [-1, 2] projects to [shift - ratio, shift + 2 * ratio].
  const ratio = live.k / settled.k;
  const dx = (live.x - ratio * settled.x) / width;
  const dy = (live.y - ratio * settled.y) / height;
  const exposed = Math.max(dx - ratio, 1 - dx - 2 * ratio, dy - ratio, 1 - dy - 2 * ratio);
  if (exposed <= 0) {
    return live;
  }

  // Each side started one screen beyond the viewport. Stop at first contact, interpolating translation
  // and scale by the same share so the point under the wheel stays in place.
  const share = 1 / (1 + exposed);
  return {
    x: settled.x + share * (live.x - settled.x),
    y: settled.y + share * (live.y - settled.y),
    k: settled.k + share * (live.k - settled.k),
  };
}

/** Clip a segment to the times when it is inside each axis. Overlapping bounding boxes alone admit diagonal misses. */
function crosses(a: GraphPoint, b: GraphPoint, box: GraphRect): boolean {
  if (
    Math.max(a.x, b.x) < box.x0 ||
    Math.min(a.x, b.x) > box.x1 ||
    Math.max(a.y, b.y) < box.y0 ||
    Math.min(a.y, b.y) > box.y1
  ) {
    return false;
  }

  const dx = b.x - a.x;
  const dy = b.y - a.y;
  if (dx === 0 || dy === 0) {
    return true;
  }

  const enterX = ((dx > 0 ? box.x0 : box.x1) - a.x) / dx;
  const exitX = ((dx > 0 ? box.x1 : box.x0) - a.x) / dx;
  const enterY = ((dy > 0 ? box.y0 : box.y1) - a.y) / dy;
  const exitY = ((dy > 0 ? box.y1 : box.y0) - a.y) / dy;
  return enterX <= exitY && enterY <= exitX;
}

function pathInView(path: GraphScenePath, box: GraphRect): boolean {
  // Reject a whole route on one side of the window before sampling any of its bends.
  if (path.points.length > 2) {
    let left = true;
    let right = true;
    let above = true;
    let below = true;
    for (const point of path.points) {
      left &&= point.x < box.x0;
      right &&= point.x > box.x1;
      above &&= point.y < box.y0;
      below &&= point.y > box.y1;
    }

    if (left || right || above || below) {
      return false;
    }
  }

  // Reuse picking's samples of the painted cubic or rounded turns, not the controls or just the end-to-end chord.
  const points = pathPolyline(path);
  for (let i = 1; i < points.length; i += 1) {
    if (crosses(points[i - 1]!, points[i]!, box)) {
      return true;
    }
  }

  return false;
}

/** Preserve the array itself until the first omission, and always keep scene order and item identity. */
function retain<T>(items: readonly T[], keep: (item: T) => boolean): readonly T[] {
  let kept: T[] | undefined;
  for (let i = 0; i < items.length; i += 1) {
    const item = items[i]!;
    if (keep(item)) {
      kept?.push(item);
    } else {
      kept ??= items.slice(0, i);
    }
  }

  return kept ?? items;
}

function touches(box: GraphRect, window: GraphRect): boolean {
  return box.x0 <= window.x1 && box.x1 >= window.x0 && box.y0 <= window.y1 && box.y1 >= window.y0;
}

/** The body, its docked row and its count pill: everything the owner paints, not only `box`. A node without a box is always kept. */
function painted(node: GraphSceneNode, window: GraphRect): boolean {
  const { box } = node;
  if (box === undefined || touches(box, window)) {
    return true;
  }

  if (node.dockedBoxes?.some((dock) => touches(dock, window)) === true) {
    return true;
  }

  return (
    node.form !== 'dot' &&
    node.hiddenConnections > 0 &&
    touches(flowPillBox(box, node.hiddenConnections, node.docked !== undefined), window)
  );
}

/** The flow renderer's slice only. Keep the full scene for the engine, navigation, list and fit. */
export function visibleScene(
  scene: GraphScene,
  viewport: GraphViewport,
  { width, height }: GraphSize,
  zoom: GraphZoom = graphZoom(viewport.k),
): GraphScene {
  const { x, y, k } = viewport;
  const window = {
    x0: (-width - x) / k,
    y0: (-height - y) / k,
    x1: (2 * width - x) / k,
    y1: (2 * height - y) / k,
  };
  const { bounds } = scene;
  const whole =
    width === 0 ||
    height === 0 ||
    (window.x0 <= bounds.x0 &&
      bounds.x1 <= window.x1 &&
      window.y0 <= bounds.y0 &&
      bounds.y1 <= window.y1);
  const nodes = whole ? scene.nodes : retain(scene.nodes, (node) => painted(node, window));
  let edges = scene.edges;
  if (nodes !== scene.nodes && edges.length > 0) {
    const mounted = new Set<string>();
    for (const node of nodes) {
      mounted.add(node.id);
    }

    edges = retain(
      edges,
      (edge) =>
        edgeAtZoom(edge, zoom) &&
        (mounted.has(edge.from) || mounted.has(edge.to) || pathInView(edge.path, window)),
    );
  } else if (zoom === 'overview') {
    edges = retain(edges, (edge) => edgeAtZoom(edge, zoom));
  }

  return nodes === scene.nodes && edges === scene.edges ? scene : { ...scene, nodes, edges };
}
