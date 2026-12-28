import type { GraphPoint, GraphViewport } from '@omniviewdev/kit';

// The HTML camera owns the entire pose. jsdom does not project its CSS transform onto the SVG below it.
const MATRIX =
  /^matrix\((?<scale>[^,\s]+),\s*0,\s*0,\s*\k<scale>,\s*(?<x>[^,\s]+),\s*(?<y>[^)\s]+)\)$/u;
const TRANSLATE_SCALE =
  /^translate3d\((?<x>[^,\s]+)px,\s*(?<y>[^,\s]+)px,\s*0(?:px)?\)\s*scale\((?<scale>[^)\s]+)\)$/u;
const RING_NODE = 'svg g[data-ov-hue]';

function cameraOf(container: HTMLElement): {
  readonly root: HTMLElement;
  readonly view: GraphViewport;
} {
  const root = container.querySelector<HTMLElement>('[data-ov-camera]');
  if (root === null) {
    throw new Error('Graph viewport has no HTML camera');
  }

  const transform = root.style.transform;
  const pose = (MATRIX.exec(transform) ?? TRANSLATE_SCALE.exec(transform))?.groups;
  const x = Number(pose?.x);
  const y = Number(pose?.y);
  const k = Number(pose?.scale);
  if (!Number.isFinite(x) || !Number.isFinite(y) || !Number.isFinite(k) || k <= 0) {
    throw new Error(`Missing or invalid graph camera pose: "${transform}"`);
  }

  return { root, view: { x, y, k } };
}

function placeOf(body: SVGGElement): GraphPoint {
  const transform = body.getAttribute('transform');
  const place = transform === null ? null : /^translate\((\S+)\s+(\S+)\)$/u.exec(transform);
  const x = Number(place?.[1]);
  const y = Number(place?.[2]);
  if (!Number.isFinite(x) || !Number.isFinite(y)) {
    throw new Error(
      `Missing or invalid translation for graph node ${String(body.dataset.ovId)}: ${String(transform)}`,
    );
  }

  return { x, y };
}

/** Snapshot world positions separately from the camera so a refit cannot hide a layout change. */
export function pictureOf(container: HTMLElement): {
  readonly places: ReadonlyMap<string, GraphPoint>;
  readonly view: GraphViewport;
} {
  const { root, view } = cameraOf(container);
  const places = new Map<string, GraphPoint>();
  for (const body of root.querySelectorAll<SVGGElement>(RING_NODE)) {
    const id = body.dataset.ovId;
    if (id === undefined) {
      throw new Error('Graph node has no id');
    }

    places.set(id, placeOf(body));
  }

  return { places, view };
}

/** Target the viewport, not the SVG element, so the canvas must hit-test the painted point. */
export function ringNodeAt(
  viewport: HTMLElement,
  id: string,
): { readonly body: SVGGElement; readonly point: Pick<MouseEvent, 'clientX' | 'clientY'> } {
  const { root, view } = cameraOf(viewport);
  for (const body of root.querySelectorAll<SVGGElement>(RING_NODE)) {
    if (body.dataset.ovId === id) {
      const { x, y } = placeOf(body);
      const { left, top } = viewport.getBoundingClientRect();
      return {
        body,
        point: { clientX: left + view.x + view.k * x, clientY: top + view.y + view.k * y },
      };
    }
  }

  throw new Error(`No drawn graph node with id ${id}`);
}
