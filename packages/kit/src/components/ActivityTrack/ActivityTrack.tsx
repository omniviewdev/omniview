import type { ReactElement } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { tip } from '../TooltipHost';
import styles from './ActivityTrack.module.css';

/** One part of the work: `good` is finished well, `near` under way, `bad` failed and `old` what counts for none of them (stopped, replaced). */
export type ActivityTrackPart = {
  readonly role: 'good' | 'near' | 'bad' | 'old';
  readonly count: number;
  /** What the count is, in the caller's word ("done", "failed"). */
  readonly label: string;
};

export type ActivityTrackProps = {
  /** The accessible name of the work. The track does not draw it. */
  readonly label: string;
  /** How many there are in all. Absent: nobody knows, and the track is hatched. */
  readonly total?: number | undefined;
  /** What became of them. The parts are drawn in the order good, near, bad, old; the rest of the total is empty. */
  readonly parts: readonly ActivityTrackPart[];
  /** The value in the caller's words ("2 of 5 files"). Default: each count with its label. */
  readonly valueText?: string | undefined;
  /** The counts are what was last seen: the finished part has no accent. */
  readonly still?: boolean | undefined;
} & DataAttributes;

const ORDER = ['good', 'near', 'bad', 'old'] as const;

/** Up to this many are drawn one by one; more, by their share. */
const PIECES = 16;

/**
 * How far a piece of work is, as a 6 px bar of its parts: finished, under way, failed and set aside. A small whole number is drawn piece by piece, a larger one by share. Nothing in it moves by itself: it changes when a count does.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Status & feedback
 * @icon activity
 */
export function ActivityTrack({
  label,
  total,
  parts,
  valueText,
  still,
  ...rest
}: ActivityTrackProps): ReactElement {
  const known = total !== undefined && total > 0;
  const shown = ORDER.flatMap((role) =>
    parts.filter((part) => part.role === role && part.count > 0),
  );
  const words = valueText ?? shown.map((part) => `${String(part.count)} ${part.label}`).join(', ');
  const left = known ? Math.max(0, total - shown.reduce((sum, part) => sum + part.count, 0)) : 0;
  const pieces =
    known &&
    total <= PIECES &&
    Number.isInteger(left) &&
    shown.every((part) => Number.isInteger(part.count));
  const drawn = known ? [...shown, { role: undefined, count: left }] : [];
  return (
    <div
      {...dataAttributes({ ...rest, ...tip(words === '' ? undefined : words) })}
      className={styles.root}
      role="progressbar"
      aria-label={label}
      aria-valuemin={known ? 0 : undefined}
      aria-valuemax={known ? total : undefined}
      aria-valuenow={
        known
          ? Math.min(
              total,
              shown.reduce((sum, part) => sum + (part.role === 'good' ? part.count : 0), 0),
            )
          : undefined
      }
      aria-valuetext={words === '' ? undefined : words}
      data-ov-part="activity-track"
      data-ov-pieces={pieces ? 'true' : undefined}
      data-ov-unknown={known ? undefined : 'true'}
      data-ov-still={still === true ? 'true' : undefined}
    >
      {drawn.flatMap(({ role, count }, part) =>
        Array.from({ length: pieces ? count : 1 }, (_, index) => (
          <span
            key={`${String(part)}-${String(index)}`}
            className={styles.part}
            data-ov-role={role}
            style={{ '--_share': pieces ? 1 : count }}
          />
        )),
      )}
    </div>
  );
}
