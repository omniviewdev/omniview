import type { CanvasEdge } from '@omniviewdev/kit';

/** The kit places nodes on rings. Give it the distance in either direction from the busiest node, with distant neighbours together and the other components one ring beyond them. */
export function ringsOf(
  centre: string | undefined,
  edges: ReadonlyArray<Pick<CanvasEdge, 'from' | 'to'>>,
  count: number,
  limit: number,
) {
  const neighbours = new Map<string, string[]>();
  const join = (a: string, b: string): void => {
    const others = neighbours.get(a);
    if (others === undefined) {
      neighbours.set(a, [b]);
    } else {
      others.push(b);
    }
  };

  for (const { from, to } of edges) {
    join(from, to);
    join(to, from);
  }

  const rings = new Map<string, number>();
  let further = false;
  let reached = 0;
  if (centre !== undefined) {
    rings.set(centre, 0);
    const queue = [centre];
    for (const id of queue) {
      const next = (rings.get(id) ?? 0) + 1;
      for (const neighbour of neighbours.get(id) ?? []) {
        if (!rings.has(neighbour)) {
          further ||= next > limit;
          reached = Math.min(limit, next);
          rings.set(neighbour, reached);
          queue.push(neighbour);
        }
      }
    }
  }

  const outer = rings.size < count ? reached + 1 : 0;
  return { rings, further, outer, steps: Math.max(1, reached, outer) };
}
