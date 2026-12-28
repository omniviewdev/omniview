import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Text } from '../Text';
import styles from './Readout.module.css';

/** The slots of the closed set, by the longest value each holds: short is six characters ("12.4%"), medium nine ("196 MiB") and long twelve ("1,204.5 MiB"). */
export type ReadoutWidth = 'short' | 'medium' | 'long';

export type ReadoutProps = {
  /** The value with its unit ("12%", "196 MiB", "54 /s"): one line of text. */
  readonly children: string;
  /** The slot it is set in: short (default), medium or long. A value longer than its slot widens it and is never cut. */
  readonly width?: ReadoutWidth | undefined;
} & DataAttributes;

/**
 * A number in a slot of fixed width, for a column of values or a row of lines: its figures are tabular and it ends at the end edge of its slot, so the values of a column line up by their last digit whatever their length, and
 * what follows each of them starts at the same place. The text is the body type of `Text`. Put it before the Sparkline it belongs to, so the number is read first. It is not interactive. Props are closed: no `className`, no
 * `style`; `data-*` passes through.
 * @category Text
 * @icon list-ordered
 */
export function Readout({ children, width = 'short', ...rest }: ReadoutProps) {
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="readout"
      data-ov-width={width}
    >
      <Text>{children}</Text>
    </span>
  );
}
