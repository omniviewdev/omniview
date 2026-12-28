import {
  DATA_COLORS,
  Legend,
  Meter,
  MeterStrip,
  SectionCard,
  Stack,
  Text,
  usageScale,
  type MeterMark,
  type MeterPart,
  type MeterReference,
} from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import styles from './Meter.examples.module.css';

type RowProps = { readonly name: string; readonly children: ReactNode };

const Row = ({ name, children }: RowProps) => (
  <div className={styles.row}>
    <Text variant="body">{name}</Text>
    {children}
  </div>
);

/** An amount against a bound: the fill is the amount, the line across the track is the bound, and the value stands beside the bar in a column of the width the caller chose, so that both tracks end at one place. */
export const Default = () => (
  <div className={styles.frame}>
    <Row name="Compute">
      <Meter
        label="Compute"
        max={1000}
        valueWidth={18}
        parts={[{ value: 250, label: 'Request 250 units' }]}
        marks={[{ at: 1000, label: 'Limit 1000 units', tone: 'error' }]}
        valueText="250 / 1000 units"
      />
    </Row>
    <Row name="Memory">
      <Meter
        label="Memory"
        max={1000}
        valueWidth={18}
        parts={[{ value: 1000, label: 'Request 1000 MiB' }]}
        marks={[{ at: 1000, label: 'Limit 1000 MiB', tone: 'error' }]}
        valueText="1000 / 1000 MiB"
      />
    </Row>
  </div>
);

/** The track uses supplied fractions. The legend gives the original measurements, not figures reconstructed from the fill or the dashed mark. */
export const Allocation = () => (
  <div className={styles.frame}>
    <SectionCard title="Memory" meta="worker-03" pad>
      <Stack gap={8}>
        <Meter
          label="Memory"
          size="tall"
          max={1}
          parts={[{ value: 0.91, label: 'In use 29.1 GiB', tone: 'warning' }]}
          marks={[{ at: 0.8, label: 'Warning threshold 25.6 GiB', dashed: true, tone: 'error' }]}
        />
        <Legend
          label="Memory allocation"
          layout="column"
          items={[
            { label: 'In use', value: '29.1 GiB', tone: 'warning' },
            { label: 'Warning threshold', value: '25.6 GiB', mark: 'dashed', tone: 'error' },
          ]}
        />
      </Stack>
    </SectionCard>
  </div>
);

/** A quantity with no upper bound: the track fades out, and so does an amount that reaches the end of the scale. */
export const OpenEnd = () => (
  <div className={styles.frame}>
    <Row name="Storage">
      <Meter
        label="Storage"
        max={1024}
        end="open"
        valueWidth={10}
        parts={[{ value: 256, label: 'Request 256 MiB' }]}
        valueText="256 MiB / —"
      />
    </Row>
    <Row name="Largest">
      <Meter
        label="Largest storage"
        max={1024}
        end="open"
        valueWidth={10}
        parts={[{ value: 1024, label: 'Request 1024 MiB' }]}
        valueText="1024 MiB / —"
      />
    </Row>
  </div>
);

/** An amount that is derived, not stated, is stripes of its colour. */
export const Derived = () => (
  <div className={styles.frame}>
    <Row name="Memory">
      <Meter
        label="Memory"
        max={512}
        valueWidth={18}
        parts={[{ value: 128, label: 'Derived 128 MiB', hatch: true }]}
        marks={[{ at: 128, label: 'Limit 128 MiB', tone: 'error' }]}
        valueText="128 MiB / 128 MiB"
      />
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
        <Meter
          label={`${entry.name} memory`}
          max={1000}
          valueWidth={10}
          parts={[{ value: entry.value, label: `Request ${String(entry.value)} MiB` }]}
          valueText={`${String(entry.value)} MiB`}
        />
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
  { at: 900, label: 'Total bound 900 MiB', dashed: true, tone: 'error' },
  { at: 640, label: 'Peak 640 MiB', tone: 'warning' },
];

