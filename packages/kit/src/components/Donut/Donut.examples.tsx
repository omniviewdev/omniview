import { Donut } from '@omniviewdev/kit';
import styles from './Donut.examples.module.css';

/** Members by health, with the key beside: the figure in the middle is the part that matters, and every part is in the key with its figure. */
export const Default = () => (
  <div className={styles.frame}>
    <Donut
      label="Targets by health"
      center="18/22"
      centerNote="healthy"
      legend="column"
      parts={[
        { label: 'Healthy', value: 18, tone: 'success' },
        { label: 'Draining', value: 2, tone: 'warning' },
        { label: 'Initial', value: 1, tone: 'neutral' },
        { label: 'Unhealthy', value: 1, tone: 'error' },
      ]}
    />
  </div>
);

/** Data hues for parts that are kinds, figures in the caller's words, and the key under the ring. */
export const KeyUnder = () => (
  <Donut
    label="Nodes by capacity"
    center="31"
    centerNote="nodes"
    legend="row"
    parts={[
      { label: 'Spot', value: 11, valueText: '11 nodes', tone: 'amber' },
      { label: 'On-demand', value: 14, valueText: '14 nodes', tone: 'blue' },
      { label: 'Reserved', value: 6, valueText: '6 nodes', tone: 'cyan' },
    ]}
  />
);

const MIX = [
  { label: 'Processing', value: 38.4, valueText: '$38.40', tone: 'purple' as const },
  { label: 'Hours', value: 11.2, valueText: '$11.20', tone: 'amber' as const },
  { label: 'Transfer', value: 6.1, valueText: '$6.10', tone: 'blue' as const },
];

/** The three diameters: 96, 128 (the default) and 160 px. */
export const Sizes = () => (
  <div className={styles.row}>
    <Donut label="Cost by line, small" parts={MIX} size={96} center="$55.70" />
    <Donut label="Cost by line" parts={MIX} center="$55.70" centerNote="this month" />
    <Donut
      label="Cost by line, large"
      parts={MIX}
      size={160}
      center="$55.70"
      centerNote="this month"
    />
  </div>
);

/** A part of zero has no arc and keeps its item of the key, with its figure. */
export const ZeroPart = () => (
  <Donut
    label="Findings by severity"
    center="7"
    centerNote="findings"
    legend="column"
    parts={[
      { label: 'Critical', value: 0, tone: 'red' },
      { label: 'High', value: 2, tone: 'amber' },
      { label: 'Medium', value: 5, tone: 'blue' },
    ]}
  />
);

/** A whole that holds nothing is the empty track: no arc, and the figure in the middle says so. */
export const Nothing = () => (
  <Donut
    label="Findings by severity"
    center="0"
    centerNote="findings"
    parts={[{ label: 'High', value: 0, tone: 'amber' }]}
  />
);
