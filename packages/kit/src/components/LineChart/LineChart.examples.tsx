import { useMemo, useState } from 'react';
import {
  LineChart,
  SectionCard,
  SegmentedControl,
  type ChartAnnotation,
  type LineChartPoint,
  type LineChartView,
} from '@omniviewdev/kit';
import styles from './LineChart.examples.module.css';

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const END = Date.UTC(2026, 11, 14, 12, 0);

/** Samples every `step` up to the end of the window, from a smooth function of their index: the same every time the example is drawn. */
const samples = (
  count: number,
  step: number,
  value: (index: number) => number | null,
): LineChartPoint[] =>
  Array.from({ length: count }, (_, index) => ({
    timeMs: END - (count - 1 - index) * step,
    value: value(index),
  }));
const wave = (index: number, base: number, swing: number, period: number) =>
  Math.round((base + swing * Math.sin((index / period) * Math.PI * 2)) * 10) / 10;
const megabytes = (value: number) => `${String(value)} MB/s`;

const windowMs = { startMs: END - HOUR, endMs: END };
const OBJECTIVE = [{ value: 200, label: 'p99 objective 200 ms', tone: 'error' }] as const;
const BUDGET = [{ value: 1500, label: 'Budget $1,500', tone: 'warning' }] as const;
const events: readonly ChartAnnotation[] = [
  {
    id: 'maint',
    startMs: END - 65 * MINUTE,
    endMs: END - 50 * MINUTE,
    label: 'Maintenance',
    tone: 'info',
  },
  { id: 'roll', startMs: END - 24 * MINUTE, label: 'Rollout', tone: 'warning' },
  { id: 'alert', startMs: END - 24 * MINUTE, label: 'Latency alert', tone: 'error' },
];
const requests = [
  {
    id: 'api',
    label: 'Requests',
    tone: 'cyan',
    area: true,
    points: samples(61, MINUTE, (i) =>
      i >= 21 && i < 25 ? null : wave(i, i < 36 ? 128 : 88, 12, 15),
    ),
  },
] as const;
const latency = [
  {
    id: 'p95',
    label: 'p95',
    tone: 'purple',
    area: true,
    points: samples(61, MINUTE, (i) => wave(i, i < 36 ? 48 : i < 46 ? 155 : 70, 8, 11)),
  },
] as const;
const rate = (value: number) => `${String(value)}/s`;
const ms = (value: number) => `${String(value)} ms`;

/** Two charts share one inspected time: point at either, or use the arrow, Page, Home and End keys. Select an event to isolate it on both charts and read its time. */
export function Linked() {
  const [timeMs, onChange] = useState<number | null>(END - 19 * MINUTE);
  const inspection = { timeMs, onChange };
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const annotations = useMemo(
    () => ({
      items: events,
      selectedId,
      onSelect: (id: string | null) => {
        setSelectedId(id);
        const event = events.find((item) => item.id === id);
        if (event && event.endMs === undefined) {
          onChange(event.startMs);
        }
      },
    }),
    [selectedId],
  );
  return (
    <div className={styles.frame}>
      <div className={styles.pair}>
        <SectionCard title="Request rate" pad>
          <LineChart
            label="Request rate"
            range={windowMs}
            series={requests}
            zone="utc"
            format={rate}
            annotations={annotations}
            inspection={inspection}
          />
        </SectionCard>
        <SectionCard title="Latency" meta="95th percentile" pad>
          <LineChart
            label="Latency"
            range={windowMs}
            series={latency}
            zone="utc"
            format={ms}
            annotations={annotations}
            inspection={inspection}
          />
        </SectionCard>
      </div>
    </div>
  );
}

const VIEWS = [
  { value: 'chart', label: 'Chart' },
  { value: 'table', label: 'Table' },
] as const;

const quantile = (base: number, late: number) =>
  samples(61, MINUTE, (i) =>
    i >= 21 && i < 25 ? null : wave(i, i < 36 ? base : late, base / 8, 13),
  );
const quantiles = [
  { id: 'p50', label: 'p50', tone: 'blue', points: quantile(24, 26) },
  { id: 'p95', label: 'p95', tone: 'purple', points: quantile(48, 118) },
  { id: 'p99', label: 'p99', tone: 'amber', points: quantile(80, 210) },
] as const;
const quantileStops = quantiles[0].points.map(({ timeMs }, i) => ({
  timeMs,
  text: `${new Date(timeMs).toISOString().slice(11, 16)}${quantiles
    .map(({ label, points }) => {
      const value = points[i]?.value ?? null;
      return ` · ${label} ${value === null ? 'not recorded' : ms(value)}`;
    })
    .join('')}`,
}));

