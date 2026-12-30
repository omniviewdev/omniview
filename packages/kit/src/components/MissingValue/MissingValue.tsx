import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import styles from './MissingValue.module.css';

/**
 * Why there is no value, as four pictures a person tells apart: `none`, it was looked for and there is none (the dash); `unknown`, nobody knows (a question mark); `refused`, it is not told to this view (a lock); `forbidden`, the person has no access to it
 * (a barred circle).
 */
export type MissingValueState = 'none' | 'unknown' | 'refused' | 'forbidden';

/** Kit-internal (not exported from the package): a cell says the same words in its tip. */
export const NAMES: Readonly<Record<MissingValueState, string>> = {
  none: 'Not applicable',
  unknown: 'Not known',
  refused: 'Not shared',
  forbidden: 'No access',
};
const GLYPHS = { unknown: 'circle-help', refused: 'lock', forbidden: 'ban' } as const;

export type MissingValueProps = {
  /** What is missing, in words: the accessible name ("Not applicable", "No value"). The words are never drawn. */
  readonly name?: string | undefined;
  /** Why it is missing. It is part of the accessible name, so a keyboard or a screen reader reaches it without a hover. Where it is shown is the shared tip host's. */
  readonly reason?: string | undefined;
  /** `none` where there is no state. A copy of a row (`rowCells`) leaves out `none`, and says "Not known", "Not shared" or "No access" for the others: they are never an empty value. */
  readonly state?: MissingValueState | undefined;
} & DataAttributes;

/**
 * A value that is missing or does not apply: the muted dash of the design (13 D7, V7, SR2), never zero, an invented value or a phrase
 * such as Unknown, Not applicable or Not reported. It reads as an image named by what is missing and, when there is one, why. A value
 * that is not known, not shared with the view or not the person's to read is a muted glyph in the dash's place, so that it is never read as "there is none". Props
 * are closed: no `className`, no `style`; `data-*` passes through. It takes the type of the cell it sits in and never its height.
 * @category Text
 * @icon circle-dashed
 */
export function MissingValue({ name, reason, state = 'none', ...rest }: MissingValueProps) {
  const what = name === undefined || name.trim() === '' ? NAMES[state] : name;
  const why = reason?.trim();
  const said = why === undefined || why === '' ? what : `${what}: ${why}`;
  if (state === 'none') {
    return (
      <span {...dataAttributes(rest)} className={styles.root} role="img" aria-label={said}>
        —
      </span>
    );
  }

  return (
    <span
      {...dataAttributes(rest)}
      className={styles.glyph}
      role="img"
      aria-label={said}
      data-ov-words={NAMES[state]}
    >
      <Icon name={GLYPHS[state]} size={12} />
    </span>
  );
}
