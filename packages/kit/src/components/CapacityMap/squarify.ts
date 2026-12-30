export type Box = {
  readonly x: number;
  readonly y: number;
  readonly w: number;
  readonly h: number;
};

/**
 * Areas in a box, the largest first and each as square as it gets (Bruls, Huizing and van Wijk, "Squarified treemaps"). The boxes come in the order of the values given; a value that is no amount has none.
 */
export function squarify(values: readonly number[], box: Box): ReadonlyArray<Box | undefined> {
  const placed: Array<Box | undefined> = values.map(() => undefined);
  const order = values
    .flatMap((value, index) => (value > 0 && Number.isFinite(value) ? [index] : []))
    .sort((a, b) => values[b]! - values[a]! || a - b);
  const total = order.reduce((sum, index) => sum + values[index]!, 0);
  let { x, y, w, h } = box;
  if (total === 0 || !(w > 0) || !(h > 0)) {
    return placed;
  }

  const scale = (w * h) / total;
  for (let at = 0; at < order.length;) {
    const side = Math.min(w, h);
    let end = at,
      sum = 0,
      worst = Number.POSITIVE_INFINITY;
    while (end < order.length) {
      const next = sum + values[order[end]!]! * scale;
      const largest = values[order[at]!]! * scale,
        smallest = values[order[end]!]! * scale;
      const ratio = Math.max(
        (side * side * largest) / (next * next),
        (next * next) / (side * side * smallest),
      );
      if (ratio > worst) {
        break;
      }

      worst = ratio;
      sum = next;
      end += 1;
    }

    const thick = sum / side,
      across = w >= h;
    let along = 0;
    for (const index of order.slice(at, end)) {
      const length = (values[index]! * scale) / thick;
      placed[index] = across
        ? { x, y: y + along, w: thick, h: length }
        : { x: x + along, y, w: length, h: thick };
      along += length;
    }

    if (across) {
      x += thick;
      w -= thick;
    } else {
      y += thick;
      h -= thick;
    }

    at = end;
  }

  return placed;
}
