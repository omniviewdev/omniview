import { Meter, Text, type MeterMark, type MeterPart } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import styles from './Meter.examples.module.css';

type RowProps = { readonly name: string; readonly children: ReactNode };

const Row = ({ name, children }: RowProps) => (
  <div className={styles.row}>
    <Text variant="body">{name}</Text>
    {children}
  </div>
);

/** An amount against a bound: the fill is the amount, the line across the track is the bound, and the value stands beside the bar. */
export const Default = () => (
  <div className={styles.frame}>
    <Row name="CPU">
      <Meter label="CPU" max={1000} parts={[{ value: 250, label: 'Request 250 m' }]} marks={[{ at: 1000, label: 'Limit 1000 m', tone: 'error' }]} valueText="250 m / 1000 m" />
    </Row>
    <Row name="Memory">
      <Meter label="Memory" max={512} parts={[{ value: 512, label: 'Request 512 MiB' }]} marks={[{ at: 512, label: 'Limit 512 MiB', tone: 'error' }]} valueText="512 MiB / 512 MiB" />
    </Row>
  </div>
);

/** A quantity with no upper bound: the track fades out, and the amount keeps its edge. */
export const OpenEnd = () => (
  <div className={styles.frame}>
    <Row name="Storage">
      <Meter label="Storage" max={1024} end="open" parts={[{ value: 256, label: 'Request 256 MiB' }]} valueText="256 MiB / —" />
    </Row>
  </div>
);

/** An amount that is derived, not stated, is stripes of its colour. */
export const Derived = () => (
  <div className={styles.frame}>
    <Row name="Memory">
      <Meter label="Memory" max={512} parts={[{ value: 128, label: 'Request from the limit 128 MiB', hatch: true }]} marks={[{ at: 128, label: 'Limit 128 MiB', tone: 'error' }]} valueText="128 MiB / 128 MiB" />
    </Row>
  </div>
);

const SHARED: ReadonlyArray<{ readonly name: string; readonly value: number }> = [
  { name: 'api', value: 800 },
  { name: 'worker', value: 400 },
  { name: 'cache', value: 100 },
];

/** Meters that are compared share one scale: the same amount is the same length in every row. */
export const SharedScale = () => (
  <div className={styles.frame}>
    {SHARED.map((entry) => (
      <Row key={entry.name} name={entry.name}>
        <Meter label={`${entry.name} memory`} max={1000} parts={[{ value: entry.value, label: `Request ${String(entry.value)} MiB` }]} valueText={`${String(entry.value)} MiB`} />
      </Row>
    ))}
  </div>
);

const BUDGET_PARTS: readonly MeterPart[] = [
  { value: 400, label: 'build 400 MiB', text: 'build', tone: 'blue' },
  { value: 250, label: 'test 250 MiB', text: 'test', tone: 'purple' },
  { value: 100, label: 'lint 100 MiB', text: 'lint', tone: 'cyan' },
  { value: 50, label: 'Overhead 50 MiB', hatch: true, tone: 'gray' },
];

const BUDGET_MARKS: readonly MeterMark[] = [
  { at: 900, label: 'Sum of limits 900 MiB', dashed: true, tone: 'error' },
  { at: 640, label: 'Init peak 640 MiB', tone: 'warning' },
];

/** A tall bar of stacked amounts: each part is named inside while it is wide enough, a dashed line is the sum of the bounds, and a stripe is an overhead. */
export const Stacked = () => (
  <div className={styles.frame}>
    <Meter label="Memory budget" max={1000} size="tall" parts={BUDGET_PARTS} marks={BUDGET_MARKS} valueText="800 MiB / 900 MiB" />
  </div>
);

/** The cell bar: 4 px, one line at most, and its value beside it. */
export const Micro = () => (
  <div className={styles.frame}>
    <Row name="Weight">
      <Meter label="Weight" max={100} size="micro" parts={[{ value: 60, label: 'Weight 60' }]} marks={[{ at: 80, label: 'Preferred 80', tone: 'warning' }]} valueText="60" />
    </Row>
    <Row name="Share">
      <Meter label="Share" max={100} size="micro" parts={[{ value: 25, label: 'Share 25' }]} valueText="25" />
    </Row>
  </div>
);

/** Amounts take a state or a data hue; a hue never says anything the label does not. */
export const Tones = () => (
  <div className={styles.frame}>
    {(['success', 'warning', 'error', 'info', 'muted', 'purple', 'cyan'] as const).map((tone, index) => (
      <Row key={tone} name={tone}>
        <Meter label={`${tone} amount`} max={7} parts={[{ value: index + 1, label: `${tone} ${String(index + 1)}`, tone }]} valueText={String(index + 1)} />
      </Row>
    ))}
  </div>
);

/** An amount past the end of the track, and a mark past it, stay on the track. */
export const Clamped = () => (
  <div className={styles.frame}>
    <Row name="Disk">
      <Meter label="Disk" max={100} parts={[{ value: 140, label: 'Used 140 GiB', tone: 'error' }]} marks={[{ at: 120, label: 'Quota 120 GiB' }]} valueText="140 GiB / 100 GiB" />
    </Row>
  </div>
);
