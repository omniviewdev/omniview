import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon, type IconName } from '../Icon';
import type { StatusRole } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import styles from './StepStrip.module.css';

export type Step = {
  /** The small name of the step ("pre-upgrade"). It is the step's key, so it differs from the others'. */
  readonly name: string;
  /** How many the step is about: the number that is set large. */
  readonly count: number;
  /** Of how many, when `count` is a part ("1 of 6"). */
  readonly of?: number | undefined;
  /** What became of them ("passed", "failed", "not run"). */
  readonly word: string;
  /** Paints the glyph and draws the role's own, so a failed step differs in shape too. `error` paints the count and word; `stopped` quiets them. */
  readonly role?: StatusRole | undefined;
  /** A glyph in place of the role's, for a step that has no verdict ("changed": a pencil). */
  readonly icon?: IconName | undefined;
};

export type StepStripProps = {
  /** The accessible name of the list ("Upgrade steps"). */
  readonly label: string;
  /** In the order they ran, one to six. */
  readonly steps: readonly Step[];
} & DataAttributes;

/**
 * Steps in the order they ran, each a glyph, a count, a word and a small name, with a chevron between. A step never breaks in two: the
 * strip wraps between steps and no label wraps. A failed step has its own glyph, word and colour, so it is not told by colour alone.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Status & feedback
 * @icon route
 */
export function StepStrip({ label, steps, ...rest }: StepStripProps) {
  return (
    <ol {...dataAttributes(rest)} className={styles.root} aria-label={label}>
      {steps.map(({ name, count, of, word, role, icon }, index) => (
        <li key={name} className={styles.item}>
          <span className={styles.step} data-ov-step-role={role}>
            <span className={statusPaintClass(styles.glyph, role)} data-ov-role={role}>
              {icon === undefined ? (
                role === undefined ? null : (
                  <StatusGlyph role={role} />
                )
              ) : (
                <Icon name={icon} />
              )}
            </span>
            <span className={styles.value} data-ov-clip="">
              <b className={styles.count}>{count}</b> {of === undefined ? null : `of ${of} `}
              {word}
            </span>
            <span className={styles.name} data-ov-clip="">
              {name}
            </span>
          </span>
          {index === steps.length - 1 ? null : (
            <span className={styles.next}>
              <Icon name="chevron-right" />
            </span>
          )}
        </li>
      ))}
    </ol>
  );
}
