import { StackBar } from '@omniviewdev/kit';
import styles from './StackBar.examples.module.css';

/** The parts of a whole, each in its hue, with the key under the bar: each part's words and figure. */
export const Default = () => (
  <div className={styles.frame}>
    <StackBar
      label="Placement by zone"
      parts={[
        { label: 'zone-a', value: 7, tone: 'blue' },
        { label: 'zone-b', value: 6, tone: 'purple' },
        { label: 'zone-c', value: 5, tone: 'cyan' },
      ]}
      legend="row"
    />
  </div>
);

/** Figures in the caller's words and unit, in the tips, the name and the key alike. */
export const CapacityMix = () => (
  <div className={styles.frame}>
    <StackBar
      label="Capacity mix"
      parts={[
        { label: 'On-demand', value: 62, valueText: '62 tasks', tone: 'blue' },
        { label: 'Spot', value: 14, valueText: '14 tasks', tone: 'purple' },
        { label: 'Reserved hosts', value: 8, valueText: '8 tasks', tone: 'green' },
      ]}
      legend="row"
    />
  </div>
);

/** A key of one item a row, each figure at the end of its row; state tones for parts that are states. */
export const ColumnKey = () => (
  <div className={styles.narrow}>
    <StackBar
      label="Target health"
      parts={[
        { label: 'Healthy', value: 18, tone: 'success' },
        { label: 'Draining', value: 2, tone: 'warning' },
        { label: 'Initial', value: 1, tone: 'neutral' },
        { label: 'Unhealthy', value: 1, tone: 'error' },
      ]}
      legend="column"
    />
  </div>
);

/** A scale of its own: 9 running and 2 pending of 12 desired, so the rest of the track stays empty. */
export const PartOfScale = () => (
  <div className={styles.frame}>
    <StackBar
      label="Tasks of 12 desired"
      max={12}
      parts={[
        { label: 'Running', value: 9, tone: 'success' },
        { label: 'Pending', value: 2, tone: 'warning' },
      ]}
      legend="row"
    />
  </div>
);

/** A part of zero has no segment and keeps its item of the key, with its figure. */
export const ZeroPart = () => (
  <div className={styles.frame}>
    <StackBar
      label="Capacity mix"
      parts={[
        { label: 'On-demand', value: 14, valueText: '14 nodes', tone: 'blue' },
        { label: 'Spot', value: 0, valueText: '0 nodes', tone: 'purple' },
        { label: 'Reserved hosts', value: 6, valueText: '6 nodes', tone: 'green' },
      ]}
      legend="row"
    />
  </div>
);

/** The 4 px bar of a table cell, with no key: the tips and the name say each part. */
export const Micro = () => (
  <div className={styles.cell}>
    <StackBar
      label="Services by health"
      size="micro"
      parts={[
        { label: 'Stable', value: 9, tone: 'success' },
        { label: 'Changing', value: 2, tone: 'warning' },
        { label: 'Failing', value: 1, tone: 'error' },
      ]}
    />
  </div>
);

/** Many parts over a key of one line: the bar has one height whatever it holds. */
export const OneLineKey = () => (
  <div className={styles.frame}>
    <StackBar
      label="Changes"
      legend="line"
      parts={[
        { label: 'New', value: 26, tone: 'blue' },
        { label: 'Improved', value: 3, tone: 'cyan' },
        { label: 'Changed', value: 8, tone: 'amber' },
        { label: 'Fixed', value: 5, tone: 'green' },
        { label: 'Removed', value: 7, tone: 'red' },
      ]}
    />
  </div>
);

/** Before the parts are read: the empty track and the key's room, as high as the bar will be. */
export const Reading = () => (
  <div className={styles.frame}>
    <StackBar label="Changes" legend="line" parts={[]} pending />
  </div>
);
