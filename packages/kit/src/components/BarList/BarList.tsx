import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { Link, type LinkTarget } from '../Link';
import { tip } from '../TooltipHost';
import styles from './BarList.module.css';

export type BarListRow = {
  /** Names the row among the others, stably: what React keeps it by. Default: the label. */
  readonly id?: string | undefined;
  /** What the row measures ("app-private-1a", "tcp/22"): one line, cut at its end with its whole text as the tip. */
  readonly label: string;
  /** The amount, in the unit of the scale (`max`). */
  readonly value: number;
  /** The amount in the caller's words and unit ("84%", "6.1 TB"), at the end of the row. Default: the amount, grouped by thousands. */
  readonly valueText?: string | undefined;
  /** The fill of the bar: a state tone (a level of use) or a data hue (a series). Default: the accent. */
  readonly tone?: ChipTone | DataColor | undefined;
  /** The row is a link to a destination in the host (it needs a `LinkProvider`): its label, bar and figure are one control and one Tab stop. */
  readonly to?: LinkTarget | undefined;
};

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

/**
 * Labelled horizontal bars on one scale (the mock's `H.hbars`): each row is a label, a track of 8 px with the row's amount as a share of `max`, and the figure
 * at the end, in 12/16. The rows share their columns: the labels are as wide as the longest of them (40 % of the list at most), the figures as wide as the
 * longest figure, so every track starts and ends at one place. The bar draws the figure and says nothing more: a row is read as its label and its figure, and
 * the track is hidden from assistive technology. An amount that is not a number is an empty track; one beyond `max` fills the track. A row with `to` is a link.
 * A native list named by `label`; no row draws nothing. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function BarList({ label, rows, max, mono = false, ...rest }: BarListProps) {
  if (rows.length === 0) {
    return null;
  }

  const scale = max ?? Math.max(0, ...rows.map((row) => (Number.isFinite(row.value) ? row.value : 0)));
  return (
    <ul {...dataAttributes(rest)} className={styles.root} role="list" aria-label={label} data-ov-part="bar-list" data-ov-mono={mono ? 'true' : undefined}>
      {rows.map((row) => {
        const share = scale > 0 && Number.isFinite(scale) && Number.isFinite(row.value) ? (Math.min(scale, Math.max(0, row.value)) / scale) * 100 : 0;
        const figure = row.valueText ?? NUMBER.format(row.value);
        const cells = (
          <>
            <span {...dataAttributes(tip(row.label))} className={styles.label} data-ov-part="label">
              {row.label}
            </span>
            <span className={styles.track} aria-hidden="true" data-ov-part="track">
              <span className={styles.fill} data-ov-part="fill" data-ov-tone={row.tone} style={{ '--_size': Math.round(share * 1000) / 1000 }} />
            </span>
            <span className={styles.value} data-ov-part="value">
              {figure}
            </span>
          </>
        );
        return (
          <li key={row.id ?? row.label} className={styles.row} data-ov-part="bar-list-row">
            {row.to === undefined ? cells : (
              // The cells are separate boxes, so the link is named in words with the space between them that its text has not.
              <Link to={row.to} label={`${row.label} ${figure}`} data-ov-action="link">
                {cells}
              </Link>
            )}
          </li>
        );
      })}
    </ul>
  );
}
