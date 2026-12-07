import { CoverageTrack, TimeStrip, TimeTicks } from '@omniviewdev/kit';
import { ALL, BANDS, NOW_INSTANT, PARTLY_BANDS, ZONE } from './scenario';
import styles from './TimeAxis.examples.module.css';

/** Observed is solid, a gap is a dashed outline, the time before history starts is hatched, and where it ends a dashed line crosses the strip. Rest the pointer on a band for its tip. */
export const Bands = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Coverage, Nov 20 to Dec 7">
      <CoverageTrack bands={BANDS} timeZone={ZONE} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** Time observed in part is hatched over the observed fill. */
export const PartlyObserved = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Coverage, with a stretch observed in part">
      <CoverageTrack bands={PARTLY_BANDS} timeZone={ZONE} />
      <TimeTicks timeZone={ZONE} />
    </TimeStrip>
  </div>
);

/** The coverage could not be read: the track says so and is not drawn as observed. */
export const Unknown = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Coverage could not be read">
      <CoverageTrack bands={undefined} />
    </TimeStrip>
  </div>
);

/** The coverage is being read. */
export const Loading = () => (
  <div className={styles.stage}>
    <TimeStrip range={ALL} now={NOW_INSTANT} label="Coverage is being read">
      <CoverageTrack bands={undefined} loading />
    </TimeStrip>
  </div>
);
