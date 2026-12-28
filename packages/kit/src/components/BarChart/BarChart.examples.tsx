import { useState } from 'react';
import {
  BarChart,
  LineChart,
  SectionCard,
  SegmentedControl,
  type ChartAnnotation,
  type LineChartPoint,
  type LineChartView,
} from '@omniviewdev/kit';
import styles from './BarChart.examples.module.css';

const MINUTE = 60_000;
const DAY = 1440 * MINUTE;
const NOON = Date.UTC(2026, 11, 14, 12);
const buckets = (
  start: number,
  step: number,
  values: ReadonlyArray<number | null>,
): LineChartPoint[] => values.map((value, i) => ({ timeMs: start + i * step, value }));

const restarts = [
  {
    id: 'restarts',
    label: 'Restarts',
    tone: 'amber',
    points: buckets(NOON, 15 * MINUTE, [1, 0, null, 2, 5, 8, 3, 1]),
  },
] as const;
const release: readonly ChartAnnotation[] = [
  { id: 'release', startMs: NOON + 55 * MINUTE, label: 'Release 2.14', tone: 'info' },
];

/** Restarts each 15 minutes: quiet at 12:15, not recorded at 12:30, and a rise after a release. */
export function Restarts() {
  const [selectedId, onSelect] = useState<string | null>(null);
  return (
    <div className={styles.frame}>
      <SectionCard title="Restarts" meta="each 15 minutes" pad>
        <BarChart
          label="Restarts, 12:00 to 14:00"
          bucketMs={15 * MINUTE}
          series={restarts}
          zone="utc"
          annotations={{ items: release, selectedId, onSelect }}
        />
      </SectionCard>
    </div>
  );
}

const wave = (i: number, base: number, swing: number) =>
  Math.max(0, Math.round(base + swing * Math.sin(i / 4)));
const minutes = Array.from({ length: 36 }, (_, i) => i);
const failures = [
  {
    id: 'client',
    label: '4xx',
    tone: 'amber',
    points: buckets(
      NOON,
      5 * MINUTE,
      minutes.map((i) => wave(i, 14, 6)),
    ),
  },
  {
    id: 'server',
    label: '5xx',
    tone: 'red',
    points: buckets(
      NOON,
      5 * MINUTE,
      minutes.map((i) => (i > 14 && i < 22 ? 24 + (i % 3) * 4 : wave(i, 2, 2))),
    ),
  },
] as const;
const latency = [
  {
    id: 'p95',
    label: 'p95',
    tone: 'purple',
    points: buckets(
      NOON,
      5 * MINUTE,
      minutes.map((i) => (i > 14 && i < 22 ? 410 : 120) + wave(i, 10, 9)),
    ),
  },
] as const;
const span = { startMs: NOON, endMs: NOON + 180 * MINUTE };
const ms = (value: number) => `${String(value)} ms`;
const VIEWS = [
  { value: 'chart', label: 'Chart' },
  { value: 'table', label: 'Table' },
] as const;

/** Two parts of one count, stacked, over the latency of the same service. The two charts share the inspected time, and the switch lists the counts as a table. */
export function Stacked() {
  const [view, setView] = useState<LineChartView>('chart');
  const [timeMs, onChange] = useState<number | null>(NOON + 90 * MINUTE);
  return (
    <div className={styles.frame}>
      <SectionCard
        title="Failed requests"
        meta="each 5 minutes"
        pad
        actions={
          <SegmentedControl
            label="Failed requests view"
            options={VIEWS}
            value={view}
            onValueChange={setView}
          />
        }
      >
        <BarChart
          label="Failed requests, last 3 hours"
          view={view}
          bucketMs={5 * MINUTE}
          series={failures}
          range={span}
          zone="utc"
          inspection={{ timeMs, onChange }}
        />
      </SectionCard>
      <SectionCard title="Latency" meta="95th percentile" pad>
        <LineChart
          label="Latency, last 3 hours"
          series={latency}
          range={span}
          zone="utc"
          format={ms}
          height={120}
          inspection={{ timeMs, onChange }}
        />
      </SectionCard>
    </div>
  );
}

const deployments = [
  {
    id: 'd',
    label: 'Deployments',
    tone: 'green',
    points: buckets(Date.UTC(2026, 11, 1), DAY, [3, 2, 3, 1, 4, 0, 0, 2, 5, 3, 2, 1, 0, 0]),
  },
] as const;
const TARGET = [{ value: 3, label: 'Target 3 a day', tone: 'info' }] as const;

/** Deployments each day against a target. A day with none is a mark on the baseline. */
export function Daily() {
  return (
    <div className={styles.frame}>
      <SectionCard title="Deployments" meta="each day" pad>
        <BarChart
          label="Deployments, 1 to 14 December"
          bucketMs={DAY}
          series={deployments}
          zone="utc"
          thresholds={TARGET}
          height={120}
        />
      </SectionCard>
    </div>
  );
}
