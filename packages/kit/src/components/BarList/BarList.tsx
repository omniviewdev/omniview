import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { Link, type LinkTarget } from '../Link';
import { tip } from '../TooltipHost';
import styles from './BarList.module.css';

/** A part of a row's amount ("Errors"): the bar of a row with parts is its parts one after the other, each as long as its amount on the scale. */
export type BarListPart = {
  /** The amount, in the unit of the scale. A part of zero or less has no segment. */
  readonly value: number;
  /** What the part is: its tip, and its words in the name of the row's bar. */
  readonly label: string;
  /** The fill of its segment: parts are told apart by it, and by their words. */
  readonly tone: ChipTone | DataColor;
  /** The amount in the caller's words. Default: the amount, grouped by thousands. */
  readonly valueText?: string | undefined;
};

export type BarListRow = {
  /** Names the row among the others, stably: what React keeps it by. Default: the label. */
  readonly id?: string | undefined;
  /** What the row measures ("app-private-1a", "tcp/22"): one line, cut at its end with its whole text as the tip. */
  readonly label: string;
  /** The amount in the caller's words and unit ("84%", "6.1 TB", "2 · 3"), at the end of the row. Default: the amount (the total of the parts), grouped by thousands. */
  readonly valueText?: string | undefined;
  /** The row is a link to a destination in the host (it needs a `LinkProvider`): its label, bar and figure are one control and one Tab stop. */
  readonly to?: LinkTarget | undefined;
} & (
  | {
      /** The amount, in the unit of the scale (`max`). */
      readonly value: number;
      /** The fill of the bar: a state tone (a level of use) or a data hue (a series). Default: the accent. */
      readonly tone?: ChipTone | DataColor | undefined;
      readonly parts?: undefined;
    }
  | {
      /** The parts of the row's amount, drawn one after the other in their tones (errors, then warnings). The row's amount is their total; its bar is an image named by each part's words and figure. */
      readonly parts: readonly BarListPart[];
      readonly value?: undefined;
      readonly tone?: undefined;
    }
);

export type BarListProps = {
  /** Names the list ("Address pressure"). */
  readonly label: string;
  /** The rows, in the order given: sort them as the list reads (the largest first, for a top list). */
  readonly rows: readonly BarListRow[];
  /** The value of a full track: a row at or above it fills the track. Default: the largest value, so that the longest bar fills it. Lists that are compared pass the same. */
  readonly max?: number | undefined;
  /** The labels are identifiers (a name, an address, a port): the code face. */
  readonly mono?: boolean | undefined;
} & DataAttributes;

/** Thousands are grouped with a comma, as the kit's counts are, the same in every locale of the window. */
const NUMBER = new Intl.NumberFormat('en-US');

const counted = (value: number) => (Number.isFinite(value) && value > 0 ? value : 0);
const amountOf = (row: BarListRow) =>
  row.parts === undefined
    ? row.value
    : row.parts.reduce((sum, part) => sum + counted(part.value), 0);
const round = (value: number) => Math.round(value * 1000) / 1000;

/** The segments of a row in parts: where each starts and how long it is, in percent of the track, with its words. */
function segmentsOf(parts: readonly BarListPart[], percentOf: (value: number) => number) {
  const segments: Array<{
    readonly tone: BarListPart['tone'];
    readonly words: string;
    readonly start: number;
    readonly size: number;
  }> = [];
  let travelled = 0;
  for (const part of parts) {
    const start = percentOf(travelled);
    travelled += counted(part.value);
    segments.push({
      tone: part.tone,
      words: `${part.label} ${part.valueText ?? NUMBER.format(part.value)}`,
      start: round(start),
      size: round(percentOf(travelled) - start),
    });
  }

  return segments;
}

/**
 * Labelled horizontal bars on one scale (the mock's `H.hbars`): each row is a label, a track of 8 px with the row's amount as a share of `max`, and the figure
 * at the end, in 12/16. The rows share their columns: the labels are as wide as the longest of them (40 % of the list at most), the figures as wide as the
 * longest figure, so every track starts and ends at one place. The bar draws the figure and says nothing more: a row is read as its label and its figure, and
 * the track is hidden from assistive technology. A row in parts draws them one after the other, and its track is an image named by each part's words and figure.
 * An amount that is not a number is an empty track; one beyond `max` fills the track. A row with `to` is a link.
 * A native list named by `label`; no row draws nothing. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon arrow-up-wide-narrow
 */
export function BarList({ label, rows, max, mono = false, ...rest }: BarListProps) {
  if (rows.length === 0) {
    return null;
  }

  const scale =
    max ??
    Math.max(
      0,
      ...rows.map((row) => {
        const amount = amountOf(row);
        return Number.isFinite(amount) ? amount : 0;
      }),
    );
  const percentOf = (value: number) =>
    scale > 0 && Number.isFinite(scale) && Number.isFinite(value)
      ? (Math.min(scale, Math.max(0, value)) / scale) * 100
      : 0;
  return (
    <ul
      {...dataAttributes(rest)}
      className={styles.root}
      role="list"
      aria-label={label}
      data-ov-part="bar-list"
      data-ov-mono={mono ? 'true' : undefined}
    >
      {rows.map((row) => {
        const figure = row.valueText ?? NUMBER.format(amountOf(row));
        const segments = row.parts === undefined ? undefined : segmentsOf(row.parts, percentOf);
        // A row in parts is named by its parts; one whose parts are none, by its figure, so the bar and the link are never nameless.
        const described = segments?.map((segment) => segment.words).join(', ');
        const words = described === '' ? figure : described;
        const cells = (
          <>
            <span {...dataAttributes(tip(row.label))} className={styles.label} data-ov-part="label">
              {row.label}
            </span>
            {segments === undefined ? (
              <span className={styles.track} aria-hidden="true" data-ov-part="track">
                <span
                  className={styles.fill}
                  data-ov-part="fill"
                  data-ov-tone={row.tone}
                  style={{ '--_size': round(percentOf(row.value ?? 0)) }}
                />
              </span>
            ) : (
              <span className={styles.track} role="img" aria-label={words} data-ov-part="track">
                {segments
                  .filter((segment) => segment.size > 0)
                  .map((segment, index) => (
                    <span
                      key={index}
                      {...dataAttributes(tip(segment.words))}
                      className={styles.fill}
                      data-ov-part="fill"
                      data-ov-tone={segment.tone}
                      style={{ '--_start': segment.start, '--_size': segment.size }}
                    />
                  ))}
              </span>
            )}
            <span className={styles.value} data-ov-part="value">
              {figure}
            </span>
          </>
        );
        return (
          <li key={row.id ?? row.label} className={styles.row} data-ov-part="bar-list-row">
            {row.to === undefined ? (
              cells
            ) : (
              // The cells are separate boxes, so the link is named in words with the space between them that its text has not.
              <Link to={row.to} label={`${row.label} ${words ?? figure}`} data-ov-action="link">
                {cells}
              </Link>
            )}
          </li>
        );
      })}
    </ul>
  );
}
