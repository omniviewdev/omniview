import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import { geometry, HEIGHT, type SparklineScale } from './path';
import styles from './Sparkline.module.css';

export type { SparklineScale } from './path';

/** A data hue distinguishes a series; a severity tone describes its state. The label identifies the line without colour. */
export type SparklineTone = DataColor | 'neutral' | 'info' | 'success' | 'warning' | 'error';

/** The widths of the closed scale, in px. Every line is as high as a line of text. */
export type SparklineWidth = 48 | 64 | 96;

export type SparklineProps = {
  /** What the line is and what it spans ("Host CPU, last minute"). A sparkline is an image, so it has a name and no more: print the newest value beside it (a Readout), so that a screen reader does not hear it twice. */
  readonly label: string;
  /** The samples, oldest first. A value that is not a finite number is a gap in the line. */
  readonly values: readonly number[];
  /** `zero` (default) draws against a baseline of zero, so loads can be compared; `fit` draws against the samples' own range, which is never less than a tenth of the value, to show a change in a value that hardly moves. */
  readonly scale?: SparklineScale | undefined;
  /** The value at the top of the track, with `zero`: the line of a load that is a percent of one core has 100. Default: the highest sample. */
  readonly max?: number | undefined;
  /** The samples a full line holds. With it the newest sample is on the right edge and the line grows from there at the spacing of a full one, so a series that is not full yet does not stretch across the box. Default: as many as it was given. */
  readonly capacity?: number | undefined;
  readonly tone?: SparklineTone | undefined;
  readonly width?: SparklineWidth | undefined;
} & DataAttributes;

/**
 * A line of recent samples, small enough to sit in a row of text: the trend of a value, with a dot on the newest sample. It is an image named by `label` and takes no focus. Props are closed: no `className`, no `style`; `data-*` passes
 * through. With no sample it draws only its baseline, so a row keeps its shape while it waits for data.
 * @category Charts & metrics
 * @icon heart-pulse
 */
export function Sparkline({
  label,
  values,
  scale = 'zero',
  max,
  capacity,
  tone = 'neutral',
  width = 48,
  ...rest
}: SparklineProps) {
  const { line, last } = geometry(values, width, scale, max, capacity);
  return (
    <svg
      {...dataAttributes(rest)}
      className={styles.root}
      role="img"
      aria-label={label}
      viewBox={`0 0 ${String(width)} ${String(HEIGHT)}`}
      data-ov-part="sparkline"
      data-ov-tone={tone}
      data-ov-width={width}
    >
      <line
        className={styles.base}
        x1={0}
        x2={width}
        y1={HEIGHT - 0.5}
        y2={HEIGHT - 0.5}
        data-ov-part="baseline"
      />
      {line === '' ? null : <path className={styles.line} d={line} data-ov-part="line" />}
      {last === undefined ? null : (
        <circle className={styles.point} cx={last.x} cy={last.y} r={1.5} data-ov-part="point" />
      )}
    </svg>
  );
}
