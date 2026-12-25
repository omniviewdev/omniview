import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { TimeChart, type LineChartPoint, type LineChartProps } from '../LineChart/LineChart';

export type BarChartSeries = {
  /** Keys the series. Unique among the series. */
  readonly id: string;
  /** What the series counts ("Restarts"): its item of the key, and its words in the chart's name and in the readings. */
  readonly label: string;
  /** The colour of its bars and its mark in the key. */
  readonly tone: ChipTone | DataColor;
  /** One for each bucket, in time order: `timeMs` is the start of the bucket and `value` its amount, zero or more. `null` is a bucket that was not recorded, never a zero. */
  readonly points: readonly LineChartPoint[];
};

export type BarChartProps = {
  /** One series, or the parts of a whole: their bars stand on one another in this order, the first at the bottom. */
  readonly series: readonly BarChartSeries[];
  /** How long a bucket is, in milliseconds: more than zero, the same for all of them. */
  readonly bucketMs: number;
} & Omit<LineChartProps, 'series' | 'min'>;

/**
 * Amounts per bucket of time (restarts each 15 minutes, deployments each day): a bar for each bucket on a time axis, stacked for two series or more. The bars stand on zero. A bucket of zero has a mark on the baseline, one that
 * was not recorded a dashed band over the whole height, and one with no sample nothing, so quiet is never confused with unknown. The buckets come made: the chart adds nothing up over time. Everything else is as in `LineChart`,
 * which draws it: thresholds, events, the time cursor (which takes a whole bucket) and `view="table"`. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon chart-column
 */
export function BarChart({ bucketMs, ...chart }: BarChartProps) {
  return <TimeChart chart={chart} bucketMs={bucketMs} />;
}
