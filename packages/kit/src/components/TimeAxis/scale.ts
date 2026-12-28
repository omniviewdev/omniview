import { clamp } from './instant';

/**
 * The map between instants and pixels of one strip. Positions are computed in `bigint` over the span and come out as a number only
 * at the end, in 1/64 of a pixel, so a span of any size keeps its microseconds and a pixel keeps its fraction.
 */
export type TimeScale = {
  readonly from: bigint;
  readonly to: bigint;
  /** Pixels across the strip. */
  readonly width: number;
};

const SUB = 64;

const spanOf = (scale: TimeScale): bigint => scale.to - scale.from;

/** The horizontal position of an instant, which is outside `0..width` for an instant outside the range. */
export function xOf(scale: TimeScale, instant: bigint): number {
  const span = spanOf(scale);
  if (span <= 0n || scale.width <= 0) {
    return 0;
  }

  return Number(((instant - scale.from) * BigInt(Math.round(scale.width * SUB))) / span) / SUB;
}

/** The instant under a horizontal position, kept inside the range; the count is a whole number of microseconds. */
export function instantAt(scale: TimeScale, x: number): bigint {
  const span = spanOf(scale);
  if (span <= 0n || scale.width <= 0 || !Number.isFinite(x)) {
    return scale.from;
  }

  const across = BigInt(Math.round(Math.min(Math.max(x, 0), scale.width) * SUB));
  return clamp(
    scale.from + (span * across) / BigInt(Math.round(scale.width * SUB)),
    scale.from,
    scale.to,
  );
}

/**
 * The coarsest whole unit of time (a microsecond, a millisecond, a second) a pixel is still worth several of, so that a time read off
 * the pointer is a tidy `14:20:07` and not `14:20:07.318204`.
 */
export function pointerQuantum(scale: TimeScale): bigint {
  const span = spanOf(scale);
  if (span <= 0n || scale.width <= 0) {
    return 1n;
  }

  const perPixel = span / BigInt(Math.max(1, Math.round(scale.width)));
  return perPixel >= 250_000n ? 1_000_000n : perPixel >= 250n ? 1_000n : 1n;
}
