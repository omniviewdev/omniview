import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { MissingValue, type MissingValueState } from '../MissingValue';
import { NAMES } from '../MissingValue/MissingValue';
import { Sparkline, type SparklineScale, type SparklineTone } from '../Sparkline';
import styles from './Stat.module.css';

/** The state a value carries, by the roles of the design: it colours the value with the kit's state colours. The words still say what it is. */
export type StatTone = 'success' | 'warning' | 'error' | 'info' | 'muted';

/** Recent samples of a value, drawn as a `Sparkline` under it. */
export type StatTrend = {
  /** What the line is and what it spans ("Accepted flows, last hour"): the name of the image. The value is printed above it, so the name does not repeat it. */
  readonly label: string;
  /** The samples, oldest first. A value that is not a finite number is a gap in the line. */
  readonly values: readonly number[];
  readonly tone?: SparklineTone | undefined;
  readonly scale?: SparklineScale | undefined;
  /** The value at the top of the track, with the `zero` scale (100 for a percent). */
  readonly max?: number | undefined;
};

export type StatItem = {
  /** What the value is ("Networks", "Address space in use"). */
  readonly label: string;
  /** The value: a number (grouped by thousands) or its text ("9.2k", "37%"). Absent, null or an empty text: the missing value's dash (`MissingValue`, named "No <label lower case>"), never a zero. */
  readonly value?: string | number | null | undefined;
  /**
   * Why there is no value, where the dash ("there is none") would be untrue: nobody knows it (`unknown`), it is not told to this view (`refused`), or the person may not read it (`forbidden`). A quiet glyph in the value's place. Read only where there is no value. A host older than this draws the dash.
   */
  readonly state?: Exclude<MissingValueState, 'none'> | undefined;
  /** Why, in a few words: in the glyph's tip and name. Read with `state`. */
  readonly reason?: string | undefined;
  /** The unit after the value, muted ("/s", "GiB"). */
  readonly unit?: string | undefined;
  /** One muted line under the value: what it is made of or what it is against ("32 segments · 9 zones", "+18% vs yesterday"). */
  readonly note?: string | undefined;
  /** A state colour on the value (and on it only). */
  readonly tone?: StatTone | undefined;
  /** Recent samples of the value, drawn under it. */
  readonly trend?: StatTrend | undefined;
};

export type StatProps = StatItem & DataAttributes;

export type StatStripProps = {
  /** Names the group ("Network totals"). */
  readonly label: string;
  readonly items: readonly StatItem[];
  /**
   * The columns. Default: as many as fit at 140 px or more each. A number fixes them, and they step down when the strip is narrow: 6 to 3 under 940 px,
   * 5 to 3 under 780, 4 to 2 under 620, 3 to 2 under 460.
   */
  readonly columns?: 2 | 3 | 4 | 5 | 6 | undefined;
} & DataAttributes;

/** Thousands are grouped with a comma, as the kit's counts are, the same in every locale of the window. */
const NUMBER = new Intl.NumberFormat('en-US');

/** The width of a trend: the widest of the sparkline's closed scale. */
const TREND_WIDTH = 96;

/**
 * One value of a dashboard (the mock's `H.kpi`): a muted 12/16 label over the value in 18/24 semibold with the figures of a table, an optional muted unit
 * after it, an optional muted note under it and an optional trend (a `Sparkline`) under that, 4 px apart. A tone colours the value only. A value that is
 * missing is the dash of `MissingValue`, never a zero. It is text, not a control. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon target
 */
export function Stat({ label, value, unit, note, tone, trend, state, reason, ...rest }: StatProps) {
  const missing = value === undefined || value === null || value === '';
  return (
    <div {...dataAttributes(rest)} className={styles.stat} data-ov-part="stat">
      <span className={styles.label} data-ov-part="label">
        {label}
      </span>
      <span className={styles.value} data-ov-part="value" data-ov-tone={missing ? undefined : tone}>
        {missing ? (
          state === undefined ? (
            <MissingValue name={`No ${label.toLowerCase()}`} />
          ) : (
            <MissingValue
              state={state}
              reason={reason}
              data-ov-tip={
                reason === undefined || reason === '' ? NAMES[state] : `${NAMES[state]}: ${reason}`
              }
            />
          )
        ) : (
          <>
            {typeof value === 'number' ? NUMBER.format(value) : value}
            {unit === undefined || unit === '' ? null : (
              <span className={styles.unit} data-ov-part="unit">
                {unit}
              </span>
            )}
          </>
        )}
      </span>
      {note === undefined || note === '' ? null : (
        <span className={styles.note} data-ov-part="note">
          {note}
        </span>
      )}
      {trend === undefined ? null : (
        <Sparkline
          label={trend.label}
          values={trend.values}
          tone={trend.tone}
          scale={trend.scale}
          max={trend.max}
          width={TREND_WIDTH}
        />
      )}
    </div>
  );
}

/**
 * A row of values (the mock's `H.kpiStrip` and `H.stats`): a grid of `Stat`s, 20 px between columns and 12 px between rows, in as many columns as fit at
 * 140 px or in a fixed number that steps down when the strip is narrow. A row draws trends only when every value has one of two samples or more (13 ST1 to
 * ST3): one value without a trend makes the whole row plain, so the values of a row line up. A group named by `label`; no item draws nothing. Props are closed:
 * no `className`, no `style`; `data-*` passes through.
 */
export function StatStrip({ label, items, columns, ...rest }: StatStripProps) {
  if (items.length === 0) {
    return null;
  }

  const trends = items.every((item) => item.trend !== undefined && item.trend.values.length > 1);
  return (
    <div
      {...dataAttributes(rest)}
      className={styles.strip}
      role="group"
      aria-label={label}
      data-ov-part="stat-strip"
      data-ov-columns={columns}
    >
      <div className={styles.grid}>
        {items.map((item, index) => (
          <Stat
            key={index}
            label={item.label}
            value={item.value}
            unit={item.unit}
            note={item.note}
            tone={item.tone}
            trend={trends ? item.trend : undefined}
            state={item.state}
            reason={item.reason}
          />
        ))}
      </div>
    </div>
  );
}
