import { Gauge } from '@omniviewdev/kit';
import styles from './Gauge.examples.module.css';

/** A share of a scale: the value is the share as a percent, and the note says what the scale is. */
export const Default = () => <Gauge label="CPU reservation" value={61} note="of 42 vCPU" />;

/** The caller's thresholds give the tone: the gauge does not decide what a level means. */
export const Levels = () => (
  <div className={styles.row}>
    <Gauge label="Memory reservation" value={54} note="of 185 GiB" tone="success" />
    <Gauge label="Addresses in use" value={78} note="of 4,091" tone="warning" />
    <Gauge label="Disk in use" value={93} note="of 100 GiB" tone="error" />
  </div>
);

/** A scale of the caller's own, and the value in its words. */
export const OwnScale = () => (
  <Gauge label="Members" value={84} max={110} valueText="84" note="of 110 members" tone="blue" />
);

/** The narrow gauge, for a row of several. */
export const Small = () => (
  <Gauge label="Score" value={62} valueText="62" note="of 100" size={120} tone="amber" />
);

/** No reading: no arc, and a muted dash, never a zero. */
export const NoReading = () => (
  <Gauge label="CPU reservation" value={Number.NaN} note="not reported" />
);
