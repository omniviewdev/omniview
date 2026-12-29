/** The height of every sparkline, in px: the line height of the body text, so a line sits in a row of text without growing it. */
export const HEIGHT = 16;
/** The margin that keeps the stroke and the end dot inside the box, in px. */
const INSET = 2;
/** The least range of a `fit` line, as a share of its value: a value that creeps by a hair is a line that hardly moves, not a cliff. */
const FIT_MIN_SPAN = 0.1;

/** `zero` draws the samples against a baseline of zero (a load, a count); `fit` draws them against their own lowest and highest (a size that creeps, where the change is the news), a range of at least a tenth of the value. */
export type SparklineScale = 'zero' | 'fit';

export type Geometry = {
  /** The path of the line: one subpath for each run of finite samples; empty when there is none. */
  readonly line: string;
  /** Where the newest finite sample is, for the end dot. */
  readonly last: { readonly x: number; readonly y: number } | undefined;
};

/** A coordinate as short text: two decimals at most, no trailing zeros. */
const fmt = (value: number): string => String(Math.round(value * 100) / 100);

type Point = { readonly x: number; readonly y: number };

/**
 * The line of `values` (oldest first) in a box `width` wide and HEIGHT high. The samples are spread evenly from edge to edge, the newest on the right edge, and one alone sits there; with a `capacity` they are spaced as if the
 * line held that many, so the newest is still on the right edge and the line grows from it. A sample that is not a finite number is a gap in the line, never a zero. With `zero` the bottom is 0 (or the lowest sample, if one is below
 * it) and the top is `max`, or the highest sample; a sample above `max` is drawn at the top. With `fit` the bottom and the top are the lowest and highest samples, widened around their middle to at least a tenth of it, and samples
 * that are all equal draw a line across the middle.
 */
export function geometry(
  values: readonly number[],
  width: number,
  scale: SparklineScale,
  max: number | undefined,
  capacity?: number,
): Geometry {
  let low = Number.POSITIVE_INFINITY;
  let high = Number.NEGATIVE_INFINITY;
  for (const value of values) {
    if (Number.isFinite(value)) {
      low = Math.min(low, value);
      high = Math.max(high, value);
    }
  }

  if (low > high) {
    return { line: '', last: undefined };
  }

  if (scale === 'zero') {
    low = Math.min(0, low);
    high = max !== undefined && Number.isFinite(max) ? max : high;
  } else {
    const middle = (low + high) / 2;
    const half = Math.max(high - low, Math.abs(middle) * FIT_MIN_SPAN) / 2;
    low = middle - half;
    high = middle + half;
  }

  const flat = scale === 'fit' && high === low;
  const span = high > low ? high - low : 1;
  const room = HEIGHT - 2 * INSET;
  const slots = Math.max(
    capacity !== undefined && Number.isFinite(capacity) ? Math.floor(capacity) : 0,
    values.length,
  );
  const step = slots > 1 ? (width - 2 * INSET) / (slots - 1) : 0;
  const runs: Point[][] = [];
  let run: Point[] | undefined;
  values.forEach((value, index) => {
    if (!Number.isFinite(value)) {
      run = undefined;
      return;
    }

    const x = slots > 1 ? width - INSET - (values.length - 1 - index) * step : width - INSET;
    const y = flat
      ? HEIGHT / 2
      : INSET + (1 - (Math.min(Math.max(value, low), Math.max(high, low)) - low) / span) * room;
    if (run === undefined) {
      run = [];
      runs.push(run);
    }

    run.push({ x, y });
  });

  // A run of one sample has no segment to draw: a zero-length one, which the round cap makes a dot.
  const draw = (points: readonly Point[]): string => {
    const [first, ...rest] = points;
    if (first === undefined) {
      return '';
    }

    const start = `M${fmt(first.x)} ${fmt(first.y)}`;
    return rest.length === 0
      ? `${start}h0`
      : start + rest.map((point) => `L${fmt(point.x)} ${fmt(point.y)}`).join('');
  };

  const line = runs.map(draw).join('');
  const lastRun = runs[runs.length - 1];
  const last = lastRun?.[lastRun.length - 1];
  return {
    line,
    last:
      last === undefined
        ? undefined
        : { x: Math.round(last.x * 100) / 100, y: Math.round(last.y * 100) / 100 },
  };
}
