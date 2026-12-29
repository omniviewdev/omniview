import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './HandleLabel.module.css';

/** `neutral` is a pill like a popup; `a` and `b` are the two handles of a comparison, filled so that they cannot be mistaken for one another. */
export type HandleLabelTone = 'neutral' | 'a' | 'b';

export type HandleLabelProps = {
  /** The time the handle stands at, as the caller words it: `Dec 2, 14:20:07`. */
  readonly children: string;
  /** A letter before the time, for one handle of a pair: `A` or `B`. Decoration: the time is the content. */
  readonly marker?: string | undefined;
  readonly tone?: HandleLabelTone | undefined;
  /** A short note after the time, in the quiet colour: `release to read`. */
  readonly note?: string | undefined;
} & DataAttributes;

/**
 * The value label of a handle: a small pill that says the time under it, with the letter of the handle and a note when it has them. It is
 * placed over its handle by whoever draws the handle; this part is only the pill. Props are closed: no `className`, no `style`; `data-*`
 * passes through.
 */
export function HandleLabel({
  children,
  marker,
  tone = 'neutral',
  note,
  ...rest
}: HandleLabelProps) {
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-area="floating"
      data-ov-part="handle-label"
      data-ov-tone={tone}
    >
      {marker === undefined ? null : (
        <span className={styles.marker} aria-hidden="true">
          {marker}
        </span>
      )}
      {children}
      {note === undefined ? null : <span className={styles.note}>{`(${note})`}</span>}
    </span>
  );
}
