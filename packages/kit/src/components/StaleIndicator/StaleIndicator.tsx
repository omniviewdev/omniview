import { useEffect, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import styles from './StaleIndicator.module.css';

/**
 * How long what a page shows must stay out of date before the page says so. A page changing (another page of the same list, a Refresh, a resynchronisation after a reconnect) is out of date for a moment on its way to being current,
 * and an indicator that appeared with each of those would flash. Ten seconds is longer than such a change takes (a list of a thousand objects was read again in about four seconds on a busy machine) and shorter than the 30 s a page
 * waits for a Refresh: past it the person is looking at rows that are not catching up, and is told.
 */
export const STALE_GRACE_MS = 10_000;

export type StaleIndicatorProps = {
  /** What it says, as its accessible name and as its tip: what may be out of date and what to do about it ("Items may be out of date. Showing the last results received. Refresh to update."). It is never drawn. */
  readonly label: string;
  /** How long it must stay mounted before it appears, in milliseconds: `STALE_GRACE_MS` when absent. `0` draws it at once, for a caller that already knows how long the data has been out of date. */
  readonly graceMs?: number | undefined;
} & DataAttributes;

/**
 * The mark that what a page shows may be out of date: the warning glyph alone (design 13 SR1: stale is the `attention` role), named and explained by its label, which the window's tooltip shows. It is not a command and draws no
 * text. It appears once it has stayed mounted for `graceMs` and disappears with the element, so a caller draws it for as long as the data is out of date and nothing more; a data change that is over before the grace is never seen.
 * The page's rows are never replaced by it. It is a Tab stop so that a keyboard can show its tip. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function StaleIndicator({ label, graceMs = STALE_GRACE_MS, ...rest }: StaleIndicatorProps) {
  if (label.trim() === '') {
    throw new TypeError('StaleIndicator needs a label: a glyph with no name tells no one anything');
  }

  const [elapsed, setElapsed] = useState(graceMs <= 0);
  useEffect(() => {
    if (elapsed) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setElapsed(true);
    }, graceMs);
    return () => {
      clearTimeout(timer);
    };
  }, [elapsed, graceMs]);

  if (!elapsed) {
    return null;
  }

  return (
    <span {...dataAttributes(rest)} className={styles.root} role="img" aria-label={label} data-ov-tip={label} tabIndex={0}>
      <Icon name="status-warning" />
    </span>
  );
}
