import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon, type IconName } from '../Icon';
import { tip } from '../TooltipHost';
import styles from './KindLabel.module.css';

export type KindLabelProps = {
  /** The compact word for the kind ("Dir", "Pipe"). It is the text a person reads and a screen reader announces, so it says the kind by itself. */
  readonly children: string;
  /** The kind's glyph, from the registry. */
  readonly icon: IconName;
  /**
   * The whole name, when the word is short for it ("Directory"): the tip. A tip repeats what the label says and never carries a fact alone. Without it a word that is cut by a narrow cell is shown whole
   * while it is cut, as the name of a `MiddleEllipsis` is.
   */
  readonly name?: string | undefined;
} & DataAttributes;

/**
 * The kind of a thing in a cell or a line: a small glyph and one compact word, as the Files tab of a process draws "File", "Dir" and "Pipe". Use it for the kind of each row of a column, where the glyph helps the eye find
 * the row; use `FacetLabel` for the name of a field or a choice in running text (a filter, its values), which is not a kind of a thing. The glyph is decorative and takes the icon role; the word is muted, so the name of the
 * row leads, and keeps the line's type; it never wraps (it gives way with an ellipsis). It is a box as tall as a line of text, so it never makes a table row taller. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Chips & badges
 * @icon whole-word
 */
export function KindLabel({ children, icon, name, ...rest }: KindLabelProps) {
  return (
    <span
      {...dataAttributes(rest)}
      {...dataAttributes(tip(name))}
      className={styles.root}
      data-ov-part="kind-label"
    >
      <Icon name={icon} size={12} />
      <span className={styles.word} data-ov-clip={name === undefined ? '' : undefined}>
        {children}
      </span>
    </span>
  );
}
