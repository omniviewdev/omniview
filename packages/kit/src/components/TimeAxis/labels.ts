/**
 * Where the value labels above the handles sit. A label centres over its handle, stays inside the strip, and when two would touch the
 * later one moves aside so that no label hides another.
 */

/** The width a label of this text takes, in pixels: about 6.6 px a character in the 12 px type, and 8 px of padding each side. */
export const estimateLabelWidth = (text: string): number => Math.ceil(text.length * 6.6) + 16;

export type LabelBox = {
  /** Where the label would centre: over its handle. */
  readonly center: number;
  readonly width: number;
};

const GAP = 4;

/** The centre of every label, in the order given, once each is kept inside `0..width` and clear of its neighbours. */
export function placeLabels(boxes: readonly LabelBox[], width: number): readonly number[] {
  const order = boxes
    .map((_box, index) => index)
    .sort((a, b) => (boxes[a]?.center ?? 0) - (boxes[b]?.center ?? 0));
  const centers = boxes.map((box) =>
    Math.min(Math.max(box.center, box.width / 2), Math.max(width - box.width / 2, box.width / 2)),
  );

  // Left to right: push a label right of the one before it.
  for (let at = 1; at < order.length; at += 1) {
    const previous = order[at - 1] ?? 0;
    const current = order[at] ?? 0;
    const least =
      (centers[previous] ?? 0) +
      (boxes[previous]?.width ?? 0) / 2 +
      GAP +
      (boxes[current]?.width ?? 0) / 2;
    if ((centers[current] ?? 0) < least) {
      centers[current] = least;
    }
  }

  // Right to left: what was pushed past the end comes back, and pushes the labels before it left.
  for (let at = order.length - 1; at >= 0; at -= 1) {
    const current = order[at] ?? 0;
    const greatest =
      at === order.length - 1
        ? width - (boxes[current]?.width ?? 0) / 2
        : (centers[order[at + 1] ?? 0] ?? 0) -
          (boxes[order[at + 1] ?? 0]?.width ?? 0) / 2 -
          GAP -
          (boxes[current]?.width ?? 0) / 2;
    if ((centers[current] ?? 0) > greatest) {
      centers[current] = Math.max(greatest, (boxes[current]?.width ?? 0) / 2);
    }
  }

  return centers;
}
