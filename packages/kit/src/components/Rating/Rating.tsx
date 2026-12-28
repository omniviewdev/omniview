import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import styles from './Rating.module.css';

export type RatingProps = {
  /** Score on a five-star scale. Missing or invalid scores, including zero, render nothing. */
  readonly value: number | null | undefined;
} & (
  | {
      /** `compact` is one outlined star and a score, `header` uses a filled star, `summary` shows the score before all five stars. */
      readonly variant?: 'compact' | 'header' | 'summary' | undefined;
      /** Total number of ratings, when known. Only positive whole counts are shown. */
      readonly count?: number | null | undefined;
    }
  | {
      /** Five stars without visible numbers, for an individual rating. */
      readonly variant: 'stars';
      readonly count?: never;
    }
) &
  DataAttributes;

const STARS = [1, 2, 3, 4, 5] as const;
const NUMBER = new Intl.NumberFormat('en-US');

function compactCount(count: number): string {
  if (count < 1_000) {
    return String(count);
  }

  const millions = count >= 1_000_000;
  const scaled = count / (millions ? 1_000_000 : 1_000);
  return `${scaled.toFixed(1).replace(/\.0$/, '')}${millions ? 'M' : 'k'}`;
}

/**
 * A read-only rating with decorative stars and one accessible name for the score and any supplied count.
 * @category Chips & badges
 * @icon star-filled
 */
export function Rating({ value, count, variant = 'compact', ...rest }: RatingProps) {
  if (typeof value !== 'number' || !(value >= 1 && value <= STARS.length)) {
    return null;
  }

  const score = value.toFixed(1);
  const spokenScore = score.endsWith('.0') ? score.slice(0, -2) : score;
  const hasCount = typeof count === 'number' && Number.isSafeInteger(count) && count > 0;
  const tally = hasCount
    ? `${NUMBER.format(count)} ${count === 1 ? 'rating' : 'ratings'}`
    : undefined;
  const label = `${spokenScore} out of ${STARS.length} stars${tally === undefined ? '' : `, ${tally}`}`;
  const summary = variant === 'summary';
  const starsOnly = variant === 'stars';
  const filled = summary || starsOnly ? Math.round(value) : undefined;
  return (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-variant={variant}
      role="img"
      aria-label={label}
    >
      {summary ? <span className={styles.summaryScore}>{score}</span> : null}
      {filled !== undefined ? (
        <span className={styles.stars}>
          {STARS.map((star) => (
            <Icon key={star} name={star <= filled ? 'star-filled' : 'star'} />
          ))}
        </span>
      ) : (
        <Icon name={variant === 'header' ? 'star-filled' : 'star'} />
      )}
      {!summary && !starsOnly ? score : null}
      {hasCount ? (
        <span className={styles.count}>{summary ? tally : `(${compactCount(count)})`}</span>
      ) : null}
    </span>
  );
}
