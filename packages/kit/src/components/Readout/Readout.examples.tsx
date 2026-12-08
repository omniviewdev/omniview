import { Readout, Sparkline, Stack, Text } from '@omniviewdev/kit';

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

/** Three slots: short (default, six characters), medium (nine) and long (twelve). A value longer than its slot widens it and is never cut. */
export const Widths = () => (
  <Stack gap={4}>
    <Readout width="short">12%</Readout>
    <Readout width="medium">196 MiB</Readout>
    <Readout width="long">1,204.5 MiB</Readout>
  </Stack>
);
