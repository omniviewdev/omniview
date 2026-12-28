import { createContext, useContext } from 'react';
import type { TimeScale } from './scale';
import type { TimeSize } from './types';

/** The vertical plan of a strip, in pixels: the bubble row, the change bars, the coverage band, the ticks and their labels. */
export type StripGeometry = {
  readonly height: number;
  /** Top of the track: where the tallest bar begins. */
  readonly top: number;
  readonly barsHeight: number;
  readonly bandTop: number;
  readonly bandHeight: number;
  /** Bottom of the track: where the ticks begin. */
  readonly bottom: number;
  readonly tickHeight: number;
  readonly majorTickHeight: number;
  /** The baseline of the tick labels. */
  readonly labelBaseline: number;
  /** Top of the handle's line. */
  readonly lineTop: number;
  /** Top of the handle's thumb, which is centred on the coverage band. */
  readonly thumbTop: number;
};

export const GEOMETRY: Readonly<Record<TimeSize, StripGeometry>> = {
  standard: {
    height: 90,
    top: 24,
    barsHeight: 32,
    bandTop: 59,
    bandHeight: 10,
    bottom: 69,
    tickHeight: 4,
    majorTickHeight: 6,
    labelBaseline: 86,
    lineTop: 22,
    thumbTop: 55,
  },
  compact: {
    height: 65,
    top: 20,
    barsHeight: 16,
    bandTop: 39,
    bandHeight: 8,
    bottom: 47,
    tickHeight: 4,
    majorTickHeight: 6,
    labelBaseline: 61,
    lineTop: 18,
    thumbTop: 34,
  },
};

/** The ids of the hatch patterns a strip defines, made unique so that two strips on a page do not share one. */
export type PatternIds = {
  readonly before: string;
  readonly partial: string;
  readonly undated: string;
};

export type StripContext = {
  readonly scale: TimeScale;
  readonly size: TimeSize;
  readonly geometry: StripGeometry;
  readonly ids: PatternIds;
  /** The caller's now, when it gave one: the marker at the right edge, and the year a time need not say. */
  readonly now: bigint | undefined;
};

export const StripScope = createContext<StripContext | undefined>(undefined);

/** The strip a layer is drawn in. A layer outside a `TimeStrip` has no time to draw against. */
export function useStrip(): StripContext {
  const strip = useContext(StripScope);
  if (strip === undefined) {
    throw new Error(
      'A time axis layer (CoverageTrack, ChangeDensity, TimeTicks) is drawn inside a TimeStrip.',
    );
  }

  return strip;
}
