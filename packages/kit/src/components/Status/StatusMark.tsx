import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { StatusRole } from './roles';
import { StatusGlyph, statusPaintClass } from './StatusGlyph';
import styles from './StatusMark.module.css';

export type StatusMarkProps = { readonly role: StatusRole } & DataAttributes;

/**
 * The glyph of a state without its word, 16 px and never shrunk, for a control too narrow for a `Status`. It is hidden from assistive technology and has no tip: the control around it says the word in its own name and tip.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Status & feedback
 * @icon circle-alert
 */
export function StatusMark({ role, ...rest }: StatusMarkProps) {
  return (
    <span
      {...dataAttributes(rest)}
      className={statusPaintClass(styles.root, role)}
      data-ov-role={role}
    >
      <StatusGlyph role={role} motion="auto" />
    </span>
  );
}
