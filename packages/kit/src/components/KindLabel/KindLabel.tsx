import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon, type IconName } from '../Icon';
import { tip } from '../TooltipHost';
import styles from './KindLabel.module.css';

export type KindLabelProps = {
  /** The compact word for the kind ("Dir", "Pipe"). It is the text a person reads and a screen reader announces, so it says the kind by itself. */
  readonly children: string;
  /** The kind's glyph, from the registry. */
  readonly icon: IconName;
  /** The whole name, when the word is short for it ("Directory"): the tip. A tip repeats what the label says and never carries a fact alone. */
  readonly name?: string | undefined;
} & DataAttributes;

/**
 * The kind of a thing in a cell or a line: a small glyph and one compact word, as the Files tab of a process draws "File", "Dir" and "Pipe". The glyph is decorative and
 * takes the icon role; the word keeps the line's type and never wraps (it gives way with an ellipsis). It is a box as tall as a line of text, so it never makes a table row
 * taller. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function KindLabel({ children, icon, name, ...rest }: KindLabelProps) {
  return (
    <span {...dataAttributes(rest)} {...dataAttributes(tip(name))} className={styles.root} data-ov-part="kind-label">
      <Icon name={icon} size={12} />
      <span className={styles.word}>{children}</span>
    </span>
  );
}