/** Three quantiles of one quantity with an objective, a gap and the events of the hour. The switch lists the same readings as a table, and the inspected time is kept. */
export function Quantiles() {
  const [view, setView] = useState<LineChartView>('chart');
  const [timeMs, onChange] = useState<number | null>(END - 19 * MINUTE);
  const [selectedId, onSelect] = useState<string | null>(null);
  return (
    <div className={styles.frame}>
      <SectionCard
        title="Response time"
        meta="last hour"
        pad
        actions={
          <SegmentedControl
            label="Response time view"
            options={VIEWS}
            value={view}
            onValueChange={setView}
          />
        }
      >
        <LineChart
          label="Response time, last hour"
          view={view}
          range={windowMs}
          series={quantiles}
          zone="utc"
          format={ms}
          thresholds={OBJECTIVE}
          annotations={{ items: events, selectedId, onSelect }}
          inspection={{
            summary: 'p50, p95 and p99 in milliseconds with a four-minute gap',
            stops: quantileStops,
            timeMs,
            onChange,
          }}
        />
      </SectionCard>
    </div>
  );
}

const dollars = (value: number) => `$${value.toLocaleString('en-US')}`;
const DAY = 24 * HOUR;
const LAST_DAY = Math.floor(END / DAY) * DAY;
const month = { startMs: LAST_DAY - 29 * DAY, endMs: LAST_DAY };
const days = (
  first: number,
  last: number,
  value: (index: number) => number | null,
): LineChartPoint[] =>
  Array.from({ length: last - first + 1 }, (_, i) => ({
    timeMs: month.startMs + (first + i) * DAY,
    value: value(first + i),
  }));
// A slow rise with cheaper weekends; the forecast continues it.
const cost = (i: number) =>
  1180 + i * 9 - (new Date(month.startMs + i * DAY).getUTCDay() % 6 === 0 ? 260 : 0);
const spend = [
  {
    id: 'actual',
    label: 'Actual',
    tone: 'green',
    area: true,
    points: days(0, 29, (i) => (i > 26 ? null : cost(i))),
  },
  { id: 'forecast', label: 'Forecast', tone: 'blue', dashed: true, points: days(27, 29, cost) },
] as const;

/** Daily cost on a fixed scale from zero with a budget. The provider reports the last days late: they are a gap in the actual series, and the forecast is another series, never a guess drawn as a fact. */
export function DailyCost() {
  const [view, setView] = useState<LineChartView>('chart');
  return (
    <div className={styles.frame}>
      <SectionCard
        title="Daily cost"
        meta="last 30 days"
        pad
        actions={
          <SegmentedControl
            label="Daily cost view"
            options={VIEWS}
            value={view}
            onValueChange={setView}
          />
        }
      >
        <LineChart
          label="Daily cost, last 30 days"
          view={view}
          range={month}
          series={spend}
          zone="utc"
          format={dollars}
          min={0}
          max={2000}
          thresholds={BUDGET}
        />
      </SectionCard>
    </div>
  );
}

/** A day at five-minute resolution: the series the chart is about with an area, and a second reading dashed. */
export const Default = () => (
  <div className={styles.frame}>
    <LineChart
      label="Egress, last 24 hours"
      format={megabytes}
      range={{ startMs: END - 24 * HOUR, endMs: END }}
      series={[
        {
          id: 'out',
          label: 'Bytes out',
          tone: 'blue',
          area: true,
          points: samples(288, 5 * MINUTE, (index) => wave(index, 2.1, 1.2, 96)),
        },
        {
          id: 'in',
          label: 'Bytes in',
          tone: 'cyan',
          dashed: true,
          points: samples(288, 5 * MINUTE, (index) => wave(index, 0.9, 0.4, 72)),
        },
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
        {
          id: 'cpu',
          label: 'CPU',
          tone: 'green',
          points: samples(72, 5 * MINUTE, (index) => wave(index, 58, 22, 30)),
        },
        {
          id: 'memory',
          label: 'Memory',
          tone: 'purple',
          points: samples(72, 5 * MINUTE, (index) => wave(index, 44, 6, 50)),
        },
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
          points: samples(60, MINUTE, (index) =>
            (index > 18 && index < 27) || index === 40 || index === 42
              ? null
              : wave(index, 120, 40, 20),
          ),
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
        {
          id: 'desired',
          label: 'Desired',
          tone: 'blue',
          area: true,
          points: samples(168, HOUR, (index) => Math.round(wave(index, 7, 3, 24))),
        },
        {
          id: 'service',
          label: 'In service',
          tone: 'green',
          dashed: true,
          points: samples(168, HOUR, (index) => Math.max(0, Math.round(wave(index - 1, 7, 3, 24)))),
        },
      ]}
    />
  </div>
);

/** A small chart without a key: one series says what it is in the card's heading. */
export const Small = () => (
  <div className={styles.small}>
    <LineChart
      label="Connections, last 3 hours"
      height={120}
      series={[
        {
          id: 'connections',
          label: 'Connections',
          tone: 'cyan',
          points: samples(36, 5 * MINUTE, (index) => Math.round(wave(index, 900, 300, 18))),
        },
      ]}
    />
  </div>
);

/** A window with no sample: the plot says so, and its name too. */
export const NoData = () => (
  <div className={styles.small}>
    <LineChart
      label="Errors, last hour"
      range={{ startMs: END - HOUR, endMs: END }}
      series={[
        { id: 'errors', label: 'Errors', tone: 'red', points: samples(12, 5 * MINUTE, () => null) },
      ]}
    />
  </div>
);
