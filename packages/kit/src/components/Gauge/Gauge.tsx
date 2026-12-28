import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import styles from './Gauge.module.css';

/** The widths of the closed scale, in px. The arc is 8 or 10 px thick. */
export type GaugeSize = 120 | 160;

export type GaugeProps = {
  /** What is measured ("CPU reservation"): the start of the gauge's accessible name. The gauge draws no heading: the card or the row it stands in does. */
  readonly label: string;
  /** The amount, in the unit of the scale (`max`). One that is not a number is no reading: the dash of a missing value, never a zero. */
  readonly value: number;
  /** The value of a full arc. Default: 100, for a percent. */
  readonly max?: number | undefined;
  /** The value in the caller's words ("61%", "84 members"). Default: the share of the scale, as a whole percent. */
  readonly valueText?: string | undefined;
  /** A muted line under the value: what the scale is ("of 42 vCPU"). */
  readonly note?: string | undefined;
  /** The colour of the arc. The gauge does not decide what a level means: give the tone the caller's thresholds say (success, warning, error), or a data hue. Default: the accent. */
  readonly tone?: ChipTone | DataColor | undefined;
  /** Default: 160. */
  readonly size?: GaugeSize | undefined;
} & DataAttributes;

const STROKE: Readonly<Record<GaugeSize, number>> = { 120: 8, 160: 10 };

/**
 * A quantity against a scale as a half ring (the mock's `H.gauge`): an empty arc from the left to the right through the top, the share of the scale drawn over it from the left in its
 * tone, with round ends, and the value and a muted note under the arch. It is one image named by `label`, the value and the note. An amount beyond the scale fills the arc and one below
 * it draws none; one that is not a number draws no arc and a muted dash, never a zero. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon gauge
 */
export function Gauge({
  label,
  value,
  max = 100,
  valueText,
  note,
  tone,
  size = 160,
  ...rest
}: GaugeProps) {
  const known = Number.isFinite(value);
  const share =
    known && max > 0 && Number.isFinite(max) ? Math.min(1, Math.max(0, value / max)) : 0;
  const text = valueText ?? (known ? `${String(Math.round(share * 100))}%` : undefined);
  const stroke = STROKE[size];
  const radius = size / 2 - stroke;
  const height = size / 2 + stroke / 2 + 1;
  const arc = `M ${String(stroke)} ${String(size / 2)} A ${String(radius)} ${String(radius)} 0 0 1 ${String(size - stroke)} ${String(size / 2)}`;
  const name = `${label}: ${text ?? 'no reading'}${note === undefined || note === '' ? '' : ` ${note}`}`;

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role="img"
      aria-label={name}
      data-ov-part="gauge"
      data-ov-size={size}
    >
      <svg
        className={styles.arch}
        viewBox={`0 0 ${String(size)} ${String(height)}`}
        aria-hidden="true"
      >
        <path className={styles.track} d={arc} strokeWidth={stroke} data-ov-part="track" />
        {share > 0 ? (
          <path
            className={styles.fill}
            d={arc}
            strokeWidth={stroke}
            pathLength={100}
            strokeDasharray={`${String(Math.round(share * 10000) / 100)} 100`}
            data-ov-part="fill"
            data-ov-tone={tone}
          />
        ) : null}
      </svg>
      <span className={styles.reading} data-ov-part="reading">
        <b className={styles.value} data-ov-missing={text === undefined ? true : undefined}>
          {text ?? '—'}
        </b>
        {note === undefined || note === '' ? null : <span className={styles.note}>{note}</span>}
      </span>
    </div>
  );
}
