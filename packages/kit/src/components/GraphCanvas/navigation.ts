import type { GraphLayout } from './layout';
import type { GraphModel } from './model';

// Moving the keyboard focus between nodes: by geometry (the nearest node in the direction of an arrow) and by step (to the next or previous node a node is connected to, in the order the list view gives). Pure: a layout and a
// node go in, a node comes out.

export type GraphDirection = 'up' | 'down' | 'left' | 'right';

/**
 * The node nearest `fromId` in a direction. A node counts when it is ahead of the focus by more than half a unit and no further off to the side than twice how far ahead it is (a cone of about 127 degrees); of those the one
 * with the least `ahead + 2 * aside` wins, so a node straight ahead beats one that is nearer but off to the side. When nothing is in the cone, any node that is ahead counts. Of equal ones the first in reading order wins.
 * Nothing is returned when no node is ahead at all.
 */
export function nodeInDirection(
  layout: GraphLayout,
  fromId: string,
  direction: GraphDirection,
): string | undefined {
  const from = layout.byId.get(fromId);
  if (from === undefined) {
    return undefined;
  }

  for (const cone of [true, false]) {
    let best: string | undefined;
    let bestCost = Infinity;
    for (const node of layout.nodes) {
      if (node.id === fromId) {
        continue;
      }

      const dx = node.x - from.x;
      const dy = node.y - from.y;
      const ahead =
        direction === 'right' ? dx : direction === 'left' ? -dx : direction === 'down' ? dy : -dy;
      const aside = Math.abs(direction === 'right' || direction === 'left' ? dy : dx);
      if (ahead <= 0.5 || (cone && aside > 2 * ahead)) {
        continue;
      }

      const cost = ahead + 2 * aside;
      if (cost < bestCost) {
        best = node.id;
        bestCost = cost;
      }
    }

    if (best !== undefined) {
      return best;
    }
  }

  return undefined;
}

/** The nodes a node is connected to, each once, in the order the list view gives them: reading order of the layout. */
export function neighboursOf(
  model: GraphModel,
  layout: GraphLayout,
  id: string,
): readonly string[] {
  const rank = new Map(layout.nodes.map((node, index) => [node.id, index] as const));
  const others = new Set<string>();
  for (const edge of model.outgoing.get(id) ?? []) {
    others.add(edge.to);
  }

  for (const edge of model.incoming.get(id) ?? []) {
    others.add(edge.from);
  }

  return [...others]
    .filter((other) => rank.has(other))
    .sort((a, b) => (rank.get(a) ?? 0) - (rank.get(b) ?? 0));
}

/** The next (`1`) or previous (`-1`) of `list` after `current`, round the ends. When `current` is not in the list, the first or the last. Nothing for an empty list. */
export function stepThrough(
  list: readonly string[],
  current: string | undefined,
  delta: 1 | -1,
): string | undefined {
  if (list.length === 0) {
    return undefined;
  }

  const at = current === undefined ? -1 : list.indexOf(current);
  if (at < 0) {
    return delta === 1 ? list[0] : list[list.length - 1];
  }

  return list[(at + delta + list.length) % list.length];
}
