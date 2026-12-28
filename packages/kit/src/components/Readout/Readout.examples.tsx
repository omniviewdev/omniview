import {
  Meter,
  MissingValue,
  Readout,
  SectionCard,
  Sparkline,
  Stack,
  Text,
} from '@omniviewdev/kit';
import styles from './Readout.examples.module.css';

const TREND = [4, 6, 5, 9, 14, 38, 52, 31, 22, 18, 12];

/** The values of a column in one slot: they end at the same edge, in tabular figures, so they line up by their last digit whatever their length. */
export const Column = () => (
  <Stack gap={4}>
    <Readout>0.4%</Readout>
    <Readout>12%</Readout>
    <Readout>100%</Readout>
  </Stack>
);

/** A readout before the line it belongs to: the number is read first, the baseline of the row is the text's, and the lines start at the same place in every row. */
export const BesideLines = () => (
  <Stack gap={4}>
    {[
      ['Host', '0.4%'],
      ['WebContent', '12%'],
      ['GPU', '100%'],
    ].map(([name, value]) => (
      <Stack key={name} direction="row" gap={8} align="center">
        <Text tone="muted">{name}</Text>
        <Readout>{value ?? ''}</Readout>
        <Sparkline label={`${name ?? ''} CPU, last minute`} values={TREND} max={100} />
      </Stack>
    ))}
  </Stack>
);

/** A known zero has an empty track. An absent limit leaves the amount readable but gives the share neither a percentage nor a track. */
export const PartialMetrics = () => (
  <div className={styles.frame}>
    <SectionCard title="Memory" meta="west" pad>
      <Stack gap={8}>
        <Stack direction="row" align="center" justify="between" gap={8}>
          <Text>Reserved</Text>
          <Readout width="long">0 MiB</Readout>
        </Stack>
        <Meter label="Reserved" max={1} parts={[{ value: 0, label: 'Reserved 0 MiB' }]} />
        <Stack direction="row" align="center" justify="between" gap={8}>
          <Text>Cache</Text>
          <Readout width="long">1,204.5 MiB</Readout>
        </Stack>
        <Stack direction="row" align="center" justify="between" gap={8}>
          <Text>Cache share</Text>
          <MissingValue name="Cache share" reason="No limit reported" />
        </Stack>
        <Text tone="muted">No limit reported</Text>
      </Stack>
    </SectionCard>
  </div>
);

/** Three slots: short (default, six characters), medium (nine) and long (twelve). A value longer than its slot widens it and is never cut. */
export const Widths = () => (
  <Stack gap={4}>
    <Readout width="short">12%</Readout>
    <Readout width="medium">196 MiB</Readout>
    <Readout width="long">1,204.5 MiB</Readout>
  </Stack>
);
