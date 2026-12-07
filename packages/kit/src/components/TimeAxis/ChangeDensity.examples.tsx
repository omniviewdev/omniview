import { ChangeDensity, TimeStrip, TimeTicks } from '@omniviewdev/kit';
import { ALL, NOW_INSTANT, ZONE, densityOf } from './scenario';
import styles from './TimeAxis.examples.module.css';

/** One bar for each bucket of four hours; the height is the count. The hatched, hollow bars are changes found after a gap: the time they happened at is unknown. */
export const Bars = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Changes, Nov 20 to Dec 7">
      <ChangeDensity buckets={densityOf(ALL, 240)} bucketMinutes={240} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** Finer buckets are added up by the column they fall in once they are narrower than two pixels, so the drawing stays a few hundred bars. */
export const FineBuckets = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Changes, in buckets of five minutes">
      <ChangeDensity buckets={densityOf(ALL, 5)} bucketMinutes={5} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);
