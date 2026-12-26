/** What a lane tells the axis above its column: what stands at a time, in words, and how to take it. */
export type LaneReader = {
  /** What the lane is of: the name of its row. */
  readonly label: string;
  /** The key of the table row the lane is in. */
  readonly row: string | undefined;
  readonly at: (time: number) => string;
  readonly select: (time: number) => void;
};

/** The reader of each drawn lane, by its element: the axis finds the lane of the focused row in the DOM. */
export const lanes = new WeakMap<Element, LaneReader>();
