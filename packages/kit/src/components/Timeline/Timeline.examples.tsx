import { Text, Timeline, type TimelineRow } from '@omniviewdev/kit';
import styles from './Timeline.examples.module.css';

const seconds = (value: number) => (value === 0 ? '0' : value % 60 === 0 && value >= 60 ? `${String(value / 60)} min` : `${String(value)} s`);

const STARTUP: readonly TimelineRow[] = [
  { id: 'hook', label: 'Hook', meta: 'exec warmup.sh', spans: [{ from: 0, to: 4, label: 'Hook runs 4 s' }], marks: [{ at: 4, label: 'Hook done' }] },
  {
    id: 'probe',
    label: 'Probe',
    meta: 'GET :8080 /started',
    spans: [{ from: 0, to: 10, label: 'Initial delay 10 s', shape: 'hatch' }, { from: 10, to: 60, label: 'Window 50 s', shape: 'bracket', tone: 'warning' }],
    cadence: { from: 10, every: 5, label: 'Every 5 s' },
    marks: [{ at: 60, label: 'Restart', icon: 'rotate-cw', tone: 'error' }],
    value: '50 s',
  },
];

/** Rows on one axis: a bar for work, stripes for a wait, a bracket for a window, ticks at a cadence and a glyph where something is done. A chip after each label and a value at its end. */
export const Default = () => (
  <div className={styles.frame}>
    <Timeline label="Start" domain={[0, 120]} format={seconds} rows={STARTUP} />
  </div>
);

/** A line at the moment, over every row, while a row is still going on: its bar fades out toward the end. */
export const NowAndOpen = () => (
  <div className={styles.frame}>
    <Timeline
      label="Startup"
      domain={[0, 300]}
      format={seconds}
      now={{ at: 120, label: 'Now', tone: 'info' }}
      rows={[
        { id: 'fetch', label: 'fetch', spans: [{ from: 0, to: 40, label: 'fetch 40 s', tone: 'success' }] },
        { id: 'build', label: 'build', spans: [{ from: 40, to: 70, label: 'build 30 s', tone: 'error' }], marks: [{ at: 70, label: 'Exit 1', icon: 'close', tone: 'error' }] },
        { id: 'serve', label: 'serve', spans: [{ from: 70, to: 120, label: 'serve, running', open: true }] },
      ]}
    />
  </div>
);

/** Two timelines with one label width and each with its own axis: the lanes start at the same place. */
export const SeveralAxes = () => (
  <div className={styles.frame}>
    <Text variant="title">Start</Text>
    <Timeline label="Start" domain={[0, 30]} format={seconds} labelWidth={96} rows={[{ id: 'delay', label: 'Delay', spans: [{ from: 0, to: 10, label: 'Delay 10 s', shape: 'hatch' }], cadence: { from: 10, every: 5, label: 'Every 5 s' } }]} />
    <Text variant="title">Stop</Text>
    <Timeline
      label="Stop"
      domain={[0, 30]}
      format={seconds}
      labelWidth={96}
      rows={[
        { id: 'hook', label: 'Hook', spans: [{ from: 0, to: 5, label: 'Hook 5 s', tone: 'purple' }] },
        { id: 'grace', label: 'Grace', spans: [{ from: 0, to: 30, label: 'Grace 30 s', shape: 'bracket' }], marks: [{ at: 30, label: 'Killed', icon: 'close', tone: 'error' }], value: '30 s' },
      ]}
    />
  </div>
);

/** A cadence is one box: a tick every second over a long axis is capped at 120 ticks, and a cadence that starts before the axis begins at its first tick. */
export const DenseCadence = () => (
  <div className={styles.frame}>
    <Timeline label="Checks" domain={[0, 600]} format={seconds} labelWidth={160} rows={[{ id: 'fast', label: 'Every second', cadence: { from: 0, every: 1, label: 'Every second' } }, { id: 'slow', label: 'Every 30 s', cadence: { from: -10, every: 30, label: 'Every 30 s' } }]} />
  </div>
);

/** No row to draw: the axis stands alone. */
export const Empty = () => (
  <div className={styles.frame}>
    <Timeline label="Nothing yet" domain={[0, 60]} format={seconds} rows={[]} />
  </div>
);
