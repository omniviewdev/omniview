import { useMemo } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { fallbackWidth, inferWidth, minutes, readBuckets, type Bucket } from './model';
import styles from './layers.module.css';
import { xOf, type TimeScale } from './scale';
import { useStrip, type StripGeometry } from './stripContext';
import { rectPath } from './svgPath';
import type { TimeBucket } from './types';

export type ChangeDensityProps = {
  /** One bar for each bucket: its height is the count of changes that fall in it. A bucket that is not `dated` was found after a gap. */
  readonly buckets: readonly TimeBucket[];
  /** How long one bucket is, in minutes, which is how wide its bar is. Left out, the shortest distance between two buckets. */
  readonly bucketMinutes?: number | undefined;
} & DataAttributes;

type Bar = { readonly x: number; readonly width: number; readonly count: number };

/** A bar no shorter than this still shows a bucket that has a change, and a bar needs a pixel or two of width to be seen. */
const LEAST_HEIGHT = 2;
const LEAST_PITCH = 2;

/**
 * The bars as two path strings, dated and undated. Buckets narrower than two pixels are added up by the column they fall in, so a few
 * thousand buckets are drawn as a few hundred bars, in two elements, whatever the data holds.
 */
function build(
  buckets: readonly Bucket[],
  bucketWidth: bigint,
  scale: TimeScale,
  geometry: StripGeometry,
): { readonly dated: string; readonly undated: string } {
  const pitch = xOf(scale, scale.from + bucketWidth) - xOf(scale, scale.from);
  const merge = pitch < LEAST_PITCH;
  const dated: Bar[] = [];
  const undated: Bar[] = [];
  const columns = { dated: new Map<number, number>(), undated: new Map<number, number>() };
  for (const bucket of buckets) {
    const left = xOf(scale, bucket.from);
    if (left + pitch < 0 || left > scale.width) {
      continue;
    }

    if (merge) {
      const column = Math.floor(left / LEAST_PITCH);
      const sums = bucket.dated ? columns.dated : columns.undated;
      sums.set(column, (sums.get(column) ?? 0) + bucket.count);
    } else {
      (bucket.dated ? dated : undated).push({
        x: left,
        width: Math.max(pitch - 1, 1),
        count: bucket.count,
      });
    }
  }

  if (merge) {
    for (const [column, count] of columns.dated) {
      dated.push({ x: column * LEAST_PITCH, width: LEAST_PITCH, count });
    }

    for (const [column, count] of columns.undated) {
      undated.push({ x: column * LEAST_PITCH, width: LEAST_PITCH, count });
    }
  }

  let tallest = 0;
  for (const bar of dated) {
    tallest = Math.max(tallest, bar.count);
  }

  for (const bar of undated) {
    tallest = Math.max(tallest, bar.count);
  }

  const floor = geometry.top + geometry.barsHeight;
  const path = (bars: readonly Bar[]) =>
    bars.reduce((text, bar) => {
      const height = Math.min(
        geometry.barsHeight,
        Math.max(LEAST_HEIGHT, Math.round((bar.count / tallest) * geometry.barsHeight)),
      );
      return text + rectPath(bar.x, floor - height, bar.width, height);
    }, '');
  return { dated: path(dated), undated: path(undated) };
}

/**
 * One bar for each bucket of changes, standing on the coverage band: the height is the count. A change found after a gap is a hollow,
 * hatched bar, never placed at a precise time. The bars of any number of buckets are two svg paths, so a strip with a few thousand buckets
 * draws and redraws as fast as one with a few dozen. A layer of a `TimeStrip`.
 */
export function ChangeDensity({ buckets, bucketMinutes, ...rest }: ChangeDensityProps) {
  const { scale, geometry, ids } = useStrip();
  const read = useMemo(() => readBuckets(buckets), [buckets]);
  const width =
    bucketMinutes !== undefined && Number.isFinite(bucketMinutes) && bucketMinutes > 0
      ? minutes(bucketMinutes)
      : (inferWidth(read) ?? fallbackWidth(scale.to - scale.from));
  const paths = useMemo(() => build(read, width, scale, geometry), [read, width, scale, geometry]);
  return (
    <g {...dataAttributes(rest)} data-ov-part="change-density">
      <path className={styles.bar} d={paths.dated} />
      <path className={styles.barUndated} d={paths.undated} fill={`url(#${ids.undated})`} />
    </g>
  );
}
