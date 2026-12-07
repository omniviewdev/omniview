import { ChangeDensity, CoverageTrack, TimeStrip, TimeTicks } from '@omniviewdev/kit';
import { ALL, BANDS, NOW_INSTANT, ZONE, densityOf } from './scenario';
import styles from './TimeAxis.examples.module.css';

/**
 * The surface the time parts draw on: a strip of a range that carries layers, which share its scale. This one has all three: the coverage
 * band, the change bars and the ticks, with a label so that it is a picture for a screen reader.
 */
export const AllLayers = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Coverage and changes, Nov 20 to Dec 7">
      <CoverageTrack bands={BANDS} timeZone={ZONE} />
      <ChangeDensity buckets={densityOf(ALL, 240)} bucketMinutes={240} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** The strip is not only for a time to choose: with only the bars and the ticks it is a picture of when things happened. */
export const ActivityOnly = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} size="compact" label="Activity, Nov 20 to Dec 7">
      <ChangeDensity buckets={densityOf(ALL, 240)} bucketMinutes={240} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);
