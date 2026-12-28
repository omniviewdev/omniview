import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import styles from './LevelMeter.module.css';

export type LevelMeterProps = {
  /** What is measured ("Hardening"): the meter's accessible name. */
  readonly label: string;
  /** How many pips are filled, from 0 to `max`. A fraction is rounded to a whole pip; a level outside the scale stays on it. */
  readonly level: number;
  /** The steps of the scale, one pip each: a whole number from 1 to 10 (a short scale; a fraction is cut off, and a scale longer than ten has ten). */
  readonly max: number;
  /** The level in words ("Baseline"), drawn after the pips and read as the meter's value text. The pips are never the only cue: this is the level. */
  readonly caption: string;
  /** The state or the data hue of the filled pips, blue by default. */
  readonly tone?: ChipTone | DataColor | undefined;
} & DataAttributes;

const MOST_PIPS = 10;

/** The pips of the scale: a whole number from one to ten. A value that is no number is a scale of one. */
const stepsOf = (max: number) =>
  Number.isNaN(max) ? 1 : Math.min(MOST_PIPS, Math.max(1, Math.floor(max)));

/** The pips that are filled: a whole number from none to all. A value that is no number is none. */
const filledOf = (level: number, steps: number) =>
  Number.isNaN(level) ? 0 : Math.min(steps, Math.max(0, Math.round(level)));

/**
 * A level on a short scale: pips in a row, the first `level` of them filled, and the level in words after them (password strength, effort, risk; a security profile). It is a meter named by its label, whose value text is the caption and
 * the position on the scale ("Baseline, 2 of 3"); the pips are drawn for the eye and the caption is what says the level, so a colour is never the only cue. It is as wide as its pips and its words, and sits in a line of text or a table cell.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 */
export function LevelMeter({ label, level, max, caption, tone, ...rest }: LevelMeterProps) {
  const steps = stepsOf(max);
  const filled = filledOf(level, steps);
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      role="meter"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={steps}
      aria-valuenow={filled}
      aria-valuetext={`${caption}, ${String(filled)} of ${String(steps)}`}
      data-ov-part="level-meter"
      data-ov-tone={tone}
    >
      <span className={styles.pips} aria-hidden="true">
        {Array.from({ length: steps }, (_, index) => (
          <span
            key={index}
            className={styles.pip}
            data-ov-part="pip"
            data-ov-filled={index < filled ? 'true' : undefined}
          />
        ))}
      </span>
      <span className={styles.caption} data-ov-part="caption">
        {caption}
      </span>
    </span>
  );
}
