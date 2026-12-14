import { LineChart, type LineChartPoint } from '@omniviewdev/kit';
import styles from './LineChart.examples.module.css';

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const END = Date.UTC(2026, 11, 14, 12, 0);

/** Samples every `step` up to the end of the window, from a smooth function of their index: the same every time the example is drawn. */
const samples = (count: number, step: number, value: (index: number) => number | null): LineChartPoint[] =>
  Array.from({ length: count }, (_, index) => ({ timeMs: END - (count - 1 - index) * step, value: value(index) }));
const wave = (index: number, base: number, swing: number, period: number) => Math.round((base + swing * Math.sin((index / period) * Math.PI * 2)) * 10) / 10;
const megabytes = (value: number) => `${String(value)} MB/s`;

/** A day at five-minute resolution: the series the chart is about with an area, and a second reading dashed. */
export const Default = () => (
  <div className={styles.frame}>
    <LineChart
      label="Egress, last 24 hours"
      format={megabytes}
      range={{ startMs: END - 24 * HOUR, endMs: END }}
      series={[
        { id: 'out', label: 'Bytes out', tone: 'blue', area: true, points: samples(288, 5 * MINUTE, (index) => wave(index, 2.1, 1.2, 96)) },
        { id: 'in', label: 'Bytes in', tone: 'cyan', dashed: true, points: samples(288, 5 * MINUTE, (index) => wave(index, 0.9, 0.4, 72)) },
      ]}
    />
  </div>
);

/** A percent on its own scale (0 to 100) with an alarm line: its words name it at the end of the line and in the key. */
export const Threshold = () => (
  <div className={styles.frame}>
    <LineChart
      label="Utilization, last 6 hours"
      min={0}
      max={100}
      format={(value) => `${String(value)}%`}
      thresholds={[{ value: 80, label: 'Alarm 80%', tone: 'error' }]}
      series={[
        { id: 'cpu', label: 'CPU', tone: 'green', points: samples(72, 5 * MINUTE, (index) => wave(index, 58, 22, 30)) },
        { id: 'memory', label: 'Memory', tone: 'purple', points: samples(72, 5 * MINUTE, (index) => wave(index, 44, 6, 50)) },
      ]}
    />
  </div>
);

/** A `null` is a gap: the line stops and starts again, and a lone sample between two gaps is a dot. No sample is never a zero. */
export const Gaps = () => (
  <div className={styles.frame}>
    <LineChart
      label="Requests, last hour"
      format={(value) => `${String(value)}/s`}
      series={[
        {
          id: 'requests',
          label: 'Requests',
          tone: 'amber',
          area: true,
          points: samples(60, MINUTE, (index) => (index > 18 && index < 27) || index === 40 || index === 42 ? null : wave(index, 120, 40, 20)),
        },
      ]}
    />
  </div>
);

/** A week, hourly: the desired count with an area, the count in service dashed, and a budget line. */
export const Week = () => (
  <div className={styles.frame}>
    <LineChart
      label="Scaling history, last 7 days"
      height={200}
      thresholds={[{ value: 12, label: 'Maximum 12', tone: 'neutral' }]}
      series={[
        { id: 'desired', label: 'Desired', tone: 'blue', area: true, points: samples(168, HOUR, (index) => Math.round(wave(index, 7, 3, 24))) },
        { id: 'service', label: 'In service', tone: 'green', dashed: true, points: samples(168, HOUR, (index) => Math.max(0, Math.round(wave(index - 1, 7, 3, 24)))) },
      ]}
    />
  </div>
);

/** A small chart without a key: one series says what it is in the card's heading. */
export const Small = () => (
  <div className={styles.small}>
    <LineChart label="Connections, last 3 hours" height={120} series={[{ id: 'connections', label: 'Connections', tone: 'cyan', points: samples(36, 5 * MINUTE, (index) => Math.round(wave(index, 900, 300, 18))) }]} />
  </div>
);

/** A window with no sample: the plot says so, and its name too. */
export const NoData = () => (
  <div className={styles.small}>
    <LineChart label="Errors, last hour" range={{ startMs: END - HOUR, endMs: END }} series={[{ id: 'errors', label: 'Errors', tone: 'red', points: samples(12, 5 * MINUTE, () => null) }]} />
  </div>
);
