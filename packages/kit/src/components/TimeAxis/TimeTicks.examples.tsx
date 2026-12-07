import { TimeStrip, TimeTicks } from '@omniviewdev/kit';
import { ALL, NOW_INSTANT, ZONE, local, presetOf } from './scenario';
import styles from './TimeAxis.examples.module.css';

/** A fortnight: one tick and one label for each day, with its weekday; the first of a month names the month, and weekends are set quieter. */
export const Days = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Days, Nov 20 to Dec 7">
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** A day: the labels are hours, and the date stands where the day begins. */
export const Hours = () => (
  <div className={styles.stage}>
    <TimeStrip range={presetOf('24h').range} now={NOW_INSTANT} label="Hours, the last day">
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** A year: the labels are months, and the year stands where it begins. */
export const Months = () => (
  <div className={styles.stage}>
    <TimeStrip range={{ from: local(1, 1), to: local(12, 31) }} label="Months of 2026">
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** The compact strip shortens its labels. */
export const CompactDays = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} size="compact" label="Days, compact">
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** The same days on the UTC clock: a day begins at UTC midnight. */
export const InUtc = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Days, UTC">
      <TimeTicks zone="utc" />
    </TimeStrip>
  </div>
);
