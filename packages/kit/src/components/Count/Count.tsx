import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './Count.module.css';

export type CountProps = {
  /** How many. Zero is a count and is printed as 0. */
  readonly value: number;
  /** The number is a floor, as when a list was cut: a plus follows it (`250+`). */
  readonly atLeast?: boolean | undefined;
} & DataAttributes;

/** Thousands are grouped with a comma, as the footers of a collection group theirs: the figures are tabular and read the same in every locale of the window. */
const NUMBER = new Intl.NumberFormat('en-US');

/** The text of a count, as the box draws it and as a description says it. Kit-internal (not exported from the package): the parts that name a count in words use it, so that they say what the box shows. */
export function countText(value: number, atLeast = false): string {
  return `${NUMBER.format(value)}${atLeast ? '+' : ''}`;
}

/**
 * A number in a small box, the one way the kit draws how many: after a tab's label, in a filter, in a heading, in a menu or a list of choices. It is the same box everywhere (a little less than a line of
 * text high, square for one figure, a quiet overlay with a subtle edge, the figures of a table), so that a count is known at a glance and no part draws its own. It sits after the words it counts and is
 * centred on their line, so the words and the figures share one baseline; the words before it keep the space that separates them, so that the whole reads "Containers 3". It holds the number and
 * nothing else: what is counted is the words before it. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Chips & badges
 * @icon square
 */
export function Count({ value, atLeast, ...rest }: CountProps) {
  return (
    <span {...dataAttributes(rest)} className={styles.root} data-ov-part="count-box">
      {countText(value, atLeast === true)}
    </span>
  );
}
