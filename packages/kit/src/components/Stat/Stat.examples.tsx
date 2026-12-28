import { Stat, StatStrip, type StatItem } from '@omniviewdev/kit';
import styles from './Stat.examples.module.css';

/** A value with what it is made of under it. */
export const Default = () => <Stat label="Networks" value={7} note="32 segments · 9 zones" />;

/** A unit after the value, muted, on its baseline; a number is grouped by thousands. */
export const WithUnit = () => (
  <Stat label="Memory reserved" value={18432} unit="MiB" note="of 32,768 MiB" />
);

/** A value that is not known is the dash of a missing value, never a zero. */
export const Missing = () => (
  <Stat label="Rejected flows / s" value={null} note="Flow logs are off" />
);

/** Recent samples of the value, drawn under it. */
export const WithTrend = () => (
  <Stat
    label="Requests / s"
    value="1.2k"
    note="5 min average"
    trend={{
      label: 'Requests per second, last hour',
      values: [820, 910, 870, 1010, 1180, 1090, 1240, 1200],
    }}
  />
);

const TOTALS: readonly StatItem[] = [
  { label: 'Networks', value: 7, note: '32 segments · 9 zones' },
  { label: 'Address space in use', value: '37%', note: '25,814 / 69,216 addresses' },
  { label: 'Accepted flows / s', value: '9.2k', note: '5 min average' },
  { label: 'Rejected flows / s', value: 412, note: '+18% vs yesterday' },
];

/** A row of values: as many columns as fit at 140 px, 20 px apart. */
export const Strip = () => (
  <div className={styles.wide}>
    <StatStrip label="Network totals" items={TOTALS} />
  </div>
);

const SEVERITY: readonly StatItem[] = [
  { label: 'Blockers', value: 2, tone: 'error' },
  { label: 'Warnings', value: 5, tone: 'warning' },
  { label: 'Passed', value: 41, tone: 'success' },
];

/** A tone colours the value only; the label still says what the value is. Three fixed columns, which step down to two under 460 px. */
export const TonesInFixedColumns = () => (
  <div className={styles.half}>
    <StatStrip label="Pre-check results" items={SEVERITY} columns={3} />
  </div>
);

const TRENDED: readonly StatItem[] = [
  {
    label: 'Requests / s',
    value: '1.2k',
    note: '+6% vs last week',
    trend: {
      label: 'Requests per second, last hour',
      values: [820, 910, 870, 1010, 1180, 1090, 1240, 1200],
      tone: 'blue',
    },
  },
  {
    label: 'p99 latency',
    value: 184,
    unit: 'ms',
    note: 'objective 250 ms',
    trend: {
      label: 'p99 latency, last hour',
      values: [170, 176, 190, 210, 188, 179, 184, 184],
      tone: 'purple',
    },
  },
  {
    label: 'Error rate',
    value: '0.4%',
    tone: 'warning',
    note: '12 of 3,000',
    trend: {
      label: 'Error rate, last hour',
      values: [0.1, 0.1, 0.2, 0.6, 0.5, 0.4, 0.4, 0.4],
      tone: 'amber',
    },
  },
];

/** Every value has recent samples, so every value draws its trend. */
export const StripWithTrends = () => (
  <div className={styles.wide}>
    <StatStrip label="Service health" items={TRENDED} columns={3} />
  </div>
);

/** One value has no samples, so the row draws no trend at all: the values of a row line up. */
export const StripWithoutOneTrend = () => (
  <div className={styles.wide}>
    <StatStrip
      label="Service health"
      items={[
        ...TRENDED.slice(0, 2),
        { label: 'Error rate', value: '0.4%', tone: 'warning', note: '12 of 3,000' },
      ]}
      columns={3}
    />
  </div>
);
