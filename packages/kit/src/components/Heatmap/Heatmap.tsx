import { Fragment } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { tip } from '../TooltipHost';
import styles from './Heatmap.module.css';

export type HeatmapCell = {
  /** What the cell is, with its value in words ("10.0.16.0/28: 62% in use", "Mar 3: 4 pushes"): its tip. */
  readonly label: string;
  /** An intensity on the ramp. Absent, `null` or not a number: no data, an empty outline. At or below the bottom of the ramp: the empty cell. */
  readonly value?: number | null | undefined;
  /** A state instead of an intensity (a run's outcome, a member's health): the cell is the state's colour at full strength. */
  readonly tone?: ChipTone | undefined;
};

export type HeatmapRow = {
  /** Keys the row. Default: its label. */
  readonly id?: string | undefined;
  /** What the row is ("api-targets"), printed before its cells. */
  readonly label: string;
  readonly cells: readonly HeatmapCell[];
};

/** A label under the cells at a column, counted from 0: an hour, a week. */
export type HeatmapTick = { readonly at: number; readonly label: string };

/** The cell: `micro` 8 px, `standard` 16 px (the default), `tall` 8 by 24 px, a bar of a history strip; `fill` 16 px high and as wide as the columns of labelled rows have room for. */
export type HeatmapSize = 'micro' | 'standard' | 'tall' | 'fill';

export type HeatmapProps = {
  /** What the cells add up to ("Requests by member and hour"): the start of the accessible name of the one image the heatmap is. */
  readonly label: string;
  /** The hue of the ramp. Default: blue. */
  readonly hue?: DataColor | undefined;
  /** The bottom of the ramp: a value at or below it is the empty cell. Default: 0. */
  readonly min?: number | undefined;
  /** The top of the ramp. Default: the largest value. */
  readonly max?: number | undefined;
  readonly size?: HeatmapSize | undefined;
  /** Labels under the columns. With `columns` or `rows` only: flowing cells have no columns to label. */
  readonly ticks?: readonly HeatmapTick[] | undefined;
  /** The key of the ramp under the cells: its bottom and its top in `format`, the five steps between. */
  readonly legend?: boolean | undefined;
  /** A value in words with its unit, for the key and the name. Default: the number, grouped. */
  readonly format?: ((value: number) => string) | undefined;
} & (
  | {
      /** Cells that flow on lines as wide as the container: a waffle of members, a history strip. */
      readonly cells: readonly HeatmapCell[];
      /** Lines of this many cells: a calendar, a map of blocks. */
      readonly columns?: number | undefined;
      readonly rows?: undefined;
    }
  | {
      /** Labelled rows of cells on shared columns: members by hour. */
      readonly rows: readonly HeatmapRow[];
      readonly cells?: undefined;
      readonly columns?: undefined;
    }
) &
  DataAttributes;

const NUMBER = new Intl.NumberFormat('en-US', { maximumFractionDigits: 2 });
const plain = (value: number) => NUMBER.format(value);
/** The steps of the ramp: a sixth of the range or less is the first, the top is the fifth. */
const STEPS = 5;
const RAMP = Array.from({ length: STEPS }, (_, index) => index + 1);

const finite = (value: number | null | undefined): value is number =>
  value !== null && value !== undefined && Number.isFinite(value);

/** The step of a value on the ramp from `low` to `high`: `none` for no data, 0 for the empty cell, 1 to 5 above it. */
function stepOf(value: number | null | undefined, low: number, high: number): number | 'none' {
  if (!finite(value)) {
    return 'none';
  }

  if (value <= low) {
    return 0;
  }

  return high > low
    ? Math.min(STEPS, Math.max(1, Math.ceil(((value - low) / (high - low)) * STEPS)))
    : STEPS;
}

/**
 * Cells shaded on a ramp of one hue, or coloured by state (the mock's `H.heat`): flowing on lines, on lines of `columns`, or in labelled rows on shared columns, with labels under
 * the columns and a key of the ramp. A value is one of five steps from `min` to `max`; one at or below the bottom is the empty cell; a missing value is an empty outline, never a zero.
 * It is one image named by `label`, its rows and columns and the range of its values; each cell's tip says what it is. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon brick-wall
 */
export function Heatmap({
  label,
  hue,
  min,
  max,
  size = 'standard',
  ticks,
  legend = false,
  format = plain,
  cells,
  columns,
  rows,
  ...rest
}: HeatmapProps) {
  const all = rows === undefined ? (cells ?? []) : rows.flatMap((row) => row.cells);
  let lowest = Infinity;
  let highest = -Infinity;
  for (const cell of all) {
    if (cell.tone === undefined && finite(cell.value)) {
      lowest = Math.min(lowest, cell.value);
      highest = Math.max(highest, cell.value);
    }
  }

  const valued = lowest <= highest;
  const low = min ?? 0;
  const high = max ?? (valued ? highest : low);
  const width = rows === undefined ? columns : Math.max(0, ...rows.map((row) => row.cells.length));
  const shape =
    rows === undefined ? '' : `, ${String(rows.length)} rows by ${String(width)} columns`;
  const name = `${label}${shape}${valued ? `, ${format(lowest)} to ${format(highest)}` : ''}`;
  const cellOf = (cell: HeatmapCell, key: number) => (
    <span
      key={key}
      {...dataAttributes(tip(cell.label))}
      className={styles.cell}
      data-ov-part="cell"
      data-ov-tone={cell.tone}
      data-ov-step={cell.tone === undefined ? stepOf(cell.value, low, high) : undefined}
    />
  );
  // The labels under the columns, in their own row after the last line of cells; the first column of labelled rows holds the names.
  const lines =
    rows === undefined ? Math.ceil(all.length / Math.max(1, columns ?? 1)) : rows.length;
  const offset = rows === undefined ? 1 : 2;
  const tickRow =
    width === undefined || ticks === undefined
      ? null
      : ticks.map((tick) => (
          <span
            key={tick.at}
            className={styles.tick}
            style={{ '--_row': lines + 1, '--_at': tick.at + offset }}
            data-ov-part="tick"
          >
            {tick.label}
          </span>
        ));

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role="img"
      aria-label={name}
      data-ov-part="heatmap"
      data-ov-hue={hue}
      data-ov-size={size}
    >
      {rows === undefined ? (
        <div
          className={styles.cells}
          data-ov-part="cells"
          data-ov-columns={columns === undefined ? undefined : true}
          style={{ '--_columns': columns ?? 1 }}
        >
          {all.map(cellOf)}
          {tickRow}
        </div>
      ) : (
        <div className={styles.grid} data-ov-part="grid" style={{ '--_columns': width ?? 1 }}>
          {rows.map((row) => (
            <Fragment key={row.id ?? row.label}>
              <span className={styles.rowLabel} data-ov-part="row-label">
                {row.label}
              </span>
              {row.cells.map(cellOf)}
            </Fragment>
          ))}
          {tickRow}
        </div>
      )}
      {legend && valued ? (
        <div className={styles.ramp} data-ov-part="ramp">
          <span>{format(low)}</span>
          {RAMP.map((step) => (
            <span key={step} className={styles.swatch} data-ov-step={step} />
          ))}
          <span>{format(high)}</span>
        </div>
      ) : null}
    </div>
  );
}
