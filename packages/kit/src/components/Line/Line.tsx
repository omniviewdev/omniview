import type { ReactNode } from 'react';
import type { SpacingStep } from '../../generated/tokenNames';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './Line.module.css';

/** The element of a line: `span` where only phrasing content may stand (in a button, a label, a line of text), `div` elsewhere, `li` as an item of a list. */
export type LineElement = 'span' | 'div' | 'li';

export type LineProps = {
  /** The element that renders. Default `span`. */
  readonly as?: LineElement | undefined;
  /** Space between the parts, one step of the closed spacing scale. Default none. */
  readonly gap?: SpacingStep | undefined;
  readonly children?: ReactNode;
} & DataAttributes;

/**
 * One line of parts side by side whose words are not all of one size: a title and the muted fragment after it, a stage and its state, a name
 * and its version. Every part that has words stands on one baseline, whatever the size of its words (a 12 px fragment beside 13 px words, a
 * `Status`, a `Chip`, a `Badge`); a glyph or a tile (a part hidden from assistive technology) is centred on the line. The line is one line of
 * the type it stands in high, and what it holds is centred in it, so a smaller text, which hangs lower on a shared baseline, never makes it
 * taller, and a part taller than the line (an 18 px chip) stands out of it evenly. Each part is as wide as it needs; when the room is short
 * the short parts keep theirs and a long one gives way (with its own ellipsis). Props are closed: no `className`, no `style`; `data-*`
 * passes through.
 * @category Layout
 * @icon minus
 */
export function Line({ as = 'span', gap, children, ...rest }: LineProps) {
  const Element = as;
  return (
    <Element {...dataAttributes(rest)} className={styles.root} data-ov-gap={gap}>
      {children}
    </Element>
  );
}
