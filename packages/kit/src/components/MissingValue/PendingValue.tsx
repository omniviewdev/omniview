import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import bars from '../../shared/placeholder.module.css';
import reveal from '../../shared/reveal.module.css';
import styles from './MissingValue.module.css';

export type PendingValueProps = {
  /** What is on its way, in words: the accessible name. "Loading" where there is none. */
  readonly name?: string | undefined;
} & DataAttributes;

/**
 * A value of a cell that is on its way: the kit's still placeholder bar, drawn after 250 ms so that a quick answer never flashes it. It takes the room of the line it stands in and no more, so the value that comes moves nothing.
 * It has no shimmer and no spinner: a table may hold hundreds. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Text
 * @icon circle-dashed
 */
export function PendingValue({ name, ...rest }: PendingValueProps) {
  return (
    // A copy of the row says that the value is not known: left out, it would read as "there is none".
    <span
      {...dataAttributes(rest)}
      className={`${styles.pending} ${reveal.reveal}`}
      role="img"
      aria-label={name === undefined || name.trim() === '' ? 'Loading' : name}
      data-ov-words="Not known"
    >
      <span className={bars.bar} data-ov-bar="" />
    </span>
  );
}
