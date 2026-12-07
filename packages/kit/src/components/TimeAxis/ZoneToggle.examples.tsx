import { ZoneToggle, type TimeZoneMode } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './TimeAxis.examples.module.css';

/** Local time or UTC. Each button names its zone, so the zone is never hidden behind a menu. */
export const Toggle = () => {
  const [zone, setZone] = useState<TimeZoneMode>('local');
  return (
    <div className={styles.row}>
      <ZoneToggle zone={zone} onZoneChange={setZone} localName="CST" />
    </div>
  );
};

/** In summer the local zone has another name: the caller says it, as it is at the time shown. */
export const InSummer = () => {
  const [zone, setZone] = useState<TimeZoneMode>('utc');
  return (
    <div className={styles.row}>
      <ZoneToggle zone={zone} onZoneChange={setZone} localName="CDT" />
    </div>
  );
};
