import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import hidden from '../../shared/visuallyHidden.module.css';
import { Icon } from '../Icon';
import styles from './ValueChange.module.css';

export type ValueChangeProps = {
  /** The value before ("0.36.0"). Absent, blank or the same as `to`: nothing moved, and only `to` is drawn. */
  readonly from?: string | undefined;
  /** The value after ("0.37.0"). */
  readonly to: string;
  /** The values are compared letter by letter (a hash): the code face. */
  readonly code?: boolean | undefined;
  /** @deprecated Since 0.39 nothing is drawn for it: a name, a number, an address and a version are text. Say `code` for a command, an expression or a hash. */
  readonly mono?: boolean | undefined;
} & DataAttributes;

/**
 * One value that becomes another, on one line: the old one muted, an arrow, the new one in the text colour of the context ("0.36.0 → 0.37.0"). Use it for a version in an update, a revision in a rollback or a setting in a
 * review, in place of an arrow typed into a sentence. It takes the size and the line of the words around it, so it stands in a heading, a row, a chip's neighbour or a cell without making any of them taller. A screen reader
 * reads "0.36.0 to 0.37.0"; the arrow is decoration. The old value gives way first, with an ellipsis. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Chips & badges
 * @icon arrow-right
 */
export function ValueChange({ from, to, code = false, ...rest }: ValueChangeProps) {
  const moved = from !== undefined && from.trim() !== '' && from !== to;
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="value-change"
      data-ov-code={code ? 'true' : undefined}
    >
      {moved ? (
        <>
          <span className={styles.from} data-ov-part="from" data-ov-clip="">
            {from}
          </span>
          <span className={hidden.root}>{' to '}</span>
          <Icon name="arrow-right" size={12} />
        </>
      ) : null}
      <span className={styles.to} data-ov-part="to" data-ov-clip="">
        {to}
      </span>
    </span>
  );
}
