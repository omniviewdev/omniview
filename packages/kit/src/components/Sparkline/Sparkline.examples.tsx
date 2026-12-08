import { Readout, Sparkline, Stack } from '@omniviewdev/kit';

const CPU = [4, 6, 5, 9, 14, 38, 52, 31, 22, 18, 12, 9, 7, 8, 12, 11, 13, 12];
const MEMORY = [301.2, 301.4, 301.4, 301.9, 302.3, 302.3, 302.8, 303.1, 303.1, 303.6, 304.2, 304.4, 304.9, 305.1, 305.4];

/** A load against a baseline of zero, its top fixed at 100: two rows of CPU as a percent of one core can be compared by eye. The number is a Readout before the line, so the line's name does not say it twice. */
export const Load = () => (
  <Stack direction="row" gap={8} align="center">
    <Readout>12%</Readout>
    <Sparkline label="Host CPU, last minute" values={CPU} max={100} />
  </Stack>
);

/** A value that hardly moves, drawn against its own range, which is never less than a tenth of the value: the slope of a size that creeps is the news, and a change of a hair stays small. */
export const Fitted = () => (
  <Stack direction="row" gap={8} align="center">
    <Readout width="medium">305.4 MiB</Readout>
    <Sparkline label="Host memory, last minute" values={MEMORY} scale="fit" />
  </Stack>
);

/** The tone is the line's colour, for what the line is about; the name still says what it is. */
export const Tones = () => (
  <Stack gap={4}>
    <Sparkline label="Neutral line" values={CPU} max={100} />
    <Sparkline label="Info line" values={CPU} max={100} tone="info" />
    <Sparkline label="Success line" values={CPU} max={100} tone="success" />
    <Sparkline label="Warning line" values={CPU} max={100} tone="warning" />
    <Sparkline label="Error line" values={CPU} max={100} tone="error" />
  </Stack>
);

/** Three widths, 48 (default), 64 and 96 px, and one height: the line of the text it sits beside. */
export const Widths = () => (
  <Stack gap={4}>
    <Sparkline label="Narrow line" values={CPU} max={100} width={48} />
    <Sparkline label="Medium line" values={CPU} max={100} width={64} />
    <Sparkline label="Wide line" values={CPU} max={100} width={96} />
  </Stack>
);

/** A value that is not a number is a gap, one sample alone is a dot, and no sample is the baseline: a row keeps its shape while it waits for data. */
export const SparseData = () => (
  <Stack gap={4}>
    <Sparkline label="Line with a gap" values={[10, 20, 30, Number.NaN, 25, 15, 5]} max={50} />
    <Sparkline label="One sample" values={[30]} max={50} />
    <Sparkline label="No samples" values={[]} />
  </Stack>
);

/** A series that is not full yet keeps the time scale of a full one: with a capacity the newest sample is on the right edge and the line grows from there, instead of stretching across the box. */
export const Capacity = () => (
  <Stack gap={4}>
    <Sparkline label="Ten of sixty samples" values={CPU.slice(0, 10)} max={100} capacity={60} />
    <Sparkline label="Sixty of sixty samples" values={Array.from({ length: 60 }, (_, index) => CPU[index % CPU.length] ?? 0)} max={100} capacity={60} />
  </Stack>
);