/** A tall bar of stacked amounts: each part is named inside while it is wide enough, a dashed line is the sum of the bounds, and a stripe is an overhead. */
export const Stacked = () => (
  <div className={styles.frame}>
    <Meter
      label="Memory budget"
      max={1000}
      size="tall"
      parts={BUDGET_PARTS}
      marks={BUDGET_MARKS}
      valueText="800 MiB / 900 MiB"
    />
  </div>
);

/** The cell bar: 4 px, one line at most, and its value beside it. */
export const Micro = () => (
  <div className={styles.frame}>
    <Row name="Weight">
      <Meter
        label="Weight"
        max={100}
        size="micro"
        parts={[{ value: 60, label: 'Weight 60' }]}
        marks={[{ at: 80, label: 'Preferred 80', tone: 'warning' }]}
        valueText="60"
        valueWidth={4}
      />
    </Row>
    <Row name="Share">
      <Meter
        label="Share"
        max={100}
        size="micro"
        parts={[{ value: 25, label: 'Share 25' }]}
        valueText="25"
        valueWidth={4}
      />
    </Row>
  </div>
);

const TONES = ['success', 'warning', 'error', 'info', 'muted', ...DATA_COLORS] as const;

/** Amounts take a state or a data hue; a hue never says anything the label does not. */
export const Tones = () => (
  <div className={styles.frame}>
    {TONES.map((tone, index) => (
      <Row key={tone} name={tone}>
        <Meter
          label={`${tone} amount`}
          max={TONES.length}
          parts={[{ value: index + 1, label: `${tone} ${String(index + 1)}`, tone }]}
          valueText={String(index + 1)}
          valueWidth={4}
        />
      </Row>
    ))}
  </div>
);

/** An amount past the end of the track stays on it: the quota is exceeded, and the bar is full. */
export const Clamped = () => (
  <div className={styles.frame}>
    <Row name="Disk">
      <Meter
        label="Disk"
        max={100}
        valueWidth={18}
        parts={[{ value: 140, label: 'Used 140 GiB', tone: 'error' }]}
        marks={[{ at: 100, label: 'Quota 100 GiB' }]}
        valueText="140 GiB / 100 GiB"
      />
    </Row>
  </div>
);

const mebibytes = (value: number) => `${String(value)} MiB`;
const bounds: readonly MeterReference[] = [
  { role: 'target', name: 'Request', value: 128 },
  { role: 'ceiling', name: 'Limit', value: 512 },
];

type UsageProps = {
  readonly value?: number;
  readonly references?: readonly MeterReference[];
  readonly age?: string;
};

const Usage = ({ value, references = bounds, age }: UsageProps) => {
  const { max, parts, marks, end, cap } = usageScale(value, references, mebibytes);
  return (
    <div className={styles.cell}>
      <Meter
        label="Memory"
        size="micro"
        valuePlace="above"
        valueText={value === undefined ? undefined : mebibytes(value)}
        age={age}
        max={max}
        parts={parts}
        marks={marks}
        end={end}
        cap={cap}
      />
    </div>
  );
};

/** A usage in a table row, against a ceiling and a target: the bar is scaled to the ceiling and both are marked. From 70% it is a warning, from 90% an error. */
export const InRow = () => <Usage value={214} />;

/** Beyond the ceiling: the bar is full, a hatched end stands past it, and the marks have not moved. */
export const OverCeiling = () => <Usage value={640} />;

/** A target and no ceiling: an open track scaled to the target, and an arrow past it once the usage is over. */
export const TargetOnly = () => (
  <Usage value={180} references={[{ role: 'target', name: 'Request', value: 128 }]} />
);

/** Nothing to read it against: a dashed track. */
export const NoReference = () => <Usage value={72} references={[]} />;

/** A value that may no longer be true is muted, with a clock and its age. */
export const Old = () => <Usage value={214} age="2 min ago" />;

/** Still being read: the shape of a value. */
export const Reading = () => <Usage />;

/** One object's usage: each amount with its share of what bounds it, and why a value is not there. */
export const Strip = () => (
  <MeterStrip
    label="Usage"
    items={[
      { id: 'memory', label: 'Memory', value: 214, references: bounds, format: mebibytes },
      {
        id: 'compute',
        label: 'Compute',
        references: bounds,
        format: mebibytes,
        note: 'Could not be read.',
      },
    ]}
  />
);
